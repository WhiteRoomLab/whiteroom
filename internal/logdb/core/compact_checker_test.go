//go:build linux && cgo && whiteroom_core

package core

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

// cchecker follows a compaction from what the core returns and what Go answers and offers, and checks the rules that the
// proof gives it, across the steps: nothing of the core's context is looked at.
type cchecker struct {
	t     *testing.T
	label string
	scn   *cscn
	trace []string

	stopped, failed bool // a stopping instruction failed; an instruction that counts failed, or Go aborted
	removed         uint64
	oldRemoved      uint64
	oldN            uint64
	nObjs           uint64
	objStage        int // the file under work: 0 none, 1 created, 2 written, 3 synced, 4 closed
	lastDir         int
	dirsSeen        int
	dirsDone        int
	seenDirs        []uint8 // the directories that Go looked at, in the order that it offered them
	objsEnded       bool
	genStarted      bool
	creating        uint64
	made            uint64
	hdr, name       bool // the last segment's header is synced, and log/ after it
	dirty           bool // the last segment was written after its last sync
	off             int64
	pending         uint64 // the length of the frame that Go offered
	isEnd           bool
	endWritten      bool
	closed          map[uint64]bool
	tempStage       int // the replacement: 1 created, 2 written, 3 synced, 4 renamed
	switched        bool
	published       bool
	ckptAsked       bool
	ckptOK          bool
	lastOK          Instr
	lastBefore      Instr // the one before lastOK
	afterOffer      *Offer
	endKind         InstrKind
}

func newCchecker(t *testing.T, label string, s *cscn) *cchecker {
	return &cchecker{t: t, label: label, scn: s, lastDir: -1, closed: map[uint64]bool{}}
}

func (c *cchecker) errorf(format string, args ...any) {
	c.t.Helper()
	tail := c.trace[max(0, len(c.trace)-60):]
	c.t.Fatalf("%s: %s\nthe last instructions:\n%s", c.label, fmt.Sprintf(format, args...), strings.Join(tail, "\n"))
}

func isStopping(ins Instr, isEnd bool) bool {
	return ins.Kind == InstrSync || ins.Kind == InstrSyncDir || (ins.Kind == InstrWrite && ins.What == WhatBaseFrame && isEnd)
}

// emitted checks an instruction that the core returned.
func (c *cchecker) emitted(ins Instr) {
	c.t.Helper()
	c.trace = append(c.trace, fmt.Sprintf("  %+v", ins))
	in := c.scn.in
	if ins.Kind == InstrNone {
		c.errorf("an instruction of no kind")
	}
	if c.stopped && ins.Kind != InstrClose && ins.Kind != InstrStop {
		c.errorf("after a stop: %+v", ins)
	}
	if o := c.afterOffer; o != nil {
		c.afterOffer = nil
		c.checkAfterOffer(*o, ins)
	}
	gen := in.OldGen + 1
	switch {
	case ins.Kind.Terminal():
		c.ended(ins)
	case ins.Kind == InstrWant:
		if (ins.Index == WantObject && (c.switched || c.genStarted)) || (ins.Index == WantFrame || ins.Index == WantEnd) && (c.made == 0 || c.switched) {
			c.errorf("a want out of its place: %+v", ins)
		}
	case ins.Kind == InstrRemove && ins.Role == RoleOtherSeg:
		if ins.Index != c.removed || c.genStarted || c.objStage != 0 || c.nObjs > 0 {
			c.errorf("a remove of another segment out of its place: %+v (removed %d)", ins, c.removed)
		}
	case ins.Role == RoleObjTemp:
		c.objInstr(ins)
	case ins.Kind == InstrSyncDir && ins.Role == RoleObjDir:
		if !c.objsEnded || c.dirsDone >= c.dirsSeen || c.objStage != 0 {
			c.errorf("a directory of objects synced out of its place: %+v", ins)
		} else if ins.Index != uint64(c.seenDirs[c.dirsDone]) {
			c.errorf("the directory %d synced as the %dth of %v: %+v", ins.Index, c.dirsDone, c.seenDirs, ins)
		}
	case ins.Kind == InstrCreate && ins.Role == RoleGenSeg:
		if c.switched || c.removed != in.NOther || (in.Files && !c.objsEnded) || c.dirsDone != c.dirsSeen || c.objStage != 0 {
			c.errorf("a segment made before the others are removed and the files are done: %+v", ins)
		}
		if ins.Gen != gen || ins.Seg != c.made+1 || ins.FirstSeq != in.FirstSeq {
			c.errorf("a segment of the wrong name: %+v (made %d)", ins, c.made)
		}
		if ins.Seg >= 2 && (c.dirty || !c.hdr || !c.name) {
			c.errorf("a segment made while the last is not synced and named: dirty %v, header synced %v, named %v", c.dirty, c.hdr, c.name)
		}
		c.genStarted, c.creating = true, ins.Seg
	case ins.Kind == InstrWrite && ins.What == WhatSegHeader && ins.Role == RoleGenSeg:
		if ins.Seg != c.creating || ins.Seg != c.made+1 || ins.Size != 64 || ins.Gen != gen || ins.FirstSeq != in.FirstSeq {
			c.errorf("a header out of its place: %+v", ins)
		}
	case ins.Kind == InstrSync && ins.Role == RoleGenSeg:
		if ins.Seg != c.made || c.made == 0 {
			c.errorf("a sync of a segment that is not the last: %+v", ins)
		}
	case ins.Kind == InstrWrite && ins.What == WhatBaseFrame:
		if c.switched || c.endWritten || ins.Role != RoleGenSeg || ins.Seg != c.made || c.made == 0 || ins.Gen != gen ||
			ins.FirstSeq != in.FirstSeq {
			c.errorf("a frame out of its place: %+v", ins)
		}
		if !c.hdr || !c.name {
			c.errorf("a frame in a segment whose header (%v) or name (%v) is not durable", c.hdr, c.name)
		}
		if ins.Off != c.off || ins.Size != int64(c.pending) || ins.Size < 1 {
			c.errorf("a frame at %d of %d bytes, not at %d of %d", ins.Off, ins.Size, c.off, c.pending)
		}
	case ins.Kind == InstrPoint && ins.Point == PointCompactBase:
		if c.dirty || !c.hdr || !c.name || c.isEnd || c.endWritten {
			c.errorf("the hook after the base before the base is synced")
		}
	case ins.Kind == InstrSwitch && ins.Role == RoleGenSeg:
		if in.Replace || c.switched || !c.endWritten || c.dirty || !c.hdr || !c.name || ins.Seg != c.made || ins.Gen != gen {
			c.errorf("a switch before the end frame is written and synced: %+v (dirty %v)", ins, c.dirty)
		}
		c.switched = true
	case ins.Kind == InstrSwitch && ins.Role == RoleSegTemp:
		if !in.Replace || c.switched || c.tempStage != 4 || (ins != c.scn.temp().on(InstrSwitch, RoleSegTemp)) {
			c.errorf("a switch to a replacement that is not renamed: %+v", ins)
		}
		c.switched = true
	case ins.Kind == InstrPublish:
		if !c.switched || c.published {
			c.errorf("a publish out of its place")
		}
		c.published = true
	case ins.Kind == InstrCheckpoint:
		if !c.published || c.ckptAsked {
			c.errorf("a checkpoint out of its place")
		}
		c.ckptAsked = true
	case ins.Kind == InstrHeadWrite:
		if !c.ckptAsked {
			c.errorf("a head before the checkpoint")
		}
	case ins.Kind == InstrPoint && ins.Point == PointCompactDelete, ins.Kind == InstrRemove && ins.Role == RoleOldSeg:
		if !c.switched || !c.ckptOK || c.stopped || c.failed {
			c.errorf("an old segment is deleted before the checkpoint went well, or after a failure: %+v", ins)
		}
		if ins.Kind == InstrRemove && ins.Index != c.oldRemoved {
			c.errorf("a remove of the old segment %d, after %d", ins.Index, c.oldRemoved)
		}
	case ins.Kind == InstrClose && ins.Role == RoleGenSeg:
		if !ins.Ignore || c.switched || ins.Seg < 1 || ins.Seg > c.made+1 || c.closed[ins.Seg] {
			c.errorf("a close of a segment out of its place: %+v", ins)
		}
		c.closed[ins.Seg] = true
	case ins.Kind == InstrRemove && ins.Role == RoleGenSeg:
		if !ins.Ignore || ins.Seg != c.made+1 || !c.closed[ins.Seg] {
			c.errorf("a remove of a segment that was not closed: %+v", ins)
		}
	case ins.Role == RoleSegTemp:
		c.tempInstr(ins)
	case ins.Kind == InstrSyncDir && ins.Role == RoleLog, ins.Kind == InstrSyncDir && ins.Role == RoleRoot:
		if ins.Role == RoleRoot && (!in.Replace || !c.switched) {
			c.errorf("the engine's directory is synced out of its place")
		}
	case ins.Kind == InstrPoint && (ins.Point == PointCompactBaseEnd || ins.Point == PointCompactCheckpoint):
	default:
		c.errorf("an instruction that a compaction does not have: %+v", ins)
	}
	if ins.Kind == InstrSyncDir && ins.Role == RoleLog && c.switched && !in.Replace && !c.ckptOK {
		c.errorf("log/ is synced for the old segments before the checkpoint went well")
	}
	if ins.Kind == InstrPoint && ins.Point == PointCompactBaseEnd && (!c.endWritten || c.dirty) {
		c.errorf("the hook after the end frame before it is synced")
	}
	if ins.Kind == InstrPoint && ins.Point == PointCompactCheckpoint && !c.ckptOK {
		c.errorf("the hook after the checkpoint without one")
	}
}

func (c *cchecker) objInstr(ins Instr) {
	c.t.Helper()
	in := c.scn.in
	if in.Replace || !in.Files || c.removed != in.NOther || c.genStarted || ins.Index != c.nObjs {
		c.errorf("a file of an object out of its place: %+v (files made %d)", ins, c.nObjs)
	}
	switch {
	case ins.Kind == InstrCreate && c.objStage == 0 && !ins.Ignore:
	case ins.Kind == InstrWrite && ins.What == WhatObjData && c.objStage == 1 && !ins.Ignore:
	case ins.Kind == InstrSync && c.objStage == 2 && !ins.Ignore:
	case ins.Kind == InstrClose && c.objStage == 3 && !ins.Ignore:
	case ins.Kind == InstrRename && c.objStage == 4 && !ins.Ignore:
	case (ins.Kind == InstrClose || ins.Kind == InstrRemove) && ins.Ignore && c.objStage >= 1 && c.failed:
	default:
		c.errorf("a file of an object in the wrong state %d: %+v", c.objStage, ins)
	}
}

func (c *cchecker) tempInstr(ins Instr) {
	c.t.Helper()
	in := c.scn.in
	if !in.Replace || ins.Gen != in.OldGen || ins.Seg != in.Seg || ins.FirstSeq != in.FirstSeq {
		c.errorf("a replacement out of its place: %+v", ins)
	}
	switch {
	case ins.Kind == InstrCreate && c.tempStage == 0:
	case ins.Kind == InstrWrite && ins.What == WhatSegHeader && ins.Size == 64 && c.tempStage == 1:
	case ins.Kind == InstrSync && c.tempStage == 2:
	case ins.Kind == InstrRename && c.tempStage == 3:
	case (ins.Kind == InstrClose || ins.Kind == InstrRemove) && ins.Ignore && c.tempStage >= 1 && c.failed && !c.switched:
	default:
		c.errorf("a replacement in the wrong state %d: %+v", c.tempStage, ins)
	}
}

// offered records an offer of Go's.
func (c *cchecker) offered(o Offer) {
	c.t.Helper()
	c.trace = append(c.trace, fmt.Sprintf("    offered %+v", o))
	c.afterOffer = &o
	switch o.Kind {
	case OfferObject:
		if int(o.Dir) != c.lastDir {
			c.dirsSeen++
			c.lastDir = int(o.Dir)
			c.seenDirs = append(c.seenDirs, o.Dir)
		}
	case OfferObjectsEnd:
		c.objsEnded = true
	case OfferFrame:
		c.pending = o.Len
	case OfferEndFrame:
		c.pending, c.isEnd = o.Len, true
	case OfferOld:
		c.oldN = o.Len
	case OfferAbort:
		c.failed = true
	case OfferDir, OfferBaseDone:
	}
}

func (c *cchecker) checkAfterOffer(o Offer, ins Instr) {
	c.t.Helper()
	in := c.scn.in
	var want Instr
	switch o.Kind {
	case OfferObject:
		want = cwant(WantObject)
		if o.Rewrite {
			want = obj(InstrCreate, c.nObjs)
		}
	case OfferObjectsEnd:
		want = Instr{Kind: InstrCreate, Role: RoleGenSeg, Gen: in.OldGen + 1, Seg: 1, FirstSeq: in.FirstSeq}
		if c.dirsSeen > 0 {
			want = cwant(WantDir)
		}
	case OfferDir:
		want = dirOf(InstrSyncDir, o.Dir)
	case OfferFrame, OfferEndFrame:
		want = baseFrame(c.scn.gseg(c.made), c.off, int64(o.Len))
		if c.off > 64 && c.off+int64(o.Len) > in.Limit {
			want = c.scn.gseg(c.made).on(InstrSync, RoleGenSeg)
		}
	case OfferBaseDone:
		want = c.scn.gseg(c.made).on(InstrSync, RoleGenSeg)
	case OfferOld:
		want = plain(InstrSyncDir, RoleLog)
		if o.Len > 0 {
			want = ign(point(PointCompactDelete))
		}
	case OfferAbort:
		if !ins.Kind.Terminal() && (ins.Kind != InstrClose || !ins.Ignore) {
			c.errorf("after an abort: %+v", ins)
		}
		return
	}
	if ins != want {
		c.errorf("after the offer %+v: %+v, want %+v", o, ins, want)
	}
}

// answered updates what the checker knows after Go has answered the instruction ins with out.
func (c *cchecker) answered(ins Instr, out Outcome) {
	c.t.Helper()
	c.trace = append(c.trace, fmt.Sprintf("    answered %d", out))
	fails := out != OutcomeOK
	if fails && !ins.Ignore {
		c.failed = true
	}
	if fails && isStopping(ins, c.isEnd) {
		c.stopped = true
	}
	if fails {
		c.afterFailure(ins)
		return
	}
	c.lastBefore, c.lastOK = c.lastOK, ins
	switch {
	case ins.Kind == InstrRemove && ins.Role == RoleOtherSeg:
		c.removed++
	case ins.Kind == InstrRemove && ins.Role == RoleOldSeg:
		c.oldRemoved++
	case ins.Role == RoleObjTemp && !ins.Ignore:
		c.objStage++
		if ins.Kind == InstrRename {
			c.objStage = 0
			c.nObjs++
		}
	case ins.Kind == InstrSyncDir && ins.Role == RoleObjDir:
		c.dirsDone++
	case ins.Kind == InstrWrite && ins.What == WhatSegHeader && ins.Role == RoleGenSeg:
		c.made++
		c.hdr, c.name, c.dirty, c.off = false, false, true, 64
	case ins.Kind == InstrSync && ins.Role == RoleGenSeg:
		c.dirty, c.hdr = false, true
	case ins.Kind == InstrSyncDir && ins.Role == RoleLog && c.hdr && !c.name && !c.switched:
		c.name = true
	case ins.Kind == InstrWrite && ins.What == WhatBaseFrame:
		c.off += ins.Size
		c.dirty = true
		c.endWritten = c.isEnd
	case ins.Kind == InstrCheckpoint:
		c.ckptOK = true
	case ins.Role == RoleSegTemp && !ins.Ignore:
		c.tempStage++
	}
}

// afterFailure records what a failed instruction leaves.
func (c *cchecker) afterFailure(ins Instr) {
	if ins.Role == RoleObjTemp && ins.Ignore && ins.Kind == InstrRemove {
		c.objStage = 0
	}
}

func (c *cchecker) ended(ins Instr) {
	c.t.Helper()
	c.endKind = ins.Kind
	in := c.scn.in
	if ins.Kind == InstrStop && !c.stopped {
		c.errorf("a stop that no failed sync explains")
	}
	if ins.Kind == InstrFail && (!c.failed || c.stopped) {
		c.errorf("a failure that no instruction failed, or after a stop")
	}
	if ins.Kind == InstrDone {
		if c.failed || c.stopped || !c.switched {
			c.errorf("an end of success after a failure, or before the switch")
		}
		if in.Replace {
			if c.lastOK != plain(InstrSyncDir, RoleRoot) || c.lastBefore != plain(InstrSyncDir, RoleLog) {
				c.errorf("a replacement that ends before log/ and the engine's directory are synced: %+v", c.lastOK)
			}
		} else if !c.ckptOK || c.lastOK != plain(InstrSyncDir, RoleLog) || c.oldRemoved != c.oldN {
			c.errorf("a compaction that ends before the old segments are removed and log/ is synced: %+v", c.lastOK)
		}
	}
	if !c.switched {
		for i := uint64(1); i <= c.made; i++ {
			if !c.closed[i] {
				c.errorf("the segment %d stays open after the end", i)
			}
		}
	}
}

// randomScn makes the shape of a compaction.
func randomScn(r *rand.Rand) *cscn {
	s := &cscn{name: "random"}
	in := CompactIn{OldGen: uint64(1 + r.IntN(5)), FirstSeq: uint64(1 + r.IntN(1000)), Limit: bigLimit}
	if r.IntN(8) == 0 {
		in.Replace, in.Seg = true, uint64(1+r.IntN(5))
		s.in = in
		return s
	}
	switch r.IntN(5) {
	case 4:
		in.Limit = -int64(r.IntN(3))
	case 0:
		in.Limit = int64(r.IntN(2000))
	case 1:
		in.Limit = 64 + int64(200*(1+r.IntN(4)))
	}
	if r.IntN(3) == 0 {
		in.NOther = uint64(1 + r.IntN(3))
	}
	if r.IntN(2) == 0 {
		in.Files = true
		d := 0
		if r.IntN(2) == 0 {
			d = []int{0, 62, 63, 64, 126, 127, 128, 190, 191, 192, 250}[r.IntN(11)]
		}
		for range r.IntN(7) {
			d = min(d+r.IntN(3), 255)
			s.files = append(s.files, cfile{dir: uint8(d), rewrite: r.IntN(3) > 0})
		}
	}
	for range r.IntN(6) {
		s.frames = append(s.frames, uint64(24+8*r.IntN(60)))
	}
	s.endLen = uint64(24 + 8*r.IntN(30))
	s.nOld = uint64(r.IntN(4))
	s.in = in
	return s
}

// TestCompactRandom plays compactions of random shapes with random failures and aborts, and checks the rules of the
// proof at every step, from the instructions alone; the segment that is left is adopted when it should be.
func TestCompactRandom(t *testing.T) {
	rounds := 4000
	if testing.Short() {
		rounds = 400
	}
	st := map[string]int{}
	for round := range rounds {
		r := rand.New(rand.NewPCG(uint64(round), 91))
		s := randomScn(r)
		label := fmt.Sprintf("round %d (%+v %d files, %d frames)", round, s.in, len(s.files), len(s.frames))
		chk := newCchecker(t, label, s)
		pf := []float64{0, 0.02, 0.06, 0.15, 0.3}[r.IntN(5)]
		pa := []float64{0, 0.02, 0.1}[r.IntN(3)]
		p := &cplayer{scn: s, chk: chk,
			fail:  func(int, Instr) bool { return r.Float64() < pf },
			abort: func(int, uint64) bool { return r.Float64() < pa }}
		c, first := s.begin(t)
		evs := p.play(t, c, first)
		afterEnd(t, label, c)
		kind := map[InstrKind]string{InstrDone: "done", InstrFail: "fail", InstrStop: "stop"}[chk.endKind]
		after := "before the switch"
		if chk.switched {
			after = "after the switch"
		}
		st[kind+" "+after]++
		if s.in.Replace {
			st["replacement"]++
		}
		if chk.made >= 2 {
			st["rollover"]++
		}
		if chk.nObjs > 0 {
			st["rewritten files"]++
		}
		if chk.removed > 0 {
			st["other segments removed"]++
		}
		if chk.ckptAsked && !chk.ckptOK {
			st["checkpoint failed"]++
		}
		for _, e := range evs {
			if e.offer.Kind == OfferAbort && e.ins.Kind == InstrWant {
				st["abort"]++
			}
		}
		if adoptCheck(t, label, s, c, evs) {
			st["adopted"]++
		} else {
			st["not adopted"]++
		}
	}
	t.Logf("%d rounds: %v", rounds, st)
	for _, k := range []string{"done after the switch", "fail before the switch", "fail after the switch", "stop before the switch",
		"stop after the switch", "replacement", "rollover", "rewritten files", "other segments removed", "checkpoint failed", "abort",
		"adopted", "not adopted"} {
		if st[k] == 0 {
			t.Errorf("the random runs do not reach %q: %v", k, st)
		}
	}
}
