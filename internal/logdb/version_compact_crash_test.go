package logdb

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/simfs"
)

// The scenarios of this file compact, with the program of version 2, stores that have files of objects of version 1:
// a store that the program of version 1 made, and one that the program of version 2 wrote to after it.

func rewriteFirst() *update {
	return &update{
		puts:    []keyValue{setKey(1, "k1", value("k1 ", 60)), setKey(1, "k2", "two")},
		objects: [][]byte{objData(1, 80), objData(2, 120), sameDir(2, 150)[0]},
		events:  []string{"base"},
	}
}

func rewriteSecond() *update {
	return &update{
		puts:    []keyValue{setKey(2, "m", "m")},
		objects: [][]byte{objData(3, 110), sameDir(2, 150)[1], objData(4, 99)},
		events:  []string{"base 2"},
	}
}

func rewriteThird() *update {
	return &update{
		puts:    []keyValue{setKey(1, "a", value("a ", 120))},
		objects: [][]byte{objData(5, 130), objData(6, 60), objData(7, 200)},
		events:  []string{"third"},
	}
}

func rewriteAfter() *update {
	return &update{
		puts:    []keyValue{setKey(3, "c", "c1")},
		objects: [][]byte{objData(8, 140), objData(2, 120)},
		events:  []string{"after"},
	}
}

func rewriteScenarios() []upgradeScenario {
	// The second compaction is the one that makes durable what a first one that failed has written: its pass syncs the
	// directories of the files that it finds written again.
	steps := []step{openStep(), {name: "compact", kind: stepCompact}, {name: "compact again", kind: stepCompact},
		updateStep("after", rewriteAfter()), closeStep()}
	return []upgradeScenario{
		{scenario{
			name: "version-1",
			setup: func(t *testing.T, o Options) (*simfs.FS, *model) {
				fsys, m := newBase(t, o, rewriteFirst(), rewriteSecond())
				checkFilesVersion(t, fsys, 1)
				return fsys, m
			},
			steps: steps, covers: []string{"compact:base-end"},
		}, false},
		{scenario{
			name: "both-versions",
			setup: func(t *testing.T, o Options) (*simfs.FS, *model) {
				fsys, m := newBase(t, o, rewriteFirst(), rewriteSecond())
				defer setFormatVersion(2)()
				db, err := Open(fsys, o)
				if err != nil {
					t.Fatal(err)
				}
				third := rewriteThird()
				if err := db.Update(context.Background(), third.run); err != nil {
					t.Fatal(err)
				}
				closeDB(t, db)
				versions := engineVersions(fsys)
				if counts := versionCounts(versions, "objects/"); counts[1] == 0 || counts[2] == 0 {
					t.Fatalf("the files of objects have the versions %v, want both", counts)
				}
				return fsys, m.update(third)
			},
			steps: steps, covers: []string{"compact:base-end"},
		}, false},
	}
}

// rewriteCases makes the stores of every scenario with the engine e, in the placements that have files of objects, before
// the version is raised.
func rewriteCases(t *testing.T, e engine) []upgradePlacement {
	t.Helper()
	var all []upgradePlacement
	for _, pl := range matrixPlacements {
		if pl.p == Inline {
			continue
		}
		o := e.options(matrixOptions(pl.p))
		p := upgradePlacement{name: pl.name}
		for _, sc := range rewriteScenarios() {
			base, m := sc.setup(t, o)
			c := upgradeCase{sc: sc, o: o, base: base, m: m, states: sc.states(m)}
			for _, s := range c.states {
				_ = s.String() // before the cases run in parallel
			}
			p.cases = append(p.cases, c)
		}
		all = append(all, p)
	}
	return all
}

// isRewrite matches the operations of the temporary file of a file of an object, which the compaction writes again.
func isRewrite(op simfs.Op) bool {
	return strings.HasPrefix(op.Path, "objects/") && strings.Contains(op.Path, "/.tmp-")
}

// checkRewriteRun checks that the compaction of the run without a crash has written files of objects again: each of
// them is renamed over the file of the same name, and the directory of every file of an object of the store, the ones
// that were written again and the others, is synced; and that all this comes before the new generation is made.
func checkRewriteRun(t *testing.T, c *upgradeCase, run *cleanRun) {
	t.Helper()
	renames, syncs := 0, 0
	lastPass, firstSegment := -1, -1
	for i, op := range run.ops {
		switch {
		case run.stepOf(op.N) != 1:
		case op.Kind == simfs.OpRename && isRewrite(op):
			renames++
			lastPass = i
		case op.Kind == simfs.OpSyncDir && strings.HasPrefix(op.Path, "objects/"):
			syncs++
			lastPass = i
		case op.Kind == simfs.OpCreate && strings.HasPrefix(op.Path, "log/") && firstSegment < 0:
			firstSegment = i
		}
	}
	files, dirs := 0, map[string]bool{}
	for name, v := range engineVersions(c.base) {
		if strings.HasPrefix(name, "objects/") {
			dirs[path.Dir(name)] = true
			if v == 1 {
				files++
			}
		}
	}
	if renames == 0 || renames != files || syncs != len(dirs) {
		t.Fatalf("the run without a crash writes %d files of objects again and syncs %d directories, the store has %d files of version 1 in %d directories",
			renames, syncs, files, len(dirs))
	}
	if firstSegment < 0 || lastPass > firstSegment {
		t.Fatalf("the pass over the files ends at the operation %d, the first segment of the new generation is made at %d", lastPass, firstSegment)
	}
}

// TestCrashCompactRewrite crashes after each counted operation of a run of Open, Compact, an Update and Close of the
// program of version 2 on a store with files of objects of version 1, and for each crash model of what was not durable
// then: Open must succeed with the state of the steps that returned nil, or that and the step that was running, in the old
// generation or the new one, every object with its data, whichever of its two files it has, and pass Verify; a reader
// finds the same state; an Update after Open is durable; and a second Compact leaves every file of the store, the files of
// objects too, as version 2. A case is TestCrashCompactRewrite/<placement>/<scenario>/k=<crash point>/<model>.
func TestCrashCompactRewrite(t *testing.T) {
	crashCompactRewrite(t, goEngine)
}

func crashCompactRewrite(t *testing.T, e engine) {
	withBaseBytes(t, 400)
	subsets := matrixSize(16, 4, 256)
	wantPoints, _ := rewriteTotals(t)
	all := rewriteCases(t, e)
	withFormatVersion(t, 2)
	var mu sync.Mutex // the cases run in parallel
	points, crashes := 0, 0
	t.Cleanup(func() {
		t.Logf("%s: %d crash points, %d crashes", e.name, points, crashes)
		if !t.Failed() && points != wantPoints {
			t.Errorf("%d crash points, the Go engine's run has %d", points, wantPoints)
		}
	})
	eachUpgrade(t, all, func(t *testing.T, c *upgradeCase) {
		run := runClean(t, &c.sc.scenario, c.base, c.o, c.states[len(c.states)-1])
		checkRewriteRun(t, c, run)
		mu.Lock()
		points += len(run.ops) + 1
		mu.Unlock()
		for k := range len(run.ops) + 1 {
			t.Run(fmt.Sprintf("k=%d", k), func(t *testing.T) {
				t.Parallel()
				fsys := copyFS(c.base)
				fsys.CrashAt(k)
				res := runSteps(fsys, c.o, c.sc.steps, nil)
				want := c.states[res.done:min(res.done+2, len(c.states))]
				running := "none"
				if res.done < len(c.sc.steps) {
					running = fmt.Sprintf("%s, which returned %v", c.sc.steps[res.done].name, res.err)
				}
				pending := fsys.Pending()
				models := crashModels(pending, subsets)
				mu.Lock()
				crashes += len(models)
				mu.Unlock()
				for _, cm := range models {
					t.Run(cm.Name, func(t *testing.T) {
						fail := func(format string, args ...any) {
							t.Helper()
							t.Fatalf("%s\n%s; %d steps returned nil; the step running: %s\nthe model %s:\n%s\nto run it alone: %s",
								fmt.Sprintf(format, args...), "a crash "+pointText(run.ops, k), res.done, running, cm.Name,
								keptText(pending, cm), reproduce(t))
						}
						crashed := fsys.Crash(cm)
						db, err := Open(crashed, c.o)
						if err != nil {
							fail("Open: %v", err)
						}
						defer func() { _ = db.Close() }()
						got, err := checkInvariants(db, want...)
						if err != nil {
							fail("%v\nrecovery: %+v", err, db.Recovery())
						}
						if err := checkReader(fsys.Crash(cm), got); err != nil {
							fail("%v\nrecovery: %+v", err, db.Recovery())
						}
						if err := checkContinues(db, crashed, c.o, got); err != nil {
							fail("%v\nrecovery: %+v", err, db.Recovery())
						}

						second := fsys.Crash(cm)
						again, err := Open(second, c.o)
						if err != nil {
							fail("the second Open: %v", err)
						}
						if err := compactDB(again, Rewrite{}); err != nil {
							_ = again.Close()
							fail("the second Compact: %v", err)
						}
						if _, err := checkInvariants(again, got.compact(Rewrite{})); err != nil {
							_ = again.Close()
							fail("after the second Compact: %v", err)
						}
						if err := again.Close(); err != nil {
							fail("Close after the second Compact: %v", err)
						}
						checkFilesVersion(t, second, 2)
					})
				}
			})
		}
	})
}

// TestFaultCompactRewrite runs each scenario with one fault (faultsFor) at one of its counted operations, as
// TestFaultMatrix does: the compaction fails before its base-end, and leaves the store in the old generation, if a
// write, a creation or a rename of the files that it writes again fails, and an Update after it succeeds; a failed sync
// of one of them or of their directories stops the store; and every crash opens to the state of the steps that have
// succeeded. A case is TestFaultCompactRewrite/<placement>/<scenario>/op=<n>-<kind>/<fault>.
func TestFaultCompactRewrite(t *testing.T) {
	faultCompactRewrite(t, goEngine)
}

func faultCompactRewrite(t *testing.T, e engine) {
	withBaseBytes(t, 400)
	_, wantFaults := rewriteTotals(t)
	all := rewriteCases(t, e)
	withFormatVersion(t, 2)
	var mu sync.Mutex
	faults, stopped, crashes := 0, 0, 0
	t.Cleanup(func() {
		t.Logf("%s: %d faults, %d of them stopped the store; %d crashes after them", e.name, faults, stopped, crashes)
		if !t.Failed() && faults != wantFaults {
			t.Errorf("%d faults, the Go engine's run has %d", faults, wantFaults)
		}
	})
	eachUpgrade(t, all, func(t *testing.T, c *upgradeCase) {
		run := runClean(t, &c.sc.scenario, c.base, c.o, c.states[len(c.states)-1])
		checkRewriteRun(t, c, run)
		for _, op := range run.ops {
			for _, f := range faultsFor(run, op) {
				stops := stopsStore(run, op, f) && c.sc.steps[run.stepOf(op.N)].kind != stepOpen
				mu.Lock()
				faults++
				if stops {
					stopped++
				}
				mu.Unlock()
				t.Run(fmt.Sprintf("op=%d-%v/%s", op.N, op.Kind, f.name), func(t *testing.T) {
					t.Parallel()
					n := runFault(t, &c.sc.scenario, run, c.base, c.o, c.states, op, f, stops)
					mu.Lock()
					crashes += n
					mu.Unlock()
				})
			}
		}
	})
}

// rewriteTotals returns how many crash points and faults the runs of the scenarios of the compaction that writes files
// again have on the Go engine, which the tests of the other engines must have too. Call it before the version is raised.
func rewriteTotals(t *testing.T) (points, faults int) {
	t.Helper()
	all := rewriteCases(t, goEngine)
	defer setFormatVersion(2)()
	for _, p := range all {
		for i := range p.cases {
			c := &p.cases[i]
			run := runClean(t, &c.sc.scenario, c.base, c.o, c.states[len(c.states)-1])
			points += len(run.ops) + 1
			for _, op := range run.ops {
				faults += len(faultsFor(run, op))
			}
		}
	}
	return points, faults
}

// objectTemps returns the names of the temporary files of objects in fsys.
func objectTemps(fsys *simfs.FS) []string {
	var names []string
	fsys.Walk(func(p string, _ []byte) {
		if strings.HasPrefix(p, "objects/") && strings.Contains(p, "/.tmp-") {
			names = append(names, p)
		}
	})
	return names
}

// TestCompactRewriteFailures makes each operation that the compaction adds fail, in the first file that it writes again
// and in the second. A failure of a creation, a write or a rename fails that Compact only, before its base-end: no
// temporary file is left, the store is in the old generation and an Update goes on, and the next Compact, after which the
// fault has gone, leaves every file as version 2. A failed sync of a temporary file or of the directory of the objects
// stops the store, which a crash then opens in the old generation.
func TestCompactRewriteFailures(t *testing.T) {
	compactRewriteFailures(t, goEngine)
}

func compactRewriteFailures(t *testing.T, e engine) {
	ctx := context.Background()
	all := rewriteCases(t, e)
	withFormatVersion(t, 2)
	// nth matches the n-th operation of kind that is, or is on, a temporary file of an object.
	nth := func(kind simfs.OpKind, n int, match func(simfs.Op) bool) func() func(simfs.Op) bool {
		return func() func(simfs.Op) bool {
			count := 0
			return func(op simfs.Op) bool {
				if op.Kind != kind || !match(op) {
					return false
				}
				count++
				return count == n
			}
		}
	}
	objectDir := func(op simfs.Op) bool {
		return strings.HasPrefix(op.Path, "objects/") && strings.Count(op.Path, "/") == 1
	}
	for _, n := range []int{1, 2} {
		failures := []struct {
			name  string
			match func() func(simfs.Op) bool
			err   error
			stops bool
		}{
			{"create-eio", nth(simfs.OpCreate, n, isRewrite), syscall.EIO, false},
			{"create-enospc", nth(simfs.OpCreate, n, isRewrite), syscall.ENOSPC, false},
			{"write-eio", nth(simfs.OpWrite, n, isRewrite), syscall.EIO, false},
			{"write-enospc", nth(simfs.OpWrite, n, isRewrite), syscall.ENOSPC, false},
			{"rename-eio", nth(simfs.OpRename, n, isRewrite), syscall.EIO, false},
			{"rename-enospc", nth(simfs.OpRename, n, isRewrite), syscall.ENOSPC, false},
			{"sync-temp", nth(simfs.OpSync, n, isRewrite), syscall.EIO, true},
			{"syncdir-objects", nth(simfs.OpSyncDir, n, objectDir), syscall.EIO, true},
		}
		for _, p := range all {
			for i := range p.cases {
				c := &p.cases[i]
				for _, f := range failures {
					t.Run(fmt.Sprintf("%s/%s/%s-%d", p.name, c.sc.name, f.name, n), func(t *testing.T) {
						fsys := copyFS(c.base)
						db := reopen(t, fsys, c.o)
						fsys.Inject(simfs.Fault{Match: f.match(), Err: f.err, Times: 1})
						err := (&Maintenance{db: db}).Compact(ctx, Rewrite{})
						if !errors.Is(err, f.err) {
							t.Fatalf("Compact returned %v, want the error of the fault", err)
						}
						if f.stops {
							if !errors.Is(err, ErrFailed) {
								t.Fatalf("Compact returned %v, want ErrFailed", err)
							}
							if again := db.Update(ctx, probe.run); !errors.Is(again, ErrFailed) {
								t.Fatalf("the next Update returned %v, want ErrFailed", again)
							}
							for _, m := range []simfs.Model{keepAll(fsys), loseAll} {
								crashed, err := Open(fsys.Crash(m), c.o)
								if err != nil {
									t.Fatalf("Open after the crash %s: %v", m.Name, err)
								}
								_, err = checkInvariants(crashed, c.m)
								_ = crashed.Close()
								if err != nil {
									t.Errorf("after the crash %s: %v", m.Name, err)
								}
							}
							return
						}
						if errors.Is(err, ErrFailed) {
							t.Fatalf("Compact returned %v, which stops the store", err)
						}
						if temps := objectTemps(fsys); len(temps) != 0 {
							t.Errorf("the failed Compact left %v", temps)
						}
						// The pass is before the new generation: a failure leaves none of its segments.
						for _, name := range logNames(t, fsys) {
							if gen, _, _ := parseSegName(path.Base(name)); gen != 1 {
								t.Errorf("the failed Compact left %s", name)
							}
						}
						if _, err := checkState(db, c.m); err != nil {
							t.Fatalf("after the failed Compact: %v", err)
						}
						if err := db.Update(ctx, probe.run); err != nil {
							t.Fatalf("the Update after the failed Compact: %v", err)
						}
						want := c.m.update(probe)
						// The fault fired once: the next Compact writes the files again.
						if err := (&Maintenance{db: db}).Compact(ctx, Rewrite{}); err != nil {
							t.Fatalf("the next Compact: %v", err)
						}
						closeDB(t, db)
						checkFilesVersion(t, fsys, 2)
						// What the first Compact renamed, the second one has made durable too.
						crashed := fsys.Crash(loseAll)
						checkFilesVersion(t, crashed, 2)
						again := reopen(t, crashed, c.o)
						if _, err := checkInvariants(again, want.compact(Rewrite{})); err != nil {
							t.Fatalf("after Open: %v", err)
						}
					})
				}
			}
		}
	}
}
