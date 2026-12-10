package store

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/WhiteRoomLab/whiteroom/internal/audit"
	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/dbschema"
	"github.com/WhiteRoomLab/whiteroom/internal/dbserver"
	"github.com/WhiteRoomLab/whiteroom/internal/dbserver/dbtest"
	"github.com/WhiteRoomLab/whiteroom/internal/logdb"
	"github.com/WhiteRoomLab/whiteroom/internal/vfs"
	"github.com/WhiteRoomLab/whiteroom/internal/vfs/simfs"
)

func logOpts(o logdb.Options) options {
	return options{log: &o, now: func() time.Time { return testTime }}
}

// newLogStore creates a store of the log backend with o in a new directory, and returns it with the directory. The end
// of the test closes it.
func newLogStore(t *testing.T, o logdb.Options) (*Store, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	s, err := create(dir, logOpts(o))
	if err != nil {
		t.Fatalf("create() = %v", err)
	}
	s.now = func() time.Time { return testTime }
	t.Cleanup(func() { _ = s.Close() })
	return s, dir
}

// reopenLog opens the store of the log backend in dir with o. The end of the test closes it.
func reopenLog(t *testing.T, dir string, o logdb.Options) *Store {
	t.Helper()
	s, err := open(dir, logOpts(o))
	if err != nil {
		t.Fatalf("open() = %v", err)
	}
	s.now = func() time.Time { return testTime }
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// rawUpdate runs f in an Update of the engine of s, past the backend.
func rawUpdate(t *testing.T, s *Store, f func(tx *logdb.Tx) error) {
	t.Helper()
	if err := logDB(t, s).Update(t.Context(), f); err != nil {
		t.Fatalf("Update() of the engine = %v", err)
	}
}

// logTables are the tables of the log backend by the names that the tests count them by; versions is the table
// history (3.4).
var logTables = map[string]uint32{
	"versions": tableHistory, "documents": tableDocuments, "revisions": tableRevisions, "summaries": tableSummaries,
	"references": tableReferences, "operations": tableOperations, "accounts": tableAccounts, "sessions": tableSessions,
}

// count returns the number of rows of table in s, of the tables of 3.4 by name: the objects of the engine, or the keys
// of a table of logTables.
func count(t *testing.T, s *Store, table string) int {
	t.Helper()
	n := 0
	if err := logDB(t, s).View(t.Context(), func(tx *logdb.Tx) error {
		if table == "objects" {
			tx.Objects(func([sha256.Size]byte, int64) bool { n++; return true })
			return nil
		}
		id, ok := logTables[table]
		if !ok {
			return fmt.Errorf("no table %s", table)
		}
		tx.Scan(id, nil, func(_, _ []byte) bool { n++; return true })
		return nil
	}); err != nil {
		t.Fatalf("count of the rows of %s = %v", table, err)
	}
	return n
}

// checkConsistent checks that the current version of every document is its latest one (in a store of the log backend),
// and that the index is the one that the documents and the revisions give.
func checkConsistent(t *testing.T, s *Store) {
	t.Helper()
	if _, ok := s.b.(*logBackend); ok {
		if n, err := inconsistentLog(t, s); err != nil || n != 0 {
			t.Errorf("documents that are not at their latest versions = %d, %v; want 0", n, err)
		}
	}
	if problem, err := indexProblem(t, s); err != nil || problem != "" {
		t.Errorf("the index differs from the one that the documents give: %q, %v; want the same", problem, err)
	}
}

// inconsistentLog returns the number of documents of s, a store of the log backend, whose value in documents is not
// that of their latest version in history, or that have one although that is a deletion, or that have none although it
// is not, or that have one without versions.
func inconsistentLog(t *testing.T, s *Store) (int, error) {
	t.Helper()
	n := 0
	err := logDB(t, s).View(t.Context(), func(tx *logdb.Tx) error {
		type version struct{ key, value []byte }
		latest := map[string]version{} // of each document, by its key in documents
		tx.Scan(tableHistory, nil, func(key, value []byte) bool {
			// After the key of the document: 0x00 and the seq in 8 bytes, in ascending order.
			if len(key) < 9 {
				n++
				return true
			}
			latest[string(key[:len(key)-9])] = version{bytes.Clone(key), value}
			return true
		})
		for doc, last := range latest {
			v, err := decodeVersion(tableHistory, last.key, last.value, "", "")
			if err != nil {
				return err
			}
			cur, ok := tx.Get(tableDocuments, []byte(doc))
			if ok == (v.Hash == "") || ok && !bytes.Equal(cur, last.value) {
				n++
			}
		}
		tx.Scan(tableDocuments, nil, func(key, _ []byte) bool {
			if _, ok := latest[string(key)]; !ok {
				n++ // without versions
			}
			return true
		})
		return nil
	})
	return n, err
}

// checkIntegrity checks that the engine finds what it keeps intact, and that the data of every object has its hash.
func checkIntegrity(t *testing.T, s *Store) {
	t.Helper()
	if verr, changed, err := integrityLog(t, s); verr != nil || err != nil || changed != nil {
		t.Errorf("Verify() = %v, objects with other data %q, %v; want nil and none", verr, changed, err)
	}
}

// integrityLog returns the error of Verify of the engine of s, a store of the log backend, which checks that its state
// is that of its log and that the data of every object has its hash, and the hashes of the objects whose data has
// another hash.
func integrityLog(t *testing.T, s *Store) (verr error, changed []string, err error) {
	t.Helper()
	d := logDB(t, s)
	verr = d.Verify(t.Context())
	err = d.View(t.Context(), func(tx *logdb.Tx) error {
		var hashes [][sha256.Size]byte
		tx.Objects(func(h [sha256.Size]byte, _ int64) bool {
			hashes = append(hashes, h)
			return true
		})
		for _, h := range hashes {
			data, err := tx.Object(h)
			if err != nil {
				return err
			}
			if sha256.Sum256(data) != h {
				changed = append(changed, hashText(h[:]))
			}
		}
		return nil
	})
	return verr, changed, err
}

// savedAts returns the saved_at of the rows of table in s, versions or revisions, in the order of their seqs.
func savedAts(t *testing.T, s *Store, table string) []string {
	t.Helper()
	type row struct {
		seq int64
		at  string
	}
	var rows []row
	if err := logDB(t, s).View(t.Context(), func(tx *logdb.Tx) error {
		id, ok := logTables[table]
		if !ok || id == tableDocuments {
			return fmt.Errorf("no saved_at in %s", table)
		}
		var err error
		tx.Scan(id, nil, func(key, value []byte) bool {
			r := valueReader{b: value}
			seq := r.seq()
			if id == tableRevisions {
				r.field() // the entry
				r.bytes(sha256.Size)
			} else {
				r.field() // the hash
			}
			at := r.field()
			r.field() // the user
			if !r.done() {
				err = invalidValue(id, key)
				return false
			}
			rows = append(rows, row{seq, string(at)})
			return true
		})
		return err
	}); err != nil {
		t.Fatalf("saved_at of the versions = %v", err)
	}
	slices.SortFunc(rows, func(a, b row) int { return cmp.Compare(a.seq, b.seq) })
	var got []string
	for _, r := range rows {
		got = append(got, r.at)
	}
	return got
}

// corruptObjects changes the data of every object of s behind the back of the store, and returns what the data of an
// object, original, is after it. It flips the first byte of the data in the files of the engine: that of the object in
// objects/, or the bytes of an inline one in the record that has put it, which a segment of the log has once. The
// engine reads the data from the files at each read.
func corruptObjects(t *testing.T, s *Store) func(original []byte) []byte {
	t.Helper()
	fsys := logFS(t, s)
	objects := map[string][]byte{} // the data, by the hex digits of the hash
	if err := logDB(t, s).View(t.Context(), func(tx *logdb.Tx) error {
		var hashes [][sha256.Size]byte
		tx.Objects(func(h [sha256.Size]byte, _ int64) bool {
			hashes = append(hashes, h)
			return true
		})
		for _, h := range hashes {
			data, err := tx.Object(h)
			if err != nil {
				return err
			}
			objects[hex.EncodeToString(h[:])] = data
		}
		return nil
	}); err != nil {
		t.Fatalf("the objects of the engine: %v", err)
	}
	entries, err := fsys.ReadDir("log")
	if err != nil {
		t.Fatal(err)
	}
	segments := map[string][]byte{} // by name in logdb/
	for _, e := range entries {
		segments["log/"+e.Name()] = readLogFile(t, fsys, "log/"+e.Name())
	}
	for digits, data := range objects {
		file := "objects/" + digits[:2] + "/" + digits
		_, err := fsys.Lstat(file)
		if err == nil {
			// The data after the header of the file.
			if got := readLogFile(t, fsys, file); !bytes.Equal(got[min(16, len(got)):], data) {
				t.Fatalf("logdb/%s has %q, want the header and %q", file, got, data)
			}
			flipByte(t, fsys, file, 16)
			continue
		}
		if !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
		var at []string
		var name string
		var off int
		for seg, content := range segments {
			for i := 0; ; i++ {
				n := bytes.Index(content[i:], data)
				if n < 0 {
					break
				}
				i += n
				at = append(at, fmt.Sprintf("%s at %d", seg, i))
				name, off = seg, i
			}
		}
		if len(at) != 1 {
			t.Fatalf("the data of the object %s is in logdb/ %d times (%q), want once", digits, len(at), at)
		}
		flipByte(t, fsys, name, int64(off))
	}
	return func(original []byte) []byte {
		changed := bytes.Clone(original)
		changed[0] ^= 1
		return changed
	}
}

// readLogFile returns the data of the file name of fsys, the directory of an engine.
func readLogFile(t *testing.T, fsys vfs.FS, name string) []byte {
	t.Helper()
	f, err := fsys.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// flipByte flips the lowest bit of the byte at off in the file name of fsys, the directory of an engine.
func flipByte(t *testing.T, fsys vfs.FS, name string, off int64) {
	t.Helper()
	f, err := fsys.OpenFile(name, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 1)
	_, err = f.ReadAt(b, off)
	if err == nil {
		b[0] ^= 1
		_, err = f.WriteAt(b, off)
	}
	if err := errors.Join(err, f.Close()); err != nil {
		t.Fatal(err)
	}
}

// firstSegment is the first segment of the log of an engine, in its directory.
const firstSegment = "log/0000000000000001-0000000000000001.log"

// logFiles returns the size of each file in logdb/ of the data directory dir, by its path in dir.
func logFiles(t *testing.T, dir string) map[string]int64 {
	t.Helper()
	m := map[string]int64{}
	if err := filepath.WalkDir(filepath.Join(dir, "logdb"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		m[filepath.ToSlash(rel)] = info.Size()
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return m
}

// show returns v, a result of a method of Tx, as text, with the hash and the size of the data in place of the data.
func show(v any) string {
	if rv := reflect.ValueOf(v); rv.Kind() == reflect.Slice && rv.IsNil() {
		return "nil"
	}
	switch v := v.(type) {
	case []byte:
		return fmt.Sprintf("%d bytes %s", len(v), sum(v))
	case Document:
		return fmt.Sprintf("%+v %s", v.Version, show(v.Data))
	case []Document:
		var docs []string
		for _, d := range v {
			docs = append(docs, show(d))
		}
		return "[" + strings.Join(docs, "; ") + "]"
	case Revision:
		data := v.Data
		v.Data = nil
		return fmt.Sprintf("%+v %s", v, show(data))
	case Summary:
		return summaryText(v)
	case []Summary:
		var sums []string
		for _, s := range v {
			sums = append(sums, summaryText(s))
		}
		return "[" + strings.Join(sums, "; ") + "]"
	case AccountRow:
		return v.ID + " " + show(v.Data)
	case []AccountRow:
		var rows []string
		for _, r := range v {
			rows = append(rows, show(r))
		}
		return "[" + strings.Join(rows, "; ") + "]"
	case SessionRow:
		return v.Key + " " + show(v.Data)
	case []SessionRow:
		var rows []string
		for _, r := range v {
			rows = append(rows, show(r))
		}
		return "[" + strings.Join(rows, "; ") + "]"
	}
	return fmt.Sprintf("%+v", v)
}

// summaryText returns the summary s as text: its kind and ID, and the JSON of what it has.
func summaryText(s Summary) string {
	row := summaryRow{
		Entry: s.Entry, Published: s.Published, Latest: s.Latest, Term: s.Term, Media: s.Media, Author: s.Author,
		Menu: s.Menu, Form: s.Form, Redirect: s.Redirect,
	}
	data, err := row.marshal()
	if err != nil {
		return fmt.Sprintf("%s %q error %v", s.Kind, s.ID, err)
	}
	return fmt.Sprintf("%s %q %s", s.Kind, s.ID, data)
}

// recorder returns a function that adds to out a line with what, and what a method returns.
func recorder(out *[]string) func(what string) func(v any, err error) {
	return func(what string) func(any, error) {
		return func(v any, err error) {
			line := what + ": " + show(v)
			if err != nil {
				line += fmt.Sprintf(" error %q (not exist %v, exist %v)", err, errors.Is(err, fs.ErrNotExist),
					errors.Is(err, fs.ErrExist))
			}
			*out = append(*out, line)
		}
	}
}

// roundTripRevisions are the IDs of the revisions of roundTrip; it never adds the last one.
var roundTripRevisions = []string{revisionID, "rev_01JE0000000000000000000001", "rev_01JE0000000000000000000002",
	"rev_01JE0000000000000000000003"}

// roundTrip runs the same Updates on s, of any backend, and returns what they return, a line each. Some fail in the
// shared code between writes, and one is rolled back.
func roundTrip(t *testing.T, s *Store) []string {
	t.Helper()
	n := 0
	s.now = func() time.Time {
		n++
		return testTime.Add(time.Duration(n) * time.Millisecond)
	}
	var out []string
	rec := recorder(&out)
	run := func(f func(tx *Tx) error) {
		out = append(out, fmt.Sprintf("Update: %v", s.Update(t.Context(), withRecord(f))))
	}
	first, second := docJSON(content.RefEntry, entryID), append(docJSON(content.RefEntry, entryID), '\n')
	term, otherTerm := docJSON(content.RefTerm, termID), append(docJSON(content.RefTerm, termID), ' ')
	revs := roundTripRevisions
	// A document of every kind, the page before the entry, and a revision.
	run(func(tx *Tx) error {
		rec("Put")(tx.Put(content.RefEntry, pageID, docJSON(content.RefEntry, pageID), userID))
		for _, d := range testDocs {
			rec("Put")(tx.Put(d.kind, d.id, docJSON(d.kind, d.id), userID))
		}
		rec("AddRevision")(tx.AddRevision(entryID, revs[0], revJSON("First"), userID))
		return nil
	})
	// The same data again, which saves nothing, then other data.
	run(func(tx *Tx) error {
		rec("Put")(tx.Put(content.RefEntry, entryID, first, otherUser))
		rec("Put")(tx.Put(content.RefEntry, entryID, second, otherUser))
		rec("Put")(tx.Put(content.RefTerm, termID, otherTerm, userID))
		rec("AddRevision")(tx.AddRevision(entryID, revs[1], revJSON("Second"), otherUser))
		return nil
	})
	// Rolled back: the next Update gets the same seqs.
	run(func(tx *Tx) error {
		rec("Put")(tx.Put(content.RefEntry, entryID, first, userID))
		rec("Delete")(tx.Delete(content.RefTerm, termID, userID))
		rec("AddRevision")(tx.AddRevision(entryID, revs[2], revJSON("Third"), userID))
		return errors.New("test")
	})
	run(func(tx *Tx) error {
		rec("Delete")(tx.Delete(content.RefTerm, termID, userID))
		rec("Delete")(tx.Delete(content.RefTerm, termID, userID))
		rec("AddRevision")(tx.AddRevision(entryID, revs[2], revJSON("Third"), userID))
		rec("AddRevision")(tx.AddRevision(pageID, revs[2], revJSON("Third"), userID))
		rec("Put")(tx.Put(content.RefTerm, termID, term, userID))
		return nil
	})
	// A deleted entry, which keeps its revisions, then the entry again.
	run(func(tx *Tx) error {
		rec("Delete")(tx.Delete(content.RefEntry, entryID, userID))
		rec("AddRevision")(tx.AddRevision(entryID, revs[3], revJSON("Fourth"), userID))
		rec("Put")(tx.Put(content.RefEntry, entryID, second, userID))
		return nil
	})
	return out
}

// readAll returns what a View of s reads of the documents and revisions of roundTrip, a line each.
func readAll(t *testing.T, s *Store) []string {
	t.Helper()
	type key struct {
		kind content.RefKind
		id   string
	}
	keys := []key{{content.RefEntry, pageID}}
	for _, d := range testDocs {
		keys = append(keys, key{d.kind, d.id})
	}
	var out []string
	rec := recorder(&out)
	view(t, s, func(tx *Tx) error {
		for _, k := range keys {
			rec("Document")(tx.Document(k.kind, k.id))
			versions, err := tx.History(k.kind, k.id)
			rec("History")(versions, err)
			for _, v := range versions {
				if v.Hash != "" {
					rec("Object")(tx.Object(v.Hash))
				}
			}
			rec("Documents")(tx.Documents(k.kind))
		}
		for _, id := range roundTripRevisions {
			rec("Revision")(tx.Revision(id))
		}
		for _, entry := range []string{entryID, pageID} {
			rec("Revisions")(tx.Revisions(entry))
		}
		rec("Object")(tx.Object("sha256:" + strings.Repeat("0", 64)))
		return nil
	})
	return out
}

// afterReopen runs an Update on s, whose seqs go on from those of roundTrip, and returns what it returns.
func afterReopen(t *testing.T, s *Store) []string {
	t.Helper()
	s.now = func() time.Time { return testTime.Add(time.Hour) }
	var out []string
	rec := recorder(&out)
	update(t, s, func(tx *Tx) error {
		rec("Put")(tx.Put(content.RefEntry, pageID, append(docJSON(content.RefEntry, pageID), '\n'), otherUser))
		rec("AddRevision")(tx.AddRevision(pageID, "rev_01JE0000000000000000000004", revJSON("Page"), otherUser))
		return nil
	})
	return out
}

// compareLines checks that got, the lines of the log backend, are want, those of the model.
func compareLines(t *testing.T, what string, got, want []string) {
	t.Helper()
	for i := range max(len(got), len(want)) {
		var g, w string
		if i < len(got) {
			g = got[i]
		}
		if i < len(want) {
			w = want[i]
		}
		if g != w {
			t.Errorf("%s: line %d is %q, want %q as in the model", what, i+1, g, w)
			return
		}
	}
}

// TestLogRoundTrip runs the same Updates on the model (model_test.go) and on the log backend, in each placement, and
// checks that both return and read the same, also after the log store is closed and opened again.
func TestLogRoundTrip(t *testing.T) {
	ref := newModelStore()
	t.Cleanup(func() { _ = ref.Close() })
	want, wantRead := roundTrip(t, ref), readAll(t, ref)
	wantNext := afterReopen(t, ref)
	forBackends(t, allBackends, func(t *testing.T, tb testBackend) {
		s, dir := newStore(t, tb)
		compareLines(t, "the Updates", roundTrip(t, s), want)
		compareLines(t, "the reads", readAll(t, s), wantRead)
		if err := s.Close(); err != nil {
			t.Fatalf("Close() = %v", err)
		}
		s = reopenLog(t, dir, *tb.log)
		compareLines(t, "the reads after open()", readAll(t, s), wantRead)
		compareLines(t, "the Update after open()", afterReopen(t, s), wantNext)
	})
}

// rawTable returns the keys and values of table in the engine of s.
func rawTable(t *testing.T, s *Store, table uint32) [][2]string {
	t.Helper()
	var kv [][2]string
	if err := logDB(t, s).View(t.Context(), func(tx *logdb.Tx) error {
		tx.Scan(table, nil, func(key, value []byte) bool {
			kv = append(kv, [2]string{string(key), string(value)})
			return true
		})
		return nil
	}); err != nil {
		t.Fatalf("View() of the engine = %v", err)
	}
	return kv
}

// TestLogTables checks the keys and values of the tables of the log backend against its schema.
func TestLogTables(t *testing.T) {
	s, _ := newLogStore(t, logdb.Options{})
	// An entry that publishes its revision, which refers to a medium, a term that has a parent, an operation, an
	// account and a session.
	data := []byte(`{"schemaVersion": 1, "id": "` + entryID + `", "number": 3, "status": "published", ` +
		`"publishedRevision": "` + revisionID + `"}`)
	rev := []byte(`{"schemaVersion": 1, "title": "About", "slug": "about", "featuredImage": "` + mediaID + `"}`)
	parent := "trm_01JE0000000000000000000000"
	term := []byte(`{"schemaVersion": 1, "id": "` + termID + `", "parent": "` + parent + `"}`)
	session := sessionKeyOf("a")
	update(t, s, func(tx *Tx) error {
		if _, err := tx.Put(content.RefEntry, entryID, data, userID); err != nil {
			return err
		}
		if _, err := tx.AddRevision(entryID, revisionID, rev, userID); err != nil {
			return err
		}
		if _, err := tx.Put(content.RefTerm, termID, term, userID); err != nil {
			return err
		}
		if err := tx.PutOperation("op_1", []byte("done")); err != nil {
			return err
		}
		if err := tx.PutAccount(userID, []byte("row")); err != nil {
			return err
		}
		return tx.PutSession(session, []byte("session"))
	})
	// The head of the activity log: the records store.create and the store.write of each Update that has no record.
	activityHead := func() string {
		h, ok := headOf(t, s, audit.ActivityLog)
		if !ok {
			t.Fatal("the activity log has no head")
		}
		return string(headValue(h))
	}
	// The line of that head, which the daemon writes out: the name of the log, the number and the hash.
	activityLine := func() string {
		h, _ := headOf(t, s, audit.ActivityLog)
		return fmt.Sprintf("audit head activity %d sha256:%x", h.N, h.Hash)
	}
	// Fields of fewer than 128 bytes: their lengths are a byte.
	field := func(b string) string { return string([]byte{byte(len(b))}) + b }
	hash := func(b []byte) string {
		sum := sha256.Sum256(b)
		return string(sum[:])
	}
	seq := func(n uint64) string { return string(binary.BigEndian.AppendUint64(nil, n)) }
	tail := field("2026-11-03T08:00:00.120000000Z") + field(userID) // saved_at and the user
	entryVersion := "\x01" + field(hash(data)) + tail
	termVersion := "\x02" + field(hash(term)) + tail
	summary := `{"entry":{"schemaVersion":1,"id":"` + entryID + `","number":3,"status":"published",` +
		`"publishedRevision":"` + revisionID + `"},"published":{"schemaVersion":1,"slug":"about"},` +
		`"latest":"` + revisionID + `","refs":{"latest":["` + mediaID + `"],"published":["` + mediaID + `"],` +
		`"publishes":["` + revisionID + `"]}}`
	termSummary := `{"term":{"schemaVersion":1,"id":"` + termID + `","parent":"` + parent + `"},` +
		`"refs":{"document":["` + parent + `"]}}`
	want := map[uint32][][2]string{
		tableMeta: {{"activityLog", activityHead()}, {"numbers", "\x03"}, {"revisions", "\x01"}, {"schema", "\x0b"},
			{"versions", "\x02"}},
		tableDocuments: {
			{"entry\x00" + entryID, entryVersion},
			{"term\x00" + termID, termVersion},
		},
		tableHistory: {
			{"entry\x00" + entryID + "\x00" + seq(1), entryVersion},
			{"term\x00" + termID + "\x00" + seq(2), termVersion},
		},
		tableRevisions:      {{revisionID, "\x01" + field(entryID) + hash(rev) + tail}},
		tableEntryRevisions: {{entryID + "\x00" + seq(1), revisionID}},
		tableSummaries: {
			{"entry\x00" + entryID, summary},
			{"term\x00" + termID, termSummary},
		},
		tableReferences: {
			{mediaID + "\x00entry\x00" + entryID + "\x00latest", ""},
			{mediaID + "\x00entry\x00" + entryID + "\x00published", ""},
			{revisionID + "\x00entry\x00" + entryID + "\x00publishes", ""},
			{parent + "\x00term\x00" + termID + "\x00document", ""},
		},
		tableOperations: {{"op_1", "done"}},
		tableAccounts:   {{userID, "row"}},
		tableSessions:   {{session, "session"}},
		tableHeads:      {{"activity", activityLine()}},
	}
	check := func(when string) {
		t.Helper()
		for table := range uint32(13) {
			if got := rawTable(t, s, table); !slices.Equal(got, want[table]) {
				t.Errorf("table %d %s = %q, want %q", table, when, got, want[table])
			}
		}
	}
	check("after the Puts")

	update(t, s, func(tx *Tx) error {
		_, err := tx.Delete(content.RefEntry, entryID, userID)
		return err
	})
	want[tableMeta][0][1], want[tableMeta][4][1] = activityHead(), "\x03"
	want[tableHeads][0][1] = activityLine()
	want[tableDocuments] = want[tableDocuments][1:]
	deletion := [2]string{"entry\x00" + entryID + "\x00" + seq(3), "\x03\x00" + tail}
	want[tableHistory] = append([][2]string{want[tableHistory][0], deletion}, want[tableHistory][1:]...)
	want[tableSummaries] = want[tableSummaries][1:]
	want[tableReferences] = want[tableReferences][3:]
	check("after the Delete")
}

// TestLogTablesScheduled checks the rows of summaries and references for an entry that schedules its last revision,
// which refers to a medium.
func TestLogTablesScheduled(t *testing.T) {
	s, _ := newLogStore(t, logdb.Options{})
	data := []byte(`{"schemaVersion": 1, "id": "` + entryID + `", "number": 3, "status": "scheduled", ` +
		`"scheduledRevision": "` + revisionID + `", "scheduledAt": "2026-11-10T09:00:00+09:00"}`)
	rev := []byte(`{"schemaVersion": 1, "title": "About", "slug": "about", "featuredImage": "` + mediaID + `"}`)
	update(t, s, func(tx *Tx) error {
		if _, err := tx.Put(content.RefEntry, entryID, data, userID); err != nil {
			return err
		}
		_, err := tx.AddRevision(entryID, revisionID, rev, userID)
		return err
	})
	summary := `{"entry":{"schemaVersion":1,"id":"` + entryID + `","number":3,"status":"scheduled",` +
		`"scheduledRevision":"` + revisionID + `","scheduledAt":"2026-11-10T09:00:00+09:00"},` +
		`"latest":"` + revisionID + `","refs":{"latest":["` + mediaID + `"],"publishes":["` + revisionID + `"],` +
		`"scheduled":["` + mediaID + `"]}}`
	wantSummaries := [][2]string{{"entry\x00" + entryID, summary}}
	wantReferences := [][2]string{
		{mediaID + "\x00entry\x00" + entryID + "\x00latest", ""},
		{mediaID + "\x00entry\x00" + entryID + "\x00scheduled", ""},
		{revisionID + "\x00entry\x00" + entryID + "\x00publishes", ""},
	}
	if got := rawTable(t, s, tableSummaries); !slices.Equal(got, wantSummaries) {
		t.Errorf("summaries = %q, want %q", got, wantSummaries)
	}
	if got := rawTable(t, s, tableReferences); !slices.Equal(got, wantReferences) {
		t.Errorf("references = %q, want %q", got, wantReferences)
	}
	checkConsistent(t, s)
}

// TestLogDamage checks the errors of the reads of values that the log backend cannot read, or that name what the store
// does not have: none of them is an error of something that does not exist.
func TestLogDamage(t *testing.T) {
	data, rev := docJSON(content.RefEntry, entryID), revJSON("About")
	sumData, sumRev, other := sha256.Sum256(data), sha256.Sum256(rev), sha256.Sum256([]byte("other"))
	at := testTime.UTC().Format(savedAtLayout)
	version := func(seq uint64, sum []byte, savedAt string) []byte {
		b := appendField(binary.AppendUvarint(nil, seq), sum)
		return appendField(appendField(b, []byte(savedAt)), []byte(userID))
	}
	parseErr := func(s string) string {
		_, err := parseSavedAt(s)
		return err.Error()
	}
	current := string(docKey(content.RefEntry, entryID))
	document := fmt.Sprintf("documents %q: ", current)
	revision := fmt.Sprintf("revisions %q: ", revisionID)
	newRevision := "rev_01JE0000000000000000000009"
	ops := map[string]func(tx *Tx) error{
		"Document":  func(tx *Tx) error { _, err := tx.Document(content.RefEntry, entryID); return err },
		"Documents": func(tx *Tx) error { _, err := tx.Documents(content.RefEntry); return err },
		"History":   func(tx *Tx) error { _, err := tx.History(content.RefEntry, entryID); return err },
		"Delete":    func(tx *Tx) error { _, err := tx.Delete(content.RefEntry, entryID, userID); return err },
		"Put": func(tx *Tx) error {
			_, err := tx.Put(content.RefEntry, pageID, docJSON(content.RefEntry, pageID), userID)
			return err
		},
		"AddRevision": func(tx *Tx) error {
			_, err := tx.AddRevision(entryID, newRevision, revJSON("New"), userID)
			return err
		},
		"Revision":  func(tx *Tx) error { _, err := tx.Revision(revisionID); return err },
		"Revisions": func(tx *Tx) error { _, err := tx.Revisions(entryID); return err },
	}
	readCurrent := func(want string) map[string]string {
		return map[string]string{"Document": want, "Documents": want, "Delete": want, "AddRevision": want}
	}
	noUser := version(1, sumData[:], at)
	noUser = noUser[:len(noUser)-len(userID)]
	for _, tt := range []struct {
		name  string
		table uint32
		key   string
		value []byte
		want  map[string]string // the errors of ops; the others succeed
	}{
		{"truncated counter of versions", tableMeta, metaVersions, []byte{0x80},
			map[string]string{"Delete": `meta "versions": invalid value`, "Put": `meta "versions": invalid value`}},
		{"counter of versions with a byte after it", tableMeta, metaVersions, []byte{1, 0},
			map[string]string{"Delete": `meta "versions": invalid value`, "Put": `meta "versions": invalid value`}},
		{"largest counter of versions", tableMeta, metaVersions, binary.AppendUvarint(nil, math.MaxInt64),
			map[string]string{"Delete": `meta "versions": invalid value`, "Put": `meta "versions": invalid value`}},
		{"truncated counter of revisions", tableMeta, metaRevisions, []byte{0x80},
			map[string]string{"AddRevision": `meta "revisions": invalid value`}},
		{"truncated version", tableDocuments, current, []byte{1}, readCurrent(document + "invalid value")},
		{"version with a byte after it", tableDocuments, current, append(version(1, sumData[:], at), 0),
			readCurrent(document + "invalid value")},
		{"version with a short hash", tableDocuments, current, version(1, sumData[:31], at),
			readCurrent(document + "invalid value")},
		{"version that ends after the length of the user", tableDocuments, current, noUser,
			readCurrent(document + "invalid value")},
		{"version with a seq larger than an int64", tableDocuments, current, version(1<<63, sumData[:], at),
			readCurrent(document + "invalid value")},
		{"deletion as the current version", tableDocuments, current, version(1, nil, at),
			readCurrent(document + "invalid value")},
		{"version with an invalid saved_at", tableDocuments, current, version(1, sumData[:], "x"),
			readCurrent("version 1: " + parseErr("x"))},
		{"version of an object that the store does not have", tableDocuments, current, version(1, other[:], at),
			map[string]string{
				"Document":  document + "the object " + hashText(other[:]) + " is missing",
				"Documents": document + "the object " + hashText(other[:]) + " is missing",
			}},
		{"truncated version in the history", tableHistory, string(historyKey(content.RefEntry, entryID, 1)), []byte{1},
			map[string]string{
				"History": fmt.Sprintf("history %q: invalid value", historyKey(content.RefEntry, entryID, 1)),
			}},
		{"truncated revision", tableRevisions, revisionID, []byte{1},
			map[string]string{"Revision": revision + "invalid value", "Revisions": revision + "invalid value"}},
		{"revision with a byte after it", tableRevisions, revisionID,
			append(appendRevision(1, entryID, sumRev, at, userID), 0),
			map[string]string{"Revision": revision + "invalid value", "Revisions": revision + "invalid value"}},
		{"revision with an invalid saved_at", tableRevisions, revisionID,
			appendRevision(1, entryID, sumRev, "x", userID),
			map[string]string{
				"Revision":  "revision " + revisionID + ": " + parseErr("x"),
				"Revisions": "revision " + revisionID + ": " + parseErr("x"),
			}},
		{"revision of an object that the store does not have", tableRevisions, revisionID,
			appendRevision(1, entryID, other, at, userID),
			map[string]string{"Revision": revision + "the object " + hashText(other[:]) + " is missing"}},
		{"revision of the entry that is missing", tableEntryRevisions, string(entryKey(entryID, 2)),
			[]byte(newRevision),
			map[string]string{
				"Revisions": fmt.Sprintf("entryRevisions %q: the revision %s is missing", entryKey(entryID, 2),
					newRevision),
			}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := newLogStore(t, logdb.Options{})
			putWithRevision(t, s)
			rawUpdate(t, s, func(tx *logdb.Tx) error { return tx.Put(tt.table, []byte(tt.key), tt.value) })
			errRollback := errors.New("rollback")
			for _, name := range slices.Sorted(maps.Keys(ops)) {
				var err error
				if uerr := s.Update(t.Context(), func(tx *Tx) error {
					err = ops[name](tx)
					return errRollback
				}); !errors.Is(uerr, errRollback) {
					t.Fatalf("Update() = %v", uerr)
				}
				want, fails := tt.want[name]
				switch {
				case !fails && err != nil:
					t.Errorf("%s() = %v, want no error", name, err)
				case fails && (err == nil || err.Error() != want):
					t.Errorf("%s() = %v, want an error %q", name, err, want)
				case strings.Contains(want, "parsing time") && !errors.As(err, new(*time.ParseError)):
					t.Errorf("%s() = %v, want an error that wraps a *time.ParseError", name, err)
				case errors.Is(err, fs.ErrNotExist):
					t.Errorf("%s() = %v, which wraps fs.ErrNotExist", name, err)
				}
			}
		})
	}

	t.Run("missing file of an object", func(t *testing.T) {
		s, dir := newLogStore(t, logdb.Options{Placement: logdb.Files})
		putWithRevision(t, s)
		digits := fmt.Sprintf("%x", sumData)
		file := filepath.Join(dir, "logdb", "objects", digits[:2], digits)
		remove(t, file)
		view(t, s, func(tx *Tx) error {
			for name, err := range map[string]error{
				"Document":  ops["Document"](tx),
				"Documents": ops["Documents"](tx),
				"Object":    func() error { _, err := tx.Object(sum(data)); return err }(),
			} {
				want := file + ": missing file"
				if err == nil || err.Error() != want || errors.Is(err, fs.ErrNotExist) {
					t.Errorf("%s() = %v, want an error %q that does not wrap fs.ErrNotExist", name, err, want)
				}
			}
			for _, name := range []string{"History", "Revision", "Revisions"} {
				if err := ops[name](tx); err != nil {
					t.Errorf("%s() = %v", name, err)
				}
			}
			return nil
		})
	})

	t.Run("errors of Documents in the order of the IDs", func(t *testing.T) {
		s, dir := newLogStore(t, logdb.Options{Placement: logdb.Files})
		putWithRevision(t, s)
		put(t, s, content.RefEntry, pageID, docJSON(content.RefEntry, pageID), userID, Version{Seq: 2,
			Kind: content.RefEntry, ID: pageID, Hash: sum(docJSON(content.RefEntry, pageID)), SavedAt: testTime.UTC(),
			SavedBy: userID})
		// The data of the entry, before the page, has another hash; the version of the page does not decode.
		digits := fmt.Sprintf("%x", sumData)
		file := filepath.Join(dir, "logdb", "objects", digits[:2], digits)
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		b[16] ^= 1 // the first byte after the header
		if err := os.WriteFile(file, b, 0o600); err != nil {
			t.Fatal(err)
		}
		rawUpdate(t, s, func(tx *logdb.Tx) error {
			return tx.Put(tableDocuments, docKey(content.RefEntry, pageID), []byte{1})
		})
		view(t, s, func(tx *Tx) error {
			want := "object " + sum(data) + ": the data has the hash " + sum(append([]byte{data[0] ^ 1}, data[1:]...))
			if docs, err := tx.Documents(content.RefEntry); docs != nil || err == nil || err.Error() != want {
				t.Errorf("Documents() = %+v, %v; want an error %q", docs, err, want)
			}
			return nil
		})
	})

	t.Run("the backend", func(t *testing.T) {
		s, _ := newLogStore(t, logdb.Options{})
		if err := s.b.update(t.Context(), func(b backendTx) error {
			want := "object " + sum(rev) + ": the data has the hash " + sum(data)
			if err := b.addObject(sum(rev), data); err == nil || err.Error() != want {
				t.Errorf("addObject() of other data = %v, want an error %q", err, want)
			}
			if err := b.addObject("sha256:x", data); err == nil {
				t.Error("addObject() with an invalid hash = nil, want an error")
			}
			key := historyKey(content.RefEntry, entryID, 1)
			want = fmt.Sprintf("history %q: missing", key)
			if err := b.setCurrent(content.RefEntry, entryID, 1); err == nil || err.Error() != want {
				t.Errorf("setCurrent() of a missing version = %v, want an error %q", err, want)
			}

			// The shared code takes no ID that begins with another, but the keys must not mix them up.
			if err := b.addObject(sum(data), data); err != nil {
				return err
			}
			if err := b.addEvent([]byte("event")); err != nil { // the daemon commits only with an event
				return err
			}
			for _, id := range []string{"a", "ab"} {
				seq, err := b.addVersion(content.RefEntry, id, sum(data), at, userID)
				if err != nil {
					return err
				}
				if err := b.setCurrent(content.RefEntry, id, seq); err != nil {
					return err
				}
				if _, err := b.addRevision("rev_"+id, id, sum(data), at, userID); err != nil {
					return err
				}
			}
			h, herr := b.history(content.RefEntry, "a")
			revs, rerr := b.revisions("a")
			docs, derr := b.documents(content.RefEntry)
			if len(h) != 1 || len(revs) != 1 || len(docs) != 2 || docs[0].ID != "a" || docs[1].ID != "ab" {
				t.Errorf("the versions of a = %+v, %v; its revisions %+v, %v; the documents %+v, %v; want those of a, "+
					"and a and ab", h, herr, revs, rerr, docs, derr)
			}
			return nil
		}); err != nil {
			t.Fatalf("update() = %v", err)
		}
	})
}

// modes returns the modes of the files and directories in dir, by their paths in dir.
func modes(t *testing.T, dir string) map[string]fs.FileMode {
	t.Helper()
	m := map[string]fs.FileMode{}
	if err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		m[filepath.ToSlash(rel)] = info.Mode()
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return m
}

// snapshot returns the mode, and the data of a regular file, of each file and directory in dir, by its path in dir.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	m := map[string]string{}
	for name, mode := range modes(t, dir) {
		m[name] = mode.String()
		if mode.IsRegular() {
			data, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			m[name] += " " + string(data)
		}
	}
	return m
}

// dataDirWithoutLog returns a new data directory that has files/ and no logdb/.
func dataDirWithoutLog(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	mkdir(t, dir)
	mkdir(t, filepath.Join(dir, "files"))
	return dir
}

// TestTablesAreThoseOfDbwire checks that the numbers and names that the daemon acts on are the store's.
func TestTablesAreThoseOfDbwire(t *testing.T) {
	if tableMeta != dbschema.TableMeta || tableHistory != dbschema.TableHistory || tableRevisions != dbschema.TableRevisions ||
		tableEntryRevisions != dbschema.TableEntryRevisions || tableHeads != dbschema.TableHeads {
		t.Errorf("the tables meta, history, revisions, entryRevisions and heads are %d, %d, %d, %d and %d; dbschema has "+
			"%d, %d, %d, %d and %d", tableMeta, tableHistory, tableRevisions, tableEntryRevisions, tableHeads,
			dbschema.TableMeta, dbschema.TableHistory, dbschema.TableRevisions, dbschema.TableEntryRevisions, dbschema.TableHeads)
	}
	if tableHeads != 11 {
		t.Errorf("the table heads is %d, want 11", tableHeads)
	}
	if metaSchema != dbschema.MetaSchema || logSchemaVersion != dbschema.TableVersion {
		t.Errorf("the schema is %q at %d, dbschema has %q at %d", metaSchema, logSchemaVersion, dbschema.MetaSchema,
			dbschema.TableVersion)
	}
	if tableNames[tableHeads] != "heads" {
		t.Errorf("the name of the table heads is %q", tableNames[tableHeads])
	}
	for _, log := range auditLogs {
		line := audit.Head{Log: log, N: 1<<64 - 1}.String()
		if !dbschema.ValidHeadRow([]byte(log), []byte(line)) {
			t.Errorf("the row of the head of the log %q is not one that the daemon accepts", log)
		}
	}
}

// TestLogSchemaVersion checks that open and openLogReader refuse a store without the schema of the log backend, or of
// another one, and change nothing: the daemon refuses to open the engine of such a store, and a store that connects to a
// daemon that is running, whose schema row changes behind its back, refuses it too, with the name of the daemon. The
// schema is 11, whose rows of meta and heads TestLogTables checks, and whose upgrade of the older ones TestIndexUpgrade
// checks.
func TestLogSchemaVersion(t *testing.T) {
	if logSchemaVersion != 11 {
		t.Fatalf("logSchemaVersion = %d, want 11: change the tests of the schema with it", logSchemaVersion)
	}
	for _, tt := range []struct {
		name  string
		value []byte // of "schema" in meta; nil: none
		want  string // after "<dir>/logdb: "
	}{
		{"newer", []byte{12}, "the store schema is of version 12, newer than this program knows (11)"},
		{"much newer", binary.AppendUvarint(nil, 300),
			"the store schema is of version 300, newer than this program knows (11)"},
		{"missing", nil, "not a store of whiteroom (no schema version)"},
		{"zero", []byte{0}, `meta "schema": invalid value`},
		{"empty", []byte{}, `meta "schema": invalid value`},
		{"truncated", []byte{0x81}, `meta "schema": invalid value`},
		{"with a byte after it", []byte{1, 0}, `meta "schema": invalid value`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, dir := newLogStore(t, logdb.Options{})
			putWithRevision(t, s)
			rawUpdate(t, s, func(tx *logdb.Tx) error {
				if tt.value == nil {
					return tx.Delete(tableMeta, []byte(metaSchema))
				}
				return tx.Put(tableMeta, []byte(metaSchema), tt.value)
			})
			// The daemon of the data directory goes on while another store has it: the stores that connect to it check the
			// schema themselves.
			h, keep, err := acquire(dir, logOpts(logdb.Options{}))
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatalf("Close() = %v", err)
			}
			seq := engineSeq(t, h)
			for name, open := range map[string]func(string, options) (*Store, error){
				"open": open, "openLogReader": openLogReader,
			} {
				c, err := open(dir, logOpts(logdb.Options{}))
				if err == nil {
					_ = c.Close()
				}
				if want := dir + ": " + tt.want; err == nil || err.Error() != want {
					t.Errorf("%s() beside a daemon that runs = %v, want %q", name, err, want)
				}
				if tt.name == "missing" && !errors.Is(err, ErrNoStore) {
					t.Errorf("%s() beside a daemon that runs = %v, want an error that wraps ErrNoStore", name, err)
				}
			}
			if got := engineSeq(t, h); got != seq {
				t.Errorf("the last commit of the daemon is %d after the refusals, want %d", got, seq)
			}
			if err := keep.Close(); err != nil {
				t.Fatalf("Close() = %v", err)
			}
			before := snapshot(t, dir)
			for name, open := range map[string]func(string, options) (*Store, error){
				"open": open, "openLogReader": openLogReader,
			} {
				s, err := open(dir, logOpts(logdb.Options{}))
				if err == nil {
					_ = s.Close()
				}
				if want := filepath.Join(dir, "logdb") + ": " + tt.want; err == nil || err.Error() != want {
					t.Errorf("%s() = %v, want %q", name, err, want)
				}
			}
			if after := snapshot(t, dir); !maps.Equal(after, before) {
				t.Errorf("open() has changed the files of the store")
			}

			// The engine opens at once: the refusals have released their locks.
			fsys, err := vfs.OpenRoot(filepath.Join(dir, "logdb"))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = fsys.Close() }()
			d, err := logdb.Open(fsys, logdb.Options{WriterWait: time.Millisecond})
			if err != nil {
				t.Fatalf("Open() of the engine = %v", err)
			}
			err = d.Update(t.Context(), func(tx *logdb.Tx) error {
				return tx.Put(tableMeta, []byte(metaSchema), []byte{logSchemaVersion})
			})
			if err := errors.Join(err, d.Close()); err != nil {
				t.Fatalf("the schema again = %v", err)
			}
			data := docJSON(content.RefEntry, entryID)
			v := Version{Seq: 1, Kind: content.RefEntry, ID: entryID, Hash: sum(data), SavedAt: testTime.UTC(),
				SavedBy: userID}
			checkDocument(t, reopenLog(t, dir, logdb.Options{}), Document{v, data}, []Version{v})
		})
	}
}

// TestUpgradeFromSchema7 to TestUpgradeFromSchema10 check that a store of the table schema 7, which has no table chains
// and none of the events of a deletion, of the schema 8, which has no hole, of the schema 9, which has no accepted gap, or
// of the schema 10, which has no table lost, is read by a program of the schema 11 as it is: a reader of it, which no
// writer has opened, finds no problem in it, and VerifyAudit finds none either, with the heads of the store and without;
// and that its writer makes it the schema 11 in one commit, with the record store.upgrade (from 7, 8, 9 or 10 to 11) and
// the line of the head that the record changes, and moves no row of a table.
func TestUpgradeFromSchema7(t *testing.T) { checkUpgradeFromSchema(t, 7) }

func TestUpgradeFromSchema8(t *testing.T) { checkUpgradeFromSchema(t, 8) }

func TestUpgradeFromSchema9(t *testing.T) { checkUpgradeFromSchema(t, 9) }

func TestUpgradeFromSchema10(t *testing.T) { checkUpgradeFromSchema(t, 10) }

func checkUpgradeFromSchema(t *testing.T, from byte) {
	s, dir := newLogStore(t, logdb.Options{})
	putWithRevision(t, s)
	update(t, s, func(tx *Tx) error { return tx.Record(loginRecord(audit.Login, "a")) })
	heads, err := s.AuditHeads(t.Context())
	if err != nil || len(heads) != 2 {
		t.Fatalf("AuditHeads() = %v, %v", heads, err)
	}
	rawUpdate(t, s, func(tx *logdb.Tx) error { return tx.Put(tableMeta, []byte(metaSchema), []byte{from}) })
	if err := s.Close(); err != nil {
		t.Fatalf("Close() = %v", err)
	}

	tables := func(t *testing.T, s *Store) map[uint32][][2]string {
		t.Helper()
		got := map[uint32][][2]string{}
		for table := tableMeta; table <= tableLost; table++ {
			got[table] = rawTable(t, s, table)
		}
		return got
	}
	r, err := openLogReader(dir, logOpts(logdb.Options{}))
	if err != nil {
		t.Fatalf("openLogReader() of a store of the schema %d = %v", from, err)
	}
	before := tables(t, r)
	if rows := before[tableChains]; len(rows) != 0 {
		t.Errorf("the table chains of a store of the schema %d has %q", from, rows)
	}
	if rows := before[tableLost]; len(rows) != 0 {
		t.Errorf("the table lost of a store of the schema %d has %q", from, rows)
	}
	for _, anchors := range [][]audit.Head{nil, heads} {
		var notes []string
		if err := r.VerifyAuditNotes(t.Context(), anchors, func(text string) { notes = append(notes, text) }); err != nil || len(notes) != 0 {
			t.Errorf("VerifyAuditNotes(%d anchors) of a reader of a store of the schema %d = %v with the notes %q", len(anchors), from, err, notes)
		}
	}
	checkNoProblem(t, r)
	eventsBefore := len(allRecords(t, r))
	if err := r.Close(); err != nil {
		t.Fatalf("Close() of the reader = %v", err)
	}

	w := reopenLog(t, dir, logdb.Options{})
	after := tables(t, w)
	// The rows that change are the schema, the head of the activity log, which the record changes, and its line.
	keep := func(rows [][2]string, key string) [][2]string {
		return slices.DeleteFunc(slices.Clone(rows), func(row [2]string) bool { return row[0] == key })
	}
	for table := tableMeta; table <= tableLost; table++ {
		got, want := after[table], before[table]
		switch table {
		case tableMeta:
			got, want = keep(keep(got, metaSchema), metaActivityLog), keep(keep(want, metaSchema), metaActivityLog)
		case tableHeads:
			got, want = keep(got, string(audit.ActivityLog)), keep(want, string(audit.ActivityLog))
		}
		if !slices.Equal(got, want) {
			t.Errorf("the table %d after the upgrade = %q, want %q", table, got, want)
		}
	}
	if i := slices.IndexFunc(after[tableMeta], func(row [2]string) bool { return row[0] == metaSchema }); i < 0 ||
		after[tableMeta][i][1] != "\x0b" {
		t.Errorf("the schema after the upgrade is not 11: %q", after[tableMeta])
	}
	rs := allRecords(t, w)
	if len(rs) != eventsBefore+1 {
		t.Fatalf("the records after the upgrade = %d, want %d", len(rs), eventsBefore+1)
	}
	if last := rs[len(rs)-1]; last.Action != audit.StoreUpgrade || last.Detail["from"] != strconv.Itoa(int(from)) || last.Detail["to"] != "11" {
		t.Errorf("the last record after the upgrade is %+v, want store.upgrade from %d to 11", last, from)
	}
	if err := w.VerifyAudit(t.Context(), heads); err != nil {
		t.Errorf("VerifyAudit() with the heads from before the upgrade = %v", err)
	}
	checkNoProblem(t, w)
}

// engineSeq returns the number of the last commit of the engine of the daemon h.
func engineSeq(t *testing.T, h *dbtest.Daemon) uint64 {
	t.Helper()
	var seq uint64
	if err := dbserver.EngineOf(h.Server()).View(t.Context(), func(tx *logdb.Tx) error {
		seq = tx.Seq()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return seq
}

// checkNoDocument checks that s has no document of kind with id, and has never had one.
func checkNoDocument(t *testing.T, s *Store, kind content.RefKind, id string) {
	t.Helper()
	view(t, s, func(tx *Tx) error {
		if d, err := tx.Document(kind, id); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Document(%q) = %+v, %v; want an error that wraps fs.ErrNotExist", id, d.Version, err)
		}
		if h, err := tx.History(kind, id); h != nil || err != nil {
			t.Errorf("History(%q) = %+v, %v; want none", id, h, err)
		}
		return nil
	})
}

// eventRecord returns a record of the activity log that tells event in its detail, as a Record of the tests that need
// a record and none in particular.
func eventRecord(event string) audit.Record {
	r := audit.Record{Log: audit.ActivityLog, Actor: userID, Action: audit.StoreWrite}
	if event != "" {
		r.Detail = map[string]string{"event": event}
	}
	return r
}

// allRecords returns every record of s.
func allRecords(t *testing.T, s *Store) []audit.Record {
	t.Helper()
	var got []audit.Record
	if err := s.ReadAudit(t.Context(), audit.Filter{}, func(r audit.Record) bool {
		got = append(got, r)
		return true
	}); err != nil {
		t.Fatalf("ReadAudit() = %v", err)
	}
	return got
}

// recordLines returns a line for each of rs: its log, its number, its action and its event.
func recordLines(rs []audit.Record) []string {
	var lines []string
	for _, r := range rs {
		lines = append(lines, fmt.Sprintf("%s %d %s %s", r.Log, r.N, r.Action, r.Detail["event"]))
	}
	return lines
}

func TestLogEvents(t *testing.T) {
	s, dir := newLogStore(t, logdb.Options{})
	update(t, s, func(tx *Tx) error {
		if _, err := tx.Put(content.RefEntry, entryID, docJSON(content.RefEntry, entryID), userID); err != nil {
			return err
		}
		return tx.Record(eventRecord("put"))
	})
	want := []string{"activity 1 store.create ", "activity 2 store.write put"}
	if got := recordLines(allRecords(t, s)); !slices.Equal(got, want) {
		t.Errorf("the records = %q, want %q", got, want)
	}

	// An Update that fails leaves neither the record nor the document, and the next record has the next number.
	errTest := errors.New("test")
	putPage := func(tx *Tx) error {
		if err := tx.Record(eventRecord("lost")); err != nil {
			return err
		}
		_, err := tx.Put(content.RefEntry, pageID, docJSON(content.RefEntry, pageID), userID)
		return err
	}
	if err := s.Update(t.Context(), func(tx *Tx) error {
		return errors.Join(putPage(tx), errTest)
	}); !errors.Is(err, errTest) {
		t.Errorf("Update() = %v, want the error of f", err)
	}
	failAt(s, "logdb:update:written", errTest)
	if err := s.Update(t.Context(), putPage); !failedAtHook(err, errTest, "logdb:update:written") {
		t.Errorf("Update() that fails in the engine = %v, want the refusal of the daemon", err)
	}
	s.hook = nil
	checkNoDocument(t, s, content.RefEntry, pageID)
	var kept *Tx
	update(t, s, func(tx *Tx) error {
		kept = tx
		return errors.Join(tx.Record(eventRecord("a")), tx.Record(eventRecord("")))
	})
	want = append(want, "activity 3 store.write a", "activity 4 store.write ")
	if got := recordLines(allRecords(t, s)); !slices.Equal(got, want) {
		t.Errorf("the records = %q, want %q", got, want)
	}
	if err := kept.Record(eventRecord("late")); err == nil || err.Error() != "the transaction has ended" {
		t.Errorf("Record() after the Update = %v, want an error", err)
	}
	view(t, s, func(tx *Tx) error {
		if err := tx.Record(eventRecord("view")); err == nil || err.Error() != "read-only transaction" {
			t.Errorf("Record() in View() = %v, want an error", err)
		}
		return nil
	})

	n := 0
	stopAtFirst := func(audit.Record) bool { n++; return false }
	if err := s.ReadAudit(t.Context(), audit.Filter{}, stopAtFirst); err != nil || n != 1 {
		t.Errorf("ReadAudit() that stops = %v after %d records, want nil after 1", err, n)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	all := func(audit.Record) bool { return true }
	if err := s.ReadAudit(canceled, audit.Filter{}, all); !errors.Is(err, context.Canceled) {
		t.Errorf("ReadAudit() with a canceled context = %v, want context.Canceled", err)
	}

	if err := s.Close(); err != nil {
		t.Fatalf("Close() = %v", err)
	}
	s = reopenLog(t, dir, logdb.Options{})
	update(t, s, func(tx *Tx) error { return tx.Record(eventRecord("b")) })
	if got, want := recordLines(allRecords(t, s)), append(want, "activity 5 store.write b"); !slices.Equal(got, want) {
		t.Errorf("the records after open() = %q, want %q", got, want)
	}
}

// TestLogHooks checks the points of the engine at which the hook of a store of the log backend is called, and that an
// Update that fails at one of them before its commit point leaves nothing.
func TestLogHooks(t *testing.T) {
	data := docJSON(content.RefEntry, entryID)
	all := []string{"commit", "logdb:update:objects", "logdb:update:written", "logdb:update:synced",
		"logdb:update:published"}
	for i, point := range all {
		t.Run(point, func(t *testing.T) {
			s, _ := newLogStore(t, logdb.Options{Placement: logdb.Files})
			errHook := errors.New("hook")
			called := failAt(s, point, errHook)
			err := s.Update(t.Context(), withRecord(func(tx *Tx) error {
				_, err := tx.Put(content.RefEntry, entryID, data, userID)
				return err
			}))
			fails := i <= 2 // before the commit point, the Sync of the record
			want := all
			if fails {
				want = all[:i+1]
			}
			if got := called(); !slices.Equal(got, want) {
				t.Errorf("the hook has been called at %q, want %q", got, want)
			}
			s.hook = nil
			v := Version{Seq: 1, Kind: content.RefEntry, ID: entryID, Hash: sum(data), SavedAt: testTime.UTC(),
				SavedBy: userID}
			if !fails {
				if err != nil {
					t.Errorf("Update() = %v, want nil: the hook cannot fail after the commit point", err)
				}
				checkDocument(t, s, Document{v, data}, []Version{v})
				return
			}
			if !failedAtHook(err, errHook, point) {
				t.Errorf("Update() = %v, want the error of the hook, or the refusal of the daemon for a point of its engine", err)
			}
			checkMissing(t, s, content.RefEntry, entryID, "entries/"+entryID+".json", nil)
			put(t, s, content.RefEntry, entryID, data, userID, v)
		})
	}
}

// TestLogReader checks that a store of openLogReader sees the commits of the writer once they are durable, and that it
// writes nothing.
func TestLogReader(t *testing.T) {
	w, dir := newLogStore(t, logdb.Options{})
	putWithRevision(t, w)
	original := []byte("GIF89a")
	putOriginal(t, w, original)
	update(t, w, func(tx *Tx) error { return tx.Record(eventRecord("put")) })
	r, err := openLogReader(dir, options{})
	if err != nil {
		t.Fatalf("openLogReader() = %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	readAs := func(s *Store) []string {
		t.Helper()
		var out []string
		rec := recorder(&out)
		view(t, s, func(tx *Tx) error {
			for _, id := range []string{entryID, pageID} {
				rec("Document")(tx.Document(content.RefEntry, id))
				rec("History")(tx.History(content.RefEntry, id))
			}
			rec("Documents")(tx.Documents(content.RefEntry))
			rec("Revision")(tx.Revision(revisionID))
			rec("Revisions")(tx.Revisions(entryID))
			return nil
		})
		return out
	}
	compareLines(t, "the reads of the reader", readAs(r), readAs(w))
	wantRecords := []string{"activity 1 store.create ", "activity 2 store.write ", "activity 3 store.write put"}
	if got := recordLines(allRecords(t, r)); !slices.Equal(got, wantRecords) {
		t.Errorf("the records of the reader = %q, want %q", got, wantRecords)
	}
	if got, err := readOriginal(t, r, sum(original)); err != nil || !bytes.Equal(got, original) {
		t.Errorf("OpenOriginal() of the reader reads %q, %v; want %q", got, err, original)
	}

	// The record of the page is written but not synced: the reader does not see it until the Update has returned.
	reached, wait := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(wait) })
	t.Cleanup(release)
	w.hook = func(point string) error {
		if point == "logdb:update:written" {
			close(reached)
			<-wait
		}
		return nil
	}
	done := make(chan error, 1)
	go func() {
		done <- w.Update(context.Background(), withRecord(func(tx *Tx) error {
			_, err := tx.Put(content.RefEntry, pageID, docJSON(content.RefEntry, pageID), userID)
			return err
		}))
	}()
	select {
	case <-reached:
	case err := <-done:
		t.Fatalf("Update() = %v before the point of the hook", err)
	}
	checkNoDocument(t, r, content.RefEntry, pageID)
	release()
	if err := <-done; err != nil {
		t.Fatalf("Update() = %v", err)
	}
	w.hook = nil
	compareLines(t, "the reads of the reader after the Update", readAs(r), readAs(w))

	called := false
	if err := r.Update(t.Context(), func(*Tx) error {
		called = true
		return nil
	}); err == nil || err.Error() != "read-only transaction" || called {
		t.Errorf("Update() of the reader = %v (f called: %v), want an error", err, called)
	}
	files := names(t, filepath.Join(dir, "files"))
	if o, err := r.PutOriginal(t.Context(), bytes.NewReader([]byte("other"))); err == nil ||
		err.Error() != "the store is opened to read only" {
		t.Errorf("PutOriginal() of the reader = %+v, %v; want an error", o, err)
	}
	if got := names(t, filepath.Join(dir, "files")); !slices.Equal(got, files) {
		t.Errorf("files/ after PutOriginal() of the reader has %q, want %q", got, files)
	}

	// Without a writer, a reader reads to the end of the log.
	if err := errors.Join(r.Close(), w.Close()); err != nil {
		t.Fatalf("Close() = %v", err)
	}
	r, err = openLogReader(dir, logOpts(logdb.Options{}))
	if err != nil {
		t.Fatalf("openLogReader() without a writer = %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	w = reopenLog(t, dir, logdb.Options{})
	compareLines(t, "the reads of the reader without a writer", readAs(r), readAs(w))
}

// TestBackup checks that Backup copies a store, while its writer runs or not, to a data directory that open opens with
// the same documents, revisions, audit records and originals, and that it returns the heads of the audit logs of the
// copy.
func TestBackup(t *testing.T) {
	o := logdb.Options{Placement: logdb.Hybrid, Threshold: 50}
	s, dir := newLogStore(t, o)
	putWithRevision(t, s)
	originals := [][]byte{[]byte("GIF89a"), bytes.Repeat([]byte("original "), 1000)}
	for _, data := range originals {
		putOriginal(t, s, data)
	}
	update(t, s, func(tx *Tx) error {
		if _, err := tx.Put(content.RefTerm, termID, docJSON(content.RefTerm, termID), userID); err != nil {
			return err
		}
		return tx.Record(eventRecord("term"))
	})
	// A temporary file of PutOriginal that a crash has left.
	if err := os.WriteFile(filepath.Join(dir, "files", ".tmp-0123456789abcdef"), []byte("GIF"), 0o600); err != nil {
		t.Fatal(err)
	}
	read := func(s *Store) []string {
		t.Helper()
		lines := readAll(t, s)
		for _, r := range allRecords(t, s) {
			data, err := audit.Encode(r)
			if err != nil {
				t.Fatalf("Encode() = %v", err)
			}
			lines = append(lines, "record "+string(data))
		}
		return lines
	}
	check := func(t *testing.T, copied string, heads []audit.Head, want []string) *Store {
		t.Helper()
		c := reopenLog(t, copied, o)
		compareLines(t, "the reads of the copy", read(c), want)
		got, err := c.AuditHeads(t.Context())
		slices.SortFunc(got, func(a, b audit.Head) int { return cmp.Compare(a.Log, b.Log) })
		if want := slices.SortedFunc(slices.Values(heads), func(a, b audit.Head) int { return cmp.Compare(a.Log, b.Log) }); err != nil ||
			len(want) == 0 || !slices.Equal(got, want) {
			t.Errorf("AuditHeads() of the copy = %v, %v; want the heads that Backup returned, %v", got, err, want)
		}
		wantProblems(t, "the copy", findProblems(t, c))
		r, err := openLogReader(copied, logOpts(o))
		if err != nil {
			t.Fatalf("openLogReader() of the copy = %v", err)
		}
		t.Cleanup(func() { _ = r.Close() })
		wantProblems(t, "the copy for a reader", findProblems(t, r))
		for _, data := range originals {
			if got, err := readOriginal(t, c, sum(data)); err != nil || !bytes.Equal(got, data) {
				t.Errorf("the original of %d bytes in the copy reads %d bytes, %v", len(data), len(got), err)
			}
		}
		// The temporary file is not copied, and the next daemon of the data directory removes it.
		wantFiles := slices.DeleteFunc(names(t, filepath.Join(dir, "files")), func(name string) bool { return tempName.MatchString(name) })
		gotFiles := names(t, filepath.Join(copied, "files"))
		if !slices.Equal(gotFiles, wantFiles) {
			t.Errorf("files/ of the copy has %q, want %q", gotFiles, wantFiles)
		}
		for name, mode := range modes(t, copied) {
			if want := fs.FileMode(0o600); mode.IsDir() && mode != fs.ModeDir|0o700 || !mode.IsDir() && mode != want {
				t.Errorf("mode of %s in the copy = %v", name, mode)
			}
		}
		return c
	}

	copied := filepath.Join(t.TempDir(), "copy")
	heads, err := backup(t.Context(), dir, nil, copied, nil)
	if err != nil {
		t.Fatalf("Backup() while the writer runs = %v", err)
	}
	c := check(t, copied, heads, read(s))
	update(t, c, func(tx *Tx) error {
		v, err := tx.Put(content.RefEntry, pageID, docJSON(content.RefEntry, pageID), userID)
		if err == nil && v.Seq != 3 {
			t.Errorf("Put() in the copy = %+v, want the seq 3", v)
		}
		return err
	})

	update(t, s, func(tx *Tx) error {
		_, err := tx.Put(content.RefAuthor, authorID, docJSON(content.RefAuthor, authorID), userID)
		return err
	})
	want := read(s)
	if err := s.Close(); err != nil {
		t.Fatalf("Close() = %v", err)
	}
	copied = filepath.Join(t.TempDir(), "copy")
	heads, err = backup(t.Context(), dir, nil, copied, nil)
	if err != nil {
		t.Fatalf("Backup() without a writer = %v", err)
	}
	check(t, copied, heads, want)

	t.Run("errors", func(t *testing.T) {
		if _, err := backup(t.Context(), dir, nil, copied, nil); err == nil ||
			err.Error() != copied+": not empty; a new data directory needs a missing or empty directory" {
			t.Errorf("Backup() to a data directory = %v, want an error", err)
		}
		// The daemon's own data directory, which it tells, is refused before what is in it is looked at.
		inFiles := filepath.Join(dir, "files", "b")
		for _, c := range []struct{ dst, want string }{
			{dir, dir + ": DEST is the data directory of the daemon"},
			{inFiles, inFiles + ": DEST is in the data directory of the daemon"},
		} {
			if _, err := backup(t.Context(), dir, nil, c.dst, nil); err == nil || err.Error() != c.want {
				t.Errorf("Backup() to %s = %v, want %q", c.dst, err, c.want)
			}
		}
		if _, err := os.Lstat(inFiles); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s after the refusal: %v, want it missing", inFiles, err)
		}
		// Nor is prepare called, which makes DEST.
		_, d, err := acquire(dir, options{})
		if err != nil {
			t.Fatal(err)
		}
		prepared := false
		if _, err := Backup(t.Context(), d, inFiles, func() error { prepared = true; return nil }); err == nil || prepared {
			t.Errorf("Backup() to %s = %v, and prepare was called: %v, want neither", inFiles, err, prepared)
		}
		noLog := dataDirWithoutLog(t)
		if _, err := backup(t.Context(), noLog, nil, filepath.Join(t.TempDir(), "copy"), nil); err == nil ||
			err.Error() != noLog+"/logdb: missing directory" {
			t.Errorf("Backup() of a data directory without logdb/ = %v, want an error", err)
		}
		canceled, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := backup(canceled, dir, nil, filepath.Join(t.TempDir(), "copy"), nil); !errors.Is(err, context.Canceled) {
			t.Errorf("Backup() with a canceled context = %v, want context.Canceled", err)
		}
	})

	// A store of a table schema before 7 has no rows of the heads: nothing is copied, and not even the directory is made.
	t.Run("a store of the schema 6", func(t *testing.T) {
		old, oldDir := newLogStore(t, logdb.Options{})
		putWithRevision(t, old)
		rawUpdate(t, old, func(tx *logdb.Tx) error { return tx.Put(tableMeta, []byte(metaSchema), []byte{6}) })
		dst := filepath.Join(t.TempDir(), "copy")
		_, err := backup(t.Context(), oldDir, nil, dst, nil)
		want := "the store has a table schema before 7, which has no rows of the heads; open it as its writer once to upgrade it"
		if err == nil || err.Error() != want {
			t.Errorf("Backup() of a store of the schema 6 = %v, want %q", err, want)
		}
		if _, err := os.Lstat(dst); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Backup() of a store of the schema 6 has made %s: %v", dst, err)
		}
	})

	// A data directory that has no store yet is not a store of an old schema: nothing is copied either.
	t.Run("a data directory without a store", func(t *testing.T) {
		newDir := newDaemonDir(t, options{})
		dst := filepath.Join(t.TempDir(), "copy")
		_, err := backup(t.Context(), newDir, nil, dst, nil)
		if want := newDir + ": not a store of whiteroom (no schema version)"; !errors.Is(err, ErrNoStore) || err.Error() != want {
			t.Errorf("Backup() of a data directory without a store = %v, want an error that wraps ErrNoStore, with the text %q", err, want)
		}
		if _, err := os.Lstat(dst); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Backup() of a data directory without a store has made %s: %v", dst, err)
		}
	})

	t.Run("durable", func(t *testing.T) {
		src := simfs.New("data")
		s, err := create("data", options{log: &o, fs: src})
		if err != nil {
			t.Fatalf("create() = %v", err)
		}
		t.Cleanup(func() { _ = s.Close() })
		s.now = func() time.Time { return testTime }
		putWithRevision(t, s)
		for _, data := range originals {
			putOriginal(t, s, data)
		}
		dst := simfs.New("copy")
		if _, err := backup(t.Context(), "data", src, "copy", dst); err != nil {
			t.Fatalf("backup() = %v", err)
		}
		c, err := open("copy", options{log: &o, fs: dst.Crash(simfs.Model{Name: "lose-all"})})
		if err != nil {
			t.Fatalf("open() of the copy after a crash = %v", err)
		}
		t.Cleanup(func() { _ = c.Close() })
		compareLines(t, "the reads of the copy after a crash", readAll(t, c), readAll(t, s))
		for _, data := range originals {
			if got, err := readOriginal(t, c, sum(data)); err != nil || !bytes.Equal(got, data) {
				t.Errorf("the original of %d bytes in the copy reads %d bytes, %v", len(data), len(got), err)
			}
		}
	})
}

// TestLogChecks checks that the checks of the tests that look past the API of a store of the log backend,
// checkConsistent and checkIntegrity, find what they look for.
func TestLogChecks(t *testing.T) {
	data := docJSON(content.RefEntry, entryID)
	sumData := sha256.Sum256(data)
	at := testTime.UTC().Format(savedAtLayout)
	t.Run("consistency", func(t *testing.T) {
		for _, tt := range []struct {
			name   string
			change func(tx *logdb.Tx) error
		}{
			{"current version that is not the latest", func(tx *logdb.Tx) error {
				return tx.Put(tableHistory, historyKey(content.RefEntry, entryID, 2),
					appendVersion(2, sumData[:], at, otherUser))
			}},
			{"current version of a deleted document", func(tx *logdb.Tx) error {
				return tx.Put(tableHistory, historyKey(content.RefEntry, entryID, 2), appendVersion(2, nil, at, userID))
			}},
			{"no current version", func(tx *logdb.Tx) error {
				return tx.Delete(tableDocuments, docKey(content.RefEntry, entryID))
			}},
			{"current version without versions", func(tx *logdb.Tx) error {
				v, _ := tx.Get(tableDocuments, docKey(content.RefEntry, entryID))
				return tx.Put(tableDocuments, docKey(content.RefEntry, pageID), v)
			}},
		} {
			t.Run(tt.name, func(t *testing.T) {
				s, _ := newLogStore(t, logdb.Options{})
				putWithRevision(t, s)
				if n, err := inconsistentLog(t, s); n != 0 || err != nil {
					t.Fatalf("documents that are not at their latest versions before the change = %d, %v; want 0", n,
						err)
				}
				rawUpdate(t, s, tt.change)
				if n, err := inconsistentLog(t, s); n != 1 || err != nil {
					t.Errorf("documents that are not at their latest versions = %d, %v; want 1", n, err)
				}
			})
		}
	})
	t.Run("integrity", func(t *testing.T) {
		forBackends(t, allBackends, func(t *testing.T, tb testBackend) {
			s, _ := newStore(t, tb)
			putWithRevision(t, s)
			if verr, changed, err := integrityLog(t, s); verr != nil || changed != nil || err != nil {
				t.Fatalf("before the change: Verify() = %v, objects with other data %q, %v", verr, changed, err)
			}
			corruptObjects(t, s)
			want := []string{sum(data), sum(revJSON("About"))}
			slices.Sort(want)
			verr, changed, err := integrityLog(t, s)
			slices.Sort(changed)
			if verr == nil || !slices.Equal(changed, want) || err != nil {
				t.Errorf("Verify() = %v, objects with other data %q, %v; want an error and %q", verr, changed, err,
					want)
			}
		})
	})
}
