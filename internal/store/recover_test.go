package store

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/WhiteRoomLab/whiteroom/internal/audit"
	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/dbclient"
	"github.com/WhiteRoomLab/whiteroom/internal/dbmaint"
	"github.com/WhiteRoomLab/whiteroom/internal/dbserver"
	"github.com/WhiteRoomLab/whiteroom/internal/dbwire"
	"github.com/WhiteRoomLab/whiteroom/internal/logdb"
)

// The tests of Recover damage the data directory of a store that has been closed, as the issue does, repair it with
// whiteroom-db repair (dbmaint.Repair), and restore what is lost from a copy of the directory that was made before.

// thing is an object or an original of a fixture: its hash, and what points at it.
type thing struct {
	hash string
	refs []string
}

// recoverFixture is a data directory with a history, closed, and a copy of it.
type recoverFixture struct {
	dir, copy string

	termNow, termBefore, revision, medium thing // objects
	origX, origOld, origNew               thing // originals
}

// newRecoverFixture makes the store of fillChecked and fillHistory, with three more versions of a term, closes it and
// copies its data directory. later, if it is not nil, changes the store after the copy.
func newRecoverFixture(t *testing.T, later func(t *testing.T, s *Store)) *recoverFixture {
	t.Helper()
	f := &recoverFixture{dir: filepath.Join(t.TempDir(), "data")}
	s, err := create(f.dir, repairOptions())
	if err != nil {
		t.Fatal(err)
	}
	fillChecked(t, s)
	fillHistory(t, s)
	for i := range 3 {
		repairPut(t, s, content.RefTerm, termID, jsonf(`{"schemaVersion": 1, "id": %q, "slug": "s%d", "parent": %q}`, termID, i, term2))
	}
	view(t, s, func(tx *Tx) error {
		terms, err := tx.History(content.RefTerm, termID)
		if err != nil {
			return err
		}
		now, before := terms[len(terms)-1], terms[len(terms)-2]
		f.termNow = thing{now.Hash, []string{fmt.Sprintf("history term %s version %d", termID, now.Seq), "documents term " + termID}}
		f.termBefore = thing{before.Hash, []string{fmt.Sprintf("history term %s version %d", termID, before.Seq)}}
		rev, err := tx.Revision(revisionID)
		if err != nil {
			return err
		}
		f.revision = thing{rev.Hash, []string{"revisions " + revisionID}}
		doc, err := tx.Document(content.RefMedia, mediaID)
		if err != nil {
			return err
		}
		f.medium = thing{doc.Hash, []string{fmt.Sprintf("history media %s version %d", mediaID, doc.Seq), "documents media " + mediaID}}
		f.origX = thing{sum([]byte("x")), []string{fmt.Sprintf("media %s version %d", mediaID, doc.Seq)}}
		media, err := tx.History(content.RefMedia, medium3)
		if err != nil {
			return err
		}
		f.origOld = thing{sum([]byte("old original")), []string{fmt.Sprintf("media %s version %d", medium3, media[0].Seq)}}
		f.origNew = thing{sum([]byte("new original")), []string{fmt.Sprintf("media %s version %d", medium3, media[1].Seq)}}
		return nil
	})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	f.copy = repairCopy(t, f.dir)
	if later != nil {
		s, err := open(f.dir, repairOptions())
		if err != nil {
			t.Fatal(err)
		}
		later(t, s)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

// objectPath returns the path of the file of the object hash in the data directory dir.
func objectPath(dir, hash string) string {
	digits := strings.TrimPrefix(hash, "sha256:")
	return filepath.Join(dir, "logdb", "objects", digits[:2], digits)
}

// loseObject removes the file of the object hash from dir.
func loseObject(t *testing.T, dir, hash string) {
	t.Helper()
	p := objectPath(dir, hash)
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("the object %s has no file: %v", hash, err)
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
}

// changeObject flips the last byte of the file of the object hash in dir.
func changeObject(t *testing.T, dir, hash string) {
	t.Helper()
	b, err := os.ReadFile(objectPath(dir, hash))
	if err != nil {
		t.Fatalf("the object %s has no file: %v", hash, err)
	}
	b[len(b)-1] ^= 1
	writeFile(t, objectPath(dir, hash), b)
}

// loseOriginal removes the original hash from dir.
func loseOriginal(t *testing.T, dir, hash string) {
	t.Helper()
	if err := os.Remove(originalPath(dir, hash)); err != nil {
		t.Fatal(err)
	}
}

// changeOriginal gives the original hash of dir other data.
func changeOriginal(t *testing.T, dir, hash string) {
	t.Helper()
	writeFile(t, originalPath(dir, hash), []byte("other data"))
}

// repair repairs the data directory of f, which must drop wantDropped objects and nothing else.
func (f *recoverFixture) repair(t *testing.T, wantDropped int) {
	t.Helper()
	rep, _, _ := repairOf(t, f.dir, dbmaint.RepairOptions{})
	if len(rep.Plan.Objects) != wantDropped || len(rep.Plan.Spans) != 0 || len(rep.Holes) != 0 {
		t.Fatalf("the repair = %+v, want %d objects dropped and nothing else", rep.Plan, wantDropped)
	}
}

// repairedStore repairs the data directory of f and opens it as its writer, with the copy as a reader. It returns what
// whiteroom doctor finds before Recover.
func (f *recoverFixture) repairedStore(t *testing.T, wantDropped int) (s, from *Store, problems []string) {
	t.Helper()
	f.repair(t, wantDropped)
	s, _, problems = mendedOpen(t, f.dir, 0)
	return s, f.reader(t), problems
}

// reader opens the copy of f to read.
func (f *recoverFixture) reader(t *testing.T) *Store {
	t.Helper()
	from, err := openLogReader(f.copy, repairOptions())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = from.Close() })
	return from
}

// recoverOf calls Recover of s from from, and returns what it tells, which must not be an error.
func recoverOf(t *testing.T, s, from *Store) (RecoverResult, []Lost) {
	t.Helper()
	res, got, err := tryRecover(t.Context(), s, from)
	if err != nil {
		t.Fatalf("Recover() = %v", err)
	}
	return res, got
}

func tryRecover(ctx context.Context, s, from *Store) (RecoverResult, []Lost, error) {
	var got []Lost
	res, err := s.Recover(ctx, from, func(l Lost) { got = append(got, l) })
	return res, got, err
}

func (f *recoverFixture) lost(th thing, original bool, state RecoverState) Lost {
	return Lost{Original: original, Hash: th.hash, Refs: th.refs, State: state}
}

// byHash sorts the things by their hashes.
func byHash(ths ...thing) []thing {
	return slices.SortedFunc(slices.Values(ths), func(a, b thing) int { return strings.Compare(a.hash, b.hash) })
}

// wantLost checks that got is want, in this order.
func wantLost(t *testing.T, what string, got []Lost, want ...Lost) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s: Recover told %d things, want %d:\ngot  %+v\nwant %+v", what, len(got), len(want), got, want)
		return
	}
	for i := range got {
		g, w := got[i], want[i]
		// The detail is checked where it matters.
		if g.Original != w.Original || g.Hash != w.Hash || g.State != w.State || !slices.Equal(g.Refs, w.Refs) {
			t.Errorf("%s: Recover told %+v at %d, want %+v", what, g, i, w)
		}
	}
}

// recordsOfRecover returns the records store.recover of the activity log of s.
func recordsOfRecover(t *testing.T, s *Store) []audit.Record {
	t.Helper()
	return readFiltered(t, s, audit.Filter{Action: string(audit.StoreRecover)})
}

// wantRecord checks that the record r is the system's store.recover with the detail, and no target, which is changed if it
// has objects.
func wantRecord(t *testing.T, r audit.Record, objects int, originals string) {
	t.Helper()
	wantChangedRecord(t, r, objects, originals, objects > 0)
}

// wantChangedRecord checks what wantRecord does, with changed for a commit that writes something besides the record.
func wantChangedRecord(t *testing.T, r audit.Record, objects int, originals string, changed bool) {
	t.Helper()
	want := map[string]string{"objects": fmt.Sprint(objects)}
	if originals != "" {
		want["originals"] = originals
	}
	if r.Log != audit.ActivityLog || r.Actor != audit.System || r.Action != audit.StoreRecover || r.Target != (audit.Target{}) ||
		r.Changed != changed || !maps.Equal(r.Detail, want) {
		t.Errorf("the record is %+v, want the system's store.recover with the detail %v and changed %t", r, want, changed)
	}
}

func TestRecover(t *testing.T) {
	f := newRecoverFixture(t, nil)
	for _, h := range []string{f.termNow.hash, f.termBefore.hash, f.revision.hash, f.medium.hash} {
		loseObject(t, f.dir, h)
	}
	loseOriginal(t, f.dir, f.origX.hash)
	loseOriginal(t, f.dir, f.origOld.hash)
	s, from, was := f.repairedStore(t, 4)
	// whiteroom-db check finds an original with other data, which the repair does not mend: it is changed after it.
	changeOriginal(t, f.dir, f.origNew.hash)
	for _, area := range []string{"index: ", "history: ", "original: "} {
		if !slices.ContainsFunc(was, func(p string) bool { return strings.HasPrefix(p, area) }) {
			t.Errorf("whiteroom doctor finds %q before Recover, want a problem of %q", was, area)
		}
	}
	events := len(allEvents(t, s))

	res, got := recoverOf(t, s, from)
	if want := (RecoverResult{Objects: 4, Originals: 3}); res != want {
		t.Errorf("Recover() = %+v, want %+v", res, want)
	}
	var want []Lost
	for _, th := range byHash(f.origX, f.origOld, f.origNew) {
		want = append(want, f.lost(th, true, RecoverRestored))
	}
	for _, th := range byHash(f.termNow, f.termBefore, f.revision, f.medium) {
		want = append(want, f.lost(th, false, RecoverRestored))
	}
	wantLost(t, "the first Recover", got, want...)
	if problems, notes := doctorOf(t, s, f.dir, nil); len(problems) != 0 || len(holeNotes(notes)) != 0 {
		t.Errorf("whiteroom doctor finds %q, with the notes %q, after Recover, want nothing", problems, notes)
	}

	// One commit, with one record, which has the numbers, and which is the last record of the activity log.
	records := recordsOfRecover(t, s)
	if len(records) != 1 {
		t.Fatalf("the activity log has %d records store.recover, want 1", len(records))
	}
	wantRecord(t, records[0], 4, "3")
	activity := readFiltered(t, s, audit.Filter{Log: audit.ActivityLog})
	if last := activity[len(activity)-1]; last.N != records[0].N {
		t.Errorf("the last record of the activity log is %d, want store.recover, %d", last.N, records[0].N)
	}
	view(t, s, func(tx *Tx) error {
		if doc, err := tx.Document(content.RefTerm, termID); err != nil || sum(doc.Data) != f.termNow.hash {
			t.Errorf("Document(term) after Recover = %v, want the version that was lost", err)
		}
		return nil
	})

	// The second Recover finds nothing lost, and writes nothing.
	after := len(allEvents(t, s))
	res, got = recoverOf(t, s, from)
	if res != (RecoverResult{}) || len(got) != 0 || len(allEvents(t, s)) != after || len(recordsOfRecover(t, s)) != 1 {
		t.Errorf("the second Recover = %+v, told %+v, with %d events (%d before it), want nothing and no write", res, got,
			len(allEvents(t, s)), after)
	}
	if after <= events {
		t.Errorf("the first Recover wrote no event: %d events before it, %d after", events, after)
	}
}

func TestRecoverNotInCopy(t *testing.T) {
	var laterTerm, laterMedium thing
	var unknown Lost
	f := newRecoverFixture(t, func(t *testing.T, s *Store) {
		putOriginal(t, s, []byte("later original"))
		repairPut(t, s, content.RefTerm, termID, jsonf(`{"schemaVersion": 1, "id": %q, "slug": "later"}`, termID))
		repairPut(t, s, content.RefMedia, medium4, mediaJSON(medium4, []byte("later original")))
		view(t, s, func(tx *Tx) error {
			doc, err := tx.Document(content.RefTerm, termID)
			if err != nil {
				return err
			}
			laterTerm = thing{doc.Hash, []string{fmt.Sprintf("history term %s version %d", termID, doc.Seq), "documents term " + termID}}
			doc, err = tx.Document(content.RefMedia, medium4)
			if err != nil {
				return err
			}
			laterMedium = thing{doc.Hash, []string{fmt.Sprintf("history media %s version %d", medium4, doc.Seq), "documents media " + medium4}}
			unknown = Lost{Original: true, Refs: []string{fmt.Sprintf("media %s version %d", medium4, doc.Seq)}, State: RecoverUnknownOriginal}
			return nil
		})
	})
	loseObject(t, f.dir, laterTerm.hash)
	loseObject(t, f.dir, laterMedium.hash)
	loseObject(t, f.dir, f.revision.hash)
	loseOriginal(t, f.dir, sum([]byte("later original")))
	s, from, _ := f.repairedStore(t, 3)

	res, got := recoverOf(t, s, from)
	if want := (RecoverResult{Objects: 1, Left: 3}); res != want {
		t.Errorf("Recover() = %+v, want %+v", res, want)
	}
	// The object of the medium comes first, as it is read for the hash of its original, which stays unknown.
	wantLost(t, "the objects of the later versions", got,
		f.lost(laterMedium, false, RecoverNotInCopy), unknown, f.lost(laterTerm, false, RecoverNotInCopy), f.lost(f.revision, false, RecoverRestored))
	for _, l := range got[:3] {
		if l.Detail != "" {
			t.Errorf("Recover told the detail %q of a thing that is not in the copy, want none", l.Detail)
		}
	}

	// What is left is what whiteroom doctor finds, and no more.
	problems, _ := doctorOf(t, s, f.dir, nil)
	if len(problems) == 0 {
		t.Fatal("whiteroom doctor finds nothing, want what the copy does not have")
	}
	for _, p := range problems {
		if !strings.Contains(p, laterTerm.hash) && !strings.Contains(p, laterMedium.hash) || strings.Contains(p, f.revision.hash) {
			t.Errorf("whiteroom doctor finds %q after Recover, want only problems of the objects that are not in the copy", p)
		}
	}
	records := recordsOfRecover(t, s)
	if len(records) != 1 {
		t.Fatalf("the activity log has %d records store.recover, want 1", len(records))
	}
	wantRecord(t, records[0], 1, "0")

	// A second Recover tells them again, and writes nothing.
	events := len(allEvents(t, s))
	res, got = recoverOf(t, s, from)
	if want := (RecoverResult{Left: 3}); res != want || len(got) != 3 || len(allEvents(t, s)) != events {
		t.Errorf("the second Recover = %+v, told %d things, with %d events (%d before), want 3 left and no write", res, len(got),
			len(allEvents(t, s)), events)
	}
}

func TestRecoverOtherData(t *testing.T) {
	t.Run("an object", func(t *testing.T) {
		f := newRecoverFixture(t, nil)
		loseObject(t, f.dir, f.termBefore.hash)
		loseObject(t, f.dir, f.revision.hash)
		changeObject(t, f.copy, f.termBefore.hash)
		s, from, _ := f.repairedStore(t, 2)
		res, got := recoverOf(t, s, from)
		if want := (RecoverResult{Objects: 1, Left: 1}); res != want {
			t.Errorf("Recover() = %+v, want %+v", res, want)
		}
		wantLost(t, "an object with other data", got, f.lost(f.termBefore, false, RecoverOtherInCopy), f.lost(f.revision, false, RecoverRestored))
		if want := "the copy has other data for it: object " + f.termBefore.hash + ": the data has the hash sha256:"; len(got) > 0 && !strings.HasPrefix(got[0].Detail, want) {
			t.Errorf("Recover told the detail %q, want it to start with %q", got[0].Detail, want)
		}
		problems, _ := doctorOf(t, s, f.dir, nil)
		if len(problems) != 1 || !strings.Contains(problems[0], f.termBefore.hash) {
			t.Errorf("whiteroom doctor finds %q, want the one problem of the object that is left", problems)
		}
	})

	t.Run("an original", func(t *testing.T) {
		f := newRecoverFixture(t, nil)
		loseObject(t, f.dir, f.revision.hash)
		loseOriginal(t, f.dir, f.origOld.hash)
		changeOriginal(t, f.copy, f.origOld.hash)
		s, from, _ := f.repairedStore(t, 1)
		files := filepath.Join(f.dir, "files")
		before := repairBytes(t, files)
		if _, ok := before[strings.TrimPrefix(originalName(f.origOld.hash), "files/")]; ok {
			t.Fatalf("the store has the original %s, which the test has lost", f.origOld.hash)
		}

		res, got := recoverOf(t, s, from)
		if want := (RecoverResult{Objects: 1, Left: 1}); res != want {
			t.Errorf("Recover() = %+v, want %+v", res, want)
		}
		wantLost(t, "an original with other data", got, f.lost(f.origOld, true, RecoverOtherInCopy), f.lost(f.revision, false, RecoverRestored))
		if len(got) > 0 && !strings.Contains(got[0].Detail, "the data has the hash "+sum([]byte("other data"))) {
			t.Errorf("Recover told the detail %q, want the hash of the data of the copy", got[0].Detail)
		}
		// The daemon removes the file that it was writing when the request ends, which may be after Recover has returned.
		eventually(t, func() bool { return maps.Equal(repairBytes(t, files), before) }, "files/ is as it was before Recover")
		if problems, _ := doctorOf(t, s, f.dir, nil); len(problems) != 1 || !strings.HasPrefix(problems[0], "original: "+f.origOld.hash) {
			t.Errorf("whiteroom doctor finds %q, want the one problem of the original that is left", problems)
		}
		// The connection of the writer that the failed original ended is made again.
		repairPut(t, s, content.RefTerm, term3, jsonf(`{"schemaVersion": 1, "id": %q, "slug": "after"}`, term3))
		putOriginal(t, s, []byte("an original after the failure"))
	})
}

func TestRecoverCopyCannotRead(t *testing.T) {
	f := newRecoverFixture(t, nil)
	loseObject(t, f.dir, f.termBefore.hash)
	loseObject(t, f.dir, f.revision.hash)
	loseObject(t, f.copy, f.termBefore.hash)
	s, from, _ := f.repairedStore(t, 2)
	res, got := recoverOf(t, s, from)
	if want := (RecoverResult{Objects: 1, Left: 1}); res != want {
		t.Errorf("Recover() = %+v, want %+v", res, want)
	}
	wantLost(t, "an object that the copy cannot read", got, f.lost(f.termBefore, false, RecoverOtherInCopy), f.lost(f.revision, false, RecoverRestored))
	if len(got) > 0 && !strings.HasPrefix(got[0].Detail, "the copy cannot read it: ") {
		t.Errorf("Recover told the detail %q, want it to start with \"the copy cannot read it: \"", got[0].Detail)
	}
}

func TestRecoverOriginalNotInCopy(t *testing.T) {
	f := newRecoverFixture(t, nil)
	loseObject(t, f.dir, f.revision.hash)
	loseOriginal(t, f.dir, f.origX.hash)
	loseOriginal(t, f.copy, f.origX.hash)
	s, from, _ := f.repairedStore(t, 1)
	res, got := recoverOf(t, s, from)
	if want := (RecoverResult{Objects: 1, Left: 1}); res != want {
		t.Errorf("Recover() = %+v, want %+v", res, want)
	}
	wantLost(t, "an original that the copy does not have", got, f.lost(f.origX, true, RecoverNotInCopy), f.lost(f.revision, false, RecoverRestored))
	if problems, _ := doctorOf(t, s, f.dir, nil); len(problems) != 1 || !strings.HasPrefix(problems[0], "original: "+f.origX.hash) {
		t.Errorf("whiteroom doctor finds %q, want the one problem of the original that is left", problems)
	}
	if records := recordsOfRecover(t, s); len(records) != 1 {
		t.Errorf("the activity log has %d records store.recover, want 1", len(records))
	} else {
		wantRecord(t, records[0], 1, "0")
	}
}

func TestRecoverUnreadable(t *testing.T) {
	f := newRecoverFixture(t, nil)
	changeObject(t, f.dir, f.termNow.hash)
	s, err := open(f.dir, repairOptions())
	if err != nil {
		t.Fatal(err)
	}
	from := f.reader(t)
	events := len(allEvents(t, s))

	// The engine has the object in its state, and Recover does not touch it.
	res, got := recoverOf(t, s, from)
	if want := (RecoverResult{Left: 1}); res != want {
		t.Errorf("Recover() before the repair = %+v, want %+v", res, want)
	}
	wantLost(t, "before the repair", got, f.lost(f.termNow, false, RecoverUnreadable))
	if len(got) == 1 && !strings.Contains(got[0].Detail, "the data has the hash") {
		t.Errorf("Recover told the detail %q, want why the store cannot read it", got[0].Detail)
	}
	if len(allEvents(t, s)) != events || len(recordsOfRecover(t, s)) != 0 {
		t.Errorf("Recover wrote an event (%d, was %d) or a record before the repair, want nothing", len(allEvents(t, s)), events)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// After the repair, which drops the object, it restores it.
	rep, _, _ := repairOf(t, f.dir, dbmaint.RepairOptions{})
	if len(rep.Plan.Objects) != 1 {
		t.Fatalf("the repair = %+v, want one object dropped", rep.Plan)
	}
	s, _, _ = mendedOpen(t, f.dir, 0)
	res, got = recoverOf(t, s, from)
	if want := (RecoverResult{Objects: 1}); res != want {
		t.Errorf("Recover() after the repair = %+v, want %+v", res, want)
	}
	wantLost(t, "after the repair", got, f.lost(f.termNow, false, RecoverRestored))
	if problems, _ := doctorOf(t, s, f.dir, nil); len(problems) != 0 {
		t.Errorf("whiteroom doctor finds %q after Recover, want nothing", problems)
	}
	if records := recordsOfRecover(t, s); len(records) != 1 {
		t.Errorf("the activity log has %d records store.recover, want 1", len(records))
	} else {
		wantRecord(t, records[0], 1, "0")
	}
}

// TestRecoverOriginals checks that originals alone are restored with one record that has no object, and that a store that
// has lost nothing gets no record.
func TestRecoverOriginals(t *testing.T) {
	f := newRecoverFixture(t, nil)
	loseOriginal(t, f.dir, f.origX.hash)
	changeOriginal(t, f.dir, f.origNew.hash)
	s, err := open(f.dir, repairOptions())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	from := f.reader(t)
	if problems, _ := doctorOf(t, s, f.dir, nil); len(problems) != 2 {
		t.Fatalf("whiteroom doctor finds %q, want the two originals", problems)
	}
	res, got := recoverOf(t, s, from)
	if want := (RecoverResult{Originals: 2}); res != want {
		t.Errorf("Recover() = %+v, want %+v", res, want)
	}
	var want []Lost
	for _, th := range byHash(f.origX, f.origNew) {
		want = append(want, f.lost(th, true, RecoverRestored))
	}
	wantLost(t, "the originals", got, want...)
	if problems, _ := doctorOf(t, s, f.dir, nil); len(problems) != 0 {
		t.Errorf("whiteroom doctor finds %q after Recover, want nothing", problems)
	}
	records := recordsOfRecover(t, s)
	if len(records) != 1 {
		t.Fatalf("the activity log has %d records store.recover, want 1", len(records))
	}
	wantRecord(t, records[0], 0, "2")

	events := len(allEvents(t, s))
	if res, got := recoverOf(t, s, from); res != (RecoverResult{}) || len(got) != 0 || len(allEvents(t, s)) != events {
		t.Errorf("Recover() of a store that has lost nothing = %+v, told %+v, with %d events (%d before), want nothing and no write",
			res, got, len(allEvents(t, s)), events)
	}
}

func TestRecoverInline(t *testing.T) {
	o := options{log: &logdb.Options{Placement: logdb.Inline, SegmentBytes: 1024, WriterWait: writerWait, SyncCheckpoints: true},
		now: func() time.Time { return testTime }}
	dir := filepath.Join(t.TempDir(), "data")
	s, err := create(dir, o)
	if err != nil {
		t.Fatal(err)
	}
	fillChecked(t, s)
	repairPut(t, s, content.RefTerm, termID, jsonf(`{"schemaVersion": 1, "id": %q, "slug": "x"}`, termID))
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	copyDir := repairCopy(t, dir)
	want := docJSON(content.RefMedia, medium2)
	found := false
	for _, p := range repairSegments(t, dir) {
		b, _ := os.ReadFile(p)
		if i := strings.Index(string(b), string(want)); i >= 0 {
			b[i+len(want)-3] ^= 1
			writeFile(t, p, b)
			found = true
			break
		}
	}
	if !found {
		t.Fatal("no inline object")
	}
	rep, err := dbmaint.Repair(t.Context(), dir, dbserver.Options{Log: *o.log},
		dbmaint.RepairOptions{Apply: true, Keep: filepath.Join(t.TempDir(), "keep")})
	if err != nil || !rep.Applied || len(rep.Plan.Objects) == 0 {
		t.Fatalf("Repair() = %+v, %v, want the inline object dropped", rep, err)
	}
	s, err = open(dir, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	from, err := openLogReader(copyDir, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = from.Close() })
	if problems, _ := doctorOf(t, s, dir, nil); len(problems) != 1 || !strings.HasPrefix(problems[0], "history: ") {
		t.Fatalf("whiteroom doctor finds %q before Recover, want the row of the history that points at the dropped object", problems)
	}
	res, got := recoverOf(t, s, from)
	if res.Objects != 1 || res.Originals != 0 || res.Left != 0 || len(got) != 1 || got[0].Hash != sum(want) || got[0].State != RecoverRestored {
		t.Errorf("Recover() = %+v, told %+v, want the object %s restored", res, got, sum(want))
	}
	problems, notes := doctorOf(t, s, dir, nil)
	if len(problems) != 0 || len(holeNotes(notes)) != 1 {
		t.Errorf("whiteroom doctor finds %q, with the notes %q, after Recover, want nothing but the note of the hole", problems, notes)
	}
}

// TestRecoverBatches checks that the objects are committed in batches of recoverBatch bytes at most, one record each, and
// that the numbers of the originals are in the first record alone.
func TestRecoverBatches(t *testing.T) {
	defer func(n int64) { recoverBatch = n }(recoverBatch)
	recoverBatch = 1
	f := newRecoverFixture(t, nil)
	for _, h := range []string{f.termNow.hash, f.termBefore.hash, f.revision.hash, f.medium.hash} {
		loseObject(t, f.dir, h)
	}
	loseOriginal(t, f.dir, f.origX.hash)
	s, from, _ := f.repairedStore(t, 4)
	res, got := recoverOf(t, s, from)
	if want := (RecoverResult{Objects: 4, Originals: 1}); res != want {
		t.Errorf("Recover() = %+v, want %+v", res, want)
	}
	want := []Lost{f.lost(f.origX, true, RecoverRestored)}
	for _, th := range byHash(f.termNow, f.termBefore, f.revision, f.medium) {
		want = append(want, f.lost(th, false, RecoverRestored))
	}
	wantLost(t, "the batches", got, want...)
	records := recordsOfRecover(t, s)
	if len(records) != 4 {
		t.Fatalf("the activity log has %d records store.recover, want 4", len(records))
	}
	for i, r := range records {
		if i == 0 {
			wantRecord(t, r, 1, "1")
		} else {
			wantRecord(t, r, 1, "")
		}
	}
	if problems, _ := doctorOf(t, s, f.dir, nil); len(problems) != 0 {
		t.Errorf("whiteroom doctor finds %q after Recover, want nothing", problems)
	}
}

// TestRecoverBatchBoundary checks that objects that fill recoverBatch exactly are committed together, and that the next
// one makes a commit of its own.
func TestRecoverBatchBoundary(t *testing.T) {
	defer func(n int64) { recoverBatch = n }(recoverBatch)
	f := newRecoverFixture(t, nil)
	order := byHash(f.termNow, f.termBefore, f.revision, f.medium)
	sizes := make([]int, len(order))
	copied := f.reader(t)
	for i, th := range order {
		view(t, copied, func(tx *Tx) error {
			data, ok, err := tx.b.object(th.hash)
			if err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("the copy does not have the object %s", th.hash)
			}
			sizes[i] = len(data)
			return nil
		})
		loseObject(t, f.dir, th.hash)
	}
	recoverBatch = int64(sizes[0] + sizes[1])
	var want []int
	for i, size := 0, 0; i < len(sizes); i++ {
		if size > 0 && int64(size+sizes[i]) > recoverBatch {
			size = 0
		}
		if size == 0 {
			want = append(want, 0)
		}
		want[len(want)-1]++
		size += sizes[i]
	}
	if want[0] != 2 || len(want) < 2 {
		t.Fatalf("the sizes %v of the objects make the commits %v, want the first with two objects and a second", sizes, want)
	}
	s, from, _ := f.repairedStore(t, 4)
	recoverOf(t, s, from)
	var got []int
	for _, r := range recordsOfRecover(t, s) {
		n, _ := strconv.Atoi(r.Detail["objects"])
		got = append(got, n)
	}
	if !slices.Equal(got, want) {
		t.Errorf("the commits of Recover have %v objects, want %v for the sizes %v and recoverBatch %d", got, want, sizes, recoverBatch)
	}
}

// TestRecoverWindows checks that Recover commits the objects as it reads them, and does not read the objects of a window of the
// copy, or all of them, before it commits: with a small recoverBatch, an object that the copy cannot give is told after the
// commits of the objects that come before it, in the first window and across the end of a window.
func TestRecoverWindows(t *testing.T) {
	defer func(n int64) { recoverBatch = n }(recoverBatch)
	f := &recoverFixture{dir: filepath.Join(t.TempDir(), "data")}
	s, err := create(f.dir, repairOptions())
	if err != nil {
		t.Fatal(err)
	}
	fillChecked(t, s)
	for i := range chunkSize + 20 {
		repairPut(t, s, content.RefTerm, termID, jsonf(`{"schemaVersion": 1, "id": %q, "slug": "w%d", "parent": %q}`, termID, i, term2))
	}
	var hashes []string
	view(t, s, func(tx *Tx) error {
		versions, err := tx.History(content.RefTerm, termID)
		for _, v := range versions {
			hashes = append(hashes, v.Hash)
		}
		return err
	})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	f.copy = repairCopy(t, f.dir)
	slices.Sort(hashes)
	if len(hashes) <= chunkSize+1 {
		t.Fatalf("the term has %d objects, want more than a window of %d", len(hashes), chunkSize)
	}
	sizes := make([]int64, len(hashes))
	var total int64
	copied, err := openLogReader(f.copy, repairOptions())
	if err != nil {
		t.Fatal(err)
	}
	view(t, copied, func(tx *Tx) error {
		for i, h := range hashes {
			data, ok, err := tx.b.object(h)
			if err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("the copy does not have the object %s", h)
			}
			sizes[i] = int64(len(data))
			total += sizes[i]
		}
		return nil
	})
	if err := copied.Close(); err != nil {
		t.Fatal(err)
	}
	for _, h := range hashes {
		loseObject(t, f.dir, h)
	}
	// What the copy cannot read: one of the first window, its last, the first of the second, and the last of all.
	refused := map[int]bool{5: true, chunkSize - 1: true, chunkSize: true, len(hashes) - 1: true}
	for i := range refused {
		loseObject(t, f.copy, hashes[i])
	}
	recoverBatch = 7 * total / int64(len(hashes))

	type told struct {
		hash  string
		state RecoverState
	}
	var want []told
	var commits, staged []int
	var size int64
	flush := func() {
		for _, i := range staged {
			want = append(want, told{hashes[i], RecoverRestored})
		}
		commits = append(commits, len(staged))
		staged, size = nil, 0
	}
	for i, h := range hashes {
		if refused[i] {
			want = append(want, told{h, RecoverOtherInCopy})
			continue
		}
		if len(staged) > 0 && size+sizes[i] > recoverBatch {
			flush()
		}
		staged, size = append(staged, i), size+sizes[i]
	}
	flush()
	if len(commits) < 10 {
		t.Fatalf("the objects make %d commits, want a window with many", len(commits))
	}

	s, from, _ := f.repairedStore(t, len(hashes))
	res, got := recoverOf(t, s, from)
	if wantRes := (RecoverResult{Objects: len(hashes) - len(refused), Left: len(refused)}); res != wantRes {
		t.Errorf("Recover() = %+v, want %+v", res, wantRes)
	}
	var gotTold []told
	for _, l := range got {
		gotTold = append(gotTold, told{l.Hash, l.State})
	}
	if !slices.Equal(gotTold, want) {
		for i := range min(len(gotTold), len(want)) {
			if gotTold[i] != want[i] {
				t.Errorf("Recover told %v at %d, want %v: the objects are not committed as they are read", gotTold[i], i, want[i])
				break
			}
		}
		t.Errorf("Recover told %d things, want %d", len(gotTold), len(want))
	}
	records := recordsOfRecover(t, s)
	if len(records) != len(commits) {
		t.Fatalf("the activity log has %d records store.recover, want %d", len(records), len(commits))
	}
	for i, r := range records {
		if i == 0 {
			wantRecord(t, r, commits[i], "0")
		} else {
			wantRecord(t, r, commits[i], "")
		}
	}
	// The objects that the copy cannot give are what is left.
	if res, got := recoverOf(t, s, from); res != (RecoverResult{Left: len(refused)}) || len(got) != len(refused) {
		t.Errorf("the second Recover = %+v, told %d things, want the %d that the copy cannot give", res, len(got), len(refused))
	}
}

// TestRecoverUnreadableMedium checks that a medium whose object the store has and cannot read is told with its object, as a
// medium whose original is not known.
func TestRecoverUnreadableMedium(t *testing.T) {
	f := newRecoverFixture(t, nil)
	changeObject(t, f.dir, f.medium.hash)
	s, err := open(f.dir, repairOptions())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	res, got := recoverOf(t, s, f.reader(t))
	if want := (RecoverResult{Left: 2}); res != want {
		t.Errorf("Recover() = %+v, want %+v", res, want)
	}
	wantLost(t, "an unreadable object of a medium", got, f.lost(f.medium, false, RecoverUnreadable),
		Lost{Original: true, Refs: f.origX.refs, State: RecoverUnknownOriginal})
}

// TestRecoverNothingLost checks that a copy that cannot be read is an error when the store has lost nothing too.
func TestRecoverNothingLost(t *testing.T) {
	f := newRecoverFixture(t, nil)
	s, err := open(f.dir, repairOptions())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	from := f.reader(t)
	if res, got := recoverOf(t, s, from); res != (RecoverResult{}) || len(got) != 0 {
		t.Fatalf("Recover() of a store that has lost nothing = %+v, told %+v, want nothing", res, got)
	}
	if err := from.Close(); err != nil {
		t.Fatal(err)
	}
	res, got, err := tryRecover(t.Context(), s, from)
	if !errors.Is(err, dbclient.ErrClosed) || !strings.Contains(err.Error(), "the copy cannot be read") || res != (RecoverResult{}) || len(got) != 0 {
		t.Errorf("Recover() from a copy that is closed = %+v, told %+v, %v, want the error of the copy that cannot be read", res, got, err)
	}
}

// TestRecoverStagedLimit checks that a daemon whose limit of the staged objects is smaller than a commit of Recover fails the
// commit with its error, restores nothing, and that a daemon with the usual limit restores everything after it.
func TestRecoverStagedLimit(t *testing.T) {
	f := newRecoverFixture(t, nil)
	loseObject(t, f.dir, f.termNow.hash)
	loseObject(t, f.dir, f.revision.hash)
	f.repair(t, 2)
	o := repairOptions()
	o.limits = &dbserver.Limits{CommitsPerSecond: -1, MinFree: -1, MinFreeInodes: -1, Staged: 20}
	s, err := open(f.dir, o)
	if err != nil {
		t.Fatal(err)
	}
	from := f.reader(t)
	res, got, err := tryRecover(t.Context(), s, from)
	if err == nil || !strings.Contains(err.Error(), "the staged objects would be over 20 bytes") || res != (RecoverResult{}) || len(got) != 0 {
		t.Errorf("Recover() with a limit of 20 staged bytes = %+v, told %+v, %v, want the error of the limit and nothing restored", res, got, err)
	}
	if records := recordsOfRecover(t, s); len(records) != 0 {
		t.Errorf("the activity log has %d records store.recover after the failure, want none", len(records))
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s, _, _ = mendedOpen(t, f.dir, 0)
	if res, _ := recoverOf(t, s, from); res != (RecoverResult{Objects: 2}) {
		t.Errorf("Recover() with the usual limit = %+v, want the two objects restored", res)
	}
}

// openCounted opens the store of the data directory dir as role, with a writeCounter that can end its connections.
func openCounted(t *testing.T, dir string, role dbwire.Role) (*Store, *writeCounter) {
	t.Helper()
	o, w := repairOptions(), new(writeCounter)
	s, err := start(dir, o, role == dbwire.RoleWriter, func(d dbclient.Dialer) (*Store, error) {
		w.Dialer = d
		return openOn(context.Background(), w, role, o.clock(), o.client())
	})
	if err != nil {
		t.Fatalf("openOn() = %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, w
}

// TestRecoverConnectionEnds ends a connection of the store, and of the copy, at the n-th Write call of a Recover, for each
// n, and checks that Recover fails with ErrUnavailable and that the next one goes on, so that every object that is
// restored has its record and nothing is lost in the end.
func TestRecoverConnectionEnds(t *testing.T) {
	for _, side := range []string{"the store", "the copy"} {
		t.Run(side, func(t *testing.T) {
			f := newRecoverFixture(t, nil)
			for _, h := range []string{f.termNow.hash, f.termBefore.hash, f.revision.hash, f.medium.hash} {
				loseObject(t, f.dir, h)
			}
			loseOriginal(t, f.dir, f.origX.hash)
			loseOriginal(t, f.dir, f.origOld.hash)
			f.repair(t, 4)
			s, ws := openCounted(t, f.dir, dbwire.RoleWriter)
			from, wc := openCounted(t, f.copy, dbwire.RoleReader)
			w := ws
			if side == "the copy" {
				w = wc
			}
			// The first Write call of a connection that was kept is tried again on a new one, so the first n is 2.
			failed := 0
			for n := int64(2); ; n++ {
				if n > 200 {
					t.Fatal("Recover() fails when the connection ends at each of the Write calls 2 to 200")
				}
				w.cut(n)
				_, _, err := tryRecover(t.Context(), s, from)
				w.cutAt.Store(0)
				if err == nil {
					break
				}
				if !errors.Is(err, ErrUnavailable) || errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("Recover() with the connection ended at the Write call %d = %v, want an error that is ErrUnavailable", n, err)
				}
				failed++
			}
			if failed < 2 {
				t.Errorf("Recover() failed %d times when the connection ended at the Write calls 2 and after, want at least 2", failed)
			}
			if problems, _ := doctorOf(t, s, f.dir, nil); len(problems) != 0 {
				t.Errorf("whiteroom doctor finds %q after the Recovers, want nothing", problems)
			}
			// The objects are committed with their records, but the originals are not recorded if the commit after them failed.
			objects, originals := 0, 0
			for _, r := range recordsOfRecover(t, s) {
				o, _ := strconv.Atoi(r.Detail["objects"])
				objects += o
				if v, ok := r.Detail["originals"]; ok {
					n, _ := strconv.Atoi(v)
					originals += n
				}
			}
			if objects != 4 || originals > 2 {
				t.Errorf("the records store.recover have %d objects and %d originals, want 4 and at most 2", objects, originals)
			}
		})
	}
}

func TestRecoverRefusals(t *testing.T) {
	f := newRecoverFixture(t, nil)
	loseObject(t, f.dir, f.revision.hash)
	s, from, _ := f.repairedStore(t, 1)
	events := len(allEvents(t, s))

	reader, err := openLogReader(f.dir, repairOptions())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close() })
	closed := f.reader(t)
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()

	for _, tt := range []struct {
		name    string
		ctx     context.Context
		s, from *Store
		is      error
		text    string
	}{
		{"a store opened to read only", t.Context(), reader, from, nil, "the store is opened to read only"},
		{"no copy", t.Context(), s, nil, nil, "no copy"},
		{"the store as the copy", t.Context(), s, s, nil, "the copy is the store itself"},
		{"the data directory of the store as the copy", t.Context(), s, reader, nil, "the copy is the store itself"},
		{"an ended context", ended, s, from, context.Canceled, ""},
		{"a closed copy", t.Context(), s, closed, dbclient.ErrClosed, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res, got, err := tryRecover(tt.ctx, tt.s, tt.from)
			switch {
			case err == nil:
				t.Fatalf("Recover() = %+v, told %+v, want an error", res, got)
			case tt.is != nil && !errors.Is(err, tt.is):
				t.Errorf("Recover() = %v, want an error that is %v", err, tt.is)
			case !strings.Contains(err.Error(), tt.text):
				t.Errorf("Recover() = %v, want it to say %q", err, tt.text)
			}
			if res != (RecoverResult{}) || len(got) != 0 {
				t.Errorf("Recover() = %+v, told %+v, with an error, want nothing done", res, got)
			}
		})
	}
	if len(allEvents(t, s)) != events {
		t.Errorf("the refusals wrote events: %d, was %d", len(allEvents(t, s)), events)
	}
	// A copy that cannot be read is told by its error: that of a daemon that cannot be reached is kept.
	if err := copyError(fmt.Errorf("daemon: %w", ErrUnavailable)); !errors.Is(err, ErrUnavailable) || strings.Contains(err.Error(), "the copy") {
		t.Errorf("copyError(ErrUnavailable) = %v, want it as it is", err)
	}
	if err := copyError(errors.New("a failure")); !strings.Contains(err.Error(), "the copy cannot be read: a failure") {
		t.Errorf("copyError(a failure) = %v, want it to name the copy", err)
	}
	// Nothing was lost but the revision, which a Recover restores: the refusals left it.
	if res, _ := recoverOf(t, s, from); res.Objects != 1 {
		t.Errorf("Recover() after the refusals = %+v, want the revision restored", res)
	}
}
