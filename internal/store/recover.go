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
	RecoverRestored        RecoverState = iota // restored from the copy
	RecoverNotInCopy                           // the copy does not have it
	RecoverOtherInCopy                         // the copy has other data for it, or cannot read it: Detail says which
	RecoverUnreadable                          // the store has the object in its state and cannot read it: whiteroom-db repair drops it
	RecoverUnknownOriginal                     // the object of the media version is lost, so the hash of its original is not known
)

// Lost is an object or an original that a row or a media document points at and the store does not have, or has damaged.
type Lost struct {
	Original bool
	Hash     string   // "sha256:" and 64 hex digits; "" for RecoverUnknownOriginal
	Refs     []string // what points at it, as Check names them: "history KIND ID version N", "revisions ID", "documents KIND ID", "media ID version N"
	State    RecoverState
	Detail   string // why it is not RecoverRestored, as an error text, never with data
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
// object that the engine of the store still has but cannot read is left too (RecoverUnreadable): whiteroom-db repair drops it, and
// Recover restores it after that. The media versions whose object is lost, unreadable or not restored, have an original that
// is not known (RecoverUnknownOriginal).
//
// It tells, in this order: the unreadable objects; the objects of media documents that the copy cannot give; the originals,
// by their hashes, restored or not, and the media versions whose original is unknown; then the objects, in the order of their
// hashes: each that the copy cannot give, when it is read, and those that a commit has restored, after it. The originals are
// written first, and then the objects, in Updates of at most recoverBatch bytes, each with a record store.recover; nothing is
// written if nothing is restored. It holds the data of the objects of the next Update only, besides what a read of the copy
// reads ahead. After an error Recover can be called again: what is restored stays, and the originals that are written before
// a commit that fails have no record.
//
// What the table lost marks, which whiteroom accept-loss has accepted as lost, is restored in the same way, and the commit
// that restores it removes its mark; what the copy cannot give of it is not told and not counted (Left).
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

type lostObject struct {
	hash    string
	sum     [sha256.Size]byte
	refs    []pointer
	media   []mediaVersion // the versions of media documents among refs
	detail  string         // why the store cannot read it
	data    []byte         // what the copy has, while the object is staged
	refused bool           // the copy cannot give it: it is told as lost, unless it is marked
	marked  bool           // the table lost marks it, and the store lacks it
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
	marks      acceptedMarks
	stale      [][sha256.Size]byte // the objects that the table lost marks and the store has and reads
}

type recovery struct {
	ctx      context.Context
	s, from  *Store
	told     func(Lost)
	res      RecoverResult
	batch    []*lostObject
	size     int64
	recorded bool                // the record of the first commit, which has the number of the originals, is written
	unmark   [][sha256.Size]byte // the originals that are restored and marked: the first commit removes their marks
}

func (r *recovery) tell(l Lost) {
	if l.State != RecoverRestored {
		r.res.Left++
	}
	if r.told != nil {
		r.told(l)
	}
}

// refuse tells that the copy cannot give w, which is not restored, unless the table lost marks it.
func (r *recovery) refuse(w *lostObject, state RecoverState, detail string) {
	w.refused = true
	if w.marked {
		return
	}
	r.tell(Lost{Hash: w.hash, Refs: w.refNames(), State: state, Detail: detail})
}

func (r *recovery) run() error {
	ls, err := r.walk()
	if err != nil {
		return err
	}
	for _, w := range ls.unreadable {
		r.tell(Lost{Hash: w.hash, Refs: w.refNames(), State: RecoverUnreadable, Detail: w.detail})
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
	err := r.s.View(r.ctx, func(t *Tx) (err error) {
		ls, err = walkLost(r.ctx, t)
		return err
	})
	return ls, err
}

// walkLost is the walk of the store in t, which Recover and AcceptLoss make in a View.
func walkLost(ctx context.Context, t *Tx) (*lostSet, error) {
	marks, err := t.acceptedMarks()
	if err != nil {
		return nil, err
	}
	wants, err := pointedAt(t)
	if err != nil {
		return nil, err
	}
	return classify(ctx, t, wants, marks)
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
// it cannot read. It finds the originals that the media documents of the objects that it reads point at, and the marks of
// the objects that it reads.
func classify(ctx context.Context, t *Tx, wants []*lostObject, marks acceptedMarks) (*lostSet, error) {
	ls := &lostSet{originals: map[string][]mediaVersion{}, marks: marks}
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
				w.marked = marks.has(false, w.sum)
				ls.missing = append(ls.missing, w)
			case v.problem != "":
				w.detail = v.problem
				ls.unreadable = append(ls.unreadable, w)
			default:
				ls.learn(v.original, w.media)
				if marks.has(false, w.sum) {
					ls.stale = append(ls.stale, w.sum)
				}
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

// readCopy reads the objects of ws from the copy, a window at a time, each in a View of its own, and calls take with each
// whose data has the hash that the rows have; it tells the others as lost. When take returns false, it has not taken the
// object, and the View ends: readCopy returns how many objects of ws it is done with, which is fewer than all, and the caller
// goes on from there in a new View, after it has done what take could not.
func (r *recovery) readCopy(ws []*lostObject, take func(w *lostObject, data []byte) bool) (int, error) {
	done := 0
	for done < len(ws) {
		chunk := ws[done:min(done+chunkSize, len(ws))]
		var n int
		err := r.from.View(r.ctx, func(t *Tx) (err error) {
			n, err = r.readWindow(t, chunk, take)
			return err
		})
		if err != nil {
			return done, copyError(err)
		}
		done += n
		if n < len(chunk) {
			break
		}
	}
	return done, nil
}

// readWindow is readCopy for the objects of one window. It returns how many it is done with.
func (r *recovery) readWindow(t *Tx, ws []*lostObject, take func(w *lostObject, data []byte) bool) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	hashes := make([]string, len(ws))
	for i, w := range ws {
		hashes[i] = w.hash
	}
	if err := t.b.preloadObjects(hashes); unchecked(err) {
		return 0, err
	}
	defer t.b.forget()
	for i, w := range ws {
		data, ok, err := t.b.object(w.hash)
		switch {
		case unchecked(err):
			return i, err
		case err != nil:
			r.refuse(w, RecoverOtherInCopy, "the copy cannot read it: "+err.Error())
		case !ok:
			r.refuse(w, RecoverNotInCopy, "")
		default:
			if err := verify(w.hash, data); err != nil {
				r.refuse(w, RecoverOtherInCopy, "the copy has other data for it: "+err.Error())
			} else if !take(w, data) {
				return i, nil
			}
		}
	}
	return len(ws), nil
}

// readMedia reads the objects of the media documents that the store lacks, which tell the originals that their versions
// point at, and drops their data: restoreObjects reads them again with the others.
func (r *recovery) readMedia(ls *lostSet) error {
	var media []*lostObject
	for _, w := range ls.missing {
		if len(w.media) > 0 {
			media = append(media, w)
		}
	}
	_, err := r.readCopy(media, func(w *lostObject, data []byte) bool {
		if doc, err := checkData(content.RefMedia, w.media[0].id, data); err == nil {
			if m, ok := doc.(*content.Media); ok {
				ls.learn(m.Hash, w.media)
			}
		}
		return true
	})
	return err
}

// restoreOriginals restores the originals that the media documents point at and the store lacks or has with other data.
// What the table lost marks and the copy cannot give is not told.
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
		if err := r.restoreOriginal(hash, mediaRefs(ls.originals[hash]), ls.marks); err != nil {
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
func (r *recovery) restoreOriginal(hash string, refs []string, marks acceptedMarks) error {
	marked := marks.hasHash(true, hash)
	lost := func(state RecoverState, detail string) {
		if marked && state != RecoverRestored {
			return
		}
		r.tell(Lost{Original: true, Hash: hash, Refs: refs, State: state, Detail: detail})
	}
	f, err := r.from.OpenOriginal(r.ctx, hash)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		lost(RecoverNotInCopy, "")
		return nil
	case unchecked(err):
		return err
	case err != nil:
		lost(RecoverOtherInCopy, "the copy cannot read it: "+err.Error())
		return nil
	}
	defer func() { _ = f.Close() }()
	src := &failedReader{r: f}
	o, err := r.s.PutOriginal(r.ctx, src)
	switch {
	case src.err != nil && unchecked(src.err):
		return src.err
	case src.err != nil:
		lost(RecoverOtherInCopy, src.err.Error())
		return nil
	case err != nil:
		return err
	case o.Hash != hash:
		return fmt.Errorf("original %s: the copy gave the data of %s", hash, o.Hash)
	}
	r.res.Originals++
	if marked {
		sum, err := digest(hash)
		if err != nil {
			return err
		}
		r.unmark = append(r.unmark, sum)
	}
	lost(RecoverRestored, "")
	return nil
}

// tellUnknown tells the media versions whose object is lost, which no original of is known.
func (r *recovery) tellUnknown(ls *lostSet) {
	var versions []mediaVersion
	for _, w := range ls.unreadable {
		versions = append(versions, w.media...)
	}
	for _, w := range ls.missing {
		if w.refused && !w.marked {
			versions = append(versions, w.media...)
		}
	}
	for _, name := range mediaRefs(versions) {
		r.tell(Lost{Original: true, Refs: []string{name}, State: RecoverUnknownOriginal})
	}
}

// restoreObjects commits the objects that the store lacks and the copy has, in the order of their hashes.
func (r *recovery) restoreObjects(ls *lostSet) error {
	var todo []*lostObject
	for _, w := range ls.missing {
		if !w.refused {
			todo = append(todo, w)
		}
	}
	for len(todo) > 0 {
		n, err := r.readCopy(todo, r.stage)
		if err != nil {
			return err
		}
		todo = todo[n:]
		if len(todo) > 0 { // the next object does not fit
			if err := r.commit(); err != nil {
				return err
			}
		}
	}
	if len(r.batch) > 0 || (!r.recorded && r.res.Originals > 0) {
		return r.commit()
	}
	return nil
}

// stage adds w, which has data, to the objects of the next commit, unless it has objects and w would take it over
// recoverBatch: stage returns false then, and w is read again after the commit.
func (r *recovery) stage(w *lostObject, data []byte) bool {
	if len(r.batch) > 0 && r.size+int64(len(data)) > recoverBatch {
		return false
	}
	w.data = data
	r.batch = append(r.batch, w)
	r.size += int64(len(data))
	return true
}

// commit writes the staged objects, and the record of them. The first commit has the number of the originals too.
func (r *recovery) commit() error {
	batch := r.batch
	slices.SortFunc(batch, func(a, b *lostObject) int { return bytes.Compare(a.sum[:], b.sum[:]) })
	detail := map[string]string{"objects": strconv.Itoa(len(batch))}
	if !r.recorded {
		detail["originals"] = strconv.Itoa(r.res.Originals)
	}
	changed := len(batch) > 0 || !r.recorded && len(r.unmark) > 0
	err := r.s.Update(r.ctx, func(t *Tx) error {
		for _, w := range batch {
			if err := t.addObject(w.hash, w.data); err != nil {
				return err
			}
		}
		if !r.recorded {
			for _, sum := range r.unmark {
				if err := t.unmarkAccepted(true, sum); err != nil {
					return err
				}
			}
		}
		return t.Record(audit.Record{Log: audit.ActivityLog, Actor: audit.System, Action: audit.StoreRecover, Changed: changed, Detail: detail})
	})
	if err != nil {
		return err
	}
	r.recorded = true
	r.batch, r.size = nil, 0
	r.res.Objects += len(batch)
	for _, w := range batch {
		r.tell(Lost{Hash: w.hash, Refs: w.refNames(), State: RecoverRestored})
		w.data = nil
	}
	return nil
}
