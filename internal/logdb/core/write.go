//go:build linux && cgo && whiteroom_core

package core

/*
#include "core.h"
*/
import "C"

import "unsafe"

// InstrKind says what Go is to do next, in the write order of the core.
type InstrKind uint32

const (
	InstrNone       InstrKind = C.WR_I_NONE
	InstrCreate     InstrKind = C.WR_I_CREATE
	InstrWrite      InstrKind = C.WR_I_WRITE
	InstrSync       InstrKind = C.WR_I_SYNC
	InstrClose      InstrKind = C.WR_I_CLOSE
	InstrRename     InstrKind = C.WR_I_RENAME
	InstrRemove     InstrKind = C.WR_I_REMOVE
	InstrTruncate   InstrKind = C.WR_I_TRUNCATE
	InstrMkdir      InstrKind = C.WR_I_MKDIR
	InstrSyncDir    InstrKind = C.WR_I_SYNC_DIR
	InstrHeadWrite  InstrKind = C.WR_I_HEAD_WRITE
	InstrHeadSync   InstrKind = C.WR_I_HEAD_SYNC
	InstrPoint      InstrKind = C.WR_I_POINT
	InstrSwitch     InstrKind = C.WR_I_SWITCH
	InstrPublish    InstrKind = C.WR_I_PUBLISH
	InstrDone       InstrKind = C.WR_I_DONE
	InstrFail       InstrKind = C.WR_I_FAIL
	InstrStop       InstrKind = C.WR_I_STOP
	InstrMark       InstrKind = C.WR_I_MARK
	InstrCheckpoint InstrKind = C.WR_I_CHECKPOINT
	InstrWant       InstrKind = C.WR_I_WANT
	instrKindCount            = InstrWant + 1
)

// Terminal reports whether k ends an operation.
func (k InstrKind) Terminal() bool { return k == InstrDone || k == InstrFail || k == InstrStop }

// Role names the file that an instruction is about.
type Role uint32

const (
	RoleNone     Role = C.WR_R_NONE
	RoleObjTemp  Role = C.WR_R_OBJ_TEMP
	RoleObjDir   Role = C.WR_R_OBJ_DIR
	RoleObjects  Role = C.WR_R_OBJECTS
	RoleCurSeg   Role = C.WR_R_CUR_SEG
	RoleNewSeg   Role = C.WR_R_NEW_SEG
	RoleSegTemp  Role = C.WR_R_SEG_TEMP
	RoleTornSeg  Role = C.WR_R_TORN_SEG
	RoleLog      Role = C.WR_R_LOG
	RoleRoot     Role = C.WR_R_ROOT
	RoleHead     Role = C.WR_R_HEAD
	RoleCkpTemp  Role = C.WR_R_CKP_TEMP
	RoleOtherSeg Role = C.WR_R_OTHER_SEG
	RoleGenSeg   Role = C.WR_R_GEN_SEG
	RoleOldSeg   Role = C.WR_R_OLD_SEG
	roleCount         = RoleOldSeg + 1
)

// What says what a write writes.
type What uint32

const (
	WhatNone      What = C.WR_W_NONE
	WhatObjData   What = C.WR_W_OBJ_DATA
	WhatSegHeader What = C.WR_W_SEG_HEADER
	WhatFrame     What = C.WR_W_FRAME
	WhatCkpBody   What = C.WR_W_CKP_BODY
	WhatCkpHeader What = C.WR_W_CKP_HEADER
	WhatBaseFrame What = C.WR_W_BASE_FRAME
	whatCount          = WhatBaseFrame + 1
)

// Point is the hook that a point instruction calls.
type Point uint32

const (
	PointNone              Point = C.WR_P_NONE
	PointObjects           Point = C.WR_P_OBJECTS
	PointWritten           Point = C.WR_P_WRITTEN
	PointSynced            Point = C.WR_P_SYNCED
	PointPublished         Point = C.WR_P_PUBLISHED
	PointCkpSynced         Point = C.WR_P_CKP_SYNCED
	PointCkpRenamed        Point = C.WR_P_CKP_RENAMED
	PointCkpDone           Point = C.WR_P_CKP_DONE
	PointCompactBase       Point = C.WR_P_COMPACT_BASE
	PointCompactBaseEnd    Point = C.WR_P_COMPACT_BASE_END
	PointCompactCheckpoint Point = C.WR_P_COMPACT_CHECKPOINT
	PointCompactDelete     Point = C.WR_P_COMPACT_DELETE
	pointCount                   = PointCompactDelete + 1
)

// Outcome is what Go answers to an instruction.
type Outcome uint32

const (
	OutcomeOK      Outcome = C.WR_O_OK
	OutcomeFailed  Outcome = C.WR_O_FAILED
	OutcomeAborted Outcome = C.WR_O_ABORTED
)

// Instr is what the core asks Go to do (wr_instr): the fields that the kind does not use are zero. Ignore says that Go
// does not look at the outcome, and Count that a failed outcome is counted. Off and Size are the position and the length
// of a write (a write of an object has Size 0: all its bytes), and the position of a truncate.
type Instr struct {
	Kind          InstrKind
	Role          Role
	What          What
	Point         Point
	Ignore, Count bool
	Index         uint64
	Gen, Seg      uint64
	FirstSeq      uint64
	Off, Size     int64
}

// OpenIn is the segment that the next record goes in, as Open leaves it (EndOff is Cut if there is a cut), and what
// Open cleans up: Cut is -1 if there is no cut, and Torn is the index of a torn last segment to remove, or 0.
type OpenIn struct {
	Gen, Index, FirstSeq, EndOff uint64
	Cut                          int64
	Torn                         uint64
	Version                      uint32
	HasRecords                   bool
}

// CommitIn is what Go passes with every call of a commit: its object files in the order of tx.ops, the length of its
// frame, its sequence number, the limit of a segment, and whether Go's engine has stopped.
type CommitIn struct {
	N, FrameLen, Seq uint64
	Limit            int64
	Stopped          bool
}

// DirEntry is a directory of objects/ that a commit makes files in: its byte, and the index of the first object of the
// commit in it.
type DirEntry struct {
	Dir   uint8
	First uint64
}

// AdoptIn is what Go has of the segment that a compaction has left; the core compares it with the compaction's context.
type AdoptIn struct {
	Gen, Index, FirstSeq, EndOff uint64
	Version                      uint32
	HasRecords                   bool
}

// Writer is the write order of a store that is open: the context that the core keeps, and the inputs of the commit
// that runs, which it passes with every call.
type Writer struct {
	w      C.wr_writer
	p      C.wr_params
	commit *C.wr_commit_in
	dirs   []C.wr_dir_entry
}

// OpenWriter begins Open's cleanup and returns the writer and its first instruction. It panics if the core refuses the
// arguments (invalid params, or numbers that are out of their range).
func OpenWriter(p Params, in OpenIn) (*Writer, Instr) {
	w, ins, ok := tryOpenWriter(p, in)
	if !ok {
		panic("core: wr_write_open refused a valid call")
	}
	return w, ins
}

func tryOpenWriter(p Params, in OpenIn) (*Writer, Instr, bool) {
	w := &Writer{p: cParams(p)}
	var ci C.wr_instr
	oi := C.wr_open_in{
		gen: C.uint64_t(in.Gen), index: C.uint64_t(in.Index), first_seq: C.uint64_t(in.FirstSeq),
		end_off: C.uint64_t(in.EndOff), cut: C.int64_t(in.Cut), torn: C.uint64_t(in.Torn), version: C.uint32_t(in.Version),
		has_records: cFlag(in.HasRecords),
	}
	if C.wr_write_open(&w.w, &w.p, &oi, &ci) != C.WR_OK {
		return nil, Instr{}, false
	}
	return w, instrOf(&ci), true
}

// BeginCommit begins a commit and returns its first instruction. dirs are the directories that the objects go in, in
// the order of the first object in each. It panics if the core refuses the call: a writer with an operation running, or
// numbers or a table that are not valid.
func (w *Writer) BeginCommit(in CommitIn, dirs []DirEntry) Instr {
	ins, ok := w.tryBeginCommit(in, dirs)
	if !ok {
		panic("core: wr_write_commit refused a valid call")
	}
	return ins
}

func (w *Writer) tryBeginCommit(in CommitIn, dirs []DirEntry) (Instr, bool) {
	ci := commitOf(in)
	cd := dirsOf(dirs)
	var out C.wr_instr
	if C.wr_write_commit(&w.w, &w.p, &ci, dirsPtr(cd), C.size_t(len(cd)), &out) != C.WR_OK {
		return Instr{}, false
	}
	ins := instrOf(&out)
	if !ins.Kind.Terminal() {
		w.commit, w.dirs = &ci, cd
	}
	return ins, true
}

// BeginClose begins Close's head and returns its first instruction. stopped says that Go's engine has stopped.
func (w *Writer) BeginClose(stopped bool) Instr {
	var out C.wr_instr
	s := C.int(0)
	if stopped {
		s = 1
	}
	if C.wr_write_close(&w.w, &w.p, s, &out) != C.WR_OK {
		panic("core: wr_write_close refused a valid call")
	}
	return instrOf(&out)
}

// Next answers the instruction that is waiting and returns the next one. It panics if the core refuses the call: an
// outcome that the instruction cannot have, or a call after an end.
func (w *Writer) Next(o Outcome) Instr {
	ins, ok := w.tryNext(o)
	if !ok {
		panic("core: wr_write_next refused a valid call")
	}
	return ins
}

func (w *Writer) tryNext(o Outcome) (Instr, bool) {
	var out C.wr_instr
	if C.wr_write_next(&w.w, &w.p, w.commit, dirsPtr(w.dirs), C.size_t(len(w.dirs)), C.uint32_t(o), &out) != C.WR_OK {
		return Instr{}, false
	}
	ins := instrOf(&out)
	if ins.Kind.Terminal() {
		w.commit, w.dirs = nil, nil
	}
	return ins, true
}

// CheckpointWriter is the write order of one checkpoint that Go has decided to write: the context that the core keeps,
// which is never the context of the Writer, since a checkpoint runs beside the commits. A CheckpointWriter is not safe
// for concurrent use.
type CheckpointWriter struct {
	w C.wr_checkpoint
}

// BeginCheckpointWriter begins a checkpoint and returns its writer and its first instruction. stopped says that the
// writer has stopped, which ends the checkpoint with a Stop and no I/O.
func BeginCheckpointWriter(stopped bool) (*CheckpointWriter, Instr) {
	c := new(CheckpointWriter)
	var out C.wr_instr
	if C.wr_checkpoint_begin(&c.w, cInt(stopped), &out) != C.WR_OK {
		panic("core: wr_checkpoint_begin refused a valid call")
	}
	return c, instrOf(&out)
}

// Next answers the instruction that is waiting, and says whether the writer has stopped by now; it returns the next
// instruction. It panics if the core refuses the call: an outcome that the instruction cannot have, or a call after an
// end.
func (c *CheckpointWriter) Next(o Outcome, stopped bool) Instr {
	ins, ok := c.tryNext(o, stopped)
	if !ok {
		panic("core: wr_checkpoint_next refused a valid call")
	}
	return ins
}

func (c *CheckpointWriter) tryNext(o Outcome, stopped bool) (Instr, bool) {
	var out C.wr_instr
	if C.wr_checkpoint_next(&c.w, C.uint32_t(o), cInt(stopped), &out) != C.WR_OK {
		return Instr{}, false
	}
	return instrOf(&out), true
}

func cInt(b bool) C.int {
	if b {
		return 1
	}
	return 0
}

func commitOf(in CommitIn) C.wr_commit_in {
	return C.wr_commit_in{
		n: C.uint64_t(in.N), frame_len: C.uint64_t(in.FrameLen), seq: C.uint64_t(in.Seq), limit: C.int64_t(in.Limit),
		stopped: cFlag(in.Stopped),
	}
}

func dirsOf(dirs []DirEntry) []C.wr_dir_entry {
	out := make([]C.wr_dir_entry, len(dirs))
	for i, d := range dirs {
		out[i] = C.wr_dir_entry{first: C.uint64_t(d.First), dir: C.uint32_t(d.Dir)}
	}
	return out
}

func dirsPtr(d []C.wr_dir_entry) *C.wr_dir_entry {
	if len(d) == 0 {
		return nil
	}
	return &d[0]
}

func instrOf(c *C.wr_instr) Instr {
	return Instr{
		Kind: InstrKind(c.kind), Role: Role(c.role), What: What(c.what), Point: Point(c.point), Ignore: c.ignore != 0,
		Count: c.count != 0, Index: uint64(c.index), Gen: uint64(c.gen), Seg: uint64(c.seg), FirstSeq: uint64(c.first_seq),
		Off: int64(c.off), Size: int64(c.size),
	}
}

// The raw calls make a call as it is given, so that tests can make bad ones: a pointer is NULL if nil.

func writeOpenRaw(w unsafe.Pointer, p *Params, in, ins unsafe.Pointer) int {
	return withParams(p, func(cp *C.wr_params) int {
		return int(C.wr_write_open((*C.wr_writer)(w), cp, (*C.wr_open_in)(in), (*C.wr_instr)(ins)))
	})
}

func writeCommitRaw(w unsafe.Pointer, p *Params, in, dirs unsafe.Pointer, n uint64, ins unsafe.Pointer) int {
	return withParams(p, func(cp *C.wr_params) int {
		return int(C.wr_write_commit((*C.wr_writer)(w), cp, (*C.wr_commit_in)(in), (*C.wr_dir_entry)(dirs), C.size_t(n),
			(*C.wr_instr)(ins)))
	})
}

func writeCloseRaw(w unsafe.Pointer, p *Params, stopped int32, ins unsafe.Pointer) int {
	return withParams(p, func(cp *C.wr_params) int {
		return int(C.wr_write_close((*C.wr_writer)(w), cp, C.int(stopped), (*C.wr_instr)(ins)))
	})
}

func writeNextRaw(w unsafe.Pointer, p *Params, in, dirs unsafe.Pointer, n uint64, outcome uint32, ins unsafe.Pointer) int {
	return withParams(p, func(cp *C.wr_params) int {
		return int(C.wr_write_next((*C.wr_writer)(w), cp, (*C.wr_commit_in)(in), (*C.wr_dir_entry)(dirs), C.size_t(n),
			C.uint32_t(outcome), (*C.wr_instr)(ins)))
	})
}

func checkpointBeginRaw(w unsafe.Pointer, stopped int32, ins unsafe.Pointer) int {
	return int(C.wr_checkpoint_begin((*C.wr_checkpoint)(w), C.int(stopped), (*C.wr_instr)(ins)))
}

func checkpointNextRaw(w unsafe.Pointer, outcome uint32, stopped int32, ins unsafe.Pointer) int {
	return int(C.wr_checkpoint_next((*C.wr_checkpoint)(w), C.uint32_t(outcome), C.int(stopped), (*C.wr_instr)(ins)))
}

func abiWrite() []abiSize {
	return []abiSize{
		{"wr_writer", abi(C.WR_ABI_WRITER), uint64(C.sizeof_wr_writer)},
		{"wr_instr", abi(C.WR_ABI_INSTR), uint64(C.sizeof_wr_instr)},
		{"wr_open_in", abi(C.WR_ABI_OPEN_IN), uint64(C.sizeof_wr_open_in)},
		{"wr_commit_in", abi(C.WR_ABI_COMMIT_IN), uint64(C.sizeof_wr_commit_in)},
		{"wr_dir_entry", abi(C.WR_ABI_DIR_ENTRY), uint64(C.sizeof_wr_dir_entry)},
		{"wr_adopt_in", abi(C.WR_ABI_ADOPT_IN), uint64(C.sizeof_wr_adopt_in)},
		{"instruction kinds", abi(C.WR_ABI_INSTR_KINDS), uint64(instrKindCount)},
		{"roles", abi(C.WR_ABI_ROLES), uint64(roleCount)},
		{"writes", abi(C.WR_ABI_WHATS), uint64(whatCount)},
		{"points", abi(C.WR_ABI_POINTS), uint64(pointCount)},
		{"wr_checkpoint", abi(C.WR_ABI_CHECKPOINT), uint64(C.sizeof_wr_checkpoint)},
	}
}

// words returns the context as the core keeps it, and setWords makes it what w says: for the tests that forge a context.
func (w *Writer) words() []uint64 {
	out := make([]uint64, len(w.w.w))
	for i := range out {
		out[i] = uint64(w.w.w[i])
	}
	return out
}

func (w *Writer) setWords(v []uint64) {
	for i := range v {
		w.w.w[i] = C.uint64_t(v[i])
	}
}

func (c *CheckpointWriter) words() []uint64 {
	out := make([]uint64, len(c.w.w))
	for i := range out {
		out[i] = uint64(c.w.w[i])
	}
	return out
}

func (c *CheckpointWriter) setWords(v []uint64) {
	for i := range v {
		c.w.w[i] = C.uint64_t(v[i])
	}
}
