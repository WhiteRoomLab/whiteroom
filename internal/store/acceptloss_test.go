package store

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/audit"
	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/dbclient"
	"github.com/WhiteRoomLab/whiteroom/internal/dbserver/dbtest"
	"github.com/WhiteRoomLab/whiteroom/internal/dbwire"
	"github.com/WhiteRoomLab/whiteroom/internal/logdb"
)

// The tests of AcceptLoss lose what is saved after the copy of the fixture of Recover, repair the data directory, and
// check what AcceptLoss does for the documents that need it. Every object that is lost has at least the 50 bytes from
// which the engine of the tests keeps an object in a file.

const (
	lossTerm   = "trm_01JE0000000000000000000041"
	lossTerm2  = "trm_01JE0000000000000000000042"
	lossTerm3  = "trm_01JE0000000000000000000043"
	lossMedia  = "med_01JE0000000000000000000051"
	lossMedia2 = "med_01JE0000000000000000000052"
	lossEntryA = "ent_01JE0000000000000000000061"
	lossEntryB = "ent_01JE0000000000000000000062"
	lossEntryC = "ent_01JE0000000000000000000063"
	lossEntryD = "ent_01JE0000000000000000000064"
	lossEntryE = "ent_01JE0000000000000000000065"
	lossEntryF = "ent_01JE0000000000000000000066"
	lossEntryG = "ent_01JE0000000000000000000067"
)

func lossRevID(n int) string { return fmt.Sprintf("rev_01JF000000000000000000%04d", n) }

// lossRev returns the JSON of a revision that is long enough to be kept in a file.
func lossRev(n int) []byte {
	return jsonf(`{"schemaVersion": 1, "title": "a revision that is long enough, number %d"}`, n)
}

func lossTermJSON(id, slug string) []byte {
	return jsonf(`{"schemaVersion": 1, "id": %q, "slug": %q, "parent": %q}`, id, slug, term2)
}

func lossDraft(id string, n int) []byte {
	return entryJSON(id, fmt.Sprintf(`"number": %d, "status": "draft"`, n))
}

func putBy(t *testing.T, s *Store, kind content.RefKind, id string, data []byte, by string) {
	t.Helper()
	update(t, s, func(tx *Tx) error {
		_, err := tx.Put(kind, id, data, by)
		return err
	})
}

func addRevisionBy(t *testing.T, s *Store, entry, id string, data []byte, by string) {
	t.Helper()
	update(t, s, func(tx *Tx) error {
		_, err := tx.AddRevision(entry, id, data, by)
		return err
	})
}

func historyOf(t *testing.T, s *Store, kind content.RefKind, id string) []Version {
	t.Helper()
	var h []Version
	view(t, s, func(tx *Tx) (err error) {
		h, err = tx.History(kind, id)
		return err
	})
	return h
}

func revisionsOf(t *testing.T, s *Store, entry string) []Revision {
	t.Helper()
	var revs []Revision
	view(t, s, func(tx *Tx) (err error) {
		revs, err = tx.Revisions(entry)
		return err
	})
	return revs
}

// documentOf returns the current version of the document of kind with id, with its data.
func documentOf(t *testing.T, s *Store, kind content.RefKind, id string) Document {
	t.Helper()
	var d Document
	view(t, s, func(tx *Tx) (err error) {
		d, err = tx.Document(kind, id)
		return err
	})
	return d
}

// lossStore repairs the data directory of f, which has lost n objects, and opens it as its writer.
func (f *recoverFixture) lossStore(t *testing.T, dropped int) *Store {
	t.Helper()
	f.repair(t, dropped)
	s, _, _ := mendedOpen(t, f.dir, 0)
	return s
}

// openStore opens the store of the data directory dir as its writer.
func openStore(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := open(dir, repairOptions())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// lossOf calls AcceptLoss of s, which must not fail, and returns what it tells.
func lossOf(t *testing.T, s *Store, apply bool) (AcceptLossResult, []Loss) {
	t.Helper()
	var got []Loss
	res, err := s.AcceptLoss(t.Context(), AcceptLossOptions{Apply: apply}, func(l Loss) { got = append(got, l) })
	if err != nil {
		t.Fatalf("AcceptLoss(Apply: %v) = %v", apply, err)
	}
	return res, got
}

// docResult is res without the counts of the marks, which the tests of the documents do not look at.
func docResult(res AcceptLossResult) AcceptLossResult {
	res.Objects, res.Originals, res.Unmarked = 0, 0, 0
	return res
}

// docLosses is got without the LossMarks.
func docLosses(got []Loss) []Loss {
	return slices.DeleteFunc(slices.Clone(got), func(l Loss) bool { return l.Action == LossMark })
}

// docsOf is lossOf for the documents only: the Loss that it returns are those of the documents, and the result has no counts
// of marks.
func docsOf(t *testing.T, s *Store, apply bool) (AcceptLossResult, []Loss) {
	t.Helper()
	res, got := lossOf(t, s, apply)
	return docResult(res), docLosses(got)
}

// sameLoss reports whether g is w, but for the version and the revision that Apply adds.
func sameLoss(g, w Loss) bool {
	g.Seq, g.Revision, w.Seq, w.Revision = 0, "", 0, ""
	return reflect.DeepEqual(g, w)
}

// wantLosses checks that got is want, in this order, but for what Apply adds, which it checks to be there for the actions
// that add it if apply is true, and not to be there if it is not.
func wantLosses(t *testing.T, what string, apply bool, got []Loss, want ...Loss) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s: AcceptLoss told %d things, want %d:\ngot  %+v\nwant %+v", what, len(got), len(want), got, want)
		return
	}
	for i, g := range got {
		if !sameLoss(g, want[i]) {
			t.Errorf("%s: AcceptLoss told %+v at %d, want %+v", what, g, i, want[i])
		}
		added := g.Seq != 0 || g.Revision != ""
		switch {
		case !apply && added:
			t.Errorf("%s: AcceptLoss told %+v at %d without Apply, want no version and no revision", what, g, i)
		case apply && (g.Action == LossRevert || g.Action == LossDelete) && g.Seq <= g.LostSeq:
			t.Errorf("%s: AcceptLoss told %+v at %d, want the version that it has added", what, g, i)
		case apply && g.Action == LossCopyRevision && g.Revision == "":
			t.Errorf("%s: AcceptLoss told %+v at %d, want the revision that it has added", what, g, i)
		}
	}
}

// wantMended checks that every thing that is lost is marked, and that Check finds no problem that is not accepted, and, for
// each thing that is lost, one problem of the history or of the originals, which is accepted.
func wantMended(t *testing.T, s *Store, _ string, lost ...string) {
	t.Helper()
	objects, originals := marksOf(t, s)
	for _, h := range lost {
		if !slices.Contains(objects, h) && !slices.Contains(originals, h) {
			t.Errorf("%s is lost, and not marked: the marks are %q and %q", h, objects, originals)
		}
	}
	problems := checkAll(t, s)
	for _, p := range problems {
		if !p.Accepted {
			t.Errorf("Check finds %s after AcceptLoss, which is not accepted", p)
		}
	}
	wantAccepted(t, "after AcceptLoss", problems, lost...)
	if err := s.VerifyAudit(t.Context(), nil); err != nil {
		t.Errorf("VerifyAudit() after AcceptLoss = %v", err)
	}
}

// wantQuiet checks that a second AcceptLoss tells nothing and writes nothing.
func wantQuiet(t *testing.T, s *Store) {
	t.Helper()
	events := len(allEvents(t, s))
	if res, got := lossOf(t, s, true); res != (AcceptLossResult{}) || len(got) != 0 || len(allEvents(t, s)) != events {
		t.Errorf("the second AcceptLoss = %+v, told %+v, with %d events (%d before), want nothing and no write", res, got,
			len(allEvents(t, s)), events)
	}
}

func revertRecords(t *testing.T, s *Store) []audit.Record {
	t.Helper()
	return readFiltered(t, s, audit.Filter{Action: string(audit.StoreRevert)})
}

func asAudit(v Version) audit.Version { return audit.Version{Seq: v.Seq, Hash: v.Hash} }

// wantRevert checks that r is the record store.revert of the document of kind with id.
func wantRevert(t *testing.T, r audit.Record, kind content.RefKind, id string, before, after audit.Version, revision string, detail map[string]string) {
	t.Helper()
	target := audit.Target{Kind: string(kind), ID: id}
	if r.Log != audit.ActivityLog || r.Actor != audit.System || r.Action != audit.StoreRevert || !r.Changed || r.Target != target ||
		r.Before != before || r.After != after || r.Revision != revision || !maps.Equal(r.Detail, detail) {
		t.Errorf("the record is %+v, want the system's changed store.revert of %s %s with before %+v, after %+v, revision %q and the detail %v",
			r, kind, id, before, after, revision, detail)
	}
}

func TestAcceptLossNothingLost(t *testing.T) {
	f := newRecoverFixture(t, nil)
	s := openStore(t, f.dir)
	events := len(allEvents(t, s))
	for _, apply := range []bool{false, true} {
		if res, got := lossOf(t, s, apply); res != (AcceptLossResult{}) || len(got) != 0 || len(allEvents(t, s)) != events {
			t.Errorf("AcceptLoss(Apply: %v) of a store that has lost nothing = %+v, told %+v, with %d events (%d before), want nothing and no write",
				apply, res, got, len(allEvents(t, s)), events)
		}
	}
	if res, err := s.AcceptLoss(t.Context(), AcceptLossOptions{Apply: true}, nil); err != nil || res != (AcceptLossResult{}) {
		t.Errorf("AcceptLoss() without told = %+v, %v, want nothing", res, err)
	}
}

func TestAcceptLossTerms(t *testing.T) {
	var lost []string
	f := newRecoverFixture(t, func(t *testing.T, s *Store) {
		// lossTerm: the last of two versions is lost. lossTerm2: its only version is lost. lossTerm3: the last two versions
		// are lost, and the version before them is a deletion, which the first version cannot be reached across.
		two, single, again, last := lossTermJSON(lossTerm, "two"), lossTermJSON(lossTerm2, "single"),
			lossTermJSON(lossTerm3, "again"), lossTermJSON(lossTerm3, "last")
		putBy(t, s, content.RefTerm, lossTerm, lossTermJSON(lossTerm, "one"), otherUser)
		putBy(t, s, content.RefTerm, lossTerm, two, userID)
		putBy(t, s, content.RefTerm, lossTerm2, single, otherUser)
		putBy(t, s, content.RefTerm, lossTerm3, lossTermJSON(lossTerm3, "first"), userID)
		update(t, s, func(tx *Tx) error {
			_, err := tx.Delete(content.RefTerm, lossTerm3, userID)
			return err
		})
		putBy(t, s, content.RefTerm, lossTerm3, again, userID)
		putBy(t, s, content.RefTerm, lossTerm3, last, otherUser)
		lost = []string{sum(two), sum(single), sum(again), sum(last)}
	})
	for _, h := range lost {
		loseObject(t, f.dir, h)
	}
	s := f.lossStore(t, len(lost))
	h1, h2, h3 := historyOf(t, s, content.RefTerm, lossTerm), historyOf(t, s, content.RefTerm, lossTerm2), historyOf(t, s, content.RefTerm, lossTerm3)
	before := len(allEvents(t, s))

	want := []Loss{
		{Action: LossRevert, Kind: content.RefTerm, ID: lossTerm, Reason: "version", LostSeq: h1[1].Seq, From: h1[0].Seq},
		{Action: LossDelete, Kind: content.RefTerm, ID: lossTerm2, Reason: "version", LostSeq: h2[0].Seq},
		{Action: LossDelete, Kind: content.RefTerm, ID: lossTerm3, Reason: "version", LostSeq: h3[3].Seq},
	}
	res, got := docsOf(t, s, false)
	if wantRes := (AcceptLossResult{Reverted: 1, Deleted: 2}); res != wantRes {
		t.Errorf("AcceptLoss() = %+v, want %+v", res, wantRes)
	}
	wantLosses(t, "without Apply", false, got, want...)
	if len(allEvents(t, s)) != before {
		t.Errorf("AcceptLoss without Apply wrote events: %d, was %d", len(allEvents(t, s)), before)
	}

	res, got = docsOf(t, s, true)
	if wantRes := (AcceptLossResult{Reverted: 1, Deleted: 2}); res != wantRes {
		t.Errorf("AcceptLoss(Apply) = %+v, want %+v", res, wantRes)
	}
	wantLosses(t, "with Apply", true, got, want...)

	// The version that is saved again is that of the user who saved the earlier version, and has its data.
	n1 := historyOf(t, s, content.RefTerm, lossTerm)
	if len(n1) != 3 || n1[2].Hash != h1[0].Hash || n1[2].SavedBy != otherUser || n1[2].Seq != got[0].Seq {
		t.Errorf("the history of %s is %+v, want the first version saved again by %s", lossTerm, n1, otherUser)
	}
	if d := documentOf(t, s, content.RefTerm, lossTerm); d.Seq != n1[2].Seq || sum(d.Data) != h1[0].Hash {
		t.Errorf("the document %s is the version %d with the hash %s, want the one that is saved again", lossTerm, d.Seq, sum(d.Data))
	}
	// A deletion is made by the user who saved the version that is lost.
	n2, n3 := historyOf(t, s, content.RefTerm, lossTerm2), historyOf(t, s, content.RefTerm, lossTerm3)
	for _, tt := range []struct {
		id   string
		h    []Version
		seq  int64
		want int
	}{{lossTerm2, n2, got[1].Seq, 2}, {lossTerm3, n3, got[2].Seq, 5}} {
		if len(tt.h) != tt.want || tt.h[len(tt.h)-1].Hash != "" || tt.h[len(tt.h)-1].SavedBy != otherUser || tt.h[len(tt.h)-1].Seq != tt.seq {
			t.Errorf("the history of %s is %+v, want a deletion by %s as the version %d", tt.id, tt.h, otherUser, tt.seq)
		}
		view(t, s, func(tx *Tx) error {
			if _, err := tx.Document(content.RefTerm, tt.id); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("Document(%s) = %v, want an error that wraps fs.ErrNotExist", tt.id, err)
			}
			if docs, err := tx.Documents(content.RefTerm); err != nil || len(docs) == 0 {
				t.Errorf("Documents(term) = %d documents, %v, want the terms that can be read", len(docs), err)
			}
			return nil
		})
	}
	wantMended(t, s, f.dir, lost...)

	records := revertRecords(t, s)
	if len(records) != 3 {
		t.Fatalf("the activity log has %d records store.revert, want 3", len(records))
	}
	wantRevert(t, records[0], content.RefTerm, lossTerm, asAudit(h1[1]), asAudit(n1[2]), "",
		map[string]string{"lost": "version", "from": fmt.Sprint(h1[0].Seq)})
	wantRevert(t, records[1], content.RefTerm, lossTerm2, asAudit(h2[0]), audit.Version{Seq: n2[1].Seq}, "", map[string]string{"lost": "version"})
	wantRevert(t, records[2], content.RefTerm, lossTerm3, asAudit(h3[3]), audit.Version{Seq: n3[4].Seq}, "", map[string]string{"lost": "version"})
	wantQuiet(t, s)
}

func TestAcceptLossEntries(t *testing.T) {
	t.Run("a state", func(t *testing.T) {
		state := publishedEntry(page3, 51, revision7)
		f := newRecoverFixture(t, func(t *testing.T, s *Store) { putBy(t, s, content.RefEntry, page3, state, otherUser) })
		loseObject(t, f.dir, sum(state))
		s := f.lossStore(t, 1)
		h := historyOf(t, s, content.RefEntry, page3)
		res, got := docsOf(t, s, true)
		if want := (AcceptLossResult{Reverted: 1}); res != want {
			t.Errorf("AcceptLoss() = %+v, want %+v", res, want)
		}
		wantLosses(t, "a state", true, got, Loss{Action: LossRevert, Kind: content.RefEntry, ID: page3, Reason: "version", LostSeq: h[1].Seq, From: h[0].Seq})
		d := documentOf(t, s, content.RefEntry, page3)
		if d.Hash != h[0].Hash || d.SavedBy != userID || d.Seq != got[0].Seq {
			t.Errorf("the entry is %+v, want the first version again, by %s", d.Version, userID)
		}
		view(t, s, func(tx *Tx) error {
			sm, err := tx.Summary(content.RefEntry, page3)
			if err != nil || sm.Published == nil || sm.Latest != revision8 {
				t.Errorf("Summary() = %+v, %v, want the published revision and the last revision %s", sm, err, revision8)
			}
			return nil
		})
		wantMended(t, s, f.dir, sum(state))
		wantQuiet(t, s)
	})

	t.Run("a published revision, and states that name it", func(t *testing.T) {
		r1, r2 := lossRevID(1), lossRevID(2)
		var data1 []byte
		f := newRecoverFixture(t, func(t *testing.T, s *Store) {
			data1 = lossRev(1)
			putBy(t, s, content.RefEntry, lossEntryA, lossDraft(lossEntryA, 61), userID)
			addRevisionBy(t, s, lossEntryA, r1, data1, otherUser)
			putBy(t, s, content.RefEntry, lossEntryA, publishedEntry(lossEntryA, 61, r1), otherUser)
			putBy(t, s, content.RefEntry, lossEntryA, entryJSON(lossEntryA, fmt.Sprintf(`"number": 61, "status": "published", "publishedRevision": %q, "type": "news"`, r1)), userID)
			addRevisionBy(t, s, lossEntryA, r2, lossRev(2), userID)
		})
		loseObject(t, f.dir, sum(data1))
		s := f.lossStore(t, 1)
		h := historyOf(t, s, content.RefEntry, lossEntryA)
		res, got := docsOf(t, s, true)
		if want := (AcceptLossResult{Reverted: 1}); res != want {
			t.Errorf("AcceptLoss() = %+v, want %+v", res, want)
		}
		// The states between name the revision too, so the draft before them is the version that is saved again.
		wantLosses(t, "a published revision", true, got,
			Loss{Action: LossRevert, Kind: content.RefEntry, ID: lossEntryA, Reason: "publishedRevision", LostSeq: h[2].Seq, LostRef: r1, From: h[0].Seq})
		d := documentOf(t, s, content.RefEntry, lossEntryA)
		if d.Hash != h[0].Hash || d.SavedBy != userID {
			t.Errorf("the entry is %+v, want the draft again", d.Version)
		}
		view(t, s, func(tx *Tx) error {
			sm, err := tx.Summary(content.RefEntry, lossEntryA)
			if err != nil || sm.Published != nil || sm.Latest != r2 {
				t.Errorf("Summary() = %+v, %v, want no published revision and the last revision %s", sm, err, r2)
			}
			return nil
		})
		records := revertRecords(t, s)
		if len(records) != 1 {
			t.Fatalf("the activity log has %d records store.revert, want 1", len(records))
		}
		wantRevert(t, records[0], content.RefEntry, lossEntryA, asAudit(h[2]), audit.Version{Seq: got[0].Seq, Hash: h[0].Hash}, "",
			map[string]string{"lost": "publishedRevision", "from": fmt.Sprint(h[0].Seq)})
		wantMended(t, s, f.dir, sum(data1))
		wantQuiet(t, s)
	})

	t.Run("a scheduled revision", func(t *testing.T) {
		r1 := lossRevID(3)
		data1 := lossRev(3)
		f := newRecoverFixture(t, func(t *testing.T, s *Store) {
			putBy(t, s, content.RefEntry, lossEntryB, lossDraft(lossEntryB, 62), userID)
			addRevisionBy(t, s, lossEntryB, r1, data1, userID)
			putBy(t, s, content.RefEntry, lossEntryB, scheduledEntry(lossEntryB, 62, r1), userID)
			addRevisionBy(t, s, lossEntryB, lossRevID(4), lossRev(4), userID)
		})
		loseObject(t, f.dir, sum(data1))
		s := f.lossStore(t, 1)
		h := historyOf(t, s, content.RefEntry, lossEntryB)
		res, got := docsOf(t, s, true)
		if want := (AcceptLossResult{Reverted: 1}); res != want {
			t.Errorf("AcceptLoss() = %+v, want %+v", res, want)
		}
		wantLosses(t, "a scheduled revision", true, got,
			Loss{Action: LossRevert, Kind: content.RefEntry, ID: lossEntryB, Reason: "scheduledRevision", LostSeq: h[1].Seq, LostRef: r1, From: h[0].Seq})
		wantMended(t, s, f.dir, sum(data1))
		wantQuiet(t, s)
	})

	t.Run("a published revision that is the last revision", func(t *testing.T) {
		r0, r1 := lossRevID(13), lossRevID(14)
		data1 := lossRev(14)
		f := newRecoverFixture(t, func(t *testing.T, s *Store) {
			putBy(t, s, content.RefEntry, lossEntryG, lossDraft(lossEntryG, 67), userID)
			addRevisionBy(t, s, lossEntryG, r0, lossRev(13), otherUser)
			addRevisionBy(t, s, lossEntryG, r1, data1, userID)
			putBy(t, s, content.RefEntry, lossEntryG, publishedEntry(lossEntryG, 67, r1), userID)
		})
		loseObject(t, f.dir, sum(data1))
		s := f.lossStore(t, 1)
		h := historyOf(t, s, content.RefEntry, lossEntryG)
		res, got := docsOf(t, s, true)
		if want := (AcceptLossResult{Reverted: 1, Copied: 1}); res != want {
			t.Errorf("AcceptLoss() = %+v, want %+v", res, want)
		}
		wantLosses(t, "a published last revision", true, got,
			Loss{Action: LossRevert, Kind: content.RefEntry, ID: lossEntryG, Reason: "publishedRevision", LostSeq: h[1].Seq, LostRef: r1, From: h[0].Seq},
			Loss{Action: LossCopyRevision, Kind: content.RefEntry, ID: lossEntryG, Reason: "latestRevision", LostRef: r1, FromRevision: r0})
		wantMended(t, s, f.dir, sum(data1))
		wantQuiet(t, s)
	})

	t.Run("a last revision", func(t *testing.T) {
		last := lossRevID(5)
		lastData := lossRev(5)
		f := newRecoverFixture(t, func(t *testing.T, s *Store) { addRevisionBy(t, s, pageID, last, lastData, otherUser) })
		loseObject(t, f.dir, sum(lastData))
		s := f.lossStore(t, 1)
		h := historyOf(t, s, content.RefEntry, pageID)
		res, got := docsOf(t, s, true)
		if want := (AcceptLossResult{Copied: 1}); res != want {
			t.Errorf("AcceptLoss() = %+v, want %+v", res, want)
		}
		wantLosses(t, "a last revision", true, got,
			Loss{Action: LossCopyRevision, Kind: content.RefEntry, ID: pageID, Reason: "latestRevision", LostRef: last, FromRevision: revision3})
		revs := revisionsOf(t, s, pageID)
		if len(revs) != 3 || revs[0].ID != revision3 || revs[1].ID != last || revs[2].ID != got[0].Revision {
			t.Fatalf("the revisions of %s are %+v, want %s, %s and the new one", pageID, revs, revision3, last)
		}
		view(t, s, func(tx *Tx) error {
			from, err := tx.Revision(revision3)
			if err != nil {
				t.Fatal(err)
			}
			copied, err := tx.Revision(got[0].Revision)
			if err != nil || copied.Hash != from.Hash || !slices.Equal(copied.Data, from.Data) || copied.SavedBy != from.SavedBy || copied.SavedBy != userID {
				t.Errorf("the revision %s is %+v, %v, want the data and the hash of %s, saved by %s", got[0].Revision, copied, err, revision3, userID)
			}
			if sm, err := tx.Summary(content.RefEntry, pageID); err != nil || sm.Latest != got[0].Revision {
				t.Errorf("Summary().Latest = %q, %v, want the new revision %s", sm.Latest, err, got[0].Revision)
			}
			return nil
		})
		records := revertRecords(t, s)
		if len(records) != 1 {
			t.Fatalf("the activity log has %d records store.revert, want 1", len(records))
		}
		wantRevert(t, records[0], content.RefEntry, pageID, asAudit(h[0]), audit.Version{}, got[0].Revision,
			map[string]string{"lost": "latestRevision", "fromRevision": revision3})
		wantMended(t, s, f.dir, sum(lastData))
		wantQuiet(t, s)
	})

	t.Run("a state and a revision that are lost together", func(t *testing.T) {
		r0, r1 := lossRevID(6), lossRevID(7)
		data0, data1 := lossRev(6), lossRev(7)
		state := publishedEntry(lossEntryC, 63, r1)
		f := newRecoverFixture(t, func(t *testing.T, s *Store) {
			putBy(t, s, content.RefEntry, lossEntryC, lossDraft(lossEntryC, 63), userID)
			addRevisionBy(t, s, lossEntryC, r0, data0, otherUser)
			update(t, s, func(tx *Tx) error {
				if _, err := tx.AddRevision(lossEntryC, r1, data1, userID); err != nil {
					return err
				}
				_, err := tx.Put(content.RefEntry, lossEntryC, state, userID)
				return err
			})
		})
		loseObject(t, f.dir, sum(data1))
		loseObject(t, f.dir, sum(state))
		s := f.lossStore(t, 2)
		h := historyOf(t, s, content.RefEntry, lossEntryC)
		events := len(rawEvents(t, s))
		res, got := docsOf(t, s, true)
		if want := (AcceptLossResult{Reverted: 1, Copied: 1}); res != want {
			t.Errorf("AcceptLoss() = %+v, want %+v", res, want)
		}
		wantLosses(t, "a state and a revision", true, got,
			Loss{Action: LossRevert, Kind: content.RefEntry, ID: lossEntryC, Reason: "version", LostSeq: h[1].Seq, From: h[0].Seq},
			Loss{Action: LossCopyRevision, Kind: content.RefEntry, ID: lossEntryC, Reason: "latestRevision", LostRef: r1, FromRevision: r0})
		// One commit, with one record for the entry, and one for the marks.
		if n := len(rawEvents(t, s)) - events; n != 2 {
			t.Errorf("AcceptLoss wrote %d events, want the one record of the entry and that of the marks", n)
		}
		records := revertRecords(t, s)
		if len(records) != 1 {
			t.Fatalf("the activity log has %d records store.revert, want 1", len(records))
		}
		wantRevert(t, records[0], content.RefEntry, lossEntryC, asAudit(h[1]), audit.Version{Seq: got[0].Seq, Hash: h[0].Hash}, got[1].Revision,
			map[string]string{"lost": "version", "from": fmt.Sprint(h[0].Seq), "fromRevision": r0})
		view(t, s, func(tx *Tx) error {
			copied, err := tx.Revision(got[1].Revision)
			if err != nil || sum(copied.Data) != sum(data0) || copied.SavedBy != otherUser {
				t.Errorf("the new revision is %+v, %v, want a copy of %s, saved by %s", copied, err, r0, otherUser)
			}
			if sm, err := tx.Summary(content.RefEntry, lossEntryC); err != nil || sm.Latest != got[1].Revision || sm.Published != nil {
				t.Errorf("Summary() = %+v, %v, want the new revision as the last, and none published", sm, err)
			}
			return nil
		})
		wantMended(t, s, f.dir, sum(data1), sum(state))
		wantQuiet(t, s)
	})

	t.Run("no revision that can be read", func(t *testing.T) {
		r1, data1 := lossRevID(8), lossRev(8)
		f := newRecoverFixture(t, func(t *testing.T, s *Store) {
			putBy(t, s, content.RefEntry, lossEntryD, lossDraft(lossEntryD, 64), otherUser)
			addRevisionBy(t, s, lossEntryD, r1, data1, userID)
		})
		loseObject(t, f.dir, sum(data1))
		s := f.lossStore(t, 1)
		h := historyOf(t, s, content.RefEntry, lossEntryD)
		res, got := docsOf(t, s, true)
		if want := (AcceptLossResult{Deleted: 1}); res != want {
			t.Errorf("AcceptLoss() = %+v, want %+v", res, want)
		}
		wantLosses(t, "no revision", true, got,
			Loss{Action: LossDelete, Kind: content.RefEntry, ID: lossEntryD, Reason: "latestRevision", LostSeq: h[0].Seq, LostRef: r1})
		n := historyOf(t, s, content.RefEntry, lossEntryD)
		if len(n) != 2 || n[1].Hash != "" || n[1].SavedBy != otherUser {
			t.Errorf("the history is %+v, want a deletion by %s, who saved the version that was current", n, otherUser)
		}
		if revs := revisionsOf(t, s, lossEntryD); len(revs) != 1 {
			t.Errorf("the entry has %d revisions after it is deleted, want the one that it had", len(revs))
		}
		records := revertRecords(t, s)
		if len(records) != 1 {
			t.Fatalf("the activity log has %d records store.revert, want 1", len(records))
		}
		wantRevert(t, records[0], content.RefEntry, lossEntryD, asAudit(h[0]), audit.Version{Seq: got[0].Seq}, "", map[string]string{"lost": "latestRevision"})
		wantMended(t, s, f.dir, sum(data1))
		wantQuiet(t, s)
	})

	t.Run("a published revision, with no revision that can be read", func(t *testing.T) {
		r1, data1 := lossRevID(9), lossRev(9)
		f := newRecoverFixture(t, func(t *testing.T, s *Store) {
			putBy(t, s, content.RefEntry, lossEntryE, lossDraft(lossEntryE, 65), userID)
			addRevisionBy(t, s, lossEntryE, r1, data1, userID)
			putBy(t, s, content.RefEntry, lossEntryE, publishedEntry(lossEntryE, 65, r1), userID)
		})
		loseObject(t, f.dir, sum(data1))
		s := f.lossStore(t, 1)
		h := historyOf(t, s, content.RefEntry, lossEntryE)
		res, got := docsOf(t, s, true)
		if want := (AcceptLossResult{Deleted: 1}); res != want {
			t.Errorf("AcceptLoss() = %+v, want %+v", res, want)
		}
		// The draft would be saved again, but the entry has no revision to show: it is deleted for that, not for the published revision.
		wantLosses(t, "a published revision", true, got,
			Loss{Action: LossDelete, Kind: content.RefEntry, ID: lossEntryE, Reason: "latestRevision", LostSeq: h[1].Seq, LostRef: r1})
		records := revertRecords(t, s)
		if len(records) != 1 {
			t.Fatalf("the activity log has %d records store.revert, want 1", len(records))
		}
		wantRevert(t, records[0], content.RefEntry, lossEntryE, asAudit(h[1]), audit.Version{Seq: got[0].Seq}, "", map[string]string{"lost": "latestRevision"})
		wantMended(t, s, f.dir, sum(data1))
		wantQuiet(t, s)
	})

	t.Run("no earlier version", func(t *testing.T) {
		state := lossDraft(lossEntryF, 66)
		f := newRecoverFixture(t, func(t *testing.T, s *Store) {
			putBy(t, s, content.RefEntry, lossEntryF, state, otherUser)
			addRevisionBy(t, s, lossEntryF, lossRevID(10), lossRev(10), userID)
		})
		loseObject(t, f.dir, sum(state))
		s := f.lossStore(t, 1)
		h := historyOf(t, s, content.RefEntry, lossEntryF)
		res, got := docsOf(t, s, true)
		if want := (AcceptLossResult{Deleted: 1}); res != want {
			t.Errorf("AcceptLoss() = %+v, want %+v", res, want)
		}
		wantLosses(t, "no earlier version", true, got, Loss{Action: LossDelete, Kind: content.RefEntry, ID: lossEntryF, Reason: "version", LostSeq: h[0].Seq})
		wantMended(t, s, f.dir, sum(state))
		wantQuiet(t, s)
	})
}

func TestAcceptLossMedia(t *testing.T) {
	newer, lonely, kept := []byte("newer original"), []byte("lonely original"), []byte("kept original")
	mediaV2 := jsonf(`{"schemaVersion": 1, "id": %q, "hash": %q, "mimeType": "image/png"}`, mediaID, sum([]byte("x")))
	later := func(t *testing.T, s *Store) {
		putOriginal(t, s, newer)
		putOriginal(t, s, lonely)
		putOriginal(t, s, kept)
		putBy(t, s, content.RefMedia, mediaID, mediaV2, otherUser)
		putBy(t, s, content.RefMedia, medium3, mediaJSON(medium3, newer), userID)
		putBy(t, s, content.RefMedia, lossMedia, mediaJSON(lossMedia, lonely), otherUser)
		putBy(t, s, content.RefMedia, lossMedia2, mediaJSON(lossMedia2, kept), userID)
	}

	t.Run("a version and originals", func(t *testing.T) {
		f := newRecoverFixture(t, later)
		loseObject(t, f.dir, sum(mediaV2))
		loseOriginal(t, f.dir, sum(newer))
		loseOriginal(t, f.dir, sum(lonely))
		s := f.lossStore(t, 1)
		h1, h3, h5 := historyOf(t, s, content.RefMedia, mediaID), historyOf(t, s, content.RefMedia, medium3), historyOf(t, s, content.RefMedia, lossMedia)
		res, got := docsOf(t, s, true)
		if want := (AcceptLossResult{Reverted: 2, Deleted: 1}); res != want {
			t.Errorf("AcceptLoss() = %+v, want %+v", res, want)
		}
		// The medium whose original is lost goes back to the version whose original is there.
		wantLosses(t, "media", true, got,
			Loss{Action: LossRevert, Kind: content.RefMedia, ID: mediaID, Reason: "version", LostSeq: h1[1].Seq, From: h1[0].Seq},
			Loss{Action: LossRevert, Kind: content.RefMedia, ID: medium3, Reason: "original", LostSeq: h3[2].Seq, LostRef: sum(newer), From: h3[1].Seq},
			Loss{Action: LossDelete, Kind: content.RefMedia, ID: lossMedia, Reason: "original", LostSeq: h5[0].Seq, LostRef: sum(lonely)})
		if d := documentOf(t, s, content.RefMedia, medium3); d.Hash != h3[1].Hash || d.SavedBy != userID {
			t.Errorf("the medium %s is %+v, want its second version again", medium3, d.Version)
		}
		if d := documentOf(t, s, content.RefMedia, mediaID); d.Hash != h1[0].Hash || d.SavedBy != userID {
			t.Errorf("the medium %s is %+v, want its first version again", mediaID, d.Version)
		}
		records := revertRecords(t, s)
		if len(records) != 3 {
			t.Fatalf("the activity log has %d records store.revert, want 3", len(records))
		}
		wantRevert(t, records[1], content.RefMedia, medium3, asAudit(h3[2]), audit.Version{Seq: got[1].Seq, Hash: h3[1].Hash}, "",
			map[string]string{"lost": "original", "from": fmt.Sprint(h3[1].Seq)})
		wantRevert(t, records[2], content.RefMedia, lossMedia, asAudit(h5[0]), audit.Version{Seq: got[2].Seq}, "", map[string]string{"lost": "original"})
		wantMended(t, s, f.dir, sum(mediaV2), sum(newer), sum(lonely))
		wantQuiet(t, s)
	})

	t.Run("an original of an earlier version too", func(t *testing.T) {
		f := newRecoverFixture(t, later)
		loseOriginal(t, f.dir, sum(newer))
		loseOriginal(t, f.dir, sum([]byte("new original")))
		s := openStore(t, f.dir)
		h3 := historyOf(t, s, content.RefMedia, medium3)
		_, got := docsOf(t, s, true)
		wantLosses(t, "a medium", true, got,
			Loss{Action: LossRevert, Kind: content.RefMedia, ID: medium3, Reason: "original", LostSeq: h3[2].Seq, LostRef: sum(newer), From: h3[0].Seq})
		wantMended(t, s, f.dir, sum(newer), sum([]byte("new original")))
		wantQuiet(t, s)
	})
}

func TestAcceptLossSettings(t *testing.T) {
	v1 := jsonf(`{"schemaVersion": 1, "logo": %q, "frontPage": {"ja": %q}}`, mediaID, entryID)

	t.Run("a version", func(t *testing.T) {
		v2 := jsonf(`{"schemaVersion": 1, "logo": %q, "frontPage": {"ja": %q}}`, mediaID, pageID)
		f := newRecoverFixture(t, func(t *testing.T, s *Store) { putBy(t, s, SettingsKind, "", v2, otherUser) })
		loseObject(t, f.dir, sum(v2))
		s := f.lossStore(t, 1)
		h := historyOf(t, s, SettingsKind, "")
		res, got := docsOf(t, s, true)
		if want := (AcceptLossResult{Reverted: 1}); res != want {
			t.Errorf("AcceptLoss() = %+v, want %+v", res, want)
		}
		wantLosses(t, "the settings", true, got, Loss{Action: LossRevert, Kind: SettingsKind, Reason: "version", LostSeq: h[1].Seq, From: h[0].Seq})
		if d := documentOf(t, s, SettingsKind, ""); sum(d.Data) != sum(v1) || d.SavedBy != userID {
			t.Errorf("the settings are %+v, want the first version again", d.Version)
		}
		records := revertRecords(t, s)
		if len(records) != 1 {
			t.Fatalf("the activity log has %d records store.revert, want 1", len(records))
		}
		wantRevert(t, records[0], SettingsKind, "", asAudit(h[1]), audit.Version{Seq: got[0].Seq, Hash: h[0].Hash}, "",
			map[string]string{"lost": "version", "from": fmt.Sprint(h[0].Seq)})
		wantMended(t, s, f.dir, sum(v2))
		wantQuiet(t, s)
	})

	t.Run("the only version", func(t *testing.T) {
		f := newRecoverFixture(t, nil)
		loseObject(t, f.dir, sum(v1))
		loseObject(t, f.dir, f.termNow.hash)
		s := f.lossStore(t, 2)
		h := historyOf(t, s, SettingsKind, "")
		events := len(allEvents(t, s))
		leave := Loss{Action: LossLeave, Kind: SettingsKind, Reason: "version", LostSeq: h[0].Seq, Detail: noEarlierVersion}
		terms := historyOf(t, s, content.RefTerm, termID)
		revert := Loss{Action: LossRevert, Kind: content.RefTerm, ID: termID, Reason: "version", LostSeq: terms[4].Seq, From: terms[3].Seq}
		// The term's lost object is marked, and the object of the settings, which is left, is not.
		mark := Loss{Action: LossMark, Hash: f.termNow.hash, Refs: f.termNow.refs}
		for _, apply := range []bool{false, true} {
			res, got := lossOf(t, s, apply)
			if want := (AcceptLossResult{Reverted: 1, Left: 1, Objects: 1}); res != want {
				t.Errorf("AcceptLoss(Apply: %v) = %+v, want %+v", apply, res, want)
			}
			// The settings document is left, and told last, after the term that is mended and its mark.
			wantLosses(t, "the only version", apply, got, revert, mark, leave)
			if !apply && len(allEvents(t, s)) != events {
				t.Errorf("AcceptLoss without Apply wrote events")
			}
		}
		if objects, originals := marksOf(t, s); !slices.Equal(objects, []string{f.termNow.hash}) || len(originals) != 0 {
			t.Errorf("the marks are %q and %q, want only the object of the term", objects, originals)
		}
		problems := checkAll(t, s)
		wantAccepted(t, "the settings that are left", problems, f.termNow.hash)
		if !slices.ContainsFunc(problems, func(p Problem) bool { return strings.Contains(p.String(), sum(v1)) }) {
			t.Errorf("Check finds %q, want the problem of the object of the settings, which is not accepted", problemTexts(problems))
		}
		view(t, s, func(tx *Tx) error {
			if _, err := tx.Document(SettingsKind, ""); err == nil {
				t.Error("Document(settings) = nil, want an error: the version is lost")
			}
			return nil
		})
		// What is left is told again, and nothing is written for it.
		events = len(allEvents(t, s))
		if res, got := lossOf(t, s, true); res != (AcceptLossResult{Left: 1}) || len(got) != 1 || !sameLoss(got[0], leave) || len(allEvents(t, s)) != events {
			t.Errorf("the second AcceptLoss = %+v, told %+v, want only the settings, left, and no write", res, got)
		}
	})
}

// acceptRecords returns the records store.acceptLoss of the activity log of s.
func acceptRecords(t *testing.T, s *Store) []audit.Record {
	t.Helper()
	return readFiltered(t, s, audit.Filter{Action: string(audit.StoreAcceptLoss)})
}

// wantAcceptRecord checks that r is the changed store.acceptLoss of the system, with no target, and the numbers.
func wantAcceptRecord(t *testing.T, r audit.Record, objects, originals, unmarked int) {
	t.Helper()
	want := map[string]string{"objects": fmt.Sprint(objects), "originals": fmt.Sprint(originals), "unmarked": fmt.Sprint(unmarked)}
	if r.Log != audit.ActivityLog || r.Actor != audit.System || r.Action != audit.StoreAcceptLoss || !r.Changed ||
		r.Target != (audit.Target{}) || r.Before != (audit.Version{}) || r.After != (audit.Version{}) || r.Revision != "" ||
		!maps.Equal(r.Detail, want) {
		t.Errorf("the record is %+v, want the system's changed store.acceptLoss with no target and the detail %v", r, want)
	}
}

// markLoss returns the LossMarks of the objects, in the order of their hashes, and then of the originals.
func markLoss(objects, originals []thing) []Loss {
	var marks []Loss
	for _, th := range byHash(objects...) {
		marks = append(marks, Loss{Action: LossMark, Hash: th.hash, Refs: th.refs})
	}
	for _, th := range byHash(originals...) {
		marks = append(marks, Loss{Action: LossMark, Original: true, Hash: th.hash, Refs: th.refs})
	}
	return marks
}

// TestAcceptLossNotCurrent checks that what only an earlier version, an earlier revision or an original of an earlier version
// needs is marked, and that no document is written for it.
func TestAcceptLossNotCurrent(t *testing.T) {
	mid, midData := lossRevID(11), lossRev(11)
	f := newRecoverFixture(t, func(t *testing.T, s *Store) {
		addRevisionBy(t, s, pageID, mid, midData, userID)
		addRevisionBy(t, s, pageID, lossRevID(12), lossRev(12), userID)
	})
	loseObject(t, f.dir, f.termBefore.hash)
	loseObject(t, f.dir, sum(midData))
	loseOriginal(t, f.dir, f.origOld.hash)
	s := f.lossStore(t, 2)
	midRev := thing{sum(midData), []string{"revisions " + mid}}
	want := markLoss([]thing{f.termBefore, midRev}, []thing{f.origOld})
	wantResult := AcceptLossResult{Objects: 2, Originals: 1}
	term, terms, revs := documentOf(t, s, content.RefTerm, termID), historyOf(t, s, content.RefTerm, termID), revisionsOf(t, s, pageID)
	events := len(allEvents(t, s))

	res, got := lossOf(t, s, false)
	if res != wantResult || len(allEvents(t, s)) != events {
		t.Errorf("AcceptLoss() = %+v, with %d events (%d before), want %+v and no write", res, len(allEvents(t, s)), events, wantResult)
	}
	wantLosses(t, "without Apply", false, got, want...)
	for _, p := range checkAll(t, s) {
		if p.Accepted {
			t.Errorf("Check finds %s, accepted, before the marks are written", p)
		}
	}

	res, got = lossOf(t, s, true)
	if res != wantResult {
		t.Errorf("AcceptLoss(Apply) = %+v, want %+v", res, wantResult)
	}
	wantLosses(t, "with Apply", true, got, want...)
	if d := documentOf(t, s, content.RefTerm, termID); d.Seq != term.Seq || d.Hash != term.Hash || len(historyOf(t, s, content.RefTerm, termID)) != len(terms) ||
		len(revisionsOf(t, s, pageID)) != len(revs) || len(revertRecords(t, s)) != 0 {
		t.Errorf("AcceptLoss has written a document, a version, a revision or a record store.revert")
	}
	records := acceptRecords(t, s)
	if len(records) != 1 {
		t.Fatalf("the activity log has %d records store.acceptLoss, want 1", len(records))
	}
	wantAcceptRecord(t, records[0], 2, 1, 0)
	wantMended(t, s, f.dir, f.termBefore.hash, sum(midData), f.origOld.hash)
	wantQuiet(t, s)
}

func TestAcceptLossUnreadable(t *testing.T) {
	f := newRecoverFixture(t, nil)
	changeObject(t, f.dir, f.termNow.hash)
	s := openStore(t, f.dir)
	events := len(allEvents(t, s))
	for _, apply := range []bool{false, true} {
		res, got := lossOf(t, s, apply)
		if want := (AcceptLossResult{Left: 1}); res != want {
			t.Errorf("AcceptLoss(Apply: %v) = %+v, want %+v", apply, res, want)
		}
		if len(got) != 1 || !strings.Contains(got[0].Detail, "the data has the hash") {
			t.Fatalf("AcceptLoss(Apply: %v) told %+v, want one object, with why the store cannot read it", apply, got)
		}
		wantLosses(t, "an unreadable object", apply, got, Loss{Action: LossLeave, Hash: f.termNow.hash, Refs: f.termNow.refs, Detail: got[0].Detail})
		if len(allEvents(t, s)) != events {
			t.Errorf("AcceptLoss(Apply: %v) wrote events: %d, was %d", apply, len(allEvents(t, s)), events)
		}
	}
}

// TestAcceptLossUnreadableAndLost checks that a store that has an object that the engine cannot read is not mended, also
// where something else is lost.
func TestAcceptLossUnreadableAndLost(t *testing.T) {
	var lostData []byte
	f := newRecoverFixture(t, func(t *testing.T, s *Store) {
		lostData = lossTermJSON(lossTerm, "two")
		putBy(t, s, content.RefTerm, lossTerm, lossTermJSON(lossTerm, "one"), userID)
		putBy(t, s, content.RefTerm, lossTerm, lostData, userID)
	})
	loseObject(t, f.dir, sum(lostData))
	f.repair(t, 1)
	changeObject(t, f.dir, f.termBefore.hash)
	s := openStore(t, f.dir)
	events := len(allEvents(t, s))
	res, got := lossOf(t, s, true)
	if want := (AcceptLossResult{Left: 1}); res != want || len(got) != 1 {
		t.Fatalf("AcceptLoss() = %+v, told %+v, want only the object that cannot be read", res, got)
	}
	wantLosses(t, "an unreadable object", true, got, Loss{Action: LossLeave, Hash: f.termBefore.hash, Refs: f.termBefore.refs, Detail: got[0].Detail})
	if len(allEvents(t, s)) != events {
		t.Errorf("AcceptLoss wrote events: %d, was %d", len(allEvents(t, s)), events)
	}
}

// lossMixed is a store that lacks a term, a medium and two entries, in the commit of the later changes of the fixture.
func lossMixed(t *testing.T) (*recoverFixture, []string) {
	t.Helper()
	two, state, last := lossTermJSON(lossTerm, "two"), publishedEntry(lossEntryC, 63, lossRevID(21)), lossRev(22)
	f := newRecoverFixture(t, func(t *testing.T, s *Store) {
		putBy(t, s, content.RefTerm, lossTerm, lossTermJSON(lossTerm, "one"), otherUser)
		putBy(t, s, content.RefTerm, lossTerm, two, userID)
		putBy(t, s, content.RefMedia, mediaID, jsonf(`{"schemaVersion": 1, "id": %q, "hash": %q, "mimeType": "image/png"}`, mediaID, sum([]byte("x"))), otherUser)
		putBy(t, s, content.RefEntry, lossEntryC, lossDraft(lossEntryC, 63), userID)
		addRevisionBy(t, s, lossEntryC, lossRevID(20), lossRev(20), otherUser)
		update(t, s, func(tx *Tx) error {
			if _, err := tx.AddRevision(lossEntryC, lossRevID(21), lossRev(21), userID); err != nil {
				return err
			}
			_, err := tx.Put(content.RefEntry, lossEntryC, state, userID)
			return err
		})
		addRevisionBy(t, s, pageID, lossRevID(22), last, otherUser)
	})
	lost := []string{sum(two), sum(jsonf(`{"schemaVersion": 1, "id": %q, "hash": %q, "mimeType": "image/png"}`, mediaID, sum([]byte("x")))),
		sum(lossRev(21)), sum(state), sum(last)}
	for _, h := range lost {
		loseObject(t, f.dir, h)
	}
	return f, lost
}

// TestAcceptLossDryRun checks that AcceptLoss without Apply tells what it does with Apply, in the same order, and writes
// nothing.
func TestAcceptLossDryRun(t *testing.T) {
	f, lost := lossMixed(t)
	s := f.lossStore(t, len(lost))
	events := len(allEvents(t, s))
	res, dry := lossOf(t, s, false)
	if want := (AcceptLossResult{Reverted: 3, Copied: 2, Objects: 5}); res != want {
		t.Errorf("AcceptLoss() = %+v, want %+v", res, want)
	}
	if len(allEvents(t, s)) != events {
		t.Errorf("AcceptLoss without Apply wrote events: %d, was %d", len(allEvents(t, s)), events)
	}
	for i, l := range dry {
		if l.Seq != 0 || l.Revision != "" {
			t.Errorf("AcceptLoss without Apply told %+v at %d, want no version and no revision", l, i)
		}
	}
	// In the order of the kinds and IDs: the entries with their revert and copy, the medium, and the term; then the marks of
	// the objects, in the order of their hashes.
	var order []string
	for _, l := range docLosses(dry) {
		order = append(order, fmt.Sprintf("%d %s %s", l.Action, l.Kind, l.ID))
	}
	want := []string{
		fmt.Sprintf("%d entry %s", LossCopyRevision, pageID),
		fmt.Sprintf("%d entry %s", LossRevert, lossEntryC), fmt.Sprintf("%d entry %s", LossCopyRevision, lossEntryC),
		fmt.Sprintf("%d media %s", LossRevert, mediaID),
		fmt.Sprintf("%d term %s", LossRevert, lossTerm),
	}
	if !slices.Equal(order, want) {
		t.Errorf("AcceptLoss tells %q, want %q", order, want)
	}
	wantMarkHashes(t, dry, lost, nil)
	if i := slices.IndexFunc(dry, func(l Loss) bool { return l.Action == LossMark }); i != len(dry)-5 {
		t.Errorf("AcceptLoss tells the marks from %d of %d things, want the last 5", i, len(dry))
	}

	res, applied := lossOf(t, s, true)
	if want := (AcceptLossResult{Reverted: 3, Copied: 2, Objects: 5}); res != want {
		t.Errorf("AcceptLoss(Apply) = %+v, want %+v", res, want)
	}
	wantLosses(t, "with Apply", true, applied, dry...)
	wantMended(t, s, f.dir, lost...)
	wantQuiet(t, s)
}

// wantMarkHashes checks that the LossMarks of got name the objects, in the order of their hashes, and then the originals, in
// the same order, each with what points at it.
func wantMarkHashes(t *testing.T, got []Loss, objects, originals []string) {
	t.Helper()
	var hashes []string
	var wantOriginal []bool
	for _, h := range slices.Sorted(slices.Values(objects)) {
		hashes, wantOriginal = append(hashes, h), append(wantOriginal, false)
	}
	for _, h := range slices.Sorted(slices.Values(originals)) {
		hashes, wantOriginal = append(hashes, h), append(wantOriginal, true)
	}
	var marks []Loss
	for _, l := range got {
		if l.Action == LossMark {
			marks = append(marks, l)
		}
	}
	if len(marks) != len(hashes) {
		t.Errorf("AcceptLoss told %d marks, want %d: %+v", len(marks), len(hashes), marks)
		return
	}
	for i, l := range marks {
		if l.Hash != hashes[i] || l.Original != wantOriginal[i] || len(l.Refs) == 0 || l.Detail != "" || l.Kind != "" || l.ID != "" {
			t.Errorf("AcceptLoss told the mark %+v at %d, want the %s %s with what points at it", l, i,
				map[bool]string{false: "object", true: "original"}[wantOriginal[i]], hashes[i])
		}
	}
}

// commitsOfRevert returns the commit of each record store.revert, in the order of the records.
func commitsOfRevert(t *testing.T, s *Store) []uint64 {
	t.Helper()
	var commits []uint64
	for _, e := range rawEvents(t, s) {
		if r, err := audit.Decode(e.Data); err == nil && r.Action == audit.StoreRevert {
			commits = append(commits, e.Seq)
		}
	}
	return commits
}

// TestAcceptLossBatches checks that the documents are mended in commits of at most recoverBatch bytes of data, in the
// order of the documents, each with its record, and that the data of an entry's version and revision are in one commit.
func TestAcceptLossBatches(t *testing.T) {
	defer func(n int64) { recoverBatch = n }(recoverBatch)

	t.Run("one commit", func(t *testing.T) {
		f, lost := lossMixed(t)
		s := f.lossStore(t, len(lost))
		_, got := docsOf(t, s, true)
		if len(got) != 5 {
			t.Fatalf("AcceptLoss told %d things, want 5", len(got))
		}
		commits := commitsOfRevert(t, s)
		if len(commits) != 4 || slices.Max(commits) != slices.Min(commits) {
			t.Errorf("the records store.revert are in the commits %v, want 4 records in one", commits)
		}
	})

	t.Run("a commit for each document", func(t *testing.T) {
		recoverBatch = 1
		f, lost := lossMixed(t)
		s := f.lossStore(t, len(lost))
		var told []string
		marks := 0
		res, err := s.AcceptLoss(t.Context(), AcceptLossOptions{Apply: true}, func(l Loss) {
			if l.Action == LossMark {
				marks++
				return
			}
			// A commit is told after it is made.
			told = append(told, fmt.Sprintf("%s %s:%d", l.Kind, l.ID, len(commitsOfRevert(t, s))))
		})
		if err != nil || res != (AcceptLossResult{Reverted: 3, Copied: 2, Objects: 5}) || marks != 5 {
			t.Fatalf("AcceptLoss() = %+v, %v, with %d marks told", res, err, marks)
		}
		commits := commitsOfRevert(t, s)
		if len(commits) != 4 || !slices.IsSorted(commits) || len(slices.Compact(slices.Clone(commits))) != 4 {
			t.Errorf("the records store.revert are in the commits %v, want 4 records in 4 commits", commits)
		}
		// The entry that has a version and a revision is in one commit, which has one record: the commits tell 1, 2, 2, 3 and 4.
		want := []string{
			fmt.Sprintf("entry %s:1", pageID),
			fmt.Sprintf("entry %s:2", lossEntryC), fmt.Sprintf("entry %s:2", lossEntryC),
			fmt.Sprintf("media %s:3", mediaID),
			fmt.Sprintf("term %s:4", lossTerm),
		}
		if !slices.Equal(told, want) {
			t.Errorf("AcceptLoss told %q, want %q", told, want)
		}
		wantMended(t, s, f.dir, lost...)
		wantQuiet(t, s)
	})

	t.Run("the marks in commits of at most markBatch rows", func(t *testing.T) {
		defer func(n int) { markBatch = n }(markBatch)
		markBatch = 2
		f, lost := lossMixed(t)
		s := f.lossStore(t, len(lost))
		var told []int
		res, err := s.AcceptLoss(t.Context(), AcceptLossOptions{Apply: true}, func(l Loss) {
			if l.Action == LossMark {
				// A mark is told after its commit.
				told = append(told, len(acceptRecords(t, s)))
			}
		})
		if err != nil || res != (AcceptLossResult{Reverted: 3, Copied: 2, Objects: 5}) {
			t.Fatalf("AcceptLoss() = %+v, %v", res, err)
		}
		if want := []int{1, 1, 2, 2, 3}; !slices.Equal(told, want) {
			t.Errorf("the marks are told after %v records store.acceptLoss, want %v", told, want)
		}
		records := acceptRecords(t, s)
		if len(records) != 3 {
			t.Fatalf("the activity log has %d records store.acceptLoss, want 3", len(records))
		}
		for i, objects := range []int{2, 2, 1} {
			wantAcceptRecord(t, records[i], objects, 0, 0)
		}
		wantMended(t, s, f.dir, lost...)
		wantQuiet(t, s)
	})

	t.Run("at the limit", func(t *testing.T) {
		f, lost := lossMixed(t)
		s := f.lossStore(t, len(lost))
		// The first two documents write the revision that pageID copies, and the draft and the revision that lossEntryC
		// saves again and copies; the limit is the size of that, so the next document makes a commit of its own.
		var limit int64
		view(t, s, func(tx *Tx) error {
			for _, id := range []string{revision3, lossRevID(20)} {
				r, err := tx.Revision(id)
				if err != nil {
					return err
				}
				limit += int64(len(r.Data))
			}
			return nil
		})
		limit += int64(len(lossDraft(lossEntryC, 63))) + 2*fixOverhead
		recoverBatch = limit
		_, got := docsOf(t, s, true)
		if len(got) != 5 {
			t.Fatalf("AcceptLoss told %d things, want 5", len(got))
		}
		commits := commitsOfRevert(t, s)
		if len(commits) != 4 || commits[0] != commits[1] || commits[2] == commits[1] {
			t.Errorf("the records store.revert are in the commits %v, want the first two together, and the next in a commit that follows", commits)
		}
	})
}

// TestAcceptLossChanged checks that a document that is saved between the walk and its commit is not written over, and that
// the next AcceptLoss has nothing to do for it.
func TestAcceptLossChanged(t *testing.T) {
	defer func(n int64) { recoverBatch = n }(recoverBatch)
	recoverBatch = 1
	f, lost := lossMixed(t)
	s := f.lossStore(t, len(lost))
	changed := lossTermJSON(lossTerm, "changed")
	_, err := s.AcceptLoss(t.Context(), AcceptLossOptions{Apply: true}, func(l Loss) {
		if l.ID == pageID {
			putBy(t, s, content.RefTerm, lossTerm, changed, userID)
		}
	})
	if err == nil || !strings.Contains(err.Error(), "it has changed since AcceptLoss read it") {
		t.Fatalf("AcceptLoss() = %v, want the error that the term has changed", err)
	}
	if d := documentOf(t, s, content.RefTerm, lossTerm); sum(d.Data) != sum(changed) {
		t.Errorf("the term is %+v, want the version that was saved in between", d.Version)
	}
	if records := revertRecords(t, s); len(records) != 3 || len(acceptRecords(t, s)) != 0 {
		t.Errorf("the activity log has %d records store.revert and %d store.acceptLoss, want the 3 of the documents that were mended, and none of marks",
			len(records), len(acceptRecords(t, s)))
	}
	// The next one has no document to mend, and marks the five objects, the term's too, which is an earlier version now.
	if res, got := lossOf(t, s, true); res != (AcceptLossResult{Objects: 5}) || len(docLosses(got)) != 0 {
		t.Errorf("the next AcceptLoss = %+v, told %+v, want only the five marks", res, got)
	}
	wantMended(t, s, f.dir, lost...)
	wantQuiet(t, s)
}

func TestAcceptLossRefusals(t *testing.T) {
	f, lost := lossMixed(t)
	s := f.lossStore(t, len(lost))
	events := len(allEvents(t, s))
	reader, err := openLogReader(f.dir, repairOptions())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close() })
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tt := range []struct {
		name   string
		ctx    context.Context
		s      *Store
		is     error
		text   string
		applys []bool
	}{
		{"a store opened to read only", t.Context(), reader, nil, "the store is opened to read only", []bool{true}},
		{"an ended context", ended, s, context.Canceled, "", []bool{false, true}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, apply := range tt.applys {
				res, err := tt.s.AcceptLoss(tt.ctx, AcceptLossOptions{Apply: apply}, func(l Loss) { t.Errorf("AcceptLoss told %+v", l) })
				switch {
				case err == nil:
					t.Fatalf("AcceptLoss() = %+v, want an error", res)
				case tt.is != nil && !errors.Is(err, tt.is):
					t.Errorf("AcceptLoss() = %v, want an error that is %v", err, tt.is)
				case !strings.Contains(err.Error(), tt.text):
					t.Errorf("AcceptLoss() = %v, want it to say %q", err, tt.text)
				}
				if res != (AcceptLossResult{}) {
					t.Errorf("AcceptLoss() = %+v with an error, want nothing done", res)
				}
			}
		})
	}
	if len(allEvents(t, s)) != events {
		t.Errorf("the refusals wrote events: %d, was %d", len(allEvents(t, s)), events)
	}
	// Nothing was mended by the refusals.
	if res, _ := lossOf(t, s, true); res != (AcceptLossResult{Reverted: 3, Copied: 2, Objects: 5}) {
		t.Errorf("AcceptLoss() after the refusals = %+v, want everything mended", res)
	}
}

// TestAcceptLossConnectionEnds ends the connection of the store at the n-th Write call of an AcceptLoss, for each n, and checks
// that it fails with ErrUnavailable and that the next one goes on, so that every document has one record in the end.
func TestAcceptLossConnectionEnds(t *testing.T) {
	defer func(n int64) { recoverBatch = n }(recoverBatch)
	recoverBatch = 1
	f, lost := lossMixed(t)
	f.repair(t, len(lost))
	s, w := openCounted(t, f.dir, dbwire.RoleWriter)
	failed := 0
	for n := int64(2); ; n++ {
		if n > 400 {
			t.Fatal("AcceptLoss() fails when the connection ends at each of the Write calls 2 to 400")
		}
		w.cut(n)
		_, err := s.AcceptLoss(t.Context(), AcceptLossOptions{Apply: true}, nil)
		w.cutAt.Store(0)
		if err == nil {
			break
		}
		if !errors.Is(err, ErrUnavailable) || errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("AcceptLoss() with the connection ended at the Write call %d = %v, want an error that is ErrUnavailable", n, err)
		}
		failed++
	}
	if failed < 2 {
		t.Errorf("AcceptLoss() failed %d times when the connection ended at the Write calls 2 and after, want at least 2", failed)
	}
	wantMended(t, s, f.dir, lost...)
	wantQuiet(t, s)
	targets := map[string]int{}
	for _, r := range revertRecords(t, s) {
		targets[r.Target.ID]++
	}
	want := map[string]int{pageID: 1, lossEntryC: 1, mediaID: 1, lossTerm: 1}
	if !maps.Equal(targets, want) {
		t.Errorf("the records store.revert are %v, want one for each of %v", targets, want)
	}
	// The five marks are in one commit, whichever of the runs has made it.
	if records := acceptRecords(t, s); len(records) != 1 {
		t.Errorf("the activity log has %d records store.acceptLoss, want 1", len(records))
	} else {
		wantAcceptRecord(t, records[0], 5, 0, 0)
	}
}

// tryLoss calls AcceptLoss of s with o, and returns what it tells, and its error.
func tryLoss(t *testing.T, s *Store, o AcceptLossOptions) (AcceptLossResult, []Loss, error) {
	t.Helper()
	var got []Loss
	res, err := s.AcceptLoss(t.Context(), o, func(l Loss) { got = append(got, l) })
	return res, got, err
}

// newerMedium is the change of the fixture that gives the medium medium3 an original that the test can damage.
func newerMedium(newer []byte) func(t *testing.T, s *Store) {
	return func(t *testing.T, s *Store) {
		putOriginal(t, s, newer)
		putBy(t, s, content.RefMedia, medium3, mediaJSON(medium3, newer), userID)
	}
}

// TestAcceptLossUnreadableOriginal checks that an original that the store cannot read, and that is not lost (not there, other
// data than its name, or too large), is left, with nothing else decided and nothing written, with Apply too: the medium is not
// saved again with an earlier version, and the original has no mark. What is lost is mended as before.
func TestAcceptLossUnreadableOriginal(t *testing.T) {
	newer := []byte("newer original")
	t.Run("a file that cannot be opened", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("a file that the daemon cannot open needs a user that is not root")
		}
		f := newRecoverFixture(t, newerMedium(newer))
		p := originalPath(f.dir, sum(newer))
		if err := os.Chmod(p, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(p, 0o600) })
		s := openStore(t, f.dir)
		h := historyOf(t, s, content.RefMedia, medium3)
		before := documentOf(t, s, content.RefMedia, medium3)
		events := len(allEvents(t, s))
		for _, apply := range []bool{false, true} {
			res, got := lossOf(t, s, apply)
			if want := (AcceptLossResult{Left: 1}); res != want || len(got) != 1 || !strings.Contains(got[0].Detail, "permission denied") {
				t.Fatalf("AcceptLoss(Apply: %v) = %+v, told %+v, want one original that is left, with the reason", apply, res, got)
			}
			wantLosses(t, "an original that cannot be opened", apply, got, Loss{Action: LossLeave, Original: true, Hash: sum(newer),
				Refs: []string{fmt.Sprintf("media %s version %d", medium3, h[2].Seq)}, Detail: got[0].Detail})
			if len(allEvents(t, s)) != events {
				t.Errorf("AcceptLoss(Apply: %v) wrote events: %d, was %d", apply, len(allEvents(t, s)), events)
			}
		}
		if d := documentOf(t, s, content.RefMedia, medium3); d.Seq != before.Seq {
			t.Errorf("the medium is the version %d after AcceptLoss, want the version %d: its original is not lost", d.Seq, before.Seq)
		}
		if objects, originals := marksOf(t, s); len(objects) != 0 || len(originals) != 0 {
			t.Errorf("the marks are %q and %q, want none", objects, originals)
		}
		if err := os.Chmod(p, 0o600); err != nil {
			t.Fatal(err)
		}
		if res, got := lossOf(t, s, true); res != (AcceptLossResult{}) || len(got) != 0 {
			t.Errorf("AcceptLoss() after the file can be read = %+v, told %+v, want nothing", res, got)
		}
	})

	for _, tt := range []struct {
		name   string
		damage func(t *testing.T, path string)
	}{
		{"an original that is not there", func(t *testing.T, path string) {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}},
		{"an original with other data", func(t *testing.T, path string) { writeFile(t, path, []byte("other data")) }},
		{"an original that is too large", func(t *testing.T, path string) {
			if err := os.Truncate(path, content.MaxMediaBytes+1); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newRecoverFixture(t, newerMedium(newer))
			tt.damage(t, originalPath(f.dir, sum(newer)))
			s := openStore(t, f.dir)
			h := historyOf(t, s, content.RefMedia, medium3)
			res, got := docsOf(t, s, true)
			if want := (AcceptLossResult{Reverted: 1}); res != want {
				t.Errorf("AcceptLoss() = %+v, want %+v", res, want)
			}
			wantLosses(t, tt.name, true, got,
				Loss{Action: LossRevert, Kind: content.RefMedia, ID: medium3, Reason: LossReasonOriginal, LostSeq: h[2].Seq, LostRef: sum(newer), From: h[1].Seq})
			if _, originals := marksOf(t, s); !slices.Equal(originals, []string{sum(newer)}) {
				t.Errorf("the marks of originals are %q, want the original that is lost", originals)
			}
			wantQuiet(t, s)
		})
	}
}

// TestAcceptLossAllOriginalsLost checks that AcceptLoss refuses, with Apply or not, when every original that the current media
// point at is lost, and tells and writes nothing; that AllOriginalsLost lets it go on; and that it goes on as before when one
// is not lost.
func TestAcceptLossAllOriginalsLost(t *testing.T) {
	f := newRecoverFixture(t, nil)
	loseOriginal(t, f.dir, f.origX.hash)
	loseOriginal(t, f.dir, f.origNew.hash)
	s := openStore(t, f.dir)
	events := len(allEvents(t, s))
	for _, apply := range []bool{false, true} {
		res, got, err := tryLoss(t, s, AcceptLossOptions{Apply: apply})
		if !errors.Is(err, ErrAllOriginalsLost) || !strings.HasSuffix(err.Error(), "(2 originals)") || res != (AcceptLossResult{}) || len(got) != 0 {
			t.Errorf("AcceptLoss(Apply: %v) = %+v, told %+v, %v, want ErrAllOriginalsLost for 2 originals, and nothing told", apply, res, got, err)
		}
		if len(allEvents(t, s)) != events {
			t.Errorf("AcceptLoss(Apply: %v) wrote events: %d, was %d", apply, len(allEvents(t, s)), events)
		}
	}

	// With AllOriginalsLost it goes on, as before: the medium that has an earlier version gets it again, the other is deleted.
	h1, h3 := historyOf(t, s, content.RefMedia, mediaID), historyOf(t, s, content.RefMedia, medium3)
	res, got, err := tryLoss(t, s, AcceptLossOptions{AllOriginalsLost: true})
	if want := (AcceptLossResult{Reverted: 1, Deleted: 1, Originals: 2}); err != nil || res != want {
		t.Fatalf("AcceptLoss(AllOriginalsLost) = %+v, %v, want %+v", res, err, want)
	}
	marks := markLoss(nil, []thing{f.origX, f.origNew})
	wantLosses(t, "all originals lost", false, got,
		Loss{Action: LossDelete, Kind: content.RefMedia, ID: mediaID, Reason: LossReasonOriginal, LostSeq: h1[0].Seq, LostRef: f.origX.hash},
		Loss{Action: LossRevert, Kind: content.RefMedia, ID: medium3, Reason: LossReasonOriginal, LostSeq: h3[1].Seq, LostRef: f.origNew.hash, From: h3[0].Seq},
		marks[0], marks[1])
	if res, _, err := tryLoss(t, s, AcceptLossOptions{Apply: true, AllOriginalsLost: true}); err != nil || res.Reverted != 1 {
		t.Errorf("AcceptLoss(Apply, AllOriginalsLost) = %+v, %v, want the medium saved again", res, err)
	}
	wantMended(t, s, f.dir, f.origX.hash, f.origNew.hash)
	wantQuiet(t, s)

	// One that is not lost: no refusal.
	f = newRecoverFixture(t, nil)
	loseOriginal(t, f.dir, f.origX.hash)
	s = openStore(t, f.dir)
	if res, _, err := tryLoss(t, s, AcceptLossOptions{Apply: true}); err != nil || res.Deleted != 1 || res.Originals != 1 {
		t.Errorf("AcceptLoss(Apply) with one original lost = %+v, %v, want the medium deleted and its original marked", res, err)
	}
}

// TestAcceptLossOriginalsNotKnown checks that the refusal for originals that are all lost does not stand where the current
// media documents tell no original, as when their objects are lost: they are mended as before.
func TestAcceptLossOriginalsNotKnown(t *testing.T) {
	f := newRecoverFixture(t, nil)
	loseObject(t, f.dir, f.medium.hash)
	loseObject(t, f.dir, sum(mediaJSON(medium3, []byte("new original"))))
	s := f.lossStore(t, 2)
	for _, apply := range []bool{false, true} {
		res, _, err := tryLoss(t, s, AcceptLossOptions{Apply: apply})
		if want := (AcceptLossResult{Reverted: 1, Deleted: 1, Objects: 2}); err != nil || res != want {
			t.Errorf("AcceptLoss(Apply: %v) = %+v, %v, want %+v", apply, res, err, want)
		}
	}
	wantQuiet(t, s)
}

// TestAcceptLossLostReadableEntry checks that an entry whose every version publishes the lost revision is deleted, though its
// last revision can be read.
func TestAcceptLossLostReadableEntry(t *testing.T) {
	r1, r2 := lossRevID(31), lossRevID(32)
	data1 := lossRev(31)
	f := newRecoverFixture(t, func(t *testing.T, s *Store) {
		update(t, s, func(tx *Tx) error {
			if _, err := tx.Put(content.RefEntry, lossEntryD, publishedEntry(lossEntryD, 64, r1), userID); err != nil {
				return err
			}
			_, err := tx.AddRevision(lossEntryD, r1, data1, userID)
			return err
		})
		addRevisionBy(t, s, lossEntryD, r2, lossRev(32), userID)
	})
	loseObject(t, f.dir, sum(data1))
	s := f.lossStore(t, 1)
	h := historyOf(t, s, content.RefEntry, lossEntryD)
	res, got := docsOf(t, s, true)
	if want := (AcceptLossResult{Deleted: 1}); res != want {
		t.Errorf("AcceptLoss() = %+v, want %+v", res, want)
	}
	wantLosses(t, "a published revision that every version names", true, got,
		Loss{Action: LossDelete, Kind: content.RefEntry, ID: lossEntryD, Reason: LossReasonPublishedRevision, LostSeq: h[0].Seq, LostRef: r1})
	wantMended(t, s, f.dir, sum(data1))
	wantQuiet(t, s)
}

// TestAcceptLossReader checks that AcceptLoss without Apply works in a store that is opened to read only, and tells what the
// writer's does and writes nothing, also in a store of the table schema 10, which stays as it is.
func TestAcceptLossReader(t *testing.T) {
	t.Run("a reader tells what the writer tells", func(t *testing.T) {
		f, lost := lossMixed(t)
		s := f.lossStore(t, len(lost))
		reader, err := openLogReader(f.dir, repairOptions())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = reader.Close() })
		events := len(allEvents(t, s))
		wres, wgot := lossOf(t, s, false)
		rres, rgot := lossOf(t, reader, false)
		if rres != wres || !reflect.DeepEqual(rgot, wgot) || len(wgot) == 0 {
			t.Errorf("AcceptLoss() of the reader = %+v, told %+v, want what the writer's is: %+v, told %+v", rres, rgot, wres, wgot)
		}
		if len(allEvents(t, s)) != events {
			t.Errorf("AcceptLoss of the reader wrote events: %d, was %d", len(allEvents(t, s)), events)
		}
		if _, err := reader.AcceptLoss(t.Context(), AcceptLossOptions{Apply: true}, nil); err == nil ||
			!strings.Contains(err.Error(), "the store is opened to read only") {
			t.Errorf("AcceptLoss(Apply) of the reader = %v, want the error that it is opened to read only", err)
		}
	})

	t.Run("a store of the schema 10", func(t *testing.T) {
		f, lost := lossMixed(t)
		s := f.lossStore(t, len(lost))
		rawUpdate(t, s, func(tx *logdb.Tx) error { return tx.Put(tableMeta, []byte(metaSchema), []byte{10}) })
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		reader, err := openLogReader(f.dir, repairOptions())
		if err != nil {
			t.Fatalf("openLogReader() of a store of the schema 10 = %v", err)
		}
		t.Cleanup(func() { _ = reader.Close() })
		seq := engineSeq(t, daemonOf(t, reader))
		res, got := lossOf(t, reader, false)
		if want := (AcceptLossResult{Reverted: 3, Copied: 2, Objects: 5}); res != want || len(got) != 10 {
			t.Errorf("AcceptLoss() of a store of the schema 10 = %+v, told %d things, want %+v and 10 things", res, len(got), want)
		}
		if schema := rawTable(t, reader, tableMeta); !slices.ContainsFunc(schema, func(row [2]string) bool { return row[0] == metaSchema && row[1] == "\n" }) {
			t.Errorf("the table meta of the store of the schema 10 is %q after AcceptLoss, want the schema 10", schema)
		}
		if got := engineSeq(t, daemonOf(t, reader)); got != seq {
			t.Errorf("the last commit of the daemon is %d after AcceptLoss, want %d", got, seq)
		}
	})
}

// TestAcceptLossOriginalCheckFails checks that an original that cannot be checked because the daemon cannot be reached ends
// AcceptLoss with that error, and is not taken for a lost original: nothing is told or written.
func TestAcceptLossOriginalCheckFails(t *testing.T) {
	newer := []byte("newer original")
	f := newRecoverFixture(t, newerMedium(newer))
	s := openStore(t, f.dir)
	events := len(allEvents(t, s))
	s.hook = func(point string) error {
		if point == "acceptLoss:verifyOriginal" {
			return fmt.Errorf("the daemon cannot be reached: %w", ErrUnavailable)
		}
		return nil
	}
	for _, apply := range []bool{false, true} {
		res, got, err := tryLoss(t, s, AcceptLossOptions{Apply: apply})
		if !errors.Is(err, ErrUnavailable) || res != (AcceptLossResult{}) || len(got) != 0 {
			t.Errorf("AcceptLoss(Apply: %v) when an original cannot be checked = %+v, told %+v, %v, want an error that is ErrUnavailable and nothing told",
				apply, res, got, err)
		}
		if len(allEvents(t, s)) != events {
			t.Errorf("AcceptLoss(Apply: %v) wrote events: %d, was %d", apply, len(allEvents(t, s)), events)
		}
	}
}

// smallCommitStore repairs the data directory of f, which has lost dropped objects, and opens it as its writer, with a daemon
// whose commits are at most limit bytes.
func smallCommitStore(t *testing.T, f *recoverFixture, dropped int, limit int64) *Store {
	t.Helper()
	f.repair(t, dropped)
	o := repairOptions()
	o.limits = &dbtest.Limits{CommitsPerSecond: -1, MinFree: -1, MinFreeInodes: -1, Commit: limit}
	s, err := open(f.dir, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// TestAcceptLossCommitSize checks that the commits of the documents and of the marks are bounded by their number, besides the
// bytes of the data, so that a store that lost many documents is mended in commits that the daemon takes, and that the
// numbers that are set are far under the limit of a daemon: a daemon that takes 8192 bytes in a commit takes 4 documents and
// 20 marks, and a commit of the usual size takes the most that are set.
func TestAcceptLossCommitSize(t *testing.T) {
	const n, limit = 40, 8192
	defaultFix, defaultMark := fixBatch, markBatch
	defer func() { fixBatch, markBatch = defaultFix, defaultMark }()

	for _, kind := range []string{"deletions", "reversions"} {
		t.Run(kind, func(t *testing.T) {
			var lost []string
			f := newRecoverFixture(t, func(t *testing.T, s *Store) {
				for i := range n {
					id := fmt.Sprintf("trm_01JE00000000000000000%05d", 100+i)
					if kind == "reversions" {
						putBy(t, s, content.RefTerm, id, lossTermJSON(id, fmt.Sprintf("first-%d", i)), userID)
					}
					data := lossTermJSON(id, fmt.Sprintf("bulk-%d", i))
					putBy(t, s, content.RefTerm, id, data, userID)
					lost = append(lost, sum(data))
				}
			})
			for _, h := range lost {
				loseObject(t, f.dir, h)
			}
			s := smallCommitStore(t, f, n, limit)

			fixBatch, markBatch = 4, 20
			res, err := s.AcceptLoss(t.Context(), AcceptLossOptions{Apply: true}, nil)
			want := AcceptLossResult{Deleted: n, Objects: n}
			if kind == "reversions" {
				want = AcceptLossResult{Reverted: n, Objects: n}
			}
			if err != nil || res != want {
				t.Fatalf("AcceptLoss() with 4 documents in a commit = %+v, %v, want %+v", res, err, want)
			}
			commits := commitsOfRevert(t, s)
			if len(commits) != n || len(slices.Compact(slices.Clone(commits))) != n/4 {
				t.Errorf("the %d records store.revert are in %d commits, want %d", len(commits), len(slices.Compact(slices.Clone(commits))), n/4)
			}
			if records := acceptRecords(t, s); len(records) != n/20 {
				t.Errorf("the activity log has %d records store.acceptLoss, want %d", len(records), n/20)
			}
			wantMended(t, s, f.dir, lost...)
			wantQuiet(t, s)

			// 4 documents and 20 marks fit in what the daemon takes, so a document and a mark are at most 2048 and 409 bytes.
			usual := dbtest.Limits{}.WithDefaults().Commit
			if int64(defaultFix)*(limit/4) > usual/2 || int64(defaultMark)*(limit/20) > usual/2 {
				t.Errorf("the commits of %d documents and of %d marks may be over half of what a daemon takes, %d bytes", defaultFix, defaultMark, usual)
			}
		})
	}
}

// lostTerms is the fixture of terms whose current version is lost, in the order of their IDs, each saved a first time before
// if earlier says so (it is saved again then, and deleted if not). It returns the IDs and the hashes of the lost objects.
func lostTerms(t *testing.T, earlier ...bool) (f *recoverFixture, ids, lost []string) {
	t.Helper()
	f = newRecoverFixture(t, func(t *testing.T, s *Store) {
		for i, first := range earlier {
			id := fmt.Sprintf("trm_01JE00000000000000000%05d", 100+i)
			if first {
				putBy(t, s, content.RefTerm, id, lossTermJSON(id, fmt.Sprintf("first-%d", i)), userID)
			}
			data := lossTermJSON(id, fmt.Sprintf("bulk-%d", i))
			putBy(t, s, content.RefTerm, id, data, userID)
			ids = append(ids, id)
			lost = append(lost, sum(data))
		}
	})
	for _, h := range lost {
		loseObject(t, f.dir, h)
	}
	return f, ids, lost
}

// TestAcceptLossCommitSplit checks that a commit that the daemon refuses as too large is written as two, as often as it takes,
// when the guess of fixOverhead is too small for the rows of the documents: the documents are written in the order of the
// documents, each with its record, and told after the commit that has it; that one document that is too large ends
// AcceptLoss with that error, after what was written before it; and that another error does not split the commit.
func TestAcceptLossCommitSplit(t *testing.T) {
	const n, limit = 40, 8192
	defaultFix, defaultMark, defaultOverhead := fixBatch, markBatch, fixOverhead
	defer func() { fixBatch, markBatch, fixOverhead = defaultFix, defaultMark, defaultOverhead }()

	for _, kind := range []string{"deletions", "reversions"} {
		t.Run(kind, func(t *testing.T) {
			f, ids, lost := lostTerms(t, slices.Repeat([]bool{kind == "reversions"}, n)...)
			s := smallCommitStore(t, f, n, limit)

			// The guess is one commit of all the documents, with no bytes counted for their rows. The daemon takes a commit of
			// 5 documents (a document has between 820 and 1638 bytes), not of 10: 40, 20 and 10 documents are refused.
			fixBatch, markBatch, fixOverhead = n, 20, 0
			var told []string
			res, err := s.AcceptLoss(t.Context(), AcceptLossOptions{Apply: true}, func(l Loss) {
				if l.Action != LossMark {
					told = append(told, fmt.Sprintf("%s:%d", l.ID, len(commitsOfRevert(t, s))))
				}
			})
			want := AcceptLossResult{Deleted: n, Objects: n}
			if kind == "reversions" {
				want = AcceptLossResult{Reverted: n, Objects: n}
			}
			if err != nil || res != want {
				t.Fatalf("AcceptLoss() with a commit of %d documents that is too large = %+v, %v, want %+v", n, res, err, want)
			}
			var wantTold []string
			for i, id := range ids {
				wantTold = append(wantTold, fmt.Sprintf("%s:%d", id, (i/5+1)*5))
			}
			if !slices.Equal(told, wantTold) {
				t.Errorf("AcceptLoss told %q, want %q", told, wantTold)
			}
			commits := commitsOfRevert(t, s)
			if len(commits) != n || !slices.IsSorted(commits) || len(slices.Compact(slices.Clone(commits))) != n/5 {
				t.Errorf("the %d records store.revert are in the commits %v, want %d commits of 5 records", len(commits), commits, n/5)
			}
			records := revertRecords(t, s)
			if len(records) != n {
				t.Fatalf("the activity log has %d records store.revert, want %d", len(records), n)
			}
			for i, r := range records {
				if r.Target.ID != ids[i] || r.Detail["lost"] != string(LossReasonVersion) {
					t.Errorf("the record %d store.revert is %+v, want the one of %s", i, r, ids[i])
				}
			}
			if records := acceptRecords(t, s); len(records) != n/20 {
				t.Errorf("the activity log has %d records store.acceptLoss, want %d", len(records), n/20)
			}
			wantMended(t, s, f.dir, lost...)
			wantQuiet(t, s)
		})
	}

	t.Run("revisions", func(t *testing.T) {
		// The commits of copies of revisions go through AddRevision, which adds the rows of the revision and of the entry.
		const entries = 12
		fixBatch, markBatch, fixOverhead = entries, 20, 0
		var ids, lost []string
		f := newRecoverFixture(t, func(t *testing.T, s *Store) {
			for i := range entries {
				id := fmt.Sprintf("ent_01JE00000000000000000%05d", 100+i)
				putBy(t, s, content.RefEntry, id, lossDraft(id, 200+i), userID)
				addRevisionBy(t, s, id, lossRevID(2000+2*i), lossRev(2000+2*i), userID)
				addRevisionBy(t, s, id, lossRevID(2001+2*i), lossRev(2001+2*i), userID)
				ids = append(ids, id)
				lost = append(lost, sum(lossRev(2001+2*i)))
			}
		})
		for _, h := range lost {
			loseObject(t, f.dir, h)
		}
		s := smallCommitStore(t, f, entries, limit)

		var copied []Loss
		res, err := s.AcceptLoss(t.Context(), AcceptLossOptions{Apply: true}, func(l Loss) {
			if l.Action == LossCopyRevision {
				copied = append(copied, l)
			}
		})
		if want := (AcceptLossResult{Copied: entries, Objects: entries}); err != nil || res != want {
			t.Fatalf("AcceptLoss() with a commit of %d entries that is too large = %+v, %v, want %+v", entries, res, err, want)
		}
		for i, l := range copied {
			if l.ID != ids[i] || l.FromRevision != lossRevID(2000+2*i) || l.Revision == "" {
				t.Errorf("AcceptLoss told the copy %+v at %d, want the one of %s, of the revision %s, with the revision that it has added",
					l, i, ids[i], lossRevID(2000+2*i))
			}
		}
		commits := commitsOfRevert(t, s)
		if len(commits) != entries || len(slices.Compact(slices.Clone(commits))) < 2 {
			t.Errorf("the %d records store.revert are in the commits %v, want them split", len(commits), commits)
		}
		wantMended(t, s, f.dir, lost...)
		wantQuiet(t, s)
	})

	t.Run("a document that is too large", func(t *testing.T) {
		// A daemon that takes 1000 bytes in a commit takes the deletion of the first term, and not the reversion of the second.
		f, ids, _ := lostTerms(t, false, true)
		s := smallCommitStore(t, f, 2, 1000)
		events := len(allEvents(t, s))

		fixBatch, markBatch, fixOverhead = 2, 20, 0
		res, got, err := tryLoss(t, s, AcceptLossOptions{Apply: true})
		if !errors.Is(err, dbclient.ErrTooLarge) || !strings.HasPrefix(err.Error(), "the transaction is too large: ") || !strings.HasSuffix(err.Error(), "bytes (max 1000)") {
			t.Fatalf("AcceptLoss() = %+v, %+v, %v, want the error of a commit that is too large (dbclient.ErrTooLarge)", res, got, err)
		}
		// The first document was written and told, and the second, which is too large by itself, and the marks, were not.
		if want := (AcceptLossResult{Deleted: 1}); res != want || len(docLosses(got)) != 1 || got[0].ID != ids[0] || got[0].Action != LossDelete {
			t.Errorf("AcceptLoss() = %+v, told %+v, want only the deletion of %s", res, got, ids[0])
		}
		if records := revertRecords(t, s); len(records) != 1 || records[0].Target.ID != ids[0] || len(acceptRecords(t, s)) != 0 || len(allEvents(t, s)) <= events {
			t.Errorf("the activity log has %d records store.revert and %d records store.acceptLoss, want the one of %s and none", len(records), len(acceptRecords(t, s)), ids[0])
		}
	})

	t.Run("another error", func(t *testing.T) {
		fixBatch, markBatch, fixOverhead = defaultFix, defaultMark, defaultOverhead
		f, ids, lost := lostTerms(t, false, false, false, false)
		s := f.lossStore(t, len(lost))
		events := len(allEvents(t, s))
		failed := errors.New("the commit fails")
		s.hook = func(point string) error {
			if point == "commit" {
				s.hook = nil
				return failed
			}
			return nil
		}

		// An error that the size does not explain does not split the commit: nothing is written.
		res, got, err := tryLoss(t, s, AcceptLossOptions{Apply: true})
		if !errors.Is(err, failed) || res != (AcceptLossResult{}) || len(got) != 0 || len(allEvents(t, s)) != events {
			t.Fatalf("AcceptLoss() = %+v, told %+v, %v, with %d events (%d before), want the error of the commit and nothing written", res, got, err,
				len(allEvents(t, s)), events)
		}
		if res, got := docsOf(t, s, true); res != (AcceptLossResult{Deleted: len(ids)}) || len(got) != len(ids) {
			t.Errorf("the next AcceptLoss = %+v, told %+v, want the %d documents deleted", res, got, len(ids))
		}
		if commits := commitsOfRevert(t, s); len(commits) != len(ids) || slices.Max(commits) != slices.Min(commits) {
			t.Errorf("the records store.revert are in the commits %v, want %d records in one", commits, len(ids))
		}
	})
}

// TestAcceptLossWhole checks the versions that are saved again: that an earlier version that names the same lost revision
// is not one, and that one whose data cannot be decoded is not either.
func TestAcceptLossWhole(t *testing.T) {
	t.Run("an earlier version that schedules the lost revision too", func(t *testing.T) {
		r1, data1 := lossRevID(41), lossRev(41)
		f := newRecoverFixture(t, func(t *testing.T, s *Store) {
			putBy(t, s, content.RefEntry, lossEntryB, lossDraft(lossEntryB, 62), userID)
			addRevisionBy(t, s, lossEntryB, r1, data1, userID)
			putBy(t, s, content.RefEntry, lossEntryB, scheduledEntry(lossEntryB, 62, r1), userID)
			putBy(t, s, content.RefEntry, lossEntryB, scheduledEntry(lossEntryB, 63, r1), otherUser)
			addRevisionBy(t, s, lossEntryB, lossRevID(42), lossRev(42), userID)
		})
		loseObject(t, f.dir, sum(data1))
		s := f.lossStore(t, 1)
		h := historyOf(t, s, content.RefEntry, lossEntryB)
		res, got := docsOf(t, s, true)
		if want := (AcceptLossResult{Reverted: 1}); res != want {
			t.Errorf("AcceptLoss() = %+v, want %+v", res, want)
		}
		// The version before the current one schedules the revision too: the draft before it is the one that is saved again.
		wantLosses(t, "a scheduled revision", true, got,
			Loss{Action: LossRevert, Kind: content.RefEntry, ID: lossEntryB, Reason: LossReasonScheduledRevision, LostSeq: h[2].Seq, LostRef: r1, From: h[0].Seq})
		wantMended(t, s, f.dir, sum(data1))
		wantQuiet(t, s)
	})

	t.Run("an earlier version that cannot be decoded", func(t *testing.T) {
		bad := []byte("the data of a version that is not the JSON of a term, but is long enough to be kept in a file")
		f := newRecoverFixture(t, func(t *testing.T, s *Store) {
			putBy(t, s, content.RefTerm, lossTerm, lossTermJSON(lossTerm, "one"), otherUser)
			update(t, s, func(tx *Tx) error {
				if err := tx.b.addObject(hashOf(bad), bad); err != nil {
					return err
				}
				_, err := tx.b.addVersion(content.RefTerm, lossTerm, hashOf(bad), tx.savedAt, userID)
				return err
			})
			putBy(t, s, content.RefTerm, lossTerm, lossTermJSON(lossTerm, "two"), userID)
		})
		loseObject(t, f.dir, sum(lossTermJSON(lossTerm, "two")))
		s := f.lossStore(t, 1)
		h := historyOf(t, s, content.RefTerm, lossTerm)
		if len(h) != 3 || h[1].Hash != sum(bad) {
			t.Fatalf("the history is %+v, want three versions, the second of them the data that cannot be decoded", h)
		}
		res, got := docsOf(t, s, false)
		if want := (AcceptLossResult{Reverted: 1}); res != want {
			t.Errorf("AcceptLoss() = %+v, want %+v", res, want)
		}
		wantLosses(t, "a version that cannot be decoded", false, got,
			Loss{Action: LossRevert, Kind: content.RefTerm, ID: lossTerm, Reason: LossReasonVersion, LostSeq: h[2].Seq, From: h[0].Seq})
	})
}

// TestAcceptLossCopy checks the revision that is copied: that a revision whose data cannot be decoded is not one, and that an
// entry that is deleted gets no copy of a revision.
func TestAcceptLossCopy(t *testing.T) {
	t.Run("a revision that cannot be decoded", func(t *testing.T) {
		bad := []byte("the data of a revision that is not the JSON of a revision, but is long enough to be kept in a file")
		last := lossRevID(52)
		lastData := lossRev(52)
		f := newRecoverFixture(t, func(t *testing.T, s *Store) {
			update(t, s, func(tx *Tx) error {
				if err := tx.b.addObject(hashOf(bad), bad); err != nil {
					return err
				}
				_, err := tx.b.addRevision(lossRevID(51), pageID, hashOf(bad), tx.savedAt, userID)
				return err
			})
			addRevisionBy(t, s, pageID, last, lastData, otherUser)
		})
		loseObject(t, f.dir, sum(lastData))
		s := f.lossStore(t, 1)
		res, got := docsOf(t, s, false)
		if want := (AcceptLossResult{Copied: 1}); res != want {
			t.Errorf("AcceptLoss() = %+v, want %+v", res, want)
		}
		// The newest revision that can be read is the first of the fixture, not the one before the last.
		wantLosses(t, "a revision that cannot be decoded", false, got,
			Loss{Action: LossCopyRevision, Kind: content.RefEntry, ID: pageID, Reason: LossReasonLatestRevision, LostRef: last, FromRevision: revision3})
	})

	t.Run("an entry that is deleted", func(t *testing.T) {
		// The only version publishes the last revision, which is lost, and no earlier version can be saved again: the entry is
		// deleted, and no revision is copied for it, though the entry has one that can be read.
		r1, r2 := lossRevID(53), lossRevID(54)
		data2 := lossRev(54)
		f := newRecoverFixture(t, func(t *testing.T, s *Store) {
			update(t, s, func(tx *Tx) error {
				if _, err := tx.Put(content.RefEntry, lossEntryF, publishedEntry(lossEntryF, 66, r2), userID); err != nil {
					return err
				}
				if _, err := tx.AddRevision(lossEntryF, r1, lossRev(53), userID); err != nil {
					return err
				}
				_, err := tx.AddRevision(lossEntryF, r2, data2, userID)
				return err
			})
		})
		loseObject(t, f.dir, sum(data2))
		s := f.lossStore(t, 1)
		h := historyOf(t, s, content.RefEntry, lossEntryF)
		res, got := docsOf(t, s, true)
		if want := (AcceptLossResult{Deleted: 1}); res != want {
			t.Errorf("AcceptLoss() = %+v, want %+v", res, want)
		}
		wantLosses(t, "an entry that is deleted", true, got,
			Loss{Action: LossDelete, Kind: content.RefEntry, ID: lossEntryF, Reason: LossReasonPublishedRevision, LostSeq: h[0].Seq, LostRef: r2})
		wantQuiet(t, s)
	})
}
