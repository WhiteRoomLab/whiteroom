//go:build linux && cgo && whiteroom_core

package logdb

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/simfs"
)

// The Go engine and the engine that runs on the core open the stores that the other has written, and go on with them.
// Each store is a scene: one engine writes it, or damages what it has written. Then two runs open it, one with each
// engine, and make the same steps (crossRun): a reader on a copy; the writer; its Update, Checkpoint and Compact; Close;
// and the other engine opens the result, checks that it has the state that the first one closed, goes on with it in turn,
// and the first one opens that. The runs must have the same errors, recovery, state, counts, counted operations and
// files.

// crossScene is a store that TestCoreCrossOpen opens with both engines.
type crossScene struct {
	kind    string
	name    string
	writer  string // the engine that wrote the store
	fsys    *simfs.FS
	o       Options  // without an engine
	program uint32   // the version of the program that opens it, or 0 for the current one
	names   []string // its files
}

// crossStats counts what the runs of a test have met.
type crossStats struct {
	scenes map[string]int // by kind
	ends   tally          // how the first Open of each scene has ended
	rounds int            // the opens by an engine that found the state that the other one closed
}

func newCrossStats() *crossStats {
	return &crossStats{scenes: map[string]int{}, ends: tally{}}
}

// errText is what the comparison of the engines sees of an error: its type and its text, and the fields of the two kinds
// of error that a store is refused with.
func errText(err error) string {
	if err == nil {
		return "<nil>"
	}
	var ce *CorruptError
	var ve *VersionError
	switch {
	case errors.As(err, &ce):
		return fmt.Sprintf("%T %v\n%+v", err, err, *ce)
	case errors.As(err, &ve):
		return fmt.Sprintf("%T %v\n%+v", err, err, *ve)
	}
	return fmt.Sprintf("%T %v", err, err)
}

// crossUpdate is an Update of every kind of op, in a segment that it fills: it deletes keys of the stores of the scenes,
// puts objects around the threshold of Hybrid, and rolls over.
var crossUpdate = &update{
	puts:    []keyValue{setKey(1, "cross", value("cross ", 700)), setKey(2, "x", "1"), setKey(7, "new table", "n")},
	deletes: []tableKey{{1, "a"}, {2, "b"}},
	objects: [][]byte{objData(50, 120), objData(51, 60), objData(52, 300)},
	events:  []string{"cross", ""},
}

// crossRewrite is the compaction of the second round: a changed value and fewer events.
var crossRewrite = Rewrite{
	Value: func(table uint32, key, value []byte) ([]byte, bool) {
		if len(value) > 10 {
			return bytes.ToUpper(value), true
		}
		return value, true
	},
	Event: func(e Event) ([]byte, bool) { return e.Data, e.Number%3 != 0 },
}

// crossRun is the run of a scene by the engine first, which observeCase has put in o: in three rounds, the engines
// first, second and first open the store, check what the Open found, make Updates, a Checkpoint, a Compact and the
// collection of the garbage, and close it. It records in texts everything that two runs must do the same. If st is not nil,
// it counts what it meets.
func crossRun(first, second engine, st *crossStats) func(tr *tracker, o Options) []string {
	return func(tr *tracker, o Options) []string {
		ctx := context.Background()
		var texts []string
		add := func(format string, args ...any) { texts = append(texts, fmt.Sprintf(format, args...)) }
		reader := func(label string, want string) {
			ro := Options{}
			ro.impl = o.impl
			rd, err := OpenReader(copyFS(tr.fsys), ro)
			if err != nil {
				add("%s: OpenReader: %s", label, errText(err))
				return
			}
			defer func() { _ = rd.Close() }()
			got, err := observe(rd)
			add("%s: the reader sees\n%s\n%v", label, got, err)
			if want != "" {
				add("%s: the reader sees the state of the Close: %v", label, got == want)
			}
		}
		reader("before", "")
		var closed string // the state that the last Close left
		for round, e := range []engine{first, second, first} {
			label := fmt.Sprintf("round %d", round)
			db, err := Open(tr.fs(), e.options(o))
			if err != nil {
				add("%s: Open: %s", label, errText(err))
				if st != nil && round == 0 {
					st.ends["refused: "+strings.Fields(errText(err))[0]]++
				}
				return texts
			}
			info := db.Recovery()
			if st != nil && round == 0 {
				st.ends.add(info)
				st.ends["opened"]++
			}
			state, err := observe(db)
			add("%s: Open: ok\nrecovery %+v\n%s\nstate\n%s\n%v\nverify %s\n%s\nfiles %x", label, info, internalsOf(db), state, err,
				errText(db.Verify(ctx)), statsText(db), sha256.Sum256(fileBytes(tr.fsys)))
			if closed != "" {
				same := state == closed
				add("%s: the state of the Close of the other engine: %v", label, same)
				if same && st != nil {
					st.rounds++
				}
			}
			m := &Maintenance{db: db}
			step := func(name string, err error) { add("%s: %s: %s\n%s", label, name, errText(err), internalsOf(db)) }
			step("Update", db.Update(ctx, probe.run))
			step("Checkpoint", db.Checkpoint())
			step("Update of every kind", db.Update(ctx, crossUpdate.run))
			rw := Rewrite{}
			if round == 1 {
				rw = crossRewrite
			}
			step("Compact", m.Compact(ctx, rw))
			step("Update after Compact", db.Update(ctx, putF(3, "after", "compact")))
			_, err = m.CollectGarbage(ctx)
			step("CollectGarbage", err)
			state, err = observe(db)
			add("%s: before Close: state\n%s\n%v\nverify %s\n%s", label, state, err, errText(db.Verify(ctx)), statsText(db))
			if err := db.Close(); err != nil {
				add("%s: Close: %s", label, errText(err))
				return texts
			}
			closed = state
			add("%s: Close: ok\nfiles %x", label, sha256.Sum256(fileBytes(tr.fsys)))
			reader(label+" after Close", closed)
		}
		return texts
	}
}

// fileBytes returns the names and the contents of the files that reads see, in one piece.
func fileBytes(fsys *simfs.FS) []byte {
	files := fileMap(fsys)
	var b bytes.Buffer
	for _, name := range slices.Sorted(maps.Keys(files)) {
		fmt.Fprintf(&b, "%s %d\n%s", name, len(files[name]), files[name])
	}
	return b.Bytes()
}

// crossCompare runs the scenes with the Go engine and with the core engine, and fails at the first difference.
type crossCompare struct {
	st *crossStats
}

func (c *crossCompare) scene(t *testing.T, s *crossScene) {
	t.Helper()
	if s.program != 0 {
		defer setFormatVersion(s.program)()
	}
	byGo := observeCase(t, goEngine, s.o, s.fsys, &engineCase{name: s.name, run: crossRun(goEngine, coreEngine, c.st)})
	byCore := observeCase(t, coreEngine, s.o, s.fsys, &engineCase{name: s.name, run: crossRun(coreEngine, goEngine, nil)})
	c.st.scenes[s.kind]++
	if d := diffStages(byGo, byCore); d != "" {
		t.Fatalf("%s %q, written by the %s engine and opened by the Go engine first, and by the core engine first, differ %s\n"+
			"program %d, to run it alone: %s", s.kind, s.name, s.writer, d, s.program, reproduce(t))
	}
	for _, text := range byGo[0].steps {
		if strings.Contains(text, "the state of the Close of the other engine: false") ||
			strings.Contains(text, "the reader sees the state of the Close: false") {
			t.Fatalf("%s %q, written by the %s engine: an engine does not find the state that the other has closed\n%s", s.kind,
				s.name, s.writer, text)
		}
	}
}

// crossImages are the stores of FuzzOpen (the images 0 to 7, of which 4 to 7 are mixed, and the stores of generation 2) and
// the two stores whose writer stopped, written by the engine w. The mixed ones are opened by the program of version 2.
func crossImages(t *testing.T, w engine) []crossScene {
	t.Helper()
	var out []crossScene
	for image := range uint8(8) {
		i := image & 7
		s := newFuzzStoreWith(t, w.options(fuzzOptions), i&1 != 0, i&2 != 0, i&4 != 0)
		sc := crossScene{kind: "image", name: fmt.Sprintf("image %d", image), writer: w.name, fsys: s.fsys, o: fuzzOptions, names: s.names}
		if i&4 != 0 {
			sc.program = 2
		}
		out = append(out, sc)
	}
	withBaseBytes(t, 300)
	for i, tail := range []*sStore{newTailStore(t, w.options(salvageOptions), 3, 9), newTailStoreAfter(t, w.options(salvageOptions), 4, 6, 9)} {
		sc := crossScene{kind: "image", name: fmt.Sprintf("image %d", 8+i), writer: w.name, fsys: tail.fsys, o: tail.o}
		tail.fsys.Walk(func(p string, _ []byte) { sc.names = append(sc.names, p) })
		out = append(out, sc)
	}
	return out
}

// crossCompacted are the stores of images, after the engine w has opened them, compacted them and closed them.
func crossCompacted(t *testing.T, w engine, images []crossScene) []crossScene {
	t.Helper()
	var out []crossScene
	for _, img := range images {
		func() {
			if img.program != 0 {
				defer setFormatVersion(img.program)()
			}
			fsys := copyFS(img.fsys)
			db, err := Open(fsys, w.options(img.o))
			if err != nil {
				t.Fatalf("%s: Open: %v", img.name, err)
			}
			if err := (&Maintenance{db: db}).Compact(context.Background(), crossRewrite); err != nil {
				_ = db.Close()
				t.Fatalf("%s: Compact: %v", img.name, err)
			}
			closeDB(t, db)
			sc := img
			sc.kind, sc.fsys = "compacted", fsys
			out = append(out, sc)
		}()
	}
	return out
}

// crossCrashes are the stores that a crash leaves in the runs of a scenario that the engine w makes, after every every-th
// operation, of which this engine makes those of the numbers wi, wi+1 ... of every two: the other engine makes the
// others, in the other call. Each crash is one of the models of crashModels (of one, the store that loses every change that
// is not durable, if subsets is 0).
func crossCrashes(t *testing.T, w engine, wi int, kind, name string, sc *scenario, o Options, program uint32, every, subsets int) []crossScene {
	t.Helper()
	wo := w.options(o)
	base, m := sc.setup(t, wo)
	if program != 0 {
		defer setFormatVersion(program)()
	}
	states := sc.states(m)
	for _, s := range states {
		_ = s.String()
	}
	run := runClean(t, sc, base, wo, states[len(states)-1])
	var out []crossScene
	for k := range len(run.ops) + 1 {
		if k%every != 0 || k/every%2 != wi {
			continue
		}
		fsys := copyFS(base)
		fsys.CrashAt(k)
		_ = runSteps(fsys, wo, sc.steps, nil)
		models := []simfs.Model{loseAll}
		if subsets > 0 {
			models = crashModels(fsys.Pending(), subsets)
		}
		for _, cm := range models {
			out = append(out, crossScene{kind: kind, name: fmt.Sprintf("%s/k=%d/%s", name, k, cm.Name), writer: w.name,
				fsys: fsys.Crash(cm), o: o, program: program})
		}
	}
	return out
}

// crossStamped are the images with the version in the header of one of their files set to 1, 2 and 3, as a program of that
// version would have written it, which the programs 2 and 3 open (the first files of each image, as addVersionSeeds
// has them: the checkpoint, head, which has the version in both its slots, and the segments).
func crossStamped(t *testing.T, images []crossScene, files int) []crossScene {
	t.Helper()
	var out []crossScene
	for _, img := range images {
		var stamped []string
		for _, name := range img.names {
			if magic, _ := headerOffsets(name); magic != "" && len(fileData(t, img.fsys, name)) >= 12 {
				stamped = append(stamped, name)
			}
		}
		for _, name := range stamped[:min(files, len(stamped))] {
			for v := uint32(1); v <= 3; v++ {
				for _, program := range []uint32{2, 3} {
					fsys := copyFS(img.fsys)
					stampVersion(t, fsys, name, v)
					sc := img
					sc.kind, sc.name, sc.fsys, sc.program = "stamped", fmt.Sprintf("%s, %s of the version %d", img.name, name, v), fsys, program
					out = append(out, sc)
				}
			}
		}
	}
	return out
}

// crossDamages damages the images in the ways of FuzzOpen, alternately those that the Go engine wrote and those of the
// core engine.
func crossDamages(t *testing.T, a, b []crossScene, iterations int) []crossScene {
	t.Helper()
	rng := rand.New(rand.NewPCG(61, 67))
	var out []crossScene
	for n := range iterations * len(a) {
		img := a[n%len(a)]
		if n/len(a)%2 == 1 {
			img = b[n%len(a)]
		}
		fsys, what := damageImage(t, img.fsys, img.names, rng)
		sc := img
		sc.kind, sc.name, sc.fsys = "damaged", fmt.Sprintf("%s, %s", img.name, what), fsys
		out = append(out, sc)
	}
	return out
}

// TestCoreCrossOpen is the comparison of the two engines on each other's stores: see crossRun. Its scenes, by kind, are the
// stores of FuzzOpen and the two with a tail (image), those after a compaction (compacted), damaged ones (damaged), the
// ones with another version in a header (stamped), and those that a crash leaves in the runs of the scenarios of the
// matrices (crash), of the upgrade steps (upgrade) and of the compaction that writes files of objects again (rewrite). The
// engine that wrote a crash image alternates from one crash point to the next, so that each of them has been written
// by one, and each is opened by both. With -race, every few of them are run, as the matrices do.
func TestCoreCrossOpen(t *testing.T) {
	c := &crossCompare{st: newCrossStats()}
	engines := []engine{goEngine, coreEngine}
	var images [2][]crossScene
	t.Run("images", func(t *testing.T) {
		for i, w := range engines {
			images[i] = crossImages(t, w)
		}
		for i := range images[0] {
			if d := diffTree("the image of the Go engine and of the core engine", fileMap(images[0][i].fsys), fileMap(images[1][i].fsys)); d != "" {
				t.Fatalf("%s: %s", images[0][i].name, d)
			}
		}
		for i := range engines {
			for j := range images[i] {
				c.scene(t, &images[i][j])
			}
		}
		for i, w := range engines {
			for _, s := range crossCompacted(t, w, images[i]) {
				c.scene(t, &s)
			}
		}
	})
	// The long mode runs every crash point with 3 models of each, and 600 damages of each image, not the 20,000 of
	// TestCoreDecideMatrix: a scene runs the store through four opens, which a decision does not.
	iterations, files := matrixSize(100, 15, 600), matrixSize(6, 2, 12)
	t.Run("damaged", func(t *testing.T) {
		for _, s := range crossDamages(t, images[0], images[1], iterations) {
			c.scene(t, &s)
		}
	})
	t.Run("stamped", func(t *testing.T) {
		for i := range engines {
			for _, s := range crossStamped(t, images[i], files) {
				c.scene(t, &s)
			}
		}
	})
	every, subsets := matrixSize(4, 12, 1), matrixSize(2, 0, 3)
	crashes := func(t *testing.T, kind string, program uint32, scenarios func() []scenario, options func(Placement) Options, placements ...Placement) {
		for wi, w := range engines {
			for _, p := range placements {
				o := options(p)
				for _, sc := range scenarios() {
					for _, s := range crossCrashes(t, w, wi, kind, fmt.Sprintf("%v/%s", p, sc.name), &sc, o, program, every, subsets) {
						c.scene(t, &s)
					}
				}
			}
		}
	}
	t.Run("crash", func(t *testing.T) {
		withBaseBytes(t, 400)
		crashes(t, "crash", 0, matrixScenarios, matrixOptions, Inline, Files, Hybrid)
	})
	t.Run("upgrade", func(t *testing.T) {
		scenarios := func() []scenario {
			var out []scenario
			for _, u := range upgradeScenarios() {
				out = append(out, u.scenario)
			}
			return out
		}
		crashes(t, "upgrade", 2, scenarios, upgradeOptions, Inline, Files, Hybrid)
	})
	t.Run("rewrite", func(t *testing.T) {
		withBaseBytes(t, 400)
		scenarios := func() []scenario {
			var out []scenario
			for _, u := range rewriteScenarios() {
				out = append(out, u.scenario)
			}
			return out
		}
		crashes(t, "rewrite", 2, scenarios, matrixOptions, Files, Hybrid)
	})
	if t.Failed() {
		return
	}
	t.Logf("%v, %d finds of the state that the other engine closed", c.st.scenes, c.st.rounds)
	t.Logf("the first opens: %v", c.st.ends)
	for kind, want := range map[string]int{"image": 20, "compacted": 20, "damaged": iterations * len(images[0])} {
		if got := c.st.scenes[kind]; got != want {
			t.Errorf("%d scenes of the kind %s, want %d", got, kind, want)
		}
	}
	for _, kind := range []string{"stamped", "crash", "upgrade", "rewrite"} {
		if c.st.scenes[kind] == 0 {
			t.Errorf("no scene of the kind %s", kind)
		}
	}
	for _, want := range []string{"opened", "refused: *logdb.CorruptError", "refused: *logdb.VersionError", "a tail cut", "a segment removed",
		"a generation ignored", "checkpoint used", "checkpoint none", "checkpoint damaged", "checkpoint stale", "generation 2"} {
		if c.st.ends[want] == 0 {
			t.Errorf("no first Open ended with %q", want)
		}
	}
}
