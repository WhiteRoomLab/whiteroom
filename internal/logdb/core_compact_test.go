//go:build linux && cgo && whiteroom_core

package logdb

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/vfs"
	"github.com/WhiteRoomLab/whiteroom/internal/vfs/simfs"
)

var errCompactHook = errors.New("the hook of the compaction fails")

// compactShape is a compaction that the engines of the Go code and of the core run from copies of the same store, with a
// fault, a hook that fails or a context that ends, and what the store does after it.
type compactShape struct {
	name    string
	o       Options
	updates int  // the commits of the store; none for a store that Create has made
	big     bool // one more commit, of a value that nearly fills a record
	upgrade bool // the store is of version 1, the run of version 2
	leave   bool // a compaction that failed has left a new generation before it
	late    bool // with leave: it has left all of it, in many segments, as it failed at the sync of the base-end
	bytes   int  // baseBytes, if not 0
	maxBody int  // if not 0
	fails   bool // the compaction returns an error
	rw      Rewrite

	// What goes wrong in the compaction: a fault, which fires from the hook point after on if there is one, or a hook that
	// fails at the point hook, or a context that ends after left calls of Err.
	fault       func() simfs.Fault
	after, hook string
	left        int

	// chain: a second compaction follows the first with no Update between, which fails at the hook hook2 if there is one.
	chain bool
	hook2 string

	// The calls that the simulated file system does not count: the first Close or Open, in the compaction, of a file whose
	// name matches fails.
	closeFails, openFails func(name string) bool
}

// failingFS is a file system whose first Close of a file that closeFails names, and first Open that openFails names, fail
// while armed: the simulated file system counts neither, so a fault cannot make them fail. The Close still closes the file.
type failingFS struct {
	vfs.FS
	armed func() bool
	hit   *bool
	sh    *compactShape
}

type failingFile struct {
	vfs.File
	name string
	fsys failingFS
}

func (f failingFS) fails(match func(string) bool, name string) bool {
	if !f.armed() || *f.hit || match == nil || !match(name) {
		return false
	}
	*f.hit = true
	return true
}

func (f failingFS) Open(name string) (vfs.File, error) {
	if f.fails(f.sh.openFails, name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: syscall.EIO}
	}
	file, err := f.FS.Open(name)
	if err != nil {
		return file, err
	}
	return failingFile{file, name, f}, nil
}

func (f failingFS) OpenFile(name string, flag int, perm fs.FileMode) (vfs.File, error) {
	file, err := f.FS.OpenFile(name, flag, perm)
	if err != nil {
		return file, err
	}
	return failingFile{file, name, f}, nil
}

func (f failingFile) Close() error {
	err := f.File.Close()
	if err == nil && f.fsys.fails(f.fsys.sh.closeFails, f.name) {
		return &fs.PathError{Op: "close", Path: f.name, Err: syscall.EIO}
	}
	return err
}

var dropTwo = Rewrite{Value: func(table uint32, _, value []byte) ([]byte, bool) { return value, table != 2 }}

func compactShapes() []compactShape {
	small := Options{SegmentBytes: 400, Placement: Hybrid, Threshold: 100, CheckpointBytes: -1}
	matrix := func(p Placement) Options { return matrixOptions(p) }
	gen := func(n uint64) func(kind simfs.OpKind) func(simfs.Op) bool {
		return func(kind simfs.OpKind) func(simfs.Op) bool {
			return func(op simfs.Op) bool {
				return op.Kind == kind && strings.HasPrefix(op.Path, fmt.Sprintf("log/%016x-", n))
			}
		}
	}
	gen1, gen2 := gen(1), gen(2)
	records := func(op simfs.Op) bool { return gen2(simfs.OpWrite)(op) && op.Off > 0 }
	faultOf := func(match func(simfs.Op) bool, err error) func() simfs.Fault {
		return func() simfs.Fault { return simfs.Fault{Match: match, Err: err, Times: 1} }
	}
	// nth matches the n-th operation of kind, in a run of the fault.
	nth := func(kind simfs.OpKind, n int, match func(simfs.Op) bool) func() simfs.Fault {
		return func() simfs.Fault {
			count := 0
			return simfs.Fault{Err: syscall.EIO, Times: 1, Match: func(op simfs.Op) bool {
				if op.Kind != kind || !match(op) {
					return false
				}
				count++
				return count == n
			}}
		}
	}
	objects := func(op simfs.Op) bool { return strings.HasPrefix(op.Path, "objects/") }
	gen1Segment := func(name string) bool { return strings.HasPrefix(name, fmt.Sprintf("log/%016x-", 1)) }
	shapes := []compactShape{
		{name: "plain", o: matrix(Hybrid), updates: 8, rw: dropTwo},
		{name: "plain files", o: matrix(Files), updates: 8},
		{name: "plain inline", o: matrix(Inline), updates: 6, rw: dropTwo},
		{name: "a base in many segments", o: small, updates: 10, bytes: 200, rw: dropTwo},
		{name: "an empty store", o: matrix(Hybrid)},
		{name: "after a compaction that failed", o: small, updates: 8, leave: true, bytes: 200},
		{name: "after a compaction that failed in many segments", o: small, updates: 10, leave: true, late: true, bytes: 200},
		{name: "files written again", o: matrix(Files), updates: 8, upgrade: true},
		{name: "files written again in many segments", o: small, updates: 8, upgrade: true, bytes: 200, rw: dropTwo},
		{name: "files written again after a compaction that failed", o: matrix(Hybrid), updates: 8, upgrade: true, leave: true},
		{name: "a segment replaced", o: matrix(Hybrid), upgrade: true},
		{name: "a segment replaced, create fails", o: matrix(Hybrid), upgrade: true, fails: true,
			fault: faultOf(func(op simfs.Op) bool {
				return op.Kind == simfs.OpCreate && strings.HasPrefix(op.Path, ".tmp-segment-")
			},
				syscall.ENOSPC)},
		{name: "a segment replaced, write fails", o: matrix(Hybrid), upgrade: true, fails: true,
			fault: faultOf(func(op simfs.Op) bool { return op.Kind == simfs.OpWrite && strings.HasPrefix(op.Path, ".tmp-segment-") },
				syscall.EIO)},
		{name: "a segment replaced, sync fails", o: matrix(Hybrid), upgrade: true, fails: true,
			fault: faultOf(func(op simfs.Op) bool { return op.Kind == simfs.OpSync && strings.HasPrefix(op.Path, ".tmp-segment-") },
				syscall.EIO)},
		{name: "a segment replaced, rename fails", o: matrix(Hybrid), upgrade: true, fails: true,
			fault: faultOf(func(op simfs.Op) bool {
				return op.Kind == simfs.OpRename && strings.HasPrefix(op.Path, ".tmp-segment-")
			},
				syscall.EIO)},
		{name: "a segment replaced, sync of log fails", o: matrix(Hybrid), upgrade: true, fails: true,
			fault: faultOf(on(simfs.OpSyncDir, "log"), syscall.EIO)},
		{name: "a segment replaced, sync of the root fails", o: matrix(Hybrid), upgrade: true, fails: true,
			fault: faultOf(on(simfs.OpSyncDir, "."), syscall.EIO)},
		{name: "create", o: small, updates: 8, fails: true, fault: faultOf(gen2(simfs.OpCreate), syscall.ENOSPC)},
		{name: "header write", o: small, updates: 8, fails: true, fault: faultOf(gen2(simfs.OpWrite), syscall.EIO)},
		{name: "base write", o: small, updates: 8, bytes: 200, fails: true,
			fault: func() simfs.Fault { return simfs.Fault{Match: records, Err: syscall.ENOSPC, Short: 7, Times: 1} }},
		{name: "rollover", o: small, updates: 8, bytes: 200, fails: true,
			fault: faultOf(on(simfs.OpCreate, segName(2, 2)), syscall.ENOSPC)},
		{name: "rollover header write", o: small, updates: 8, bytes: 200, fails: true,
			fault: faultOf(func(op simfs.Op) bool { return op.Kind == simfs.OpWrite && op.Path == segName(2, 2) }, syscall.EIO)},
		{name: "rollover sync", o: small, updates: 8, bytes: 200, fails: true,
			fault: faultOf(on(simfs.OpSync, segName(2, 1)), syscall.EIO)},
		{name: "hook compact:base", o: small, updates: 8, fails: true, hook: "compact:base"},
		{name: "sync of a segment", o: small, updates: 8, fails: true, fault: faultOf(gen2(simfs.OpSync), syscall.EIO)},
		{name: "sync of log", o: small, updates: 8, fails: true, fault: faultOf(on(simfs.OpSyncDir, "log"), syscall.EIO)},
		{name: "base-end write", o: small, updates: 8, fails: true, after: "compact:base", fault: faultOf(records, syscall.EIO)},
		{name: "base-end sync", o: small, updates: 8, fails: true, after: "compact:base",
			fault: func() simfs.Fault {
				return simfs.Fault{Match: gen2(simfs.OpSync), Err: syscall.EIO, Drop: true, Times: 1}
			}},
		{name: "checkpoint", o: small, updates: 8, fails: true, fault: faultOf(ckpTemp(simfs.OpSync), syscall.EIO)},
		{name: "two compactions, the first fails at the checkpoint, the second ends", o: small, updates: 8, fails: true, chain: true,
			fault: faultOf(ckpTemp(simfs.OpSync), syscall.EIO)},
		{name: "two compactions, the first fails at the checkpoint, the second fails at the base", o: small, updates: 8, fails: true,
			chain: true, hook2: "compact:base", fault: faultOf(ckpTemp(simfs.OpSync), syscall.EIO)},
		{name: "head", o: small, updates: 8, fault: faultOf(func(op simfs.Op) bool {
			return op.Kind == simfs.OpWrite && op.Path == "head"
		}, syscall.EIO)},
		{name: "delete", o: small, updates: 8, fails: true, fault: faultOf(gen1(simfs.OpRemove), syscall.EIO)},
		{name: "sync of log after the deletes", o: small, updates: 8, fails: true, after: "compact:delete",
			fault: faultOf(on(simfs.OpSyncDir, "log"), syscall.EIO)},
		{name: "the list of the old generation", o: small, updates: 8, fails: true,
			fault: nth(simfs.OpReadDir, 2, on(simfs.OpReadDir, "log"))},
		{name: "the list of the segments", o: small, updates: 8, fails: true, fault: nth(simfs.OpReadDir, 1, on(simfs.OpReadDir, "log"))},
		{name: "a file of an object cannot be read", o: matrix(Files), updates: 8, upgrade: true, fails: true,
			fault: nth(simfs.OpOpen, 2, objects)},
		{name: "a file of an object is not synced", o: matrix(Files), updates: 8, upgrade: true, fails: true,
			fault: nth(simfs.OpSync, 1, func(op simfs.Op) bool { return objects(op) && strings.Contains(op.Path, "/.tmp-") })},
		{name: "a file of an object cannot be made", o: matrix(Files), updates: 8, upgrade: true, fails: true,
			fault: faultOf(func(op simfs.Op) bool { return op.Kind == simfs.OpCreate && isRewrite(op) }, syscall.ENOSPC)},
		{name: "a file of an object is not written", o: matrix(Files), updates: 8, upgrade: true, fails: true,
			fault: faultOf(func(op simfs.Op) bool { return op.Kind == simfs.OpWrite && isRewrite(op) }, syscall.ENOSPC)},
		{name: "a file of an object is not renamed", o: matrix(Files), updates: 8, upgrade: true, fails: true,
			fault: faultOf(func(op simfs.Op) bool { return op.Kind == simfs.OpRename && isRewrite(op) }, syscall.EIO)},
		{name: "the second file of an object is not renamed", o: matrix(Files), updates: 8, upgrade: true, fails: true,
			fault: nth(simfs.OpRename, 2, isRewrite)},
		{name: "the directory of objects is not synced", o: matrix(Files), updates: 8, upgrade: true, fails: true,
			fault: nth(simfs.OpSyncDir, 1, objects)},
		{name: "a segment of another generation is not removed", o: small, updates: 8, leave: true, bytes: 200, fails: true,
			fault: faultOf(gen2(simfs.OpRemove), syscall.EIO)},
		{name: "the second segment of another generation is not removed", o: small, updates: 10, leave: true, late: true, bytes: 200,
			fails: true, fault: nth(simfs.OpRemove, 2, gen2(simfs.OpRemove))},
		{name: "log is not synced after the segments of another generation are removed", o: small, updates: 8, leave: true,
			bytes: 200, fails: true, fault: nth(simfs.OpSyncDir, 1, on(simfs.OpSyncDir, "log"))},
		{name: "the file of an object is not closed", o: matrix(Files), updates: 8, upgrade: true, fails: true,
			closeFails: func(name string) bool { return strings.HasPrefix(name, "objects/") && strings.Contains(name, "/.tmp-") }},
		{name: "a segment of the old generation cannot be opened to read the events", o: small, updates: 8, fails: true, bytes: 200, openFails: gen1Segment},
		{name: "a base record too large", o: Options{Placement: Hybrid, Threshold: 100, CheckpointBytes: -1}, big: true, maxBody: 400,
			fails: true, rw: Rewrite{Value: func(_ uint32, _, v []byte) ([]byte, bool) { return append(v, "ten bytes!"...), true }}},
	}
	for _, left := range []int{1, 2, 3, 4} {
		shapes = append(shapes, compactShape{name: fmt.Sprintf("a context that ends after %d", left), o: small, updates: 8, bytes: 200,
			fails: true, left: left})
		shapes = append(shapes, compactShape{name: fmt.Sprintf("a context that ends after %d, files written again", left),
			o: matrix(Files), updates: 8, upgrade: true, fails: true, left: left})
	}
	return shapes
}

func shapeUpdate(i int) *update {
	return &update{
		puts:    []keyValue{setKey(1, fmt.Sprintf("k%03d", i), strings.Repeat("v", 30+i%5*20)), setKey(2, "same", fmt.Sprint(i))},
		objects: [][]byte{[]byte(strings.Repeat(string(rune('a'+i%26)), 60+i%4*50))},
		events:  []string{fmt.Sprintf("event %d", i)},
	}
}

// run makes the run of a shape: it opens the store, compacts it, goes on with Updates, compacts again, and closes it.
func (sh *compactShape) run(tr *tracker, o Options) []string {
	ctx := context.Background()
	var texts []string
	note := func(what string, err error) { texts = append(texts, fmt.Sprintf("%s: %v", what, err)) }
	armed, reached, baseDone, second := false, false, false, false
	forward := o.Hook
	o.Hook = func(p string) error {
		if err := forward(p); err != nil {
			return err
		}
		if p == "compact:base" {
			baseDone = true
		}
		if armed && p == sh.after {
			reached = true
		}
		if armed && ((second && p == sh.hook2) || (!second && p == sh.hook)) {
			return errCompactHook
		}
		return nil
	}
	hit := false
	live := func() bool { return armed }
	fsys := func() vfs.FS { return failingFS{FS: tr.fs(), armed: live, hit: &hit, sh: sh} }
	db, err := Open(fsys(), o)
	note("open", err)
	if err != nil {
		return texts
	}
	m := &Maintenance{db: db}
	if sh.leave {
		tr.fsys.Inject(simfs.Fault{Match: func(op simfs.Op) bool {
			return (baseDone || !sh.late) && op.Kind == simfs.OpSync && strings.HasPrefix(op.Path, "log/0000000000000002-")
		}, Err: syscall.EIO, Times: 1})
		note("compact that fails", m.Compact(ctx, dropTwo))
		note("close", db.Close())
		tr.restart()
		if db, err = Open(fsys(), o); err != nil {
			note("open again", err)
			return texts
		}
		m = &Maintenance{db: db}
	}
	if sh.fault != nil {
		f := sh.fault()
		if sh.after != "" {
			match := f.Match
			f.Match = func(op simfs.Op) bool { return reached && match(op) }
		}
		tr.fsys.Inject(f)
	}
	cctx := ctx
	if sh.left > 0 {
		cctx = &countdownContext{Context: ctx, left: sh.left}
	}
	armed = true
	note("compact", m.Compact(cctx, sh.rw))
	armed = false
	if sh.chain {
		second, armed = true, true
		note("compact second", m.Compact(ctx, sh.rw))
		armed = false
	}
	for i := range 3 {
		note(fmt.Sprintf("update %d", i), db.Update(ctx, shapeUpdate(20+i).run))
	}
	note("compact again", m.Compact(ctx, Rewrite{}))
	note("update", db.Update(ctx, shapeUpdate(30).run))
	note("close", db.Close())
	return texts
}

// TestCoreCompactShapes compacts stores of many shapes, with the faults and the hook that fail, and the context that ends,
// at each place of a compaction and of the replacement of a segment, with the Go engine and the core engine, and finds no
// difference in the files, the counted operations, the hooks, the errors or the Updates after them. It also checks that
// the shapes make the core give every instruction of a compaction and every end.
func TestCoreCompactShapes(t *testing.T) {
	tally := new(instrTally)
	for _, sh := range compactShapes() {
		t.Run(sh.name, func(t *testing.T) {
			if sh.bytes != 0 {
				withBaseBytes(t, sh.bytes)
			}
			if sh.maxBody != 0 {
				old := testKnobs.maxBody
				testKnobs.maxBody = sh.maxBody
				t.Cleanup(func() { testKnobs.maxBody = old })
			}
			updates := make([]*update, sh.updates)
			for i := range updates {
				updates[i] = shapeUpdate(i)
			}
			if sh.big {
				updates = append(updates, &update{puts: []keyValue{setKey(1, "k", strings.Repeat("v", 373))}})
			}
			base, _ := newBase(t, goEngine.options(sh.o), updates...)
			if sh.upgrade {
				withFormatVersion(t, 2)
			}
			k := &engineCase{name: sh.name, run: sh.run}
			want := observeCase(t, goEngine, sh.o, base, k)
			got := observeCase(t, coreEngineSeeing(tally.seen), sh.o, base, k)
			if d := diffStages(want, got); d != "" {
				t.Fatal(d)
			}
			text := strings.Join(want[0].steps, "\n")
			if failed := !strings.Contains(text, "compact: <nil>"); failed != (sh.fails || sh.left > 0) {
				t.Fatalf("the compaction does not do what the shape says (fails: %v):\n%s", sh.fails, text)
			}
		})
	}
	if t.Failed() {
		return
	}
	for _, k := range slices.Sorted(maps.Keys(tally.exits)) {
		if strings.HasPrefix(k, "compact ") {
			t.Logf("%7d %s", tally.exits[k], k)
		}
	}
	var missing []string
	for _, want := range []string{
		"compact want object", "compact want dir", "compact want frame", "compact want end", "compact want old",
		"compact remove otherseg", "compact syncdir log", "compact create objtemp", "compact write objtemp data",
		"compact sync objtemp", "compact close objtemp", "compact rename objtemp", "compact syncdir objdir",
		"compact create genseg", "compact write genseg header", "compact sync genseg", "compact write genseg baseframe",
		"compact point base", "compact point baseend (ignored)", "compact switch genseg", "compact publish",
		"compact checkpoint", "compact point compckp (ignored)", "compact headwrite head (ignored)",
		"compact point delete (ignored)", "compact remove oldseg", "compact done", "compact fail", "compact stop",
		"compact create segtemp", "compact write segtemp header", "compact sync segtemp", "compact rename segtemp",
		"compact switch segtemp", "compact syncdir root", "compact close genseg (ignored)", "compact remove genseg (ignored)",
		"compact close objtemp (ignored)", "compact remove objtemp (ignored)", "compact close segtemp (ignored)",
		"compact remove segtemp (ignored)",
	} {
		if tally.n[want] == 0 {
			missing = append(missing, want)
		}
	}
	if len(missing) > 0 {
		t.Errorf("the shapes make the core give no instruction %q", missing)
	}
	for _, want := range []string{
		"compact stop after compact sync genseg => failed",
		"compact stop after compact write genseg baseframe => failed",
		"compact fail after compact checkpoint => failed",
		"compact fail after compact remove oldseg => failed",
		"compact stop after compact syncdir log => failed",
		"compact fail after compact point base => aborted",
	} {
		hit := false
		for k := range tally.exits {
			if strings.Contains(k, want) {
				hit = true
			}
		}
		if !hit {
			t.Errorf("the shapes make the core end no compaction in the way %q", want)
		}
	}
}
