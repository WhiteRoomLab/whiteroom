package logdb

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/simfs"
)

// upgradeScenario is a scenario of the first writes that a program of version 2 makes to a store that the program of
// version 1 has made and closed. Its setup runs the program of version 1: call it before the version is raised.
type upgradeScenario struct {
	scenario
	replaces bool // the first Update replaces an empty last segment, instead of rolling over
}

// upgradeOptions are the options of the upgrade matrices: matrixOptions, and checkpoints that only Close writes, so that
// the only sync of the directory of the store that an Update makes is the one of the version step.
func upgradeOptions(p Placement) Options {
	o := matrixOptions(p)
	o.CheckpointBytes = -1
	return o
}

var upgradeBase = &update{
	puts:    []keyValue{setKey(1, "k1", value("k1 ", 60)), setKey(1, "k2", "two")},
	objects: [][]byte{objData(1, 80), objData(2, 120)},
	events:  []string{"base"},
}

var upgradeFirst = &update{
	puts:    []keyValue{setKey(1, "a", value("a1 ", 120)), setKey(2, "b", "b1")},
	objects: [][]byte{objData(10, 60), objData(11, 150)},
	events:  []string{"e1"},
}

var upgradeSecond = &update{
	puts:    []keyValue{setKey(1, "a", value("a2 ", 130)), setKey(3, "c", "c1")},
	deletes: []tableKey{{2, "b"}},
	objects: [][]byte{objData(12, 99), objData(13, 100)},
	events:  []string{"e2"},
}

// checkUpgradeBase checks that fsys is a store of the program of version 1 with segments segments, the last of which
// has a record if and only if records is true.
func checkUpgradeBase(t *testing.T, fsys *simfs.FS, segments int, records bool) {
	t.Helper()
	names := logNames(t, fsys)
	if len(names) != segments {
		t.Fatalf("the store has the segments %v, want %d", names, segments)
	}
	if got := fileSize(t, fsys, names[len(names)-1]) > segHeaderSize; got != records {
		t.Fatalf("the last segment has records: %v, want %v", got, records)
	}
	fsys.Walk(func(p string, _ []byte) {
		if magic, _ := headerOffsets(p); magic != "" && p != "head" {
			if v := fileVersion(t, fsys, p); v != 1 {
				t.Fatalf("%s has the version %d", p, v)
			}
		}
	})
	if v := headVersions(t, fsys); v != [2]uint32{1, 1} {
		t.Fatalf("head has the versions %v", v)
	}
}

var errAfterRollover = errors.New("the Update fails after its rollover")

// emptyLastStore makes a store of the program of version 1 whose last segment, the second, has no record: an Update
// that rolls over and then fails leaves it.
func emptyLastStore(t *testing.T, o Options) (*simfs.FS, *model) {
	t.Helper()
	fsys := simfs.New(simDir)
	fail := false
	o.Hook = func(point string) error {
		if point == "update:written" && fail {
			fail = false
			return errAfterRollover
		}
		return nil
	}
	db, err := Create(fsys, o)
	if err != nil {
		t.Fatal(err)
	}
	first := &update{puts: []keyValue{setKey(1, "big", value("big ", 1500))}, events: []string{"base"}}
	if err := db.Update(context.Background(), first.run); err != nil {
		t.Fatal(err)
	}
	m := newModel().update(first)
	fail = true
	if err := db.Update(context.Background(), (&update{puts: []keyValue{setKey(1, "big", value("big2 ", 900))}}).run); !errors.Is(err, errAfterRollover) {
		t.Fatalf("the Update that fails: %v", err)
	}
	closeDB(t, db)
	checkUpgradeBase(t, fsys, 2, false)
	return fsys, m
}

func upgradeScenarios() []upgradeScenario {
	steps := []step{openStep(), updateStep("first", upgradeFirst), updateStep("second", upgradeSecond), closeStep()}
	return []upgradeScenario{
		{scenario{
			name: "rollover",
			setup: func(t *testing.T, o Options) (*simfs.FS, *model) {
				fsys, m := newBase(t, o, upgradeBase)
				checkUpgradeBase(t, fsys, 1, true)
				return fsys, m
			},
			steps: steps, covers: []string{"segment"},
		}, false},
		{scenario{
			name: "no-commit",
			setup: func(t *testing.T, o Options) (*simfs.FS, *model) {
				fsys, m := newBase(t, o)
				checkUpgradeBase(t, fsys, 1, false)
				return fsys, m
			},
			steps: steps,
		}, true},
		{scenario{name: "empty-last", setup: emptyLastStore, steps: steps}, true},
		{scenario{
			name: "no-commit-compact",
			setup: func(t *testing.T, o Options) (*simfs.FS, *model) {
				fsys, m := newBase(t, o)
				checkUpgradeBase(t, fsys, 1, false)
				return fsys, m
			},
			// Compact replaces the segment of a store that has no commit, and the Updates after it find it replaced.
			steps: []step{openStep(), {name: "compact", kind: stepCompact}, updateStep("first", upgradeFirst),
				updateStep("second", upgradeSecond), closeStep()},
		}, true},
		{scenario{
			name: "repaired-empty",
			setup: func(t *testing.T, o Options) (*simfs.FS, *model) {
				fsys, _ := newBase(t, o)
				if r := repair(t, fsys, o, RepairOptions{}); r.err != nil {
					t.Fatal(r.err)
				}
				checkUpgradeBase(t, fsys, 1, true)
				m := newModel()
				m.gen = 2
				return fsys, m
			},
			// A repair of a store that has no commit makes the generation 2, whose first segment has its base-end, and no
			// commit: Compact makes the generation 3 of it, as of any store.
			steps: []step{openStep(), {name: "compact", kind: stepCompact}, updateStep("first", upgradeFirst),
				updateStep("second", upgradeSecond), closeStep()},
		}, false},
	}
}

// upgradeCase is an upgrade scenario in a placement, with its store of version 1.
type upgradeCase struct {
	sc     upgradeScenario
	o      Options
	base   *simfs.FS
	m      *model
	states []*model
}

type upgradePlacement struct {
	name  string
	cases []upgradeCase
}

// upgradeCases makes the stores of version 1 of every upgrade scenario in every placement with the engine e, before the
// version is raised.
func upgradeCases(t *testing.T, e engine) []upgradePlacement {
	t.Helper()
	var all []upgradePlacement
	for _, pl := range matrixPlacements {
		o := e.options(upgradeOptions(pl.p))
		p := upgradePlacement{name: pl.name}
		for _, sc := range upgradeScenarios() {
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

// eachUpgrade runs f in parallel for each case, in the subtests <placement>/<scenario>.
func eachUpgrade(t *testing.T, all []upgradePlacement, f func(t *testing.T, c *upgradeCase)) {
	t.Helper()
	for _, p := range all {
		t.Run(p.name, func(t *testing.T) {
			t.Parallel()
			for i := range p.cases {
				c := &p.cases[i]
				t.Run(c.sc.name, func(t *testing.T) {
					t.Parallel()
					f(t, c)
				})
			}
		})
	}
}

// checkUpgradeRun checks the counted operations of the run of c without a crash: they make the segment that the first
// Update makes, by a rollover or by the replacement of the empty one, and the other does not happen.
func checkUpgradeRun(t *testing.T, c *upgradeCase, run *cleanRun) {
	t.Helper()
	renames, creates := 0, 0
	for _, op := range run.ops {
		switch {
		case op.Kind == simfs.OpRename && strings.HasPrefix(op.Path, tempSegmentPrefix):
			renames++
		case op.Kind == simfs.OpCreate && strings.HasPrefix(op.Path, "log/"):
			creates++
		}
	}
	wantRenames, wantCreates := 0, 1
	if c.sc.replaces {
		wantRenames, wantCreates = 1, 0
	}
	if renames != wantRenames || creates != wantCreates {
		t.Fatalf("the run without a crash renames %d temporary segments and creates %d segments, want %d and %d",
			renames, creates, wantRenames, wantCreates)
	}
}

// TestCrashUpgradeStep runs each upgrade scenario in each placement and crashes it after each of its counted operations
// (the first Update after the upgrade makes the step to a segment of version 2, by a rollover or by the replacement of an
// empty last segment); then, for each crash model of what was not durable then, Open of version 2 must succeed with the
// state of the steps that returned nil, or that and the step that was running, every object with its data, and pass
// Verify; a reader that opens the crash finds the same state, and an Update after Open is durable without Close. A case is
// TestCrashUpgradeStep/<placement>/<scenario>/k=<crash point>/<model>.
func TestCrashUpgradeStep(t *testing.T) {
	crashUpgradeStep(t, goEngine)
}

func crashUpgradeStep(t *testing.T, e engine) {
	subsets := matrixSize(16, 4, 256)
	all := upgradeCases(t, e)
	withFormatVersion(t, 2)
	var mu sync.Mutex // the cases run in parallel
	points, crashes := 0, 0
	t.Cleanup(func() { t.Logf("%d crash points, %d crashes", points, crashes) })
	eachUpgrade(t, all, func(t *testing.T, c *upgradeCase) {
		run := runClean(t, &c.sc.scenario, c.base, c.o, c.states[len(c.states)-1])
		checkUpgradeRun(t, c, run)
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
						if c.sc.name == "no-commit-compact" {
							// The first segment is the old one or the new one, whole: the replacement is a rename.
							if first := logNames(t, crashed)[0]; fileVersion(t, crashed, first) != 1 && fileVersion(t, crashed, first) != 2 {
								fail("the first segment has the version %d", fileVersion(t, crashed, first))
							}
						}
						if err := checkContinues(db, crashed, c.o, got); err != nil {
							fail("%v\nrecovery: %+v", err, db.Recovery())
						}
					})
				}
			})
		}
	})
}

// upgradeFaults is faultsFor, with the undo faults of a write of a record to a replaced segment matched by the prefix of
// the name: the file of a replaced segment is known by the name of its temporary file, which differs from run to run.
// A run replaces one segment at most, so the prefix names that file only.
func upgradeFaults(c *cleanRun, op simfs.Op) []namedFault {
	faults := faultsFor(c, op)
	for i, f := range faults {
		kind, ok := map[string]simfs.OpKind{"undo-truncate": simfs.OpTruncate, "undo-sync": simfs.OpSync}[f.name]
		if ok && strings.HasPrefix(op.Path, tempSegmentPrefix) {
			faults[i].faults[1].Match = func(o simfs.Op) bool {
				return o.N > op.N && o.Kind == kind && strings.HasPrefix(o.Path, tempSegmentPrefix)
			}
		}
	}
	return faults
}

// upgradeStops reports whether the fault f at op, an operation of the run of the scenario sc, stops the store. It is
// stopsStore, except that the sync of the directory of the store in an Update or a Compact is that of the version step,
// which stops the store: the other ones are those of checkpoints.
func upgradeStops(sc *scenario, c *cleanRun, op simfs.Op, f namedFault) bool {
	kind := sc.steps[c.stepOf(op.N)].kind
	if op.Kind == simfs.OpSyncDir && op.Path == "." && (kind == stepUpdate || kind == stepCompact) {
		return true
	}
	return stopsStore(c, op, f) && kind != stepOpen
}

// TestFaultUpgradeStep runs each upgrade scenario in each placement with one fault (faultsFor) at one of its counted
// operations, as TestFaultMatrix does: the step that the fault hits returns an error or nil, an Update fails with
// ErrFailed if the fault stops the store (a failed sync, which includes the syncs of the version step) and succeeds if
// not, and every crash opens to the state of the steps that have succeeded. A case is
// TestFaultUpgradeStep/<placement>/<scenario>/op=<n>-<kind>/<fault>.
func TestFaultUpgradeStep(t *testing.T) {
	faultUpgradeStep(t, goEngine)
}

func faultUpgradeStep(t *testing.T, e engine) {
	all := upgradeCases(t, e)
	withFormatVersion(t, 2)
	var mu sync.Mutex
	faults, stopped, crashes := 0, 0, 0
	t.Cleanup(func() {
		t.Logf("%d faults, %d of them stopped the store; %d crashes after them", faults, stopped, crashes)
	})
	eachUpgrade(t, all, func(t *testing.T, c *upgradeCase) {
		run := runClean(t, &c.sc.scenario, c.base, c.o, c.states[len(c.states)-1])
		checkUpgradeRun(t, c, run)
		for _, op := range run.ops {
			for _, f := range upgradeFaults(run, op) {
				stops := upgradeStops(&c.sc.scenario, run, op, f)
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

// tempSegments returns the names of the temporary files of segments in fsys.
func tempSegments(fsys *simfs.FS) []string {
	var names []string
	fsys.Walk(func(p string, _ []byte) {
		if strings.HasPrefix(p, tempSegmentPrefix) {
			names = append(names, p)
		}
	})
	return names
}

// TestUpgradeStepFailures makes each operation that the replacement of an empty segment adds fail, in the stores that
// it is made in. A failure before the rename (making, writing and renaming the temporary file) fails that Update only:
// no temporary file is left, the old segment is as it was, the Update can be made again, and the store has it then. A
// failed sync of the temporary file, of log/ or of the directory of the store stops the store.
func TestUpgradeStepFailures(t *testing.T) {
	upgradeStepFailures(t, goEngine)
}

func upgradeStepFailures(t *testing.T, e engine) {
	var bases []*upgradeCase
	for _, p := range upgradeCases(t, e) {
		if p.name != "hybrid" {
			continue
		}
		for i := range p.cases {
			if c := &p.cases[i]; c.sc.replaces && c.sc.name != "no-commit-compact" {
				bases = append(bases, c)
			}
		}
	}
	if len(bases) != 2 {
		t.Fatalf("%d stores of the replacement", len(bases))
	}
	withFormatVersion(t, 2)
	ctx := context.Background()
	temp := func(kind simfs.OpKind) func() func(simfs.Op) bool {
		return func() func(simfs.Op) bool {
			return func(op simfs.Op) bool { return op.Kind == kind && strings.HasPrefix(op.Path, tempSegmentPrefix) }
		}
	}
	// afterRename matches the sync of dir that comes after the rename of the temporary file.
	afterRename := func(dir string) func() func(simfs.Op) bool {
		return func() func(simfs.Op) bool {
			renamed := false
			return func(op simfs.Op) bool {
				if op.Kind == simfs.OpRename && strings.HasPrefix(op.Path, tempSegmentPrefix) {
					renamed = true
				}
				return renamed && op.Kind == simfs.OpSyncDir && op.Path == dir
			}
		}
	}
	failures := []struct {
		name  string
		match func() func(simfs.Op) bool
		err   error
		stops bool
	}{
		{"create-eio", temp(simfs.OpCreate), syscall.EIO, false},
		{"create-enospc", temp(simfs.OpCreate), syscall.ENOSPC, false},
		{"write-eio", temp(simfs.OpWrite), syscall.EIO, false},
		{"write-enospc", temp(simfs.OpWrite), syscall.ENOSPC, false},
		{"rename-eio", temp(simfs.OpRename), syscall.EIO, false},
		{"rename-enospc", temp(simfs.OpRename), syscall.ENOSPC, false},
		{"sync-temp", temp(simfs.OpSync), syscall.EIO, true},
		{"syncdir-log", afterRename("log"), syscall.EIO, true},
		{"syncdir-store", afterRename("."), syscall.EIO, true},
	}
	for _, c := range bases {
		t.Run(c.sc.name, func(t *testing.T) {
			for _, f := range failures {
				t.Run(f.name, func(t *testing.T) {
					fsys := copyFS(c.base)
					db := reopen(t, fsys, c.o)
					before := fileMap(fsys)
					fsys.Inject(simfs.Fault{Match: f.match(), Err: f.err, Times: 1})
					err := db.Update(ctx, upgradeFirst.run)
					if !errors.Is(err, f.err) {
						t.Fatalf("the Update returned %v, want the error of the fault", err)
					}
					if f.stops {
						if !errors.Is(err, ErrFailed) {
							t.Fatalf("the Update returned %v, want ErrFailed", err)
						}
						if again := db.Update(ctx, upgradeSecond.run); !errors.Is(again, ErrFailed) {
							t.Fatalf("the next Update returned %v, want ErrFailed", again)
						}
						return
					}
					if errors.Is(err, ErrFailed) {
						t.Fatalf("the Update returned %v, which stops the store", err)
					}
					if temps := tempSegments(fsys); len(temps) != 0 {
						t.Errorf("the failed Update left %v", temps)
					}
					for _, name := range logNames(t, fsys) {
						if got := string(fileData(t, fsys, name)); got != before[name] {
							t.Errorf("%s changed", name)
						}
					}
					if _, err := checkState(db, c.m); err != nil {
						t.Fatalf("after the failed Update: %v", err)
					}
					// The fault fired once: the Update, made again, goes through the version step.
					if err := db.Update(ctx, upgradeFirst.run); err != nil {
						t.Fatalf("the Update made again: %v", err)
					}
					closeDB(t, db)
					if temps := tempSegments(fsys); len(temps) != 0 {
						t.Errorf("the store has %v", temps)
					}
					again := reopen(t, fsys, c.o)
					if _, err := checkInvariants(again, c.m.update(upgradeFirst)); err != nil {
						t.Fatalf("after Open: %v", err)
					}
					if v := fileVersion(t, fsys, lastSegment(t, fsys)); v != 2 {
						t.Errorf("the last segment has the version %d, want 2", v)
					}
				})
			}
		})
	}
}
