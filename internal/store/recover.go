package store

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"slices"
	"strconv"

	"github.com/WhiteRoomLab/whiteroom/internal/audit"
	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/dbwire"
)

// RecoverState is what Recover has done with a Lost, or why it has not.
type RecoverState int

const (
	Recovered       RecoverState = iota // restored from the copy
	NotInCopy                           // the copy does not have it
	OtherInCopy                         // the copy has other data for it, or cannot read it: Detail says which
	Unreadable                          // the store has the object in its state and cannot read it: whiteroom-db repair drops it
	UnknownOriginal                     // the object of the media version is lost, so the hash of its original is not known
)

// Lost is an object or an original that a row or a media document points at and the store does not have, or has damaged.
type Lost struct {
	Original bool
	Hash     string   // "sha256:" and 64 hex digits; "" for UnknownOriginal
	Refs     []string // what points at it, as Check names them: "history KIND ID version N", "revisions ID", "documents KIND ID", "media ID version N"
	State    RecoverState
	Detail   string // why it is not Recovered, as an error text, never with data
}

// RecoverResult counts what Recover has restored (Objects, Originals) and what it could not (Left).
type RecoverResult struct {
	Objects, Originals int
	Left               int
}

// recoverBatch is the most that the objects of one Update of Recover have, in bytes; one that is larger has an Update of its own.
var recoverBatch int64 = 64 << 20

// Recover restores, from from, a store that is a copy of this one (whiteroom backup) and is opened to read it, the objects
// that the rows of the store point at and the store does not have, and the originals that its media documents point at, in
// every version, and that are missing or have other data than their names. It restores only what has the hash that the row
// or the media document has: an object whose data have it, and an original that the copy reads to its end with the hash of
// its name. What it does not restore is told to told as a Lost, with the state that says why, and is not an error. An
// object that the engine of the store still has but cannot read is left too (Unreadable): whiteroom-db repair drops it, and
// Recover restores it after that. The media versions whose object is lost, unreadable or not restored, have an original that
// is not known (UnknownOriginal).
//
// It tells, in this order: the unreadable objects; the objects of media documents that the copy cannot give; the originals,
// by their hashes, restored or not, and the media versions whose original is unknown; then, for the other objects, those that
// the copy cannot give, window by window, and those that each commit has restored. The originals are written first, and then
// the objects, in Updates of at most recoverBatch bytes, each with a record store.recover; nothing is written if nothing is
// restored. After an error Recover can be called again: what is restored stays, and the originals that are written before a
// commit that fails have no record.
//
// It fails for a store that is opened to read only, for a copy that is the store, and when ctx ends or a daemon cannot be
// reached (ErrUnavailable).
func (s *Store) Recover(ctx context.Context, from *Store, told func(Lost)) (RecoverResult, error) {
	if err := s.checkRecover(ctx, from); err != nil {
		return RecoverResult{}, err
	}
	r := &recovery{ctx: ctx, s: s, from: from, told: told}
	err := r.run()
	return r.res, err
}

func (s *Store) checkRecover(ctx context.Context, from *Store) error {
	switch {
	case s.readOnly:
		return errors.New("the store is opened to read only")
	case from == nil:
		return errors.New("there is no copy to recover from")
	case from == s:
		return errors.New("the copy is the store itself")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.c != nil && from.c != nil {
		if id := s.c.DataDir(); id != (dbwire.DirID{}) && id == from.c.DataDir() {
			return errors.New("the copy is the store itself: both are in the same data directory")
		}
	}
	// A read of the copy, so that a copy that cannot be reached fails when nothing is lost too.
	if err := from.View(ctx, func(t *Tx) error {
		_, err := t.b.currentSchema()
		return err
	}); err != nil {
		return copyError(err)
	}
	return nil
}

// copyError returns err, the error of a read of the copy, which names the copy unless it is that of a context or a daemon
// that cannot be reached.
func copyError(err error) error {
	if unchecked(err) {
		return err
	}
	return fmt.Errorf("the copy cannot be read: %w", err)
}

// pointer is a row that points at an object.
type pointer struct {
	table string // "history", "documents" or "revisions"
	kind  content.RefKind
	id    string
	seq   int64
}

func (p pointer) String() string {
	switch p.table {
	case "history":
		return versionTarget(p.kind, p.id, p.seq)
	case "documents":
		return "documents " + docLabel(p.kind, p.id)
	}
	return "revisions " + p.id
}

// lostObject is an object that rows point at.
type lostObject struct {
	hash    string
	sum     [sha256.Size]byte
	refs    []pointer
	media   []mediaVersion // the versions of media documents among refs
	detail  string         // why the store cannot read it
	data    []byte         // what the copy has, when it has been read
	have    bool
	refused bool // the copy cannot give it: it is told as lost
}

func (w *lostObject) refNames() []string {
	names := make([]string, len(w.refs))
	for i, p := range w.refs {
		names[i] = p.String()
	}
	return names
}

func mediaRef(v mediaVersion) string { return fmt.Sprintf("media %s version %d", v.id, v.seq) }

// mediaRefs returns the names of the versions in the order of their IDs and numbers, each once.
func mediaRefs(versions []mediaVersion) []string {
	vs := slices.Clone(versions)
	slices.SortFunc(vs, func(a, b mediaVersion) int { return cmp.Or(cmp.Compare(a.id, b.id), cmp.Compare(a.seq, b.seq)) })
	vs = slices.Compact(vs)
	names := make([]string, len(vs))
	for i, v := range vs {
		names[i] = mediaRef(v)
	}
	return names
}

// lostSet is what the walk of the store finds.
type lostSet struct {
	missing    []*lostObject // the store does not have them, in the order of the hashes
	unreadable []*lostObject // the store has them in its state and cannot read them
	originals  map[string][]mediaVersion
}

// recovery is a Recover.
type recovery struct {
	ctx      context.Context
	s, from  *Store
	told     func(Lost)
	res      RecoverResult
	batch    []*lostObject
	size     int64
	recorded bool // the record of the first commit, which has the number of the originals, is written
}

func (r *recovery) tell(l Lost) {
	if l.State != Recovered {
		r.res.Left++
	}
	if r.told != nil {
		r.told(l)
	}
}

// refuse tells that the copy cannot give w, which is not restored.
func (r *recovery) refuse(w *lostObject, state RecoverState, detail string) {
	w.refused = true
	r.tell(Lost{Hash: w.hash, Refs: w.refNames(), State: state, Detail: detail})
}

func (r *recovery) run() error {
	ls, err := r.walk()
	if err != nil {
		return err
	}
	for _, w := range ls.unreadable {
		r.tell(Lost{Hash: w.hash, Refs: w.refNames(), State: Unreadable, Detail: w.detail})
	}
	if err := r.readMedia(ls); err != nil {
		return err
	}
	if err := r.restoreOriginals(ls); err != nil {
		return err
	}
	r.tellUnknown(ls)
	return r.restoreObjects(ls)
}

// walk finds the objects that the rows point at and the store lacks or cannot read, and the originals that the media
// documents point at.
func (r *recovery) walk() (*lostSet, error) {
	var ls *lostSet
	err := r.s.View(r.ctx, func(t *Tx) error {
		wants, err := pointedAt(t)
		if err != nil {
			return err
		}
		ls, err = classify(r.ctx, t, wants)
		return err
	})
	return ls, err
}

// pointedAt returns the objects that the versions, the revisions and the current rows of t point at, in the order of their
// hashes. A row that does not decode, a deletion and a hash that is not one are skipped, as Check does.
func pointedAt(t *Tx) ([]*lostObject, error) {
	byHash := map[[sha256.Size]byte]*lostObject{}
	add := func(hash string, p pointer) {
		d, err := digest(hash)
		if err != nil {
			return
		}
		w := byHash[d]
		if w == nil {
			w = &lostObject{hash: hashText(d[:]), sum: d}
			byHash[d] = w
		}
		w.refs = append(w.refs, p)
		if p.table == "history" && p.kind == content.RefMedia {
			w.media = append(w.media, mediaVersion{p.id, p.seq})
		}
	}
	if err := t.b.allVersions(func(v Version, err error) bool {
		if err == nil && v.Hash != "" {
			add(v.Hash, pointer{table: "history", kind: v.Kind, id: v.ID, seq: v.Seq})
		}
		return true
	}); err != nil {
		return nil, err
	}
	if err := t.b.allRevisions(func(rev Revision, err error) bool {
		if err == nil {
			add(rev.Hash, pointer{table: "revisions", id: rev.ID})
		}
		return true
	}); err != nil {
		return nil, err
	}
	if err := t.b.allCurrent(func(v Version, err error) bool {
		if err == nil && v.Hash != "" {
			add(v.Hash, pointer{table: "documents", kind: v.Kind, id: v.ID})
		}
		return true
	}); err != nil {
		return nil, err
	}
	wants := slices.Collect(maps.Values(byHash))
	slices.SortFunc(wants, func(a, b *lostObject) int { return bytes.Compare(a.sum[:], b.sum[:]) })
	return wants, nil
}

// classify reads the objects of wants in windows, as Check does, and sorts them: those that the store lacks and those that
// it cannot read. It finds the originals that the media documents of the objects that it reads point at.
func classify(ctx context.Context, t *Tx, wants []*lostObject) (*lostSet, error) {
	ls := &lostSet{originals: map[string][]mediaVersion{}}
	for len(wants) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		chunk := wants[:min(chunkSize, len(wants))]
		wants = wants[len(chunk):]
		hashes := make([]string, len(chunk))
		for i, w := range chunk {
			hashes[i] = w.hash
		}
		// A hint: what it could not read, readObject reads again and reports.
		if err := t.b.preloadObjects(hashes); unchecked(err) {
			return nil, err
		}
		for _, w := range chunk {
			ref := objectRef{hash: w.sum}
			if len(w.media) > 0 {
				ref.kind, ref.id = content.RefMedia, w.media[0].id
			}
			v, err := readObject(t, ref)
			switch {
			case err != nil:
				return nil, err
			case v.missing:
				ls.missing = append(ls.missing, w)
			case v.problem != "":
				w.detail = v.problem
				ls.unreadable = append(ls.unreadable, w)
			default:
				ls.learn(v.original, w.media)
			}
		}
		t.b.forget()
	}
	return ls, nil
}

// learn adds the media versions that point at the original with hash. A hash that is not one is not an original to restore:
// Check reports it.
func (ls *lostSet) learn(hash string, versions []mediaVersion) {
	if hash != "" && checkHash(hash) == nil {
		ls.originals[hash] = append(ls.originals[hash], versions...)
	}
}

// readCopy reads the objects of ws from the copy in windows, keeps the data of those that have the hash that the rows have,
// and tells the others as lost.
func (r *recovery) readCopy(ws []*lostObject) error {
	for len(ws) > 0 {
		chunk := ws[:min(chunkSize, len(ws))]
		ws = ws[len(chunk):]
		if err := r.from.View(r.ctx, func(t *Tx) error { return r.readWindow(t, chunk) }); err != nil {
			return copyError(err)
		}
	}
	return nil
}

func (r *recovery) readWindow(t *Tx, ws []*lostObject) error {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	hashes := make([]string, len(ws))
	for i, w := range ws {
		hashes[i] = w.hash
	}
	if err := t.b.preloadObjects(hashes); unchecked(err) {
		return err
	}
	defer t.b.forget()
	for _, w := range ws {
		data, ok, err := t.b.object(w.hash)
		switch {
		case unchecked(err):
			return err
		case err != nil:
			r.refuse(w, OtherInCopy, "the copy cannot read it: "+err.Error())
		case !ok:
			r.refuse(w, NotInCopy, "")
		default:
			if err := verify(w.hash, data); err != nil {
				r.refuse(w, OtherInCopy, "the copy has other data for it: "+err.Error())
				continue
			}
			w.data, w.have = data, true
		}
	}
	return nil
}

// readMedia reads the objects of the media documents that the store lacks, which tell the originals that their versions
// point at.
func (r *recovery) readMedia(ls *lostSet) error {
	var media []*lostObject
	for _, w := range ls.missing {
		if len(w.media) > 0 {
			media = append(media, w)
		}
	}
	if err := r.readCopy(media); err != nil {
		return err
	}
	for _, w := range media {
		if !w.have {
			continue
		}
		if doc, err := checkData(content.RefMedia, w.media[0].id, w.data); err == nil {
			if m, ok := doc.(*content.Media); ok {
				ls.learn(m.Hash, w.media)
			}
		}
	}
	return nil
}

// restoreOriginals restores the originals that the media documents point at and the store lacks or has with other data.
func (r *recovery) restoreOriginals(ls *lostSet) error {
	for _, hash := range slices.Sorted(maps.Keys(ls.originals)) {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		err := r.s.verifyOriginal(r.ctx, hash)
		if err == nil {
			continue
		}
		if unchecked(err) {
			return err
		}
		if err := r.restoreOriginal(hash, mediaRefs(ls.originals[hash])); err != nil {
			return err
		}
	}
	return nil
}

// failedReader remembers the error of a read that is not the end.
type failedReader struct {
	r   io.Reader
	err error
}

func (f *failedReader) Read(p []byte) (int, error) {
	n, err := f.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) && f.err == nil {
		f.err = err
	}
	return n, err
}

// restoreOriginal puts the original with hash from the copy. The copy checks the data against the hash at its end, where
// the request of PutOriginal does not end if it fails, and the daemon drops the file that it was writing.
func (r *recovery) restoreOriginal(hash string, refs []string) error {
	lost := func(state RecoverState, detail string) {
		r.tell(Lost{Original: true, Hash: hash, Refs: refs, State: state, Detail: detail})
	}
	f, err := r.from.OpenOriginal(r.ctx, hash)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		lost(NotInCopy, "")
		return nil
	case unchecked(err):
		return err
	case err != nil:
		lost(OtherInCopy, "the copy cannot read it: "+err.Error())
		return nil
	}
	defer func() { _ = f.Close() }()
	src := &failedReader{r: f}
	o, err := r.s.PutOriginal(r.ctx, src)
	switch {
	case src.err != nil && unchecked(src.err):
		return src.err
	case src.err != nil:
		lost(OtherInCopy, src.err.Error())
		return nil
	case err != nil:
		return err
	case o.Hash != hash:
		return fmt.Errorf("original %s: the copy gave the data of %s", hash, o.Hash)
	}
	r.res.Originals++
	lost(Recovered, "")
	return nil
}

// tellUnknown tells the media versions whose object is lost, which no original of is known.
func (r *recovery) tellUnknown(ls *lostSet) {
	var versions []mediaVersion
	for _, w := range ls.unreadable {
		versions = append(versions, w.media...)
	}
	for _, w := range ls.missing {
		if w.refused {
			versions = append(versions, w.media...)
		}
	}
	for _, name := range mediaRefs(versions) {
		r.tell(Lost{Original: true, Refs: []string{name}, State: UnknownOriginal})
	}
}

// restoreObjects commits the objects that the store lacks and the copy has, those whose data readMedia has first.
func (r *recovery) restoreObjects(ls *lostSet) error {
	var rest []*lostObject
	for _, w := range ls.missing {
		switch {
		case w.refused:
			continue
		case !w.have:
			rest = append(rest, w)
		default:
			if err := r.stage(w); err != nil {
				return err
			}
		}
	}
	for len(rest) > 0 {
		chunk := rest[:min(chunkSize, len(rest))]
		rest = rest[len(chunk):]
		if err := r.readCopy(chunk); err != nil {
			return err
		}
		for _, w := range chunk {
			if w.have {
				if err := r.stage(w); err != nil {
					return err
				}
			}
		}
	}
	if len(r.batch) > 0 {
		return r.commit()
	}
	if !r.recorded && r.res.Originals > 0 {
		return r.commit()
	}
	return nil
}

// stage adds w to the objects of the next commit, which is made first if w would take it over recoverBatch.
func (r *recovery) stage(w *lostObject) error {
	if len(r.batch) > 0 && r.size+int64(len(w.data)) > recoverBatch {
		if err := r.commit(); err != nil {
			return err
		}
	}
	r.batch = append(r.batch, w)
	r.size += int64(len(w.data))
	return nil
}

// commit writes the staged objects, and the record of them. The first commit has the number of the originals too.
func (r *recovery) commit() error {
	batch := r.batch
	slices.SortFunc(batch, func(a, b *lostObject) int { return bytes.Compare(a.sum[:], b.sum[:]) })
	detail := map[string]string{"objects": strconv.Itoa(len(batch))}
	if !r.recorded {
		detail["originals"] = strconv.Itoa(r.res.Originals)
	}
	err := r.s.Update(r.ctx, func(t *Tx) error {
		for _, w := range batch {
			if err := t.b.addObject(w.hash, w.data); err != nil {
				return err
			}
		}
		return t.Record(audit.Record{Log: audit.ActivityLog, Actor: audit.System, Action: audit.StoreRecover, Detail: detail})
	})
	if err != nil {
		return err
	}
	r.recorded = true
	r.batch, r.size = nil, 0
	r.res.Objects += len(batch)
	for _, w := range batch {
		r.tell(Lost{Hash: w.hash, Refs: w.refNames(), State: Recovered})
		w.data, w.have = nil, false
	}
	return nil
}
