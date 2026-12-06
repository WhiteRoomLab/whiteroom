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
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/simfs"
	"github.com/WhiteRoomLab/whiteroom/internal/logdb/vfs"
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
		im := *goImpl
		im.name, im.newDriver = "spy", func(db *DB) writeDriver { return spyDriver{goDriver{db}, mu, calls} }
		o.impl = &im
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

// TestDefaultImpl checks that a DB whose options name no impl runs the default of the build.
func TestDefaultImpl(t *testing.T) {
	_, db := newSim(t, Options{})
	if got := db.using.name; got != wantDefaultImpl {
		t.Errorf("the default impl is %q, want %q", got, wantDefaultImpl)
	}
	if _, ok := db.writer().(goDriver); ok != (wantDefaultImpl == "go") {
		t.Errorf("the driver of the default impl is %T", db.writer())
	}
	_, db = newSim(t, goEngine.options(Options{}))
	if got := db.using.name; got != "go" {
		t.Errorf("the impl of goEngine is %q, want go", got)
	}
}

// TestDecideThroughImpl checks that Open, OpenReader (with and without a writer that runs) and the Check of Inspect
// decide with the decide of the impl of their options, once each.
func TestDecideThroughImpl(t *testing.T) {
	ctx := context.Background()
	fsys, db := newSim(t, Options{})
	if err := db.Update(ctx, putF(1, "a", "1")); err != nil {
		t.Fatal(err)
	}
	closeDB(t, db)
	var calls []bool // whether the call had a limit
	base := defaultImpl()
	counting := *base
	counting.decide = func(fsys vfs.FS, lim *headSlot, read readFunc) (*recovery, error) {
		calls = append(calls, lim != nil)
		return base.decide(fsys, lim, read)
	}
	o := Options{impl: &counting}
	check := func(what string, want ...bool) {
		t.Helper()
		if !slices.Equal(calls, want) {
			t.Errorf("%s decides with limits %v, want %v", what, calls, want)
		}
		calls = nil
	}
	rd := openReader(t, fsys, o)
	check("OpenReader without a writer", false)
	closeDB(t, rd)
	db = reopen(t, fsys, o)
	check("Open", false)
	rd = openReader(t, fsys, o)
	check("OpenReader beside a writer", true)
	closeDB(t, rd)
	closeDB(t, db)
	err := Inspect(ctx, fsys, o, func(in *Inspection) error {
		return in.Check(ctx, func(p Problem) bool {
			t.Errorf("a problem in a store that was closed: %+v", p)
			return true
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	check("Check", false)
}

// TestDriverNamedOnce parses the files of the package that are not tests: the field impl of Options is named once, in
// the function that reads it; the field using of DB only in open, which sets it; and the field drv of DB only in the
// functions that set it and read it. No composite literal of Options or DB leaves out its keys, which could set them
// without naming them. The forbidigo rule does not see the key of a composite literal, nor using and drv.
func TestDriverNamedOnce(t *testing.T) {
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	found := map[string][]string{}
	var unkeyed []string
	// isSeam reports whether e is the type of a struct that has a field of the seam, or a pointer to it.
	isSeam := func(e ast.Expr) bool {
		if star, ok := e.(*ast.StarExpr); ok {
			e = star.X
		}
		id, ok := e.(*ast.Ident)
		return ok && (id.Name == "Options" || id.Name == "DB")
	}
	// leavesKeys reports whether lit lists the fields of a struct without their names.
	leavesKeys := func(lit *ast.CompositeLit) bool {
		if len(lit.Elts) == 0 {
			return false
		}
		_, keyed := lit.Elts[0].(*ast.KeyValueExpr)
		return !keyed
	}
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
			where := name + ":"
			if fn, ok := decl.(*ast.FuncDecl); ok {
				where += fn.Name.Name
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				var id *ast.Ident
				switch n := n.(type) {
				case *ast.SelectorExpr:
					id = n.Sel
				case *ast.KeyValueExpr:
					id, _ = n.Key.(*ast.Ident)
				case *ast.CompositeLit:
					// The elements of a literal of a slice, an array or a map of such structs have no type of their own.
					var elems []ast.Expr
					switch typ := n.Type.(type) {
					case *ast.ArrayType:
						if isSeam(typ.Elt) {
							elems = n.Elts
						}
					case *ast.MapType:
						if isSeam(typ.Value) {
							elems = n.Elts
						}
					default:
						if n.Type != nil && isSeam(n.Type) && leavesKeys(n) {
							unkeyed = append(unkeyed, fmt.Sprintf("%s (%v)", where, fset.Position(n.Pos())))
						}
					}
					for _, e := range elems {
						if kv, ok := e.(*ast.KeyValueExpr); ok {
							e = kv.Value
						}
						if lit, ok := e.(*ast.CompositeLit); ok && lit.Type == nil && leavesKeys(lit) {
							unkeyed = append(unkeyed, fmt.Sprintf("%s (%v)", where, fset.Position(lit.Pos())))
						}
					}
				}
				if id != nil && (id.Name == "impl" || id.Name == "using" || id.Name == "drv") {
					found[id.Name] = append(found[id.Name], fmt.Sprintf("%s (%v)", where, fset.Position(id.Pos())))
				}
				return true
			})
		}
	}
	for name, want := range map[string][]string{
		"impl":  {"db.go:pickImpl"},
		"using": {"db.go:open"},
		"drv":   {"db.go:open", "driver.go:writer", "driver.go:writer"},
	} {
		var got []string
		for _, place := range found[name] {
			got = append(got, strings.Fields(place)[0])
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("the field %s is named at %q, want only in %q", name, found[name], want)
		}
	}
	if len(unkeyed) > 0 {
		t.Errorf("composite literals of Options or DB that leave out their keys: %q", unkeyed)
	}
}

// overlapNames are the functions and types of the Go engine that overlap the core, which the impl routes.
var overlapNames = []string{
	"decide", "readCheckpoint", "scanGeneration", "checkpointFit", "parseSegHeader", "appendSegHeader", "parseFrame",
	"appendFrame", "parseBody", "appendCommit", "appendBase", "appendBaseEnd", "parseHead", "appendHeadSlot",
	"parseObjHeader", "appendObjHeader", "parseCheckpoint", "appendCkpHeader", "writeCheckpointBody",
	"goDriver", "goCodec", "goImpl",
}

// overlapAllowed lists, by file and function, the places of the production files of both builds that may name the Go
// functions and types of overlapNames. The methods of goCodec only forward to them.
func overlapAllowed() map[string][]string {
	return map[string][]string{
		// The Go impl, and the places that pick or build on it.
		"impl.go:goImpl":           {"decide", "goCodec", "goDriver", "readCheckpoint", "scanGeneration"},
		"impl.go:goCodec.*":        overlapNames[:19],
		"impl_go.go:defaultImpl":   {"goImpl"},
		"impl_core.go:coreImpl":    {"goDriver"},
		"core_write.go:coreDriver": {"goDriver"},
		"driver.go:DB.writer":      {"goDriver"},
		// The Go implementations among themselves.
		"checkpoint.go:readCheckpoint":       {"parseCheckpoint"},
		"recover.go:decide":                  {"readCheckpoint"},
		"recover.go:checkFirstSegment":       {"parseSegHeader"},
		"recover.go:recovery.fromCheckpoint": {"goCodec"},
		"recover.go:scan.segment":            {"parseBody", "parseFrame", "parseSegHeader"},
		"recover.go:findRecord":              {"parseFrame"},
		"salvage.go:scanGeneration":          {"checkpointFit"},
		"salvage.go:decodeHeader":            {"parseSegHeader"},
		"salvage.go:readFrame":               {"goCodec"},
		// The refresh of a reader, which stays Go.
		"reader.go:reader.toHead":    {"goCodec"},
		"reader.go:reader.emptyTail": {"parseSegHeader"},
	}
}

// TestOverlapOnlyThroughImpl parses the files of the package that are not tests, of both builds: the Go functions that
// overlap the core are named only where the Go impl is made, in the Go implementations among themselves and in the
// reader's refresh, which stays Go. Everything else goes through the impl, so that a build with the core cannot run the
// Go code by mistake.
func TestOverlapOnlyThroughImpl(t *testing.T) {
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	found := map[string][]string{} // file:function to the names that it uses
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
			where, roots := name+":", []ast.Node{}
			switch d := decl.(type) {
			case *ast.FuncDecl:
				where += d.Name.Name
				if d.Recv != nil {
					typ := d.Recv.List[0].Type
					if star, ok := typ.(*ast.StarExpr); ok {
						typ = star.X
					}
					if id, ok := typ.(*ast.Ident); ok {
						where = name + ":" + id.Name + "." + d.Name.Name
					}
				}
				roots = append(roots, d.Type)
				if d.Body != nil {
					roots = append(roots, d.Body)
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.ValueSpec:
						where = name + ":" + s.Names[0].Name
						if s.Type != nil {
							roots = append(roots, s.Type)
						}
						for _, v := range s.Values {
							roots = append(roots, v)
						}
					case *ast.TypeSpec:
						where = name + ":" + s.Name.Name
						roots = append(roots, s.Type)
					}
				}
			}
			use := func(id *ast.Ident) {
				if slices.Contains(overlapNames, id.Name) {
					found[where] = append(found[where], id.Name)
				}
			}
			var walk func(n ast.Node) bool
			walk = func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.Field:
					// The names of fields and of methods of an interface are not uses.
					ast.Inspect(n.Type, walk)
					return false
				case *ast.KeyValueExpr:
					// A key is a field name, not a use.
					if _, ok := n.Key.(*ast.Ident); ok {
						ast.Inspect(n.Value, walk)
						return false
					}
				case *ast.SelectorExpr:
					// A method or a field after the dot goes through its value, except the embedded Go driver.
					ast.Inspect(n.X, walk)
					if n.Sel.Name == "goDriver" {
						use(n.Sel)
					}
					return false
				case *ast.Ident:
					use(n)
				}
				return true
			}
			for _, root := range roots {
				ast.Inspect(root, walk)
			}
		}
	}
	allowed := overlapAllowed()
	for where, used := range found {
		slices.Sort(used)
		used = slices.Compact(used)
		found[where] = used
		want, ok := allowed[where]
		if !ok && strings.HasPrefix(where, "impl.go:goCodec.") {
			want, ok = allowed["impl.go:goCodec.*"], true
		}
		for _, u := range used {
			if !ok || !slices.Contains(want, u) {
				t.Errorf("%s names %s, which only the Go impl may: go through the impl", where, u)
			}
		}
	}
	for where, want := range allowed {
		if strings.HasSuffix(where, ".*") {
			continue
		}
		for _, w := range want {
			if !slices.Contains(found[where], w) {
				t.Errorf("%s does not name %s: take it off the list", where, w)
			}
		}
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

// TestCheckpointStopRacesUpdate starts a checkpoint in the background and fails the sync of the record of the next Update,
// with nothing that orders the two goroutines: the tests above hand over through channels, which order the stop before
// the next read of the checkpoint, so that -race cannot see a flag of the stop that is not atomic. The checkpoint ends
// before the stop or returns its error, and removes no file after it.
func TestCheckpointStopRacesUpdate(t *testing.T) {
	checkpointStopRacesUpdate(t, goEngine)
}

func checkpointStopRacesUpdate(t *testing.T, e engine) {
	ctx := context.Background()
	overlapped := 0
	for round := range 20 {
		fsys, db := newSim(t, e.options(Options{CheckpointBytes: 100 << 10, Hook: func(p string) error {
			if p == "checkpoint:begin" {
				time.Sleep(time.Duration(round%5) * 300 * time.Microsecond)
			}
			return nil
		}}))
		for k := range 3 {
			putKey(t, db, 1, fmt.Sprintf("big%d", k), strings.Repeat("b", 40<<10))
		}
		var stopped atomic.Bool
		var removedAfter atomic.Int64
		fsys.Inject(simfs.Fault{Err: errors.New("never"), Match: func(op simfs.Op) bool {
			if op.Kind == simfs.OpRemove && strings.HasPrefix(op.Path, ".tmp-checkpoint-") && stopped.Load() {
				removedAfter.Add(1)
			}
			return false
		}})
		fsys.Inject(simfs.Fault{Match: on(simfs.OpSync, seg1), Err: syscall.EIO, Drop: true, Times: 1})
		err := db.Update(ctx, putF(1, "lost", "x"))
		if !errors.Is(err, ErrFailed) {
			t.Fatalf("round %d: the Update whose sync fails returned %v", round, err)
		}
		stopped.Store(true)
		db.ckptWG.Wait()
		if s := db.Stats(); s.CheckpointErrors > 0 {
			overlapped++
			if s.LastCheckpointError != err.Error() {
				t.Errorf("round %d: the checkpoint failed with %q, not with the error of the stop", round, s.LastCheckpointError)
			}
		}
		if n := removedAfter.Load(); n > 0 {
			t.Errorf("round %d: the checkpoint removed %d files after the stop", round, n)
		}
		closeDB(t, db)
	}
	if overlapped == 0 {
		t.Error("no checkpoint was running when the store stopped")
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}
