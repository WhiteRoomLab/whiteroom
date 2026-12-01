package logdb

import (
	"context"
	"crypto/sha256"
	"errors"
	"io/fs"
	"maps"
	"path"
	"regexp"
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
	// At the production version nothing is older than the first segment.
	if problems := verifyProblems(t, reopen(t, copyFS(v1), o)); len(problems) != 0 {
		t.Errorf("a store of version 1 with the program of version 1 has the problems %v", problems)
	}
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
	targetData := objectBodies(v1)[target]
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
	// nth fails the n-th operation of kind on the target with err, once.
	nth := func(kind simfs.OpKind, n int, err error) func(t *testing.T, store *simfs.FS) {
		return func(t *testing.T, store *simfs.FS) {
			count := 0
			store.Inject(simfs.Fault{Err: err, Times: 1, Match: func(op simfs.Op) bool {
				if op.Kind != kind || op.Path != target {
					return false
				}
				count++
				return count == n
			}})
		}
	}
	// corrupt wants damage of the target, which a repair drops.
	corrupt := func(reason string) func(t *testing.T, err error) {
		return func(t *testing.T, err error) {
			var ce *CorruptError
			if !errors.As(err, &ce) || ce.Path != simPath(target) || ce.Offset != -1 || !strings.Contains(ce.Reason, reason) ||
				!strings.HasSuffix(ce.Reason, "; a repair drops it") {
				t.Errorf("Compact returned %v, want damage of %s (%s) that a repair drops", err, target, reason)
			}
		}
	}
	osError := func(want error) func(t *testing.T, err error) {
		return func(t *testing.T, err error) {
			var pe *fs.PathError
			if !errors.As(err, &pe) || !errors.Is(err, want) {
				t.Errorf("Compact returned %v, want an error of the OS: %v", err, want)
			}
		}
	}
	// A file that the pass cannot write again fails the compaction before its base-end: the old generation stays, whose
	// first segment is of version 1, so that the next compaction looks again. What is damaged is dropped by a repair,
	// after which the compaction passes; an error that goes away does not need one.
	const (
		drops = iota // Salvage plans to drop the file, and a repair makes the compaction pass
		again        // the error has gone: the next Compact passes
		stays        // a program that reads the version of the file would pass
	)
	for _, c := range []struct {
		name   string
		damage func(t *testing.T, store *simfs.FS)
		check  func(t *testing.T, err error)
		fix    int
	}{
		{"a damaged byte in the data", flip(func(n int) int { return n - 1 }), corrupt("the data has the hash"), drops},
		{"a damaged byte in the header", flip(func(int) int { return 0 }), corrupt("not an object of whiteroom's log"), drops},
		{"a file a byte too short", cut(func(n int) int { return n - 1 }), corrupt("bytes, want"), drops},
		{"a file that has no whole header", cut(func(int) int { return 10 }), corrupt("short file"), drops},
		{"a file a byte too long", func(t *testing.T, store *simfs.FS) {
			setFile(t, store, target, append(fileData(t, store, target), 0))
		}, corrupt("bytes, want"), drops},
		{"a version that the program does not read", func(t *testing.T, store *simfs.FS) { stampVersion(t, store, target, 3) },
			func(t *testing.T, err error) {
				var ve *VersionError
				if !errors.As(err, &ve) || ve.Version != 3 || ve.Known != 2 || !strings.HasSuffix(ve.Path, target) {
					t.Errorf("Compact returned %v, want a VersionError of the version 3 for %s", err, target)
				}
			}, stays},
		{"a missing file", func(t *testing.T, store *simfs.FS) { removeFile(t, store, target) },
			func(t *testing.T, err error) {
				if err == nil || err.Error() != simPath(target)+": missing file" {
					t.Errorf("Compact returned %v, want the sentence of a missing file for %s", err, target)
				}
			}, drops},
		{"a directory", func(t *testing.T, store *simfs.FS) {
			removeFile(t, store, target)
			if err := store.Mkdir(target, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := store.SyncDir(path.Dir(target)); err != nil {
				t.Fatal(err)
			}
		}, corrupt("must be a regular file"), drops},
		{"a file that cannot be looked up", nth(simfs.OpLstat, 1, syscall.EIO), osError(syscall.EIO), again},
		{"a header that cannot be read", nth(simfs.OpRead, 1, syscall.EIO), osError(syscall.EIO), again},
		{"data that cannot be read", nth(simfs.OpRead, 2, syscall.EIO), osError(syscall.EIO), again},
		{"a file that cannot be opened", nth(simfs.OpOpen, 1, syscall.EACCES), osError(fs.ErrPermission), again},
	} {
		t.Run(c.name, func(t *testing.T) {
			store := copyFS(v1)
			c.damage(t, store)
			before := fileMap(store)
			maintain(t, store, o, func(m *Maintenance) error {
				want := dump(t, m.db)
				err := m.Compact(ctx, Rewrite{})
				if err == nil {
					t.Fatal("Compact succeeded")
				}
				c.check(t, err)
				checkSendable(t, err, targetData)
				if gen := m.db.cur.Load().gen; gen != 1 {
					t.Errorf("the store is in the generation %d", gen)
				}
				if v := fileVersion(t, store, logNames(t, store)[0]); v != 1 {
					t.Errorf("the first segment has the version %d", v)
				}
				// The pass is before the new generation: a failure leaves none of its segments, nor a temporary file.
				for _, name := range logNames(t, store) {
					if gen, _, _ := parseSegName(path.Base(name)); gen != 1 {
						t.Errorf("the failed Compact left %s", name)
					}
				}
				if temps := objectTemps(store); len(temps) != 0 {
					t.Errorf("the failed Compact left %v", temps)
				}
				if after := fileMap(store); after[target] != before[target] || hasKey(after, target) != hasKey(before, target) {
					t.Errorf("%s changed", target)
				}
				if got := dump(t, m.db); got != want {
					t.Errorf("the state after the failed Compact:\n%s\nwant\n%s", got, want)
				}
				if err := m.Update(ctx, probe.run); err != nil {
					t.Fatalf("the Update after the failed Compact: %v", err)
				}
				if c.fix != again {
					return nil
				}
				return m.Compact(ctx, Rewrite{})
			})
			switch c.fix {
			case again:
				checkFilesVersion(t, store, 2)
				// The files that the first compaction has written again are renamed, and the second has made them
				// durable: a crash that loses the directory entries that were not synced has every file as version 2.
				crashed := store.Crash(loseAll)
				checkFilesVersion(t, crashed, 2)
				if problems := verifyProblems(t, reopen(t, crashed, o)); len(problems) != 0 {
					t.Errorf("Verify finds %v", problems)
				}
				return
			case stays:
				return
			}
			got := salvage(t, copyFS(store), o)
			if len(got.plan.Objects) != 1 || got.plan.Objects[0].Problem.Path != simPath(target) {
				t.Fatalf("Salvage drops %+v, want %s", got.plan.Objects, target)
			}
			if r := repair(t, store, o, RepairOptions{}); r.err != nil || r.res.Dropped != 1 {
				t.Fatalf("Apply: %v, %+v", r.err, r.res)
			}
			compactStore(t, store, o)
			checkFilesVersion(t, store, 2)
			checkProblems(t, store, inspect(t, store, o))
		})
	}

	// Where the first segment is of the version of the program, the pass does not run, and a file that is damaged is no
	// reason to fail: Verify reports it, and a repair drops it.
	t.Run("a damaged file where the first segment is of this version", func(t *testing.T) {
		store := copyFS(v1)
		compactStore(t, store, o)
		flip(func(n int) int { return n - 1 })(t, store)
		compactStore(t, store, o)
		db := reopen(t, store, o)
		if problems := verifyProblems(t, db); len(problems) != 1 || problems[0].Path != simPath(target) {
			t.Errorf("Verify finds %v", problems)
		}
	})

	// A version that is not read is no damage: Salvage refuses the store, and a repair does not drop the file.
	t.Run("a version that the program does not read in a repair", func(t *testing.T) {
		store := copyFS(v1)
		stampVersion(t, store, target, 3)
		var ve *VersionError
		if _, err := trySalvage(t, store, o); !errors.As(err, &ve) || ve.Version != 3 {
			t.Errorf("Salvage: %v", err)
		}
	})

	// The first segment of the generation is of the version of the program: no file of an object is looked at, and what
	// an earlier pass has left is a problem that a repair clears.
	t.Run("a file left in a store of version 2", func(t *testing.T) {
		store := copyFS(v1)
		compactStore(t, store, o)
		stampVersion(t, store, target, 1)
		before := fileMap(store)
		maintain(t, store, o, func(m *Maintenance) error {
			ops := recordOps(store)
			if err := m.Compact(ctx, Rewrite{}); err != nil {
				t.Error(err)
			}
			for _, op := range ops() {
				if strings.HasPrefix(op.Path, "objects") {
					t.Errorf("the compaction made %v", op)
				}
			}
			return nil
		})
		if after := fileMap(store); after[target] != before[target] {
			t.Errorf("%s changed", target)
		}
		checkRepairsLeftFile(t, store, o, target)
	})

	t.Run("no file of an object is looked at", func(t *testing.T) {
		for _, c := range []struct {
			name  string
			store *simfs.FS
			looks bool // the first segment is of version 1
		}{{"after a compaction", nil, false}, {"before a compaction", v1, true}, {"in a store of both versions", mixed, true}} {
			store := copyFS(v1)
			if c.store != nil {
				store = copyFS(c.store)
			} else {
				compactStore(t, store, o)
			}
			maintain(t, store, o, func(m *Maintenance) error {
				ops := recordOps(store)
				if err := m.Compact(ctx, Rewrite{}); err != nil {
					t.Errorf("%s: %v", c.name, err)
				}
				if n := countOps(ops(), func(op simfs.Op) bool { return strings.HasPrefix(op.Path, "objects") }); (n > 0) != c.looks {
					t.Errorf("%s: the compaction made %d operations on objects/", c.name, n)
				}
				return nil
			})
			checkFilesVersion(t, store, 2)
		}
	})

	// A store of version 1, or of both versions before its first compaction, has no such problem.
	t.Run("no file is left", func(t *testing.T) {
		for _, c := range []struct {
			name  string
			store *simfs.FS
		}{{"version 1", v1}, {"both versions", mixed}} {
			if problems := verifyProblems(t, reopen(t, copyFS(c.store), o)); len(problems) != 0 {
				t.Errorf("a store of %s has the problems %v", c.name, problems)
			}
		}
	})

	// A first segment that the compaction cannot read fails it before it writes a file, with the error of the log. One of
	// a version that is not read stops Open, which reads its header, before that.
	t.Run("a first segment that is refused", func(t *testing.T) {
		first := logNames(t, v1)[0]
		for _, c := range []struct {
			name    string
			store   *simfs.FS
			program uint32
			damage  func(t *testing.T, store *simfs.FS)
			opens   bool // Open succeeds, and the compaction fails
		}{
			{"version 0", v1, 2, func(t *testing.T, store *simfs.FS) { stampVersion(t, store, first, 0) }, true},
			{"a version that is not read", v1, 2, func(t *testing.T, store *simfs.FS) { stampVersion(t, store, first, 3) }, false},
			{"a damaged header", v1, 2, func(t *testing.T, store *simfs.FS) { flipByte(t, store, first, 20) }, true},
			{"version 1 with the program of version 3", mixed, 3, func(*testing.T, *simfs.FS) {}, false},
		} {
			t.Run(c.name, func(t *testing.T) {
				store := copyFS(c.store)
				c.damage(t, store)
				atVersion(c.program, func() {
					if !c.opens {
						before := fileMap(store)
						var ve *VersionError
						err := Maintain(ctx, store, o, func(*Maintenance) error { return nil })
						if !errors.As(err, &ve) || !strings.HasSuffix(ve.Path, first) {
							t.Errorf("Maintain returned %v, want a VersionError for %s", err, first)
						}
						checkFilesUnchanged(t, store, before)
						return
					}
					maintain(t, store, o, func(m *Maintenance) error {
						before := fileMap(store)
						logErr := m.Events(ctx, func(Event) bool { return true })
						err := m.Compact(ctx, Rewrite{})
						var ce, logCe *CorruptError
						var ve, logVe *VersionError
						if err == nil || logErr == nil || err.Error() != logErr.Error() ||
							errors.As(err, &ce) != errors.As(logErr, &logCe) || errors.As(err, &ve) != errors.As(logErr, &logVe) {
							t.Errorf("Compact returned %v, reading the log %v", err, logErr)
						}
						checkFilesUnchanged(t, store, before)
						return nil
					})
				})
			})
		}
	})

	// The pass fails the compaction for a file of version 1 that the program of version 3 does not read, and so does
	// Salvage: only the strict pass of version 2, which writes a file again or fails, keeps such a file from a generation
	// of version 2. A compaction of the program of version 2 that left it would lock the store.
	t.Run("a file of version 1 with the program of version 3", func(t *testing.T) {
		store := copyFS(v1)
		compactStore(t, store, o)
		stampVersion(t, store, target, 1)
		before := fileMap(store)
		atVersion(3, func() {
			maintain(t, store, o, func(m *Maintenance) error {
				var ve *VersionError
				err := m.Compact(ctx, Rewrite{})
				if !errors.As(err, &ve) || ve.Version != 1 || ve.Known != 3 || !strings.HasSuffix(ve.Path, target) {
					t.Errorf("Compact returned %v, want a VersionError of the version 1 for %s", err, target)
				}
				if gen := m.db.cur.Load().gen; gen != 2 {
					t.Errorf("the store is in the generation %d", gen)
				}
				return nil
			})
			if after := fileMap(store); after[target] != before[target] {
				t.Errorf("%s changed", target)
			}
			// The files before it, in the order of the pass, have been written again as version 3.
			for name, v := range engineVersions(store) {
				if strings.HasPrefix(name, "objects/") && (v == 1) != (name == target) {
					t.Errorf("%s has the version %d", name, v)
				}
			}
			var ve *VersionError
			if _, err := trySalvage(t, store, o); !errors.As(err, &ve) || ve.Version != 1 {
				t.Errorf("Salvage: %v", err)
			}
			db, err := Open(store, o)
			if err != nil {
				t.Fatal(err)
			}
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

// verifyProblems returns the problems that VerifyEach finds in db.
func verifyProblems(t *testing.T, db *DB) []Problem {
	t.Helper()
	var problems []Problem
	if err := db.VerifyEach(context.Background(), func(p Problem) bool {
		problems = append(problems, p)
		return true
	}); err != nil {
		t.Fatal(err)
	}
	return problems
}

// checkRepairsLeftFile checks, in the store, a file of an object of the version 1 that a compaction has left, though it
// is whole, in a generation of the version 2: it is the one problem of Verify, of Check and of VerifyEach, a
// *CorruptError that names both versions and the repair; Salvage keeps the object, and has the same problem in its
// Recovery, which is all that it plans; a repair writes the file again, and nothing is left.
func checkRepairsLeftFile(t *testing.T, store *simfs.FS, o Options, target string) {
	t.Helper()
	ctx := context.Background()
	db := reopen(t, store, o)
	problems := verifyProblems(t, db)
	if len(problems) != 1 || problems[0].Path != simPath(target) || problems[0].Offset != -1 {
		t.Fatalf("VerifyEach finds the problems %v", problems)
	}
	reason := problems[0].Reason
	var ce *CorruptError
	if err := db.Verify(ctx); !errors.As(err, &ce) || ce.Path != simPath(target) || ce.Offset != -1 || ce.Reason != reason ||
		!strings.Contains(reason, "format version 1") || !strings.Contains(reason, "(2)") || !strings.Contains(reason, "a repair writes it again") {
		t.Errorf("Verify: %v, the problem %q", err, reason)
	}
	closeDB(t, db)
	checkProblems(t, store, inspect(t, store, o), wantProblem{target, -1, reason})
	before := fileMap(store)
	if got := salvage(t, copyFS(store), o); !got.plan.Empty() || !slices.Equal(got.plan.Recovery, []Problem{{simPath(target), -1, reason}}) {
		t.Errorf("Salvage plans %+v, want the problem %q of %s in its Recovery only", got.plan, reason, target)
	}
	checkFilesUnchanged(t, store, before)
	if r := repair(t, store, o, RepairOptions{}); r.err != nil || r.res.Dropped != 0 {
		t.Fatalf("Apply: %v, %+v", r.err, r.res)
	}
	checkFilesVersion(t, store, 2)
	checkProblems(t, store, inspect(t, store, o))
	if got := salvage(t, copyFS(store), o); !got.plan.Empty() || len(got.plan.Recovery) != 0 {
		t.Errorf("after the repair, Salvage plans %+v", got.plan)
	}
	db = reopen(t, store, o)
	if problems := verifyProblems(t, db); len(problems) != 0 {
		t.Errorf("after the repair, VerifyEach finds %v", problems)
	}
}

// checkSendable checks that the daemon sends the text of err, the error of a compaction, as it is (the rules of
// dbserver's safeText): an error of the OS, damage or a version, or the sentence of a missing file, and that no data of
// the file that it names is in it.
func checkSendable(t *testing.T, err error, data string) {
	t.Helper()
	var pe *fs.PathError
	var ce *CorruptError
	var ve *VersionError
	missing := regexp.MustCompile(`^[^\x00-\x1f"]*/(log|objects|lock)/[^\x00-\x1f"]*: missing file$`)
	if !errors.As(err, &pe) && !errors.As(err, &ce) && !errors.As(err, &ve) && !missing.MatchString(err.Error()) {
		t.Errorf("the daemon would not send %q", err)
	}
	if strings.Contains(err.Error(), data[:16]) {
		t.Errorf("%q holds data of the file", err)
	}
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
				checkFilesVersion(t, store, 2)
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
		checkFilesVersion(t, store, 2)
		checkOpensAtVersion3(t, store, o)
	})
}

// checkOpensAtVersion3 checks that the program of version 3 opens a copy of the store, and that Verify passes.
func checkOpensAtVersion3(t *testing.T, store *simfs.FS, o Options) {
	t.Helper()
	atVersion(3, func() {
		db, err := Open(copyFS(store), o)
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

// TestRepairWritesFileAgain: an error of the OS while a repair writes a file again, which Salvage has read whole, fails
// Apply before the end of the base: the generation that was kept stays, the store opens in it, and a second repair, with
// no fault, writes every file again.
func TestRepairWritesFileAgain(t *testing.T) {
	o := fuzzOptions
	v1, _, want1, _ := previousVersionStores(t, o)
	withFormatVersion(t, 2)
	files := slices.Sorted(maps.Keys(objectBodies(v1)))
	target := files[len(files)/2]
	for _, c := range []struct {
		name string
		n    int // the read of the target that fails: Salvage makes the first
	}{{"the header", 2}, {"the data", 3}} {
		t.Run(c.name, func(t *testing.T) {
			store := copyFS(v1)
			count := 0
			store.Inject(simfs.Fault{Err: syscall.EIO, Times: 1, Match: func(op simfs.Op) bool {
				if op.Kind != simfs.OpRead || op.Path != target {
					return false
				}
				count++
				return count == c.n
			}})
			before := fileMap(store)
			r := repair(t, store, o, RepairOptions{})
			var pe *fs.PathError
			if !errors.As(r.err, &pe) || !errors.Is(r.err, syscall.EIO) || !r.plan.Empty() {
				t.Fatalf("Apply: %v, plan %+v, want an error of the OS and nothing to drop", r.err, r.plan)
			}
			if after := fileMap(store); after[target] != before[target] {
				t.Errorf("%s changed", target)
			}
			db := reopen(t, store, o)
			if got := db.Recovery(); got.Generation != 1 {
				t.Errorf("the store opens in %+v, want the generation 1", got)
			}
			if got := stateOf(t, db); got != want1 {
				t.Errorf("the state:\n%s\nwant\n%s", got, want1)
			}
			closeDB(t, db)
			if r := repair(t, store, o, RepairOptions{}); r.err != nil || r.res.Dropped != 0 {
				t.Fatalf("the second Apply: %v, %+v", r.err, r.res)
			}
			checkFilesVersion(t, store, 2)
			checkProblems(t, store, inspect(t, store, o))
		})
	}
}

// TestRepairObjectFilePass: a repair looks at the files of the objects, to write the previous version again, only if the
// program reads a previous version: at the production version 1 it makes no lstat, open or read under objects/, and from
// version 2 on it does, and writes every file again.
func TestRepairObjectFilePass(t *testing.T) {
	ctx := context.Background()
	o := fuzzOptions
	v1, _, _, _ := previousVersionStores(t, o)
	looks := func(store *simfs.FS) int {
		t.Helper()
		var n int
		err := Salvage(ctx, store, o, func(s *Salvager) error {
			ops := recordOps(store)
			if _, err := s.Apply(ctx, RepairOptions{}); err != nil {
				return err
			}
			n = countOps(ops(), func(op simfs.Op) bool {
				return strings.HasPrefix(op.Path, "objects") && (op.Kind == simfs.OpLstat || op.Kind == simfs.OpOpen || op.Kind == simfs.OpRead)
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	t.Run("version 1", func(t *testing.T) {
		store := copyFS(v1)
		if n := looks(store); n != 0 {
			t.Errorf("the repair made %d operations that look at the files of objects", n)
		}
		checkFilesVersion(t, store, 1)
	})
	t.Run("version 2", func(t *testing.T) {
		defer setFormatVersion(2)()
		store := copyFS(v1)
		if n := looks(store); n == 0 {
			t.Error("the repair looked at no file of an object")
		}
		checkFilesVersion(t, store, 2)
	})
}

// TestCompactRetryIsDurable: a compaction that fails after it has written a file again leaves the file renamed over its
// name, and the directory of the file not synced; the next compaction, in the same boot, finds the file written again, and
// must sync its directory as it does for the ones that it writes: a crash that loses the entries of the directories that
// were not synced must leave every file of the store, in a generation of version 2, as version 2.
func TestCompactRetryIsDurable(t *testing.T) {
	ctx := context.Background()
	o := fuzzOptions
	var data [][]byte
	dirs := map[string]bool{}
	for i := 0; len(data) < 4; i++ {
		d := objData(100+i, 150)
		if dir := path.Dir(objName(sha256.Sum256(d))); !dirs[dir] {
			dirs[dir] = true
			data = append(data, d)
		}
	}
	v1, db := newSim(t, o)
	putObjects(t, db, data...)
	closeDB(t, db)
	files := slices.Sorted(maps.Keys(objectBodies(v1)))
	if len(files) != 4 {
		t.Fatalf("the store has the files of objects %v", files)
	}
	withFormatVersion(t, 2)
	store := copyFS(v1)
	maintain(t, store, o, func(m *Maintenance) error {
		store.Inject(simfs.Fault{Err: syscall.EIO, Times: 1, Match: func(op simfs.Op) bool {
			return op.Kind == simfs.OpRead && op.Path == files[1]
		}})
		if err := m.Compact(ctx, Rewrite{}); !errors.Is(err, syscall.EIO) {
			t.Fatalf("the first Compact returned %v", err)
		}
		if got := versionCounts(engineVersions(store), "objects/"); got[2] != 1 || got[1] != 3 {
			t.Fatalf("the files of objects have the versions %v, want one of version 2", got)
		}
		if len(pendingOn(store, files[0])) == 0 {
			t.Fatalf("the file %s that the first Compact wrote again has no change that is not durable: %v", files[0], store.Pending())
		}
		return m.Compact(ctx, Rewrite{})
	})
	crashed := store.Crash(loseAll)
	checkFilesVersion(t, crashed, 2)
	db = reopen(t, crashed, o)
	if err := db.Verify(ctx); err != nil {
		t.Errorf("Verify: %v", err)
	}
	closeDB(t, db)
	checkOpensAtVersion3(t, crashed, o)
}
