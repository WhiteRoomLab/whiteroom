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
	InstrNone InstrKind = iota
	InstrCreate
	InstrWrite
	InstrSync
	InstrClose
	InstrRename
	InstrRemove
	InstrTruncate
	InstrMkdir
	InstrSyncDir
	InstrHeadWrite
	InstrHeadSync
	InstrPoint
	InstrSwitch
	InstrPublish
	InstrDone
	InstrFail
	InstrStop
	InstrMark
	InstrCheckpoint
	InstrWant
	instrKindCount
)

// Role names the file that an instruction is about.
type Role uint32

const (
	RoleNone Role = iota
	RoleObjTemp
	RoleObjDir
	RoleObjects
	RoleCurSeg
	RoleNewSeg
	RoleSegTemp
	RoleTornSeg
	RoleLog
	RoleRoot
	RoleHead
	RoleCkpTemp
	RoleOtherSeg
	RoleGenSeg
	RoleOldSeg
	roleCount
)

// What says what a write writes.
type What uint32

const (
	WhatNone What = iota
	WhatObjData
	WhatSegHeader
	WhatFrame
	WhatCkpBody
	WhatCkpHeader
	WhatBaseFrame
	whatCount
)

// Point is the hook that a point instruction calls.
type Point uint32

const (
	PointNone Point = iota
	PointObjects
	PointWritten
	PointSynced
	PointPublished
	PointCkpSynced
	PointCkpRenamed
	PointCkpDone
	PointCompactBase
	PointCompactBaseEnd
	PointCompactCheckpoint
	PointCompactDelete
	pointCount
)

// Outcome is what Go answers to an instruction.
type Outcome uint32

const (
	OutcomeOK Outcome = iota
	OutcomeFailed
	OutcomeAborted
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

// AdoptIn is the segment that maintenance has left, which Go has synced with its name.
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
	if !terminal(ins.Kind) {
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

// Adopt makes the writer go on in the segment that maintenance has left.
func (w *Writer) Adopt(in AdoptIn) {
	ai := C.wr_adopt_in{
		gen: C.uint64_t(in.Gen), index: C.uint64_t(in.Index), first_seq: C.uint64_t(in.FirstSeq),
		end_off: C.uint64_t(in.EndOff), version: C.uint32_t(in.Version), has_records: cFlag(in.HasRecords),
	}
	if C.wr_write_adopt(&w.w, &w.p, &ai) != C.WR_OK {
		panic("core: wr_write_adopt refused a valid call")
	}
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
	if terminal(ins.Kind) {
		w.commit, w.dirs = nil, nil
	}
	return ins, true
}

// CkptWriter is the write order of one checkpoint that Go has decided to write: the context that the core keeps, which is
// never the context of the Writer, since a checkpoint runs beside the commits. A CkptWriter is not safe for concurrent
// use.
type CkptWriter struct {
	w C.wr_ckpt
}

// BeginCkpt begins a checkpoint and returns its writer and its first instruction. stopped says that the writer has
// stopped, which ends the checkpoint with a Stop and no I/O.
func BeginCkpt(stopped bool) (*CkptWriter, Instr) {
	c := new(CkptWriter)
	var out C.wr_instr
	if C.wr_ckpt_begin(&c.w, cInt(stopped), &out) != C.WR_OK {
		panic("core: wr_ckpt_begin refused a valid call")
	}
	return c, instrOf(&out)
}

// Next answers the instruction that is waiting, and says whether the writer has stopped by now; it returns the next
// instruction. It panics if the core refuses the call: an outcome that the instruction cannot have, or a call after an
// end.
func (c *CkptWriter) Next(o Outcome, stopped bool) Instr {
	ins, ok := c.tryNext(o, stopped)
	if !ok {
		panic("core: wr_ckpt_next refused a valid call")
	}
	return ins
}

func (c *CkptWriter) tryNext(o Outcome, stopped bool) (Instr, bool) {
	var out C.wr_instr
	if C.wr_ckpt_next(&c.w, C.uint32_t(o), cInt(stopped), &out) != C.WR_OK {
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

func terminal(k InstrKind) bool { return k == InstrDone || k == InstrFail || k == InstrStop }

func cFlag(b bool) C.uint32_t {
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

func writeAdoptRaw(w unsafe.Pointer, p *Params, in unsafe.Pointer) int {
	return withParams(p, func(cp *C.wr_params) int {
		return int(C.wr_write_adopt((*C.wr_writer)(w), cp, (*C.wr_adopt_in)(in)))
	})
}

func writeNextRaw(w unsafe.Pointer, p *Params, in, dirs unsafe.Pointer, n uint64, outcome uint32, ins unsafe.Pointer) int {
	return withParams(p, func(cp *C.wr_params) int {
		return int(C.wr_write_next((*C.wr_writer)(w), cp, (*C.wr_commit_in)(in), (*C.wr_dir_entry)(dirs), C.size_t(n),
			C.uint32_t(outcome), (*C.wr_instr)(ins)))
	})
}

func ckptBeginRaw(w unsafe.Pointer, stopped int32, ins unsafe.Pointer) int {
	return int(C.wr_ckpt_begin((*C.wr_ckpt)(w), C.int(stopped), (*C.wr_instr)(ins)))
}

func ckptNextRaw(w unsafe.Pointer, outcome uint32, stopped int32, ins unsafe.Pointer) int {
	return int(C.wr_ckpt_next((*C.wr_ckpt)(w), C.uint32_t(outcome), C.int(stopped), (*C.wr_instr)(ins)))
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
		{"wr_ckpt", abi(C.WR_ABI_CKPT), uint64(C.sizeof_wr_ckpt)},
	}
}

// codePair is a code of core.h and the binding's constant for it.
type codePair struct {
	name          string
	header, goVal uint64
}

// writeCodes pairs every code of core.h that the instructions use (WR_I_, WR_R_, WR_W_, WR_P_, WR_O_: the positions in
// Core.Write_Model) with the constant of the binding.
func writeCodes() []codePair {
	return []codePair{
		{"WR_I_NONE", uint64(C.WR_I_NONE), uint64(InstrNone)},
		{"WR_I_CREATE", uint64(C.WR_I_CREATE), uint64(InstrCreate)},
		{"WR_I_WRITE", uint64(C.WR_I_WRITE), uint64(InstrWrite)},
		{"WR_I_SYNC", uint64(C.WR_I_SYNC), uint64(InstrSync)},
		{"WR_I_CLOSE", uint64(C.WR_I_CLOSE), uint64(InstrClose)},
		{"WR_I_RENAME", uint64(C.WR_I_RENAME), uint64(InstrRename)},
		{"WR_I_REMOVE", uint64(C.WR_I_REMOVE), uint64(InstrRemove)},
		{"WR_I_TRUNCATE", uint64(C.WR_I_TRUNCATE), uint64(InstrTruncate)},
		{"WR_I_MKDIR", uint64(C.WR_I_MKDIR), uint64(InstrMkdir)},
		{"WR_I_SYNC_DIR", uint64(C.WR_I_SYNC_DIR), uint64(InstrSyncDir)},
		{"WR_I_HEAD_WRITE", uint64(C.WR_I_HEAD_WRITE), uint64(InstrHeadWrite)},
		{"WR_I_HEAD_SYNC", uint64(C.WR_I_HEAD_SYNC), uint64(InstrHeadSync)},
		{"WR_I_POINT", uint64(C.WR_I_POINT), uint64(InstrPoint)},
		{"WR_I_SWITCH", uint64(C.WR_I_SWITCH), uint64(InstrSwitch)},
		{"WR_I_PUBLISH", uint64(C.WR_I_PUBLISH), uint64(InstrPublish)},
		{"WR_I_DONE", uint64(C.WR_I_DONE), uint64(InstrDone)},
		{"WR_I_FAIL", uint64(C.WR_I_FAIL), uint64(InstrFail)},
		{"WR_I_STOP", uint64(C.WR_I_STOP), uint64(InstrStop)},
		{"WR_I_MARK", uint64(C.WR_I_MARK), uint64(InstrMark)},
		{"WR_I_CHECKPOINT", uint64(C.WR_I_CHECKPOINT), uint64(InstrCheckpoint)},
		{"WR_I_WANT", uint64(C.WR_I_WANT), uint64(InstrWant)},
		{"WR_R_NONE", uint64(C.WR_R_NONE), uint64(RoleNone)},
		{"WR_R_OBJ_TEMP", uint64(C.WR_R_OBJ_TEMP), uint64(RoleObjTemp)},
		{"WR_R_OBJ_DIR", uint64(C.WR_R_OBJ_DIR), uint64(RoleObjDir)},
		{"WR_R_OBJECTS", uint64(C.WR_R_OBJECTS), uint64(RoleObjects)},
		{"WR_R_CUR_SEG", uint64(C.WR_R_CUR_SEG), uint64(RoleCurSeg)},
		{"WR_R_NEW_SEG", uint64(C.WR_R_NEW_SEG), uint64(RoleNewSeg)},
		{"WR_R_SEG_TEMP", uint64(C.WR_R_SEG_TEMP), uint64(RoleSegTemp)},
		{"WR_R_TORN_SEG", uint64(C.WR_R_TORN_SEG), uint64(RoleTornSeg)},
		{"WR_R_LOG", uint64(C.WR_R_LOG), uint64(RoleLog)},
		{"WR_R_ROOT", uint64(C.WR_R_ROOT), uint64(RoleRoot)},
		{"WR_R_HEAD", uint64(C.WR_R_HEAD), uint64(RoleHead)},
		{"WR_R_CKP_TEMP", uint64(C.WR_R_CKP_TEMP), uint64(RoleCkpTemp)},
		{"WR_R_OTHER_SEG", uint64(C.WR_R_OTHER_SEG), uint64(RoleOtherSeg)},
		{"WR_R_GEN_SEG", uint64(C.WR_R_GEN_SEG), uint64(RoleGenSeg)},
		{"WR_R_OLD_SEG", uint64(C.WR_R_OLD_SEG), uint64(RoleOldSeg)},
		{"WR_W_NONE", uint64(C.WR_W_NONE), uint64(WhatNone)},
		{"WR_W_OBJ_DATA", uint64(C.WR_W_OBJ_DATA), uint64(WhatObjData)},
		{"WR_W_SEG_HEADER", uint64(C.WR_W_SEG_HEADER), uint64(WhatSegHeader)},
		{"WR_W_FRAME", uint64(C.WR_W_FRAME), uint64(WhatFrame)},
		{"WR_W_CKP_BODY", uint64(C.WR_W_CKP_BODY), uint64(WhatCkpBody)},
		{"WR_W_CKP_HEADER", uint64(C.WR_W_CKP_HEADER), uint64(WhatCkpHeader)},
		{"WR_W_BASE_FRAME", uint64(C.WR_W_BASE_FRAME), uint64(WhatBaseFrame)},
		{"WR_P_NONE", uint64(C.WR_P_NONE), uint64(PointNone)},
		{"WR_P_OBJECTS", uint64(C.WR_P_OBJECTS), uint64(PointObjects)},
		{"WR_P_WRITTEN", uint64(C.WR_P_WRITTEN), uint64(PointWritten)},
		{"WR_P_SYNCED", uint64(C.WR_P_SYNCED), uint64(PointSynced)},
		{"WR_P_PUBLISHED", uint64(C.WR_P_PUBLISHED), uint64(PointPublished)},
		{"WR_P_CKP_SYNCED", uint64(C.WR_P_CKP_SYNCED), uint64(PointCkpSynced)},
		{"WR_P_CKP_RENAMED", uint64(C.WR_P_CKP_RENAMED), uint64(PointCkpRenamed)},
		{"WR_P_CKP_DONE", uint64(C.WR_P_CKP_DONE), uint64(PointCkpDone)},
		{"WR_P_COMPACT_BASE", uint64(C.WR_P_COMPACT_BASE), uint64(PointCompactBase)},
		{"WR_P_COMPACT_BASE_END", uint64(C.WR_P_COMPACT_BASE_END), uint64(PointCompactBaseEnd)},
		{"WR_P_COMPACT_CHECKPOINT", uint64(C.WR_P_COMPACT_CHECKPOINT), uint64(PointCompactCheckpoint)},
		{"WR_P_COMPACT_DELETE", uint64(C.WR_P_COMPACT_DELETE), uint64(PointCompactDelete)},
		{"WR_O_OK", uint64(C.WR_O_OK), uint64(OutcomeOK)},
		{"WR_O_FAILED", uint64(C.WR_O_FAILED), uint64(OutcomeFailed)},
		{"WR_O_ABORTED", uint64(C.WR_O_ABORTED), uint64(OutcomeAborted)},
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

func (c *CkptWriter) words() []uint64 {
	out := make([]uint64, len(c.w.w))
	for i := range out {
		out[i] = uint64(c.w.w[i])
	}
	return out
}

func (c *CkptWriter) setWords(v []uint64) {
	for i := range v {
		c.w.w[i] = C.uint64_t(v[i])
	}
}
