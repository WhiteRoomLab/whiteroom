package logdb

import (
	"context"
	"errors"
	"maps"
	"path"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/simfs"
	"github.com/WhiteRoomLab/whiteroom/internal/logdb/vfs"
)

// atVersion runs f with v as the version of the program. f closes every store that it opens.
func atVersion(v uint32, f func()) {
	defer setFormatVersion(v)()
	f()
}

// checkFilesButHead checks that every file of the engine in fsys but head is of the version v, and that the store has
// a checkpoint, segments and files of objects.
func checkFilesButHead(t *testing.T, fsys *simfs.FS, v uint32) {
	t.Helper()
	versions := engineVersions(fsys)
	for _, name := range slices.Sorted(maps.Keys(versions)) {
		if got := versions[name]; got != v {
			t.Errorf("%s has the version %d, want %d", name, got, v)
		}
	}
	if _, ok := versions["checkpoint"]; !ok || len(logNames(t, fsys)) == 0 || versionCounts(versions, "objects/")[v] == 0 {
		t.Errorf("the store has the files %v", slices.Sorted(maps.Keys(versions)))
	}
}

// checkFilesVersion is checkFilesButHead, and both slots of head are of the version v too, which Close of the store
// writes.
func checkFilesVersion(t *testing.T, fsys *simfs.FS, v uint32) {
	t.Helper()
	checkFilesButHead(t, fsys, v)
	if hv := headVersions(t, fsys); hv != [2]uint32{v, v} {
		t.Errorf("head has the versions %v, want %d", hv, v)
	}
}

// objectBodies returns the data of the files of objects in fsys, which is what comes after the header, by name.
func objectBodies(fsys *simfs.FS) map[string]string {
	m := map[string]string{}
	fsys.Walk(func(p string, data []byte) {
		if magic, _ := headerOffsets(p); magic == objMagic {
			m[p] = string(data[min(len(data), objHeaderSize):])
		}
	})
	return m
}

// previousVersionStores makes, with the program of version 1, a store with files of objects, in segments of several
// sizes, and a copy of it that the program of version 2 has written to, which has files of both versions. They are
// closed, and have the states want1 and want2. It must be called before the version of the program is raised.
func previousVersionStores(t *testing.T, o Options) (v1, mixed *simfs.FS, want1, want2 string) {
	t.Helper()
	v1, db := newSim(t, o)
	for i := 1; i <= 8; i++ {
		change(t, db, i)
	}
	putObjects(t, db, sameDir(3, 200)...)
	want1 = stateOf(t, db)
	closeDB(t, db)
	checkFilesVersion(t, v1, 1)
	mixed = copyFS(v1)
	atVersion(2, func() {
		db, err := Open(mixed, o)
		if err != nil {
			t.Fatal(err)
		}
		change(t, db, 21)
		change(t, db, 23)
		putObjects(t, db, sameDir(2, 250)...)
		want2 = stateOf(t, db)
		closeDB(t, db)
	})
	versions := engineVersions(mixed)
	if counts := versionCounts(versions, "objects/"); counts[1] == 0 || counts[2] == 0 {
		t.Fatalf("the files of objects have the versions %v, want both", counts)
	}
	if counts := versionCounts(versions, "log/"); counts[1] == 0 || counts[2] == 0 {
		t.Fatalf("the segments have the versions %v, want both", counts)
	}
	return v1, mixed, want1, want2
}

func compactStore(t *testing.T, store vfs.FS, o Options) {
	t.Helper()
	maintain(t, store, o, func(m *Maintenance) error { return m.Compact(context.Background(), Rewrite{}) })
}

// TestCompactPreviousVersion: a compaction of the program of version 2 in a store of version 1, or of both versions,
// writes every file again as version 2, the files of objects too, with the data that they had, and makes nothing that is
// not durable; the store opens with the program of version 2 and with that of version 3, in the state that it had, and
// Verify passes. Files that it cannot read or check, of whatever kind, stay as they are, and the compaction goes on; with
// the program of version 3 a file of version 1 is one of them, and a problem of Verify.
func TestCompactPreviousVersion(t *testing.T) {
	ctx := context.Background()
	o := fuzzOptions
	v1, mixed, want1, want2 := previousVersionStores(t, o)
	withFormatVersion(t, 2)

	for _, c := range []struct {
		name  string
		store *simfs.FS
		want  string
	}{{"version 1", v1, want1}, {"both versions", mixed, want2}} {
		t.Run("a store of "+c.name, func(t *testing.T) {
			store := copyFS(c.store)
			bodies := objectBodies(store)
			compactStore(t, store, o)
			checkFilesVersion(t, store, 2)
			if got := objectBodies(store); !maps.Equal(got, bodies) {
				t.Errorf("the data of the files of objects changed")
			}
			for _, p := range store.Pending() {
				if strings.HasPrefix(p.Path, "objects/") {
					t.Errorf("%v is not durable", p)
				}
			}
			checkProblems(t, store, inspect(t, store, o))
			db := reopen(t, store, o)
			if got := stateOf(t, db); got != c.want {
				t.Errorf("the state:\n%s\nwant\n%s", got, c.want)
			}
			if err := db.Verify(ctx); err != nil {
				t.Errorf("Verify: %v", err)
			}
			closeDB(t, db)
			atVersion(3, func() {
				db, err := Open(store, o)
				if err != nil {
					t.Fatal(err)
				}
				if got := stateOf(t, db); got != c.want {
					t.Errorf("the state with the program of version 3:\n%s\nwant\n%s", got, c.want)
				}
				if err := db.Verify(ctx); err != nil {
					t.Errorf("Verify with the program of version 3: %v", err)
				}
				closeDB(t, db)
			})
		})
	}

	files := slices.Sorted(maps.Keys(objectBodies(v1)))
	if len(files) < 5 {
		t.Fatalf("the store has the files of objects %v", files)
	}
	target := files[len(files)/2]
	cut := func(size func(n int) int) func(t *testing.T, store *simfs.FS) {
		return func(t *testing.T, store *simfs.FS) {
			b := fileData(t, store, target)
			setFile(t, store, target, b[:size(len(b))])
		}
	}
	flip := func(at func(n int) int) func(t *testing.T, store *simfs.FS) {
		return func(t *testing.T, store *simfs.FS) {
			b := fileData(t, store, target)
			b[at(len(b))] ^= 1
			setFile(t, store, target, b)
		}
	}
	// nthOpen fails the n-th Open of the target, once.
	nthOpen := func(n int) func(t *testing.T, store *simfs.FS) {
		return func(t *testing.T, store *simfs.FS) {
			count := 0
			store.Inject(simfs.Fault{Err: syscall.EIO, Times: 1, Match: func(op simfs.Op) bool {
				if op.Kind != simfs.OpOpen || op.Path != target {
					return false
				}
				count++
				return count == n
			}})
		}
	}
	for _, c := range []struct {
		name    string
		damage  func(t *testing.T, store *simfs.FS)
		problem bool // Verify finds a problem in the file
	}{
		{"a damaged byte in the data", flip(func(n int) int { return n - 1 }), true},
		{"a damaged byte in the header", flip(func(int) int { return 0 }), true},
		{"a file a byte too short", cut(func(n int) int { return n - 1 }), true},
		{"a file that has no whole header", cut(func(int) int { return 10 }), true},
		{"a file a byte too long", func(t *testing.T, store *simfs.FS) {
			setFile(t, store, target, append(fileData(t, store, target), 0))
		}, true},
		{"a version that the program does not read", func(t *testing.T, store *simfs.FS) { stampVersion(t, store, target, 3) }, true},
		{"a missing file", func(t *testing.T, store *simfs.FS) { removeFile(t, store, target) }, true},
		{"a directory", func(t *testing.T, store *simfs.FS) {
			removeFile(t, store, target)
			if err := store.Mkdir(target, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := store.SyncDir(path.Dir(target)); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"a header that cannot be read", nthOpen(1), false},
		{"data that cannot be read", nthOpen(2), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			store := copyFS(v1)
			c.damage(t, store)
			before := fileMap(store)
			compactStore(t, store, o)
			after := fileMap(store)
			if got, ok := after[target]; got != before[target] || ok != hasKey(before, target) {
				t.Errorf("%s changed: %d bytes, then %d", target, len(before[target]), len(got))
			}
			for name, v := range engineVersions(store) {
				if name != target && v != 2 {
					t.Errorf("%s has the version %d, want 2", name, v)
				}
			}
			db := reopen(t, store, o)
			var problems []Problem
			if err := db.VerifyEach(ctx, func(p Problem) bool {
				problems = append(problems, p)
				return true
			}); err != nil {
				t.Fatal(err)
			}
			if c.problem != (len(problems) > 0) || len(problems) > 1 || len(problems) == 1 && problems[0].Path != simPath(target) {
				t.Errorf("Verify finds %d problems: %v", len(problems), problems)
			}
		})
	}

	t.Run("a file of version 1 with the program of version 3", func(t *testing.T) {
		store := copyFS(v1)
		compactStore(t, store, o)
		stampVersion(t, store, target, 1)
		before := fileMap(store)
		atVersion(3, func() {
			compactStore(t, store, o)
			if after := fileMap(store); after[target] != before[target] {
				t.Errorf("%s changed", target)
			}
			for name, v := range engineVersions(store) {
				if want := map[bool]uint32{true: 1, false: 3}[name == target]; v != want {
					t.Errorf("%s has the version %d, want %d", name, v, want)
				}
			}
			if hv := headVersions(t, store); hv != [2]uint32{3, 3} {
				t.Errorf("head has the versions %v", hv)
			}
			db, err := Open(store, o)
			if err != nil {
				t.Fatal(err)
			}
			var ve *VersionError
			if err := db.Verify(ctx); !errors.As(err, &ve) || ve.Version != 1 || ve.Known != 3 || !strings.HasSuffix(ve.Path, target) {
				t.Errorf("Verify: %v", err)
			}
			problems := 0
			if err := db.VerifyEach(ctx, func(Problem) bool {
				problems++
				return true
			}); err != nil || problems != 1 {
				t.Errorf("VerifyEach found %d problems, %v, want 1", problems, err)
			}
			closeDB(t, db)
		})
	})

	// The files that a canceled compaction has written again stay, and are of version 2.
	t.Run("a canceled compaction", func(t *testing.T) {
		store := copyFS(v1)
		maintain(t, store, o, func(m *Maintenance) error {
			if err := m.Compact(&countdownContext{Context: ctx, left: 4}, Rewrite{}); !errors.Is(err, context.Canceled) {
				t.Errorf("Compact: %v", err)
			}
			if gen := m.db.cur.Load().gen; gen != 1 {
				t.Errorf("the store is in the generation %d", gen)
			}
			if counts := versionCounts(engineVersions(store), "objects/"); counts[1] == 0 || counts[2] == 0 {
				t.Errorf("the files of objects have the versions %v, want both", counts)
			}
			if got := stateOf(t, m.db); got != want1 {
				t.Errorf("the state:\n%s\nwant\n%s", got, want1)
			}
			return m.Compact(ctx, Rewrite{})
		})
		checkFilesVersion(t, store, 2)
	})
}

// TestRepairPreviousVersion: Salvage finds no damage in a store of version 1 or of both, because of the versions; a
// repair of one that has a damaged record leaves every file, those of objects too, as version 2; the temporary files of
// segments are in the plan, which lists what a repair removes, and gone after it.
func TestRepairPreviousVersion(t *testing.T) {
	o := fuzzOptions
	v1, mixed, want1, want2 := previousVersionStores(t, o)
	withFormatVersion(t, 2)
	stores := []struct {
		name  string
		store *simfs.FS
		want  string
	}{{"version 1", v1, want1}, {"both versions", mixed, want2}}

	for _, c := range stores {
		t.Run("a store of "+c.name+" has no damage", func(t *testing.T) {
			before := fileMap(c.store)
			got := salvage(t, copyFS(c.store), o)
			if !got.plan.Empty() || len(got.plan.Recovery) != 0 || len(got.plan.Remove) != 0 || got.plan.Checkpoint != "used" {
				t.Errorf("plan %+v", got.plan)
			}
			if want := inMemory(t, reopen(t, copyFS(c.store), o)); got.state != want {
				t.Errorf("state:\n%s\nwant\n%s", got.state, want)
			}
			checkFilesUnchanged(t, c.store, before)
		})
	}

	for _, c := range stores {
		for _, checkpoint := range []bool{true, false} {
			name := "a damaged record in a store of " + c.name
			if !checkpoint {
				name += " without a checkpoint"
			}
			t.Run(name, func(t *testing.T) {
				store := copyFS(c.store)
				if !checkpoint {
					dropCheckpoint(t, store)
				}
				recordDamages[0].apply(t, store, commitAt(t, locateRecords(t, store, 1), 3))
				r := repair(t, store, o, RepairOptions{Truncate: true})
				if r.err != nil || len(r.plan.Spans) == 0 {
					t.Fatalf("Apply: %v, plan %+v", r.err, r.plan)
				}
				checkRepairedVersion(t, store)
				checkOpensAtVersion3(t, store, o)
				if p := salvage(t, copyFS(store), o).plan; !p.Empty() || len(p.Recovery) != 0 || len(p.Remove) != 0 {
					t.Errorf("after the repair, the plan is %+v", p)
				}
				checkProblems(t, store, inspect(t, store, o))
				db := reopen(t, store, o)
				if err := db.Verify(context.Background()); err != nil {
					t.Errorf("Verify: %v", err)
				}
			})
		}
	}

	t.Run("temporary files", func(t *testing.T) {
		store := copyFS(mixed)
		temps := []string{".tmp-checkpoint-0123456789abcdef", tempSegmentPrefix + "0123456789abcdef", tempSegmentPrefix + "fedcba9876543210"}
		for _, name := range append(slices.Clone(temps), ".tmp-other", "segment-0123456789abcdef") {
			setFile(t, store, name, []byte("not a file of the engine"))
		}
		want := make([]string, len(temps))
		for i, name := range temps {
			want[i] = simPath(name)
		}
		if got := salvage(t, copyFS(store), o).plan.Remove; !slices.Equal(got, want) {
			t.Errorf("the plan removes %q, want %q", got, want)
		}
		r := repair(t, store, o, RepairOptions{})
		if r.err != nil || !slices.Equal(r.plan.Remove, want) || r.res.Removed.Temps != len(temps) {
			t.Errorf("Apply: %v, the plan removes %q, removed %+v", r.err, r.plan.Remove, r.res.Removed)
		}
		for _, name := range temps {
			if exists(t, store, name) {
				t.Errorf("%s was not removed", name)
			}
		}
		for _, name := range []string{".tmp-other", "segment-0123456789abcdef"} {
			if !exists(t, store, name) {
				t.Errorf("%s was removed", name)
			}
		}
		checkRepairedVersion(t, store)
		checkOpensAtVersion3(t, store, o)
	})
}

// checkOpensAtVersion3 checks that the program of version 3 opens a copy of the store, and that Verify passes. A repair
// writes head once, and the program of version 3 refuses the slot of the version 1 that is left: the program of version 2
// opens and closes the copy first, as it does when it serves the store, if only one of the slots has the version 2.
func checkOpensAtVersion3(t *testing.T, store *simfs.FS, o Options) {
	t.Helper()
	store = copyFS(store)
	if hv := headVersions(t, store); hv[0] != hv[1] {
		closeDB(t, reopen(t, store, o))
	}
	atVersion(3, func() {
		db, err := Open(store, o)
		if err != nil {
			t.Errorf("Open with the program of version 3: %v", err)
			return
		}
		if err := db.Verify(context.Background()); err != nil {
			t.Errorf("Verify with the program of version 3: %v", err)
		}
		closeDB(t, db)
	})
}

// checkRepairedVersion checks that every file of the store in fsys that a repair has written is of the version 2. A repair
// writes head once: the slot that is read has the version 2, and the other one gets it when the store is opened.
func checkRepairedVersion(t *testing.T, fsys *simfs.FS) {
	t.Helper()
	checkFilesButHead(t, fsys, 2)
	if h := readHeadFile(t, fsys); h.version != 2 {
		t.Errorf("head has the version %d, want 2", h.version)
	}
}
