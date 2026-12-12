//go:build linux && cgo && whiteroom_core

package core

/*
#include "core.h"
*/
import "C"

import "unsafe"

// Salvage is the context of the scan of one generation by the salvage scan. The caller keeps it between the calls and
// does not change it.
type Salvage struct {
	c  C.wr_salvage
	p  C.wr_params        // what Next passes, kept here so that a call does not allocate
	ev C.wr_salvage_event // and what it gets back
}

// NewSalvage begins the scan of the generation gen. If useCk, the checkpoint is used, and the sequence number of its
// record is ckSeq.
func NewSalvage(gen uint64, useCk bool, ckSeq uint64) *Salvage {
	s := new(Salvage)
	if C.wr_salvage_begin(&s.c, C.uint64_t(gen), cFlag(useCk), C.uint64_t(ckSeq)) != C.WR_OK {
		panic("core: wr_salvage_begin refused a valid call")
	}
	return s
}

// SalvageSeq is the order of the records that the scan follows (salvageSeq in the logdb tests): the sequence number of
// the last record (S in the base, 0 if S is not known yet), whether the scan is in the base of a generation after the
// first, and the part of the next base record.
type SalvageSeq struct {
	Seq  uint64
	Base bool
	Part uint64
}

// SalvageSeq returns the order that the scan has now.
func (s *Salvage) SalvageSeq() SalvageSeq {
	return SalvageSeq{Seq: uint64(s.c.seq), Base: s.c.base != 0, Part: uint64(s.c.part)}
}

// LastEvent returns the highest event number of the records that the scan has read.
func (s *Salvage) LastEvent() uint64 { return uint64(s.c.last_ev) }

// CheckpointFit is checkpointFit for the checkpoint ck: whether it is used, and, if its record is in the log, the
// length of its frame (else 0). present is false if the segment of the checkpoint is not in the log; seg is that
// segment otherwise. The failure is that of a header of a version that is not read.
func CheckpointFit(p Params, present bool, seg []byte, ck CkpHeader) (use bool, frameLen int, f *Failure) {
	var u C.uint32_t
	var fl C.size_t
	var cf C.wr_failure
	cp := cParams(p)
	c := C.wr_ckp_header{
		gen: C.uint64_t(ck.Gen), seq: C.uint64_t(ck.Seq), seg: C.uint64_t(ck.Seg), off: C.uint64_t(ck.Off),
		body_len: C.uint64_t(ck.BodyLen), version: C.uint32_t(ck.Version), rec_crc: C.uint32_t(ck.RecCRC),
		body_crc: C.uint32_t(ck.BodyCRC),
	}
	st := int(C.wr_salvage_fit(cFlag(present), bytesPtr(seg), C.size_t(len(seg)), &cp, &c, &u, &fl, &cf))
	if st < 0 {
		panic("core: wr_salvage_fit refused a valid call")
	}
	return u != 0, int(fl), failureOf(st, &cf)
}

// SalvageDecision is what readSegment decides from the header of a segment.
type SalvageDecision uint32

const (
	// DecisionScan: the header is read, and the segment is scanned.
	DecisionScan SalvageDecision = C.WR_SALVAGE_SEG_SCAN
	// DecisionRescued: the header was lost and its salt rescued, and the segment is scanned. The caller adds the span
	// "bad header CRC" for its first 64 bytes.
	DecisionRescued SalvageDecision = C.WR_SALVAGE_SEG_SCAN_RESCUED
	// DecisionFirst: the segment is the first of a base, which gives the sequence number of the base.
	DecisionFirst SalvageDecision = C.WR_SALVAGE_SEG_SCAN_FIRST
	// DecisionTornSegment: the segment was being begun when the writer crashed, and has no record.
	DecisionTornSegment SalvageDecision = C.WR_SALVAGE_SEG_TORN_SEGMENT
	// DecisionGapWhole: the whole file cannot be read, for the reason of its header.
	DecisionGapWhole SalvageDecision = C.WR_SALVAGE_SEG_GAP_WHOLE
	// DecisionVersion: the header is of a version that the program does not read (SegmentInfo.IsVersion).
	DecisionVersion SalvageDecision = C.WR_SALVAGE_SEG_VERSION
)

// Scans reports whether the segment is scanned.
func (d SalvageDecision) Scans() bool { return d <= DecisionFirst }

// SegmentInfo is the decision about a segment. Fail is nil unless the decision is DecisionGapWhole (the reason) or the
// header is of a version that the program does not read (Version is its kind).
type SegmentInfo struct {
	Decision  SalvageDecision
	Salt      uint64
	FirstSeq  uint64
	Seq       uint64 // of the scan after the decision
	Fail      *Failure
	IsVersion bool
}

// Segment makes the decisions about the header of the segment at index, whose bytes are b, as readSegment does with
// decodeHeader. last is true for the last segment of the generation. If the segment is to be scanned, the context is
// made to scan b.
func (s *Salvage) Segment(p Params, b []byte, index uint64, last bool) SegmentInfo {
	var seg C.wr_salvage_seg
	cp := cParams(p)
	st := int(C.wr_salvage_segment(&s.c, bytesPtr(b), C.size_t(len(b)), &cp, C.uint64_t(index), cFlag(last), &seg))
	if st < 0 {
		panic("core: wr_salvage_segment refused a valid call")
	}
	info := SegmentInfo{
		Decision: SalvageDecision(seg.decision), Salt: uint64(seg.salt), FirstSeq: uint64(seg.first_seq),
		Seq: uint64(seg.q_seq), IsVersion: st == int(C.WR_KIND_VERSION),
	}
	if info.IsVersion || info.Decision == DecisionGapWhole {
		info.Fail = failureOfKind(&seg.why)
	}
	return info
}

// SalvageKind is the kind of an event of the scan.
type SalvageKind uint32

const (
	ScanEnd      SalvageKind = C.WR_SALVAGE_EV_END
	ScanRecord   SalvageKind = C.WR_SALVAGE_EV_RECORD
	ScanGap      SalvageKind = C.WR_SALVAGE_EV_GAP
	ScanTorn     SalvageKind = C.WR_SALVAGE_EV_TORN
	ScanGapToEnd SalvageKind = C.WR_SALVAGE_EV_GAP_TO_END
)

// SalvageEvent is what the scan found at its position: see core.h.
type SalvageEvent struct {
	Kind                SalvageKind
	Off, Len, Pad       uint64
	Typ                 uint8
	Seq, Part           uint64
	Counts              Counts
	OpCount             uint64
	BodyLen, CRC        uint32
	Lost, WasBase       bool
	LostFirst, LostLast uint64
	EvLo, EvHi          uint64
	SalvageSeq          SalvageSeq
	LastEvent           uint64
	Why                 *Failure // of the bytes that cannot be read
}

// Next returns the next event of the scan of the segment b, which Segment made the context for.
func (s *Salvage) Next(p Params, b []byte) SalvageEvent {
	s.p = cParams(p)
	ev := &s.ev
	if C.wr_salvage_next(&s.c, bytesPtr(b), C.size_t(len(b)), &s.p, ev) != C.WR_OK {
		panic("core: wr_salvage_next refused a valid call")
	}
	e := SalvageEvent{
		Kind: SalvageKind(ev.kind), Off: uint64(ev.off), Len: uint64(ev.len), Pad: uint64(ev.pad), Typ: uint8(ev.typ),
		Seq: uint64(ev.seq), Part: uint64(ev.part), Counts: countsOf(&ev.counts), OpCount: uint64(ev.op_count),
		BodyLen: uint32(ev.body_len), CRC: uint32(ev.crc), Lost: ev.lost != 0, WasBase: ev.was_base != 0,
		LostFirst: uint64(ev.lost_first), LostLast: uint64(ev.lost_last), EvLo: uint64(ev.ev_lo), EvHi: uint64(ev.ev_hi),
		SalvageSeq: SalvageSeq{Seq: uint64(ev.q_seq), Base: ev.q_base != 0, Part: uint64(ev.q_part)},
		LastEvent:  uint64(ev.last_ev),
	}
	if e.Kind == ScanGap || e.Kind == ScanTorn || e.Kind == ScanGapToEnd {
		e.Why = failureOfKind(&ev.why)
	}
	return e
}

// failureOfKind makes the failure that f holds, whose kind says whether there is one.
func failureOfKind(f *C.wr_failure) *Failure { return failureOf(int(f.kind), f) }

// The raw calls make a call as it is given, so that tests can make bad ones: a pointer is NULL if nil.

func salvageBeginRaw(c unsafe.Pointer, gen uint64, useCk uint32, ckSeq uint64) int {
	return int(C.wr_salvage_begin((*C.wr_salvage)(c), C.uint64_t(gen), C.uint32_t(useCk), C.uint64_t(ckSeq)))
}

func salvageFitRaw(present uint32, b unsafe.Pointer, n uint64, p *Params, ck, use, frameLen, f unsafe.Pointer) int {
	return withParams(p, func(cp *C.wr_params) int {
		return int(C.wr_salvage_fit(C.uint32_t(present), (*C.uint8_t)(b), C.size_t(n), cp, (*C.wr_ckp_header)(ck),
			(*C.uint32_t)(use), (*C.size_t)(frameLen), (*C.wr_failure)(f)))
	})
}

func salvageSegmentRaw(c, b unsafe.Pointer, n uint64, p *Params, index uint64, last uint32, seg unsafe.Pointer) int {
	return withParams(p, func(cp *C.wr_params) int {
		return int(C.wr_salvage_segment((*C.wr_salvage)(c), (*C.uint8_t)(b), C.size_t(n), cp, C.uint64_t(index),
			C.uint32_t(last), (*C.wr_salvage_seg)(seg)))
	})
}

func salvageNextRaw(c, b unsafe.Pointer, n uint64, p *Params, ev unsafe.Pointer) int {
	return withParams(p, func(cp *C.wr_params) int {
		return int(C.wr_salvage_next((*C.wr_salvage)(c), (*C.uint8_t)(b), C.size_t(n), cp, (*C.wr_salvage_event)(ev)))
	})
}

func abiSalvage() []abiSize {
	return []abiSize{
		{"wr_salvage", abi(C.WR_ABI_SALVAGE), uint64(C.sizeof_wr_salvage)},
		{"wr_salvage_seg", abi(C.WR_ABI_SALVAGE_SEGMENT), uint64(C.sizeof_wr_salvage_seg)},
		{"wr_salvage_event", abi(C.WR_ABI_SALVAGE_EVENT), uint64(C.sizeof_wr_salvage_event)},
	}
}
