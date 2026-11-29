//go:build darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd

package main

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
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
	"github.com/WhiteRoomLab/whiteroom/internal/dbserver/dbtest"
	"github.com/WhiteRoomLab/whiteroom/internal/dbwire"
	"github.com/WhiteRoomLab/whiteroom/internal/store"
	"github.com/WhiteRoomLab/whiteroom/internal/store/storetest"
)

// recoverSite is the store of the sample site, whose daemon keeps every object in a file of its own, and the daemon of a copy
// of it that whiteroom backup has made.
type recoverSite struct {
	adminSite
	copy    testDB
	release string // that the sample site builds from the store
}

func newRecoverSite(t *testing.T) recoverSite {
	t.Helper()
	site := copySample(t)
	db := newDBOptions(t, dbtest.Options{Limits: &dbLimits, ObjectFiles: true})
	if code, _, stderr := initDB(t, db, initPassword+"\n", site); code != 0 {
		t.Fatalf("whiteroom init of the sample site = %d, with stderr:\n%s", code, stderr)
	}
	schemaOnly(t, site, true)
	s := recoverSite{adminSite: adminSite{
		data: db.data, db: db.sockets, site: site, out: filepath.Join(t.TempDir(), "out"), cache: filepath.Join(t.TempDir(), "cache"),
	}}
	s.release = buildReleaseFrom(t, s.db, s.site)
	dest := filepath.Join(t.TempDir(), "copy")
	if code, _, stderr := runCmd(t, "backup", "-db", s.db, dest); code != 0 {
		t.Fatalf("whiteroom backup = %d, with stderr:\n%s", code, stderr)
	}
	s.copy = dbOn(t, dest)
	return s
}

// recoverTargets are what the tests lose: the objects of the current version of a term, of the revision that an entry
// publishes and of three media, and the originals of the media, whose hashes the documents of the media tell.
type recoverTargets struct {
	termID, revisionID string
	term, revision     string
	media              [3]struct{ id, object, original string }
}

func targetsOf(t *testing.T, data string) recoverTargets {
	t.Helper()
	r, err := storetest.OpenReader(data)
	if err != nil {
		t.Fatal(err)
	}
	var g recoverTargets
	err = r.View(t.Context(), func(tx *store.Tx) error {
		terms, err := tx.Documents(content.RefTerm)
		if err != nil || len(terms) == 0 {
			return errors.Join(errors.New("the sample site has no term"), err)
		}
		g.termID, g.term = terms[0].ID, terms[0].Hash
		entries, err := tx.Documents(content.RefEntry)
		if err != nil {
			return err
		}
		for _, e := range entries {
			var d struct {
				PublishedRevision string `json:"publishedRevision"`
			}
			if err := json.Unmarshal(e.Data, &d); err != nil {
				return err
			}
			if d.PublishedRevision == "" {
				continue
			}
			rev, err := tx.Revision(d.PublishedRevision)
			if err != nil {
				return err
			}
			g.revisionID, g.revision = rev.ID, rev.Hash
			break
		}
		media, err := tx.Documents(content.RefMedia)
		if err != nil || len(media) < len(g.media) {
			return errors.Join(errors.New("the sample site has too few media"), err)
		}
		for i := range g.media {
			var m struct {
				Hash string `json:"hash"`
			}
			if err := json.Unmarshal(media[i].Data, &m); err != nil {
				return err
			}
			g.media[i].id, g.media[i].object, g.media[i].original = media[i].ID, media[i].Hash, m.Hash
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	m := g.media
	if g.revisionID == "" || m[0].original == m[1].original || m[1].original == m[2].original || m[0].original == m[2].original {
		t.Fatalf("the sample site has no published revision, or media of one original: %+v", g)
	}
	return g
}

// objectFile returns the path of the file of the object with the hash in the data directory data.
func objectFile(data, hash string) string {
	digits := strings.TrimPrefix(hash, "sha256:")
	return filepath.Join(data, "logdb", "objects", digits[:2], digits)
}

// originalFile returns the path of the file of the original with the hash in the data directory data.
func originalFile(data, hash string) string {
	digits := strings.TrimPrefix(hash, "sha256:")
	return filepath.Join(data, "files", digits[:2], digits)
}

// repaired stops the daemon of the store, does the damage, in which nothing else may open the data directory, repairs the data
// directory as whiteroom-db repair -apply does, which drops the objects that it cannot read and keeps the rows that name them,
// and starts the daemon again. The repair must have dropped things objects.
func (s recoverSite) repaired(t *testing.T, things int, damage func()) {
	t.Helper()
	stopDB(t, s.database())
	damage()
	got, err := dbtest.Repair(t.Context(), s.data, filepath.Join(t.TempDir(), "keep"), dbtest.Options{Limits: &dbLimits, ObjectFiles: true})
	if err != nil || got != things {
		t.Fatalf("the repair of the data directory = %d things, %v, want %d", got, err, things)
	}
	startDB(t, s.database())
}

// lose removes the files of the objects and of the originals, as a disk that loses files does, and repairs the data directory.
func (s recoverSite) lose(t *testing.T, objects, originals []string) {
	t.Helper()
	s.repaired(t, len(objects), func() {
		for _, hash := range objects {
			if err := os.Remove(objectFile(s.data, hash)); err != nil {
				t.Fatal(err)
			}
		}
		for _, hash := range originals {
			if err := os.Remove(originalFile(s.data, hash)); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// recover runs whiteroom recover from the copy.
func (s recoverSite) recover(t *testing.T) (code int, stdout, stderr string) {
	t.Helper()
	return runCmd(t, "recover", "-db", s.db, "-from", s.copy.sockets)
}

// summaryOf returns the last line that whiteroom recover prints for the daemons of s, from what it has done, and the rest.
func (s recoverSite) summaryOf(did, rest string) string {
	return did + " in " + s.db + " from " + s.copy.sockets + rest
}

// recoverLines splits what whiteroom recover printed on stdout into the lines of the things and the last line, which must be
// summary.
func recoverLines(t *testing.T, what, stdout, summary string) []string {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(stdout, "\n"), "\n")
	if !strings.HasSuffix(stdout, "\n") || lines[len(lines)-1] != summary {
		t.Errorf("%s: whiteroom recover printed:\n%s\nwant the last line %q", what, stdout, summary)
	}
	return lines[:len(lines)-1]
}

// checkLines checks that the lines match the patterns, each a whole line.
func checkLines(t *testing.T, what string, lines, patterns []string) {
	t.Helper()
	if len(lines) != len(patterns) {
		t.Errorf("%s: whiteroom recover printed %d lines of things, want %d:\n%s", what, len(lines), len(patterns), strings.Join(lines, "\n"))
		return
	}
	for i, p := range patterns {
		if !regexp.MustCompile("^" + p + "$").MatchString(lines[i]) {
			t.Errorf("%s: the line %d is %q, want one that matches %s", what, i+1, lines[i], p)
		}
	}
}

// sortedByHash returns the patterns of the lines of things that have the hashes, in the order of the hashes.
func sortedByHash(hashes, patterns []string) []string {
	idx := make([]int, len(hashes))
	for i := range idx {
		idx[i] = i
	}
	slices.SortFunc(idx, func(a, b int) int { return strings.Compare(hashes[a], hashes[b]) })
	sorted := make([]string, len(idx))
	for i, j := range idx {
		sorted[i] = patterns[j]
	}
	return sorted
}

// lastActivity returns the number of the records of the activity log of the daemon of db, and the last of them.
func lastActivity(t *testing.T, db testDB) (n int, last audit.Record) {
	t.Helper()
	records := logsOf(t, db).activity
	if len(records) == 0 {
		t.Fatalf("the activity log of %s has no record", db.data)
	}
	return len(records), records[len(records)-1]
}

// TestRecover loses the objects of a term, of a revision and of a medium and the originals of two media, repairs the store as
// whiteroom-db repair does, and restores what the copy has: whiteroom doctor, which has reported them, finds no problem
// after it, and a build from the store makes the release that it made before; the commit has the record store.recover.
func TestRecover(t *testing.T) {
	s := newRecoverSite(t)
	g := targetsOf(t, s.data)
	m := g.media
	s.lose(t, []string{g.term, g.revision, m[0].object}, []string{m[0].original, m[1].original})

	code, stdout, _ := doctorOn(t, s.database(), "")
	problems, last := doctorLines(t, stdout)
	if code != 1 || !strings.Contains(last, " found in ") || strings.Contains(stdout, "engine: ") {
		t.Fatalf("whiteroom doctor before the recovery = %d, with stdout:\n%s\nwant 1, and no problem of the engine", code, stdout)
	}
	for _, part := range []string{"index: ", "history: ", "original: "} {
		if !slices.ContainsFunc(problems, func(p string) bool { return strings.HasPrefix(p, part) }) {
			t.Errorf("whiteroom doctor before the recovery has no problem %q:\n%s", part, stdout)
		}
	}
	before, _ := lastActivity(t, s.database())

	code, stdout, stderr := s.recover(t)
	if code != 0 || stderr != "" {
		t.Fatalf("whiteroom recover = %d, with stderr:\n%s\nand stdout:\n%s", code, stderr, stdout)
	}
	lines := recoverLines(t, "the recovery", stdout, s.summaryOf("recovered 3 objects and 2 originals", ""))
	// The originals are written first, and then the objects, which a commit has in the order of their hashes.
	checkLines(t, "the recovery", lines, append(
		sortedByHash([]string{m[0].original, m[1].original}, []string{
			"recovered: original " + m[0].original + ` \(media ` + m[0].id + ` version \d+\)`,
			"recovered: original " + m[1].original + ` \(media ` + m[1].id + ` version \d+\)`,
		}),
		sortedByHash([]string{g.term, g.revision, m[0].object}, []string{
			"recovered: object " + g.term + ` \(history term ` + g.termID + ` version \d+, and 1 more\)`,
			"recovered: object " + g.revision + ` \(revisions ` + g.revisionID + `\)`,
			"recovered: object " + m[0].object + ` \(history media ` + m[0].id + ` version \d+, and 1 more\)`,
		})...))

	n, record := lastActivity(t, s.database())
	if n != before+1 || record.Action != audit.StoreRecover || record.Actor != audit.System || record.Log != audit.ActivityLog ||
		!maps.Equal(record.Detail, map[string]string{"objects": "3", "originals": "2"}) {
		t.Errorf("the activity log has %d records after the recovery, %d before, and the last is %+v, want one more, store.recover "+
			"by the system, with 3 objects and 2 originals", n, before, record)
	}
	code, stdout, stderr = doctorOn(t, s.database(), "", s.site)
	checkClean(t, "after the recovery", s.db, code, stdout, stderr, false)
	if got := buildReleaseFrom(t, s.db, s.site); got != s.release {
		t.Errorf("the build after the recovery makes the release %s, the build before the loss %s", got, s.release)
	}

	// Nothing is left to restore, and nothing is written.
	code, stdout, stderr = s.recover(t)
	if want := "nothing to recover in " + s.db + "\n"; code != 0 || stdout != want || stderr != "" {
		t.Errorf("the second whiteroom recover = %d, with stdout %q and stderr %q, want 0 and %q", code, stdout, stderr, want)
	}
	if after, _ := lastActivity(t, s.database()); after != n {
		t.Errorf("the activity log has %d records after the second recovery, %d before", after, n)
	}
}

// TestRecoverLost restores what the copy has, and tells a line each of what it has not: an object that was saved after the copy
// was taken, an object that the copy cannot read, which leaves the original of its medium unknown, and an original that the copy
// lacks or has with other data. The exit code is 1, whiteroom doctor goes on reporting them, and a second run tells the same
// and writes nothing.
func TestRecoverLost(t *testing.T) {
	s := newRecoverSite(t)
	g := targetsOf(t, s.data)
	m := g.media

	// A version of the term that the copy does not have.
	w, err := storetest.Open(s.data)
	if err != nil {
		t.Fatal(err)
	}
	var newTerm string
	err = w.Update(t.Context(), func(tx *store.Tx) error {
		doc, err := tx.Document(content.RefTerm, g.termID)
		if err != nil {
			return err
		}
		data := strings.Replace(string(doc.Data), `"corporate-site"`, `"corporate-site-2"`, 1)
		if data == string(doc.Data) {
			return errors.New("the term has no slug to change")
		}
		v, err := tx.Put(content.RefTerm, g.termID, []byte(data), doctorUser)
		if err != nil {
			return err
		}
		newTerm = v.Hash
		return tx.Record(audit.Record{Log: audit.ActivityLog, Actor: audit.System, Action: audit.StoreWrite})
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	// What the copy cannot give: the object of a medium, an original, and an original with other bytes.
	for _, f := range []string{objectFile(s.copy.data, m[0].object), originalFile(s.copy.data, m[1].original)} {
		if err := os.Remove(f); err != nil {
			t.Fatal(err)
		}
	}
	flipBit(t, originalFile(s.copy.data, m[2].original), 0)
	s.lose(t, []string{newTerm, g.revision, m[0].object}, []string{m[0].original, m[1].original, m[2].original})
	before, _ := lastActivity(t, s.database())
	commits := commitsOf(t, s.database())

	// First the object of the medium, which the copy cannot read, and the originals in the order of their hashes, then the medium
	// whose original is not known, and the objects: the one that the copy lacks, and, in the first run, the one that it gives.
	things := append(append([]string{
		"lost: object " + m[0].object + ` \(history media ` + m[0].id + ` version \d+, and 1 more\): the copy cannot read it: .+`,
	}, sortedByHash([]string{m[1].original, m[2].original}, []string{
		"lost: original " + m[1].original + ` \(media ` + m[1].id + ` version \d+\): the copy does not have it`,
		"lost: original " + m[2].original + ` \(media ` + m[2].id + ` version \d+\): .*the data has the hash .+`,
	})...),
		`lost: the original of media `+m[0].id+` version \d+: the object of the medium is lost, so the hash of the original is not known`,
		"lost: object "+newTerm+` \(history term `+g.termID+` version \d+, and 1 more\): the copy does not have it`)
	for _, run := range []string{"the first run", "the second run"} {
		code, stdout, stderr := s.recover(t)
		if code != 1 || stderr != "" {
			t.Fatalf("%s: whiteroom recover = %d, with stderr:\n%s\nand stdout:\n%s", run, code, stderr, stdout)
		}
		restored, want := "0 objects", things
		if run == "the first run" {
			restored = "1 object"
			want = append(slices.Clone(things), "recovered: object "+g.revision+` \(revisions `+g.revisionID+`\)`)
		}
		lines := recoverLines(t, run, stdout, s.summaryOf("recovered "+restored+" and 0 originals",
			"; 5 things are still lost: whiteroom doctor reports them"))
		checkLines(t, run, lines, want)
		if run == "the first run" {
			n, record := lastActivity(t, s.database())
			if n != before+1 || record.Action != audit.StoreRecover || !maps.Equal(record.Detail, map[string]string{"objects": "1", "originals": "0"}) {
				t.Errorf("the activity log has %d records after the first run, %d before, and the last is %+v, want one more, store.recover "+
					"with 1 object and 0 originals", n, before, record)
			}
			commits = commitsOf(t, s.database())
		} else if got := commitsOf(t, s.database()); got != commits {
			t.Errorf("the second run has written: the last commit is %d, was %d", got, commits)
		}
	}

	// What is lost is reported still, and no original is left in files/, whole or in part.
	code, stdout, _ := doctorOn(t, s.database(), "")
	if code != 1 || !strings.Contains(stdout, newTerm) {
		t.Errorf("whiteroom doctor after the recovery = %d, with stdout:\n%s\nwant 1, and the object %s", code, stdout, newTerm)
	}
	for _, hash := range []string{m[0].original, m[1].original, m[2].original} {
		if _, err := os.Stat(originalFile(s.data, hash)); err == nil {
			t.Errorf("the original %s is in files/ after the runs that could not restore it", hash)
		}
	}
	// The daemon removes the file that it was writing when the request ends, which may be after the command has returned.
	var left []string
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		left = left[:0]
		err = filepath.WalkDir(filepath.Join(s.data, "files"), func(p string, d os.DirEntry, err error) error {
			if err == nil && strings.HasPrefix(d.Name(), ".tmp-") {
				left = append(left, p)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(left) == 0 || time.Now().After(deadline) {
			break
		}
	}
	for _, p := range left {
		t.Errorf("the file %s is left in files/ 5 seconds after the runs", p)
	}
}

// TestRecoverUnreadable runs the command on a store that the repair has not dropped an object of, whose file has other bytes:
// the object is told, with the advice to repair, nothing is written, and after the repair the command restores it.
func TestRecoverUnreadable(t *testing.T) {
	s := newRecoverSite(t)
	g := targetsOf(t, s.data)
	flipBit(t, objectFile(s.data, g.term), 0)
	commits := commitsOf(t, s.database())

	code, stdout, stderr := s.recover(t)
	if code != 1 || stderr != "" {
		t.Fatalf("whiteroom recover = %d, with stderr:\n%s\nand stdout:\n%s", code, stderr, stdout)
	}
	lines := recoverLines(t, "before the repair", stdout,
		s.summaryOf("recovered 0 objects and 0 originals", "; 1 thing is still lost: whiteroom doctor reports them"))
	checkLines(t, "before the repair", lines, []string{"lost: object " + g.term + ` \(history term ` + g.termID + ` version \d+, and 1 more\): ` +
		`the store has it but cannot read it \(.+\); whiteroom-db repair drops it, and then whiteroom recover restores it`})
	if got := commitsOf(t, s.database()); got != commits {
		t.Errorf("the command has written: the last commit is %d, was %d", got, commits)
	}

	s.repaired(t, 1, func() {})
	code, stdout, stderr = s.recover(t)
	if code != 0 || stderr != "" {
		t.Fatalf("whiteroom recover after the repair = %d, with stderr:\n%s\nand stdout:\n%s", code, stderr, stdout)
	}
	lines = recoverLines(t, "after the repair", stdout, s.summaryOf("recovered 1 object and 0 originals", ""))
	checkLines(t, "after the repair", lines, []string{"recovered: object " + g.term + ` \(history term ` + g.termID + ` version \d+, and 1 more\)`})
	code, stdout, stderr = doctorOn(t, s.database(), "", s.site)
	checkClean(t, "after the repair and the recovery", s.db, code, stdout, stderr, false)
}

// TestRecoverBesideAdmin runs the command while a whiteroom serve admin is connected as the writer: it fails after the wait for
// the lock, with the advice to stop the server, which does not name the admin API, prints nothing on stdout, and the server is as
// it was.
func TestRecoverBesideAdmin(t *testing.T) {
	t.Parallel()
	s := newRecoverSite(t)
	a := startAdmin(t, t.Context(), s.args()...)
	cookie := a.login(t)
	if built := a.waitBuilt(t, cookie); failedBuild(built) || built.Last.Release == "" {
		t.Fatalf("the start build has %+v, want a release\nstderr:\n%s", built.Last, a.stderr)
	}
	start := time.Now()
	code, stdout, stderr := runCmdIn(t, noRead{t}, "recover", "-db", s.db, "-from", s.copy.sockets)
	if elapsed := time.Since(start); elapsed > 30*time.Second {
		t.Errorf("whiteroom recover took %v, want a few seconds", elapsed)
	}
	lines := strings.Split(strings.TrimSuffix(stderr, "\n"), "\n")
	if code != 1 || stdout != "" || len(lines) != 2 || !strings.HasPrefix(lines[0], "whiteroom recover: ") ||
		!strings.HasSuffix(lines[0], ": another process is connected as the writer") ||
		lines[1] != "whiteroom recover: stop whiteroom serve admin on this store, and run the command again" {
		t.Errorf("whiteroom recover beside the server = %d, with stdout %q and stderr:\n%s\nwant 1, the error of the second writer and the "+
			"advice that does not name the admin API", code, stdout, stderr)
	}
	if status, _, _, err := a.try(http.MethodGet, "/api/builds", "", "Cookie", cookie); err != nil || status != http.StatusOK {
		t.Errorf("the server answers %d (%v) after whiteroom recover, want %d", status, err, http.StatusOK)
	}
	if code := a.stop(t); code != 0 {
		t.Errorf("whiteroom serve admin = %d after its context is done, want 0", code)
	}
	checkUnlocked(t, "after the server", s.data)
	if code, stdout, stderr := s.recover(t); code != 0 || stdout != "nothing to recover in "+s.db+"\n" || stderr != "" {
		t.Errorf("whiteroom recover after the server = %d, with stdout %q and stderr %q, want 0 and nothing to recover", code, stdout, stderr)
	}
}

// TestRecoverUnreachable runs the command where a daemon cannot be reached, which it tries for the copy first: nothing is
// written in the store, the error names the directory that is wrong, and when both are, that of the copy. A copy that is the
// store, and a context that is done, fail too.
func TestRecoverUnreachable(t *testing.T) {
	t.Parallel()
	s := newRecoverSite(t)
	before := stateOf(t, s.data)
	commits := commitsOf(t, s.database())
	none := func() string { return shortDir(t) }
	noCopy, noStore, neither := none(), none(), [2]string{none(), none()}
	t.Run("the commands", func(t *testing.T) {
		for _, tt := range []struct {
			what, db, from, stderr string
		}{
			{"a copy that cannot be reached", s.db, noCopy, noDaemon("whiteroom recover", noCopy, dbwire.ReaderSocket)},
			{"a store that cannot be reached", noStore, s.copy.sockets, noDaemon("whiteroom recover", noStore, dbwire.WriterSocket)},
			{"neither", neither[0], neither[1], noDaemon("whiteroom recover", neither[1], dbwire.ReaderSocket)},
		} {
			t.Run(tt.what, func(t *testing.T) {
				t.Parallel()
				code, stdout, stderr := runCmdIn(t, noRead{t}, "recover", "-db", tt.db, "-from", tt.from)
				if code != 1 || stdout != "" || stderr != tt.stderr {
					t.Errorf("whiteroom recover = %d, with stdout %q and stderr:\n%s\nwant 1, nothing, and:\n%s", code, stdout, stderr, tt.stderr)
				}
			})
		}
		t.Run("a copy that is the store", func(t *testing.T) {
			t.Parallel()
			code, stdout, stderr := runCmd(t, "recover", "-db", s.db, "-from", s.db)
			if want := "whiteroom recover: the copy is the store itself: both are in the same data directory\n"; code != 1 || stdout != "" ||
				stderr != want {
				t.Errorf("whiteroom recover of the store from itself = %d, with stdout %q and stderr:\n%s\nwant 1, nothing, and %q", code,
					stdout, stderr, want)
			}
		})
		t.Run("a context that is done", func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			var out, errOut strings.Builder
			code := run(ctx, []string{"recover", "-db", s.db, "-from", s.copy.sockets}, testEnv(strings.NewReader(""), &out, &errOut))
			if code != 1 || out.String() != "" || errOut.String() != "whiteroom recover: interrupted\n" {
				t.Errorf("whiteroom recover after the context is done = %d, with stdout %q and stderr %q, want 1, nothing and interrupted",
					code, out.String(), errOut.String())
			}
		})
	})
	if after := stateOf(t, s.data); after != before {
		t.Errorf("the commands that failed changed the data directory:\n%s\nwas:\n%s", after, before)
	}
	if got := commitsOf(t, s.database()); got != commits {
		t.Errorf("the commands that failed wrote: the last commit is %d, was %d", got, commits)
	}
}

// TestRecoverUsage checks the usage and the usage errors, and the settings: the item db of the config file gives what -db leaves
// out, -from is a flag only, and the other items are checked.
func TestRecoverUsage(t *testing.T) {
	s := newRecoverSite(t)
	code, stdout, help := runCmd(t, "recover", "-h")
	if code != 0 || stdout != "" || !strings.HasPrefix(help, recoverUsage) {
		t.Fatalf("whiteroom recover -h = %d, with stdout %q and stderr:\n%s\nwant 0, and the usage on stderr", code, stdout, help)
	}
	if words := strings.Join(strings.Fields(doctorUsage), " "); !strings.Contains(words, "are restored from a copy by whiteroom recover") {
		t.Errorf("the usage of whiteroom doctor does not say that whiteroom recover restores what is lost:\n%s", doctorUsage)
	}
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.yaml")
	_, openErr := os.Open(missing)
	unknown := writeConfig(t, dir, "unknown.yaml", "db: "+strconv.Quote(s.db)+"\nsnack: 1\n")
	fromItem := writeConfig(t, dir, "from.yaml", "db: "+strconv.Quote(s.db)+"\nfrom: "+strconv.Quote(s.copy.sockets)+"\n")
	noDB := writeConfig(t, dir, "no-db.yaml", "addr: 127.0.0.1:8081\n")
	noCopy := "whiteroom recover: no copy: give -from DIR, the directory of the sockets of a daemon on a copy of the data directory\n" + help
	noArg := "whiteroom recover: unexpected argument \"x\": the command takes flags only\n" + help
	for _, tt := range []struct {
		what   string
		args   []string
		stderr string
	}{
		{"no flag", nil, noCopy},
		{"no copy", []string{"-db", s.db}, noCopy},
		{"an empty copy", []string{"-db", s.db, "-from", ""}, noCopy},
		{"no database", []string{"-from", s.copy.sockets}, "whiteroom recover: " + errNoDB + "\n" + help},
		{"an empty database", []string{"-db", "", "-from", s.copy.sockets}, "whiteroom recover: " + errNoDB + "\n" + help},
		{"an argument", []string{"-db", s.db, "-from", s.copy.sockets, "x"}, noArg},
		{"an argument before the flags", []string{"x", "-db", s.db, "-from", s.copy.sockets}, noArg},
		{"the flag -data", []string{"-data", "d", "-from", s.copy.sockets}, "flag provided but not defined: -data\n" + help},
		{"the flag -url", []string{"-url", "https://example.com", "-db", s.db, "-from", s.copy.sockets},
			"flag provided but not defined: -url\n" + help},
		{"a flag without a value", []string{"-from"}, "flag needs an argument: -from\n" + help},
		{"a config file that is missing", []string{"-config", missing, "-from", s.copy.sockets}, "whiteroom recover: " + openErr.Error() + "\n"},
		{"an unknown item", []string{"-config", unknown, "-from", s.copy.sockets}, unknown + ":2:1: /snack: unknown item\n"},
		{"-from as an item", []string{"-config", fromItem, "-from", s.copy.sockets}, fromItem + ":2:1: /from: unknown item\n"},
		{"-from as an item and no flag", []string{"-config", fromItem}, noCopy},
		{"no item db", []string{"-config", noDB, "-from", s.copy.sockets}, "whiteroom recover: " + errNoDB + "\n" + help},
	} {
		code, stdout, stderr := runCmd(t, append([]string{"recover"}, tt.args...)...)
		if code != 2 || stdout != "" || stderr != tt.stderr {
			t.Errorf("%s: whiteroom recover %s = %d, with stdout %q and stderr:\n%s\nwant 2, and stderr:\n%s", tt.what, strings.Join(tt.args, " "),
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
		{"the item db", []string{"-config", good, "-from", s.copy.sockets}},
		{"the flag over the item", []string{"-config", bad, "-db", s.db, "-from", s.copy.sockets}},
	} {
		code, stdout, stderr := runCmd(t, append([]string{"recover"}, tt.args...)...)
		if want := "nothing to recover in " + s.db + "\n"; code != 0 || stdout != want || stderr != "" {
			t.Errorf("%s: whiteroom recover = %d, with stdout %q and stderr %q, want 0 and %q", tt.what, code, stdout, stderr, want)
		}
	}
}
