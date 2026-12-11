//go:build linux && cgo && whiteroom_core

package core

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// checker follows a writer from what it is told and what Go answers, and checks the rules that the proof gives step by
// step across operations, from the instructions alone: nothing of the core's context is looked at.
type checker struct {
	t       *testing.T
	label   string
	stopped bool // an instruction that stops failed, or a begin was told of a stop
	dead    bool // Open failed, or Close ended: the writer is not used again
	cur     seg
	end     int64
	recs    bool
	ver     uint32
	current uint32 // the version of the segments that this program makes
	hdr     bool   // the header of the current segment is durable
	name    bool   // and its name
	known   map[uint8]bool

	op string // "open", "commit", "close", or ""

	// the files under work: synced after the last write
	synced map[fileKey]bool
	// a commit
	cin      CommitIn
	dirs     []DirEntry
	renamed  uint64
	dirSyncs map[uint8]bool // directories of the table synced with OK after the last rename
	made     map[uint8]bool // directories that were made in this commit
	mkdirs   bool
	objsSync bool // objects/ synced with OK after the last mkdir
	frame    bool // a frame was written
	recSync  bool // and synced with OK
	undo     int  // 0: none; 1: a truncate is next; 2: a sync is next; 3: a fail is next
	frameOff int64
	// a segment under work
	work     seg
	workRole Role
	workHdr  bool // its header was synced with OK
	workName bool // log/ was synced with OK after it was made (a rollover)
	switched bool
	logSync  bool // log/ was synced with OK after the switch (a replacement)
	opFailed bool
	trace    []string
}

type fileKey struct {
	role               Role
	idx, gen, seg, fst uint64
}

func keyOf(i Instr) fileKey {
	return fileKey{i.Role, i.Index, i.Gen, i.Seg, i.FirstSeq}
}

func (c *checker) errorf(format string, args ...any) {
	c.t.Helper()
	tail := c.trace[max(0, len(c.trace)-90):]
	c.t.Fatalf("%s: %s\nthe last instructions:\n%s", c.label, fmt.Sprintf(format, args...), strings.Join(tail, "\n"))
}

func newChecker(t *testing.T, label string, current uint32) *checker {
	return &checker{t: t, label: label, current: current, known: map[uint8]bool{}, synced: map[fileKey]bool{}}
}

// begin starts an operation: what the checker is told of it.
func (c *checker) begin(op string, cin CommitIn, dirs []DirEntry) {
	c.op, c.cin, c.dirs = op, cin, dirs
	c.renamed, c.dirSyncs, c.made, c.mkdirs, c.objsSync = 0, map[uint8]bool{}, map[uint8]bool{}, false, true
	c.frame, c.recSync, c.undo, c.opFailed, c.switched = false, false, 0, false, false
	c.work, c.workRole = seg{}, RoleNone
	if op == "commit" && cin.Stopped {
		c.stopped = true
	}
	c.mkdirs, c.objsSync = false, false
}

// emitted checks an instruction that the core returned.
func (c *checker) emitted(ins Instr) {
	c.t.Helper()
	c.trace = append(c.trace, fmt.Sprintf("  %+v (cur %+v end %d recs %v ver %d stopped %v)", ins, c.cur, c.end, c.recs, c.ver, c.stopped))
	if ins.Kind == InstrNone {
		c.errorf("an instruction of no kind")
	}
	if c.stopped && ins.Kind != InstrClose && ins.Kind != InstrStop && ins.Kind != InstrDone {
		c.errorf("after a stop: %+v", ins)
	}
	if c.stopped && ins.Kind == InstrDone && c.op != "close" {
		c.errorf("an end of %s after a stop", c.op)
	}
	switch {
	case ins.Kind == InstrCreate || ins.Kind == InstrWrite:
		c.emittedFile(ins)
	case ins.Kind == InstrMkdir:
		d := uint8(ins.Index)
		if c.known[d] || c.made[d] || !slices.ContainsFunc(c.dirs, func(e DirEntry) bool { return e.Dir == d }) {
			c.errorf("a mkdir of %02x, which is known (%v), made (%v) or not in the table %v", d, c.known[d], c.made[d], c.dirs)
		}
		c.made[d] = true
	case ins.Kind == InstrRename:
		if !c.synced[keyOf(ins)] {
			c.errorf("a rename of a file that was not synced after its last write: %+v", ins)
		}
	case ins.Kind == InstrPoint && ins.Point == PointObjects:
		c.checkObjects()
	case ins.Kind == InstrPublish:
		if c.op == "commit" && !c.recSync {
			c.errorf("a publish before the sync of the record")
		}
		if c.op == "open" && (!c.hdr || !c.name) {
			c.errorf("Open publishes before its syncs")
		}
	case ins.Kind == InstrSwitch:
		c.switchSeg(ins)
	case ins.Kind == InstrTruncate:
		if c.op == "commit" && (c.undo != 1 || ins.Role != RoleCurSeg || ins.Off != c.frameOff) {
			c.errorf("a truncate that is not the undo: %+v (undo %d, frame at %d)", ins, c.undo, c.frameOff)
		}
	case ins.Kind.Terminal():
		c.ended(ins)
	}
	if c.undo == 2 && ins.Kind != InstrSync {
		c.errorf("the undo goes on with %+v, not its sync", ins)
	}
	if c.undo == 3 && ins.Kind != InstrFail {
		c.errorf("the undo ends with %+v", ins)
	}
}

func (c *checker) emittedFile(ins Instr) {
	c.t.Helper()
	if ins.What == WhatFrame {
		c.checkObjects()
		c.checkFrame(ins)
		return
	}
	if ins.Role == RoleObjTemp || ins.Role == RoleNewSeg || ins.Role == RoleSegTemp {
		c.synced[keyOf(ins)] = false
	}
	if ins.Kind == InstrCreate && ins.Role == RoleObjTemp {
		for _, d := range c.dirs {
			if d.First == ins.Index && !c.known[d.Dir] && !c.made[d.Dir] {
				c.errorf("the first object %d of the unknown directory %02x is made before it", ins.Index, d.Dir)
			}
		}
	}
	if ins.Kind == InstrCreate && (ins.Role == RoleNewSeg || ins.Role == RoleSegTemp) {
		c.beginWork(ins)
	}
}

// checkObjects checks, at the point update:objects and at the frame, that the objects are in place.
func (c *checker) checkObjects() {
	c.t.Helper()
	if c.renamed != c.cin.N {
		c.errorf("after %d of %d object files were renamed", c.renamed, c.cin.N)
	}
	for _, d := range c.dirs {
		if !c.dirSyncs[d.Dir] {
			c.errorf("the directory %02x was not synced after the last rename", d.Dir)
		}
	}
	if c.mkdirs && !c.objsSync {
		c.errorf("objects/ was not synced after a mkdir")
	}
}

func (c *checker) beginWork(ins Instr) {
	c.work = seg{ins.Gen, ins.Seg, ins.FirstSeq}
	c.workRole = ins.Role
	c.workHdr, c.workName, c.switched, c.logSync = false, false, false, false
	if ins.Role == RoleNewSeg {
		if ins.Gen != c.cur.gen || ins.Seg != c.cur.idx+1 || ins.FirstSeq != c.cin.Seq {
			c.errorf("a new segment of %+v after %+v, sequence number %d", ins, c.cur, c.cin.Seq)
		}
	} else if (seg{ins.Gen, ins.Seg, ins.FirstSeq}) != c.cur {
		c.errorf("a replacement of %+v, not of %+v", ins, c.cur)
	}
}

func (c *checker) switchSeg(ins Instr) {
	if !c.workHdr || ins.Role != c.workRole || (seg{ins.Gen, ins.Seg, ins.FirstSeq}) != c.work {
		c.errorf("a switch to a segment whose header was not synced, or that is not the one under work: %+v", ins)
	}
	if ins.Role == RoleNewSeg {
		if !c.workName {
			c.errorf("a switch to a new segment whose name was not synced")
		}
		c.cur, c.end, c.recs, c.ver, c.hdr, c.name = c.work, 64, false, c.current, true, true
	} else {
		c.cur, c.end, c.recs, c.ver, c.hdr, c.name = c.work, 64, false, c.current, true, false
	}
	c.switched = true
}

func (c *checker) checkFrame(ins Instr) {
	if c.op != "commit" {
		c.errorf("a frame outside a commit")
	}
	if !c.hdr || !c.name {
		c.errorf("a frame in a segment whose header (%v) or name (%v) is not durable", c.hdr, c.name)
	}
	if ins.Role != RoleCurSeg || (seg{ins.Gen, ins.Seg, ins.FirstSeq}) != c.cur || ins.Off != c.end || ins.Size != int64(c.cin.FrameLen) {
		c.errorf("a frame %+v in %+v at %d of %d bytes", ins, c.cur, c.end, c.cin.FrameLen)
	}
	c.frame, c.recSync, c.frameOff = true, false, ins.Off
}

func (c *checker) ended(ins Instr) {
	c.t.Helper()
	if c.frame && !c.recSync && ins.Kind != InstrStop && c.undo != 3 {
		c.errorf("an end with a frame that was neither synced nor cut off")
	}
	switch {
	case ins.Kind == InstrStop && !c.stopped:
		c.errorf("a stop that no failed sync explains")
	case ins.Kind == InstrFail && c.stopped:
		c.errorf("a failure after a stop")
	case ins.Kind == InstrFail && !c.opFailed:
		c.errorf("a failure that no instruction failed")
	case ins.Kind == InstrDone && c.opFailed && c.op != "close":
		c.errorf("an end of success after a failure")
	case c.op == "commit" && ins.Kind == InstrDone && !c.recSync:
		c.errorf("a commit that ends before its record is synced")
	}
	if c.op == "open" && ins.Kind == InstrFail {
		c.dead = true
	}
	c.op = ""
}

// answered updates what the checker knows after Go has answered the instruction ins with out.
func (c *checker) answered(ins Instr, out Outcome) {
	c.t.Helper()
	c.trace = append(c.trace, fmt.Sprintf("    answered %d", out))
	fails := out != OutcomeOK
	if fails && !ins.Ignore {
		c.opFailed = true
	}
	switch {
	case ins.Kind == InstrSync && (ins.Role == RoleObjTemp || ins.Role == RoleNewSeg || ins.Role == RoleSegTemp):
		if !fails {
			c.synced[keyOf(ins)] = true
			c.workHdr = c.workHdr || ins.Role != RoleObjTemp
		}
		c.stopOn(fails)
	case ins.Kind == InstrSync && ins.Role == RoleCurSeg:
		switch {
		case c.op == "open":
			c.hdr = c.hdr || !fails
		case c.undo == 2:
			c.undo = 0
			if !fails {
				c.frame = false
				c.undo = 3
			}
		case c.frame && !fails:
			c.recSync = true
		}
		c.stopOn(fails)
	case ins.Kind == InstrSyncDir:
		c.answeredSyncDir(ins, fails)
		c.stopOn(fails)
	case ins.Kind == InstrMkdir:
		c.mkdirs = true
		c.objsSync = false
	case ins.Kind == InstrRename && ins.Role == RoleObjTemp && !fails:
		c.renamed++
		c.dirSyncs = map[uint8]bool{}
	case ins.Kind == InstrTruncate && c.op == "commit":
		c.undo = 0
		if fails {
			c.stopped = true
		} else {
			c.undo = 2
		}
	case ins.Kind == InstrPoint && ins.Point == PointWritten && fails:
		c.undo = 1
	case ins.Kind == InstrPublish && c.op == "commit":
		c.end += int64(c.cin.FrameLen)
		c.recs = true
	case ins.Kind == InstrWrite && ins.What == WhatFrame && fails:
		c.undo = 1
	}
}

func (c *checker) stopOn(fails bool) {
	if fails {
		c.stopped = true
	}
}

func (c *checker) answeredSyncDir(ins Instr, fails bool) {
	switch {
	case ins.Role == RoleObjects && !fails:
		c.objsSync = true
		for _, d := range c.dirs {
			c.known[d.Dir] = true
		}
	case ins.Role == RoleObjDir && !fails:
		c.dirSyncs[uint8(ins.Index)] = true
	case ins.Role == RoleLog && c.op == "open":
		c.name = c.name || (!fails && c.hdr)
	case ins.Role == RoleLog && c.workRole == RoleNewSeg && !c.switched:
		c.workName = c.workName || !fails
	case ins.Role == RoleLog && c.workRole == RoleSegTemp && c.switched:
		c.logSync = !fails
	case ins.Role == RoleRoot && !fails && c.logSync:
		c.name = true
	}
}

// expectAfterObjects checks what follows the point update:objects: the segment is replaced or left for a new one, or the
// frame goes in it.
func (c *checker) expectAfterObjects(next Instr) {
	c.t.Helper()
	old := c.ver != c.current
	want := InstrWrite // the frame
	if old || (c.recs && c.end+int64(c.cin.FrameLen) > c.cin.Limit) {
		want = InstrCreate
	}
	if next.Kind != want {
		c.errorf("after the objects: %+v (the segment %+v ends at %d, version %d, records %v, limit %d)", next, c.cur, c.end, c.ver,
			c.recs, c.cin.Limit)
	}
	switch {
	case want == InstrCreate && old && !c.recs && next.Role != RoleSegTemp:
		c.errorf("a segment of the previous version with no record is replaced: %+v", next)
	case want == InstrCreate && c.recs && next.Role != RoleNewSeg:
		c.errorf("a segment with records goes on in a new one: %+v", next)
	}
}

func failFor(ins Instr) Outcome {
	if ins.Kind == InstrPoint {
		return OutcomeAborted
	}
	return OutcomeFailed
}
