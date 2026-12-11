//go:build linux && cgo && whiteroom_core

package core

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"sort"
	"testing"
)

// cfile is a file of an object that Go looks at in a compaction: the byte of its directory (the files come in ascending
// order of it), and whether it is written again.
type cfile struct {
	dir     uint8
	rewrite bool
}

// cscn is what Go has to offer in a compaction: its files, the lengths of its base frames and of the end frame, and the
// number of segments of the old generation.
type cscn struct {
	name   string
	in     CompactIn
	files  []cfile
	frames []uint64
	endLen uint64
	nOld   uint64
}

func (s *cscn) dirs() []uint8 {
	var out []uint8
	for i, f := range s.files {
		if i == 0 || s.files[i-1].dir != f.dir {
			out = append(out, f.dir)
		}
	}
	return out
}

func (s *cscn) gseg(i uint64) seg { return seg{s.in.OldGen + 1, i, s.in.FirstSeq} }

func (s *cscn) temp() seg { return seg{s.in.OldGen, s.in.Seg, s.in.FirstSeq} }

func cwant(k uint64) Instr { return Instr{Kind: InstrWant, Index: k} }

func baseFrame(s seg, off, size int64) Instr {
	i := s.on(InstrWrite, RoleGenSeg)
	i.What, i.Off, i.Size = WhatBaseFrame, off, size
	return i
}

// expect is the instructions of a compaction that goes well, in the order of compact.go and replaceSegment (the order
// that the phase 1 handoff gives), written out here without the core: and the last segment, with its end.
func (s *cscn) expect() ([]Instr, seg, int64) {
	in := s.in
	var is []Instr
	add := func(x ...Instr) { is = append(is, x...) }
	if in.Replace {
		t := s.temp()
		add(t.on(InstrCreate, RoleSegTemp), t.header(RoleSegTemp), t.on(InstrSync, RoleSegTemp), t.on(InstrRename, RoleSegTemp),
			t.on(InstrSwitch, RoleSegTemp), plain(InstrSyncDir, RoleLog), plain(InstrSyncDir, RoleRoot), end(InstrDone))
		return is, t, 64
	}
	for i := range in.NOther {
		add(Instr{Kind: InstrRemove, Role: RoleOtherSeg, Index: i}, plain(InstrSyncDir, RoleLog))
	}
	if in.Files {
		add(cwant(WantObject))
		k := uint64(0)
		for _, f := range s.files {
			if f.rewrite {
				add(obj(InstrCreate, k), objData(k), obj(InstrSync, k), obj(InstrClose, k), obj(InstrRename, k))
				k++
			}
			add(cwant(WantObject))
		}
		for _, d := range s.dirs() {
			add(cwant(WantDir), dirOf(InstrSyncDir, d))
		}
	}
	var n uint64
	var cur seg
	var off int64
	newSeg := func() {
		n++
		cur = s.gseg(n)
		add(cur.on(InstrCreate, RoleGenSeg), cur.header(RoleGenSeg), cur.on(InstrSync, RoleGenSeg), plain(InstrSyncDir, RoleLog))
		off = 64
	}
	frame := func(l uint64) {
		if off > 64 && off+int64(l) > in.Limit {
			add(cur.on(InstrSync, RoleGenSeg))
			newSeg()
		}
		add(baseFrame(cur, off, int64(l)))
		off += int64(l)
	}
	newSeg()
	add(cwant(WantFrame))
	for _, l := range s.frames {
		frame(l)
		add(cwant(WantFrame))
	}
	add(cur.on(InstrSync, RoleGenSeg), point(PointCompactBase), cwant(WantEnd))
	frame(s.endLen)
	add(cur.on(InstrSync, RoleGenSeg), ign(point(PointCompactBaseEnd)), cur.on(InstrSwitch, RoleGenSeg), end(InstrPublish),
		end(InstrCheckpoint), ign(point(PointCompactCheckpoint)), headW(), cwant(WantOld))
	for j := range s.nOld {
		add(ign(point(PointCompactDelete)), Instr{Kind: InstrRemove, Role: RoleOldSeg, Index: j})
	}
	add(plain(InstrSyncDir, RoleLog), end(InstrDone))
	return is, cur, off
}

// cev is an instruction that the core returned and Go's answer: an offer to a want, an outcome to the others.
type cev struct {
	ins   Instr
	out   Outcome
	offer Offer
}

// cplayer is Go's side of a compaction: it offers what its scenario has, and answers the instructions that can fail
// with an error where fail says so.
type cplayer struct {
	scn        *cscn
	fail       func(n int, ins Instr) bool // n counts the instructions that are not wants, from 0
	abort      func(n int, want uint64) bool
	chk        *cchecker
	snap       func(c *CompactWriter, ins Instr) // called with each instruction that waits for an answer, and the end
	fi, di, ri int
	wants, n   int
}

func (p *cplayer) offerFor(ins Instr) Offer {
	n := p.wants
	p.wants++
	s := p.scn
	if p.abort != nil && (ins.Index == WantObject || ins.Index == WantFrame || ins.Index == WantOld) && p.abort(n, ins.Index) {
		return Offer{Kind: OfferAbort}
	}
	switch ins.Index {
	case WantObject:
		if p.fi < len(s.files) {
			f := s.files[p.fi]
			p.fi++
			return Offer{Kind: OfferObject, Dir: f.dir, Rewrite: f.rewrite}
		}
		return Offer{Kind: OfferObjectsEnd}
	case WantDir:
		d := s.dirs()[p.di]
		p.di++
		return Offer{Kind: OfferDir, Dir: d}
	case WantFrame:
		if p.ri < len(s.frames) {
			l := s.frames[p.ri]
			p.ri++
			return Offer{Kind: OfferFrame, Len: l}
		}
		return Offer{Kind: OfferBaseDone}
	case WantEnd:
		return Offer{Kind: OfferEndFrame, Len: s.endLen}
	}
	return Offer{Kind: OfferOld, Len: s.nOld}
}

// play plays the compaction to its end on c, which has returned first, and returns what happened.
func (p *cplayer) play(t testing.TB, c *CompactWriter, first Instr) []cev {
	t.Helper()
	var evs []cev
	ins := first
	for steps := 0; ; steps++ {
		if steps > 10000 {
			t.Fatalf("%s: a compaction of 10000 instructions", p.scn.name)
		}
		if p.chk != nil {
			p.chk.emitted(ins)
		}
		if p.snap != nil {
			p.snap(c, ins)
		}
		ev := cev{ins: ins}
		switch {
		case ins.Kind.Terminal():
			return append(evs, ev)
		case ins.Kind == InstrWant:
			ev.offer = p.offerFor(ins)
			if p.chk != nil {
				p.chk.offered(ev.offer)
			}
			evs = append(evs, ev)
			ins = c.Offer(ev.offer)
		default:
			if ins.Kind != InstrSwitch && ins.Kind != InstrPublish && p.fail != nil && p.fail(p.n, ins) {
				ev.out = failFor(ins)
			}
			p.n++
			if p.chk != nil {
				p.chk.answered(ins, ev.out)
			}
			evs = append(evs, ev)
			ins = c.Next(ev.out)
		}
	}
}

func insOf(evs []cev) []Instr {
	out := make([]Instr, len(evs))
	for i, e := range evs {
		out[i] = e.ins
	}
	return out
}

// segLeft is the segment that a compaction left, as Go sees it from the instructions: the one of the switch, and the end
// of the frames that were written.
func segLeft(evs []cev) (s seg, endOff int64, ok bool) {
	for _, e := range evs {
		if e.ins.Kind == InstrSwitch {
			s, endOff, ok = seg{e.ins.Gen, e.ins.Seg, e.ins.FirstSeq}, 64, true
		}
	}
	if !ok {
		return seg{}, 0, false
	}
	for _, e := range evs {
		if e.ins.Kind == InstrWrite && e.ins.What == WhatBaseFrame && e.out == OutcomeOK && e.ins.Seg == s.idx {
			endOff = e.ins.Off + e.ins.Size
		}
	}
	return s, endOff, true
}

func (s *cscn) begin(t testing.TB) (*CompactWriter, Instr) {
	t.Helper()
	return BeginCompact(s.in)
}

func catalog() []*cscn {
	base := CompactIn{OldGen: 1, FirstSeq: 500, Limit: bigLimit}
	with := func(name string, mod func(in *CompactIn), files []cfile, frames []uint64, endLen, nOld uint64) *cscn {
		in := base
		mod(&in)
		return &cscn{name: name, in: in, files: files, frames: frames, endLen: endLen, nOld: nOld}
	}
	none := func(*CompactIn) {}
	return []*cscn{
		with("the end frame only, no old segment", none, nil, nil, 50, 0),
		with("one frame, one old segment", none, nil, []uint64{300}, 90, 1),
		with("others, files, frames, old segments", func(in *CompactIn) { in.NOther, in.Files, in.OldGen = 2, true, 4 },
			[]cfile{{0x01, true}, {0x01, false}, {0x0a, true}, {0x0a, true}, {0xff, false}}, []uint64{100, 200}, 80, 3),
		with("files, none of them", func(in *CompactIn) { in.Files = true }, nil, []uint64{100}, 80, 1),
		with("files that stay", func(in *CompactIn) { in.Files = true }, []cfile{{0x00, false}, {0x00, false}, {0x20, false}}, nil, 80, 2),
		with("one other segment", func(in *CompactIn) { in.NOther = 1 }, nil, []uint64{100}, 80, 0),
		with("rollovers", func(in *CompactIn) { in.Limit = 400 }, nil, []uint64{200, 200, 200}, 200, 2),
		with("a frame that ends at the limit", func(in *CompactIn) { in.Limit = 64 + 200 + 200 }, nil, []uint64{200, 200, 200}, 50, 1),
		with("a frame that is over the limit in an empty segment", func(in *CompactIn) { in.Limit = 100 }, nil, []uint64{10000, 40}, 40, 1),
		with("the end frame goes over the limit", func(in *CompactIn) { in.Limit = 200 }, nil, []uint64{100}, 150, 1),
		with("everything", func(in *CompactIn) { in.NOther, in.Files, in.Limit = 1, true, 300 },
			[]cfile{{0x07, true}, {0x07, true}, {0x09, false}}, []uint64{150, 150}, 150, 2),
		with("a replacement", func(in *CompactIn) { in.Replace, in.Seg, in.OldGen = true, 3, 6 }, nil, nil, 0, 0),
	}
}

// failTail names the failure that an instruction of the compaction can have, and says what Go's engine and the core's
// rules put after it: the instructions, and whether it is ignored (the compaction goes on as if it had not failed).
func (s *cscn) failTail(prefix []Instr, ins Instr, all []Instr, at int) (class string, tail []Instr) {
	in := s.in
	made := uint64(0)
	switched := false
	sawEnd := false
	for _, x := range prefix {
		if x.Kind == InstrWrite && x.What == WhatSegHeader && x.Role == RoleGenSeg {
			made++
		}
		if x.Kind == InstrSwitch {
			switched = true
		}
		if x.Kind == InstrWant && x.Index == WantEnd {
			sawEnd = true
		}
	}
	closes := func(n uint64) []Instr {
		var out []Instr
		for i := uint64(1); i <= n; i++ {
			out = append(out, ign(s.gseg(i).on(InstrClose, RoleGenSeg)))
		}
		return out
	}
	cat := func(parts ...[]Instr) []Instr { return slices.Concat(parts...) }
	prev := Instr{}
	if len(prefix) > 0 {
		prev = prefix[len(prefix)-1]
	}
	next := all[at+1]
	stop, fail := []Instr{end(InstrStop)}, []Instr{end(InstrFail)}
	switch {
	case ins.Kind == InstrRemove && ins.Role == RoleOtherSeg:
		return "remove of another segment", fail
	case ins.Kind == InstrRemove && ins.Role == RoleOldSeg:
		return "remove of an old segment", fail
	case ins.Kind == InstrSyncDir && ins.Role == RoleLog:
		switch {
		case in.Replace:
			return "log/ after the replacement", stop
		case switched:
			return "log/ after the old segments", stop
		case prev.Kind == InstrRemove:
			return "log/ after another segment", stop
		}
		return "log/ after a new segment", cat(closes(made), stop)
	case ins.Kind == InstrSyncDir && ins.Role == RoleRoot:
		return "the engine's directory after the replacement", stop
	case ins.Kind == InstrSyncDir && ins.Role == RoleObjDir:
		return "a directory of objects", stop
	case ins.Role == RoleObjTemp && !in.Replace:
		k := ins.Index
		closeK, removeK := ign(obj(InstrClose, k)), ign(obj(InstrRemove, k))
		if ins.Kind == InstrCreate {
			return "create of a file", fail
		}
		if ins.Kind == InstrWrite {
			return "write of a file", []Instr{closeK, removeK, end(InstrFail)}
		}
		if ins.Kind == InstrSync {
			return "sync of a file", []Instr{closeK, end(InstrStop)}
		}
		if ins.Kind == InstrClose {
			return "close of a file", []Instr{removeK, end(InstrFail)}
		}
		return "rename of a file", []Instr{removeK, end(InstrFail)}
	case ins.Kind == InstrCreate && ins.Role == RoleGenSeg:
		if ins.Seg == 1 {
			return "create of the first segment", fail
		}
		return "create of a later segment", cat(closes(made), fail)
	case ins.Kind == InstrWrite && ins.What == WhatSegHeader && ins.Role == RoleGenSeg:
		c := s.gseg(made + 1)
		cls := "header of a later segment"
		if made == 0 {
			cls = "header of the first segment"
		}
		return cls, cat([]Instr{ign(c.on(InstrClose, RoleGenSeg)), ign(c.on(InstrRemove, RoleGenSeg))}, closes(made), fail)
	case ins.Kind == InstrSync && ins.Role == RoleGenSeg:
		cls := "sync of a header"
		switch {
		case next.Kind == InstrPoint && next.Point == PointCompactBase:
			cls = "sync of the base"
		case next.Kind == InstrPoint && next.Point == PointCompactBaseEnd:
			cls = "sync of the end frame"
		case next.Kind == InstrCreate && sawEnd:
			cls = "sync before a rollover of the end frame"
		case next.Kind == InstrCreate:
			cls = "sync before a rollover"
		}
		return cls, cat(closes(made), stop)
	case ins.Kind == InstrWrite && ins.What == WhatBaseFrame:
		if sawEnd {
			return "write of the end frame", cat(closes(made), stop)
		}
		return "write of a base frame", cat(closes(made), fail)
	case ins.Kind == InstrPoint && ins.Point == PointCompactBase:
		return "the hook after the base", cat(closes(made), fail)
	case ins.Kind == InstrCheckpoint:
		return "the checkpoint", []Instr{headW(), end(InstrFail)}
	case ins.Kind == InstrPoint, ins.Kind == InstrHeadWrite:
		name := map[Point]string{PointCompactBaseEnd: "the hook after the end frame", PointCompactCheckpoint: "the hook after the checkpoint",
			PointCompactDelete: "the hook before a delete"}[ins.Point]
		if ins.Kind == InstrHeadWrite {
			name = "the head"
		}
		return "ignored: " + name, all[at+1:]
	case in.Replace && ins.Role == RoleSegTemp:
		t := s.temp()
		closeT, removeT := ign(t.on(InstrClose, RoleSegTemp)), ign(t.on(InstrRemove, RoleSegTemp))
		if ins.Kind == InstrCreate {
			return "create of the replacement", fail
		}
		if ins.Kind == InstrWrite {
			return "header of the replacement", []Instr{closeT, removeT, end(InstrFail)}
		}
		if ins.Kind == InstrSync {
			return "sync of the replacement", []Instr{closeT, end(InstrStop)}
		}
		return "rename of the replacement", []Instr{closeT, removeT, end(InstrFail)}
	}
	return "unknown", nil
}

// abortTail is what follows the offer of an abort at the want at index at.
func (s *cscn) abortTail(prefix []Instr, want Instr) (class string, tail []Instr) {
	made := uint64(0)
	for _, x := range prefix {
		if x.Kind == InstrWrite && x.What == WhatSegHeader && x.Role == RoleGenSeg {
			made++
		}
	}
	var closes []Instr
	for i := uint64(1); i <= made; i++ {
		closes = append(closes, ign(s.gseg(i).on(InstrClose, RoleGenSeg)))
	}
	switch want.Index {
	case WantObject:
		return "an abort at an object", []Instr{end(InstrFail)}
	case WantFrame:
		return "an abort at a base frame", append(closes, end(InstrFail))
	}
	return "an abort at the old segments", []Instr{end(InstrFail)}
}

// The exits of a compaction (failTail and abortTail), which the catalog must all reach.
var catalogClasses = []string{
	"remove of another segment", "log/ after another segment", "create of a file", "write of a file", "sync of a file",
	"close of a file", "rename of a file", "a directory of objects", "create of the first segment", "create of a later segment",
	"header of the first segment", "header of a later segment", "sync of a header", "log/ after a new segment", "write of a base frame",
	"sync before a rollover", "sync before a rollover of the end frame", "sync of the base", "the hook after the base",
	"write of the end frame", "sync of the end frame", "the checkpoint", "remove of an old segment", "log/ after the old segments",
	"create of the replacement", "header of the replacement", "sync of the replacement", "rename of the replacement",
	"log/ after the replacement", "the engine's directory after the replacement", "an abort at an object", "an abort at a base frame",
	"an abort at the old segments", "ignored: the hook after the end frame", "ignored: the hook after the checkpoint",
	"ignored: the hook before a delete", "ignored: the head",
}

// writer opens the writer that the compaction of the scenario begins from: in the generation that it compacts (a
// replacement: in the segment that it replaces, which has no record and is of an older version than the program's).
func (s *cscn) writer(t *testing.T) (*Writer, Params) {
	t.Helper()
	p := wp
	in := OpenIn{Gen: s.in.OldGen, Index: 5, FirstSeq: 100, EndOff: 4096, Cut: -1, Version: 1, HasRecords: true}
	if s.in.Replace {
		p.Current = 2
		in = OpenIn{Gen: s.in.OldGen, Index: s.in.Seg, FirstSeq: s.in.FirstSeq, EndOff: 64, Cut: -1, Version: 1}
	}
	w, first := OpenWriter(p, in)
	play(t, w, first, openSteps(in), false)
	return w, p
}

// adoptCheck tries to adopt the segment that a finished compaction left, into a new writer, and checks that it is taken
// exactly when the compaction switched (a replacement: and finished its syncs), and that a commit then goes on in it.
func adoptCheck(t *testing.T, label string, s *cscn, c *CompactWriter, evs []cev) (adopted bool) {
	t.Helper()
	w, params := s.writer(t)
	last, endOff, switched := segLeft(evs)
	if !switched {
		last, endOff = s.gseg(max(1, countHeaders(evs))), 64
		if s.in.Replace {
			last = s.temp()
		}
	}
	a := AdoptIn{Gen: last.gen, Index: last.idx, FirstSeq: last.first, EndOff: uint64(endOff), Version: params.Current, HasRecords: endOff > 64}
	endKind := evs[len(evs)-1].ins.Kind
	want := switched
	if s.in.Replace {
		want = endKind == InstrDone
	}
	before, kBefore := w.words(), c.words()
	ok := w.tryAdoptCompacted(c, a)
	if ok != want {
		t.Errorf("%s: adopt %v, want %v", label, ok, want)
	}
	if !slices.Equal(kBefore, c.words()) {
		t.Errorf("%s: the context of the compaction changed", label)
	}
	if !ok {
		if !slices.Equal(before, w.words()) {
			t.Errorf("%s: a refused adopt changed the context of the writer", label)
		}
		return false
	}
	// the same compaction is not taken twice: not at once, and not after the commit that goes on in its segment
	again := func(when string) {
		t.Helper()
		before := w.words()
		if w.tryAdoptCompacted(c, a) {
			t.Errorf("%s: the same compaction was adopted again %s", label, when)
		}
		if !slices.Equal(before, w.words()) || !slices.Equal(kBefore, c.words()) {
			t.Errorf("%s: a refused adopt %s changed a context", label, when)
		}
	}
	again("at once")
	first := w.BeginCommit(commitIn(0, bigLimit), nil)
	play(t, w, first, append(okSteps(point(PointObjects)), record(last, endOff, frameSize)...), false)
	again("after a commit")
	return true
}

// adoptOf plays a compaction of the generation gen (a base of one frame) to its end, and returns it with the segment that
// it left, as an adopt takes it.
func adoptOf(t *testing.T, gen uint64) (*CompactWriter, AdoptIn, seg) {
	t.Helper()
	s := &cscn{name: "of a generation", in: CompactIn{OldGen: gen, FirstSeq: 500, Limit: bigLimit}, frames: []uint64{300}, endLen: 90, nOld: 1}
	c, first := s.begin(t)
	evs := (&cplayer{scn: s}).play(t, c, first)
	last, endOff, ok := segLeft(evs)
	if !ok {
		t.Fatalf("no switch in the compaction of generation %d", gen)
	}
	return c, AdoptIn{Gen: last.gen, Index: last.idx, FirstSeq: last.first, EndOff: uint64(endOff), Version: wp.Current, HasRecords: true}, last
}

// TestCompactAdoptOrder: the writer goes only forward. A compaction makes the generation after the one that it began from, so
// the writer takes it up while its own is at most the one that the compaction began from: the compactions that follow one
// another without a commit between, in the order that they were made, are taken (also the last of them alone), and one
// that the writer is already past, or the same one again, is not.
func TestCompactAdoptOrder(t *testing.T) {
	open := func(gen uint64) *Writer {
		return openOK(t, OpenIn{Gen: gen, Index: 5, FirstSeq: 100, EndOff: 4096, Cut: -1, Version: 1, HasRecords: true})
	}
	try := func(label string, w *Writer, c *CompactWriter, a AdoptIn, want bool) {
		t.Helper()
		before, kBefore := w.words(), c.words()
		if ok := w.tryAdoptCompacted(c, a); ok != want {
			t.Errorf("%s: adopt %v, want %v", label, ok, want)
		}
		if !want && !slices.Equal(before, w.words()) {
			t.Errorf("%s: a refused adopt changed the context of the writer", label)
		}
		if !slices.Equal(kBefore, c.words()) {
			t.Errorf("%s: the context of the compaction changed", label)
		}
	}
	commit := func(w *Writer, last seg, end int64) {
		t.Helper()
		first := w.BeginCommit(commitIn(0, bigLimit), nil)
		play(t, w, first, append(okSteps(point(PointObjects)), record(last, end, frameSize)...), false)
	}
	// two compactions with no commit between: the second one began from the generation that the first made
	c1, a1, _ := adoptOf(t, 3)
	c2, a2, l2 := adoptOf(t, 4)
	w := open(3)
	try("the second one alone", w, c2, a2, true)
	try("the second one again", w, c2, a2, false)
	try("the first one after the second", w, c1, a1, false)
	commit(w, l2, int64(a2.EndOff))
	try("the second one after a commit", w, c2, a2, false)
	try("the first one after a commit", w, c1, a1, false)
	w = open(3)
	try("the first one", w, c1, a1, true)
	try("the second one", w, c2, a2, true)
	try("the first one after the second", w, c1, a1, false)
	try("the second one again", w, c2, a2, false)
	commit(w, l2, int64(a2.EndOff))
	try("the second one after a commit", w, c2, a2, false)
	// a writer in the generation that a compaction made is past it
	w = open(4)
	try("a writer in the generation that it made", w, c1, a1, false)
	// the commit after an adopt goes on in a new segment when the limit is under the end of the one that was left
	w = open(1)
	c, a, last := adoptOf(t, 1)
	try("a compaction of the writer's generation", w, c, a, true)
	n := seg{last.gen, last.idx + 1, seq}
	first := w.BeginCommit(commitIn(0, 400), nil)
	play(t, w, first, cat(okSteps(point(PointObjects), n.on(InstrCreate, RoleNewSeg), n.header(RoleNewSeg), n.on(InstrSync, RoleNewSeg),
		plain(InstrSyncDir, RoleLog), n.on(InstrSwitch, RoleNewSeg)), record(n, 64, frameSize)), false)
}

func countHeaders(evs []cev) uint64 {
	n := uint64(0)
	for _, e := range evs {
		if e.ins.Kind == InstrWrite && e.ins.What == WhatSegHeader && e.ins.Role == RoleGenSeg && e.out == OutcomeOK {
			n++
		}
	}
	return n
}

// afterEnd checks that a call after the end of a compaction is refused, whatever it is.
func afterEnd(t *testing.T, label string, c *CompactWriter) {
	t.Helper()
	before := c.words()
	if _, ok := c.tryNext(OutcomeOK); ok {
		t.Errorf("%s: a next after the end was accepted", label)
	}
	if _, ok := c.tryOffer(Offer{Kind: OfferBaseDone}); ok {
		t.Errorf("%s: an offer after the end was accepted", label)
	}
	if !slices.Equal(before, c.words()) {
		t.Errorf("%s: a refused call changed the context", label)
	}
}

// TestCompactCatalog plays each shape of compaction by hand in the order of compact.go and replaceSegment, and then the
// exit of every instruction that can fail, and of every want that Go can abort, with the instructions that follow it
// written out here, and the end of each: the whole catalog of exits is reached, and the segment that the compaction left
// is taken exactly when it should.
func TestCompactCatalog(t *testing.T) {
	hit := map[string]int{}
	adopts, refusals := 0, 0
	for _, s := range catalog() {
		for _, flip := range []bool{false, true} {
			happy, _, _ := s.expect()
			c, first := s.begin(t)
			p := &cplayer{scn: s, fail: func(_ int, ins Instr) bool { return flip && ins.Ignore }}
			evs := p.play(t, c, first)
			if got := insOf(evs); !slices.Equal(got, happy) {
				t.Fatalf("%s (ignored answered with errors %v): the instructions\n%v\nwant\n%v", s.name, flip, got, happy)
			}
			afterEnd(t, s.name, c)
			if !adoptCheck(t, s.name, s, c, evs) {
				t.Errorf("%s: the segment is not adopted", s.name)
			}
			adopts++

			// an instruction that fails: its position among the instructions that are not wants
			n := 0
			for at, ins := range happy {
				if ins.Kind == InstrWant || ins.Kind.Terminal() {
					continue
				}
				k := n
				n++
				if ins.Kind == InstrSwitch || ins.Kind == InstrPublish {
					continue
				}
				class, tail := s.failTail(happy[:at], ins, happy, at)
				want := slices.Concat(happy[:at+1], tail)
				label := fmt.Sprintf("%s: %s (instruction %d, %+v, ignored answered with errors %v)", s.name, class, at, ins, flip)
				if class == "unknown" {
					t.Fatalf("%s: no class", label)
				}
				hit[class]++
				c, first := s.begin(t)
				p := &cplayer{scn: s, fail: func(n int, ins Instr) bool { return n == k || (flip && ins.Ignore) }}
				evs := p.play(t, c, first)
				if got := insOf(evs); !slices.Equal(got, want) {
					t.Fatalf("%s: the instructions\n%v\nwant\n%v", label, got, want)
				}
				afterEnd(t, label, c)
				if adoptCheck(t, label, s, c, evs) {
					adopts++
				} else {
					refusals++
				}
			}
			// a want that Go aborts
			for at, ins := range happy {
				if ins.Kind != InstrWant || ins.Index == WantDir || ins.Index == WantEnd {
					continue
				}
				class, tail := s.abortTail(happy[:at], ins)
				want := slices.Concat(happy[:at+1], tail)
				hit[class]++
				c, first := s.begin(t)
				p := &cplayer{scn: s, fail: func(_ int, ins Instr) bool { return flip && ins.Ignore },
					abort: func(n int, _ uint64) bool { return n == wantsBefore(happy[:at]) }}
				evs := p.play(t, c, first)
				label := fmt.Sprintf("%s: %s (instruction %d, ignored answered with errors %v)", s.name, class, at, flip)
				if got := insOf(evs); !slices.Equal(got, want) {
					t.Fatalf("%s: the instructions\n%v\nwant\n%v", label, got, want)
				}
				afterEnd(t, label, c)
				if adoptCheck(t, label, s, c, evs) {
					adopts++
				} else {
					refusals++
				}
			}
		}
	}
	var missing []string
	for _, cl := range catalogClasses {
		if hit[cl] == 0 {
			missing = append(missing, cl)
		}
	}
	var extra []string
	for cl := range hit {
		if !slices.Contains(catalogClasses, cl) {
			extra = append(extra, cl)
		}
	}
	sort.Strings(extra)
	if len(missing) > 0 || len(extra) > 0 {
		t.Errorf("the exits that the catalog does not reach: %q; the exits that it does not list: %q", missing, extra)
	}
	if adopts == 0 || refusals == 0 {
		t.Errorf("adopts %d, refusals %d", adopts, refusals)
	}
	t.Logf("%d exits, %d adopted, %d refused", len(hit), adopts, refusals)
}

func wantsBefore(is []Instr) int {
	n := 0
	for _, x := range is {
		if x.Kind == InstrWant {
			n++
		}
	}
	return n
}

// TestCompactCodes: the codes of core.h that the offers and the wants use are the binding's, and the table of the test
// has all of them.
func TestCompactCodes(t *testing.T) {
	for _, c := range compactCodes() {
		if c.header != c.goVal {
			t.Errorf("%s is %d in core.h, %d in the binding", c.name, c.header, c.goVal)
		}
	}
	h, err := os.ReadFile("core.h")
	if err != nil {
		t.Fatal(err)
	}
	if n, want := len(regexp.MustCompile(`(?m)^#define WR_(WANT|OFFER)_[A-Z_]+ `).FindAll(h, -1)), len(compactCodes()); n != want {
		t.Errorf("core.h has %d codes of the wants and the offers, the table of the test has %d", n, want)
	}
}
