package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/WhiteRoomLab/whiteroom/internal/audit"
	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/dbclient"
)

// LossAction is what AcceptLoss does for a Loss.
type LossAction int

const (
	LossRevert       LossAction = iota // saves an earlier version of the document again
	LossDelete                         // deletes the document
	LossCopyRevision                   // adds a copy of a revision that can be read to the entry, as its last revision
	LossLeave                          // does nothing: Detail says what is wrong
	LossMark                           // marks the object or the original lost, in the table lost: Original, Hash and Refs name it
)

// LossReason is what a document needs and the store lacks, the value of Loss.Reason.
type LossReason string

const (
	LossReasonVersion           LossReason = "version"           // the object of the current version of the document
	LossReasonPublishedRevision LossReason = "publishedRevision" // the object of the revision that the entry publishes
	LossReasonScheduledRevision LossReason = "scheduledRevision" // the object of the revision that the entry schedules
	LossReasonOriginal          LossReason = "original"          // the original of the current version of the medium
	LossReasonLatestRevision    LossReason = "latestRevision"    // the object of the last revision of the entry
)

// Loss is what AcceptLoss does with a document that needs something that the store has lost, or why it leaves a thing.
// Unless it is a LossLeave of an object, it is about the document Kind and ID ("" for the settings document).
type Loss struct {
	Action LossAction
	Kind   content.RefKind
	ID     string

	Reason       LossReason // what the document needs and the store lacks
	LostSeq      int64      // the current version that is lost, or that names what is lost
	LostRef      string     // the revision that is lost, or the hash of the original
	From         int64      // LossRevert: the version that is saved again
	FromRevision string     // LossCopyRevision: the revision that is copied

	Seq      int64  // with Apply: the version that LossRevert and LossDelete have added
	Revision string // with Apply: the revision that LossCopyRevision has added

	// A LossLeave of an object, or of an original, that the store has and cannot read, and a LossMark.
	Original bool
	Hash     string
	Refs     []string // as those of Lost of Recover

	Detail string // why LossLeave leaves it, never with data
}

// AcceptLossOptions are the options of AcceptLoss.
type AcceptLossOptions struct {
	Apply bool              // without it, AcceptLoss tells what it would do, and writes nothing
	IDs   *content.IDSource // for the IDs of the revisions that it adds; nil: one that reads crypto/rand

	// AllOriginalsLost lets AcceptLoss go on when every original that the current media point at is lost. Without it, that is
	// ErrAllOriginalsLost: the files may be somewhere else, as a volume that is not mounted.
	AllOriginalsLost bool
}

// ErrAllOriginalsLost is wrapped by the error of AcceptLoss when the current media documents point at originals, and the
// store lacks, or has damaged, every one of them.
var ErrAllOriginalsLost = errors.New("every original that the current media point at is lost")

// AcceptLossResult counts what AcceptLoss has done, or would do without Apply: the documents saved again with an earlier
// version, the documents deleted, the revisions added, the things left, the objects and the originals marked lost, and the
// marks removed of what the store has again.
type AcceptLossResult struct {
	Reverted, Deleted, Copied, Left int
	Objects, Originals, Unmarked    int
}

// markBatch is the most rows of the table lost, to add or to remove, that one Update of AcceptLoss writes.
var markBatch = 65536

const noEarlierVersion = "no earlier version can be saved again: restore the store from a copy"

// fixOverhead is what AcceptLoss counts for each document that it writes, besides the data: the rows of the index and of the
// history, and the record, which the data do not count. fixBatch is the most documents of one commit.
var (
	fixOverhead int64 = 4096
	fixBatch          = 4096
)

// AcceptLoss mends the documents that need an object or an original that the store lacks, and that no copy has (the
// objects that Recover cannot restore). It does not restore anything.
//   - A document whose current version, or whose original, if it is a medium, is lost, or an entry whose published or
//     scheduled revision is lost, is saved again with the newest earlier version whose object can be read and which does
//     not need what is lost (LossRevert), by the user who saved that version. If the version before it is a deletion, or no
//     earlier version can be used, the document is deleted (LossDelete), by the user who saved the lost version; the
//     settings document is left (LossLeave).
//   - An entry whose last revision is lost, and which is not deleted, gets a copy of the newest revision that can be read,
//     as a new revision (LossCopyRevision), by the user who saved the revision; an entry that has none is deleted.
//
// Only what the current documents need is mended: an earlier version, an earlier revision and an original that only an
// earlier version needs are not touched. If the store has an object in its state that it cannot read, which whiteroom-db
// repair drops, AcceptLoss looks at nothing else: it tells each such object as a LossLeave, and writes nothing, with Apply too.
//
// An original is lost if it is not there, has other data than its name or is too large. One that the store cannot read for
// another reason, as a file that the daemon is not allowed to open, is not lost: AcceptLoss tells it as a LossLeave, and
// decides and writes nothing else, as for an object that it cannot read, and does not mark it. If the current media
// documents point at originals, and every one of them is lost, AcceptLoss fails with ErrAllOriginalsLost, with Apply or
// not, and tells and writes nothing, unless o.AllOriginalsLost is set.
//
// Then it marks every object that the store lacks and every original that is lost, in the table lost (LossMark, objects
// first, each in the order of the hashes), so that Check tells them as accepted (Problem.Accepted), and Recover restores
// them from a copy that has them and removes their marks. It does not mark the object of a document that it leaves (a
// LossLeave of the settings document): Check goes on to report it. It removes the mark of an object or an original that the
// store has again and reads, which it counts as Unmarked and does not tell. A mark is also removed when the object is saved
// again (Put, AddRevision, Recover) and when a medium that points at the original is: the next loss of the thing is not
// accepted.
//
// It tells what it does to told, in the order of the kinds and IDs of the documents, an entry's LossRevert or LossDelete
// before its LossCopyRevision, then the LossMarks, and the LossLeave of the settings document last, and writes it in
// Updates of at most recoverBatch bytes of the data of the versions and the revisions that it saves, each document counting
// fixOverhead more, and of at most fixBatch documents (the first of an Update is always in it), each document with a record
// store.revert (one for an entry's LossRevert and LossCopyRevision), and then in Updates of at most markBatch rows of the
// table lost, each with a record store.acceptLoss, and tells each Loss after its commit, with Seq and Revision. An Update of
// several documents that the daemon refuses as too large (dbclient.ErrTooLarge) is written as two, of the first half of the
// documents and of the rest, and so on; one document that is too large ends AcceptLoss with that error.
// After an error AcceptLoss can be called again: what it has written stays, and the rest is looked at again.
//
// Without Apply, AcceptLoss only reads, and works in a store that is opened to read only. It fails with Apply for one that is,
// and when ctx ends or a daemon cannot be reached (ErrUnavailable).
func (s *Store) AcceptLoss(ctx context.Context, o AcceptLossOptions, told func(Loss)) (AcceptLossResult, error) {
	if s.readOnly && o.Apply {
		return AcceptLossResult{}, errors.New("the store is opened to read only")
	}
	if err := ctx.Err(); err != nil {
		return AcceptLossResult{}, err
	}
	if o.IDs == nil {
		o.IDs = content.NewIDSource(rand.Reader)
	}
	a := &acceptance{ctx: ctx, s: s, o: o, told: told}
	err := a.run()
	return a.res, err
}

// lack is what a current document lacks.
type lack struct {
	reason LossReason // "" if nothing
	ref    string     // the revision or the original
}

// lossStep is what AcceptLoss does for one document, with what it needs to do it.
type lossStep struct {
	loss Loss
	by   string // who saved what the step saves
	hash string // LossRevert: the hash of the object of the version
	size int64  // of the data that the step saves
}

// docFix is the steps for one document: its LossRevert or LossDelete, and then a LossCopyRevision.
type docFix struct {
	cur   Version // the current version that the walk has seen
	steps []lossStep
}

func (f *docFix) size() int64 {
	var n int64
	for _, st := range f.steps {
		n += st.size
	}
	return n
}

// unreadableOriginal is an original that the store cannot read, but not for what makes it lost.
type unreadableOriginal struct {
	hash, detail string
}

type acceptance struct {
	ctx  context.Context
	s    *Store
	o    AcceptLossOptions
	told func(Loss)
	res  AcceptLossResult

	ls        *lostSet
	unreadOrg []unreadableOriginal    // the originals that the store has and cannot read, in the order of their hashes
	staleOrig []string                // the originals that the store reads, which the table lost marks, in the order of their hashes
	ops       []markOp                // the rows of the table lost to write, marks first
	missing   map[string]struct{}     // the hashes of the objects that the store lacks
	lostRevs  map[string]struct{}     // the revisions whose objects it lacks
	lostOrig  map[string]struct{}     // the hashes of the originals that it lacks or has damaged
	origOf    map[mediaVersion]string // the hash of the original of each version of a medium whose object is read
	rows      []Version               // the current versions, in the order of the documents
	lostLast  map[string]string       // the last revision of an entry, if its object is lost, by the entry
	entryWhy  map[string]lack         // what the entries that are not lost themselves lack
	fixes     []*docFix
}

func (a *acceptance) run() error {
	if err := a.load(); err != nil {
		return err
	}
	if len(a.ls.unreadable) > 0 {
		for _, w := range a.ls.unreadable {
			a.tell(Loss{Action: LossLeave, Hash: w.hash, Refs: w.refNames(), Detail: w.detail})
		}
		return nil
	}
	if err := a.verifyOriginals(); err != nil {
		return err
	}
	if len(a.unreadOrg) > 0 {
		for _, u := range a.unreadOrg {
			a.tell(Loss{Action: LossLeave, Original: true, Hash: u.hash, Refs: mediaRefs(a.ls.originals[u.hash]), Detail: u.detail})
		}
		return nil
	}
	if err := a.refuseAllLost(); err != nil {
		return err
	}
	if err := a.plan(); err != nil {
		return err
	}
	a.decideMarks()
	if !a.o.Apply {
		for _, f := range a.fixes {
			for _, st := range f.steps {
				if st.loss.Action != LossLeave {
					a.tell(st.loss)
				}
			}
		}
		for _, op := range a.ops {
			if op.unmark {
				a.res.Unmarked++
			} else {
				a.tell(op.loss)
			}
		}
		a.tellLeft()
		return nil
	}
	if err := a.apply(); err != nil {
		return err
	}
	if err := a.applyMarks(); err != nil {
		return err
	}
	a.tellLeft()
	return nil
}

func (a *acceptance) tell(l Loss) {
	switch l.Action {
	case LossRevert:
		a.res.Reverted++
	case LossDelete:
		a.res.Deleted++
	case LossCopyRevision:
		a.res.Copied++
	case LossLeave:
		a.res.Left++
	case LossMark:
		if l.Original {
			a.res.Originals++
		} else {
			a.res.Objects++
		}
	}
	if a.told != nil {
		a.told(l)
	}
}

// tellLeft tells the things that are left in the documents.
func (a *acceptance) tellLeft() {
	for _, f := range a.fixes {
		for _, st := range f.steps {
			if st.loss.Action == LossLeave {
				a.tell(st.loss)
			}
		}
	}
}

// load reads, in one View, the walk of the store and the rows that the decisions need. Besides what the walk finds, it
// reads the current versions, and, if a revision is lost, the last revision of each entry that has one.
func (a *acceptance) load() error {
	a.missing, a.lostRevs, a.lostOrig = map[string]struct{}{}, map[string]struct{}{}, map[string]struct{}{}
	a.lostLast = map[string]string{}
	return a.s.View(a.ctx, func(t *Tx) error {
		ls, err := walkLost(a.ctx, t)
		if err != nil {
			return err
		}
		a.ls = ls
		if len(ls.unreadable) > 0 {
			return nil
		}
		for _, w := range ls.missing {
			a.missing[w.hash] = struct{}{}
			for _, p := range w.refs {
				if p.table == "revisions" {
					a.lostRevs[p.id] = struct{}{}
				}
			}
		}
		if err := t.b.allCurrent(func(v Version, err error) bool {
			if err == nil && v.Hash != "" && checkKey(v.Kind, v.ID) == nil {
				a.rows = append(a.rows, v)
			}
			return true
		}); err != nil {
			return err
		}
		if len(a.lostRevs) == 0 {
			return nil
		}
		var entry, last string
		done := func() {
			if _, lost := a.lostRevs[last]; lost && entry != "" {
				a.lostLast[entry] = last
			}
		}
		if err := t.b.allEntryRevisions(func(e string, _ int64, id string, err error) bool {
			if err != nil {
				return true
			}
			if e != entry {
				done()
				entry = e
			}
			last = id
			return true
		}); err != nil {
			return err
		}
		done()
		return nil
	})
}

// verifyOriginals reads the originals that the media documents point at, in the order of their hashes, as Recover does,
// outside a View, and finds those that the store lacks or has with other data (lost), and those that it cannot read for
// another reason.
func (a *acceptance) verifyOriginals() error {
	a.origOf = map[mediaVersion]string{}
	for _, hash := range slices.Sorted(maps.Keys(a.ls.originals)) {
		if err := a.ctx.Err(); err != nil {
			return err
		}
		for _, v := range a.ls.originals[hash] {
			a.origOf[v] = hash
		}
		err := a.s.call("acceptLoss:verifyOriginal")
		if err == nil {
			err = a.s.verifyOriginal(a.ctx, hash)
		}
		switch {
		case err == nil:
			if a.ls.marks.hasHash(true, hash) {
				a.staleOrig = append(a.staleOrig, hash)
			}
		case unchecked(err):
			return err
		case originalGone(err):
			a.lostOrig[hash] = struct{}{}
		default:
			a.unreadOrg = append(a.unreadOrg, unreadableOriginal{hash, err.Error()})
		}
	}
	return nil
}

// refuseAllLost fails with ErrAllOriginalsLost if the current media point at originals, and every one is lost, unless the
// options let it go on.
func (a *acceptance) refuseAllLost() error {
	if a.o.AllOriginalsLost {
		return nil
	}
	pointed := map[string]struct{}{}
	for _, v := range a.rows {
		if v.Kind != content.RefMedia {
			continue
		}
		if hash := a.origOf[mediaVersion{v.ID, v.Seq}]; hash != "" {
			pointed[hash] = struct{}{}
		}
	}
	for hash := range pointed {
		if _, lost := a.lostOrig[hash]; !lost {
			return nil
		}
	}
	switch len(pointed) {
	case 0:
		return nil
	case 1:
		return fmt.Errorf("%w (1 original)", ErrAllOriginalsLost)
	}
	return fmt.Errorf("%w (%d originals)", ErrAllOriginalsLost, len(pointed))
}

// plan decides, in one View, what to do for each current document that lacks something, in the order of the documents.
func (a *acceptance) plan() error {
	return a.s.View(a.ctx, func(t *Tx) error {
		if err := a.readEntries(t); err != nil {
			return err
		}
		for _, v := range a.rows {
			if err := a.ctx.Err(); err != nil {
				return err
			}
			why := a.lacks(v)
			var last string
			if v.Kind == content.RefEntry {
				last = a.lostLast[v.ID]
			}
			if why.reason == "" && last == "" {
				continue
			}
			f, err := a.fix(t, v, why, last)
			if err != nil {
				return err
			}
			a.fixes = append(a.fixes, f)
		}
		return nil
	})
}

// lacks returns what the current version v needs and the store lacks, or nothing.
func (a *acceptance) lacks(v Version) lack {
	if _, lost := a.missing[v.Hash]; lost {
		return lack{reason: LossReasonVersion}
	}
	if v.Kind == content.RefEntry {
		return a.entryWhy[v.ID]
	}
	if v.Kind == content.RefMedia {
		if hash := a.origOf[mediaVersion{v.ID, v.Seq}]; hash != "" {
			if _, lost := a.lostOrig[hash]; lost {
				return lack{reason: LossReasonOriginal, ref: hash}
			}
		}
	}
	return lack{}
}

// readEntries finds the entries whose objects the store has, and whose published or scheduled revision it lacks. It reads
// the objects of the entries in windows, and only if a revision is lost.
func (a *acceptance) readEntries(t *Tx) error {
	a.entryWhy = map[string]lack{}
	if len(a.lostRevs) == 0 {
		return nil
	}
	var entries []Version
	for _, v := range a.rows {
		if _, lost := a.missing[v.Hash]; v.Kind == content.RefEntry && !lost {
			entries = append(entries, v)
		}
	}
	lostRev := func(id string) bool {
		_, lost := a.lostRevs[id]
		return lost
	}
	for len(entries) > 0 {
		if err := a.ctx.Err(); err != nil {
			return err
		}
		chunk := entries[:min(chunkSize, len(entries))]
		entries = entries[len(chunk):]
		hashes := make([]string, len(chunk))
		for i, v := range chunk {
			hashes[i] = v.Hash
		}
		// A hint: what it could not read, the read below reads again and reports.
		if err := t.b.preloadObjects(hashes); unchecked(err) {
			return err
		}
		for _, v := range chunk {
			data, ok, err := t.b.object(v.Hash)
			if err == nil && !ok {
				err = notFoundError("object " + v.Hash)
			}
			if err == nil {
				err = verify(v.Hash, data)
			}
			if err != nil {
				return err
			}
			doc, err := checkData(content.RefEntry, v.ID, data)
			e, isEntry := doc.(*content.Entry)
			switch {
			case err != nil || !isEntry:
			case lostRev(e.PublishedRevision):
				a.entryWhy[v.ID] = lack{LossReasonPublishedRevision, e.PublishedRevision}
			case lostRev(e.ScheduledRevision):
				a.entryWhy[v.ID] = lack{LossReasonScheduledRevision, e.ScheduledRevision}
			}
		}
		t.b.forget()
	}
	return nil
}

// fix decides what to do for the current version cur of a document, which lacks why, and whose last revision, last, is
// lost if it is not "".
func (a *acceptance) fix(t *Tx, cur Version, why lack, last string) (*docFix, error) {
	f := &docFix{cur: cur}
	if why.reason != "" {
		st, err := a.earlier(t, cur, why)
		if err != nil {
			return nil, err
		}
		f.steps = append(f.steps, st)
	}
	if last != "" && (len(f.steps) == 0 || f.steps[0].loss.Action != LossDelete) {
		st, ok, err := a.copyOf(t, cur, last)
		if err != nil {
			return nil, err
		}
		if ok {
			f.steps = append(f.steps, st)
		} else {
			// No revision can be read, so the entry has nothing to show: it is deleted for that, whatever else it lacks.
			loss := Loss{Action: LossDelete, Kind: cur.Kind, ID: cur.ID, Reason: LossReasonLatestRevision, LostSeq: cur.Seq, LostRef: last}
			f.steps = []lossStep{{loss: loss, by: cur.SavedBy}}
		}
	}
	for _, st := range f.steps {
		if st.loss.Action != LossLeave && content.CheckID(content.RefUser, st.by) != nil {
			return nil, fmt.Errorf("%s: the user that saved what is to be saved again is not a user ID", docLabel(cur.Kind, cur.ID))
		}
	}
	return f, nil
}

// earlier decides what to do for the current version cur of a document that lacks why: it looks for the newest earlier
// version that can be used, and stops at a deletion.
func (a *acceptance) earlier(t *Tx, cur Version, why lack) (lossStep, error) {
	base := Loss{Kind: cur.Kind, ID: cur.ID, Reason: why.reason, LostSeq: cur.Seq, LostRef: why.ref}
	versions, err := t.History(cur.Kind, cur.ID)
	if err != nil {
		return lossStep{}, err
	}
	for _, v := range slices.Backward(versions) {
		if v.Seq >= cur.Seq {
			continue
		}
		if v.Hash == "" {
			break
		}
		ok, size, err := a.whole(t, v)
		if err != nil {
			return lossStep{}, err
		}
		if ok {
			base.Action, base.From = LossRevert, v.Seq
			return lossStep{loss: base, by: v.SavedBy, hash: v.Hash, size: size}, nil
		}
	}
	if cur.Kind == SettingsKind {
		base.Action, base.Detail = LossLeave, noEarlierVersion
		return lossStep{loss: base}, nil
	}
	base.Action = LossDelete
	return lossStep{loss: base, by: cur.SavedBy}, nil
}

// whole reports whether the version v can be saved again: its object can be read and decodes, and what it needs is not
// lost, which is the original of a medium and the published and the scheduled revision of an entry. It returns the size
// of the data of the version.
func (a *acceptance) whole(t *Tx, v Version) (bool, int64, error) {
	if _, lost := a.missing[v.Hash]; lost {
		return false, 0, nil
	}
	data, err := t.Object(v.Hash)
	if err != nil {
		return false, 0, err
	}
	doc, err := checkData(v.Kind, v.ID, data)
	if err != nil {
		return false, 0, nil
	}
	switch d := doc.(type) {
	case *content.Entry:
		for _, id := range []string{d.PublishedRevision, d.ScheduledRevision} {
			if _, lost := a.lostRevs[id]; lost {
				return false, 0, nil
			}
		}
	case *content.Media:
		if _, lost := a.lostOrig[d.Hash]; lost {
			return false, 0, nil
		}
	}
	return true, int64(len(data)), nil
}

// copyOf finds the newest revision of the entry cur whose object can be read and decodes, to be copied in place of its
// last revision, last, which is lost.
func (a *acceptance) copyOf(t *Tx, cur Version, last string) (lossStep, bool, error) {
	revs, err := t.Revisions(cur.ID)
	if err != nil {
		return lossStep{}, false, err
	}
	for _, r := range slices.Backward(revs) {
		if _, lost := a.lostRevs[r.ID]; lost {
			continue
		}
		full, err := t.Revision(r.ID)
		if err != nil {
			return lossStep{}, false, err
		}
		if _, err := decodeRevisionData(r.ID, full.Data); err != nil {
			continue
		}
		l := Loss{Action: LossCopyRevision, Kind: cur.Kind, ID: cur.ID, Reason: LossReasonLatestRevision, LostRef: last, FromRevision: r.ID}
		return lossStep{loss: l, by: r.SavedBy, size: int64(len(full.Data))}, true, nil
	}
	return lossStep{}, false, nil
}

// apply writes the documents in the order that plan has found them, in commits of at most recoverBatch bytes of data, each
// document counting fixOverhead more, and at most fixBatch documents, and tells what each commit has done. The first document
// of a commit is always in it. A commit that the daemon refuses as too large is written as two, of the first half of its
// documents and then the rest, as often as it takes: fixOverhead is a guess at the rows of a document, which may be more.
func (a *acceptance) apply() error {
	var batch []*docFix
	var size int64
	for _, f := range a.fixes {
		if f.steps[0].loss.Action == LossLeave {
			continue
		}
		n := f.size() + fixOverhead
		if len(batch) > 0 && (size+n > recoverBatch || len(batch) >= fixBatch) {
			if err := a.commit(batch); err != nil {
				return err
			}
			batch, size = nil, 0
		}
		batch = append(batch, f)
		size += n
	}
	if len(batch) > 0 {
		return a.commit(batch)
	}
	return nil
}

func (a *acceptance) commit(batch []*docFix) error {
	err := a.s.Update(a.ctx, func(t *Tx) error {
		for _, f := range batch {
			if err := a.write(t, f); err != nil {
				return err
			}
		}
		return nil
	})
	if errors.Is(err, dbclient.ErrTooLarge) && len(batch) > 1 {
		half := len(batch) / 2
		if err := a.commit(batch[:half]); err != nil {
			return err
		}
		return a.commit(batch[half:])
	}
	if err != nil {
		return err
	}
	for _, f := range batch {
		for _, st := range f.steps {
			a.tell(st.loss)
		}
	}
	return nil
}

// write saves the steps of f in t, with the record store.revert. The revision is added before the version is saved, so that
// the index finds the last revision of the entry whichever it had.
func (a *acceptance) write(t *Tx, f *docFix) error {
	cur, err := t.current(f.cur.Kind, f.cur.ID)
	if err != nil {
		return err
	}
	if cur.Seq != f.cur.Seq {
		return fmt.Errorf("%s: it has changed since AcceptLoss read it", docLabel(f.cur.Kind, f.cur.ID))
	}
	var after audit.Version
	var revision string
	for i := range f.steps {
		st := &f.steps[i]
		if st.loss.Action != LossCopyRevision {
			continue
		}
		r, err := t.Revision(st.loss.FromRevision)
		if err != nil {
			return err
		}
		id, err := a.o.IDs.NewID(content.RefRevision, a.s.now())
		if err != nil {
			return err
		}
		if _, err := t.AddRevision(f.cur.ID, id, r.Data, st.by); err != nil {
			return err
		}
		st.loss.Revision, revision = id, id
	}
	for i := range f.steps {
		st := &f.steps[i]
		switch st.loss.Action {
		case LossRevert:
			data, err := t.Object(st.hash)
			if err != nil {
				return err
			}
			v, err := t.Put(f.cur.Kind, f.cur.ID, data, st.by)
			if err != nil {
				return err
			}
			st.loss.Seq, after = v.Seq, audit.Version{Seq: v.Seq, Hash: v.Hash}
		case LossDelete:
			v, err := t.Delete(f.cur.Kind, f.cur.ID, st.by)
			if err != nil {
				return err
			}
			st.loss.Seq, after = v.Seq, audit.Version{Seq: v.Seq}
		case LossCopyRevision, LossLeave, LossMark:
		}
	}
	first := f.steps[0].loss
	detail := map[string]string{"lost": string(first.Reason)}
	if first.Action == LossRevert {
		detail["from"] = strconv.FormatInt(first.From, 10)
	}
	for _, st := range f.steps {
		if st.loss.Action == LossCopyRevision {
			detail["fromRevision"] = st.loss.FromRevision
		}
	}
	return t.Record(audit.Record{
		Log: audit.ActivityLog, Actor: audit.System, Action: audit.StoreRevert, Changed: true,
		Target: audit.Target{Kind: string(f.cur.Kind), ID: f.cur.ID},
		Before: audit.Version{Seq: f.cur.Seq, Hash: f.cur.Hash}, After: after, Revision: revision, Detail: detail,
	})
}

// markOp is a row of the table lost that AcceptLoss writes: the mark of a lost object or original, or the removal of the mark
// of one that the store has again.
type markOp struct {
	unmark   bool
	original bool
	sum      [sha256.Size]byte
	loss     Loss // the LossMark that a mark tells
}

// decideMarks finds the rows of lost to write: the marks of the objects that the store lacks and of the originals that it
// lacks or has damaged, and are not marked yet, and then the removal of the marks of what it has again. The hash of an
// object that a document that is left needs, which Check goes on to report, is not marked.
func (a *acceptance) decideMarks() {
	left := map[string]struct{}{}
	for _, f := range a.fixes {
		if f.steps[0].loss.Action == LossLeave {
			left[f.cur.Hash] = struct{}{}
		}
	}
	for _, w := range a.ls.missing {
		if _, ok := left[w.hash]; ok || w.marked {
			continue
		}
		a.ops = append(a.ops, markOp{sum: w.sum, loss: Loss{Action: LossMark, Hash: w.hash, Refs: w.refNames()}})
	}
	for _, hash := range slices.Sorted(maps.Keys(a.lostOrig)) {
		sum, err := digest(hash)
		if err != nil || a.ls.marks.has(true, sum) {
			continue
		}
		a.ops = append(a.ops, markOp{original: true, sum: sum,
			loss: Loss{Action: LossMark, Original: true, Hash: hash, Refs: mediaRefs(a.ls.originals[hash])}})
	}
	for _, sum := range a.ls.stale {
		a.ops = append(a.ops, markOp{unmark: true, sum: sum})
	}
	for _, hash := range a.staleOrig {
		if sum, err := digest(hash); err == nil {
			a.ops = append(a.ops, markOp{unmark: true, original: true, sum: sum})
		}
	}
}

// applyMarks writes the rows of lost in Updates of at most markBatch rows, and tells the marks after their commit.
func (a *acceptance) applyMarks() error {
	for len(a.ops) > 0 {
		ops := a.ops[:min(markBatch, len(a.ops))]
		a.ops = a.ops[len(ops):]
		var objects, originals, unmarked int
		err := a.s.Update(a.ctx, func(t *Tx) error {
			objects, originals, unmarked = 0, 0, 0
			for _, op := range ops {
				var err error
				switch {
				case op.unmark:
					err = t.unmarkAccepted(op.original, op.sum)
					unmarked++
				case op.original:
					err = t.markAccepted(true, op.sum)
					originals++
				default:
					err = t.markAccepted(false, op.sum)
					objects++
				}
				if err != nil {
					return err
				}
			}
			return t.Record(audit.Record{
				Log: audit.ActivityLog, Actor: audit.System, Action: audit.StoreAcceptLoss, Changed: true,
				Detail: map[string]string{
					"objects": strconv.Itoa(objects), "originals": strconv.Itoa(originals), "unmarked": strconv.Itoa(unmarked),
				},
			})
		})
		if err != nil {
			return err
		}
		for _, op := range ops {
			if op.unmark {
				a.res.Unmarked++
			} else {
				a.tell(op.loss)
			}
		}
	}
	return nil
}
