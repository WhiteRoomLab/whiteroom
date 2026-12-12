package logdb

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/vfs"
	"github.com/WhiteRoomLab/whiteroom/internal/vfs/simfs"
)

// simDir is the name of the simulated file systems.
const simDir = "/data"

var (
	seg1 = segName(1, 1)
	seg2 = segName(1, 2)
	seg3 = segName(1, 3)
	seg4 = segName(1, 4)
)

var loseAll = simfs.Model{Name: "lose-all"}

func keepAll(fsys *simfs.FS) simfs.Model {
	keep := make([]bool, len(fsys.Pending()))
	for i := range keep {
		keep[i] = true
	}
	return simfs.Model{Name: "keep-all", Keep: keep}
}

// copyFS returns a new file system with what fsys has now.
func copyFS(fsys *simfs.FS) *simfs.FS {
	return fsys.Crash(keepAll(fsys))
}

func newSim(t *testing.T, o Options) (*simfs.FS, *DB) {
	t.Helper()
	fsys := simfs.New(simDir)
	db, err := Create(fsys, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return fsys, db
}

func reopen(t *testing.T, fsys vfs.FS, o Options) *DB {
	t.Helper()
	db, err := Open(fsys, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func closeDB(t *testing.T, db *DB) {
	t.Helper()
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

func osFS(t *testing.T, dir string) vfs.FS {
	t.Helper()
	fsys, err := vfs.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fsys.Close() })
	return fsys
}

// dump returns every key of every table, as lines "table/key=value" in the order of tables and keys.
func dump(t *testing.T, db *DB) string {
	t.Helper()
	var lines []string
	err := db.View(context.Background(), func(tx *Tx) error {
		tables := tx.snapshot().tables
		for _, table := range slices.Sorted(maps.Keys(tables)) {
			tx.Scan(table, nil, func(k, v []byte) bool {
				lines = append(lines, fmt.Sprintf("%d/%s=%s", table, k, v))
				return true
			})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(lines, "\n")
}

// checkPages reads table in pages of size rows, the first with Scan stopped after size rows and each next with ScanAfter
// after the last key of the one before, and returns an error if the pages together are not want, the rows (key, value)
// that Scan gives.
func checkPages(tx *Tx, table uint32, size int, want [][2]string) error {
	var after []byte
	for page, done := 0, 0; ; page++ {
		var got [][2]string
		read := func(k, v []byte) bool {
			got = append(got, [2]string{string(k), string(v)})
			return len(got) < size
		}
		if page == 0 {
			tx.Scan(table, nil, read)
		} else {
			tx.ScanAfter(table, nil, after, read)
		}
		next := want[done:min(done+size, len(want))]
		if !slices.Equal(got, next) {
			return fmt.Errorf("table %d: ScanAfter after %q gives %d rows that Scan does not give in that order (page %d of %d rows, %d rows given before)",
				table, after, len(got), page, size, done)
		}
		if len(got) < size {
			return nil
		}
		done += len(got)
		after = []byte(got[len(got)-1][0])
	}
}

// putF returns a function for Update that puts key in table.
func putF(table uint32, key, value string) func(*Tx) error {
	return func(tx *Tx) error { return tx.Put(table, []byte(key), []byte(value)) }
}

func putKey(t *testing.T, db *DB, table uint32, key, value string) {
	t.Helper()
	if err := db.Update(context.Background(), putF(table, key, value)); err != nil {
		t.Fatal(err)
	}
}

func delKey(t *testing.T, db *DB, table uint32, key string) {
	t.Helper()
	if err := db.Update(context.Background(), func(tx *Tx) error { return tx.Delete(table, []byte(key)) }); err != nil {
		t.Fatal(err)
	}
}

func seqOf(t *testing.T, db *DB) uint64 {
	t.Helper()
	var seq uint64
	if err := db.View(context.Background(), func(tx *Tx) error {
		seq = tx.Seq()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return seq
}

// build makes a store with n commits that each put a key, closes it, removes the checkpoint that Close has written, so
// that Open replays the log from its start, and returns it with the dumps after 0..n commits. Each record has a frame
// of 40 bytes, 7 of them padding (for n < 10).
func build(t *testing.T, o Options, n int) (*simfs.FS, []string) {
	t.Helper()
	fsys, db := newSim(t, o)
	dumps := []string{dump(t, db)}
	for i := range n {
		putKey(t, db, 1, fmt.Sprintf("k%d", i+1), fmt.Sprintf("value %d.", i+1))
		dumps = append(dumps, dump(t, db))
	}
	closeDB(t, db)
	dropCheckpoint(t, fsys)
	return fsys, dumps
}

// dropCheckpoint removes the checkpoint of the store in fsys, durably, if it has one.
func dropCheckpoint(t *testing.T, fsys vfs.FS) {
	t.Helper()
	if exists(t, fsys, "checkpoint") {
		removeFile(t, fsys, "checkpoint")
	}
}

func fileData(t *testing.T, fsys vfs.FS, name string) []byte {
	t.Helper()
	f, err := fsys.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func fileSize(t *testing.T, fsys vfs.FS, name string) int64 {
	t.Helper()
	info, err := fsys.Lstat(name)
	if err != nil {
		t.Fatal(err)
	}
	return info.Size()
}

func exists(t *testing.T, fsys vfs.FS, name string) bool {
	t.Helper()
	_, err := fsys.Lstat(name)
	switch {
	case err == nil:
		return true
	case errors.Is(err, fs.ErrNotExist):
		return false
	}
	t.Fatal(err)
	return false
}

// setFile makes name hold data, durably, as a damage or a crash may leave it.
func setFile(t *testing.T, fsys vfs.FS, name string, data []byte) {
	t.Helper()
	f, err := fsys.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) > 0 {
		if _, err := f.WriteAt(data, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Sync(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := fsys.SyncDir(path.Dir(name)); err != nil {
		t.Fatal(err)
	}
}

func removeFile(t *testing.T, fsys vfs.FS, name string) {
	t.Helper()
	if err := fsys.Remove(name); err != nil {
		t.Fatal(err)
	}
	if err := fsys.SyncDir(path.Dir(name)); err != nil {
		t.Fatal(err)
	}
}

// fileMap returns what reads see of every file.
func fileMap(fsys *simfs.FS) map[string]string {
	m := map[string]string{}
	fsys.Walk(func(p string, data []byte) { m[p] = string(data) })
	return m
}

func checkFilesUnchanged(t *testing.T, fsys *simfs.FS, before map[string]string) {
	t.Helper()
	after := fileMap(fsys)
	for _, p := range slices.Sorted(maps.Keys(before)) {
		if after[p] != before[p] {
			t.Errorf("%s changed: %d bytes, then %d", p, len(before[p]), len(after[p]))
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			t.Errorf("%s was made", p)
		}
	}
}

// frames returns the header of the segment name and the offsets of its frames, which must be valid.
func frames(t *testing.T, fsys vfs.FS, name string) (segHeader, []int64) {
	t.Helper()
	b := fileData(t, fsys, name)
	gen, index, _ := parseSegName(path.Base(name))
	h, err := parseSegHeader(path.Join(simDir, name), b, gen, index)
	if err != nil {
		t.Fatal(err)
	}
	var offs []int64
	for off := int64(segHeaderSize); off < int64(len(b)); {
		_, n, reason := parseFrameReason(b[off:], h.salt)
		if reason != "" {
			t.Fatalf("%s at %d: %s", name, off, reason)
		}
		offs = append(offs, off)
		off += int64(n)
	}
	return h, offs
}

// commitFrame returns the frame of a commit that puts key in table, for a segment with salt.
func commitFrame(salt uint64, seq seqNum, table uint32, key, value string) []byte {
	return appendFrame(nil, salt, appendCommit(nil, seq, []op{{code: opPut, table: table, key: key, value: []byte(value)}}))
}

func logNames(t *testing.T, fsys vfs.FS) []string {
	t.Helper()
	entries, err := fsys.ReadDir("log")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, "log/"+e.Name())
	}
	return names
}

// on returns a Fault.Match for the operations of kind on name.
func on(kind simfs.OpKind, name string) func(simfs.Op) bool {
	return func(op simfs.Op) bool { return op.Kind == kind && op.Path == name }
}

// pendingOn returns the changes of name that are not durable.
func pendingOn(fsys *simfs.FS, name string) []simfs.Pending {
	var p []simfs.Pending
	for _, u := range fsys.Pending() {
		if u.Path == name {
			p = append(p, u)
		}
	}
	return p
}

func readHeadFile(t *testing.T, fsys vfs.FS) headSlot {
	t.Helper()
	f, err := fsys.Open("head")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	s, _, err := readHead(goCodec{}, f, path.Join(fsys.Name(), "head"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// setFormatVersion makes v the version of this program until the function that it returns is called. It is for loops
// that change the version in each turn; withFormatVersion is for a test.
func setFormatVersion(v uint32) (restore func()) {
	return SetFormatVersion(v)
}

// withFormatVersion makes v the version of this program until the test ends. The test must not be parallel, and
// calls it before it makes a store, so that the store is closed before the version is restored.
func withFormatVersion(t *testing.T, v uint32) {
	t.Helper()
	t.Cleanup(setFormatVersion(v))
}

// headerOffsets returns the magic of the engine file name, a name in the store as Walk gives it, and the offsets of
// its headers, or "" if name is not the name of one.
func headerOffsets(name string) (string, []int) {
	switch {
	case name == "head":
		return headMagic, []int{0, headSlotSize}
	case name == "checkpoint":
		return ckpMagic, []int{0}
	case strings.HasPrefix(name, "log/"):
		return segMagic, []int{0}
	case strings.HasPrefix(name, "objects/") && len(path.Base(name)) == 64:
		return objMagic, []int{0}
	}
	return "", nil
}

// stampVersion makes v the version in the headers of the engine file name of fsys, and signs them again, as a store of
// a program of that version would have them. Nothing else of the file is changed.
func stampVersion(t *testing.T, fsys vfs.FS, name string, v uint32) {
	t.Helper()
	magic, offs := headerOffsets(name)
	b := slices.Clone(fileData(t, fsys, name))
	n := 0
	for _, off := range offs {
		if len(b) < off+12 || string(b[off:off+8]) != magic {
			continue
		}
		binary.LittleEndian.PutUint32(b[off+8:], v)
		if magic != objMagic {
			binary.LittleEndian.PutUint32(b[off+60:], crc32c(b[off:off+60]))
		}
		n++
	}
	if n == 0 {
		t.Fatalf("%s has no header of the engine", name)
	}
	setFile(t, fsys, name, b)
}

// stampStore stamps every engine file of fsys with the version v.
func stampStore(t *testing.T, fsys *simfs.FS, v uint32) {
	t.Helper()
	var names []string
	fsys.Walk(func(p string, data []byte) {
		if magic, _ := headerOffsets(p); magic != "" && len(data) >= 8 && string(data[:8]) == magic {
			names = append(names, p)
		}
	})
	for _, name := range names {
		stampVersion(t, fsys, name, v)
	}
}

// headVersions returns the versions of the two slots of head, or 0 for one without the magic.
func headVersions(t *testing.T, fsys vfs.FS) [2]uint32 {
	t.Helper()
	b := fileData(t, fsys, "head")
	var vs [2]uint32
	for i := range vs {
		if s := b[min(len(b), i*headSlotSize):]; len(s) >= 12 && string(s[:8]) == headMagic {
			vs[i] = binary.LittleEndian.Uint32(s[8:])
		}
	}
	return vs
}

// fileVersion returns the version in the header of the engine file name of fsys. Both slots of head must have the
// same one: headVersions gives them.
func fileVersion(t *testing.T, fsys vfs.FS, name string) uint32 {
	t.Helper()
	if name == "head" {
		vs := headVersions(t, fsys)
		if vs[0] != vs[1] {
			t.Fatalf("the slots of head have the versions %d and %d", vs[0], vs[1])
		}
		return vs[0]
	}
	magic, _ := headerOffsets(name)
	b := fileData(t, fsys, name)
	if magic == "" || len(b) < 12 || string(b[:8]) != magic {
		t.Fatalf("%s has no header of the engine", name)
	}
	return binary.LittleEndian.Uint32(b[8:])
}

// lockFile locks name in mode, as another process does, until the test ends or the returned function is called.
func lockFile(t *testing.T, fsys vfs.FS, name string, mode vfs.LockMode) func() {
	t.Helper()
	unlock, err := fsys.Lock(name, mode)
	if err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	release := func() {
		once.Do(func() {
			if err := unlock(); err != nil {
				t.Error(err)
			}
		})
	}
	t.Cleanup(release)
	return release
}

// appendRaw writes b at the end of the file name and does not sync it, as a writer that was killed leaves a write.
func appendRaw(t *testing.T, fsys vfs.FS, name string, b []byte) {
	t.Helper()
	f, err := fsys.OpenFile(name, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt(b, fileSize(t, fsys, name)); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// headSlotsFile returns the content of head with s in both slots, the later with the larger counter.
func headSlotsFile(s headSlot) []byte {
	s0, s1 := s, s
	s0.counter, s1.counter = 100, 101
	return appendHeadSlot(appendHeadSlot(nil, s0), s1)
}

func checkDump(t *testing.T, db *DB, want string) {
	t.Helper()
	if got := dump(t, db); got != want {
		t.Errorf("dump:\n%s\nwant:\n%s", got, want)
	}
}

// backupOf opens the store in src as its writer, which recovers it and writes head, and backs it up to dst as the
// daemon does; between, if not nil, gets the position. Callers that need src unchanged pass a copy.
func backupOf(ctx context.Context, src, dst vfs.FS, between func(Position) error) (Position, error) {
	db, err := Open(src, Options{})
	if err != nil {
		return Position{}, err
	}
	p, err := db.Backup(ctx, dst, func(p Position, _ *Tx) error {
		if between == nil {
			return nil
		}
		return between(p)
	})
	if cerr := db.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return Position{}, err
	}
	return p, nil
}

// parseFrameReason is parseFrame with the text of the fault.
func parseFrameReason(b []byte, salt uint64) (body []byte, n int, reason string) {
	body, n, _, fault := parseFrame(b, salt)
	return body, n, fault.reason()
}
