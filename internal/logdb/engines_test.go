package logdb

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/cryptotest"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/simfs"
)

// opKey is a counted operation of simfs as the comparison of two engines sees it.
type opKey struct {
	N    int
	Kind simfs.OpKind
	Path string
	Off  int64
	Len  int
}

func (o opKey) String() string {
	s := fmt.Sprintf("#%d %v %s", o.N, o.Kind, o.Path)
	if o.Kind == simfs.OpWrite {
		s += fmt.Sprintf(" [%d,%d)", o.Off, o.Off+int64(o.Len))
	}
	if o.Kind == simfs.OpTruncate {
		s += fmt.Sprintf(" to %d", o.Off)
	}
	return s
}

// stage is what a run did to a store, as far as the comparison of two engines looks: the error of each step, the
// counted operations and the hook points in order, and the files that reads see, the files that a crash that loses
// everything not durable leaves, and the changes that are not durable.
type stage struct {
	name    string
	steps   []string
	ops     []opKey
	hooks   []string
	visible map[string]string
	durable map[string]string
	pending []string
}

// hookLog collects the hook points of a case.
type hookLog struct {
	mu     sync.Mutex
	points []string
}

func (h *hookLog) add(p string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.points = append(h.points, p)
}

func (h *hookLog) take() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	points := h.points
	h.points = nil
	return points
}

// tracker follows the file system of a run, which a restart replaces, and records its counted operations.
type tracker struct {
	fsys   *simfs.FS
	record func() []simfs.Op
	ops    []opKey
	hooks  *hookLog
}

func newTracker(fsys *simfs.FS, hooks *hookLog) *tracker {
	return &tracker{fsys: fsys, record: recordOps(fsys), hooks: hooks}
}

func (tr *tracker) flush() {
	for _, op := range tr.record() {
		if op.N > 0 {
			tr.ops = append(tr.ops, opKey{op.N, op.Kind, op.Path, op.Off, op.Len})
		}
	}
	tr.record = func() []simfs.Op { return nil }
}

// restart replaces the file system by the one that a restart of the machine leaves when the page cache has all it had,
// as after a failed sync.
func (tr *tracker) restart() {
	tr.flush()
	tr.ops = append(tr.ops, opKey{Path: "restart"})
	tr.fsys = tr.fsys.Crash(keepAll(tr.fsys))
	tr.record = recordOps(tr.fsys)
}

func (tr *tracker) stage(name string, steps []string) stage {
	tr.flush()
	pending := make([]string, 0)
	for _, p := range tr.fsys.Pending() {
		pending = append(pending, p.String())
	}
	return stage{name: name, steps: steps, ops: tr.ops, hooks: tr.hooks.take(), visible: fileMap(tr.fsys),
		durable: fileMap(tr.fsys.Crash(loseAll)), pending: pending}
}

// engineCase is a run that two engines make from copies of the same base: prepare, if not nil, makes the crash point or
// the faults on the copy; run makes the steps, and returns the text of what each returned.
type engineCase struct {
	name    string
	prepare func(fsys *simfs.FS)
	hook    func() func(point string) error // if not nil, makes the hook of each run, to run after the one that records
	run     func(tr *tracker, o Options) []string
}

// statsText is what the comparison of two engines sees of the counts of a store at the end of a run.
func statsText(db *DB) string {
	return fmt.Sprintf("stats:\n%+v", db.Stats())
}

// runPlain runs the steps until one fails, as the crash matrices do.
func runPlain(steps []step) func(tr *tracker, o Options) []string {
	return func(tr *tracker, o Options) []string {
		var stats string
		res := runStepsEnding(tr.fsys, o, steps, nil, func(db *DB) { stats = statsText(db) })
		return []string{fmt.Sprintf("%d steps done, then:\n%v", res.done, res.err), stats}
	}
}

// runThrough runs the steps as runFault does, which go on after a step that fails: a failed Open is opened again, after
// a restart of the machine if a sync has failed, and the step at, which the fault hits, is followed by an Update.
func runThrough(steps []step, at int, restart bool) func(tr *tracker, o Options) []string {
	return func(tr *tracker, o Options) []string {
		var texts []string
		var db *DB
		defer func() {
			if db != nil {
				_ = db.Close()
			}
		}()
		for i := range steps {
			s := &steps[i]
			var err error
			if s.kind == stepOpen {
				db, err = Open(tr.fsys, o)
			} else {
				err = s.do(db)
			}
			texts = append(texts, fmt.Sprintf("%s:\n%v", s.name, err))
			if s.kind == stepOpen && err != nil {
				if restart {
					tr.restart()
				}
				if db, err = Open(tr.fsys, o); err != nil {
					return append(texts, fmt.Sprintf("open again:\n%v", err))
				}
			}
			if i == at && s.kind != stepOpen && s.kind != stepClose {
				texts = append(texts, fmt.Sprintf("probe:\n%v", db.Update(context.Background(), probe.run)))
			}
			if s.kind == stepClose {
				texts = append(texts, statsText(db))
				db = nil
			}
		}
		return texts
	}
}

// observeCase runs k with the engine e from a copy of base, with the random source of the same seed, and returns what it
// did, and then what Open and Close do with the store that a crash leaves when everything not durable is lost.
func observeCase(t *testing.T, e engine, o Options, base *simfs.FS, k *engineCase) []stage {
	t.Helper()
	cryptotest.SetGlobalRandom(t, 1)
	hooks := new(hookLog)
	o = e.options(o)
	forward := o.Hook
	if k.hook != nil {
		forward = k.hook()
	}
	o.Hook = func(p string) error {
		hooks.add(p)
		if forward != nil {
			return forward(p)
		}
		return nil
	}
	tr := newTracker(copyFS(base), hooks)
	if k.prepare != nil {
		k.prepare(tr.fsys)
	}
	run := tr.stage("run", k.run(tr, o))

	tr = newTracker(tr.fsys.Crash(loseAll), hooks)
	var texts []string
	db, err := Open(tr.fsys, o)
	texts = append(texts, fmt.Sprintf("open:\n%v", err))
	if err == nil {
		texts = append(texts, fmt.Sprintf("close:\n%v", db.Close()))
	}
	return []stage{run, tr.stage("recovery", texts)}
}

// around returns the entries of list around i, with the one at i marked.
func around[T any](list []T, i int) string {
	var b strings.Builder
	for j := max(0, i-2); j < min(len(list), i+3); j++ {
		mark := "  "
		if j == i {
			mark = "> "
		}
		fmt.Fprintf(&b, "      %s%d: %v\n", mark, j, list[j])
	}
	if i >= len(list) {
		fmt.Fprintf(&b, "      > %d: the end\n", i)
	}
	return b.String()
}

// diffList describes the first difference between the lists a and b of what, or returns "".
func diffList[T comparable](what string, a, b []T) string {
	for i := range max(len(a), len(b)) {
		if i >= len(a) || i >= len(b) || a[i] != b[i] {
			return fmt.Sprintf("%s: %d and %d entries; the first difference is at %d\n    A:\n%s    B:\n%s", what, len(a), len(b), i,
				around(a, i), around(b, i))
		}
	}
	return ""
}

// diffTree describes the first difference between the files a and b of what, or returns "".
func diffTree(what string, a, b map[string]string) string {
	names := slices.Sorted(maps.Keys(a))
	for name := range b {
		if _, ok := a[name]; !ok {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for _, name := range names {
		x, okA := a[name]
		y, okB := b[name]
		switch {
		case !okA:
			return fmt.Sprintf("%s: %s is only in B (%d bytes)", what, name, len(y))
		case !okB:
			return fmt.Sprintf("%s: %s is only in A (%d bytes)", what, name, len(x))
		case x != y:
			i := 0
			for i < len(x) && i < len(y) && x[i] == y[i] {
				i++
			}
			return fmt.Sprintf("%s: %s has %d bytes in A and %d in B, which first differ at %d", what, name, len(x), len(y), i)
		}
	}
	return ""
}

// diffStages describes the first difference between the stages a and b, or returns "".
func diffStages(a, b []stage) string {
	if len(a) != len(b) {
		return fmt.Sprintf("%d and %d stages", len(a), len(b))
	}
	for i := range a {
		x, y := &a[i], &b[i]
		for _, d := range []string{
			diffList("the steps", x.steps, y.steps),
			diffList("the counted operations", x.ops, y.ops),
			diffList("the hook points", x.hooks, y.hooks),
			diffTree("the files that reads see", x.visible, y.visible),
			diffTree("the files that a crash leaves", x.durable, y.durable),
			diffList("the changes that are not durable", x.pending, y.pending),
		} {
			if d != "" {
				return "in the stage " + x.name + ", " + d
			}
		}
	}
	return ""
}

// comparison runs the cases of the crash and fault matrices on two engines, one after the other, and compares what they
// do.
type comparison struct {
	a, b   engine
	every  int // with -race, only every this many cases: they are several times slower
	n      int // the cases that the matrices have
	failed bool
	cases  map[string]int // those that have run, by kind
	ops    int            // the counted operations that they have compared
}

// compareEngines runs a and b on the cases of the crash matrices (a clean run, every crash point) and of the fault
// matrices (every fault of faultsFor), of the scenarios of matrixScenarios and of the upgrade steps, in every
// placement, and fails at the first case in which they differ in the counted operations, the hook points, the errors of
// the steps, the files, or what Open does after a crash. It runs them one after the other, and does not run in parallel
// with other tests: the random source of the process is the same for both. With -race it runs every few cases.
func compareEngines(t *testing.T, a, b engine) {
	c := &comparison{a: a, b: b, every: matrixSize(1, 4, 1), cases: map[string]int{}}
	t.Cleanup(func() {
		t.Logf("%s and %s: %d of %d cases (every %d): %v; %d operations compared", a.name, b.name, c.cases["clean"]+c.cases["crash"]+
			c.cases["fault"], c.n, c.every, c.cases, c.ops)
	})
	c.failed = !t.Run("matrix", c.matrix) || c.failed
	if !c.failed {
		t.Run("upgrade", c.upgrade)
	}
}

func (c *comparison) matrix(t *testing.T) {
	withBaseBytes(t, 400)
	for _, pl := range matrixPlacements {
		t.Run(pl.name, func(t *testing.T) {
			o := matrixOptions(pl.p)
			for _, sc := range matrixScenarios() {
				if c.failed {
					return
				}
				t.Run(sc.name, func(t *testing.T) {
					base, m := sc.setup(t, o)
					states := sc.states(m)
					run := runClean(t, &sc, base, o, states[len(states)-1])
					c.scenario(t, &sc, base, o, run, faultsFor)
				})
			}
		})
	}
}

func (c *comparison) upgrade(t *testing.T) {
	all := upgradeCases(t, goEngine)
	withFormatVersion(t, 2)
	for _, p := range all {
		t.Run(p.name, func(t *testing.T) {
			for i := range p.cases {
				if c.failed {
					return
				}
				uc := &p.cases[i]
				t.Run(uc.sc.name, func(t *testing.T) {
					run := runClean(t, &uc.sc.scenario, uc.base, uc.o, uc.states[len(uc.states)-1])
					checkUpgradeRun(t, uc, run)
					c.scenario(t, &uc.sc.scenario, uc.base, uc.o, run, upgradeFaults)
				})
			}
		})
	}
}

// scenario compares the engines on the clean run of sc, which has run, on each of its crash points and on each fault
// that faults gives for its operations.
func (c *comparison) scenario(t *testing.T, sc *scenario, base *simfs.FS, o Options, run *cleanRun,
	faults func(*cleanRun, simfs.Op) []namedFault) {
	cases := []engineCase{{name: "clean", run: runPlain(sc.steps)}}
	for k := range len(run.ops) + 1 {
		cases = append(cases, engineCase{name: fmt.Sprintf("k=%d", k), prepare: func(fsys *simfs.FS) { fsys.CrashAt(k) },
			run: runPlain(sc.steps)})
	}
	for _, op := range run.ops {
		for _, f := range faults(run, op) {
			synced := op.Kind == simfs.OpSync || op.Kind == simfs.OpSyncDir
			cases = append(cases, engineCase{
				name: fmt.Sprintf("op=%d-%v/%s", op.N, op.Kind, f.name),
				prepare: func(fsys *simfs.FS) {
					for _, flt := range f.faults {
						fsys.Inject(flt)
					}
				},
				run: runThrough(sc.steps, run.stepOf(op.N), synced),
			})
		}
	}
	for i := range cases {
		k := &cases[i]
		c.n++
		if i > 0 && c.n%c.every != 0 {
			continue
		}
		if !t.Run(k.name, func(t *testing.T) { c.compare(t, k, base, o) }) {
			c.failed = true
			return
		}
		kind := "fault"
		switch {
		case k.name == "clean":
			kind = "clean"
		case strings.HasPrefix(k.name, "k="):
			kind = "crash"
		}
		c.cases[kind]++
	}
}

func (c *comparison) compare(t *testing.T, k *engineCase, base *simfs.FS, o Options) {
	t.Helper()
	x := observeCase(t, c.a, o, base, k)
	y := observeCase(t, c.b, o, base, k)
	for _, s := range x {
		c.ops += len(s.ops)
	}
	if d := diffStages(x, y); d != "" {
		t.Fatalf("%s (A) and %s (B) differ %s\nto run it alone: %s", c.a.name, c.b.name, d, reproduce(t))
	}
}

// TestEnginesSelf runs the comparison of two engines with the Go engine on both sides. It passes only if a run is
// deterministic: the same salts, names of temporary files, bytes, operations and errors.
func TestEnginesSelf(t *testing.T) {
	compareEngines(t, goEngine, goEngine)
}

// changedDriver is the Go driver, except for the write paths that the tests give another one.
type changedDriver struct {
	writeDriver
	commitFn    func(tx *Tx) error
	closeHeadFn func(st *state) error
}

func (d changedDriver) commit(tx *Tx) error {
	if d.commitFn != nil {
		return d.commitFn(tx)
	}
	return d.writeDriver.commit(tx)
}

func (d changedDriver) closeHead(st *state) error {
	if d.closeHeadFn != nil {
		return d.closeHeadFn(st)
	}
	return d.writeDriver.closeHead(st)
}

// TestEnginesDetectDifferences shows that the comparison sees what an engine does differently: an operation that comes
// once more, a hook point, the text of an error, and, in stages that are made to differ, a file and a change that is not
// durable.
func TestEnginesDetectDifferences(t *testing.T) {
	sc := commitsScenario()
	o := matrixOptions(Inline)
	base, m := sc.setup(t, o)
	states := sc.states(m)
	run := runClean(t, &sc, base, o, states[len(states)-1])
	changed := func(name string, f func(db *DB, d goDriver) changedDriver) engine {
		return engine{name: name, apply: func(o *Options) {
			o.driver = func(db *DB) writeDriver { return f(db, goDriver{db}) }
		}}
	}
	clean := &engineCase{name: "clean", run: runPlain(sc.steps)}
	same := observeCase(t, goEngine, o, base, clean)
	if d := diffStages(same, observeCase(t, goEngine, o, base, clean)); d != "" {
		t.Fatalf("the Go engine differs from itself: %s", d)
	}
	for _, c := range []struct {
		name string
		e    engine
		want string // in the difference
	}{
		{"an operation more", changed("sync", func(db *DB, d goDriver) changedDriver {
			return changedDriver{writeDriver: d, closeHeadFn: func(st *state) error {
				return errors.Join(d.closeHead(st), db.head.f.Sync())
			}}
		}), "the counted operations"},
		{"a hook point more", changed("hook", func(db *DB, d goDriver) changedDriver {
			return changedDriver{writeDriver: d, commitFn: func(tx *Tx) error {
				err := d.commit(tx)
				_ = db.hook("extra")
				return err
			}}
		}), "the hook points"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if d := diffStages(same, observeCase(t, c.e, o, base, clean)); !strings.Contains(d, c.want) {
				t.Errorf("the difference is %q, want one in %s", d, c.want)
			}
		})
	}
	t.Run("the text of an error", func(t *testing.T) {
		wrapped := changed("wrapped", func(_ *DB, d goDriver) changedDriver {
			return changedDriver{writeDriver: d, commitFn: func(tx *Tx) error {
				if err := d.commit(tx); err != nil {
					return fmt.Errorf("changed: %w", err)
				}
				return nil
			}}
		})
		for k := range len(run.ops) + 1 {
			crash := &engineCase{name: fmt.Sprintf("k=%d", k), prepare: func(fsys *simfs.FS) { fsys.CrashAt(k) }, run: runPlain(sc.steps)}
			d := diffStages(observeCase(t, goEngine, o, base, crash), observeCase(t, wrapped, o, base, crash))
			if d == "" {
				continue
			}
			if !strings.Contains(d, "the steps") || !strings.Contains(d, "changed: ") {
				t.Errorf("the difference after the crash point %d is %q, want one in the steps", k, d)
			}
			return
		}
		t.Error("no crash point fails a commit")
	})
	t.Run("the files and the changes that are not durable", func(t *testing.T) {
		for _, c := range []struct {
			name   string
			change func(s *stage)
			want   string
		}{
			{"a file that reads see", func(s *stage) { s.visible["head"] += "x" }, "the files that reads see: head has"},
			{"a file that a crash leaves", func(s *stage) { delete(s.durable, "head") }, "the files that a crash leaves: head is only in A"},
			{"a change that is not durable", func(s *stage) { s.pending = append(slices.Clone(s.pending), "entry x") },
				"the changes that are not durable"},
			{"a file after the recovery", func(s *stage) { s.visible["head"] = "" }, "in the stage recovery, the files that reads see"},
		} {
			t.Run(c.name, func(t *testing.T) {
				other := slices.Clone(same)
				for i := range other {
					other[i].visible, other[i].durable = maps.Clone(other[i].visible), maps.Clone(other[i].durable)
				}
				i := 0
				if strings.Contains(c.want, "recovery") {
					i = 1
				}
				c.change(&other[i])
				if d := diffStages(same, other); !strings.Contains(d, c.want) {
					t.Errorf("the difference is %q, want %q", d, c.want)
				}
			})
		}
	})
}
