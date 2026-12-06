package logdb

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/simfs"
	"github.com/WhiteRoomLab/whiteroom/internal/logdb/vfs"
)

// engineVersions returns the version in the header of every file of the engine in fsys but head, by name.
func engineVersions(fsys *simfs.FS) map[string]uint32 {
	versions := map[string]uint32{}
	fsys.Walk(func(p string, data []byte) {
		if magic, _ := headerOffsets(p); magic != "" && p != "head" && len(data) >= 12 && string(data[:8]) == magic {
			versions[p] = binary.LittleEndian.Uint32(data[8:])
		}
	})
	return versions
}

// versionCounts counts the files of versions whose names start with prefix, by version.
func versionCounts(versions map[string]uint32, prefix string) map[uint32]int {
	counts := map[uint32]int{}
	for name, v := range versions {
		if strings.HasPrefix(name, prefix) {
			counts[v]++
		}
	}
	return counts
}

// checkOnlyHead checks that after differs from before, the files of a store before and after an Open, in head only.
func checkOnlyHead(t *testing.T, before, after map[string]string) {
	t.Helper()
	for p, data := range before {
		if got, ok := after[p]; p != "head" && (!ok || got != data) {
			t.Errorf("Open changed %s", p)
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			t.Errorf("Open made %s", p)
		}
	}
	if before["head"] == after["head"] {
		t.Error("Open did not write head")
	}
}

// checkSegmentVersions checks that the segments of fsys have the versions want, in the order of their names.
func checkSegmentVersions(t *testing.T, fsys *simfs.FS, want ...uint32) {
	t.Helper()
	var got []uint32
	for _, name := range logNames(t, fsys) {
		got = append(got, fileVersion(t, fsys, name))
	}
	if !slices.Equal(got, want) {
		t.Errorf("the segments have the versions %v, want %v", got, want)
	}
}

// stateAfterOpen returns the state of the store in fsys that Open recovers, and closes it.
func stateAfterOpen(t *testing.T, fsys vfs.FS, o Options) string {
	t.Helper()
	db := reopen(t, fsys, o)
	defer closeDB(t, db)
	return stateOf(t, db)
}

// TestOpenPreviousVersion makes a store with the program of version 1, and opens it with the program of version 2: Open
// changes no file but head, the state is the same, the first Update goes on in a segment of version 2 after the last
// of version 1, and Close writes a checkpoint and both slots of head of version 2; the files that stay are of version 1.
// Check finds no problem before and after, readers and Backup read the mixed store, and an Update of Maintain goes on in
// a segment of version 2 too.
func TestOpenPreviousVersion(t *testing.T) {
	ctx := context.Background()
	o := fuzzOptions
	v1, db := newSim(t, o)
	for i := 1; i <= 8; i++ {
		change(t, db, i)
		if i == 4 {
			delKey(t, db, 1, "k02")
			if err := db.Checkpoint(); err != nil {
				t.Fatal(err)
			}
		}
	}
	want := stateOf(t, db)
	closeDB(t, db)
	segments := logNames(t, v1)
	versions := engineVersions(v1)
	if len(segments) < 4 || !exists(t, v1, "checkpoint") || versionCounts(versions, "objects/")[1] == 0 {
		t.Fatalf("the store has the segments %v, the files %v", segments, versions)
	}
	for name, v := range versions {
		if v != 1 {
			t.Fatalf("%s has the version %d", name, v)
		}
	}
	info1 := recoveryOf(t, v1, o)
	// The state after one more commit, as the program of version 1 makes it.
	next := copyFS(v1)
	db1 := reopen(t, next, o)
	change(t, db1, 21)
	want2 := stateOf(t, db1)
	closeDB(t, db1)
	withFormatVersion(t, 2)

	t.Run("Open and the first Update", func(t *testing.T) {
		store := copyFS(v1)
		checkProblems(t, store, inspect(t, store, o))
		before := fileMap(store)
		db := reopen(t, store, o)
		checkOnlyHead(t, before, fileMap(store))
		if got := db.Recovery(); !equalInfo(got, info1) {
			t.Errorf("Recovery: %+v, want %+v", got, info1)
		}
		if got := stateOf(t, db); got != want {
			t.Errorf("the state after Open:\n%s\nwant\n%s", got, want)
		}
		if got := stateOf(t, openReader(t, copyFS(store), Options{})); got != want {
			t.Errorf("the state of a reader:\n%s\nwant\n%s", got, want)
		}
		beside := openReader(t, store, Options{}) // reads what head of the writer names
		if got := stateOf(t, beside); got != want {
			t.Errorf("the state of a reader beside the writer:\n%s\nwant\n%s", got, want)
		}

		change(t, db, 21)
		got := logNames(t, store)
		if len(got) != len(segments)+1 || !slices.Equal(got[:len(segments)], segments) {
			t.Fatalf("the segments %v after the first Update, want one after %v", got, segments)
		}
		want1 := slices.Repeat([]uint32{1}, len(segments))
		checkSegmentVersions(t, store, append(want1, 2)...)
		if got := stateOf(t, db); got != want2 {
			t.Errorf("the state after the first Update:\n%s\nwant\n%s", got, want2)
		}
		if got := stateOf(t, beside); got != want2 {
			t.Errorf("the state of the reader beside the writer:\n%s\nwant\n%s", got, want2)
		}
		closeDB(t, beside)
		closeDB(t, db)
		if v := fileVersion(t, store, "checkpoint"); v != 2 {
			t.Errorf("the checkpoint has the version %d, want 2", v)
		}
		if hv := headVersions(t, store); hv != [2]uint32{2, 2} {
			t.Errorf("head has the versions %v, want 2 and 2", hv)
		}
		if counts := versionCounts(engineVersions(store), "objects/"); counts[1] == 0 || counts[2] == 0 {
			t.Errorf("the files of objects have the versions %v, want both", counts)
		}
		checkProblems(t, store, inspect(t, store, o))
		if got := stateAfterOpen(t, store, o); got != want2 {
			t.Errorf("the state after Open again:\n%s\nwant\n%s", got, want2)
		}
		if got := stateOf(t, openReader(t, copyFS(store), Options{})); got != want2 {
			t.Errorf("the state of a reader after Close:\n%s\nwant\n%s", got, want2)
		}

		// Backup keeps the versions of the files that it copies, and writes head of this program.
		dst := simfs.New("/copy")
		if _, err := Backup(ctx, copyFS(store), dst, nil); err != nil {
			t.Fatal(err)
		}
		src := fileMap(store)
		for p, data := range fileMap(dst) {
			if p != "head" && src[p] != data {
				t.Errorf("the copy changed %s", p)
			}
		}
		if len(logNames(t, dst)) != len(logNames(t, store)) || !exists(t, dst, "checkpoint") {
			t.Errorf("the copy has the segments %v", logNames(t, dst))
		}
		if hv := headVersions(t, dst); hv != [2]uint32{2, 2} {
			t.Errorf("head of the copy has the versions %v", hv)
		}
		checkProblems(t, dst, inspect(t, dst, o))
		if got := stateAfterOpen(t, dst, o); got != want2 {
			t.Errorf("the state of the copy:\n%s\nwant\n%s", got, want2)
		}
	})

	t.Run("Maintain", func(t *testing.T) {
		store := copyFS(v1)
		maintain(t, store, o, func(m *Maintenance) error { return m.Update(ctx, changeF(21)) })
		checkSegmentVersions(t, store, append(slices.Repeat([]uint32{1}, len(segments)), 2)...)
		checkProblems(t, store, inspect(t, store, o))
		if got := stateAfterOpen(t, store, o); got != want2 {
			t.Errorf("the state after Maintain:\n%s\nwant\n%s", got, want2)
		}
	})

	t.Run("a record larger than a segment", func(t *testing.T) {
		store := copyFS(v1)
		db := reopen(t, store, o)
		putKey(t, db, 1, "large", value("large ", 3*int(o.SegmentBytes)))
		checkSegmentVersions(t, store, append(slices.Repeat([]uint32{1}, len(segments)), 2)...)
		putKey(t, db, 1, "next", "x")
		checkSegmentVersions(t, store, append(slices.Repeat([]uint32{1}, len(segments)), 2, 2)...)
	})

	t.Run("Backup of the store of version 1", func(t *testing.T) {
		src := copyFS(v1)
		before := fileMap(src)
		dst := simfs.New("/copy")
		if _, err := Backup(ctx, src, dst, nil); err != nil {
			t.Fatal(err)
		}
		checkFilesUnchanged(t, src, before)
		for p, data := range fileMap(dst) {
			if p != "head" && before[p] != data {
				t.Errorf("the copy changed %s", p)
			}
		}
		for name, v := range engineVersions(dst) {
			if v != 1 {
				t.Errorf("%s of the copy has the version %d, want 1", name, v)
			}
		}
		if hv := headVersions(t, dst); hv != [2]uint32{2, 2} {
			t.Errorf("head of the copy has the versions %v, want 2 and 2", hv)
		}
		checkProblems(t, dst, inspect(t, dst, o))
		if got := stateAfterOpen(t, dst, o); got != want {
			t.Errorf("the state of the copy:\n%s\nwant\n%s", got, want)
		}
	})
}

// TestReplaceEmptySegment: the first Update after an upgrade of a store whose last segment has no record, which is
// what a store that has no commit has, or one in which an Update has failed after its rollover, replaces that segment
// under its name by one of version 2, with a new salt, instead of writing a record in the old one or rolling over.
func TestReplaceEmptySegment(t *testing.T) {
	ctx := context.Background()
	o := upgradeOptions(Hybrid)
	var bases []upgradeScenario
	for _, sc := range upgradeScenarios() {
		if sc.replaces {
			bases = append(bases, sc)
		}
	}
	stores := make([]*simfs.FS, len(bases))
	models := make([]*model, len(bases))
	for i, sc := range bases {
		stores[i], models[i] = sc.setup(t, o)
	}
	withFormatVersion(t, 2)
	for i, sc := range bases {
		t.Run(sc.name, func(t *testing.T) {
			store := copyFS(stores[i])
			names := logNames(t, store)
			last := names[len(names)-1]
			old := fileData(t, store, last)
			oldHeader, _ := frames(t, store, last)
			others := map[string]string{}
			for p, data := range fileMap(store) {
				if p != last {
					others[p] = data
				}
			}

			db := reopen(t, store, o)
			oldFile, err := db.handles.file(oldHeader.gen, oldHeader.index)
			if err != nil {
				t.Fatal(err)
			}
			if err := db.Update(ctx, upgradeFirst.run); err != nil {
				t.Fatal(err)
			}
			if got := logNames(t, store); !slices.Equal(got, names) {
				t.Fatalf("the segments %v after the first Update, want %v", got, names)
			}
			h, offs := frames(t, store, last)
			switch {
			case h.version != 2 || h.gen != oldHeader.gen || h.index != oldHeader.index || h.firstSeq != oldHeader.firstSeq:
				t.Errorf("the header %+v, was %+v", h, oldHeader)
			case h.salt == oldHeader.salt:
				t.Errorf("the new segment has the salt of the old one")
			case len(offs) != 1:
				t.Errorf("the segment has %d records, want 1", len(offs))
			}
			if temps := tempSegments(store); len(temps) != 0 {
				t.Errorf("the store has %v", temps)
			}
			for p, data := range others {
				if p != "head" && !strings.HasPrefix(p, "objects/") && fileMap(store)[p] != data {
					t.Errorf("%s changed", p)
				}
			}
			// The old file stays open and unchanged, for the Views that read it.
			b := make([]byte, len(old))
			if n, err := oldFile.ReadAt(b, 0); n != len(old) || err != nil && !errors.Is(err, io.EOF) || string(b) != string(old) {
				t.Errorf("the old file reads %d bytes, %v", n, err)
			}
			if f, err := db.handles.file(h.gen, h.index); err != nil || f == oldFile {
				t.Errorf("the handles give the old file of the segment again: %v", err)
			}
			want := models[i].update(upgradeFirst)
			if _, err := checkInvariants(db, want); err != nil {
				t.Fatal(err)
			}
			putKey(t, db, 3, "next", "after the replacement")
			closeDB(t, db)
			if _, err := oldFile.Stat(); err == nil {
				t.Error("the old file is open after Close")
			}
			again := reopen(t, store, o)
			if _, err := checkInvariants(again, want.update(&update{puts: []keyValue{setKey(3, "next", "after the replacement")}})); err != nil {
				t.Fatal(err)
			}
			closeDB(t, again)
			checkProblems(t, store, inspect(t, store, o))
		})
	}

	t.Run("a failed Update after the replacement", func(t *testing.T) {
		store := copyFS(stores[0])
		fail := true
		oh := o
		oh.Hook = func(point string) error {
			if point == "update:written" && fail {
				fail = false
				return errAfterRollover
			}
			return nil
		}
		db := reopen(t, store, oh)
		if err := db.Update(ctx, upgradeFirst.run); !errors.Is(err, errAfterRollover) {
			t.Fatalf("the Update returned %v", err)
		}
		names := logNames(t, store)
		if len(names) != 1 || fileVersion(t, store, names[0]) != 2 || fileSize(t, store, names[0]) != segHeaderSize {
			t.Fatalf("the segments %v after the failed Update", names)
		}
		record := recordOps(store)
		if err := db.Update(ctx, upgradeFirst.run); err != nil {
			t.Fatal(err)
		}
		if n := countOps(record(), func(op simfs.Op) bool {
			return strings.HasPrefix(op.Path, tempSegmentPrefix) && op.Kind == simfs.OpCreate
		}); n != 0 {
			t.Errorf("the Update after it made %d temporary segments", n)
		}
		if got := logNames(t, store); !slices.Equal(got, names) {
			t.Errorf("the segments %v, want %v", got, names)
		}
		if _, err := checkInvariants(db, models[0].update(upgradeFirst)); err != nil {
			t.Fatal(err)
		}
	})
}

// TestReaderEmptyTail: a reader whose tail is a segment in which it has read no record, which the writer then replaces
// by one of version 2 and writes records in, reads its new header, and sees the commits: while the writer runs, and when
// it has closed. It reads the log of a store that its writer upgraded, and the commits that a writer in another process
// makes while it reads.
func TestReaderEmptyTail(t *testing.T) {
	o := upgradeOptions(Hybrid)
	var bases []upgradeScenario
	for _, sc := range upgradeScenarios() {
		if sc.replaces {
			bases = append(bases, sc)
		}
	}
	stores := make([]*simfs.FS, len(bases))
	for i, sc := range bases {
		stores[i], _ = sc.setup(t, o)
	}
	dir := t.TempDir()
	disk := osFS(t, dir)
	if db, err := Create(disk, Options{}); err != nil {
		t.Fatal(err)
	} else {
		closeDB(t, db)
	}
	withFormatVersion(t, 2)
	for i, sc := range bases {
		for _, running := range []bool{true, false} {
			mode := "the writer runs"
			if !running {
				mode = "the writer has closed"
			}
			t.Run(sc.name+"/"+mode, func(t *testing.T) {
				store := copyFS(stores[i])
				rd := openReader(t, store, Options{})
				first := dump(t, rd) // the reader has the file of its tail open from now on
				db := reopen(t, store, o)
				if got := dump(t, rd); got != first {
					t.Fatalf("the reader after the Open of the writer:\n%s\nwant\n%s", got, first)
				}
				for n := range 4 {
					putKey(t, db, 3, fmt.Sprintf("k%d", n), "v")
					if running {
						if got, want := dump(t, rd), dump(t, db); got != want {
							t.Fatalf("after %d commits the reader has:\n%s\nwant\n%s", n+1, got, want)
						}
					}
				}
				want := dump(t, db)
				if !running {
					closeDB(t, db)
				}
				if got := dump(t, rd); got != want {
					t.Errorf("the reader at the end:\n%s\nwant\n%s", got, want)
				}
				if got := dump(t, openReader(t, store, Options{})); got != want {
					t.Errorf("a reader that opens at the end:\n%s\nwant\n%s", got, want)
				}
				if v := rd.rd.tail.version; v != 2 {
					t.Errorf("the tail of the reader has the version %d, want 2", v)
				}
			})
		}

		t.Run(sc.name+"/the replacement before the commit", func(t *testing.T) {
			store := copyFS(stores[i])
			rd := openReader(t, store, Options{})
			first := dump(t, rd)
			var armed atomic.Bool
			blocked, hold := make(chan struct{}), make(chan struct{})
			var once sync.Once
			release := func() { once.Do(func() { close(hold) }) }
			oh := o
			oh.Hook = func(point string) error {
				if point == "update:written" && armed.CompareAndSwap(true, false) {
					close(blocked)
					<-hold
				}
				return nil
			}
			db := reopen(t, store, oh)
			t.Cleanup(release) // before Close, which waits for the Update
			armed.Store(true)
			done := make(chan error, 1)
			go func() { done <- db.Update(context.Background(), upgradeFirst.run) }()
			wait(t, blocked, "block")
			// The segment is replaced, and head does not name the record yet.
			if h, _ := frames(t, store, logNames(t, store)[len(logNames(t, store))-1]); h.version != 2 {
				t.Fatalf("the segment has the version %d", h.version)
			}
			if got := dump(t, rd); got != first {
				t.Errorf("the reader during the Update:\n%s\nwant\n%s", got, first)
			}
			release()
			if err := wait(t, done, "Update"); err != nil {
				t.Fatal(err)
			}
			if got, want := dump(t, rd), dump(t, db); got != want || got == first {
				t.Errorf("the reader after the Update:\n%s\nwant\n%s", got, want)
			}
		})
	}

	// A header that does not parse is damage, not the new segment of a writer that crashed, which a reader never removes.
	t.Run("a tail with a torn header", func(t *testing.T) {
		store := copyFS(stores[1])
		rd := openReader(t, store, Options{})
		first := dump(t, rd)
		setFile(t, store, lastSegment(t, store), make([]byte, 40))
		before := fileMap(store)
		var ce *CorruptError
		if err := rd.View(context.Background(), func(*Tx) error { return nil }); !errors.As(err, &ce) {
			t.Fatalf("View: %v, want a CorruptError", err)
		}
		checkFilesUnchanged(t, store, before)
		if got := dump(t, openReader(t, copyFS(stores[1]), Options{})); got != first {
			t.Errorf("a reader of the store before:\n%s\nwant\n%s", got, first)
		}
	})

	// The commits come while the readers read, on files.
	t.Run("concurrent", func(t *testing.T) {
		ctx := context.Background()
		const commits = 60
		readers := []*DB{openReader(t, osFS(t, dir), Options{})}
		db, err := Open(disk, Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		readers = append(readers, openReader(t, osFS(t, dir), Options{}))
		var stop atomic.Bool
		var wg sync.WaitGroup
		errs := make(chan error, 8)
		for _, rd := range readers {
			wg.Go(func() {
				last := -1
				for done := false; !done; {
					done = stop.Load() // one more View after the last commit
					err := rd.View(ctx, func(tx *Tx) error {
						a, okA := tx.Get(1, []byte("a"))
						b, okB := tx.Get(2, []byte("b"))
						if okA != okB || string(a) != string(b) {
							return fmt.Errorf("a=%q (%v), b=%q (%v)", a, okA, b, okB)
						}
						n := 0
						if okA {
							n, _ = strconv.Atoi(string(a))
						}
						if n < last || done && n != commits {
							return fmt.Errorf("commit %d after %d, with %d done", n, last, commits)
						}
						last = n
						return nil
					})
					if err != nil {
						errs <- err
						return
					}
				}
			})
		}
		for n := 1; n <= commits; n++ {
			if err := db.Update(ctx, func(tx *Tx) error {
				v := []byte(strconv.Itoa(n))
				return errors.Join(tx.Put(1, []byte("a"), v), tx.Put(2, []byte("b"), v))
			}); err != nil {
				t.Fatal(err)
			}
		}
		stop.Store(true)
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Error(err)
		}
		if v := fileVersion(t, disk, lastSegment(t, disk)); v != 2 {
			t.Errorf("the last segment has the version %d, want 2", v)
		}
	})
}

// TestGCTempSegment: a leftover temporary file of a segment, which a crash during the replacement of an empty segment
// leaves, is ignored by Open and by Check, and CollectGarbage removes it, with the temporary files of checkpoints, and
// no other name.
func TestGCTempSegment(t *testing.T) {
	fsys, db := newSim(t, fuzzOptions)
	for i := 1; i <= 3; i++ {
		change(t, db, i)
	}
	want := stateOf(t, db)
	closeDB(t, db)
	temps := []string{tempSegmentPrefix + "0123456789abcdef", tempSegmentPrefix + "fedcba9876543210", ".tmp-checkpoint-0123456789abcdef"}
	stay := []string{".tmp-other", "segment-0123456789abcdef"}
	for _, name := range append(slices.Clone(temps), stay...) {
		setFile(t, fsys, name, []byte("not a segment"))
	}
	if err := fsys.Mkdir(tempSegmentPrefix+"dir", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := fsys.SyncDir("."); err != nil {
		t.Fatal(err)
	}
	checkProblems(t, fsys, inspect(t, fsys, fuzzOptions))
	if got := stateAfterOpen(t, copyFS(fsys), fuzzOptions); got != want {
		t.Errorf("the state with the leftovers:\n%s\nwant\n%s", got, want)
	}
	maintain(t, fsys, fuzzOptions, func(m *Maintenance) error {
		if res := gc(t, m); res != (GCResult{Temps: len(temps)}) {
			t.Errorf("CollectGarbage: %+v, want %d temporary files", res, len(temps))
		}
		if res := gc(t, m); res != (GCResult{}) {
			t.Errorf("the second CollectGarbage: %+v", res)
		}
		return nil
	})
	for _, name := range temps {
		if exists(t, fsys, name) {
			t.Errorf("%s was not removed", name)
		}
	}
	for _, name := range append(slices.Clone(stay), tempSegmentPrefix+"dir") {
		if !exists(t, fsys, name) {
			t.Errorf("%s was removed", name)
		}
	}
	if p := fsys.Pending(); len(p) != 0 {
		t.Errorf("the removals are not durable: %v", p)
	}
	if got := stateAfterOpen(t, fsys, fuzzOptions); got != want {
		t.Errorf("the state after CollectGarbage:\n%s\nwant\n%s", got, want)
	}
}

// entryPoint is a way to open or read a store, which a file of a version that is not read must stop: err makes it
// try, and returns its error.
type entryPoint struct {
	name string
	err  func(t *testing.T, store *simfs.FS, o Options) error
}

func entryPoints() []entryPoint {
	ctx := context.Background()
	return []entryPoint{
		{"Open", func(t *testing.T, store *simfs.FS, o Options) error {
			db, err := Open(store, o)
			if err == nil {
				_ = db.Close()
			}
			return err
		}},
		{"OpenReader", func(t *testing.T, store *simfs.FS, o Options) error {
			rd, err := OpenReader(store, o)
			if err == nil {
				_ = rd.Close()
			}
			return err
		}},
		{"OpenReader beside a writer", func(t *testing.T, store *simfs.FS, o Options) error {
			lockFile(t, store, "lock/writer", vfs.Exclusive)
			rd, err := OpenReader(store, o)
			if err == nil {
				_ = rd.Close()
			}
			return err
		}},
		{"Backup", func(t *testing.T, store *simfs.FS, o Options) error {
			dst := simfs.New("/copy")
			_, err := Backup(ctx, store, dst, nil)
			if err != nil && len(fileMap(dst)) != 0 {
				t.Errorf("Backup failed, and wrote %d files", len(fileMap(dst)))
			}
			return err
		}},
		{"Salvage", func(t *testing.T, store *simfs.FS, o Options) error {
			called := false
			err := Salvage(ctx, store, o, func(*Salvager) error {
				called = true
				return nil
			})
			if err != nil && called {
				t.Error("Salvage called f, and returned an error")
			}
			return err
		}},
	}
}

// refusal is what an entry point must do with the files of a store: stop with a VersionError for the file, or, if file is
// "", open the store.
type refusal map[string]string

// refuse returns the refusal in which each of the entry points stops at file, and the others open the store.
func refuse(file string, entries ...string) refusal {
	r := refusal{}
	for _, e := range entries {
		r[e] = file
	}
	return r
}

// checkVersionRefusals checks that each entry point does what refused says with the store, a store with a file of the
// version version, which the program of the version known does not read: a VersionError for the file, and no change of
// a file; that Check reports it as its one problem; that the others open the store.
func checkVersionRefusals(t *testing.T, store *simfs.FS, o Options, version, known uint32, refused refusal, check string) {
	t.Helper()
	for _, e := range entryPoints() {
		t.Run(e.name, func(t *testing.T) {
			s := copyFS(store)
			before := fileMap(s)
			err := e.err(t, s, o)
			name := refused[e.name]
			if name == "" {
				if err != nil {
					t.Errorf("%s: %v, want nil", e.name, err)
				}
				return
			}
			var ve *VersionError
			if !errors.As(err, &ve) || ve.Version != version || ve.Known != known || !strings.HasSuffix(ve.Path, name) {
				t.Fatalf("%s: %v, want a VersionError of the version %d, known %d, for %s", e.name, err, version, known, name)
			}
			checkFilesUnchanged(t, s, before)
		})
	}
	t.Run("Check", func(t *testing.T) {
		s := copyFS(store)
		word := "older than this program reads"
		if version > known {
			word = "newer than this program knows"
		}
		checkProblems(t, s, inspect(t, s, o), wantProblem{check, -1, fmt.Sprintf("format version %d, %s", version, word)})
	})
}

// TestTooOldVersion: with the program of version 3, which reads versions 2 and 3, a file of version 1 stops every entry
// point that reads it with a VersionError, and changes no file.
func TestTooOldVersion(t *testing.T) {
	o := fuzzOptions
	withFormatVersion(t, 3)
	fsys, db := newSim(t, o)
	for i := 1; i <= 8; i++ {
		change(t, db, i)
		if i == 4 {
			if err := db.Checkpoint(); err != nil {
				t.Fatal(err)
			}
		}
	}
	want := stateOf(t, db)
	closeDB(t, db)
	for name, v := range engineVersions(fsys) {
		if v != 3 {
			t.Fatalf("%s has the version %d", name, v)
		}
	}
	segments := logNames(t, fsys)
	var object string
	fsys.Walk(func(p string, _ []byte) {
		if strings.HasPrefix(p, "objects/") && object == "" {
			object = p
		}
	})
	if object == "" || len(segments) < 3 {
		t.Fatalf("the store has the segments %v, an object file %q", segments, object)
	}
	all := []string{"Open", "OpenReader", "OpenReader beside a writer", "Backup", "Salvage"}

	t.Run("version 2 is read", func(t *testing.T) {
		store := copyFS(fsys)
		stampStore(t, store, 2)
		for _, e := range entryPoints() {
			if err := e.err(t, copyFS(store), o); err != nil {
				t.Errorf("%s: %v", e.name, err)
			}
		}
		checkProblems(t, store, inspect(t, store, o))
		if got := stateAfterOpen(t, store, o); got != want {
			t.Errorf("the state:\n%s\nwant\n%s", got, want)
		}
	})
	for _, c := range []struct {
		name         string
		file         string
		noCheckpoint bool
		refused      refusal
	}{
		{"the last segment", segments[len(segments)-1], false, refuse(segments[len(segments)-1], all...)},
		{"the first segment", segments[0], true, refuse(segments[0], all...)},
		// Open reads the header of segment 1, which bounds the versions of the rest, but not the other segments before
		// that of the checkpoint: Check and Salvage do.
		{"the first segment before the checkpoint's", segments[0], false, refuse(segments[0], all...)},
		{"a segment before the checkpoint's", segments[1], false, refuse(segments[1], "Salvage")},
		{"the checkpoint", "checkpoint", false, refuse("checkpoint", all...)},
		// Neither a reader that no writer runs beside nor Backup reads head.
		{"head", "head", false, refuse("head", "Open", "OpenReader beside a writer", "Salvage")},
		{"an object file", object, false, refuse(object, "Salvage")},
	} {
		t.Run(c.name, func(t *testing.T) {
			store := copyFS(fsys)
			if c.noCheckpoint {
				dropCheckpoint(t, store)
			}
			stampVersion(t, store, c.file, 1)
			checkVersionRefusals(t, store, o, 1, 3, c.refused, c.file)
		})
	}

	t.Run("an object file that is read", func(t *testing.T) {
		store := copyFS(fsys)
		stampVersion(t, store, object, 1)
		db := reopen(t, store, o)
		var ve *VersionError
		var hash [32]byte
		err := db.View(context.Background(), func(tx *Tx) error {
			bad := 0
			tx.Objects(func(h [32]byte, _ int64) bool {
				if _, err := tx.Object(h); errors.As(err, &ve) {
					bad++
					hash = h
				} else if err != nil {
					t.Errorf("object %x: %v", h, err)
				}
				return true
			})
			if bad != 1 {
				return fmt.Errorf("%d objects fail with a VersionError, want 1", bad)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if ve.Version != 1 || ve.Known != 3 || objName(hash) != object {
			t.Errorf("object %x: %+v, want the version 1, known 3 of %s", hash, ve, object)
		}
		if err := db.Verify(context.Background()); !errors.As(err, &ve) || ve.Version != 1 {
			t.Errorf("Verify: %v", err)
		}
		problems := 0
		if err := db.VerifyEach(context.Background(), func(Problem) bool {
			problems++
			return true
		}); err != nil || problems != 1 {
			t.Errorf("VerifyEach found %d problems, %v, want 1", problems, err)
		}
	})
}

// TestDowngrade: after a program of version 2 has opened a store of version 1 and written to it, the program of version
// 1 refuses it with a VersionError, and changes no file; after a program of version 2 has only opened and closed it, only
// head is of version 2, which stops the entry points that read it.
func TestDowngrade(t *testing.T) {
	o := fuzzOptions
	v1, db := newSim(t, o)
	for i := 1; i <= 8; i++ {
		change(t, db, i)
	}
	want := stateOf(t, db)
	closeDB(t, db)
	upgrade := func(update bool) *simfs.FS {
		defer setFormatVersion(2)()
		store := copyFS(v1)
		db := reopen(t, store, o)
		if update {
			change(t, db, 21)
		}
		closeDB(t, db)
		return store
	}
	all := []string{"Open", "OpenReader", "OpenReader beside a writer", "Backup", "Salvage"}

	t.Run("after an Update", func(t *testing.T) {
		store := upgrade(true)
		if v := fileVersion(t, store, "checkpoint"); v != 2 {
			t.Fatalf("the checkpoint has the version %d", v)
		}
		// A reader beside a writer reads head first.
		refused := refuse("checkpoint", all...)
		refused["OpenReader beside a writer"] = "head"
		checkVersionRefusals(t, store, o, 2, 1, refused, "checkpoint")
	})
	t.Run("after Open and Close", func(t *testing.T) {
		store := upgrade(false)
		if hv := headVersions(t, store); hv != [2]uint32{2, 2} {
			t.Fatalf("head has the versions %v", hv)
		}
		for name, v := range engineVersions(store) {
			if v != 1 {
				t.Fatalf("%s has the version %d", name, v)
			}
		}
		checkVersionRefusals(t, store, o, 2, 1, refuse("head", "Open", "OpenReader beside a writer", "Salvage"), "head")
		// What Backup reads is of version 1: the copy is a store of the program of version 1.
		dst := simfs.New("/copy")
		if _, err := Backup(context.Background(), copyFS(store), dst, nil); err != nil {
			t.Fatal(err)
		}
		if hv := headVersions(t, dst); hv != [2]uint32{1, 1} {
			t.Errorf("head of the copy has the versions %v", hv)
		}
		if got := stateAfterOpen(t, dst, o); got != want {
			t.Errorf("the state of the copy:\n%s\nwant\n%s", got, want)
		}
	})
}

// headSlots returns the two slots of head in fsys, which must both be valid.
func headSlots(t *testing.T, fsys vfs.FS) [2]headSlot {
	t.Helper()
	b := fileData(t, fsys, "head")
	var slots [2]headSlot
	for i := range slots {
		s, err := parseHeadSlot(headPath, b[i*headSlotSize:][:headSlotSize], i)
		if err != nil {
			t.Fatalf("slot %d of head: %v", i, err)
		}
		slots[i] = s
	}
	return slots
}

// TestHeadBothSlots: a writer that finds a slot of head of the previous version writes both slots at once, of its own
// version, with the counters that go on: Open alone leaves a head that the program of version 3 reads, also after a
// crash that keeps what Open has written, and a head that a crash tears is written again by the next Open.
func TestHeadBothSlots(t *testing.T) {
	ctx := context.Background()
	o := fuzzOptions
	v1, db := newSim(t, o)
	for i := 1; i <= 8; i++ {
		change(t, db, i)
	}
	closeDB(t, db)
	before := headSlots(t, v1)
	last := max(before[0].counter, before[1].counter)
	withFormatVersion(t, 2)

	t.Run("Open", func(t *testing.T) {
		store := copyFS(v1)
		db := reopen(t, store, o)
		after := headSlots(t, store)
		if after[0].version != 2 || after[1].version != 2 {
			t.Errorf("head has the versions %d and %d after Open", after[0].version, after[1].version)
		}
		if got := max(after[0].counter, after[1].counter) - min(after[0].counter, after[1].counter); got != 1 ||
			min(after[0].counter, after[1].counter) != last+1 {
			t.Errorf("the counters %d and %d after the counters %d and %d", after[0].counter, after[1].counter, before[0].counter, before[1].counter)
		}
		if after[0].seq != before[0].seq || after[1].seq != before[0].seq {
			t.Errorf("head names the sequences %d and %d, want %d", after[0].seq, after[1].seq, before[0].seq)
		}
		// The next writes are one slot each, in turn, from the next counter on.
		change(t, db, 21)
		next := headSlots(t, store)
		if c := max(after[0].counter, after[1].counter) + 1; max(next[0].counter, next[1].counter) != c || next[0].version != 2 || next[1].version != 2 {
			t.Errorf("after the first Update head has the counters %d and %d, want the largest %d", next[0].counter, next[1].counter, c)
		}
	})

	t.Run("a slot of version 1 after a slot of version 2", func(t *testing.T) {
		store := copyFS(v1)
		// A writer that only opens the store of version 1 writes both slots; stamp one back.
		closeDB(t, reopen(t, store, o))
		b := fileData(t, store, "head")
		setFile(t, store, "head", signed(versioned(b, headSlotSize, 1), headSlotSize))
		if hv := headVersions(t, store); hv != [2]uint32{2, 1} {
			t.Fatalf("head has the versions %v", hv)
		}
		stamped := headSlots(t, store)
		db := reopen(t, store, o)
		after := headSlots(t, store)
		if after[0].version != 2 || after[1].version != 2 || min(after[0].counter, after[1].counter) <= max(stamped[0].counter, stamped[1].counter) {
			t.Errorf("head has the versions %d and %d and the counters %d and %d after the counters %d and %d", after[0].version,
				after[1].version, after[0].counter, after[1].counter, stamped[0].counter, stamped[1].counter)
		}
		closeDB(t, db)
	})

	// The writer is killed right after Open, with what it wrote to head kept or lost, whole or torn.
	t.Run("a writer that is killed after Open", func(t *testing.T) {
		store := copyFS(v1)
		reopen(t, store, o)
		pending := store.Pending()
		if len(pendingOn(store, "head")) == 0 {
			t.Fatalf("Open has written no head: %v", pending)
		}
		for _, cm := range crashModels(pending, 16) {
			t.Run(cm.Name, func(t *testing.T) {
				crashed := store.Crash(cm)
				if cm.Name == "keep-all" {
					if hv := headVersions(t, crashed); hv != [2]uint32{2, 2} {
						t.Errorf("head has the versions %v after a crash that keeps it", hv)
					}
				}
				maintain(t, crashed, o, func(m *Maintenance) error { return m.Compact(ctx, Rewrite{}) })
				checkFilesVersion(t, crashed, 2)
				checkOpensAtVersion3(t, crashed, o)
			})
		}
	})
}

// tornFile writes in steps of step bytes, and calls after when each is written.
type tornFile struct {
	vfs.File
	step  int
	after func()
	fail  error // the first WriteAt fails with it
}

func (f *tornFile) WriteAt(b []byte, off int64) (int, error) {
	if f.fail != nil {
		err := f.fail
		f.fail = nil
		return 0, err
	}
	for i := 0; i < len(b); i += f.step {
		if _, err := f.File.WriteAt(b[i:min(i+f.step, len(b))], off+int64(i)); err != nil {
			return i, err
		}
		f.after()
	}
	return len(b), nil
}

// TestHeadBothSlotsReaders: a reader that reads head after each part of the write of both slots finds a valid slot that
// names the same state, and does not fall back to the old slot once it has seen a new one; a write that fails is done again
// with the same counters.
func TestHeadBothSlotsReaders(t *testing.T) {
	v1, db := newSim(t, fuzzOptions)
	for i := 1; i <= 8; i++ {
		change(t, db, i)
	}
	closeDB(t, db)
	withFormatVersion(t, 2)
	p := path.Join(simDir, "head")
	for _, single := range []int{0, 1} { // writes of one slot before, which leave a slot of each version
		for _, step := range []int{1, 7, 16, 63, 64, 65, 128} {
			t.Run(fmt.Sprintf("%d single writes, steps of %d bytes", single, step), func(t *testing.T) {
				store := copyFS(v1)
				f, err := store.OpenFile("head", os.O_RDWR, 0)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = f.Close() }()
				slot, older, err := readHead(goCodec{}, f, p)
				if err != nil || !older {
					t.Fatalf("head: %v, %v", err, older)
				}
				st := &state{gen: slot.gen, seg: slot.seg, end: slot.end, seq: slot.seq, lastCRC: slot.crc}
				w := &headWriter{c: goCodec{}, f: f, counter: slot.counter + 1}
				for range single {
					if err := w.write(st); err != nil {
						t.Fatal(err)
					}
				}
				if _, older, err = readHead(goCodec{}, f, p); err != nil || !older {
					t.Fatalf("head has no slot of the version 1 after %d single writes: %v", single, err)
				}
				first, err := readHeadAgain(goCodec{}, f, p)
				if err != nil {
					t.Fatal(err)
				}
				w.both = true
				// The slot that is written first may be the newer one: the reader may fall back to the other one, which names the
				// same state; once it has seen a new slot it never does.
				reads, seenNew := 0, false
				check := func() {
					reads++
					s, err := readHeadAgain(goCodec{}, f, p)
					if err != nil || s.counter+1 < first.counter || s.counter > first.counter+2 || s.gen != slot.gen || s.seq != slot.seq ||
						seenNew && s.counter <= first.counter {
						t.Fatalf("after %d bytes the reader has %+v, %v; the counter was %d", reads*step, s, err, first.counter)
					}
					seenNew = seenNew || s.counter > first.counter
				}
				w.f = &tornFile{File: f, step: step, after: check, fail: io.ErrClosedPipe}
				if err := w.write(st); !errors.Is(err, io.ErrClosedPipe) || !w.both {
					t.Fatalf("the write that fails returned %v, both is %v", err, w.both)
				}
				counter := w.counter
				if err := w.write(st); err != nil {
					t.Fatal(err)
				}
				if w.both || w.counter != counter+2 {
					t.Errorf("after the write both is %v and the counter %d, want false and %d", w.both, w.counter, counter+2)
				}
				if hv := headVersions(t, store); hv != [2]uint32{2, 2} {
					t.Errorf("head has the versions %v", hv)
				}
				if s := headSlots(t, store); min(s[0].counter, s[1].counter) != counter || max(s[0].counter, s[1].counter) != counter+1 {
					t.Errorf("the counters %d and %d, want %d and %d", s[0].counter, s[1].counter, counter, counter+1)
				}
				if reads != (128+step-1)/step {
					t.Errorf("the reader read %d times", reads)
				}
			})
		}
	}
}

// TestFirstSegmentVersion: a checkpoint lets Open skip the segments before its own, but the header of segment 1 bounds the
// versions of all of them (they never decrease within a generation), so a program that does not read segment 1 refuses the
// store before it writes anything: the program of version 2 may open a store of version 1, write one Update and close it,
// without compacting, and the program of version 3 must not take it from there. The program of version 2 still opens and
// compacts it, and then the program of version 3 opens it.
func TestFirstSegmentVersion(t *testing.T) {
	ctx := context.Background()
	o := fuzzOptions
	v1, db := newSim(t, o)
	for i := 1; i <= 8; i++ {
		change(t, db, i)
	}
	closeDB(t, db)
	segments := logNames(t, v1)
	if len(segments) < 4 {
		t.Fatalf("the store has the segments %v", segments)
	}
	store := copyFS(v1)
	atVersion(2, func() {
		db := reopen(t, store, o)
		change(t, db, 21)
		closeDB(t, db)
	})
	after := logNames(t, store)
	if len(after) != len(segments)+1 || fileVersion(t, store, after[0]) != 1 || fileVersion(t, store, after[len(after)-1]) != 2 ||
		fileVersion(t, store, "checkpoint") != 2 {
		t.Fatalf("the store has the segments %v and a checkpoint of version %d", after, fileVersion(t, store, "checkpoint"))
	}
	want := stateAfterOpenAt(t, 2, store, o)

	all := []string{"Open", "OpenReader", "OpenReader beside a writer", "Backup", "Salvage"}
	atVersion(3, func() {
		checkVersionRefusals(t, store, o, 1, 3, refuse(segments[0], all...), segments[0])
	})
	atVersion(2, func() { compactStore(t, store, o) })
	checkFilesVersion(t, store, 2)
	atVersion(3, func() {
		db, err := Open(store, o)
		if err != nil {
			t.Fatal(err)
		}
		if got := stateOf(t, db); got != want {
			t.Errorf("the state with the program of version 3:\n%s\nwant\n%s", got, want)
		}
		if err := db.Verify(ctx); err != nil {
			t.Errorf("Verify with the program of version 3: %v", err)
		}
		closeDB(t, db)
	})

	// Only a version that is not read stops Open there: damage of the header, which Verify and Check report, does not,
	// as before, and neither does a segment that has gone.
	t.Run("damage of the first segment", func(t *testing.T) {
		store := copyFS(v1)
		flipByte(t, store, segments[0], 20)
		for _, e := range entryPoints() {
			if e.name == "Salvage" {
				continue
			}
			if err := e.err(t, copyFS(store), o); err != nil {
				t.Errorf("%s: %v", e.name, err)
			}
		}
		var ce *CorruptError
		if err := reopen(t, store, o).Verify(ctx); !errors.As(err, &ce) || !strings.HasSuffix(ce.Path, segments[0]) {
			t.Errorf("Verify: %v, want damage in %s", err, segments[0])
		}
	})
}

// stateAfterOpenAt is stateAfterOpen with the program of version v.
func stateAfterOpenAt(t *testing.T, v uint32, store *simfs.FS, o Options) string {
	t.Helper()
	var state string
	atVersion(v, func() { state = stateAfterOpen(t, copyFS(store), o) })
	return state
}

// TestCompactEmptyStore: a store that has no commit, as whiteroom-db init leaves one, has no generation to compact, but
// its first segment, of the previous version, would stop the next release, as the Open of the program of version 3 reads
// it: Compact replaces it, as the first Update would, and does nothing when it is of the version of the program.
func TestCompactEmptyStore(t *testing.T) {
	ctx := context.Background()
	o := fuzzOptions
	v1, db := newSim(t, o)
	closeDB(t, db)
	checkUpgradeBase(t, v1, 1, false)
	first := logNames(t, v1)[0]

	// A repair of the program of version 1 makes the generation 2, whose first segment has its end record.
	generation2 := copyFS(v1)
	if r := repair(t, generation2, o, RepairOptions{}); r.err != nil {
		t.Fatal(r.err)
	}
	if names := logNames(t, generation2); len(names) != 1 || fileVersion(t, generation2, names[0]) != 1 || fileSize(t, generation2, names[0]) <= segHeaderSize {
		t.Fatalf("the store has the segments %v", names)
	}

	t.Run("the same version", func(t *testing.T) {
		store := copyFS(v1)
		maintain(t, store, o, func(m *Maintenance) error {
			before := fileMap(store)
			if err := m.Compact(ctx, Rewrite{}); err != nil {
				t.Error(err)
			}
			checkFilesUnchanged(t, store, before)
			return nil
		})
	})

	// Open and Close of the program of version 2 change head only: the program of version 3 refuses what is left.
	opened := copyFS(v1)
	atVersion(2, func() { closeDB(t, reopen(t, opened, o)) })
	atVersion(3, func() {
		var ve *VersionError
		if _, err := Open(copyFS(opened), o); !errors.As(err, &ve) || ve.Version != 1 || ve.Known != 3 || !strings.HasSuffix(ve.Path, first) {
			t.Errorf("Open with the program of version 3: %v, want a VersionError of the version 1 for %s", err, first)
		}
	})

	withFormatVersion(t, 2)
	t.Run("the previous version", func(t *testing.T) {
		store := copyFS(opened)
		h, _ := frames(t, store, first)
		maintain(t, store, o, func(m *Maintenance) error {
			if err := m.Compact(ctx, Rewrite{}); err != nil {
				t.Fatal(err)
			}
			if got := m.db.seg.version; got != 2 || m.db.cur.Load().seq != 0 {
				t.Errorf("the segment of the writer has the version %d", got)
			}
			// The Update after it finds a segment of this version: it makes no other.
			change(t, m.db, 1)
			return nil
		})
		for _, name := range logNames(t, store) {
			if v := fileVersion(t, store, name); v != 2 {
				t.Errorf("%s has the version %d", name, v)
			}
		}
		if got, _ := frames(t, store, first); got.version != 2 || got.salt == h.salt || got.gen != h.gen || got.index != h.index ||
			got.firstSeq != h.firstSeq {
			t.Errorf("the header is %+v, was %+v: want the version 2 and a new salt", got, h)
		}
		if temps := tempSegments(store); len(temps) != 0 {
			t.Errorf("Compact left %v", temps)
		}
		atVersion(3, func() {
			db, err := Open(copyFS(store), o)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()
			if err := db.Verify(ctx); err != nil {
				t.Errorf("Verify with the program of version 3: %v", err)
			}
		})
	})

	// A generation after the first that has no commit has a base in its first segment, as a repair writes it: a new
	// generation is made of it as of any store, of this version, with every file of this version; the program of version 3
	// refuses it before the compaction, with every file as it was.
	t.Run("a generation that has a base", func(t *testing.T) {
		atVersion(1, func() {
			store := copyFS(generation2)
			maintain(t, store, o, func(m *Maintenance) error {
				before := fileMap(store)
				if err := m.Compact(ctx, Rewrite{}); err != nil {
					t.Error(err)
				}
				checkFilesUnchanged(t, store, before)
				return nil
			})
		})
		atVersion(3, func() {
			store := copyFS(generation2)
			before := fileMap(store)
			var ve *VersionError
			_, err := Open(store, o)
			if !errors.As(err, &ve) || ve.Version != 1 || ve.Known != 3 || !strings.HasSuffix(ve.Path, logNames(t, store)[0]) {
				t.Errorf("Open with the program of version 3: %v, want a VersionError of the version 1 for %s", err, logNames(t, store)[0])
			}
			checkFilesUnchanged(t, store, before)
		})
		store := copyFS(generation2)
		maintain(t, store, o, func(m *Maintenance) error {
			if err := m.Compact(ctx, Rewrite{}); err != nil {
				t.Fatal(err)
			}
			if gen := m.db.cur.Load().gen; gen != 3 || m.db.cur.Load().seq != 0 || m.db.seg.version != 2 {
				t.Errorf("the store is in the generation %d, at the sequence %d, in a segment of version %d", gen, m.db.cur.Load().seq, m.db.seg.version)
			}
			change(t, m.db, 1)
			return nil
		})
		names := logNames(t, store)
		if len(names) != 1 || !strings.HasPrefix(names[0], "log/0000000000000003-") || fileVersion(t, store, names[0]) != 2 {
			t.Errorf("the store has the segments %v, want the one of the generation 3, of version 2", names)
		}
		checkProblems(t, store, inspect(t, store, o))
		atVersion(3, func() {
			db, err := Open(copyFS(store), o)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()
			if err := db.Verify(ctx); err != nil {
				t.Errorf("Verify with the program of version 3: %v", err)
			}
		})
	})
}

// trackFS counts, by name, the files that it has opened and that are not closed, and makes a read of one of them wait.
type trackFS struct {
	vfs.FS
	mu      sync.Mutex
	open    map[string]int
	files   []*trackFile
	reached chan struct{} // closed by the first read that waits
	release chan struct{} // the waiting read goes on when it is closed
}

type trackFile struct {
	vfs.File
	fs     *trackFS
	name   string
	closed bool // guarded by fs.mu
	armed  atomic.Bool
}

func newTrackFS(fsys vfs.FS) *trackFS {
	return &trackFS{FS: fsys, open: map[string]int{}, reached: make(chan struct{}), release: make(chan struct{})}
}

func (f *trackFS) Open(name string) (vfs.File, error) {
	file, err := f.FS.Open(name)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.open[name]++
	tf := &trackFile{File: file, fs: f, name: name}
	f.files = append(f.files, tf)
	return tf, nil
}

func (f *trackFile) Close() error {
	f.fs.mu.Lock()
	f.fs.open[f.name]--
	f.closed = true
	f.fs.mu.Unlock()
	return f.File.Close()
}

// ReadAt waits, once, if arm has marked the file, unless it reads nothing.
func (f *trackFile) ReadAt(b []byte, off int64) (int, error) {
	if len(b) > 0 && f.armed.CompareAndSwap(true, false) {
		close(f.fs.reached)
		<-f.fs.release
	}
	return f.File.ReadAt(b, off)
}

// arm makes the first read of the first non-empty buffer of a file that is open now, and is the segment name, wait.
func (f *trackFS) arm(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, tf := range f.files {
		if tf.name == name && !tf.closed {
			tf.armed.Store(true)
		}
	}
}

func (f *trackFS) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for name, c := range f.open {
		if strings.HasPrefix(name, prefix) {
			n += c
		}
	}
	return n
}

// emptyStore makes a store that has no commit, with the program of version 1.
func emptyStore(t *testing.T) *simfs.FS {
	t.Helper()
	store, db := newSim(t, fuzzOptions)
	closeDB(t, db)
	return store
}

// TestReaderKeepsTailHandle: a reader whose tail is a segment with no record read does not close the file that it has
// open for it when it refreshes: a View, Events or Verify that has read the file goes on reading it, whether the writer
// replaces the segment meanwhile or not. After a replacement the old file stays open, for those that read it, until the
// reader is closed.
func TestReaderKeepsTailHandle(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name    string
		replace bool
		read    func(rd *DB) error
	}{
		{"Verify", false, func(rd *DB) error { return rd.Verify(ctx) }},
		{"Events", false, func(rd *DB) error { return rd.Events(ctx, func(Event) bool { return true }) }},
		{"Verify, the writer replaces the segment", true, func(rd *DB) error { return rd.Verify(ctx) }},
		{"Events, the writer replaces the segment", true, func(rd *DB) error { return rd.Events(ctx, func(Event) bool { return true }) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			store := emptyStore(t)
			first := logNames(t, store)[0]
			track := newTrackFS(store)
			rd := openReader(t, track, Options{})
			withFormatVersion(t, 2)
			if err := rd.View(ctx, func(*Tx) error { return nil }); err != nil { // it has the file open from now on
				t.Fatal(err)
			}
			track.arm(first)
			done := make(chan error, 1)
			go func() { done <- c.read(rd) }()
			wait(t, track.reached, "read of the first segment")
			if c.replace {
				db := reopen(t, store, fuzzOptions)
				change(t, db, 1)
			}
			if err := rd.View(ctx, func(*Tx) error { return nil }); err != nil {
				t.Fatal(err)
			}
			close(track.release)
			if err := wait(t, done, "read"); err != nil {
				t.Errorf("the read that began before the refresh: %v", err)
			}
			if c.replace && dump(t, rd) == "" {
				t.Error("the reader has not seen the commit")
			}
		})
	}

	// The open files of the tail stay bounded: the refreshes that find the same file open none that stays, and each
	// replacement leaves the old file open, once, until Close.
	t.Run("open files", func(t *testing.T) {
		store := emptyStore(t)
		first := logNames(t, store)[0]
		track := newTrackFS(store)
		rd := openReader(t, track, Options{})
		withFormatVersion(t, 2)
		view := func() {
			t.Helper()
			if err := rd.View(ctx, func(*Tx) error { return nil }); err != nil {
				t.Fatal(err)
			}
		}
		view()
		base := track.count("log/")
		if base != 1 {
			t.Fatalf("the reader has %d segments open, want its tail", base)
		}
		for range 300 {
			view()
		}
		if n := track.count("log/"); n != base {
			t.Fatalf("after 300 refreshes the reader has %d files open, want %d", n, base)
		}
		for i := 1; i <= 4; i++ {
			// The writer replaces the segment again, as a Compact or an Update of a program of the next version would.
			w := reopen(t, store, fuzzOptions)
			if err := w.replaceSegment(); err != nil {
				t.Fatal(err)
			}
			closeDB(t, w)
			for range 20 {
				view()
			}
			if n := track.count("log/"); n != base+i {
				t.Fatalf("after %d replacements the reader has %d files open, want %d", i, n, base+i)
			}
		}
		if h, _ := frames(t, store, first); h.version != 2 {
			t.Fatalf("the segment has the version %d", h.version)
		}
		closeDB(t, rd)
		if n := track.count(""); n != 0 {
			t.Errorf("after Close the reader has %d files open", n)
		}
	})
}

// TestReaderTailConcurrent runs Events, Verify and Views of one reader at once, while its tail is a segment with no
// record, and then while a writer of version 2 replaces it and commits.
func TestReaderTailConcurrent(t *testing.T) {
	ctx := context.Background()
	store := emptyStore(t)
	withFormatVersion(t, 2)
	rd := openReader(t, store, Options{})
	var stop atomic.Bool
	var rounds atomic.Int64
	errs := make(chan error, 8)
	var wg sync.WaitGroup
	for _, read := range []func() error{
		func() error { return rd.Verify(ctx) },
		func() error { return rd.Events(ctx, func(Event) bool { return true }) },
		func() error { return rd.View(ctx, func(*Tx) error { return nil }) },
		func() error { return rd.View(ctx, func(*Tx) error { return nil }) },
	} {
		wg.Go(func() {
			for !stop.Load() {
				if err := read(); err != nil {
					errs <- err
					return
				}
				rounds.Add(1)
			}
		})
	}
	until := func(n int64) {
		for rounds.Load() < n && len(errs) == 0 {
			runtime.Gosched()
		}
	}
	until(200)
	db := reopen(t, store, fuzzOptions)
	for i := 1; i <= 3; i++ {
		change(t, db, i)
		until(rounds.Load() + 100)
	}
	stop.Store(true)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if got, want := dump(t, rd), dump(t, db); got != want || got == "" {
		t.Errorf("the reader has:\n%s\nwant\n%s", got, want)
	}
}
