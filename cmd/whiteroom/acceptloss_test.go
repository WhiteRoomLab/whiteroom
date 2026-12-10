//go:build darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/WhiteRoomLab/whiteroom/internal/audit"
	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/dbwire"
	"github.com/WhiteRoomLab/whiteroom/internal/store"
	"github.com/WhiteRoomLab/whiteroom/internal/store/storetest"
)

// The documents of the sample site that the tests of whiteroom accept-loss save after the copy was taken, and the IDs of what
// they make.
const (
	lossEntry    = "ent_01JB8W2N5KD3F6H9J1M4P7R2T5" // publishes lossRevision
	lossRevision = "rev_01JB8X9Y3ZE5G8K1N4Q7S2V6W9"
	lossWorks    = "ent_01JC0000000000000000000002" // publishes a revision that has the term lossTerm
	lossWorksRev = "rev_01JC0000000000000000000002"
	lossTerm     = "trm_01JB9A00000000000000000001"
	lossNewTerm  = "trm_01JE0000000000000000000051"
	lossNewRev   = "rev_01JE0000000000000000000071"
	lossNewGroup = "tg_01JE0000000000000000000051"
)

// saveAfterCopy saves what f saves, in one commit that has the record store.write, as a writer of the store does after the copy
// of it was taken.
func (s recoverSite) saveAfterCopy(t *testing.T, f func(tx *store.Tx) error) {
	t.Helper()
	w, err := storetest.Open(s.data)
	if err != nil {
		t.Fatal(err)
	}
	err = w.Update(t.Context(), func(tx *store.Tx) error {
		if err := f(tx); err != nil {
			return err
		}
		return tx.Record(audit.Record{Log: audit.ActivityLog, Actor: audit.System, Action: audit.StoreWrite})
	})
	if err := errors.Join(err, w.Close()); err != nil {
		t.Fatal(err)
	}
}

// putChanged saves a version of the document that has the text to where the current one has from, and returns the current
// version and the new one.
func putChanged(tx *store.Tx, kind content.RefKind, id, from, to string) (before, after store.Version, err error) {
	d, err := tx.Document(kind, id)
	if err != nil {
		return before, after, err
	}
	data := strings.Replace(string(d.Data), from, to, 1)
	if data == string(d.Data) {
		return before, after, fmt.Errorf("%s %s has no %q", kind, id, from)
	}
	after, err = tx.Put(kind, id, []byte(data), doctorUser)
	return d.Version, after, err
}

// addRevisionLike adds the revision id to the entry, as the revision like, with the text to where it has from.
func addRevisionLike(tx *store.Tx, entry, id, like, from, to string) (store.Revision, error) {
	r, err := tx.Revision(like)
	if err != nil {
		return store.Revision{}, err
	}
	data := strings.Replace(string(r.Data), from, to, 1)
	if data == string(r.Data) {
		return store.Revision{}, fmt.Errorf("revision %s has no %q", like, from)
	}
	return tx.AddRevision(entry, id, []byte(data), doctorUser)
}

// publishRevision saves a version of the entry that publishes the revision, and returns the current version and the new one.
func publishRevision(tx *store.Tx, entry, revision string) (before, after store.Version, err error) {
	d, err := tx.Document(content.RefEntry, entry)
	if err != nil {
		return before, after, err
	}
	var e struct {
		PublishedRevision string `json:"publishedRevision"`
	}
	if err := json.Unmarshal(d.Data, &e); err != nil {
		return before, after, err
	}
	return putChanged(tx, content.RefEntry, entry, `"publishedRevision": "`+e.PublishedRevision+`"`, `"publishedRevision": "`+revision+`"`)
}

// lastRevision returns the ID of the last revision of the entry.
func lastRevision(tx *store.Tx, entry string) (string, error) {
	revs, err := tx.Revisions(entry)
	if err != nil || len(revs) == 0 {
		return "", errors.Join(fmt.Errorf("the entry %s has no revision", entry), err)
	}
	return revs[len(revs)-1].ID, nil
}

// replaceOriginal gives the medium id an original that is its original with the text tail after it, puts the original, and
// saves a version of the medium that has it, which PutOriginal does not do in an Update. It returns the hash of the original.
func replaceOriginal(t *testing.T, s recoverSite, id, tail string) string {
	t.Helper()
	w, err := storetest.Open(s.data)
	if err != nil {
		t.Fatal(err)
	}
	var d store.Document
	if err := w.View(t.Context(), func(tx *store.Tx) (err error) {
		d, err = tx.Document(content.RefMedia, id)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var m struct {
		Hash string `json:"hash"`
		Size int64  `json:"size"`
	}
	if err := json.Unmarshal(d.Data, &m); err != nil {
		t.Fatal(err)
	}
	f, err := w.OpenOriginal(t.Context(), m.Hash)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	_, err = buf.ReadFrom(f)
	if err := errors.Join(err, f.Close()); err != nil {
		t.Fatal(err)
	}
	buf.WriteString(tail)
	o, err := w.PutOriginal(t.Context(), bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	data := strings.Replace(string(d.Data), m.Hash, o.Hash, 1)
	data = strings.Replace(data, fmt.Sprintf(`"size": %d`, m.Size), fmt.Sprintf(`"size": %d`, o.Size), 1)
	err = w.Update(t.Context(), func(tx *store.Tx) error {
		if _, err := tx.Put(content.RefMedia, id, []byte(data), doctorUser); err != nil {
			return err
		}
		return tx.Record(audit.Record{Log: audit.ActivityLog, Actor: audit.System, Action: audit.StoreWrite})
	})
	if err := errors.Join(err, w.Close()); err != nil {
		t.Fatal(err)
	}
	return o.Hash
}

// versionsOf returns the versions of the document in the store of the data directory data, as a reader sees them.
func versionsOf(t *testing.T, data string, kind content.RefKind, id string) []store.Version {
	t.Helper()
	r, err := storetest.OpenReader(data)
	if err != nil {
		t.Fatal(err)
	}
	var versions []store.Version
	err = r.View(t.Context(), func(tx *store.Tx) (err error) {
		versions, err = tx.History(kind, id)
		return err
	})
	if err := errors.Join(err, r.Close()); err != nil {
		t.Fatal(err)
	}
	return versions
}

// revisionsOf returns the revisions of the entry, without their data, as a reader sees them.
func revisionsOf(t *testing.T, data, entry string) []store.Revision {
	t.Helper()
	r, err := storetest.OpenReader(data)
	if err != nil {
		t.Fatal(err)
	}
	var revs []store.Revision
	err = r.View(t.Context(), func(tx *store.Tx) (err error) {
		revs, err = tx.Revisions(entry)
		return err
	})
	if err := errors.Join(err, r.Close()); err != nil {
		t.Fatal(err)
	}
	return revs
}

// revisionData returns the data of the revision, as a reader sees it.
func revisionData(t *testing.T, data, id string) []byte {
	t.Helper()
	r, err := storetest.OpenReader(data)
	if err != nil {
		t.Fatal(err)
	}
	var rev store.Revision
	err = r.View(t.Context(), func(tx *store.Tx) (err error) {
		rev, err = tx.Revision(id)
		return err
	})
	if err := errors.Join(err, r.Close()); err != nil {
		t.Fatal(err)
	}
	return rev.Data
}

// acceptLoss runs whiteroom accept-loss on the store of s, with -apply if apply is true.
func (s recoverSite) acceptLoss(t *testing.T, apply bool) (code int, stdout, stderr string) {
	t.Helper()
	args := []string{"accept-loss", "-db", s.db}
	if apply {
		args = append(args, "-apply")
	}
	return runCmd(t, args...)
}

// acceptLines splits what whiteroom accept-loss printed on stdout into the lines of the things and the last line, which must be
// summary.
func acceptLines(t *testing.T, what, stdout, summary string) []string {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(stdout, "\n"), "\n")
	if !strings.HasSuffix(stdout, "\n") || lines[len(lines)-1] != summary {
		t.Errorf("%s: whiteroom accept-loss printed:\n%s\nwant the last line %q", what, stdout, summary)
	}
	return lines[:len(lines)-1]
}

// acceptedNote is the note that whiteroom doctor writes on stderr when it has found what whiteroom accept-loss accepted.
func acceptedNote(objects, originals int) string {
	return noteLine + count(objects, "object") + " and " + count(originals, "original") +
		" that rows point at are lost, and whiteroom accept-loss has accepted the loss\n"
}

// wantAcceptRecords checks that the activity log has, after the first before records, the records of the commits of
// whiteroom accept-loss, which are in the order of want: store.revert for each document of a kind and an ID, and store.acceptLoss
// for the commit of the marks, with its numbers.
func wantAcceptRecords(t *testing.T, db testDB, before int, want []audit.Record) []audit.Record {
	t.Helper()
	records := logsOf(t, db).activity
	if len(records) != before+len(want) {
		t.Fatalf("the activity log has %d records, want %d and %d new ones", len(records), before, len(want))
	}
	got := records[before:]
	for i, w := range want {
		g := got[i]
		if g.Action != w.Action || g.Actor != audit.System || g.Log != audit.ActivityLog || !g.Changed || g.Target != w.Target ||
			!maps.Equal(g.Detail, w.Detail) {
			t.Errorf("the new record %d is %+v, want %s of %+v by the system, changed, with the detail %v", i+1, g, w.Action, w.Target, w.Detail)
		}
	}
	return got
}

// TestAcceptLoss loses what was saved after the copy was taken: a version of a term, and the revision and the version that
// make an entry publish a new revision. whiteroom recover cannot restore it. whiteroom accept-loss without -apply shows what it
// does and writes nothing, and with -apply goes back to the versions that the store has, copies the revision that it has, and
// marks the three objects: whiteroom recover has nothing to tell, whiteroom doctor tells a note and finds no problem, and the
// build makes the release that it made before. A second run has nothing to accept.
func TestAcceptLoss(t *testing.T) {
	s := newRecoverSite(t)
	var termBefore, termAfter, entryBefore, entryAfter store.Version
	var revision store.Revision
	var copied string
	s.saveAfterCopy(t, func(tx *store.Tx) (err error) {
		if termBefore, termAfter, err = putChanged(tx, content.RefTerm, lossTerm, `"corporate-site"`, `"corporate-site-2"`); err != nil {
			return err
		}
		if copied, err = lastRevision(tx, lossEntry); err != nil {
			return err
		}
		if revision, err = addRevisionLike(tx, lossEntry, lossNewRev, lossRevision, `"title": "会社概要"`, `"title": "会社概要71"`); err != nil {
			return err
		}
		entryBefore, entryAfter, err = publishRevision(tx, lossEntry, lossNewRev)
		return err
	})
	lost := []string{termAfter.Hash, revision.Hash, entryAfter.Hash}
	s.lose(t, lost, nil)

	// What the copy has is restored by whiteroom recover, and the copy does not have this.
	code, stdout, stderr := s.recover(t)
	if code != 1 || stderr != "" {
		t.Fatalf("whiteroom recover = %d, with stderr:\n%s\nand stdout:\n%s", code, stderr, stdout)
	}
	recoverLines(t, "the recovery", stdout, s.summaryOf("recovered 0 objects and 0 originals", "; 3 things are still lost: whiteroom doctor reports them"))
	if code, stdout, _ := doctorOn(t, s.database(), "", s.site); code != 1 || strings.Contains(stdout, "no problems") {
		t.Fatalf("whiteroom doctor before whiteroom accept-loss = %d, with stdout:\n%s\nwant 1", code, stdout)
	}
	before, _ := lastActivity(t, s.database())
	commits := commitsOf(t, s.database())

	// The documents in the order of their kinds, an entry's revert before its copy, and then the marks in the order of the hashes.
	lines := func(apply bool) []string {
		doc := func(line, what string) string {
			if apply {
				return regexp.QuoteMeta(line) + " as " + what + ` \S+`
			}
			return regexp.QuoteMeta(line)
		}
		return append([]string{
			doc(fmt.Sprintf("revert: entry %s: version %d is lost; version %d is saved again", lossEntry, entryAfter.Seq, entryBefore.Seq), "version"),
			doc(fmt.Sprintf("copy: entry %s: the last revision %s is lost; revision %s is saved again", lossEntry, lossNewRev, copied), "revision"),
			doc(fmt.Sprintf("revert: term %s: version %d is lost; version %d is saved again", lossTerm, termAfter.Seq, termBefore.Seq), "version"),
		}, sortedByHash(lost, []string{
			"mark: object " + termAfter.Hash + ` \(history term ` + lossTerm + ` version \d+, and 1 more\)`,
			"mark: object " + revision.Hash + ` \(revisions ` + lossNewRev + `\)`,
			"mark: object " + entryAfter.Hash + ` \(history entry ` + lossEntry + ` version \d+, and 1 more\)`,
		})...)
	}
	for _, run := range []string{"the dry run", "the dry run again"} {
		code, stdout, stderr = s.acceptLoss(t, false)
		if code != 0 || stderr != "" {
			t.Fatalf("%s: whiteroom accept-loss = %d, with stderr:\n%s\nand stdout:\n%s", run, code, stderr, stdout)
		}
		checkLines(t, run, acceptLines(t, run, stdout, "6 things to accept in "+s.db+"; whiteroom accept-loss -apply accepts them"), lines(false))
		if got := commitsOf(t, s.database()); got != commits {
			t.Errorf("%s has written: the last commit is %d, was %d", run, got, commits)
		}
	}

	code, stdout, stderr = s.acceptLoss(t, true)
	if code != 0 || stderr != "" {
		t.Fatalf("whiteroom accept-loss -apply = %d, with stderr:\n%s\nand stdout:\n%s", code, stderr, stdout)
	}
	done := acceptLines(t, "-apply", stdout, "accepted 6 things in "+s.db)
	checkLines(t, "-apply", done, lines(true))

	// The numbers that the lines name are those of the versions and of the revision that were added.
	versionOf := func(line string) int64 {
		m := regexp.MustCompile(` as version (\d+)$`).FindStringSubmatch(line)
		if m == nil {
			t.Fatalf("the line %q does not end with the added version", line)
		}
		n, _ := strconv.ParseInt(m[1], 10, 64)
		return n
	}
	termVersions, entryVersions := versionsOf(t, s.data, content.RefTerm, lossTerm), versionsOf(t, s.data, content.RefEntry, lossEntry)
	termNow, entryNow := termVersions[len(termVersions)-1], entryVersions[len(entryVersions)-1]
	if termNow.Seq != versionOf(done[2]) || termNow.Hash != termBefore.Hash || entryNow.Seq != versionOf(done[0]) || entryNow.Hash != entryBefore.Hash {
		t.Errorf("the last versions are %+v of the term and %+v of the entry, want the versions %d and %d with the data of %s and %s",
			termNow, entryNow, versionOf(done[2]), versionOf(done[0]), termBefore.Hash, entryBefore.Hash)
	}
	revs := revisionsOf(t, s.data, lossEntry)
	newest := revs[len(revs)-1].ID
	if !strings.HasSuffix(done[1], " as revision "+newest) || newest == lossNewRev || !bytes.Equal(revisionData(t, s.data, newest), revisionData(t, s.data, copied)) {
		t.Errorf("the last revision of the entry is %s, want the copy of %s that the line %q names", newest, copied, done[1])
	}

	got := wantAcceptRecords(t, s.database(), before, []audit.Record{
		{Action: audit.StoreRevert, Target: audit.Target{Kind: "entry", ID: lossEntry},
			Detail: map[string]string{"lost": "version", "from": strconv.FormatInt(entryBefore.Seq, 10), "fromRevision": copied}},
		{Action: audit.StoreRevert, Target: audit.Target{Kind: "term", ID: lossTerm},
			Detail: map[string]string{"lost": "version", "from": strconv.FormatInt(termBefore.Seq, 10)}},
		{Action: audit.StoreAcceptLoss, Detail: map[string]string{"objects": "3", "originals": "0", "unmarked": "0"}},
	})
	if got[0].Revision != newest || got[0].Before != (audit.Version{Seq: entryAfter.Seq, Hash: entryAfter.Hash}) ||
		got[0].After != (audit.Version{Seq: entryNow.Seq, Hash: entryNow.Hash}) || got[1].Before.Seq != termAfter.Seq || got[1].After.Seq != termNow.Seq {
		t.Errorf("the records of the documents are %+v and %+v, want the versions and the revision that the lines name", got[0], got[1])
	}

	if code, stdout, stderr := s.recover(t); code != 0 || stdout != "nothing to recover in "+s.db+"\n" || stderr != "" {
		t.Errorf("whiteroom recover after the loss was accepted = %d, with stdout %q and stderr %q, want 0 and nothing to recover", code, stdout, stderr)
	}
	code, stdout, stderr = doctorOn(t, s.database(), "", s.site)
	if want := "no problems found in " + s.db + "\n"; code != 0 || stdout != want || stderr != acceptedNote(3, 0) {
		t.Errorf("whiteroom doctor after the loss was accepted = %d, with stdout %q and stderr %q, want 0, %q and the note of 3 objects", code, stdout,
			stderr, want)
	}
	if got := buildReleaseFrom(t, s.db, s.site); got != s.release {
		t.Errorf("the build after the loss was accepted makes the release %s, the build before the loss %s", got, s.release)
	}

	// Nothing is left to accept, and nothing is written.
	commits = commitsOf(t, s.database())
	if code, stdout, stderr := s.acceptLoss(t, true); code != 0 || stdout != "nothing to accept in "+s.db+"\n" || stderr != "" {
		t.Errorf("the second whiteroom accept-loss -apply = %d, with stdout %q and stderr %q, want 0 and nothing to accept", code, stdout, stderr)
	}
	if got := commitsOf(t, s.database()); got != commits {
		t.Errorf("the second run has written: the last commit is %d, was %d", got, commits)
	}
}

// lostEarlier saves, after the copy, a term twice and a medium that gets a new original twice, which only the earlier version
// of each needs, loses the object of the version of the term and the first of the originals, and repairs the store. It returns
// the object, the original and the ID of the medium.
func (s recoverSite) lostEarlier(t *testing.T) (object, original, medium string) {
	t.Helper()
	medium = targetsOf(t, s.data).media[2].id
	s.saveAfterCopy(t, func(tx *store.Tx) error {
		_, first, err := putChanged(tx, content.RefTerm, lossTerm, `"corporate-site"`, `"corporate-site-2"`)
		if err != nil {
			return err
		}
		object = first.Hash
		_, _, err = putChanged(tx, content.RefTerm, lossTerm, `"corporate-site-2"`, `"corporate-site-3"`)
		return err
	})
	original = replaceOriginal(t, s, medium, "a")
	replaceOriginal(t, s, medium, "b")
	s.lose(t, []string{object}, []string{original})
	return object, original, medium
}

// TestAcceptLossMarks accepts what only an earlier version needs, an object and an original: no document is saved again, the two
// marks are told and written in one commit, whiteroom recover leaves them, whiteroom doctor tells a note and no problem, and a
// build is made.
func TestAcceptLossMarks(t *testing.T) {
	s := newRecoverSite(t)
	object, original, medium := s.lostEarlier(t)
	termVersions, mediumVersions := versionsOf(t, s.data, content.RefTerm, lossTerm), versionsOf(t, s.data, content.RefMedia, medium)

	if code, stdout, _ := doctorOn(t, s.database(), "", s.site); code != 1 || !strings.Contains(stdout, object) || !strings.Contains(stdout, original) {
		t.Fatalf("whiteroom doctor before whiteroom accept-loss = %d, with stdout:\n%s\nwant 1, and the object and the original", code, stdout)
	}
	if code, stdout, _ := s.recover(t); code != 1 || !strings.Contains(stdout, "2 things are still lost") {
		t.Fatalf("whiteroom recover = %d, with stdout:\n%s\nwant 1, and 2 things", code, stdout)
	}
	before, _ := lastActivity(t, s.database())
	commits := commitsOf(t, s.database())

	things := []string{
		"mark: object " + object + ` \(history term ` + lossTerm + ` version \d+\)`,
		"mark: original " + original + ` \(media ` + medium + ` version \d+\)`,
	}
	code, stdout, stderr := s.acceptLoss(t, false)
	if code != 0 || stderr != "" {
		t.Fatalf("whiteroom accept-loss = %d, with stderr:\n%s\nand stdout:\n%s", code, stderr, stdout)
	}
	checkLines(t, "the dry run", acceptLines(t, "the dry run", stdout, "2 things to accept in "+s.db+"; whiteroom accept-loss -apply accepts them"), things)
	if got := commitsOf(t, s.database()); got != commits {
		t.Errorf("the dry run has written: the last commit is %d, was %d", got, commits)
	}

	code, stdout, stderr = s.acceptLoss(t, true)
	if code != 0 || stderr != "" {
		t.Fatalf("whiteroom accept-loss -apply = %d, with stderr:\n%s\nand stdout:\n%s", code, stderr, stdout)
	}
	checkLines(t, "-apply", acceptLines(t, "-apply", stdout, "accepted 2 things in "+s.db), things)
	if got := commitsOf(t, s.database()); got != commits+1 {
		t.Errorf("-apply has written in %d commits, want 1", got-commits)
	}
	wantAcceptRecords(t, s.database(), before, []audit.Record{
		{Action: audit.StoreAcceptLoss, Detail: map[string]string{"objects": "1", "originals": "1", "unmarked": "0"}},
	})
	if got := versionsOf(t, s.data, content.RefTerm, lossTerm); len(got) != len(termVersions) {
		t.Errorf("the term has %d versions after -apply, %d before", len(got), len(termVersions))
	}
	if got := versionsOf(t, s.data, content.RefMedia, medium); len(got) != len(mediumVersions) {
		t.Errorf("the medium has %d versions after -apply, %d before", len(got), len(mediumVersions))
	}

	if code, stdout, stderr := s.recover(t); code != 0 || stdout != "nothing to recover in "+s.db+"\n" || stderr != "" {
		t.Errorf("whiteroom recover = %d, with stdout %q and stderr %q, want 0 and nothing to recover", code, stdout, stderr)
	}
	code, stdout, stderr = doctorOn(t, s.database(), "", s.site)
	if want := "no problems found in " + s.db + "\n"; code != 0 || stdout != want || stderr != acceptedNote(1, 1) {
		t.Errorf("whiteroom doctor = %d, with stdout %q and stderr %q, want 0, %q and the note of 1 object and 1 original", code, stdout, stderr, want)
	}
	if code, _, stderr := runCmd(t, "build", "-db", s.db, "-out", t.TempDir(), "-cache", t.TempDir(), s.site); code != 0 {
		t.Errorf("whiteroom build -db = %d, with stderr:\n%s", code, stderr)
	}

	// The same data is saved again, so that the store has the object again: the save removes its mark, and the command has no
	// mark to remove. The original stays accepted.
	s.saveAfterCopy(t, func(tx *store.Tx) error {
		_, again, err := putChanged(tx, content.RefTerm, lossTerm, `"corporate-site-3"`, `"corporate-site-2"`)
		if err == nil && again.Hash != object {
			err = fmt.Errorf("the data saved again has the hash %s, want %s", again.Hash, object)
		}
		return err
	})
	commits = commitsOf(t, s.database())
	for _, apply := range []bool{false, true} {
		code, stdout, stderr := s.acceptLoss(t, apply)
		if want := "nothing to accept in " + s.db + "\n"; code != 0 || stdout != want || stderr != "" {
			t.Errorf("whiteroom accept-loss (-apply %v) after the object was saved again = %d, with stdout %q and stderr %q, want 0 and %q",
				apply, code, stdout, stderr, want)
		}
		if got := commitsOf(t, s.database()); got != commits {
			t.Errorf("whiteroom accept-loss (-apply %v) after the object was saved again has written: the last commit is %d, was %d", apply, got, commits)
		}
	}
	if code, stdout, stderr := doctorOn(t, s.database(), "", s.site); code != 0 || stdout != "no problems found in "+s.db+"\n" ||
		stderr != acceptedNote(0, 1) {
		t.Errorf("whiteroom doctor after the object was saved again = %d, with stdout %q and stderr %q, want 0, no problem and the note of 1 original",
			code, stdout, stderr)
	}

	// The file of the original is put again, with no medium that points at it, which the save of a medium would remove the mark
	// for: the mark is old, the command tells that it removes it, which -apply does once.
	putOriginalAgain(t, s, medium, original)
	before, _ = lastActivity(t, s.database())
	commits = commitsOf(t, s.database())
	const marks = "; removed 1 mark of things that the store has again"
	const willRemove = "; whiteroom accept-loss -apply removes 1 mark of things that the store has again"
	for _, tt := range []struct {
		apply bool
		line  string
		saved int
	}{{false, "nothing to accept in " + s.db + willRemove, 0}, {true, "nothing to accept in " + s.db + marks, 1}, {true, "nothing to accept in " + s.db, 0}} {
		code, stdout, stderr := s.acceptLoss(t, tt.apply)
		if want := tt.line + "\n"; code != 0 || stdout != want || stderr != "" {
			t.Errorf("whiteroom accept-loss (-apply %v) with an old mark = %d, with stdout %q and stderr %q, want 0 and %q", tt.apply, code, stdout, stderr, want)
		}
		commits += uint64(tt.saved)
		if got := commitsOf(t, s.database()); got != commits {
			t.Errorf("whiteroom accept-loss (-apply %v) with an old mark: the last commit is %d, want %d", tt.apply, got, commits)
		}
	}
	wantAcceptRecords(t, s.database(), before, []audit.Record{
		{Action: audit.StoreAcceptLoss, Detail: map[string]string{"objects": "0", "originals": "0", "unmarked": "1"}},
	})
	if code, stdout, stderr := doctorOn(t, s.database(), "", s.site); code != 0 || stdout != "no problems found in "+s.db+"\n" || stderr != "" {
		t.Errorf("whiteroom doctor after the mark was removed = %d, with stdout %q and stderr %q, want 0, no problem and no note",
			code, stdout, stderr)
	}
}

// putOriginalAgain puts the original with the hash again, the first of the two that lostEarlier gave the medium: it is the
// current original of the medium, less its last letter.
func putOriginalAgain(t *testing.T, s recoverSite, medium, hash string) {
	t.Helper()
	w, err := storetest.Open(s.data)
	if err != nil {
		t.Fatal(err)
	}
	var d store.Document
	if err := w.View(t.Context(), func(tx *store.Tx) (err error) {
		d, err = tx.Document(content.RefMedia, medium)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var m struct {
		Hash string `json:"hash"`
	}
	if err := json.Unmarshal(d.Data, &m); err != nil {
		t.Fatal(err)
	}
	f, err := w.OpenOriginal(t.Context(), m.Hash)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	_, err = buf.ReadFrom(f)
	if err := errors.Join(err, f.Close()); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	o, err := w.PutOriginal(t.Context(), bytes.NewReader(data[:len(data)-1]))
	if err := errors.Join(err, w.Close()); err != nil {
		t.Fatal(err)
	}
	if o.Hash != hash {
		t.Fatalf("the original that is put again has the hash %s, want %s", o.Hash, hash)
	}
}

// TestAcceptLossDelete accepts the loss of the object of a term that was made after the copy, which has no earlier version: the
// term is deleted, and a revision that an entry publishes refers to it, which whiteroom doctor and a build tell as a problem of
// the site, as for any term that does not exist.
func TestAcceptLossDelete(t *testing.T) {
	s := newRecoverSite(t)
	var term store.Version
	s.saveAfterCopy(t, func(tx *store.Tx) error {
		d, err := tx.Document(content.RefTerm, lossTerm)
		if err != nil {
			return err
		}
		data := strings.NewReplacer(lossTerm, lossNewTerm, `"corporate-site"`, `"new-term"`, "tg_01JB9A00000000000000000001", lossNewGroup).Replace(string(d.Data))
		if term, err = tx.Put(content.RefTerm, lossNewTerm, []byte(data), doctorUser); err != nil {
			return err
		}
		if _, err = addRevisionLike(tx, lossWorks, lossNewRev, lossWorksRev, lossTerm, lossNewTerm); err != nil {
			return err
		}
		_, _, err = publishRevision(tx, lossWorks, lossNewRev)
		return err
	})
	s.lose(t, []string{term.Hash}, nil)
	if code, stdout, stderr := s.recover(t); code != 1 || !strings.Contains(stdout, "1 thing is still lost") || stderr != "" {
		t.Fatalf("whiteroom recover = %d, with stderr:\n%s\nand stdout:\n%s", code, stderr, stdout)
	}
	before, _ := lastActivity(t, s.database())

	things := []string{
		"delete: term " + lossNewTerm + `: version \d+ is lost, and no earlier version can be saved again`,
		"mark: object " + term.Hash + ` \(history term ` + lossNewTerm + ` version \d+, and 1 more\)`,
	}
	code, stdout, stderr := s.acceptLoss(t, false)
	if code != 0 || stderr != "" {
		t.Fatalf("whiteroom accept-loss = %d, with stderr:\n%s\nand stdout:\n%s", code, stderr, stdout)
	}
	checkLines(t, "the dry run", acceptLines(t, "the dry run", stdout, "2 things to accept in "+s.db+"; whiteroom accept-loss -apply accepts them"), things)
	code, stdout, stderr = s.acceptLoss(t, true)
	if code != 0 || stderr != "" {
		t.Fatalf("whiteroom accept-loss -apply = %d, with stderr:\n%s\nand stdout:\n%s", code, stderr, stdout)
	}
	things[0] += `; deleted as version \d+`
	checkLines(t, "-apply", acceptLines(t, "-apply", stdout, "accepted 2 things in "+s.db), things)
	wantAcceptRecords(t, s.database(), before, []audit.Record{
		{Action: audit.StoreRevert, Target: audit.Target{Kind: "term", ID: lossNewTerm}, Detail: map[string]string{"lost": "version"}},
		{Action: audit.StoreAcceptLoss, Detail: map[string]string{"objects": "1", "originals": "0", "unmarked": "0"}},
	})
	if versions := versionsOf(t, s.data, content.RefTerm, lossNewTerm); len(versions) != 2 || versions[1].Hash != "" {
		t.Errorf("the versions of the term are %+v, want the version that was lost and a deletion", versions)
	}

	// The revision of the entry refers to a term that is not there any more: the loss is accepted, and the site has a problem.
	want := `revisions/` + lossNewRev + `.json:\d+:\d+: /terms/works_category/0: term "` + lossNewTerm + `" does not exist`
	code, stdout, stderr = doctorOn(t, s.database(), "", s.site)
	problems := checkProblems(t, "after the loss was accepted", s.db, code, stdout, "", false, "site")
	if stderr != acceptedNote(1, 0) || len(problems) != 1 || !regexp.MustCompile(want).MatchString(problems[0]) {
		t.Errorf("whiteroom doctor = %d, with stdout:\n%s\nand stderr %q, want the one problem %q and the note of 1 object", code, stdout, stderr, want)
	}
	code, stdout, stderr = runCmd(t, "build", "-db", s.db, "-out", t.TempDir(), "-cache", t.TempDir(), s.site)
	if code != 1 || stdout != "" || !regexp.MustCompile(want).MatchString(stderr) {
		t.Errorf("whiteroom build -db = %d, with stdout %q and stderr:\n%s\nwant 1, and the problem %q", code, stdout, stderr, want)
	}
}

// TestAcceptLossSettings loses the one version of the settings document, which the command cannot delete: it is told as left,
// the exit code is 1 and nothing is written, and whiteroom doctor goes on reporting it. When something else is lost too, the
// command mends and marks that, and leaves the settings.
func TestAcceptLossSettings(t *testing.T) {
	left := `left: settings: version \d+ is lost, and no earlier version can be saved again: restore the store from a copy`
	still := "; 1 thing is left: whiteroom doctor reports them"
	lostSettings := func(t *testing.T, s recoverSite, more ...string) (settings string) {
		t.Helper()
		r, err := storetest.OpenReader(s.data)
		if err != nil {
			t.Fatal(err)
		}
		err = r.View(t.Context(), func(tx *store.Tx) error {
			d, err := tx.Document(store.SettingsKind, "")
			settings = d.Hash
			return err
		})
		if err := errors.Join(err, r.Close()); err != nil {
			t.Fatal(err)
		}
		s.lose(t, append([]string{settings}, more...), nil)
		return settings
	}

	t.Run("only the settings", func(t *testing.T) {
		s := newRecoverSite(t)
		settings := lostSettings(t, s)
		commits := commitsOf(t, s.database())
		for _, apply := range []bool{false, true} {
			code, stdout, stderr := s.acceptLoss(t, apply)
			if code != 1 || stderr != "" {
				t.Fatalf("whiteroom accept-loss (-apply %v) = %d, with stderr:\n%s\nand stdout:\n%s", apply, code, stderr, stdout)
			}
			checkLines(t, "the settings only", acceptLines(t, "the settings only", stdout, "nothing to accept in "+s.db+still), []string{left})
			if got := commitsOf(t, s.database()); got != commits {
				t.Errorf("whiteroom accept-loss (-apply %v) has written: the last commit is %d, was %d", apply, got, commits)
			}
		}
		code, stdout, stderr := doctorOn(t, s.database(), "", s.site)
		if code != 1 || !strings.Contains(stdout, settings) || strings.Contains(stderr, "accept-loss") {
			t.Errorf("whiteroom doctor = %d, with stdout:\n%s\nand stderr %q, want 1, the object of the settings, and no note of accepted loss",
				code, stdout, stderr)
		}
	})

	t.Run("and a term", func(t *testing.T) {
		// A term that was saved after the copy: it is mended and marked, and the settings stay left.
		s := newRecoverSite(t)
		var before, after store.Version
		s.saveAfterCopy(t, func(tx *store.Tx) (err error) {
			before, after, err = putChanged(tx, content.RefTerm, lossTerm, `"corporate-site"`, `"corporate-site-2"`)
			return err
		})
		settings := lostSettings(t, s, after.Hash)
		things := []string{
			regexp.QuoteMeta(fmt.Sprintf("revert: term %s: version %d is lost; version %d is saved again", lossTerm, after.Seq, before.Seq)),
			"mark: object " + after.Hash + ` \(history term ` + lossTerm + ` version \d+, and 1 more\)`,
			left,
		}
		activity, _ := lastActivity(t, s.database())
		code, stdout, stderr := s.acceptLoss(t, false)
		if code != 1 || stderr != "" {
			t.Fatalf("whiteroom accept-loss = %d, with stderr:\n%s\nand stdout:\n%s", code, stderr, stdout)
		}
		checkLines(t, "the dry run", acceptLines(t, "the dry run", stdout,
			"2 things to accept in "+s.db+"; whiteroom accept-loss -apply accepts them"+still), things)
		code, stdout, stderr = s.acceptLoss(t, true)
		if code != 1 || stderr != "" {
			t.Fatalf("whiteroom accept-loss -apply = %d, with stderr:\n%s\nand stdout:\n%s", code, stderr, stdout)
		}
		things[0] += ` as version \d+`
		checkLines(t, "-apply", acceptLines(t, "-apply", stdout, "accepted 2 things in "+s.db+still), things)
		wantAcceptRecords(t, s.database(), activity, []audit.Record{
			{Action: audit.StoreRevert, Target: audit.Target{Kind: "term", ID: lossTerm},
				Detail: map[string]string{"lost": "version", "from": strconv.FormatInt(before.Seq, 10)}},
			{Action: audit.StoreAcceptLoss, Detail: map[string]string{"objects": "1", "originals": "0", "unmarked": "0"}},
		})

		// What is left is no accepted loss: whiteroom doctor reports it, and the second run tells it again and writes nothing.
		code, stdout, stderr = doctorOn(t, s.database(), "", s.site)
		if code != 1 || !strings.Contains(stdout, settings) || !strings.HasPrefix(stderr, acceptedNote(1, 0)) {
			t.Errorf("whiteroom doctor = %d, with stdout:\n%s\nand stderr %q, want 1, the object of the settings, and the note of 1 object", code, stdout,
				stderr)
		}
		commits := commitsOf(t, s.database())
		code, stdout, stderr = s.acceptLoss(t, true)
		if code != 1 || stderr != "" {
			t.Fatalf("the second whiteroom accept-loss -apply = %d, with stderr:\n%s\nand stdout:\n%s", code, stderr, stdout)
		}
		checkLines(t, "the second run", acceptLines(t, "the second run", stdout, "nothing to accept in "+s.db+still), []string{left})
		if got := commitsOf(t, s.database()); got != commits {
			t.Errorf("the second run has written: the last commit is %d, was %d", got, commits)
		}
	})
}

// TestAcceptLossUnreadable runs the command on a store that the repair has not dropped an object of, whose file has other
// bytes: the object is told as left, with the advice to repair, nothing is written, also with -apply, and the exit code is 1.
// After the repair the command accepts it.
func TestAcceptLossUnreadable(t *testing.T) {
	s := newRecoverSite(t)
	g := targetsOf(t, s.data)
	flipBit(t, objectFile(s.data, g.term), 0)
	commits := commitsOf(t, s.database())
	leftLine := "left: object " + g.term + ` \(history term ` + g.termID + ` version \d+, and 1 more\): ` +
		`the store has it but cannot read it \(.+\); whiteroom-db repair drops it, and then whiteroom accept-loss accepts it`

	for _, apply := range []bool{false, true} {
		code, stdout, stderr := s.acceptLoss(t, apply)
		if code != 1 || stderr != "" {
			t.Fatalf("whiteroom accept-loss (-apply %v) = %d, with stderr:\n%s\nand stdout:\n%s", apply, code, stderr, stdout)
		}
		checkLines(t, "before the repair", acceptLines(t, "before the repair", stdout,
			"nothing to accept in "+s.db+"; 1 thing is left: whiteroom doctor reports them"), []string{leftLine})
		if got := commitsOf(t, s.database()); got != commits {
			t.Errorf("whiteroom accept-loss (-apply %v) has written: the last commit is %d, was %d", apply, got, commits)
		}
	}

	s.repaired(t, 1, func() {})
	code, stdout, stderr := s.acceptLoss(t, false)
	if code != 0 || stderr != "" {
		t.Fatalf("whiteroom accept-loss after the repair = %d, with stderr:\n%s\nand stdout:\n%s", code, stderr, stdout)
	}
	checkLines(t, "after the repair", acceptLines(t, "after the repair", stdout,
		"2 things to accept in "+s.db+"; whiteroom accept-loss -apply accepts them"), []string{
		"delete: term " + g.termID + `: version \d+ is lost, and no earlier version can be saved again`,
		"mark: object " + g.term + ` \(history term ` + g.termID + ` version \d+, and 1 more\)`,
	})
}

// currentOriginals returns the hashes of the originals that the current media documents of the data directory data point at.
func currentOriginals(t *testing.T, data string) []string {
	t.Helper()
	r, err := storetest.OpenReader(data)
	if err != nil {
		t.Fatal(err)
	}
	var hashes []string
	err = r.View(t.Context(), func(tx *store.Tx) error {
		media, err := tx.Documents(content.RefMedia)
		for _, d := range media {
			var m struct {
				Hash string `json:"hash"`
			}
			if err := json.Unmarshal(d.Data, &m); err != nil {
				return err
			}
			if m.Hash != "" && !slices.Contains(hashes, m.Hash) {
				hashes = append(hashes, m.Hash)
			}
		}
		return err
	})
	if err := errors.Join(err, r.Close()); err != nil {
		t.Fatal(err)
	}
	return hashes
}

// TestAcceptLossAllOriginalsLost loses the files of all the originals that the current media point at, as a volume that is not
// mounted does, which is no loss of a copy to be accepted: the command refuses, with -apply or not, with the advice to look at
// files/, and writes nothing; with -all-originals-lost it goes on, and deletes the media, which the site then lacks. With the
// file of one original only, it goes on as before.
func TestAcceptLossAllOriginalsLost(t *testing.T) {
	t.Run("all", func(t *testing.T) {
		s := newRecoverSite(t)
		hashes := currentOriginals(t, s.data)
		if len(hashes) < 3 {
			t.Fatalf("the sample site has %d originals, want at least 3", len(hashes))
		}
		for _, h := range hashes {
			if err := os.Remove(originalFile(s.data, h)); err != nil {
				t.Fatal(err)
			}
		}
		commits := commitsOf(t, s.database())
		wantErr := "whiteroom accept-loss: every original that the current media point at is lost (" + strconv.Itoa(len(hashes)) + " originals)\n" +
			"whiteroom accept-loss: check that files/ in the data directory has the originals (a volume that is not mounted, for one); " +
			"give -all-originals-lost if they are lost\n"
		for _, apply := range []bool{false, true} {
			code, stdout, stderr := s.acceptLoss(t, apply)
			if code != 1 || stdout != "" || stderr != wantErr {
				t.Errorf("whiteroom accept-loss (-apply %v) = %d, with stdout %q and stderr:\n%s\nwant 1, nothing, and:\n%s", apply, code, stdout, stderr, wantErr)
			}
			if got := commitsOf(t, s.database()); got != commits {
				t.Errorf("whiteroom accept-loss (-apply %v) has written: the last commit is %d, was %d", apply, got, commits)
			}
		}

		code, stdout, stderr := runCmd(t, "accept-loss", "-db", s.db, "-all-originals-lost")
		if code != 0 || stderr != "" {
			t.Fatalf("whiteroom accept-loss -all-originals-lost = %d, with stderr:\n%s\nand stdout:\n%s", code, stderr, stdout)
		}
		want := fmt.Sprintf("%d things to accept in %s; whiteroom accept-loss -apply accepts them", 2*len(hashes), s.db)
		lines := acceptLines(t, "-all-originals-lost", stdout, want)
		deletes := 0
		for _, l := range lines {
			if strings.HasPrefix(l, "delete: media ") {
				deletes++
			}
		}
		if deletes != len(hashes) || len(lines) != 2*len(hashes) {
			t.Errorf("whiteroom accept-loss -all-originals-lost printed %d lines, %d of them deletes of media, want %d and %d:\n%s", len(lines), deletes,
				2*len(hashes), len(hashes), stdout)
		}
		if got := commitsOf(t, s.database()); got != commits {
			t.Errorf("whiteroom accept-loss -all-originals-lost without -apply has written: the last commit is %d, was %d", got, commits)
		}
		if code, _, stderr := runCmd(t, "accept-loss", "-db", s.db, "-all-originals-lost", "-apply"); code != 0 || stderr != "" {
			t.Fatalf("whiteroom accept-loss -all-originals-lost -apply = %d, with stderr:\n%s", code, stderr)
		}
		if code, stdout, _ := doctorOn(t, s.database(), "", s.site); code != 1 || !strings.Contains(stdout, "site:") {
			t.Errorf("whiteroom doctor SITE after the media are deleted = %d, with stdout:\n%s\nwant 1, and a problem of the site", code, stdout)
		}
		if code, _, _ := runCmd(t, "build", "-db", s.db, "-out", t.TempDir(), "-cache", t.TempDir(), s.site); code != 1 {
			t.Errorf("whiteroom build -db after the media are deleted = %d, want 1: the site refers to them", code)
		}
	})

	t.Run("one", func(t *testing.T) {
		s := newRecoverSite(t)
		g := targetsOf(t, s.data)
		if err := os.Remove(originalFile(s.data, g.media[0].original)); err != nil {
			t.Fatal(err)
		}
		code, stdout, stderr := s.acceptLoss(t, true)
		if code != 0 || stderr != "" {
			t.Fatalf("whiteroom accept-loss -apply = %d, with stderr:\n%s\nand stdout:\n%s", code, stderr, stdout)
		}
		checkLines(t, "one original", acceptLines(t, "one original", stdout, "accepted 2 things in "+s.db), []string{
			"delete: media " + g.media[0].id + `: the original ` + g.media[0].original + ` is lost, and no earlier version can be saved again; deleted as version \d+`,
			"mark: original " + g.media[0].original + ` \(media ` + g.media[0].id + ` version \d+\)`,
		})
	})
}

// TestAcceptLossUnreadableOriginal makes the file of the current original of a medium that the daemon cannot open, which is
// not lost: the command tells it as left, with the reason, writes nothing, with -apply too, and decides nothing else. It
// accepts when the file can be read again.
func TestAcceptLossUnreadableOriginal(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("a file that the daemon cannot open needs a user that is not root")
	}
	s := newRecoverSite(t)
	g := targetsOf(t, s.data)
	file := originalFile(s.data, g.media[0].original)
	if err := os.Chmod(file, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(file, 0o600) })
	commits := commitsOf(t, s.database())
	left := "left: original " + g.media[0].original + ` \(media ` + g.media[0].id + ` version \d+\): the store cannot read it \(.*permission denied.*\): ` +
		`check files/ in the data directory, and run the command again`
	for _, apply := range []bool{false, true} {
		code, stdout, stderr := s.acceptLoss(t, apply)
		if code != 1 || stderr != "" {
			t.Fatalf("whiteroom accept-loss (-apply %v) = %d, with stderr:\n%s\nand stdout:\n%s", apply, code, stderr, stdout)
		}
		checkLines(t, "an original that cannot be read", acceptLines(t, "an original that cannot be read", stdout,
			"nothing to accept in "+s.db+"; 1 thing is left: whiteroom doctor reports them"), []string{left})
		if got := commitsOf(t, s.database()); got != commits {
			t.Errorf("whiteroom accept-loss (-apply %v) has written: the last commit is %d, was %d", apply, got, commits)
		}
	}
	if err := os.Chmod(file, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, stdout, stderr := s.acceptLoss(t, true); code != 0 || stdout != "nothing to accept in "+s.db+"\n" || stderr != "" {
		t.Errorf("whiteroom accept-loss after the file can be read = %d, with stdout %q and stderr %q, want 0 and nothing to accept", code, stdout, stderr)
	}
}

// TestAcceptLossBesideAdmin runs the command while a whiteroom serve admin is connected as the writer: with -apply it fails
// after the wait for the lock, with the advice to stop the server, which does not name the admin API, prints nothing on stdout,
// and the server is as it was; without -apply it connects as a reader, and runs.
func TestAcceptLossBesideAdmin(t *testing.T) {
	t.Parallel()
	s := newRecoverSite(t)
	a := startAdmin(t, t.Context(), s.args()...)
	cookie := a.login(t)
	if built := a.waitBuilt(t, cookie); failedBuild(built) || built.Last.Release == "" {
		t.Fatalf("the start build has %+v, want a release\nstderr:\n%s", built.Last, a.stderr)
	}
	start := time.Now()
	code, stdout, stderr := runCmdIn(t, noRead{t}, "accept-loss", "-db", s.db, "-apply")
	if elapsed := time.Since(start); elapsed > 30*time.Second {
		t.Errorf("whiteroom accept-loss took %v, want a few seconds", elapsed)
	}
	lines := strings.Split(strings.TrimSuffix(stderr, "\n"), "\n")
	if code != 1 || stdout != "" || len(lines) != 2 || !strings.HasPrefix(lines[0], "whiteroom accept-loss: ") ||
		!strings.HasSuffix(lines[0], ": another process is connected as the writer") ||
		lines[1] != "whiteroom accept-loss: stop whiteroom serve admin on this store, and run the command again" {
		t.Errorf("whiteroom accept-loss beside the server = %d, with stdout %q and stderr:\n%s\nwant 1, the error of the second writer and the "+
			"advice that does not name the admin API", code, stdout, stderr)
	}
	// Without -apply, it connects as a reader: it runs beside the server, and writes nothing.
	commits := commitsOf(t, s.database())
	if code, stdout, stderr := s.acceptLoss(t, false); code != 0 || stdout != "nothing to accept in "+s.db+"\n" || stderr != "" {
		t.Errorf("whiteroom accept-loss beside the server = %d, with stdout %q and stderr %q, want 0 and nothing to accept", code, stdout, stderr)
	}
	if got := commitsOf(t, s.database()); got != commits {
		t.Errorf("whiteroom accept-loss without -apply beside the server has written: the last commit is %d, was %d", got, commits)
	}
	if code := a.stop(t); code != 0 {
		t.Errorf("whiteroom serve admin = %d after its context is done, want 0", code)
	}
	checkUnlocked(t, "after the server", s.data)
	if code, stdout, stderr := s.acceptLoss(t, true); code != 0 || stdout != "nothing to accept in "+s.db+"\n" || stderr != "" {
		t.Errorf("whiteroom accept-loss after the server = %d, with stdout %q and stderr %q, want 0 and nothing to accept", code, stdout, stderr)
	}
}

// TestAcceptLossUnreachable runs the command where the daemon cannot be reached, and with a context that is done: nothing is
// written, nothing is printed on stdout, and there is no last line.
func TestAcceptLossUnreachable(t *testing.T) {
	t.Parallel()
	s := newRecoverSite(t)
	before := stateOf(t, s.data)
	commits := commitsOf(t, s.database())
	none := shortDir(t)
	code, stdout, stderr := runCmdIn(t, noRead{t}, "accept-loss", "-db", none, "-apply")
	if want := noDaemon("whiteroom accept-loss", none, dbwire.WriterSocket); code != 1 || stdout != "" || stderr != want {
		t.Errorf("whiteroom accept-loss = %d, with stdout %q and stderr:\n%s\nwant 1, nothing, and:\n%s", code, stdout, stderr, want)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out, errOut strings.Builder
	code = run(ctx, []string{"accept-loss", "-db", s.db, "-apply"}, testEnv(strings.NewReader(""), &out, &errOut))
	if code != 1 || out.String() != "" || errOut.String() != "whiteroom accept-loss: interrupted\n" {
		t.Errorf("whiteroom accept-loss after the context is done = %d, with stdout %q and stderr %q, want 1, nothing and interrupted",
			code, out.String(), errOut.String())
	}
	if after := stateOf(t, s.data); after != before {
		t.Errorf("the commands that failed changed the data directory:\n%s\nwas:\n%s", after, before)
	}
	if got := commitsOf(t, s.database()); got != commits {
		t.Errorf("the commands that failed wrote: the last commit is %d, was %d", got, commits)
	}
}

// TestAcceptLossUsage checks the usage and the usage errors, and the settings: the item db of the config file gives what -db
// leaves out, the other items are checked, and the command takes no copy.
func TestAcceptLossUsage(t *testing.T) {
	s := newRecoverSite(t)
	code, stdout, help := runCmd(t, "accept-loss", "-h")
	if code != 0 || stdout != "" || !strings.HasPrefix(help, acceptLossUsage) {
		t.Fatalf("whiteroom accept-loss -h = %d, with stdout %q and stderr:\n%s\nwant 0, and the usage on stderr", code, stdout, help)
	}
	words := strings.Join(strings.Fields(acceptLossUsage), " ")
	for _, text := range []string{
		"run whiteroom recover before -apply",
		"stop that first, and leave the daemon running",
		"the pages of a document that is deleted are gone",
		"the start build of whiteroom serve admin and a build with -db publish it",
		"it connects as a reader, so it runs beside whiteroom serve admin",
		"-apply, the command connects to the daemon of -db as the writer",
		"does not look again at what another writer has added since, so it must be the only one",
		"so can a document that is saved again be, with the other documents",
		"give -all-originals-lost if the originals are lost",
		"left: original HASH (REFS): the store cannot read it (WHY)",
	} {
		if !strings.Contains(words, text) {
			t.Errorf("the usage of whiteroom accept-loss does not say %q", text)
		}
	}
	for _, flag := range []string{"-all-originals-lost", "-apply", "-config FILE", "-db DIR"} {
		if !strings.Contains(help, "\n  "+flag+"\n") {
			t.Errorf("the usage of whiteroom accept-loss has no flag %s:\n%s", flag, help)
		}
	}
	if strings.Contains(help, "\n  -from") {
		t.Errorf("the usage of whiteroom accept-loss has the flag -from:\n%s", help)
	}
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.yaml")
	_, openErr := os.Open(missing)
	unknown := writeConfig(t, dir, "unknown.yaml", "db: "+strconv.Quote(s.db)+"\nsnack: 1\n")
	fromItem := writeConfig(t, dir, "from.yaml", "db: "+strconv.Quote(s.db)+"\nfrom: "+strconv.Quote(s.copy.sockets)+"\n")
	noDB := writeConfig(t, dir, "no-db.yaml", "addr: 127.0.0.1:8081\n")
	noArg := "whiteroom accept-loss: unexpected argument \"x\": the command takes flags only\n" + help
	for _, tt := range []struct {
		what   string
		args   []string
		stderr string
	}{
		{"no flag", nil, "whiteroom accept-loss: " + errNoDB + "\n" + help},
		{"an empty database", []string{"-db", ""}, "whiteroom accept-loss: " + errNoDB + "\n" + help},
		{"an argument", []string{"-db", s.db, "x"}, noArg},
		{"an argument before the flags", []string{"x", "-db", s.db}, noArg},
		{"an argument after -apply", []string{"-db", s.db, "-apply", "x"}, noArg},
		{"the flag -from", []string{"-db", s.db, "-from", s.copy.sockets}, "flag provided but not defined: -from\n" + help},
		{"the flag -data", []string{"-data", "d"}, "flag provided but not defined: -data\n" + help},
		{"the flag -url", []string{"-url", "https://example.com", "-db", s.db}, "flag provided but not defined: -url\n" + help},
		{"a flag without a value", []string{"-db"}, "flag needs an argument: -db\n" + help},
		{"a value of -apply that is no boolean", []string{"-db", s.db, "-apply=x"}, "invalid boolean value \"x\" for -apply: parse error\n" + help},
		{"a config file that is missing", []string{"-config", missing}, "whiteroom accept-loss: " + openErr.Error() + "\n"},
		{"an unknown item", []string{"-config", unknown}, unknown + ":2:1: /snack: unknown item\n"},
		{"-from as an item", []string{"-config", fromItem}, fromItem + ":2:1: /from: unknown item\n"},
		{"no item db", []string{"-config", noDB}, "whiteroom accept-loss: " + errNoDB + "\n" + help},
	} {
		code, stdout, stderr := runCmd(t, append([]string{"accept-loss"}, tt.args...)...)
		if code != 2 || stdout != "" || stderr != tt.stderr {
			t.Errorf("%s: whiteroom accept-loss %s = %d, with stdout %q and stderr:\n%s\nwant 2, and stderr:\n%s", tt.what, strings.Join(tt.args, " "),
				code, stdout, stderr, tt.stderr)
		}
	}

	// The item db of the config file, which the flag -db overrides, and the items that the command does not use.
	good := writeConfig(t, dir, "good.yaml", "data: ../data\ndb: "+strconv.Quote(s.db)+"\nworkers: 2\n")
	bad := writeConfig(t, dir, "bad.yaml", "db: "+strconv.Quote(filepath.Join(dir, "no-daemon"))+"\n")
	for _, tt := range []struct {
		what string
		args []string
	}{
		{"the item db", []string{"-config", good}},
		{"the item db with -apply", []string{"-config", good, "-apply"}},
		{"the flag over the item", []string{"-config", bad, "-db", s.db}},
	} {
		code, stdout, stderr := runCmd(t, append([]string{"accept-loss"}, tt.args...)...)
		if want := "nothing to accept in " + s.db + "\n"; code != 0 || stdout != want || stderr != "" {
			t.Errorf("%s: whiteroom accept-loss = %d, with stdout %q and stderr %q, want 0 and %q", tt.what, code, stdout, stderr, want)
		}
	}
}

// TestLossLine checks the line for each action of AcceptLoss, and for each thing that can be lost, with and without -apply,
// and the last line for the results that it can have.
func TestLossLine(t *testing.T) {
	const hash = "sha256:00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"
	for _, tt := range []struct {
		what  string
		loss  store.Loss
		plain string
		apply string
	}{
		{"a version of a term", store.Loss{Action: store.LossRevert, Kind: content.RefTerm, ID: "trm_x", Reason: "version", LostSeq: 5, From: 3, Seq: 9},
			"revert: term trm_x: version 5 is lost; version 3 is saved again", " as version 9"},
		{"the published revision", store.Loss{Action: store.LossRevert, Kind: content.RefEntry, ID: "ent_x", Reason: "publishedRevision", LostSeq: 5,
			LostRef: "rev_1", From: 3, Seq: 9},
			"revert: entry ent_x: the published revision rev_1 is lost; version 3 is saved again", " as version 9"},
		{"the scheduled revision", store.Loss{Action: store.LossRevert, Kind: content.RefEntry, ID: "ent_x", Reason: "scheduledRevision", LostSeq: 5,
			LostRef: "rev_1", From: 3, Seq: 9},
			"revert: entry ent_x: the scheduled revision rev_1 is lost; version 3 is saved again", " as version 9"},
		{"the original of a medium", store.Loss{Action: store.LossRevert, Kind: content.RefMedia, ID: "med_x", Reason: "original", LostSeq: 5,
			LostRef: hash, From: 3, Seq: 9},
			"revert: media med_x: the original " + hash + " is lost; version 3 is saved again", " as version 9"},
		{"a deletion", store.Loss{Action: store.LossDelete, Kind: content.RefTerm, ID: "trm_x", Reason: "version", LostSeq: 5, Seq: 9},
			"delete: term trm_x: version 5 is lost, and no earlier version can be saved again", "; deleted as version 9"},
		{"a deletion for the published revision", store.Loss{Action: store.LossDelete, Kind: content.RefEntry, ID: "ent_x",
			Reason: "publishedRevision", LostRef: "rev_1", Seq: 9},
			"delete: entry ent_x: the published revision rev_1 is lost, and no earlier version can be saved again", "; deleted as version 9"},
		{"a deletion for the last revision", store.Loss{Action: store.LossDelete, Kind: content.RefEntry, ID: "ent_x", Reason: "latestRevision",
			LostSeq: 5, LostRef: "rev_1", Seq: 9},
			"delete: entry ent_x: the last revision rev_1 is lost, and no revision can be read", "; deleted as version 9"},
		{"a copy of a revision", store.Loss{Action: store.LossCopyRevision, Kind: content.RefEntry, ID: "ent_x", Reason: "latestRevision",
			LostRef: "rev_1", FromRevision: "rev_0", Revision: "rev_2"},
			"copy: entry ent_x: the last revision rev_1 is lost; revision rev_0 is saved again", " as revision rev_2"},
		{"the mark of an object", store.Loss{Action: store.LossMark, Hash: hash, Refs: []string{"history term trm_x version 3", "documents term trm_x"}},
			"mark: object " + hash + " (history term trm_x version 3, and 1 more)", ""},
		{"the mark of an original", store.Loss{Action: store.LossMark, Original: true, Hash: hash, Refs: []string{"media med_x version 3"}},
			"mark: original " + hash + " (media med_x version 3)", ""},
		{"the settings", store.Loss{Action: store.LossLeave, Kind: store.SettingsKind, Reason: "version", LostSeq: 4,
			Detail: "no earlier version can be saved again: restore the store from a copy"},
			"left: settings: version 4 is lost, and no earlier version can be saved again: restore the store from a copy", ""},
		{"an object that the store cannot read", store.Loss{Action: store.LossLeave, Hash: hash, Refs: []string{"revisions rev_1"}, Detail: "short read"},
			"left: object " + hash + " (revisions rev_1): the store has it but cannot read it (short read); " +
				"whiteroom-db repair drops it, and then whiteroom accept-loss accepts it", ""},
		{"an original that the store cannot read", store.Loss{Action: store.LossLeave, Original: true, Hash: hash,
			Refs: []string{"media med_x version 3", "media med_y version 4"}, Detail: "permission denied"},
			"left: original " + hash + " (media med_x version 3, and 1 more): the store cannot read it (permission denied): " +
				"check files/ in the data directory, and run the command again", ""},
	} {
		if got := lossLine(tt.loss, false); got != tt.plain {
			t.Errorf("%s: the line is %q, want %q", tt.what, got, tt.plain)
		}
		if got, want := lossLine(tt.loss, true), tt.plain+tt.apply; got != want {
			t.Errorf("%s: the line with -apply is %q, want %q", tt.what, got, want)
		}
	}

	still := "; 2 things are left: whiteroom doctor reports them"
	for _, tt := range []struct {
		res   store.AcceptLossResult
		apply bool
		line  string
		code  int
	}{
		{store.AcceptLossResult{}, false, "nothing to accept in DB", 0},
		{store.AcceptLossResult{}, true, "nothing to accept in DB", 0},
		{store.AcceptLossResult{Unmarked: 1}, false,
			"nothing to accept in DB; whiteroom accept-loss -apply removes 1 mark of things that the store has again", 0},
		{store.AcceptLossResult{Unmarked: 3}, true, "nothing to accept in DB; removed 3 marks of things that the store has again", 0},
		{store.AcceptLossResult{Reverted: 1, Unmarked: 3}, false,
			"1 thing to accept in DB; whiteroom accept-loss -apply accepts it; whiteroom accept-loss -apply removes 3 marks of things that the store has again", 0},
		{store.AcceptLossResult{Objects: 2, Unmarked: 1, Left: 2}, true,
			"accepted 2 things in DB; removed 1 mark of things that the store has again" + still, 1},
		{store.AcceptLossResult{Left: 1, Unmarked: 2}, true,
			"nothing to accept in DB; removed 2 marks of things that the store has again; 1 thing is left: whiteroom doctor reports them", 1},
		{store.AcceptLossResult{Reverted: 1}, false, "1 thing to accept in DB; whiteroom accept-loss -apply accepts it", 0},
		{store.AcceptLossResult{Reverted: 2, Deleted: 1, Copied: 1, Objects: 3, Originals: 1}, false,
			"8 things to accept in DB; whiteroom accept-loss -apply accepts them", 0},
		{store.AcceptLossResult{Reverted: 2, Objects: 1}, true, "accepted 3 things in DB", 0},
		{store.AcceptLossResult{Deleted: 1}, true, "accepted 1 thing in DB", 0},
		{store.AcceptLossResult{Left: 1}, false, "nothing to accept in DB; 1 thing is left: whiteroom doctor reports them", 1},
		{store.AcceptLossResult{Left: 2}, true, "nothing to accept in DB" + still, 1},
		{store.AcceptLossResult{Deleted: 1, Left: 2}, true, "accepted 1 thing in DB" + still, 1},
		{store.AcceptLossResult{Copied: 2, Originals: 1, Left: 2}, false,
			"3 things to accept in DB; whiteroom accept-loss -apply accepts them" + still, 1},
	} {
		var out strings.Builder
		code := acceptSummary(env{stdout: &out}, tt.res, "DB", tt.apply)
		if want := tt.line + "\n"; code != tt.code || out.String() != want {
			t.Errorf("the last line for %+v (-apply %v) is %q with the exit code %d, want %q and %d", tt.res, tt.apply, out.String(), code, want,
				tt.code)
		}
	}
}
