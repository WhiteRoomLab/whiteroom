package store

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/audit"
	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/logdb"
)

// The tests of the table lost use the fixture of Recover, which loses objects and originals of a store and repairs it.

// digestOf returns the SHA-256 of the hash that the tests name things by.
func digestOf(t *testing.T, hash string) [sha256.Size]byte {
	t.Helper()
	d, err := digest(hash)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// markHashes marks the objects, and then the originals, with the hashes lost, in one Update.
func markHashes(t *testing.T, s *Store, objects []string, originals []string) {
	t.Helper()
	update(t, s, func(tx *Tx) error {
		for _, h := range objects {
			if err := tx.markAccepted(false, digestOf(t, h)); err != nil {
				return err
			}
		}
		for _, h := range originals {
			if err := tx.markAccepted(true, digestOf(t, h)); err != nil {
				return err
			}
		}
		return nil
	})
}

// marksOf returns the hashes that the table lost marks, the objects and the originals, each in the order of the hashes.
func marksOf(t *testing.T, s *Store) (objects, originals []string) {
	t.Helper()
	view(t, s, func(tx *Tx) error {
		m, err := tx.acceptedMarks()
		if err != nil {
			return err
		}
		for d := range m.objects {
			objects = append(objects, hashText(d[:]))
		}
		for d := range m.originals {
			originals = append(originals, hashText(d[:]))
		}
		return nil
	})
	slices.Sort(objects)
	slices.Sort(originals)
	return objects, originals
}

// checkAll returns every problem that Check finds.
func checkAll(t *testing.T, s *Store) []Problem {
	t.Helper()
	var got []Problem
	if err := s.Check(t.Context(), func(p Problem) bool {
		got = append(got, p)
		return true
	}); err != nil {
		t.Fatalf("Check() = %v", err)
	}
	return got
}

// wantAccepted checks that the problems are accepted exactly when they name one of the hashes of accepted and are not of the
// index, and that each of those hashes is named by one accepted problem.
func wantAccepted(t *testing.T, what string, problems []Problem, accepted ...string) {
	t.Helper()
	for _, p := range problems {
		named := p.Area != AreaIndex && slices.ContainsFunc(accepted, func(h string) bool { return strings.Contains(p.String(), h) })
		if p.Accepted != named {
			t.Errorf("%s: Check finds %s with Accepted %v, want %v", what, p, p.Accepted, named)
		}
		if p.Accepted && p.Area != AreaHistory && p.Area != AreaOriginal {
			t.Errorf("%s: Check finds %s, which is accepted, in the area %s", what, p, p.Area)
		}
	}
	for _, h := range accepted {
		n := 0
		for _, p := range problems {
			if p.Accepted && strings.Contains(p.String(), h) {
				n++
			}
		}
		if n != 1 {
			t.Errorf("%s: Check finds %d accepted problems that name %s, want 1", what, n, h)
		}
	}
}

func TestLostMarks(t *testing.T) {
	s, _ := newLogStore(t, logdb.Options{})
	a, b, c := sha256.Sum256([]byte("a")), sha256.Sum256([]byte("b")), sha256.Sum256([]byte("c"))

	view(t, s, func(tx *Tx) error {
		if m, err := tx.acceptedMarks(); err != nil || len(m.objects) != 0 || len(m.originals) != 0 {
			t.Errorf("acceptedMarks() of a store without marks = %+v, %v, want none", m, err)
		}
		return nil
	})

	// The marks are seen in the Update that writes them, and the kinds are apart: the same hash is two marks.
	update(t, s, func(tx *Tx) error {
		for _, m := range []struct {
			original bool
			sum      [sha256.Size]byte
		}{{false, a}, {true, a}, {false, b}} {
			if err := tx.markAccepted(m.original, m.sum); err != nil {
				return err
			}
		}
		m, err := tx.acceptedMarks()
		if err != nil {
			return err
		}
		if !m.has(false, a) || !m.has(true, a) || !m.has(false, b) || m.has(true, b) || m.has(false, c) || len(m.objects) != 2 || len(m.originals) != 1 {
			t.Errorf("acceptedMarks() in the Update = %+v, want the objects a and b and the original a", m)
		}
		if !m.hasHash(true, hashText(a[:])) || m.hasHash(true, "sha256:zz") || m.hasHash(false, "") {
			t.Errorf("hasHash() does not follow has()")
		}
		return nil
	})
	raw := rawTable(t, s, tableLost)
	if len(raw) != 3 {
		t.Fatalf("the table lost has %d rows, want 3", len(raw))
	}
	for _, row := range raw {
		key := []byte(row[0])
		if len(key) != 33 || key[0] > 1 {
			t.Errorf("a key of the table lost is %q, want a kind of 0 or 1 and 32 bytes", key)
		}
		if _, err := parseSavedAt(row[1]); err != nil || row[1] != testTime.UTC().Format(savedAtLayout) {
			t.Errorf("the value of %q is %q, want the time of saving %s", key, row[1], testTime.UTC().Format(savedAtLayout))
		}
	}

	// A second mark of the same row, the removal of one that is not there, and the removal of one that is.
	update(t, s, func(tx *Tx) error {
		return errorsJoin(tx.markAccepted(false, a), tx.unmarkAccepted(false, c), tx.unmarkAccepted(true, a))
	})
	objects, originals := marksOf(t, s)
	if want := slices.Sorted(slices.Values([]string{hashText(a[:]), hashText(b[:])})); !slices.Equal(objects, want) || len(originals) != 0 {
		t.Errorf("the marks are %q and %q, want the objects %q and no original", objects, originals, want)
	}

	// A View cannot write them.
	view(t, s, func(tx *Tx) error {
		if err := tx.markAccepted(false, c); err == nil {
			t.Error("markAccepted() in a View = nil, want an error")
		}
		if err := tx.unmarkAccepted(false, a); err == nil {
			t.Error("unmarkAccepted() in a View = nil, want an error")
		}
		return nil
	})
	// An Update that writes a mark and no record is refused, like any other write.
	if err := s.Update(t.Context(), func(tx *Tx) error { return tx.markAccepted(false, c) }); err == nil {
		t.Error("an Update that marks and adds no record = nil, want ErrUnrecorded")
	}
}

func errorsJoin(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// TestLostRowsInvalid checks that a row of the table lost that is not a mark is the one problem of the history in Check, and
// stops what reads the marks.
func TestLostRowsInvalid(t *testing.T) {
	good := bytes.Repeat([]byte{7}, 32)
	for _, tt := range []struct {
		name       string
		key, value []byte
		want       string
	}{
		{"a short key", good, []byte(testTime.UTC().Format(savedAtLayout)), fmt.Sprintf("history: lost %q: invalid key", good)},
		{"a key of 34 bytes", append([]byte{0}, append(good, 0)...), []byte(testTime.UTC().Format(savedAtLayout)),
			fmt.Sprintf("history: lost %q: invalid key", append([]byte{0}, append(good, 0)...))},
		{"a kind of 2", append([]byte{2}, good...), []byte(testTime.UTC().Format(savedAtLayout)),
			fmt.Sprintf("history: lost %q: invalid key", append([]byte{2}, good...))},
		{"a value that is not a time", append([]byte{0}, good...), []byte("yesterday"),
			fmt.Sprintf("history: lost %q: invalid value", append([]byte{0}, good...))},
		{"an empty value", append([]byte{1}, good...), nil,
			fmt.Sprintf("history: lost %q: invalid value", append([]byte{1}, good...))},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newRecoverFixture(t, nil)
			s := openStore(t, f.dir)
			markHashes(t, s, []string{f.termBefore.hash}, nil)
			rawUpdate(t, s, func(tx *logdb.Tx) error { return tx.Put(tableLost, tt.key, tt.value) })
			var got []string
			for _, p := range checkAll(t, s) {
				if p.Accepted {
					t.Errorf("Check finds %s, accepted, with a row of the table lost that it cannot read", p)
				}
				got = append(got, p.String())
			}
			if len(got) != 1 || got[0] != tt.want {
				t.Errorf("Check finds %q, want the one problem %q", got, tt.want)
			}
			if _, err := s.AcceptLoss(t.Context(), AcceptLossOptions{Apply: true}, nil); err == nil || !strings.Contains(err.Error(), "lost ") {
				t.Errorf("AcceptLoss() = %v, want the error of the row", err)
			}
			if _, _, err := tryRecover(t.Context(), s, f.reader(t)); err == nil || !strings.Contains(err.Error(), "lost ") {
				t.Errorf("Recover() = %v, want the error of the row", err)
			}
		})
	}
}

// TestCheckAccepted checks which problems are accepted: those of the history and the originals that a row of the table
// lost marks, and of the objects only once for each hash.
func TestCheckAccepted(t *testing.T) {
	same := lossTermJSON(lossTerm, "same")
	f := newRecoverFixture(t, func(t *testing.T, s *Store) {
		// The same data in two versions of a term that are not next to each other: two rows of the history name its object.
		putBy(t, s, content.RefTerm, lossTerm, same, userID)
		putBy(t, s, content.RefTerm, lossTerm, lossTermJSON(lossTerm, "other"), userID)
		putBy(t, s, content.RefTerm, lossTerm, same, userID)
	})
	// The objects of the current version of a term, of an earlier one, of a revision and of the version that two rows name,
	// and the originals of the current version of a medium, of an earlier version of another medium, and of its current one.
	loseObject(t, f.dir, f.termNow.hash)
	loseObject(t, f.dir, f.termBefore.hash)
	loseObject(t, f.dir, f.revision.hash)
	loseObject(t, f.dir, sum(same))
	loseOriginal(t, f.dir, f.origX.hash)
	loseOriginal(t, f.dir, f.origOld.hash)
	s := f.lossStore(t, 4)
	// whiteroom-db check finds an original with other data, which the repair does not mend: it is changed after it.
	changeOriginal(t, f.dir, f.origNew.hash)

	before := checkAll(t, s)
	if len(before) == 0 {
		t.Fatal("Check finds nothing, want what is lost")
	}
	wantAccepted(t, "without marks", before)

	// Some are marked: the current version of the term, the shared object, the revision's, an earlier original and the
	// original of a medium that has other data. The others are not.
	marked := []string{f.termNow.hash, sum(same), f.revision.hash, f.origOld.hash, f.origNew.hash}
	markHashes(t, s, marked[:3], marked[3:])
	after := checkAll(t, s)
	wantAccepted(t, "with marks", after, marked...)
	// The problems are as they were, with the text and in the order that they had, but for the second row that names the shared
	// object, which is not told again.
	var want []string
	seen := false
	for _, p := range before {
		if strings.Contains(p.String(), sum(same)) {
			if seen {
				continue
			}
			seen = true
		}
		want = append(want, p.String())
	}
	if got := problemTexts(after); !slices.Equal(got, want) {
		t.Errorf("Check finds %q with the marks, want those of before, and the shared object once: %q", got, want)
	}
	// The revision that is lost is the last of its entry, which the index needs: its problem is of the index, and never accepted.
	if !slices.ContainsFunc(after, func(p Problem) bool { return p.Area == AreaIndex }) {
		t.Errorf("Check finds no problem of the index, want one for the revision that is lost")
	}
	// The first row that names the shared object is the one that is told.
	var first int64
	for _, v := range historyOf(t, s, content.RefTerm, lossTerm) {
		if v.Hash == sum(same) {
			first = v.Seq
			break
		}
	}
	if !slices.ContainsFunc(after, func(p Problem) bool {
		return p.Accepted && p.Target == versionTarget(content.RefTerm, lossTerm, first)
	}) {
		t.Errorf("Check does not tell the first row that names the shared object, %s, as accepted: %q",
			versionTarget(content.RefTerm, lossTerm, first), problemTexts(after))
	}

	// Everything that is lost, marked, is accepted: but for the index.
	markHashes(t, s, []string{f.termBefore.hash}, []string{f.origX.hash})
	wantAccepted(t, "everything marked", checkAll(t, s), append(marked, f.termBefore.hash, f.origX.hash)...)
}

func problemTexts(ps []Problem) []string {
	lines := make([]string, len(ps))
	for i, p := range ps {
		lines[i] = p.String()
	}
	return lines
}

// TestCheckAcceptedStays checks what a mark does not accept: an object that the store has but cannot read, and one that it has
// and reads, which gives no problem of its own.
func TestCheckAcceptedStays(t *testing.T) {
	f := newRecoverFixture(t, nil)
	changeObject(t, f.dir, f.termNow.hash)
	s := openStore(t, f.dir)
	markHashes(t, s, []string{f.termNow.hash, f.termBefore.hash}, []string{f.origX.hash})
	problems := checkAll(t, s)
	if len(problems) == 0 {
		t.Fatal("Check finds nothing for an object that cannot be read")
	}
	for _, p := range problems {
		if p.Accepted {
			t.Errorf("Check finds %s, accepted, for an object that the store has and cannot read, or one that it reads", p)
		}
	}
	// The mark of the object that is there, and of the original that is there, has no problem to accept, and they gave none.
	if slices.ContainsFunc(problems, func(p Problem) bool { return strings.Contains(p.String(), f.termBefore.hash) }) {
		t.Errorf("Check finds %q, want nothing for the object that is there and read", problemTexts(problems))
	}
}

// TestRecoverMarked checks that Recover restores what the table lost marks as it restores the rest, and removes the marks of
// what it restores, and that it tells nothing of a mark that the copy cannot give, and counts nothing.
func TestRecoverMarked(t *testing.T) {
	var laterTerm, laterMedium thing
	later := []byte("later original")
	f := newRecoverFixture(t, func(t *testing.T, s *Store) {
		putOriginal(t, s, later)
		repairPut(t, s, content.RefTerm, termID, jsonf(`{"schemaVersion": 1, "id": %q, "slug": "later"}`, termID))
		repairPut(t, s, content.RefMedia, medium4, mediaJSON(medium4, later))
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
			return nil
		})
	})
	loseObject(t, f.dir, f.termBefore.hash) // in the copy, marked
	loseObject(t, f.dir, f.revision.hash)   // in the copy, not marked
	loseObject(t, f.dir, laterTerm.hash)    // not in the copy, marked
	loseObject(t, f.dir, laterMedium.hash)  // not in the copy, marked, and the hash of its original is not known
	loseOriginal(t, f.dir, f.origOld.hash)  // in the copy, marked
	loseOriginal(t, f.dir, sum(later))      // the object of the medium that names it is lost, so it is not known
	s, from, _ := f.repairedStore(t, 4)
	markHashes(t, s, []string{f.termBefore.hash, laterTerm.hash, laterMedium.hash}, []string{f.origOld.hash})
	events := len(allEvents(t, s))

	res, got := recoverOf(t, s, from)
	// The marked ones that the copy cannot give are not told, and are not left.
	if want := (RecoverResult{Objects: 2, Originals: 1}); res != want {
		t.Errorf("Recover() = %+v, want %+v", res, want)
	}
	want := []Lost{f.lost(f.origOld, true, RecoverRestored)}
	for _, th := range byHash(f.termBefore, f.revision) {
		want = append(want, f.lost(th, false, RecoverRestored))
	}
	wantLost(t, "with marks", got, want...)
	if len(allEvents(t, s)) <= events {
		t.Errorf("Recover wrote no event")
	}
	// What is restored has lost its mark, and what the copy cannot give keeps it.
	objects, originals := marksOf(t, s)
	if want := byHash(laterTerm, laterMedium); !slices.Equal(objects, []string{want[0].hash, want[1].hash}) || len(originals) != 0 {
		t.Errorf("the marks after Recover are %q and %q, want the objects %q and no original", objects, originals, []string{want[0].hash, want[1].hash})
	}
	// One commit, with the numbers.
	records := recordsOfRecover(t, s)
	if len(records) != 1 {
		t.Fatalf("the activity log has %d records store.recover, want 1", len(records))
	}
	wantRecord(t, records[0], 2, "1")
	// What is left is accepted, but for the problems that a mark does not accept: of the index, and that the media documents
	// cannot be read, which AcceptLoss has no part in here, as it mends the documents first.
	var rest []Problem
	for _, p := range checkAll(t, s) {
		if p.Area != AreaIndex && !strings.Contains(p.Detail, "the media documents cannot be read") {
			rest = append(rest, p)
		}
	}
	wantAccepted(t, "after Recover", rest, laterTerm.hash, laterMedium.hash)

	// A second Recover has nothing to tell and nothing to write.
	events = len(allEvents(t, s))
	res, got = recoverOf(t, s, from)
	if res != (RecoverResult{}) || len(got) != 0 || len(allEvents(t, s)) != events {
		t.Errorf("the second Recover = %+v, told %+v, with %d events (%d before), want nothing and no write", res, got,
			len(allEvents(t, s)), events)
	}
}

// TestRecoverMarkedOnly checks that a store that lacks only marked things the copy cannot give is not written, and that an
// original that is marked and restored, with no object, has its mark removed in the record of the originals.
func TestRecoverMarkedOnly(t *testing.T) {
	t.Run("not in the copy", func(t *testing.T) {
		var laterTerm thing
		f := newRecoverFixture(t, func(t *testing.T, s *Store) {
			repairPut(t, s, content.RefTerm, termID, jsonf(`{"schemaVersion": 1, "id": %q, "slug": "later"}`, termID))
			view(t, s, func(tx *Tx) error {
				doc, err := tx.Document(content.RefTerm, termID)
				laterTerm = thing{doc.Hash, nil}
				return err
			})
		})
		loseObject(t, f.dir, laterTerm.hash)
		s, from, _ := f.repairedStore(t, 1)
		markHashes(t, s, []string{laterTerm.hash}, nil)
		events := len(allEvents(t, s))
		res, got := recoverOf(t, s, from)
		if res != (RecoverResult{}) || len(got) != 0 || len(allEvents(t, s)) != events {
			t.Errorf("Recover() = %+v, told %+v, with %d events (%d before), want nothing and no write", res, got, len(allEvents(t, s)), events)
		}
		if objects, _ := marksOf(t, s); !slices.Equal(objects, []string{laterTerm.hash}) {
			t.Errorf("the marks are %q, want the one that the copy cannot restore", objects)
		}
	})

	t.Run("an original", func(t *testing.T) {
		f := newRecoverFixture(t, nil)
		loseOriginal(t, f.dir, f.origOld.hash)
		s := openStore(t, f.dir)
		from := f.reader(t)
		markHashes(t, s, nil, []string{f.origOld.hash})
		res, got := recoverOf(t, s, from)
		if want := (RecoverResult{Originals: 1}); res != want {
			t.Errorf("Recover() = %+v, want %+v", res, want)
		}
		wantLost(t, "an original", got, f.lost(f.origOld, true, RecoverRestored))
		if _, originals := marksOf(t, s); len(originals) != 0 {
			t.Errorf("the marks after Recover are %q, want none", originals)
		}
		records := recordsOfRecover(t, s)
		if len(records) != 1 {
			t.Fatalf("the activity log has %d records store.recover, want 1", len(records))
		}
		wantChangedRecord(t, records[0], 0, "1", true)
		if problems := checkAll(t, s); len(problems) != 0 {
			t.Errorf("Check finds %q after Recover, want nothing", problemTexts(problems))
		}
	})

	t.Run("the copy has other data", func(t *testing.T) {
		f := newRecoverFixture(t, nil)
		loseObject(t, f.dir, f.termBefore.hash)
		loseOriginal(t, f.dir, f.origOld.hash)
		changeObject(t, f.copy, f.termBefore.hash)
		changeOriginal(t, f.copy, f.origOld.hash)
		s, from, _ := f.repairedStore(t, 1)
		markHashes(t, s, []string{f.termBefore.hash}, []string{f.origOld.hash})
		events := len(allEvents(t, s))
		res, got := recoverOf(t, s, from)
		if res != (RecoverResult{}) || len(got) != 0 || len(allEvents(t, s)) != events {
			t.Errorf("Recover() = %+v, told %+v, with %d events (%d before), want nothing and no write", res, got, len(allEvents(t, s)), events)
		}
	})
}

// TestRecoverUnmarkedAsBefore checks that what is not marked is told as it was, in a store that has marks of other things.
func TestRecoverUnmarkedAsBefore(t *testing.T) {
	var laterTerm thing
	f := newRecoverFixture(t, func(t *testing.T, s *Store) {
		repairPut(t, s, content.RefTerm, termID, jsonf(`{"schemaVersion": 1, "id": %q, "slug": "later"}`, termID))
		view(t, s, func(tx *Tx) error {
			doc, err := tx.Document(content.RefTerm, termID)
			laterTerm = thing{doc.Hash, []string{fmt.Sprintf("history term %s version %d", termID, doc.Seq), "documents term " + termID}}
			return err
		})
	})
	loseObject(t, f.dir, laterTerm.hash)
	loseObject(t, f.dir, f.revision.hash)
	s, from, _ := f.repairedStore(t, 2)
	markHashes(t, s, []string{f.revision.hash}, nil)
	res, got := recoverOf(t, s, from)
	if want := (RecoverResult{Objects: 1, Left: 1}); res != want {
		t.Errorf("Recover() = %+v, want %+v", res, want)
	}
	wantLost(t, "an object that is not marked", got, f.lost(laterTerm, false, RecoverNotInCopy), f.lost(f.revision, false, RecoverRestored))
	records := recordsOfRecover(t, s)
	if len(records) != 1 {
		t.Fatalf("the activity log has %d records store.recover, want 1", len(records))
	}
	wantRecord(t, records[0], 1, "0")
	var last audit.Record
	for _, r := range readFiltered(t, s, audit.Filter{Log: audit.ActivityLog}) {
		last = r
	}
	if last.Action != audit.StoreRecover {
		t.Errorf("the last record of the activity log is %s, want store.recover", last.Action)
	}
}

// TestAcceptLossUnmark checks that AcceptLoss removes the mark of an object and of an original that the store has and reads,
// counts it as Unmarked, tells nothing of it, and writes it in the same commit as the marks that it adds, with the record.
func TestAcceptLossUnmark(t *testing.T) {
	t.Run("only marks of what is there", func(t *testing.T) {
		f := newRecoverFixture(t, nil)
		s := openStore(t, f.dir)
		markHashes(t, s, []string{f.termBefore.hash}, []string{f.origOld.hash})
		events := len(allEvents(t, s))

		res, got := lossOf(t, s, false)
		if res != (AcceptLossResult{Unmarked: 2}) || len(got) != 0 || len(allEvents(t, s)) != events {
			t.Errorf("AcceptLoss() = %+v, told %+v, with %d events (%d before), want 2 unmarked and no write", res, got,
				len(allEvents(t, s)), events)
		}
		if objects, originals := marksOf(t, s); len(objects) != 1 || len(originals) != 1 {
			t.Errorf("the marks without Apply are %q and %q, want the two that were written", objects, originals)
		}
		res, got = lossOf(t, s, true)
		if res != (AcceptLossResult{Unmarked: 2}) || len(got) != 0 {
			t.Errorf("AcceptLoss(Apply) = %+v, told %+v, want 2 unmarked and nothing told", res, got)
		}
		if objects, originals := marksOf(t, s); len(objects) != 0 || len(originals) != 0 {
			t.Errorf("the marks after Apply are %q and %q, want none", objects, originals)
		}
		records := acceptRecords(t, s)
		if len(records) != 1 {
			t.Fatalf("the activity log has %d records store.acceptLoss, want 1", len(records))
		}
		wantAcceptRecord(t, records[0], 0, 0, 2)
		wantQuiet(t, s)
	})

	t.Run("with a mark that is added", func(t *testing.T) {
		f := newRecoverFixture(t, nil)
		loseObject(t, f.dir, f.termBefore.hash)
		s := f.lossStore(t, 1)
		markHashes(t, s, []string{f.revision.hash}, nil)
		res, got := lossOf(t, s, true)
		if want := (AcceptLossResult{Objects: 1, Unmarked: 1}); res != want {
			t.Errorf("AcceptLoss() = %+v, want %+v", res, want)
		}
		wantLosses(t, "a mark and an unmark", true, got, markLoss([]thing{f.termBefore}, nil)...)
		if objects, _ := marksOf(t, s); !slices.Equal(objects, []string{f.termBefore.hash}) {
			t.Errorf("the marks are %q, want only the object that is lost", objects)
		}
		records := acceptRecords(t, s)
		if len(records) != 1 {
			t.Fatalf("the activity log has %d records store.acceptLoss, want 1", len(records))
		}
		wantAcceptRecord(t, records[0], 1, 0, 1)
		wantMended(t, s, f.dir, f.termBefore.hash)
		wantQuiet(t, s)
	})
}

// TestAcceptLossThenRecover checks that what AcceptLoss marks and a copy has comes back with Recover, which removes its
// mark, that the documents that AcceptLoss has saved again stay as they are, and that Recover tells nothing of what it marks
// and the copy lacks.
func TestAcceptLossThenRecover(t *testing.T) {
	two := lossTermJSON(lossTerm, "two")
	f := newRecoverFixture(t, func(t *testing.T, s *Store) {
		putBy(t, s, content.RefTerm, lossTerm, lossTermJSON(lossTerm, "one"), otherUser)
		putBy(t, s, content.RefTerm, lossTerm, two, userID)
	})
	// The current version of a term, and the one before it, which the copy has, and the version of another term, which it has not.
	loseObject(t, f.dir, f.termNow.hash)
	loseObject(t, f.dir, f.termBefore.hash)
	loseObject(t, f.dir, sum(two))
	s, from, _ := f.repairedStore(t, 3)

	res, _ := lossOf(t, s, true)
	if want := (AcceptLossResult{Reverted: 2, Objects: 3}); res != want {
		t.Fatalf("AcceptLoss() = %+v, want %+v", res, want)
	}
	terms, others := documentOf(t, s, content.RefTerm, termID), documentOf(t, s, content.RefTerm, lossTerm)
	wantMended(t, s, f.dir, f.termNow.hash, f.termBefore.hash, sum(two))
	events := len(allEvents(t, s))

	rres, got := recoverOf(t, s, from)
	if want := (RecoverResult{Objects: 2}); rres != want {
		t.Errorf("Recover() = %+v, want %+v", rres, want)
	}
	// The row of documents does not point at the version that was current any more: only its history does.
	was := thing{f.termNow.hash, f.termNow.refs[:1]}
	var want []Lost
	for _, th := range byHash(was, f.termBefore) {
		want = append(want, f.lost(th, false, RecoverRestored))
	}
	wantLost(t, "after AcceptLoss", got, want...)
	if len(allEvents(t, s)) <= events {
		t.Errorf("Recover wrote no event")
	}
	if objects, originals := marksOf(t, s); !slices.Equal(objects, []string{sum(two)}) || len(originals) != 0 {
		t.Errorf("the marks after Recover are %q and %q, want only the object that the copy lacks", objects, originals)
	}
	// The documents are the versions that AcceptLoss saved, and what Recover restored is in their histories.
	if d := documentOf(t, s, content.RefTerm, termID); d.Seq != terms.Seq || d.Hash != terms.Hash {
		t.Errorf("the term is %+v after Recover, want the version that AcceptLoss saved, %+v", d.Version, terms.Version)
	}
	if d := documentOf(t, s, content.RefTerm, lossTerm); d.Seq != others.Seq || d.Hash != others.Hash {
		t.Errorf("the other term is %+v after Recover, want the version that AcceptLoss saved, %+v", d.Version, others.Version)
	}
	wantAccepted(t, "after Recover", checkAll(t, s), sum(two))
	wantQuiet(t, s)
	events = len(allEvents(t, s))
	if rres, got := recoverOf(t, s, from); rres != (RecoverResult{}) || len(got) != 0 || len(allEvents(t, s)) != events {
		t.Errorf("the second Recover = %+v, told %+v, with %d events (%d before), want nothing and no write", rres, got,
			len(allEvents(t, s)), events)
	}
}

// TestMarkRemovedWhenSavedAgain checks that saving what is marked lost removes its mark in the same Update, so that the next
// loss of it is not accepted: an object that Put or AddRevision saves again, and an original that a medium that points at it
// is saved with.
func TestMarkRemovedWhenSavedAgain(t *testing.T) {
	t.Run("a version", func(t *testing.T) {
		z := lossTermJSON(lossTerm, "made after the copy")
		f := newRecoverFixture(t, func(t *testing.T, s *Store) {
			putBy(t, s, content.RefTerm, lossTerm, lossTermJSON(lossTerm, "first, after the copy"), userID)
			putBy(t, s, content.RefTerm, lossTerm, z, userID)
		})
		loseObject(t, f.dir, sum(z))
		s := f.lossStore(t, 1)
		if res, _ := lossOf(t, s, true); res.Reverted != 1 || res.Objects != 1 {
			t.Fatalf("AcceptLoss() = %+v, want the term saved again, and the object marked", res)
		}
		if objects, _ := marksOf(t, s); !slices.Equal(objects, []string{sum(z)}) {
			t.Fatalf("the marks are %q, want the object that is lost", objects)
		}
		// The edit that was lost is saved again, which is the same data, and then another one.
		putBy(t, s, content.RefTerm, lossTerm, z, userID)
		if objects, _ := marksOf(t, s); len(objects) != 0 {
			t.Errorf("the marks are %q after the object is saved again, want none", objects)
		}
		putBy(t, s, content.RefTerm, lossTerm, lossTermJSON(lossTerm, "later still"), userID)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}

		// The object is lost again: that is no loss that was accepted.
		loseObject(t, f.dir, sum(z))
		s, from, _ := f.repairedStore(t, 1)
		accepted := 0
		for _, p := range checkAll(t, s) {
			if p.Accepted {
				accepted++
			}
		}
		if accepted != 0 {
			t.Errorf("Check finds %d problems that are accepted after the second loss, want none", accepted)
		}
		res, got := recoverOf(t, s, from)
		if res.Left != 1 || len(got) != 1 || got[0].State != RecoverNotInCopy || got[0].Hash != sum(z) {
			t.Errorf("Recover() = %+v, told %+v, want the object that the copy lacks, as lost", res, got)
		}
		if res, _ := lossOf(t, s, false); res != (AcceptLossResult{Objects: 1}) {
			t.Errorf("AcceptLoss() after the second loss = %+v, want the object marked again", res)
		}
	})

	t.Run("a revision", func(t *testing.T) {
		mid, midData := lossRevID(61), lossRev(61)
		f := newRecoverFixture(t, func(t *testing.T, s *Store) {
			addRevisionBy(t, s, pageID, mid, midData, userID)
			addRevisionBy(t, s, pageID, lossRevID(62), lossRev(62), userID)
		})
		loseObject(t, f.dir, sum(midData))
		s := f.lossStore(t, 1)
		if res, _ := lossOf(t, s, true); res != (AcceptLossResult{Objects: 1}) {
			t.Fatalf("AcceptLoss() = %+v, want the object of the revision marked", res)
		}
		addRevisionBy(t, s, pageID, lossRevID(63), midData, otherUser)
		if objects, _ := marksOf(t, s); len(objects) != 0 {
			t.Errorf("the marks are %q after a revision with the same data is added, want none", objects)
		}
	})

	t.Run("an original", func(t *testing.T) {
		newer := []byte("newer original")
		f := newRecoverFixture(t, newerMedium(newer))
		loseOriginal(t, f.dir, sum(newer))
		s := openStore(t, f.dir)
		if res, _ := lossOf(t, s, true); res.Reverted != 1 || res.Originals != 1 {
			t.Fatalf("AcceptLoss() = %+v, want the medium saved again, and the original marked", res)
		}
		// The file is uploaded again, which the mark does not see, and the medium points at it.
		putOriginal(t, s, newer)
		if _, originals := marksOf(t, s); !slices.Equal(originals, []string{sum(newer)}) {
			t.Fatalf("the marks of originals are %q after the upload, want the one that was marked: only a save of a medium removes it", originals)
		}
		putBy(t, s, content.RefMedia, medium3, mediaJSON(medium3, newer), userID)
		if _, originals := marksOf(t, s); len(originals) != 0 {
			t.Errorf("the marks of originals are %q after a medium that points at the original is saved, want none", originals)
		}
		loseOriginal(t, f.dir, sum(newer))
		problems := checkAll(t, s)
		if !slices.ContainsFunc(problems, func(p Problem) bool { return p.Area == AreaOriginal }) {
			t.Errorf("Check finds %q after the original is lost again, want a problem of the original", problemTexts(problems))
		}
		for _, p := range problems {
			if p.Accepted {
				t.Errorf("Check finds %s, accepted, after the original is lost again", p)
			}
		}
	})
}

// TestLostRemembered checks that the writer remembers whether the table lost has a row: it does not look at the table when it
// has none, so that saving costs no more in a store that has none, and it looks once when it is opened.
func TestLostRemembered(t *testing.T) {
	f := newRecoverFixture(t, nil)
	s := openStore(t, f.dir)
	if s.hasAccepted.Load() {
		t.Fatal("a store that has no mark remembers one")
	}
	putBy(t, s, content.RefTerm, lossTerm, lossTermJSON(lossTerm, "one"), userID)
	if s.hasAccepted.Load() {
		t.Error("a store that has no mark remembers one after a Put")
	}
	markHashes(t, s, []string{f.revision.hash}, nil)
	if !s.hasAccepted.Load() {
		t.Error("the store does not remember the mark that it has written")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openStore(t, f.dir)
	if !s.hasAccepted.Load() {
		t.Error("a store that has a mark does not remember it when it is opened")
	}
	update(t, s, func(tx *Tx) error { return tx.unmarkAccepted(false, digestOf(t, f.revision.hash)) })
	if !s.hasAccepted.Load() {
		t.Error("the store forgets its marks while it is open: want it to stay until the next Open")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if s = openStore(t, f.dir); s.hasAccepted.Load() {
		t.Error("a store whose marks are all removed remembers one when it is opened")
	}
	reader, err := openLogReader(f.dir, repairOptions())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close() })
	if reader.hasAccepted.Load() {
		t.Error("a reader remembers a mark")
	}
}

// TestSaveReadsMarksOnlyWhenAny checks the cost of saving: in a store that has no mark, Put and AddRevision send no request
// for the table lost, and in one that has, each object that is saved costs one request more. The requests are the Write calls
// of the connections of the client.
func TestSaveReadsMarksOnlyWhenAny(t *testing.T) {
	s, w := countedStore(t)
	cost := func(f func(*Tx) error) int64 {
		before := w.writes.Load()
		update(t, s, f)
		return w.writes.Load() - before
	}
	puts := func(i int) func(*Tx) error {
		return func(tx *Tx) error {
			id := aheadEntry(i)
			if _, err := tx.Put(content.RefEntry, id, lossDraft(id, i), userID); err != nil {
				return err
			}
			_, err := tx.AddRevision(id, fmt.Sprintf("rev_01JF%022d", i), lossRev(i), userID)
			return err
		}
	}
	// The first of each kind has what the later ones have, and no more: the numbers of two of them are the same.
	cost(puts(1))
	none := cost(puts(2))
	if again := cost(puts(3)); again != none {
		t.Fatalf("a Put and an AddRevision cost %d requests, and then %d, want the same", none, again)
	}
	markHashes(t, s, []string{sum([]byte("something that is lost"))}, nil)
	// An object that is saved is looked up in the table lost: the object of the document and that of the revision.
	if marked := cost(puts(4)); marked != none+2 {
		t.Errorf("a Put and an AddRevision cost %d requests in a store that has a mark, want %d: one more for each object", marked, none+2)
	}
}

// TestCheckAcceptedUnreadableOriginal checks that Check tells an original that is marked lost, and that the store has and
// cannot read, as a problem that is not accepted, and one that is not there, or has other data, as accepted.
func TestCheckAcceptedUnreadableOriginal(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("a file that the daemon cannot open needs a user that is not root")
	}
	f := newRecoverFixture(t, nil)
	s := openStore(t, f.dir)
	markHashes(t, s, nil, []string{f.origNew.hash})
	p := originalPath(f.dir, f.origNew.hash)
	if err := os.Chmod(p, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(p, 0o600) })
	problems := checkAll(t, s)
	if !slices.ContainsFunc(problems, func(pr Problem) bool {
		return pr.Area == AreaOriginal && strings.Contains(pr.String(), "permission denied")
	}) {
		t.Fatalf("Check finds %q, want the original that cannot be opened", problemTexts(problems))
	}
	for _, pr := range problems {
		if pr.Accepted {
			t.Errorf("Check finds %s, accepted, though the original is not lost", pr)
		}
	}
	if err := os.Chmod(p, 0o600); err != nil {
		t.Fatal(err)
	}
	loseOriginal(t, f.dir, f.origNew.hash)
	wantAccepted(t, "an original that is lost", checkAll(t, s), f.origNew.hash)
}
