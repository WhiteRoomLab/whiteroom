//go:build linux && cgo && whiteroom_core

package core

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"sort"
	"testing"
	"unsafe"
)

var wp = Params{Current: 1, MaxBody: 1 << 20}

// step is an instruction that the core is to return, and what Go answers to it. The last step of a script is an end.
type step struct {
	ins Instr
	out Outcome
}

func okSteps(is ...Instr) []step {
	out := make([]step, len(is))
	for i, x := range is {
		out[i] = step{x, OutcomeOK}
	}
	return out
}

// The instructions as the Go engine does them (commit.go, segment.go, recover.go, db.go), written out by hand.

type seg struct{ gen, idx, first uint64 }

func (s seg) on(k InstrKind, r Role) Instr {
	return Instr{Kind: k, Role: r, Gen: s.gen, Seg: s.idx, FirstSeq: s.first}
}

func (s seg) cur(k InstrKind) Instr { return s.on(k, RoleCurSeg) }

func (s seg) frame(off, size int64) Instr {
	i := s.cur(InstrWrite)
	i.What, i.Off, i.Size = WhatFrame, off, size
	return i
}

func (s seg) header(r Role) Instr {
	i := s.on(InstrWrite, r)
	i.What, i.Size = WhatSegHeader, 64
	return i
}

func (s seg) truncate(off int64) Instr {
	i := s.cur(InstrTruncate)
	i.Off = off
	return i
}

func obj(k InstrKind, i uint64) Instr { return Instr{Kind: k, Role: RoleObjTemp, Index: i} }

func objData(i uint64) Instr {
	x := obj(InstrWrite, i)
	x.What = WhatObjData
	return x
}

func dirOf(k InstrKind, d uint8) Instr { return Instr{Kind: k, Role: RoleObjDir, Index: uint64(d)} }
func plain(k InstrKind, r Role) Instr  { return Instr{Kind: k, Role: r} }
func point(p Point) Instr              { return Instr{Kind: InstrPoint, Point: p} }
func end(k InstrKind) Instr            { return Instr{Kind: k} }

func ign(i Instr) Instr {
	i.Ignore = true
	return i
}

func headW() Instr { return Instr{Kind: InstrHeadWrite, Role: RoleHead, Ignore: true, Count: true} }

// The steps that make the temporary file of the object i, in the order of writeObjectFile.
func objFiles(i uint64) []step {
	return okSteps(obj(InstrCreate, i), objData(i), obj(InstrSync, i), obj(InstrClose, i), obj(InstrRename, i))
}

// The steps from the record to the end of a commit, with the frame at off in the segment s.
func record(s seg, off, size int64) []step {
	return append(okSteps(
		s.frame(off, size), point(PointWritten), s.cur(InstrSync), ign(point(PointSynced)), end(InstrPublish),
		ign(point(PointPublished)), headW()), step{ins: end(InstrDone)})
}

func openSteps(in OpenIn) []step {
	s := seg{in.Gen, in.Index, in.FirstSeq}
	var is []Instr
	if in.Torn > 0 {
		is = append(is, Instr{Kind: InstrRemove, Role: RoleTornSeg, Gen: in.Gen, Seg: in.Torn})
	}
	if in.Cut >= 0 {
		is = append(is, s.truncate(in.Cut))
	}
	is = append(is, s.cur(InstrSync), plain(InstrSyncDir, RoleLog), end(InstrPublish), headW())
	return append(okSteps(is...), step{ins: end(InstrDone)})
}

// play checks the instructions that the core returns against the script, answering as it says; with flip, the
// instructions that Go does not look at are answered with an error instead (it must change nothing).
func play(t *testing.T, w *Writer, first Instr, script []step, flip bool) {
	t.Helper()
	got := first
	for i, s := range script {
		if got != s.ins {
			t.Fatalf("instruction %d: %+v, want %+v", i, got, s.ins)
		}
		if terminal(s.ins.Kind) {
			if i != len(script)-1 {
				t.Fatalf("the end is at %d of %d", i, len(script))
			}
			return
		}
		out := s.out
		if flip && s.ins.Ignore {
			out = OutcomeFailed
			if s.ins.Kind == InstrPoint {
				out = OutcomeAborted
			}
		}
		got = w.Next(out)
	}
	t.Fatalf("the script has no end")
}

func openOK(t *testing.T, in OpenIn) *Writer {
	t.Helper()
	w, first := OpenWriter(wp, in)
	play(t, w, first, openSteps(in), false)
	return w
}

// runAll answers Ok to everything until the end, and returns it.
func runAll(w *Writer, first Instr) InstrKind {
	got := first
	for !terminal(got.Kind) {
		got = w.Next(OutcomeOK)
	}
	return got.Kind
}

var stdOpen = OpenIn{Gen: 2, Index: 5, FirstSeq: 100, EndOff: 4096, Cut: -1, Version: 1, HasRecords: true}

const (
	frameSize = 200
	bigLimit  = 1 << 40
	seq       = 777
)

func commitIn(n uint64, limit int64) CommitIn {
	return CommitIn{N: n, FrameLen: frameSize, Seq: seq, Limit: limit}
}

func TestWriteOpen(t *testing.T) {
	for _, c := range []struct {
		name string
		in   OpenIn
	}{
		{"nothing to clean up", stdOpen},
		{"a cut", OpenIn{Gen: 2, Index: 5, FirstSeq: 100, EndOff: 3000, Cut: 3000, Version: 1, HasRecords: true}},
		{"a torn segment", OpenIn{Gen: 2, Index: 5, FirstSeq: 100, EndOff: 4096, Cut: -1, Torn: 6, Version: 1, HasRecords: true}},
		{"a torn segment and a cut", OpenIn{Gen: 7, Index: 1, FirstSeq: 1, EndOff: 64, Cut: 64, Torn: 2, Version: 1}},
	} {
		t.Run(c.name, func(t *testing.T) {
			openOK(t, c.in)
		})
	}
}

// The exits of Open: what it does after each failure.
func TestWriteOpenExits(t *testing.T) {
	in := OpenIn{Gen: 2, Index: 5, FirstSeq: 100, EndOff: 3000, Cut: 3000, Torn: 6, Version: 1, HasRecords: true}
	s := seg{2, 5, 100}
	happy := openSteps(in)
	tails := [][]step{
		{{end(InstrFail), 0}},
		{{end(InstrFail), 0}},
		{{end(InstrStop), 0}},
		{{end(InstrStop), 0}},
	}
	names := []string{"open:remove", "open:truncate", "open:sync", "open:sync-log"}
	if happy[0].ins.Kind != InstrRemove || happy[1].ins != s.truncate(3000) {
		t.Fatalf("the script: %+v", happy[:2])
	}
	for j := range 4 {
		t.Run(names[j], func(t *testing.T) {
			w, first := OpenWriter(wp, in)
			script := slices.Clone(happy[:j])
			script = append(script, step{happy[j].ins, OutcomeFailed})
			script = append(script, tails[j]...)
			play(t, w, first, script, false)
			after := w.BeginCommit(commitIn(0, bigLimit), nil)
			if after != end(InstrStop) {
				t.Errorf("a commit after a failed Open: %+v, want a stop with no I/O", after)
			}
			if got := w.BeginClose(false); got != end(InstrDone) {
				t.Errorf("a close after a failed Open: %+v, want an end with no I/O", got)
			}
		})
	}
	// The head write of Open is counted, and what it answers changes nothing.
	for _, flip := range []bool{false, true} {
		w, first := OpenWriter(wp, stdOpen)
		play(t, w, first, openSteps(stdOpen), flip)
	}
}

// A shape is a commit and the instructions that the engine does for it: the files of the objects, the point
// update:objects, the segment that is made or replaced, and the record.
type shape struct {
	name string
	open OpenIn
	pre  [][]DirEntry // commits that ran before: each with one object in each directory
	cin  CommitIn
	dirs []DirEntry
	objs []step // the files of the objects and their directories, up to the point update:objects
	segs []step // the new or replaced segment, up to its switch and the syncs after it
	kind string // "rollover", "replace" or ""
	sw   int    // the index of the switch in segs, or -1
	fseg seg    // the segment of the frame
	foff int64  // where the frame goes
	next seg    // the segment that goes on after a record that failed: the same unless it was switched
}

func (sh *shape) happy() []step {
	out := slices.Clone(sh.objs)
	out = append(out, step{point(PointObjects), OutcomeOK})
	out = append(out, sh.segs...)
	return append(out, record(sh.fseg, sh.foff, frameSize)...)
}

// The writer, with Open done and the commits that ran before.
func (sh *shape) writer(t *testing.T) *Writer {
	t.Helper()
	w := openOK(t, sh.open)
	for _, dirs := range sh.pre {
		first := w.BeginCommit(commitIn(uint64(len(dirs)), bigLimit), dirs)
		if runAll(w, first) != InstrDone {
			t.Fatalf("the commit before %s does not end", sh.name)
		}
	}
	return w
}

func mkdirs(ds ...uint8) []step {
	var out []step
	for _, d := range ds {
		out = append(out, step{dirOf(InstrMkdir, d), OutcomeOK})
	}
	return out
}

func syncDirs(ds ...uint8) []step {
	out := okSteps(plain(InstrSyncDir, RoleObjects))
	for _, d := range ds {
		out = append(out, step{dirOf(InstrSyncDir, d), OutcomeOK})
	}
	return out
}

func cat(parts ...[]step) []step { return slices.Concat(parts...) }

func shapes() []*shape {
	s5 := seg{2, 5, 100}
	s6 := seg{2, 6, seq}
	verOpen := stdOpen
	verOpen.Version = 2
	emptyOpen := OpenIn{Gen: 2, Index: 5, FirstSeq: 100, EndOff: 64, Cut: -1, Version: 1}
	replOpen := OpenIn{Gen: 2, Index: 5, FirstSeq: 100, EndOff: 64, Cut: -1, Version: 2}
	rollover := cat(okSteps(
		s6.on(InstrCreate, RoleNewSeg), s6.header(RoleNewSeg), s6.on(InstrSync, RoleNewSeg), plain(InstrSyncDir, RoleLog),
		s6.on(InstrSwitch, RoleNewSeg)))
	replace := cat(okSteps(
		s5.on(InstrCreate, RoleSegTemp), s5.header(RoleSegTemp), s5.on(InstrSync, RoleSegTemp),
		s5.on(InstrRename, RoleSegTemp), s5.on(InstrSwitch, RoleSegTemp), plain(InstrSyncDir, RoleLog),
		plain(InstrSyncDir, RoleRoot)))
	two := []DirEntry{{0x0a, 0}, {0x0b, 2}}
	three := cat(mkdirs(0x0a), objFiles(0), objFiles(1), mkdirs(0x0b), objFiles(2), syncDirs(0x0a, 0x0b))
	return []*shape{
		{name: "no object", open: stdOpen, cin: commitIn(0, bigLimit), sw: -1, fseg: s5, foff: 4096, next: s5},
		{name: "objects in two new directories", open: stdOpen, cin: commitIn(3, bigLimit), dirs: two, objs: three, sw: -1,
			fseg: s5, foff: 4096, next: s5},
		{name: "a directory that is known", open: stdOpen, pre: [][]DirEntry{{{0x0a, 0}}}, cin: commitIn(3, bigLimit),
			dirs: two, sw: -1, fseg: s5, foff: 4096 + frameSize, next: s5,
			objs: cat(objFiles(0), objFiles(1), mkdirs(0x0b), objFiles(2), syncDirs(0x0a, 0x0b))},
		{name: "directories that are all known", open: stdOpen, pre: [][]DirEntry{{{0x0a, 0}, {0x0b, 1}}},
			cin: commitIn(2, bigLimit), dirs: []DirEntry{{0x0b, 0}, {0x0a, 1}}, sw: -1, fseg: s5, foff: 4096 + frameSize, next: s5,
			objs: cat(objFiles(0), objFiles(1), okSteps(dirOf(InstrSyncDir, 0x0b), dirOf(InstrSyncDir, 0x0a)))},
		{name: "a record that exactly fills the segment", open: stdOpen, cin: commitIn(0, 4096+frameSize), sw: -1, fseg: s5,
			foff: 4096, next: s5},
		{name: "a record that does not fit", open: stdOpen, cin: commitIn(1, 4096+frameSize-1), dirs: []DirEntry{{0x0c, 0}},
			objs: cat(mkdirs(0x0c), objFiles(0), syncDirs(0x0c)), segs: rollover, kind: "rollover", sw: 4, fseg: s6, foff: 64,
			next: s6},
		{name: "a segment of the previous version, with records", open: verOpen, cin: commitIn(0, bigLimit), segs: rollover,
			kind: "rollover", sw: 4, fseg: s6, foff: 64, next: s6},
		{name: "a segment of the previous version, with none", open: replOpen, cin: commitIn(0, bigLimit), segs: replace,
			kind: "replace", sw: 4, fseg: s5, foff: 64, next: s5},
		{name: "a replaced segment and objects", open: replOpen, cin: commitIn(2, bigLimit), dirs: []DirEntry{{0x0d, 0}},
			objs: cat(mkdirs(0x0d), objFiles(0), objFiles(1), syncDirs(0x0d)), segs: replace, kind: "replace", sw: 4, fseg: s5,
			foff: 64, next: s5},
		{name: "a segment with none, and a limit under its end", open: emptyOpen, cin: commitIn(0, 100), sw: -1, fseg: s5, foff: 64,
			next: s5},
	}
}

func TestWriteShapes(t *testing.T) {
	for _, sh := range shapes() {
		t.Run(sh.name, func(t *testing.T) {
			w := sh.writer(t)
			first := w.BeginCommit(sh.cin, sh.dirs)
			play(t, w, first, sh.happy(), false)
			// What Go does not look at changes nothing.
			w = sh.writer(t)
			first = w.BeginCommit(sh.cin, sh.dirs)
			play(t, w, first, sh.happy(), true)
			// The next commit goes after the record, or in the new segment.
			nextOff := sh.foff + frameSize
			c2 := commitIn(0, bigLimit)
			first = w.BeginCommit(c2, nil)
			play(t, w, first, append(okSteps(point(PointObjects)), record(sh.fseg, nextOff, frameSize)...), false)
			if got := w.BeginClose(false); got != plain(InstrHeadWrite, RoleHead) {
				t.Errorf("close: %+v", got)
			}
			play(t, w, plain(InstrHeadWrite, RoleHead),
				[]step{{plain(InstrHeadWrite, RoleHead), OutcomeOK}, {plain(InstrHeadSync, RoleHead), OutcomeOK}, {end(InstrDone), 0}}, false)
		})
	}
}

// What follows a failure of the instruction ins in the context ctx, and how the failure is named. The names are the
// exits of docs 3.5: 26 for a commit.
func tailOf(ctx string, ins Instr, s seg) (name string, tail []step) {
	cleanup := func(k InstrKind) step {
		x := ins
		x.Kind, x.What, x.Off, x.Size, x.Ignore = k, WhatNone, 0, 0, true
		return step{x, OutcomeOK}
	}
	fail, stop := []step{{end(InstrFail), 0}}, []step{{end(InstrStop), 0}}
	rolloverLog := Instr{Kind: InstrClose, Role: RoleNewSeg, Gen: s.gen, Seg: s.idx, FirstSeq: s.first, Ignore: true}
	switch {
	case ins.Kind == InstrMkdir:
		return ctx + ":mkdir", fail
	case ins.Kind == InstrCreate:
		return ctx + ":create", fail
	case ins.Kind == InstrWrite && ins.What != WhatFrame:
		return ctx + ":write", append([]step{cleanup(InstrClose), cleanup(InstrRemove)}, fail...)
	case ins.Kind == InstrSync && ins.Role == RoleCurSeg:
		return "record:sync", stop
	case ins.Kind == InstrSync:
		return ctx + ":sync", append([]step{cleanup(InstrClose)}, stop...)
	case ins.Kind == InstrClose:
		return ctx + ":close", append([]step{cleanup(InstrRemove)}, fail...)
	case ins.Kind == InstrRename && ins.Role == RoleSegTemp:
		return ctx + ":rename", append([]step{cleanup(InstrClose), cleanup(InstrRemove)}, fail...)
	case ins.Kind == InstrRename:
		return ctx + ":rename", append([]step{cleanup(InstrRemove)}, fail...)
	case ins.Kind == InstrSyncDir && ins.Role == RoleObjects:
		return ctx + ":sync-objects", stop
	case ins.Kind == InstrSyncDir && ins.Role == RoleObjDir:
		return ctx + ":sync-dir", stop
	case ins.Kind == InstrSyncDir && ins.Role == RoleLog && ctx == "rollover":
		return ctx + ":sync-log", append([]step{{rolloverLog, OutcomeOK}}, stop...)
	case ins.Kind == InstrSyncDir && ins.Role == RoleLog:
		return ctx + ":sync-log", stop
	case ins.Kind == InstrSyncDir && ins.Role == RoleRoot:
		return ctx + ":sync-root", stop
	case ins.Kind == InstrPoint && ins.Point == PointObjects:
		return ctx + ":point-objects", fail
	}
	panic(fmt.Sprintf("tailOf: no tail for %+v", ins))
}

// The three ways that the undo of a record ends: the truncate fails, the sync fails, or both go well.
func undoTails(s seg, off int64) map[string][]step {
	return map[string][]step{
		"truncate": {{s.truncate(off), OutcomeFailed}, {end(InstrStop), 0}},
		"sync":     {{s.truncate(off), OutcomeOK}, {s.cur(InstrSync), OutcomeFailed}, {end(InstrStop), 0}},
		"undone":   {{s.truncate(off), OutcomeOK}, {s.cur(InstrSync), OutcomeOK}, {end(InstrFail), 0}},
	}
}

// TestWriteExits makes every failure of every instruction of every shape, and checks the instructions that follow, the
// end, and that the writer goes on as the engine does (or has stopped).
func TestWriteExits(t *testing.T) {
	names := map[string]bool{}
	count := 0
	for _, sh := range shapes() {
		happy := sh.happy()
		objsEnd := len(sh.objs)
		segsFrom, recFrom := objsEnd+1, objsEnd+1+len(sh.segs)
		for j, x := range happy[:len(happy)-1] {
			ins := x.ins
			if ins.Kind == InstrSwitch || ins.Kind == InstrPublish {
				continue
			}
			out := OutcomeFailed
			if ins.Kind == InstrPoint {
				out = OutcomeAborted
			}
			ctx := "commit"
			switch {
			case j >= recFrom:
				ctx = "record"
			case j >= segsFrom:
				ctx = sh.kind
			}
			type exitCase struct {
				name string
				tail []step
			}
			var cases []exitCase
			switch {
			case ins.Ignore:
				// The outcome is not looked at: the instructions go on as they were.
				cases = append(cases, exitCase{"", happy[j+1:]})
			case ins.Kind == InstrWrite && ins.What == WhatFrame, ins.Kind == InstrPoint && ins.Point == PointWritten:
				prefix := "record:frame"
				if ins.Kind == InstrPoint {
					prefix = "record:written"
				}
				for k, v := range undoTails(sh.fseg, sh.foff) {
					cases = append(cases, exitCase{prefix + ":" + k, v})
				}
			default:
				name, tail := tailOf(ctx, ins, sh.fseg)
				cases = append(cases, exitCase{name, tail})
			}
			for _, c := range cases {
				label := fmt.Sprintf("%s/%d %v %s", sh.name, j, ins.Kind, c.name)
				func() {
					w := sh.writer(t)
					first := w.BeginCommit(sh.cin, sh.dirs)
					script := slices.Clone(happy[:j])
					script = append(script, step{ins, out})
					script = append(script, c.tail...)
					for _, flip := range []bool{false, true} {
						if flip {
							w = sh.writer(t)
							first = w.BeginCommit(sh.cin, sh.dirs)
						}
						playNamed(t, label, w, first, script, flip)
					}
					if c.name == "" {
						return
					}
					names[c.name] = true
					count++
					last := script[len(script)-1].ins.Kind
					sh.after(t, w, label, last, sh.sw < 0 || j < segsFrom+sh.sw)
				}()
			}
		}
	}
	want := []string{
		"commit:mkdir", "commit:create", "commit:write", "commit:sync", "commit:close", "commit:rename", "commit:sync-objects",
		"commit:sync-dir", "commit:point-objects",
		"rollover:create", "rollover:write", "rollover:sync", "rollover:sync-log",
		"replace:create", "replace:write", "replace:sync", "replace:rename", "replace:sync-log", "replace:sync-root",
		"record:frame:truncate", "record:frame:sync", "record:frame:undone",
		"record:written:truncate", "record:written:sync", "record:written:undone", "record:sync",
	}
	var got []string
	for n := range names {
		got = append(got, n)
	}
	sort.Strings(got)
	sort.Strings(want)
	if !slices.Equal(got, want) {
		t.Errorf("the exits that were made:\n got %v\nwant %v", got, want)
	}
	if len(want) != 26 {
		t.Errorf("the list has %d exits, the engine's commit has 26", len(want))
	}
	t.Logf("%d failures made, %d different", count, len(names))
}

func playNamed(t *testing.T, label string, w *Writer, first Instr, script []step, flip bool) {
	t.Helper()
	got := first
	for i, s := range script {
		if got != s.ins {
			t.Fatalf("%s (flip %v): instruction %d: %+v, want %+v", label, flip, i, got, s.ins)
		}
		if terminal(s.ins.Kind) {
			if i != len(script)-1 {
				t.Fatalf("%s: the end is at %d of %d", label, i, len(script))
			}
			return
		}
		out := s.out
		if flip && s.ins.Ignore {
			out = OutcomeFailed
			if s.ins.Kind == InstrPoint {
				out = OutcomeAborted
			}
		}
		got = w.Next(out)
	}
	t.Fatalf("%s: the script has no end", label)
}

// after checks what the writer does after a commit that has ended in last: a stop stays, a failure goes on in the
// segment that the engine would go on in.
func (sh *shape) after(t *testing.T, w *Writer, label string, last InstrKind, unswitched bool) {
	t.Helper()
	c0 := sh.cin
	c0.N = 0
	if last == InstrStop {
		if got := w.BeginCommit(c0, nil); got != end(InstrStop) {
			t.Errorf("%s: a commit after a stop: %+v", label, got)
		}
		if got := w.BeginClose(false); got != end(InstrDone) {
			t.Errorf("%s: a close after a stop: %+v", label, got)
		}
		return
	}
	if last != InstrFail {
		t.Errorf("%s: ends in %v", label, last)
		return
	}
	first := w.BeginCommit(c0, nil)
	script := okSteps(point(PointObjects))
	if unswitched {
		// nothing was switched: the commit meets the same segment, and does the same
		script = append(script, sh.segs...)
		script = append(script, record(sh.fseg, sh.foff, frameSize)...)
	} else {
		script = append(script, record(sh.fseg, 64, frameSize)...)
	}
	play(t, w, first, script, false)
}

// The directories that are known: a failed commit that synced objects/ has made them known, and one that failed before
// it has not.
func TestWriteKnownDirs(t *testing.T) {
	s5 := seg{2, 5, 100}
	one := []DirEntry{{0x0a, 0}}
	files := cat(mkdirs(0x0a), objFiles(0), syncDirs(0x0a))

	// The point update:objects fails after objects/ was synced: the directory is known.
	w := openOK(t, stdOpen)
	first := w.BeginCommit(commitIn(1, bigLimit), one)
	play(t, w, first, append(slices.Clone(files), step{point(PointObjects), OutcomeAborted}, step{ins: end(InstrFail)}), false)
	first = w.BeginCommit(commitIn(1, bigLimit), one)
	play(t, w, first, cat(objFiles(0), okSteps(dirOf(InstrSyncDir, 0x0a), point(PointObjects)), record(s5, 4096, frameSize)), false)

	// The rename fails: the directory is not known, and the next commit makes it again.
	w = openOK(t, stdOpen)
	first = w.BeginCommit(commitIn(1, bigLimit), one)
	play(t, w, first, cat(mkdirs(0x0a), objFiles(0)[:4], []step{{obj(InstrRename, 0), OutcomeFailed}, {ign(obj(InstrRemove, 0)), 0},
		{end(InstrFail), 0}}), false)
	first = w.BeginCommit(commitIn(1, bigLimit), one)
	play(t, w, first, cat(files, okSteps(point(PointObjects)), record(s5, 4096, frameSize)), false)

	// The sync of objects/ fails: the engine has stopped.
	w = openOK(t, stdOpen)
	first = w.BeginCommit(commitIn(1, bigLimit), one)
	play(t, w, first, cat(mkdirs(0x0a), objFiles(0), []step{{plain(InstrSyncDir, RoleObjects), OutcomeFailed}, {end(InstrStop), 0}}), false)
	if got := w.BeginCommit(commitIn(1, bigLimit), one); got != end(InstrStop) {
		t.Errorf("a commit after a stop: %+v", got)
	}

	// A directory is known by its whole byte: when b is known, b+64, b+128 and b+192 are not (the 256 flags are packed in
	// four words of the context), and a commit makes exactly those three.
	for i := range 256 {
		b := uint8(i)
		w := openOK(t, stdOpen)
		if k := runAll(w, w.BeginCommit(commitIn(1, bigLimit), []DirEntry{{b, 0}})); k != InstrDone {
			t.Fatalf("byte %02x: the first commit ends with %d", b, k)
		}
		others := []uint8{b + 64, b + 128, b + 192}
		got := w.BeginCommit(commitIn(4, bigLimit), []DirEntry{{b, 0}, {others[0], 1}, {others[1], 2}, {others[2], 3}})
		var made []uint8
		for ; !terminal(got.Kind); got = w.Next(OutcomeOK) {
			if got.Kind == InstrMkdir {
				made = append(made, uint8(got.Index))
			}
		}
		if got.Kind != InstrDone || !slices.Equal(made, others) {
			t.Fatalf("byte %02x: the second commit made %x and ended with %d, want %x", b, made, got.Kind, others)
		}
	}
}

func TestWriteClose(t *testing.T) {
	head := plain(InstrHeadWrite, RoleHead)
	sync := plain(InstrHeadSync, RoleHead)
	for _, c := range []struct {
		name   string
		script []step
	}{
		{"ends", []step{{head, OutcomeOK}, {sync, OutcomeOK}, {end(InstrDone), 0}}},
		{"head-write", []step{{head, OutcomeFailed}, {end(InstrFail), 0}}},
		{"head-sync", []step{{head, OutcomeOK}, {sync, OutcomeFailed}, {end(InstrFail), 0}}},
	} {
		w := openOK(t, stdOpen)
		first := w.BeginClose(false)
		play(t, w, first, c.script, false)
		t.Logf("close %s", c.name)
	}
	// Go's stop, and the context's.
	w := openOK(t, stdOpen)
	if got := w.BeginClose(true); got != end(InstrDone) {
		t.Errorf("a close with Go's stop: %+v", got)
	}
	if got := w.BeginCommit(commitIn(0, bigLimit), nil); got != end(InstrStop) {
		t.Errorf("a commit after Go's stop: %+v", got)
	}
	w = openOK(t, stdOpen)
	first := w.BeginCommit(commitIn(0, bigLimit), nil)
	play(t, w, first, []step{{point(PointObjects), OutcomeOK}, {seg{2, 5, 100}.frame(4096, frameSize), OutcomeOK}, {point(PointWritten), OutcomeOK},
		{seg{2, 5, 100}.cur(InstrSync), OutcomeFailed}, {end(InstrStop), 0}}, false)
	if got := w.BeginClose(false); got != end(InstrDone) {
		t.Errorf("a close of a context that has stopped: %+v", got)
	}
	// Go's stop turns a commit into a stop with no I/O, and the context keeps it.
	w = openOK(t, stdOpen)
	c := commitIn(0, bigLimit)
	c.Stopped = true
	if got := w.BeginCommit(c, nil); got != end(InstrStop) {
		t.Errorf("a commit with Go's stop: %+v", got)
	}
	if got := w.BeginCommit(commitIn(0, bigLimit), nil); got != end(InstrStop) {
		t.Errorf("a commit after Go's stop: %+v", got)
	}
}

func TestWriteAdopt(t *testing.T) {
	// A new last segment that maintenance has left, synced by Go: the next record goes in it.
	w := openOK(t, stdOpen)
	w.Adopt(AdoptIn{Gen: 3, Index: 1, FirstSeq: 900, EndOff: 64, Version: 1})
	first := w.BeginCommit(commitIn(0, bigLimit), nil)
	play(t, w, first, append(okSteps(point(PointObjects)), record(seg{3, 1, 900}, 64, frameSize)...), false)
	// With a version that is not this program's and no record, it is replaced.
	w = openOK(t, stdOpen)
	w.Adopt(AdoptIn{Gen: 3, Index: 1, FirstSeq: 900, EndOff: 64, Version: 2})
	s := seg{3, 1, 900}
	first = w.BeginCommit(commitIn(0, bigLimit), nil)
	play(t, w, first, cat(okSteps(point(PointObjects), s.on(InstrCreate, RoleSegTemp), s.header(RoleSegTemp), s.on(InstrSync, RoleSegTemp),
		s.on(InstrRename, RoleSegTemp), s.on(InstrSwitch, RoleSegTemp), plain(InstrSyncDir, RoleLog), plain(InstrSyncDir, RoleRoot)),
		record(s, 64, frameSize)), false)
	// A segment with records and a limit under its end goes on in a new one.
	w = openOK(t, stdOpen)
	w.Adopt(AdoptIn{Gen: 3, Index: 4, FirstSeq: 900, EndOff: 500, Version: 1, HasRecords: true})
	n := seg{3, 5, seq}
	first = w.BeginCommit(commitIn(0, 600), nil)
	play(t, w, first, cat(okSteps(point(PointObjects), n.on(InstrCreate, RoleNewSeg), n.header(RoleNewSeg), n.on(InstrSync, RoleNewSeg),
		plain(InstrSyncDir, RoleLog), n.on(InstrSwitch, RoleNewSeg)), record(n, 64, frameSize)), false)
	// The stop stays.
	w = openOK(t, stdOpen)
	first = w.BeginCommit(commitIn(0, bigLimit), nil)
	play(t, w, first, []step{{point(PointObjects), OutcomeOK}, {seg{2, 5, 100}.frame(4096, frameSize), OutcomeOK}, {point(PointWritten), OutcomeOK},
		{seg{2, 5, 100}.cur(InstrSync), OutcomeFailed}, {end(InstrStop), 0}}, false)
	w.Adopt(AdoptIn{Gen: 3, Index: 1, FirstSeq: 900, EndOff: 64, Version: 1})
	if got := w.BeginCommit(commitIn(0, bigLimit), nil); got != end(InstrStop) {
		t.Errorf("a commit after an adopt of a context that has stopped: %+v", got)
	}
}

// A segment of the version before this program's, as an upgrade leaves it (Version 1, Current 2: the other tests use a
// newer segment): with no record it is replaced, with records the commit goes on in a new segment.
func TestWritePreviousVersion(t *testing.T) {
	p := Params{Current: 2, MaxBody: wp.MaxBody}
	s5 := seg{2, 5, 100}
	s6 := seg{2, 6, seq}
	for _, c := range []struct {
		name string
		in   OpenIn
		segs []step
		fseg seg
	}{
		{"no record: replaced", OpenIn{Gen: 2, Index: 5, FirstSeq: 100, EndOff: 64, Cut: -1, Version: 1}, okSteps(
			s5.on(InstrCreate, RoleSegTemp), s5.header(RoleSegTemp), s5.on(InstrSync, RoleSegTemp), s5.on(InstrRename, RoleSegTemp),
			s5.on(InstrSwitch, RoleSegTemp), plain(InstrSyncDir, RoleLog), plain(InstrSyncDir, RoleRoot)), s5},
		{"records: a new segment", OpenIn{Gen: 2, Index: 5, FirstSeq: 100, EndOff: 4096, Cut: -1, Version: 1, HasRecords: true}, okSteps(
			s6.on(InstrCreate, RoleNewSeg), s6.header(RoleNewSeg), s6.on(InstrSync, RoleNewSeg), plain(InstrSyncDir, RoleLog),
			s6.on(InstrSwitch, RoleNewSeg)), s6},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, first := OpenWriter(p, c.in)
			play(t, w, first, openSteps(c.in), false)
			first = w.BeginCommit(commitIn(0, bigLimit), nil)
			play(t, w, first, cat(okSteps(point(PointObjects)), c.segs, record(c.fseg, 64, frameSize)), false)
		})
	}
}

// The order of the instructions of commits that follow each other.
func TestWriteCommits(t *testing.T) {
	s5 := seg{2, 5, 100}
	w := openOK(t, stdOpen)
	off := int64(4096)
	for i := range 5 {
		first := w.BeginCommit(commitIn(0, bigLimit), nil)
		play(t, w, first, append(okSteps(point(PointObjects)), record(s5, off, frameSize)...), i%2 == 1)
		off += frameSize
	}
	// The record that failed leaves the offset where it was, and the one after it goes there.
	first := w.BeginCommit(commitIn(0, bigLimit), nil)
	play(t, w, first, cat(okSteps(point(PointObjects)), []step{{s5.frame(off, frameSize), OutcomeFailed}}, undoTails(s5, off)["undone"]), false)
	first = w.BeginCommit(commitIn(0, bigLimit), nil)
	play(t, w, first, append(okSteps(point(PointObjects)), record(s5, off, frameSize)...), false)
}

// The sizes of the arguments.
func TestWriteBounds(t *testing.T) {
	w := openOK(t, stdOpen)
	// A commit of many objects: the index of an object is its position.
	dirs := make([]DirEntry, 256)
	for i := range dirs {
		dirs[i] = DirEntry{Dir: uint8(i), First: uint64(i)}
	}
	first := w.BeginCommit(commitIn(256, bigLimit), dirs)
	n := 0
	for got := first; !terminal(got.Kind); got = w.Next(OutcomeOK) {
		if got.Kind == InstrMkdir {
			if got.Index != uint64(n) {
				t.Fatalf("the directory %d is %d", n, got.Index)
			}
			n++
		}
	}
	if n != 256 {
		t.Errorf("%d directories made", n)
	}
	// Limit and frame at the edges.
	w = openOK(t, stdOpen)
	c := CommitIn{N: 0, FrameLen: 1, Seq: 1, Limit: -1 << 63}
	first = w.BeginCommit(c, nil)
	if got := w.Next(OutcomeOK); got.Role != RoleNewSeg || got.Kind != InstrCreate {
		t.Errorf("a negative limit: %+v", got)
	}
	_ = first
}

// TestWriteGuards calls each entry with arguments that it must refuse: each is WR_BAD_CALL, the instruction is zero, and
// the context is as it was.
func TestGuardsWrite(t *testing.T) {
	p := wp
	cp := &p
	words := func(w *Writer) []uint64 { return w.words() }
	cw := make([]uint64, abi(20)/8)
	refill(cw)
	sentinel := func() []uint64 {
		s := make([]uint64, abi(21)/8)
		refill(s)
		return s
	}
	zero := func(s []uint64) bool { return !slices.ContainsFunc(s, func(w uint64) bool { return w != 0 }) }
	// An Open that has a cut of -1, no torn segment, and version 1, and with records (recs).
	const recs = 1 | 1<<32
	openIn := func() []uint64 { return []uint64{2, 5, 100, 4096, ^uint64(0), 0, recs} }
	commitW := func(n, frame, seq uint64, limit int64, stopped uint64) []uint64 {
		return []uint64{n, frame, seq, uint64(limit), stopped}
	}
	dirW := func(ds ...[2]uint64) []uint64 {
		var out []uint64
		for _, d := range ds {
			out = append(out, d[1], d[0])
		}
		return out
	}
	adoptW := func() []uint64 { return []uint64{3, 1, 900, 64, 1} }
	ptr := func(s []uint64) unsafe.Pointer {
		if len(s) == 0 {
			return nil
		}
		return unsafe.Pointer(&s[0])
	}

	// open
	for _, c := range []struct {
		name string
		w    unsafe.Pointer
		p    *Params
		in   unsafe.Pointer
		ins  unsafe.Pointer
	}{
		{"NULL context", nil, cp, ptr(openIn()), ptr(sentinel())},
		{"NULL params", ptr(cw), nil, ptr(openIn()), ptr(sentinel())},
		{"NULL input", ptr(cw), cp, nil, ptr(sentinel())},
		{"NULL instruction", ptr(cw), cp, ptr(openIn()), nil},
		{"params that are not valid", ptr(cw), &Params{Current: 0, MaxBody: 100}, ptr(openIn()), ptr(sentinel())},
	} {
		refill(cw)
		ins := c.ins
		if st := writeOpenRaw(c.w, c.p, c.in, ins); st != statusBadCall {
			t.Errorf("open, %s: %d", c.name, st)
		}
		if c.ins != nil && !zero(unsafe.Slice((*uint64)(c.ins), abi(21)/8)) {
			t.Errorf("open, %s: the instruction is not zero", c.name)
		}
		if c.w != nil && !zero(cw) {
			t.Errorf("open, %s: the context is not zero", c.name)
		}
	}
	for _, c := range []struct {
		name string
		in   []uint64
	}{
		{"generation 0", []uint64{0, 5, 100, 4096, ^uint64(0), 0, recs}},
		{"index 0", []uint64{2, 0, 100, 4096, ^uint64(0), 0, recs}},
		{"index 2^62+1", []uint64{2, 1<<62 + 1, 100, 4096, ^uint64(0), 0, recs}},
		{"an end under the header", []uint64{2, 5, 100, 63, ^uint64(0), 0, recs}},
		{"an end over 2^60", []uint64{2, 5, 100, 1<<60 + 1, ^uint64(0), 0, recs}},
		{"an end over 2^62", []uint64{2, 5, 100, 1<<62 + 1, ^uint64(0), 0, recs}},
		{"an end of 2^64-1", []uint64{2, 5, 100, ^uint64(0), ^uint64(0), 0, recs}},
		{"a cut under -1", []uint64{2, 5, 100, 4096, ^uint64(1), 0, recs}},
		{"a cut under the header", []uint64{2, 5, 100, 4096, 63, 0, recs}},
		{"a cut over 2^60", []uint64{2, 5, 100, 4096, 1<<60 + 1, 0, recs}},
		{"a torn index over 2^62", []uint64{2, 5, 100, 4096, ^uint64(0), 1<<62 + 1, recs}},
		{"version 0", []uint64{2, 5, 100, 4096, ^uint64(0), 0, 1 << 32}},
		{"a flag of 2", []uint64{2, 5, 100, 4096, ^uint64(0), 0, 1 | 2<<32}},
		{"records and an end at the header", []uint64{2, 5, 100, 64, ^uint64(0), 0, recs}},
		{"no records and an end past the header", []uint64{2, 5, 100, 4096, ^uint64(0), 0, 1}},
		{"a cut that is not the end", []uint64{2, 5, 100, 4096, 3000, 0, recs}},
	} {
		refill(cw)
		ins := sentinel()
		if st := writeOpenRaw(ptr(cw), cp, ptr(c.in), ptr(ins)); st != statusBadCall || !zero(ins) || !zero(cw) {
			t.Errorf("open, %s: %d, instruction zero %v, context zero %v", c.name, st, zero(ins), zero(cw))
		}
	}
	if st := writeOpenRaw(ptr(cw), cp, ptr(openIn()), ptr(sentinel())); st != statusOK {
		t.Fatalf("open: %d", st)
	}

	// A writer that is idle, and one that is in a commit.
	idle := openOK(t, stdOpen)
	idleW := words(idle)
	inCommit := openOK(t, stdOpen)
	cin := commitIn(2, bigLimit)
	dirs := []DirEntry{{0x0a, 0}, {0x0b, 1}}
	inCommit.BeginCommit(cin, dirs)
	commitWords := words(inCommit)
	cinW := commitW(2, frameSize, seq, bigLimit, 0)
	dW := dirW([2]uint64{0x0a, 0}, [2]uint64{0x0b, 1})

	check := func(name string, st int, ins, ctx, want []uint64) {
		t.Helper()
		if st != statusBadCall || !zero(ins) || !slices.Equal(ctx, want) {
			t.Errorf("%s: status %d, instruction zero %v, context unchanged %v", name, st, zero(ins), slices.Equal(ctx, want))
		}
	}
	commit := func(name string, ctx []uint64, p *Params, in []uint64, d []uint64, n uint64, insNil bool) {
		t.Helper()
		before := slices.Clone(ctx)
		ins := sentinel()
		ip := ptr(ins)
		if insNil {
			ip = nil
		}
		st := writeCommitRaw(ptr(ctx), p, ptr(in), ptr(d), n, ip)
		if insNil {
			if st != statusBadCall || !slices.Equal(ctx, before) {
				t.Errorf("%s: status %d", name, st)
			}
			return
		}
		check(name, st, ins, ctx, before)
	}
	// commit
	good := slices.Clone(idleW)
	ins := sentinel()
	if st := writeCommitRaw(ptr(good), cp, ptr(cinW), ptr(dW), 2, ptr(ins)); st != statusOK || zero(ins) {
		t.Fatalf("commit, a good call: %d", st)
	}
	for _, c := range []struct {
		name string
		ctx  []uint64
		p    *Params
		in   []uint64
		d    []uint64
		n    uint64
		nilI bool
	}{
		{"NULL context", nil, cp, cinW, dW, 2, false},
		{"NULL params", idleW, nil, cinW, dW, 2, false},
		{"NULL input", idleW, cp, nil, dW, 2, false},
		{"NULL table", idleW, cp, cinW, nil, 2, false},
		{"NULL instruction", idleW, cp, cinW, dW, 2, true},
		{"a table of 257", idleW, cp, cinW, make([]uint64, 2*257), 257, false},
		{"a table of 2^63", idleW, cp, cinW, dW, 1 << 63, false},
		{"params that are not valid", idleW, &Params{Current: 0, MaxBody: 9}, cinW, dW, 2, false},
		{"other params", idleW, &Params{Current: 1, MaxBody: 1 << 19}, cinW, dW, 2, false},
		{"an operation that runs", commitWords, cp, cinW, dW, 2, false},
		{"2^60+1 objects", idleW, cp, commitW(1<<60+1, frameSize, seq, bigLimit, 0), dW, 2, false},
		{"2^64-1 objects", idleW, cp, commitW(^uint64(0), frameSize, seq, bigLimit, 0), dW, 2, false},
		{"a frame of 0", idleW, cp, commitW(2, 0, seq, bigLimit, 0), dW, 2, false},
		{"a frame over 2^32", idleW, cp, commitW(2, 1<<32+1, seq, bigLimit, 0), dW, 2, false},
		{"a stop flag of 2", idleW, cp, commitW(2, frameSize, seq, bigLimit, 2), dW, 2, false},
		{"a reserved word", idleW, cp, commitW(2, frameSize, seq, bigLimit, 1<<32), dW, 2, false},
		{"objects with no table", idleW, cp, cinW, nil, 0, false},
		{"a table with no objects", idleW, cp, commitW(0, frameSize, seq, bigLimit, 0), dW, 2, false},
		{"a first entry that is not at 0", idleW, cp, cinW, dirW([2]uint64{0x0a, 1}, [2]uint64{0x0b, 2}), 2, false},
		{"indexes that do not increase", idleW, cp, commitW(3, frameSize, seq, bigLimit, 0), dirW([2]uint64{0x0a, 0}, [2]uint64{0x0b, 2}, [2]uint64{0x0c, 2}), 3, false},
		{"indexes that go down", idleW, cp, commitW(3, frameSize, seq, bigLimit, 0), dirW([2]uint64{0x0a, 0}, [2]uint64{0x0b, 2}, [2]uint64{0x0c, 1}), 3, false},
		{"an index at N", idleW, cp, cinW, dirW([2]uint64{0x0a, 0}, [2]uint64{0x0b, 2}), 2, false},
		{"an index over N", idleW, cp, cinW, dirW([2]uint64{0x0a, 0}, [2]uint64{0x0b, 7}), 2, false},
		{"a repeated directory", idleW, cp, cinW, dirW([2]uint64{0x0a, 0}, [2]uint64{0x0a, 1}), 2, false},
		{"a directory over 255", idleW, cp, cinW, dirW([2]uint64{0x0a, 0}, [2]uint64{256, 1}), 2, false},
		{"a reserved word of an entry", idleW, cp, cinW, []uint64{0, 0x0a | 1<<32, 1, 0x0b}, 2, false},
		{"an index over 2^60", idleW, cp, cinW, dirW([2]uint64{0x0a, 0}, [2]uint64{0x0b, 1<<60 + 1}), 2, false},
		{"an index over 2^62", idleW, cp, cinW, dirW([2]uint64{0x0a, 0}, [2]uint64{0x0b, 1<<62 + 1}), 2, false},
		{"an index of 2^64-1", idleW, cp, cinW, dirW([2]uint64{0x0a, 0}, [2]uint64{0x0b, ^uint64(0)}), 2, false},
	} {
		commit(c.name, slices.Clone(c.ctx), c.p, c.in, c.d, c.n, c.nilI)
	}
	// A context that ends too near the end of the offsets for the frame, and one at the edge: a frame that ends at 2^60
	// fits, one byte more does not.
	for _, c := range []struct {
		name   string
		endOff uint64
		cin    []uint64
		fits   bool
	}{
		{"a frame that does not fit the offsets", 1<<60 - 1, commitW(0, 1<<32, seq, bigLimit, 0), false},
		{"a frame that ends at 2^60", 1<<60 - frameSize, commitW(0, frameSize, seq, bigLimit, 0), true},
		{"a frame that ends past 2^60", 1<<60 - frameSize + 1, commitW(0, frameSize, seq, bigLimit, 0), false},
	} {
		w := openOK(t, OpenIn{Gen: 2, Index: 5, FirstSeq: 100, EndOff: c.endOff, Cut: -1, Version: 1, HasRecords: true})
		if c.fits {
			ins := sentinel()
			if st := writeCommitRaw(ptr(words(w)), cp, ptr(c.cin), nil, 0, ptr(ins)); st != statusOK || zero(ins) {
				t.Errorf("commit, %s: %d", c.name, st)
			}
			continue
		}
		commit(c.name, words(w), cp, c.cin, nil, 0, false)
	}
	// A segment whose index is past 2^62: no commit begins in it (a rollover would pass the bound of the proof).
	pastIndex := slices.Clone(idleW)
	pastIndex[3] = 1<<62 + 1
	sealWriter(pastIndex, p)
	commit("a segment index of 2^62+1", pastIndex, cp, cinW, dW, 2, false)

	// close
	closeCall := func(name string, ctx []uint64, p *Params, stopped int32, insNil bool) {
		t.Helper()
		before := slices.Clone(ctx)
		ins := sentinel()
		ip := ptr(ins)
		if insNil {
			ip = nil
		}
		st := writeCloseRaw(ptr(ctx), p, stopped, ip)
		if insNil {
			if st != statusBadCall || !slices.Equal(ctx, before) {
				t.Errorf("close, %s: status %d", name, st)
			}
			return
		}
		check("close, "+name, st, ins, ctx, before)
	}
	closeCall("NULL context", nil, cp, 0, false)
	closeCall("NULL params", slices.Clone(idleW), nil, 0, false)
	closeCall("NULL instruction", slices.Clone(idleW), cp, 0, true)
	closeCall("invalid params", slices.Clone(idleW), &Params{Current: 1, MaxBody: 3}, 0, false)
	closeCall("other params", slices.Clone(idleW), &Params{Current: 2, MaxBody: 1 << 20}, 0, false)
	closeCall("a stop flag of 2", slices.Clone(idleW), cp, 2, false)
	closeCall("a stop flag of -1", slices.Clone(idleW), cp, -1, false)
	closeCall("an operation that runs", slices.Clone(commitWords), cp, 0, false)

	// adopt
	adoptCall := func(name string, ctx []uint64, p *Params, in []uint64) {
		t.Helper()
		before := slices.Clone(ctx)
		if st := writeAdoptRaw(ptr(ctx), p, ptr(in)); st != statusBadCall || !slices.Equal(ctx, before) {
			t.Errorf("adopt, %s: status %d", name, st)
		}
	}
	adoptCall("NULL context", nil, cp, adoptW())
	adoptCall("NULL params", slices.Clone(idleW), nil, adoptW())
	adoptCall("NULL input", slices.Clone(idleW), cp, nil)
	adoptCall("invalid params", slices.Clone(idleW), &Params{Current: 0, MaxBody: 100}, adoptW())
	adoptCall("an operation that runs", slices.Clone(commitWords), cp, adoptW())
	adoptCall("generation 0", slices.Clone(idleW), cp, []uint64{0, 1, 900, 64, 1})
	adoptCall("index 0", slices.Clone(idleW), cp, []uint64{3, 0, 900, 64, 1})
	adoptCall("an end under the header", slices.Clone(idleW), cp, []uint64{3, 1, 900, 63, 1})
	adoptCall("an end over 2^60", slices.Clone(idleW), cp, []uint64{3, 1, 900, 1<<60 + 1, recs})
	adoptCall("an end over 2^62", slices.Clone(idleW), cp, []uint64{3, 1, 900, 1<<62 + 1, recs})
	adoptCall("an end of 2^64-1", slices.Clone(idleW), cp, []uint64{3, 1, 900, ^uint64(0), recs})
	adoptCall("version 0", slices.Clone(idleW), cp, []uint64{3, 1, 900, 64, 0})
	adoptCall("a flag of 2", slices.Clone(idleW), cp, []uint64{3, 1, 900, 64, 1 | 2<<32})
	adoptCall("records and an end at the header", slices.Clone(idleW), cp, []uint64{3, 1, 900, 64, recs})
	adoptCall("no records and an end past the header", slices.Clone(idleW), cp, []uint64{3, 1, 900, 4096, 1})

	// next
	next := func(name string, ctx []uint64, p *Params, in []uint64, d []uint64, n uint64, outcome uint32, insNil bool) {
		t.Helper()
		before := slices.Clone(ctx)
		ins := sentinel()
		ip := ptr(ins)
		if insNil {
			ip = nil
		}
		st := writeNextRaw(ptr(ctx), p, ptr(in), ptr(d), n, outcome, ip)
		if insNil {
			if st != statusBadCall || !slices.Equal(ctx, before) {
				t.Errorf("next, %s: status %d", name, st)
			}
			return
		}
		check("next, "+name, st, ins, ctx, before)
	}
	ins = sentinel()
	good = slices.Clone(commitWords)
	if st := writeNextRaw(ptr(good), cp, ptr(cinW), ptr(dW), 2, 0, ptr(ins)); st != statusOK || zero(ins) {
		t.Fatalf("next, a good call: %d", st)
	}
	next("NULL context", nil, cp, cinW, dW, 2, 0, false)
	next("NULL params", commitWords, nil, cinW, dW, 2, 0, false)
	next("NULL instruction", commitWords, cp, cinW, dW, 2, 0, true)
	next("NULL input in a commit", commitWords, cp, nil, dW, 2, 0, false)
	next("NULL table in a commit", commitWords, cp, cinW, nil, 2, 0, false)
	next("a table of 257", commitWords, cp, cinW, make([]uint64, 2*257), 257, 0, false)
	next("a table of 2^63", commitWords, cp, cinW, dW, 1<<63, 0, false)
	next("invalid params", commitWords, &Params{Current: 1, MaxBody: 1}, cinW, dW, 2, 0, false)
	next("other params", commitWords, &Params{Current: 1, MaxBody: 1 << 19}, cinW, dW, 2, 0, false)
	next("an outcome of 3", commitWords, cp, cinW, dW, 2, 3, false)
	next("an outcome of 2^32-1", commitWords, cp, cinW, dW, 2, ^uint32(0), false)
	next("an abort of an I/O", commitWords, cp, cinW, dW, 2, 2, false)
	next("a context that has no operation", idleW, cp, nil, nil, 0, 0, false)
	// The other inputs than those of the commit that the context is in.
	next("other objects", commitWords, cp, commitW(3, frameSize, seq, bigLimit, 0), dirW([2]uint64{0x0a, 0}, [2]uint64{0x0b, 1}), 2, 0, false)
	next("another frame", commitWords, cp, commitW(2, frameSize+1, seq, bigLimit, 0), dW, 2, 0, false)
	next("another sequence number", commitWords, cp, commitW(2, frameSize, seq+1, bigLimit, 0), dW, 2, 0, false)
	next("another limit", commitWords, cp, commitW(2, frameSize, seq, bigLimit-1, 0), dW, 2, 0, false)
	next("Go's stop", commitWords, cp, commitW(2, frameSize, seq, bigLimit, 1), dW, 2, 0, false)
	next("another table", commitWords, cp, cinW, dirW([2]uint64{0x0a, 0}, [2]uint64{0x0c, 1}), 2, 0, false)
	next("a table in another order", commitWords, cp, cinW, dirW([2]uint64{0x0b, 0}, [2]uint64{0x0a, 1}), 2, 0, false)
	next("a shorter table", commitWords, cp, cinW, dirW([2]uint64{0x0a, 0}), 1, 0, false)
	next("a longer table", commitWords, cp, cinW, dirW([2]uint64{0x0a, 0}, [2]uint64{0x0b, 1}, [2]uint64{0x0c, 1}), 3, 0, false)
	next("a repeated directory", commitWords, cp, cinW, dirW([2]uint64{0x0a, 0}, [2]uint64{0x0a, 1}), 2, 0, false)
	next("a reserved word", commitWords, cp, commitW(2, frameSize, seq, bigLimit, 1<<32), dW, 2, 0, false)
	// The same directories with another first object of one of them: a table that is valid, and another input.
	three := openOK(t, stdOpen)
	three.BeginCommit(commitIn(3, bigLimit), []DirEntry{{0x0a, 0}, {0x0b, 1}})
	next("the first object of a directory moved", words(three), cp, commitW(3, frameSize, seq, bigLimit, 0),
		dirW([2]uint64{0x0a, 0}, [2]uint64{0x0b, 2}), 2, 0, false)
	// The inputs of a commit where there is none.
	openCtx := words(openOK2(t))
	next("a commit's input in an Open", openCtx, cp, cinW, nil, 0, 0, false)
	next("a table in an Open", openCtx, cp, nil, dW, 2, 0, false)
	// The word of the check, and every other word, changed.
	for i := range commitWords {
		forged := slices.Clone(commitWords)
		forged[i] ^= 1
		next(fmt.Sprintf("word %d changed", i), forged, cp, cinW, dW, 2, 0, false)
	}
	for _, f := range [][]uint64{make([]uint64, len(commitWords)), slices.Repeat([]uint64{^uint64(0)}, len(commitWords))} {
		next("a context of "+fmt.Sprintf("%x", f[:1]), f, cp, cinW, dW, 2, 0, false)
	}
	// The words of another context: another segment, sealed for the same params.
	other := openOK(t, OpenIn{Gen: 9, Index: 9, FirstSeq: 9, EndOff: 9999, Cut: -1, Version: 1, HasRecords: true})
	o2 := slices.Clone(words(other))
	copy(o2[2:6], commitWords[2:6])
	next("words that are mixed from two contexts", o2, cp, cinW, dW, 2, 0, false)

	// A call after an end.
	w := openOK(t, stdOpen)
	first := w.BeginCommit(commitIn(0, bigLimit), nil)
	play(t, w, first, []step{{point(PointObjects), OutcomeAborted}, {end(InstrFail), 0}}, false)
	after := words(w)
	ins = sentinel()
	check("next after an end", writeNextRaw(ptr(after), cp, nil, nil, 0, 0, ptr(ins)), ins, after, slices.Clone(after))
	if _, ok := w.tryNext(OutcomeOK); ok {
		t.Error("a call of Next after an end was accepted")
	}
	// A begin while an operation runs.
	w = openOK(t, stdOpen)
	w.BeginCommit(commitIn(0, bigLimit), nil)
	running := words(w)
	commit("a commit while a commit runs", slices.Clone(running), cp, commitW(0, frameSize, seq, bigLimit, 0), nil, 0, false)
	closeCall("a close while a commit runs", slices.Clone(running), cp, 0, false)
	adoptCall("an adopt while a commit runs", slices.Clone(running), cp, adoptW())
	w2, _ := OpenWriter(wp, stdOpen)
	opening := words(w2)
	commit("a commit while Open runs", slices.Clone(opening), cp, commitW(0, frameSize, seq, bigLimit, 0), nil, 0, false)
	closeCall("a close while Open runs", slices.Clone(opening), cp, 0, false)
	adoptCall("an adopt while Open runs", slices.Clone(opening), cp, adoptW())
	for _, f := range []func() bool{
		func() bool { _, ok := w.tryBeginCommit(commitIn(0, bigLimit), nil); return ok },
	} {
		if f() {
			t.Error("a commit began while one runs")
		}
	}
	// NULL pointers with non-zero lengths, everywhere.
	if st := writeCommitRaw(ptr(slices.Clone(idleW)), cp, ptr(commitW(1, frameSize, seq, bigLimit, 0)), nil, 1, ptr(sentinel())); st != statusBadCall {
		t.Errorf("a commit of an object with a NULL table: %d", st)
	}
}

func openOK2(t *testing.T) *Writer {
	t.Helper()
	w, first := OpenWriter(wp, stdOpen)
	_ = first
	return w
}

// The constants of the binding are those of the core: the kinds, the roles, the writes and the points, and every code of
// core.h that names one of them (the contract of the C ABI) is the binding's constant.
func TestWriteCodes(t *testing.T) {
	for _, s := range abiSizes() {
		if s.ada != s.cgo {
			t.Errorf("%s: %d, %d", s.name, s.ada, s.cgo)
		}
	}
	if instrKindCount != 21 || roleCount != 15 || whatCount != 7 || pointCount != 12 {
		t.Errorf("the counts: %d %d %d %d", instrKindCount, roleCount, whatCount, pointCount)
	}
	for _, c := range writeCodes() {
		if c.header != c.goVal {
			t.Errorf("%s is %d in core.h, %d in the binding", c.name, c.header, c.goVal)
		}
	}
	h, err := os.ReadFile("core.h")
	if err != nil {
		t.Fatal(err)
	}
	if n, want := len(regexp.MustCompile(`(?m)^#define WR_[IRWPO]_[A-Z_]+ `).FindAll(h, -1)), len(writeCodes()); n != want {
		t.Errorf("core.h has %d codes of the instructions, the table of the test has %d", n, want)
	}
}
