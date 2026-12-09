//go:build linux && cgo && whiteroom_core

package logdb

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/core"
	"github.com/WhiteRoomLab/whiteroom/internal/logdb/simfs"
	"github.com/WhiteRoomLab/whiteroom/internal/logdb/vfs"
)

// The matrices of the engine, on the engine whose write paths are the instructions of the core (core_write_test.go).

func TestCoreCrashMatrix(t *testing.T) {
	crashMatrix(t, coreEngine)
}

func TestCoreKillMatrix(t *testing.T) {
	killMatrix(t, coreEngine)
}

func TestCoreFaultMatrix(t *testing.T) {
	faultMatrix(t, coreEngine)
}

func TestCoreReadFaultsDuringOpen(t *testing.T) {
	readFaultsDuringOpen(t, coreEngine)
}

func TestCoreCrashUpgradeStep(t *testing.T) {
	crashUpgradeStep(t, coreEngine)
}

func TestCoreFaultUpgradeStep(t *testing.T) {
	faultUpgradeStep(t, coreEngine)
}

func TestCoreUpgradeStepFailures(t *testing.T) {
	upgradeStepFailures(t, coreEngine)
}

func TestCoreWritersWriteTheVersion(t *testing.T) {
	writersWriteTheVersion(t, coreEngine)
}

// The compaction that writes the files of objects again, on the engine of the core: it has as many crash points and faults
// as the Go engine's (the tests check it).

func TestCoreCrashCompactRewrite(t *testing.T) {
	crashCompactRewrite(t, compactSeeing(t, "compact create objtemp", "compact rename objtemp", "compact syncdir objdir",
		"compact create genseg", "compact switch genseg", "compact done"))
}

func TestCoreFaultCompactRewrite(t *testing.T) {
	faultCompactRewrite(t, compactSeeing(t, "compact create objtemp", "compact rename objtemp", "compact syncdir objdir",
		"compact create genseg", "compact switch genseg", "compact done", "compact stop"))
}

func TestCoreCompactRewriteFailures(t *testing.T) {
	compactRewriteFailures(t, compactSeeing(t, "compact create objtemp", "compact write objtemp data", "compact rename objtemp",
		"compact remove objtemp (ignored)", "compact stop", "compact fail"))
}

// compactSeeing returns the core engine that counts the instructions that it gives, and checks, once the test and its
// subtests have ended, that it has given each of the instructions of a compaction that wants.
func compactSeeing(t *testing.T, wants ...string) engine {
	tally := new(instrTally)
	t.Cleanup(func() {
		if t.Failed() {
			return
		}
		for _, want := range wants {
			if tally.n[want] == 0 {
				t.Errorf("the cases make the core give no instruction %q", want)
			}
		}
	})
	return coreEngineSeeing(tally.seen)
}

// The checkpoint, which stops once the writer has stopped, on the engine of the core: the three tests of the Go engine.

func TestCoreCheckpointStopsAfterFailedSync(t *testing.T) {
	coreCheckpointStops(t, checkpointStopsAfterFailedSync, []string{"checkpoint stop"},
		[]string{"checkpoint remove ckptemp (ignored)"})
}

func TestCoreCheckpointStopsAtEachOperation(t *testing.T) {
	// A stop between the writes of the body fails the body instruction, which Go's writer of the body makes: a Fail.
	coreCheckpointStops(t, checkpointStopsAtEachOperation, []string{"checkpoint stop", "checkpoint close ckptemp (ignored)",
		"checkpoint fail", "checkpoint done", "checkpoint point ckpsynced", "checkpoint point ckprenamed (ignored)"},
		[]string{"checkpoint remove ckptemp (ignored)"})
}

func TestCoreCheckpointFailureAfterStop(t *testing.T) {
	coreCheckpointStops(t, checkpointFailureAfterStop, []string{"checkpoint fail", "checkpoint close ckptemp (ignored)"},
		[]string{"checkpoint remove ckptemp (ignored)", "checkpoint stop"})
}

func TestCoreCheckpointStopRacesUpdate(t *testing.T) {
	coreCheckpointStops(t, checkpointStopRacesUpdate, nil, []string{"checkpoint remove ckptemp (ignored)"})
}

// coreCheckpointStops runs a test of the stop of a checkpoint on the core engine, and checks that the core gave the
// instructions of want, and none of those of unwanted: a stop leaves the temporary file, and ends the checkpoint with a
// stop where nothing failed.
func coreCheckpointStops(t *testing.T, run func(*testing.T, engine), want, unwanted []string) {
	tally := new(instrTally)
	run(t, coreEngineSeeing(tally.seen))
	if t.Failed() {
		return
	}
	tally.mu.Lock()
	defer tally.mu.Unlock()
	for _, k := range want {
		if tally.n[k] == 0 {
			t.Errorf("the core gave no instruction %q", k)
		}
	}
	for _, k := range unwanted {
		if tally.n[k] != 0 {
			t.Errorf("the core gave the instruction %q %d times", k, tally.n[k])
		}
	}
}

// TestCoreCommitSeesTheStop checks that the core is told whether the engine has stopped: a commit that a store that has
// failed is given (Update does not give it one) ends at once with the failure, and writes nothing. The Go driver does not
// look, so this is the core's own.
func TestCoreCommitSeesTheStop(t *testing.T) {
	fsys, db := newSim(t, coreEngine.options(Options{CheckpointBytes: -1}))
	putKey(t, db, 1, "a", "1")
	record := recordOps(fsys)
	before := fileMap(fsys)
	stopped := db.fail(errors.New("planted"))
	if !errors.Is(stopped, ErrFailed) {
		t.Fatalf("fail returned %v", stopped)
	}
	tx := &Tx{db: db, rd: &db.reader, st: db.cur.Load(), write: true, owner: new(owner)}
	if err := tx.run(putF(1, "b", "2")); err != nil {
		t.Fatal(err)
	}
	if err := db.writer().commit(tx); !errors.Is(err, db.failed) {
		t.Errorf("the commit returned %v, want the failure %v", err, db.failed)
	}
	for _, op := range record() {
		if op.N > 0 {
			t.Errorf("the commit of a store that has stopped made the operation %v", op)
		}
	}
	checkFilesUnchanged(t, fsys, before)
	if got := seqOf(t, db); got != 1 {
		t.Errorf("the sequence is %d, want 1", got)
	}
}

// TestCoreCheckpointCallers checks that each way to write a checkpoint goes through the context of the core: the
// automatic one, Checkpoint, the end of a compaction, and Close, which also ends with the head that the writer's context
// writes.
func TestCoreCheckpointCallers(t *testing.T) {
	tally := new(instrTally)
	count := func(k string) int {
		tally.mu.Lock()
		defer tally.mu.Unlock()
		return tally.n[k]
	}
	_, db := newSim(t, coreEngineSeeing(tally.seen).options(Options{CheckpointBytes: 300, SyncCheckpoints: true}))
	for _, c := range []struct {
		name  string
		do    func() error
		dones int  // checkpoints that it writes
		head  bool // Close's head
	}{
		{"an Update that makes an automatic checkpoint", func() error {
			return db.Update(context.Background(), putF(1, "a", strings.Repeat("v", 400)))
		}, 1, false},
		{"an Update", func() error { return db.Update(context.Background(), putF(1, "b", "2")) }, 0, false},
		{"Checkpoint", db.Checkpoint, 1, false},
		{"Checkpoint of the same state", db.Checkpoint, 0, false},
		{"compaction", func() error { return compactDB(db, Rewrite{}) }, 1, false},
		{"an Update before Close", func() error { return db.Update(context.Background(), putF(1, "c", "3")) }, 0, false},
		{"Close", db.Close, 1, true},
	} {
		dones, heads := count("checkpoint done"), count("close headwrite head")
		if err := c.do(); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := count("checkpoint done") - dones; got != c.dones {
			t.Errorf("%s: %d checkpoints through the core, want %d", c.name, got, c.dones)
		}
		if got := count("close headwrite head") - heads; got != btoi(c.head) {
			t.Errorf("%s: %d heads of Close through the core, want %d", c.name, got, btoi(c.head))
		}
	}
}

// TestCoreSameFilesMaintenance makes a store with each of the engines, from Create on: Updates with rows, objects and
// events, checkpoints, two compactions, a collection and a Close; then it copies the store with Backup, and with the
// Go engine, and finds no difference in the files of the store, of the copies, or in the operations.
func TestCoreSameFilesMaintenance(t *testing.T) {
	withBaseBytes(t, 400)
	e := compactSeeing(t, "compact want frame", "compact create genseg", "compact write genseg baseframe", "compact switch genseg",
		"compact publish", "compact checkpoint", "compact want old", "compact remove oldseg", "compact done")
	for _, pl := range matrixPlacements {
		t.Run(pl.name, func(t *testing.T) {
			o := matrixOptions(pl.p)
			k := &engineCase{name: "maintenance", run: maintenanceRun}
			want := observeCase(t, goEngine, o, simfs.New(simDir), k)
			got := observeCase(t, e, o, simfs.New(simDir), k)
			if d := diffStages(want, got); d != "" {
				t.Fatal(d)
			}
			if len(want[0].steps) < 30 || !strings.Contains(strings.Join(want[0].steps, "\n"), "backup: <nil>") ||
				!strings.Contains(strings.Join(want[0].steps, "\n"), "the copies are the same: true") ||
				!strings.Contains(strings.Join(want[0].steps, "\n"), "the copy has a checkpoint: true") {
				t.Fatalf("the run is not what the test means: %q", want[0].steps)
			}
		})
	}
}

// maintenanceRun is the run of TestCoreSameFilesMaintenance. The copy that Backup makes, with the impl of the run, is
// compared with one that the Go engine makes.
func maintenanceRun(tr *tracker, o Options) []string {
	ctx := context.Background()
	var texts []string
	note := func(what string, err error) { texts = append(texts, fmt.Sprintf("%s: %v", what, err)) }
	db, err := Create(tr.fs(), o)
	note("create", err)
	if err != nil {
		return texts
	}
	updates := func(from, to int) {
		for i := from; i < to; i++ {
			u := &update{
				puts: []keyValue{{tableKey{1, fmt.Sprintf("k%03d", i)}, strings.Repeat("v", 20+i%7*30)},
					{tableKey{2, "same"}, fmt.Sprint(i)}},
				objects: [][]byte{[]byte(strings.Repeat(string(rune('a'+i%26)), 40+i%5*40))},
				events:  []string{fmt.Sprintf("event %d", i)},
			}
			if i%4 == 3 {
				u.deletes = []tableKey{{1, fmt.Sprintf("k%03d", i-2)}}
			}
			note(fmt.Sprintf("update %d", i), db.Update(ctx, u.run))
		}
	}
	m := &Maintenance{db: db}
	updates(0, 14)
	note("checkpoint", db.Checkpoint())
	note("compact", m.Compact(ctx, Rewrite{}))
	updates(14, 22)
	note("compact again", m.Compact(ctx, Rewrite{
		Value: func(table uint32, key, value []byte) ([]byte, bool) {
			return bytes.ToUpper(value), key[len(key)-1] != '5'
		},
		Event: func(e Event) ([]byte, bool) { return append([]byte("rewritten "), e.Data...), e.Number%3 != 0 },
	}))
	updates(22, 26)
	_, err = m.CollectGarbage(ctx)
	note("gc", err)
	note("close", db.Close())
	gdb, err := Open(tr.fs(), goEngine.options(Options{}))
	note("open by the Go engine", err)
	if err != nil {
		return texts
	}
	byGo := simfs.New("/backup")
	note("copy by the Go engine", gdb.copyTo(ctx, byGo, gdb.cur.Load()))
	note("close by the Go engine", gdb.Close())
	dst := simfs.New("/backup")
	bo := Options{}
	bo.impl = o.impl
	bdb, err := Open(tr.fs(), bo)
	note("open for the backup", err)
	if err != nil {
		return texts
	}
	_, err = bdb.Backup(ctx, dst, nil)
	note("backup", err)
	note("close after the backup", bdb.Close())
	a, b := fileMap(dst), fileMap(byGo)
	for _, name := range slices.Sorted(maps.Keys(a)) {
		texts = append(texts, fmt.Sprintf("%s: %x", name, sha256.Sum256([]byte(a[name]))))
	}
	texts = append(texts, fmt.Sprintf("the copies are the same: %v", diffTree("copies", a, b) == ""),
		fmt.Sprintf("the copy has a checkpoint: %v", slices.ContainsFunc(slices.Collect(maps.Keys(a)), func(p string) bool {
			return p == "checkpoint"
		})))
	return texts
}

// TestCoreSameFilesLargeCheckpoint checkpoints a store whose rows have values of 100 KiB, which Go writes as writes of
// their own, and finds no difference in the files or in the counted operations of the engines.
func TestCoreSameFilesLargeCheckpoint(t *testing.T) {
	o := Options{CheckpointBytes: -1}
	k := &engineCase{name: "large values", run: func(tr *tracker, o Options) []string {
		ctx := context.Background()
		var texts []string
		note := func(what string, err error) { texts = append(texts, fmt.Sprintf("%s: %v", what, err)) }
		db, err := Create(tr.fs(), o)
		note("create", err)
		if err != nil {
			return texts
		}
		for i := range 4 {
			big := func(tx *Tx) error {
				for j := range 3 {
					if err := tx.Put(uint32(1+i%2), fmt.Appendf(nil, "key %d %d", i, j),
						bytes.Repeat([]byte{byte('a' + i + j)}, 100<<10+j*1000)); err != nil {
						return err
					}
				}
				return tx.Put(3, []byte("small"), []byte("value"))
			}
			note(fmt.Sprintf("update %d", i), db.Update(ctx, big))
			note(fmt.Sprintf("checkpoint %d", i), db.Checkpoint())
		}
		note("close", db.Close())
		return texts
	}}
	want := observeCase(t, goEngine, o, simfs.New(simDir), k)
	got := observeCase(t, coreEngine, o, simfs.New(simDir), k)
	if d := diffStages(want, got); d != "" {
		t.Fatal(d)
	}
	if len(want[0].ops) < 20 {
		t.Fatalf("the run is not what the test means: %d operations", len(want[0].ops))
	}
}

// TestCoreSegmentLimits runs the engines with each limit of the size of a segment, in a range that has every boundary of
// the decision to go on in a new segment.
func TestCoreSegmentLimits(t *testing.T) {
	compareSegmentLimits(t, goEngine, coreEngine)
}

// instrTally counts the instructions of the core that a run does, by the operation and what the instruction is, and the
// ends of the operations, by what has failed or been aborted before.
type instrTally struct {
	mu    sync.Mutex
	n     map[string]int
	exits map[string]int
	trail [len(runModes)][]string // by operation: what has failed or been aborted in the one that runs
}

var runModes = [...]string{"open", "commit", "close", "checkpoint", "compact"}

func instrKey(mode runMode, ins core.Instr) string {
	kinds := [...]string{"none", "create", "write", "sync", "close", "rename", "remove", "truncate", "mkdir", "syncdir",
		"headwrite", "headsync", "point", "switch", "publish", "done", "fail", "stop", "mark", "checkpoint", "want"}
	roles := [...]string{"", "objtemp", "objdir", "objects", "curseg", "newseg", "segtemp", "tornseg", "log", "root", "head",
		"ckptemp", "otherseg", "genseg", "oldseg"}
	whats := [...]string{"", "data", "header", "frame", "ckpbody", "ckpheader", "baseframe"}
	points := [...]string{"", "objects", "written", "synced", "published", "ckpsynced", "ckprenamed", "ckpdone", "base", "baseend",
		"compckp", "delete"}
	parts := []string{runModes[mode], kinds[ins.Kind]}
	if ins.Kind == core.InstrWant {
		parts = append(parts, [...]string{"object", "dir", "frame", "end", "old"}[ins.Index])
	}
	if ins.Role != core.RoleNone {
		parts = append(parts, roles[ins.Role])
	}
	if ins.What != core.WhatNone {
		parts = append(parts, whats[ins.What])
	}
	if ins.Point != core.PointNone {
		parts = append(parts, points[ins.Point])
	}
	key := strings.Join(parts, " ")
	if ins.Ignore {
		key += " (ignored)"
	}
	return key
}

func (c *instrTally) seen(mode runMode, ins core.Instr, out core.Outcome) {
	key := instrKey(mode, ins)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.n == nil {
		c.n, c.exits = map[string]int{}, map[string]int{}
	}
	c.n[key]++
	if k := ins.Kind; k == core.InstrDone || k == core.InstrFail || k == core.InstrStop {
		if trail := c.trail[mode]; len(trail) > 0 {
			key += " after " + strings.Join(trail, ", ")
		}
		c.exits[key]++
		c.trail[mode] = nil
	} else if out != core.OutcomeOK {
		c.trail[mode] = append(c.trail[mode], key+" => "+[...]string{"ok", "failed", "aborted"}[out])
	}
}

// TestCoreSameFiles runs the cases of the crash and fault matrices, and the cases in which the hook of a commit fails, on
// the Go engine and on the core engine, and finds no difference in the counted operations, the hook points, the errors,
// the counts of the store, the opens, the Closes and the modes of the files, or the files. It also checks that the cases
// make the core give every instruction of the write order, and every end that is not a failure of one instruction.
func TestCoreSameFiles(t *testing.T) {
	tally := new(instrTally)
	e := coreEngineSeeing(tally.seen)
	compareEngines(t, goEngine, e)
	compareHookAborts(t, goEngine, e)
	compareCloseFails(t, goEngine, e)
	compareCheckpointStops(t, goEngine, e)
	keys := slices.Sorted(maps.Keys(tally.n))
	t.Logf("%d different instructions", len(keys))
	for _, k := range keys {
		t.Logf("%7d %s", tally.n[k], k)
	}
	exits := slices.Sorted(maps.Keys(tally.exits))
	t.Logf("%d different ends", len(exits))
	for _, k := range exits {
		t.Logf("%7d %s", tally.exits[k], k)
	}
	if t.Failed() {
		return
	}
	for _, want := range []string{
		"open remove tornseg", "open truncate curseg", "open sync curseg", "open syncdir log", "open publish",
		"open headwrite head (ignored)", "open done", "open fail", "open stop",
		"commit mkdir objdir", "commit create objtemp", "commit write objtemp data", "commit sync objtemp",
		"commit close objtemp", "commit rename objtemp", "commit syncdir objects", "commit syncdir objdir",
		"commit point objects", "commit create newseg", "commit write newseg header", "commit sync newseg",
		"commit syncdir log", "commit switch newseg", "commit create segtemp", "commit write segtemp header",
		"commit sync segtemp", "commit rename segtemp", "commit switch segtemp", "commit syncdir root",
		"commit write curseg frame", "commit point written", "commit sync curseg", "commit point synced (ignored)",
		"commit publish", "commit point published (ignored)", "commit headwrite head (ignored)", "commit done", "commit fail",
		"commit stop", "commit truncate curseg", "commit close objtemp (ignored)", "commit remove objtemp (ignored)",
		"commit close newseg (ignored)", "commit remove newseg (ignored)", "commit close segtemp (ignored)",
		"commit remove segtemp (ignored)", "close headwrite head", "close headsync head", "close done", "close fail",
		"checkpoint create ckptemp", "checkpoint write ckptemp ckpbody", "checkpoint write ckptemp ckpheader",
		"checkpoint sync ckptemp", "checkpoint close ckptemp", "checkpoint point ckpsynced", "checkpoint rename ckptemp",
		"checkpoint point ckprenamed (ignored)", "checkpoint syncdir root", "checkpoint mark",
		"checkpoint point ckpdone (ignored)", "checkpoint done", "checkpoint close ckptemp (ignored)",
		"checkpoint remove ckptemp (ignored)", "checkpoint fail", "checkpoint stop",
	} {
		if tally.n[want] == 0 {
			t.Errorf("the cases make the core give no instruction %q", want)
		}
	}
	// The ends that the instructions alone do not show: the undo of a record whose hook has aborted fails, and a checkpoint stops.
	for _, want := range []string{
		"commit stop after commit point written => aborted, commit truncate curseg => failed",
		"commit stop after commit point written => aborted, commit sync curseg => failed",
		"checkpoint stop",
	} {
		if tally.exits[want] == 0 {
			t.Errorf("the cases make the core end no operation in the way %q", want)
		}
	}
}

var errHookAborts = errors.New("the hook aborts")

// hookAt is a call of the hook of a commit or of a checkpoint: its point, how many calls of the same point came before it
// in the run, and the step that made it.
type hookAt struct {
	point string
	nth   int
	step  int
}

// hookCalls returns the calls of the hooks of commits and of checkpoints that a run of steps from base makes, with the Go
// engine.
func hookCalls(base *simfs.FS, o Options, steps []step) []hookAt {
	var calls []hookAt
	counts := map[string]int{}
	cur := 0
	o.Hook = func(p string) error {
		if strings.HasPrefix(p, "update:") || strings.HasPrefix(p, "checkpoint:") {
			calls = append(calls, hookAt{p, counts[p], cur})
			counts[p]++
		}
		return nil
	}
	_ = runSteps(copyFS(base), o, steps, func(i int) { cur = i })
	return calls
}

// abortAt returns the maker of the hook that fails at the call h.
func abortAt(h hookAt) func(*tracker) func(string) error {
	return func(*tracker) func(string) error {
		seen := 0
		return func(p string) error {
			if p != h.point {
				return nil
			}
			seen++
			if seen == h.nth+1 {
				return errHookAborts
			}
			return nil
		}
	}
}

// undoFails returns the maker of the hook that fails at the call h of update:written, and then makes the next operation
// of kind on a segment fail: the truncate or the sync of the undo of the record, which stops the store. The segment is one
// of the log, or the file of a replaced one, which keeps the name of its temporary file. hit, if not nil, is called with
// whether that is a replacement for each operation that fails.
func undoFails(h hookAt, kind simfs.OpKind, hit func(replaced bool)) func(*tracker) func(string) error {
	return func(tr *tracker) func(string) error {
		abort := abortAt(h)(tr)
		return func(p string) error {
			err := abort(p)
			if err != nil {
				tr.fsys.Inject(simfs.Fault{Err: syscall.EIO, Times: 1, Match: func(op simfs.Op) bool {
					replaced := strings.HasPrefix(op.Path, tempSegmentPrefix)
					if op.Kind != kind || !replaced && !strings.HasPrefix(op.Path, "log/") {
						return false
					}
					if hit != nil {
						hit(replaced)
					}
					return true
				}})
			}
			return err
		}
	}
}

// compareScenarios runs the engines a and b on the cases that plan makes for each scenario of the matrices and of the
// upgrade steps, in each placement, and fails at the first difference. A case that has what in its description is one of
// those that it counts. It runs every every-th case (the matrices do so with -race). It does not run in parallel
// with other tests.
func compareScenarios(t *testing.T, a, b engine, what string, every int, plan func(sc *scenario, base *simfs.FS, o Options) []*engineCase) {
	c := &comparison{a: a, b: b, every: every, cases: map[string]int{}}
	t.Cleanup(func() {
		t.Logf("%s and %s: %d of %d cases with %s (every %d); %d operations compared", a.name, b.name, c.cases[what], c.n,
			what, c.every, c.ops)
	})
	cases := func(t *testing.T, sc *scenario, base *simfs.FS, o Options) {
		for _, k := range plan(sc, base, o) {
			c.n++
			if c.n%c.every != 0 || c.failed {
				continue
			}
			if !t.Run(k.name, func(t *testing.T) { c.compare(t, k, base, o) }) {
				c.failed = true
				return
			}
			c.cases[what]++
		}
	}
	t.Run("matrix", func(t *testing.T) {
		withBaseBytes(t, 400)
		for _, pl := range matrixPlacements {
			t.Run(pl.name, func(t *testing.T) {
				o := matrixOptions(pl.p)
				for _, sc := range matrixScenarios() {
					t.Run(sc.name, func(t *testing.T) {
						base, _ := sc.setup(t, o)
						cases(t, &sc, base, o)
					})
				}
			})
		}
	})
	if c.failed {
		return
	}
	t.Run("upgrade", func(t *testing.T) {
		all := upgradeCases(t, a)
		withFormatVersion(t, 2)
		for _, p := range all {
			t.Run(p.name, func(t *testing.T) {
				for i := range p.cases {
					uc := &p.cases[i]
					t.Run(uc.sc.name, func(t *testing.T) { cases(t, &uc.sc.scenario, uc.base, uc.o) })
				}
			})
		}
	})
}

// compareHookAborts runs the engines with an error of the hook of a commit or of a checkpoint, at each of its calls: the
// commit fails at update:objects and at update:written, and the checkpoint at checkpoint:synced, and the others cannot
// fail them. A step goes on after the failure. It also fails the truncate, and then the sync, of the undo of a record
// that update:written aborts, in the segments of the log and in the replacements of an empty one.
func compareHookAborts(t *testing.T, a, b engine) {
	t.Run("hooks", func(t *testing.T) {
		compareScenarios(t, a, b, "a hook that fails", matrixSize(1, 4, 1), func(sc *scenario, base *simfs.FS, o Options) []*engineCase {
			var cases []*engineCase
			for _, h := range hookCalls(base, o, sc.steps) {
				cases = append(cases, &engineCase{name: fmt.Sprintf("%s#%d", h.point, h.nth), hook: abortAt(h),
					run: runThrough(sc.steps, h.step, false)})
			}
			return cases
		})
	})
	t.Run("undos", func(t *testing.T) {
		kinds := [...]simfs.OpKind{simfs.OpTruncate, simfs.OpSync}
		var hits [len(kinds)][2]atomic.Int64 // by the kind of the operation, and whether the segment is a replacement
		// All of them, with -race too: they are few, and every fourth of pairs of them would be the same one of each.
		compareScenarios(t, a, b, "an aborted record whose undo fails", 1, func(sc *scenario, base *simfs.FS, o Options) []*engineCase {
			var cases []*engineCase
			for _, h := range hookCalls(base, o, sc.steps) {
				if h.point != "update:written" {
					continue
				}
				for i, kind := range kinds {
					cases = append(cases, &engineCase{name: fmt.Sprintf("%s#%d/undo-%v", h.point, h.nth, kind),
						hook: undoFails(h, kind, func(replaced bool) { hits[i][btoi(replaced)].Add(1) }),
						run:  runThrough(sc.steps, h.step, false)})
				}
			}
			return cases
		})
		if t.Failed() {
			return
		}
		for i, kind := range kinds {
			for r := range hits[i] {
				if hits[i][r].Load() == 0 {
					t.Errorf("no %v of the undo of a record fails in a segment with replacement %v", kind, r == 1)
				}
			}
		}
	})
}

// closeFailFS is an FS whose n-th Close of a file that OpenFile has made fails, after it has closed the file: the
// matrices cannot fail a Close, which simfs does not count.
type closeFailFS struct {
	vfs.FS
	n     int64
	calls *atomic.Int64
}

type closeFailFile struct {
	vfs.File
	fsys closeFailFS
}

func (f closeFailFS) OpenFile(name string, flag int, perm fs.FileMode) (vfs.File, error) {
	file, err := f.FS.OpenFile(name, flag, perm)
	if err != nil {
		return file, err
	}
	return closeFailFile{file, f}, nil
}

func (f closeFailFile) Close() error {
	err := f.File.Close()
	if f.fsys.calls.Add(1) == f.fsys.n+1 {
		err = errors.Join(err, errCloseFails)
	}
	return err
}

var errCloseFails = errors.New("the Close fails")

// runCloseFails runs the steps as runPlain does, on an FS whose n-th Close fails.
func runCloseFails(steps []step, n int64) func(tr *tracker, o Options) []string {
	return func(tr *tracker, o Options) []string {
		fsys := closeFailFS{FS: tr.fs(), n: n, calls: new(atomic.Int64)}
		var stats string
		res := runStepsEnding(fsys, o, steps, nil, func(db *DB) { stats = statsText(db) })
		return []string{fmt.Sprintf("%d steps done, then:\n%v", res.done, res.err), stats}
	}
}

// closeCount returns how many Closes of files that the writer has opened a run of steps from base makes.
func closeCount(base *simfs.FS, o Options, steps []step) int64 {
	fsys := closeFailFS{FS: copyFS(base), n: -1, calls: new(atomic.Int64)}
	_ = runSteps(fsys, o, steps, nil)
	return fsys.calls.Load()
}

// compareCloseFails runs the engines on stores in which the n-th Close of a file that the writer has opened fails, for
// each Close that a run makes.
func compareCloseFails(t *testing.T, a, b engine) {
	t.Run("closes", func(t *testing.T) {
		compareScenarios(t, a, b, "a Close that fails", matrixSize(1, 4, 1), func(sc *scenario, base *simfs.FS, o Options) []*engineCase {
			var cases []*engineCase
			for n := range closeCount(base, o, sc.steps) {
				cases = append(cases, &engineCase{name: fmt.Sprintf("close=%d", n), run: runCloseFails(sc.steps, n)})
			}
			return cases
		})
	})
}

// compareSegmentLimits runs the engines with each limit of the size of a segment in a range in which each of the Updates
// of a run goes in the segment, or in a new one, or comes just to its end: on a store that has a record, and on a store
// of version 1 that has none, whose only segment Compact replaces, so that the first Update finds a segment without a
// record, in which a record that does not fit goes all the same.
func compareSegmentLimits(t *testing.T, a, b engine) {
	o := Options{CheckpointBytes: -1, SyncCheckpoints: true}
	updates := []step{
		updateStep("1", &update{puts: []keyValue{setKey(1, "a", value("a ", 70))}}),
		updateStep("2", &update{puts: []keyValue{setKey(1, "b", value("b ", 50)), setKey(2, "c", "c")}, events: []string{"e"}}),
		updateStep("3", &update{puts: []keyValue{setKey(1, "d", value("d ", 90))}}),
		closeStep()}
	records, _ := newBase(t, o, &update{puts: []keyValue{setKey(1, "base", value("base ", 40))}})
	empty, _ := newBase(t, o)
	c := &comparison{a: a, b: b, every: 1, cases: map[string]int{}}
	limits := 0
	for _, s := range []struct {
		name    string
		base    *simfs.FS
		steps   []step
		upgrade bool // the run is of version 2, on a store of version 1
	}{
		{"records", records, append([]step{openStep()}, updates...), false},
		{"compacted", empty, append([]step{openStep(), {name: "compact", kind: stepCompact}}, updates...), true},
	} {
		t.Run(s.name, func(t *testing.T) {
			if s.upgrade {
				withFormatVersion(t, 2)
			}
			for limit := int64(100); limit <= 640; limit++ {
				o.SegmentBytes = limit
				k := &engineCase{name: fmt.Sprintf("limit=%d", limit), run: runPlain(s.steps)}
				if !t.Run(k.name, func(t *testing.T) { c.compare(t, k, s.base, o) }) {
					return
				}
				limits++
			}
		})
	}
	t.Logf("%s and %s: %d limits of the size of a segment; %d operations compared", a.name, b.name, limits, c.ops)
}

// recordClean runs steps from base with the Go engine, and returns the counted operations of the run, and what the fault
// cases need of it.
func recordClean(base *simfs.FS, o Options, steps []step) *cleanRun {
	fsys := copyFS(base)
	c := &cleanRun{written: map[int]bool{}}
	o.Hook = func(p string) error {
		if p == "compact:base-end" {
			c.ends = append(c.ends, fsys.Counted())
		}
		if p == "update:written" {
			c.written[fsys.Counted()] = true
		}
		return nil
	}
	record := recordOps(fsys)
	_ = runSteps(fsys, o, steps, func(int) { c.starts = append(c.starts, fsys.Counted()) })
	for _, op := range record() {
		if op.N > 0 {
			c.ops = append(c.ops, op)
		}
	}
	return c
}

// writeProgram makes the steps of a run from prog, which is pairs of bytes: an operation and its argument. An operation
// puts a key, deletes one, puts an object (of a size around the threshold of Hybrid, 100), appends an event, or puts a
// large value, in the Update that goes on; or it ends the Update, and is followed, by choice, by a Checkpoint or a
// Compact. The Update that has no operation is the Update without ops.
func writeProgram(prog []byte) []step {
	putSizes := [...]int{3, 40, 120, 300, 700, 1500}
	objSizes := [...]int{1, 60, 99, 100, 101, 150, 400, 1200}
	eventSizes := [...]int{0, 5, 80}
	steps := []step{openStep()}
	u := new(update)
	n := 0
	end := func() {
		steps = append(steps, updateStep(fmt.Sprintf("update %d", n), u))
		n++
		u = new(update)
	}
	for i := 0; i+1 < len(prog) && n < 8; i += 2 {
		arg := int(prog[i+1])
		table, key := uint32(1+arg%3), fmt.Sprintf("k%d", arg/3%8)
		switch prog[i] % 8 {
		case 0:
			u.puts = append(u.puts, setKey(table, key, value(key+" ", putSizes[arg/24%len(putSizes)])))
		case 1:
			u.deletes = append(u.deletes, tableKey{table, key})
		case 2:
			u.objects = append(u.objects, objData(arg/8, objSizes[arg%len(objSizes)]))
		case 3:
			u.events = append(u.events, value(fmt.Sprintf("e%d ", arg), eventSizes[arg%len(eventSizes)]))
		case 4:
			end()
		case 5:
			end()
			steps = append(steps, step{name: "checkpoint", kind: stepCheckpoint})
		case 6:
			end()
			steps = append(steps, step{name: "compact", kind: stepCompact})
		case 7:
			u.puts = append(u.puts, setKey(1, "big", value("big ", 1500*(1+arg%2))))
		}
	}
	end()
	return append(steps, closeStep())
}

// FuzzCoreWrite makes a store, Updates and at most one fault from its input, and runs them on the Go engine and on the
// core engine, which must do the same: the same counted operations, hook points, errors, counts and files. The kind
// picks a run of writeProgram on a store that it makes (0, with a store that has no commit if its high bit is set) or
// one of the scenarios of the matrices and of the upgrade steps; place, the placement of the objects, and if bit 2 is
// set, a program of version 2 on a store of version 1; segSize and ckpSize, the size of a segment and when a checkpoint
// is made, for the program; at and fault, the operation and the fault of faultsFor, or a crash after it, or a hook of a
// commit that fails, with the truncate or the sync of its undo if it fails after the write of the record, or a Close that
// fails, or none: fault%5 says which, and fault/5 picks among the faults of faultsFor, or the failure of the undo.
func FuzzCoreWrite(f *testing.F) {
	scenarios := len(matrixScenarios()) + len(upgradeScenarios())
	for kind := range uint8(1 + scenarios) {
		for place := range uint8(3) {
			for which := range uint8(5) {
				f.Add(kind, place, uint8(0), uint8(0), []byte(nil), uint16(kind)*29+uint16(place)*7+uint16(which)*3+3, which+5*(kind+place))
			}
		}
	}
	for _, prog := range [][]byte{
		{4, 0},
		{0, 5, 2, 3, 3, 1, 4, 0, 0, 9, 1, 0, 4, 0, 5, 0, 7, 0, 4, 0},
		{2, 3, 2, 12, 2, 5, 2, 7, 4, 0, 2, 3, 2, 15, 4, 0, 6, 0, 2, 4, 4, 0},
		{7, 1, 7, 0, 7, 1, 7, 0, 4, 0, 6, 0, 0, 3, 4, 0},
		{0, 1, 3, 0, 4, 0, 4, 0, 1, 1, 4, 0},
		{6, 0, 7, 1, 4, 0},
	} {
		for place := range uint8(3) {
			for which := range uint8(5) {
				f.Add(uint8(0), place, uint8(10), uint8(2), prog, uint16(len(prog))*13+uint16(place)+uint16(which), which+5*uint8(len(prog)))
				f.Add(uint8(0x80), place|4, uint8(0), uint8(3), prog, uint16(len(prog))*5+uint16(which), which+5*place)
			}
		}
	}
	f.Fuzz(func(t *testing.T, kind, place, segSize, ckpSize uint8, prog []byte, at uint16, fault uint8) {
		withBaseBytes(t, 400)
		pl := matrixPlacements[int(place&3)%len(matrixPlacements)]
		scenarios, upgrades := matrixScenarios(), upgradeScenarios()
		var (
			o       Options
			steps   []step
			base    *simfs.FS
			upgrade bool // the run is of version 2, on a store of version 1
		)
		switch k := int(kind&0x7f) % (1 + len(scenarios) + len(upgrades)); {
		case k == 0:
			o = Options{Placement: pl.p, Threshold: 100, SegmentBytes: 300 + int64(segSize)*16, SyncCheckpoints: true}
			if n := int64(ckpSize % 8); n > 0 {
				o.CheckpointBytes = n * 300
			} else {
				o.CheckpointBytes = -1
			}
			var updates []*update
			if kind&0x80 == 0 {
				updates = append(updates, &update{puts: []keyValue{setKey(1, "b", value("b ", 60))},
					objects: [][]byte{objData(90, 150)}, events: []string{"base"}})
			}
			base, _ = newBase(t, o, updates...)
			steps, upgrade = writeProgram(prog), place&4 != 0
		case k <= len(scenarios):
			o = matrixOptions(pl.p)
			sc := scenarios[k-1]
			base, _ = sc.setup(t, o)
			steps = sc.steps
		default:
			o = upgradeOptions(pl.p)
			uc := upgrades[k-1-len(scenarios)]
			base, _ = uc.setup(t, o)
			steps, upgrade = uc.steps, true
		}
		if upgrade {
			withFormatVersion(t, 2)
		}
		run := recordClean(base, o, steps)
		faultsOf := faultsFor
		if upgrade {
			faultsOf = upgradeFaults
		}
		k := &engineCase{name: "clean", run: runPlain(steps)}
		which, sub := fault%5, int(fault/5)
		switch n := len(run.ops); {
		case which == 0 && n > 0:
			op := run.ops[int(at)%n]
			faults := faultsOf(run, op)
			flt := faults[sub%len(faults)]
			synced := op.Kind == simfs.OpSync || op.Kind == simfs.OpSyncDir
			k = &engineCase{name: fmt.Sprintf("op=%d-%v/%s", op.N, op.Kind, flt.name),
				prepare: func(fsys *simfs.FS) {
					for _, x := range flt.faults {
						fsys.Inject(x)
					}
				},
				run: runThrough(steps, run.stepOf(op.N), synced)}
		case which == 1:
			cut := int(at) % (n + 1)
			k = &engineCase{name: fmt.Sprintf("k=%d", cut), prepare: func(fsys *simfs.FS) { fsys.CrashAt(cut) }, run: runPlain(steps)}
		case which == 2:
			if calls := hookCalls(base, o, steps); len(calls) > 0 {
				h := calls[int(at)%len(calls)]
				k = &engineCase{name: fmt.Sprintf("%s#%d", h.point, h.nth), hook: abortAt(h), run: runThrough(steps, h.step, false)}
				if kinds := [...]simfs.OpKind{simfs.OpTruncate, simfs.OpSync}; h.point == "update:written" && sub%3 > 0 {
					k.hook = undoFails(h, kinds[sub%3-1], nil)
				}
			}
		case which == 3:
			if n := closeCount(base, o, steps); n > 0 {
				k = &engineCase{name: "close", run: runCloseFails(steps, int64(at)%n)}
			}
		}
		c := &comparison{a: goEngine, b: coreEngine, every: 1, cases: map[string]int{}}
		c.compare(t, k, base, o)
	})
}
