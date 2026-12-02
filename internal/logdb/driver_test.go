package logdb

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/simfs"
)

// spyDriver is the Go driver that records which write paths run through the seam.
type spyDriver struct {
	writeDriver
	mu    *sync.Mutex
	calls *[]string
}

func (s spyDriver) note(call string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	*s.calls = append(*s.calls, call)
}

func (s spyDriver) commit(tx *Tx) error {
	s.note("commit")
	return s.writeDriver.commit(tx)
}

func (s spyDriver) checkpoint(st *state) error {
	s.note("checkpoint")
	return s.writeDriver.checkpoint(st)
}

func (s spyDriver) open(r *recovery) error {
	s.note("open")
	return s.writeDriver.open(r)
}

func (s spyDriver) closeHead(st *state) error {
	s.note("closeHead")
	return s.writeDriver.closeHead(st)
}

// spyEngine is the Go engine whose driver records its calls in *calls.
func spyEngine(calls *[]string) engine {
	mu := new(sync.Mutex)
	return engine{name: "spy", apply: func(o *Options) {
		o.driver = func(db *DB) writeDriver { return spyDriver{goDriver{db}, mu, calls} }
	}}
}

// TestDriverSeam checks that every write path of a DB runs through its write driver, and that nothing else does.
func TestDriverSeam(t *testing.T) {
	var calls []string
	o := spyEngine(&calls).options(Options{CheckpointBytes: -1, SyncCheckpoints: true})
	fsys, db := newSim(t, o)
	steps := []struct {
		name string
		do   func() error
		want []string
	}{
		{"Create", nil, []string{"open"}},
		{"an Update", func() error { return db.Update(context.Background(), putF(1, "a", "1")) }, []string{"commit"}},
		{"an Update without ops", func() error { return db.Update(context.Background(), func(*Tx) error { return nil }) }, nil},
		{"Checkpoint", db.Checkpoint, []string{"checkpoint"}},
		{"Checkpoint of the same state", db.Checkpoint, nil},
		{"compaction", func() error { return compactDB(db, Rewrite{}) }, []string{"checkpoint"}},
		{"an Update after it", func() error { return db.Update(context.Background(), putF(1, "b", "2")) }, []string{"commit"}},
		{"Close", db.Close, []string{"checkpoint", "closeHead"}},
	}
	for _, s := range steps {
		if s.do != nil {
			if err := s.do(); err != nil {
				t.Fatalf("%s: %v", s.name, err)
			}
		}
		if !slices.Equal(calls, s.want) {
			t.Errorf("%s calls %v, want %v", s.name, calls, s.want)
		}
		calls = nil
	}
	db = reopen(t, fsys, o)
	if want := []string{"open"}; !slices.Equal(calls, want) {
		t.Errorf("Open calls %v, want %v", calls, want)
	}
	calls = nil
	if err := (&Maintenance{db: db}).Update(context.Background(), putF(1, "c", "3")); err != nil {
		t.Fatal(err)
	}
	if want := []string{"commit"}; !slices.Equal(calls, want) {
		t.Errorf("an Update of the Maintenance calls %v, want %v", calls, want)
	}
	if _, ok := new(DB).writer().(goDriver); !ok {
		t.Errorf("a DB that Open does not build has the driver %T, want the Go driver", new(DB).writer())
	}
}

// TestDriverNamedOnce parses the files of the package that are not tests: the field driver of Options is named once, in
// the function that reads it. The forbidigo rule does not see the key of a composite literal.
func TestDriverNamedOnce(t *testing.T) {
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var found []string
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			ast.Inspect(decl, func(n ast.Node) bool {
				var id *ast.Ident
				switch n := n.(type) {
				case *ast.SelectorExpr:
					id = n.Sel
				case *ast.KeyValueExpr:
					id, _ = n.Key.(*ast.Ident)
				}
				if id != nil && id.Name == "driver" {
					where := name + ":"
					if fn, ok := decl.(*ast.FuncDecl); ok {
						where += fn.Name.Name
					}
					found = append(found, fmt.Sprintf("%s (%v)", where, fset.Position(id.Pos())))
				}
				return true
			})
		}
	}
	if len(found) != 1 || !strings.HasPrefix(found[0], "db.go:open ") {
		t.Errorf("the field driver is named at %q, want only in db.go:open", found)
	}
}

// TestCheckpointStopsAfterFailedSync stops a store by a failed sync of the record of an Update while an automatic
// checkpoint, which runs beside the Updates, waits at a hook point: the checkpoint does no operation after the failure
// and returns the error that stopped the store, and what it has left is what CollectGarbage removes after a restart.
func TestCheckpointStopsAfterFailedSync(t *testing.T) {
	checkpointStopsAfterFailedSync(t, goEngine)
}

func checkpointStopsAfterFailedSync(t *testing.T, e engine) {
	for _, c := range []struct {
		name  string
		point string // where the checkpoint waits
		temps int    // the temporary files that it leaves
		ckp   bool   // the checkpoint is in place
		fails bool   // the hook returns an error, which the engine ignores at this point
	}{
		{"before its file", "checkpoint:begin", 0, false, true},
		{"before the rename", "checkpoint:synced", 1, false, false},
		{"before the sync of the directory", "checkpoint:renamed", 0, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			reached, release := make(chan struct{}, 1), make(chan struct{})
			o := e.options(Options{CheckpointBytes: 200, Hook: func(p string) error {
				if p == c.point {
					reached <- struct{}{}
					<-release
					if c.fails {
						return errors.New("the hook fails")
					}
				}
				return nil
			}})
			fsys, db := newSim(t, o)
			var once sync.Once
			free := func() { once.Do(func() { close(release) }) }
			defer free() // so that Close does not wait forever when the test fails
			for i := range 3 {
				putKey(t, db, 1, fmt.Sprintf("k%d", i), strings.Repeat("v", 30))
			}
			wait(t, reached, "checkpoint")
			want := dump(t, db)

			fsys.Inject(simfs.Fault{Match: on(simfs.OpSync, seg1), Err: syscall.EIO, Drop: true, Times: 1})
			err := db.Update(ctx, putF(1, "lost", "x"))
			if !errors.Is(err, ErrFailed) || !errors.Is(err, syscall.EIO) {
				t.Fatalf("the Update whose sync fails returned %v", err)
			}
			record := recordOps(fsys)
			free()
			db.ckptWG.Wait() // it has ended
			for _, op := range record() {
				if op.N > 0 {
					t.Errorf("the checkpoint went on after the failed sync: %v", op)
				}
			}
			if s := db.Stats(); s.CheckpointErrors != 1 || s.LastCheckpointError != err.Error() {
				t.Errorf("the checkpoint ended with %d errors, the last %q, want the error of the stop, %q", s.CheckpointErrors,
					s.LastCheckpointError, err)
			}
			if got := len(ckpTemps(fsys)); got != c.temps {
				t.Errorf("%d temporary files of checkpoints, want %d", got, c.temps)
			}
			if got := exists(t, fsys, "checkpoint"); got != c.ckp {
				t.Errorf("the checkpoint is in place: %v, want %v", got, c.ckp)
			}
			closeDB(t, db)

			// After a restart, which keeps what the page cache had: the garbage goes, and the store has the 3 Updates.
			restarted := fsys.Crash(keepAll(fsys))
			again := reopen(t, restarted, Options{})
			res, err := (&Maintenance{db: again}).CollectGarbage(ctx)
			if err != nil || res.Temps != c.temps {
				t.Errorf("CollectGarbage: %+v, %v, want %d temporary files", res, err, c.temps)
			}
			if got := len(ckpTemps(restarted)); got != 0 {
				t.Errorf("%d temporary files of checkpoints after CollectGarbage", got)
			}
			if got := dump(t, again); got != want {
				t.Errorf("after the restart:\n%s\nwant\n%s", got, want)
			}
		})
	}
}

// TestCheckpointStopsAtEachOperation stops the store once for each counted operation of a checkpoint, just after the
// operation begins: the checkpoint does no other operation, and returns the error of the stop, unless that operation is
// its last one. A stop before the first operation leaves no operation at all. The body is larger than the buffer that it
// is written through, so that a stop comes between two writes of it.
func TestCheckpointStopsAtEachOperation(t *testing.T) {
	checkpointStopsAtEachOperation(t, goEngine)
}

func checkpointStopsAtEachOperation(t *testing.T, e engine) {
	stop := errors.New("planted")
	build := func(t *testing.T) (*simfs.FS, *DB) {
		fsys, db := newSim(t, e.options(Options{CheckpointBytes: -1}))
		putKey(t, db, 1, "a", "1")
		putKey(t, db, 1, "big", strings.Repeat("b", 100<<10))
		return fsys, db
	}
	// kinds returns the operations of ops that are counted, as text without the name of the temporary file.
	kinds := func(ops []simfs.Op) []string {
		var out []string
		for _, op := range ops {
			if op.N > 0 {
				p := op.Path
				if strings.HasPrefix(p, ".tmp-checkpoint-") {
					p = ".tmp-checkpoint-"
				}
				out = append(out, fmt.Sprintf("%v %s %d %d", op.Kind, p, op.Off, op.Len))
			}
		}
		return out
	}
	checkpoint := func(db *DB) error {
		db.ckptMu.Lock()
		defer db.ckptMu.Unlock()
		return db.checkpointLocked(db.cur.Load())
	}
	fsys, db := build(t)
	record := recordOps(fsys)
	if err := checkpoint(db); err != nil {
		t.Fatal(err)
	}
	clean := kinds(record())
	writes, renamed := 0, -1
	for i, op := range clean {
		switch {
		case strings.HasPrefix(op, "write "):
			writes++
		case strings.HasPrefix(op, "rename "):
			renamed = i
		}
	}
	if len(clean) < 6 || writes < 3 || renamed < 0 {
		t.Fatalf("the checkpoint makes the operations %q", clean)
	}

	for j := -1; j < len(clean); j++ {
		t.Run(fmt.Sprintf("after %d operations", j+1), func(t *testing.T) {
			fsys, db := build(t)
			first := fsys.Counted()
			record := recordOps(fsys)
			if j < 0 {
				_ = db.fail(stop)
			} else {
				fsys.Inject(simfs.Fault{Err: errors.New("never"), Match: func(op simfs.Op) bool {
					if op.N == first+1+j {
						_ = db.fail(stop)
					}
					return false
				}})
			}
			err := checkpoint(db)
			ops := kinds(record())
			if j == len(clean)-1 {
				// The last operation has been made: there is nothing to stop.
				if err != nil || !slices.Equal(ops, clean) {
					t.Errorf("a stop during the last operation: %v, %q", err, ops)
				}
				return
			}
			if !errors.Is(err, ErrFailed) || !errors.Is(err, stop) {
				t.Errorf("the checkpoint returned %v, want the error of the stop", err)
			}
			if want := clean[:j+1]; !slices.Equal(ops, want) {
				t.Errorf("the operations after the stop %q, want %q", ops, want)
			}
			if temps := len(ckpTemps(fsys)); temps != btoi(j >= 0 && j < renamed) {
				t.Errorf("%d temporary files", temps)
			}
			if got := exists(t, fsys, "checkpoint"); got != (j >= renamed) {
				t.Errorf("the checkpoint is in place: %v", got)
			}
			if db.ckp != (ckpMark{}) {
				t.Errorf("the store has the checkpoint %+v", db.ckp)
			}
		})
	}
}

// TestCheckpointFailureAfterStop stops the store while the checkpoint makes the operation that fails: it returns its own
// error, and does not remove its temporary file, which is one more operation.
func TestCheckpointFailureAfterStop(t *testing.T) {
	checkpointFailureAfterStop(t, goEngine)
}

func checkpointFailureAfterStop(t *testing.T, e engine) {
	fsys, db := newSim(t, e.options(Options{CheckpointBytes: -1}))
	putKey(t, db, 1, "a", "1")
	fsys.Inject(simfs.Fault{Err: syscall.EIO, Times: 1, Match: func(op simfs.Op) bool {
		if op.Kind != simfs.OpSync || !strings.HasPrefix(op.Path, ".tmp-checkpoint-") {
			return false
		}
		_ = db.fail(errors.New("planted"))
		return true
	}})
	record := recordOps(fsys)
	db.ckptMu.Lock()
	err := db.checkpointLocked(db.cur.Load())
	db.ckptMu.Unlock()
	if !errors.Is(err, syscall.EIO) || errors.Is(err, ErrFailed) {
		t.Errorf("the checkpoint returned %v, want the error of its sync", err)
	}
	for _, op := range record() {
		if op.Kind == simfs.OpRemove {
			t.Errorf("the checkpoint went on after the stop: %v", op)
		}
	}
	if got := len(ckpTemps(fsys)); got != 1 {
		t.Errorf("%d temporary files of checkpoints, want 1", got)
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}
