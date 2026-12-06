package logdb

import (
	"fmt"
	"sync"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/simfs"
)

// TestKillMatrix runs each scenario of matrixScenarios in each placement in a process that is killed after each of
// its counted operations (simfs.FS.KillAt), which leaves the page cache as it is. Then a writer opens the store: it has
// the steps that returned nil and the step that was running whole or not at all, and everything that it shows is
// durable: for each crash that simfs can make then (crashModels with 16 subsets; with -race only the one that loses
// everything that is not durable; 256 in the long mode), Open finds that state; an Update of the writer is durable too.
// A case is TestKillMatrix/<placement>/<scenario>/k=<kill point>/<model>.
func TestKillMatrix(t *testing.T) {
	killMatrix(t, goEngine)
}

func killMatrix(t *testing.T, e engine) {
	withBaseBytes(t, 400)
	subsets := matrixSize(16, 0, 256) // with -race, only the crash that loses everything that is not durable
	var mu sync.Mutex
	points, cases := 0, 0
	t.Cleanup(func() {
		models := fmt.Sprintf("subsets of at most %d", subsets)
		if raceEnabled && !longTests() {
			models = "with -race, only the crash that loses everything that is not durable"
		}
		t.Logf("%d kill points, %d crashes after them (%s)", points, cases, models)
	})
	for _, pl := range matrixPlacements {
		t.Run(pl.name, func(t *testing.T) {
			t.Parallel()
			o := e.options(matrixOptions(pl.p))
			for _, sc := range matrixScenarios() {
				t.Run(sc.name, func(t *testing.T) {
					t.Parallel()
					base, m := sc.setup(t, o)
					states := sc.states(m)
					for _, m := range states {
						_ = m.String() // before the kill points run in parallel
					}
					ops := runClean(t, &sc, base, o, states[len(states)-1]).ops
					mu.Lock()
					points += len(ops) + 1
					mu.Unlock()
					for k := range len(ops) + 1 {
						t.Run(fmt.Sprintf("k=%d", k), func(t *testing.T) {
							t.Parallel()
							n := killAndOpen(t, base, o, sc.steps, states, ops, k, subsets)
							mu.Lock()
							cases += n
							mu.Unlock()
						})
					}
				})
			}
		})
	}
}

// killAndOpen runs the case of TestKillMatrix of the kill after the counted operation k of steps, whose run without a
// kill has the counted operations ops and the states. It returns the number of crashes that it has checked.
func killAndOpen(t *testing.T, base *simfs.FS, o Options, steps []step, states []*model, ops []simfs.Op, k int,
	subsets int) int {
	sim := copyFS(base)
	proc := sim.KillAt(k)
	res := runSteps(proc.FS(), o, steps, func(int) {})
	want := states[res.done:min(res.done+2, len(states))]
	where := fmt.Sprintf("the process was killed %s; %d steps had returned nil", pointText(ops, k), res.done)
	db, err := Open(sim, o)
	if err != nil {
		t.Fatalf("the writer: %v\n%s\nto run it alone: %s", err, where, reproduce(t))
	}
	defer func() { _ = db.Close() }()
	got, err := checkInvariants(db, want...)
	if err != nil {
		t.Fatalf("the writer: %v\n%s\nto run it alone: %s", err, where, reproduce(t))
	}
	// What a crash may leave: what the writer shows.
	durable := []*model{got}
	pending := sim.Pending()
	models := fewModels(pending, subsets)
	for _, cm := range models {
		t.Run(cm.Name, func(t *testing.T) {
			db, err := Open(sim.Crash(cm), o)
			if err == nil {
				defer func() { _ = db.Close() }()
				_, err = checkState(db, durable...)
			}
			if err != nil {
				t.Fatalf("%v\n%s; then the writer opened, and then the crash %s:\n%s\nto run it alone: %s", err, where, cm.Name,
					keptText(pending, cm), reproduce(t))
			}
		})
	}
	if err := checkContinues(db, sim, o, got); err != nil {
		t.Fatalf("%v\n%s; then the writer opened\nto run it alone: %s", err, where, reproduce(t))
	}
	return len(models)
}
