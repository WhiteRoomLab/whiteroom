//go:build linux && cgo && whiteroom_core

package core

/*
#include "core.h"
*/
import "C"

import (
	"fmt"
	"unsafe"
)

// SegName names a segment of log/: its generation and its index, both from 1.
type SegName struct{ Gen, Index uint64 }

// EventKind says what Go is to do next, in a decision of the core.
type EventKind uint32

const (
	EventRead EventKind = iota + 1
	EventGeneration
	EventFromCheckpoint
	EventRecord
	EventSegmentEnd
	EventIgnored
	EventDone
	EventFail
)

// PathKind says which file the failure of an event names.
type PathKind uint32

const (
	PathNone PathKind = iota
	PathSegment
	PathCheckpoint
	PathHead
	PathLog
)

// CkpStatus is what the checkpoint came to in a decision.
type CkpStatus uint32

const (
	CkpAsRead CkpStatus = iota
	CkpUsed
	CkpStale
)

// Event is what the core asks Go to do, or tells it, in a decision (wr_decide_event; the fields that the kind does
// not use are zero, ReadTo and Cut are -1).
type Event struct {
	Kind     EventKind
	Gen, Seg uint64
	ReadTo   int64 // -1: to the end
	HeadRead bool  // only the first 64 bytes
	Version  uint32
	FirstSeq uint64
	Salt     uint64
	Pos      int64
	FrameLen int64
	BodyLen  int64
	Typ      uint8
	Seq      uint64
	Part     uint64
	Ends     Counts
	Crc      uint32
	Records  uint64
	Cut      int64
	Remove   uint64
	Ckp      CkpStatus
	Path     PathKind
	Fail     *Failure
}

// Decider is a decision of the read of a store (decide in recover.go) that the core makes, step by step. It passes the
// inputs with every call.
type Decider struct {
	d    C.wr_decide
	ev   C.wr_decide_event
	p    C.wr_params
	ck   *C.wr_ckp_header
	lim  *C.wr_head_slot
	segs []C.wr_seg_name
}

// BeginDecision starts the decision for the segments segs of log/ (in the order of generation and index), the
// checkpoint ck (nil if there is none, or it is damaged), and the head lim of the writer that runs beside a reader (nil
// for a writer), under the parameters p. It panics if the core refuses them: a list that is not sorted, or a checkpoint
// or a head that no decoder of the core gave.
func BeginDecision(p Params, ck *CkpHeader, lim *HeadSlot, segs []SegName) *Decider {
	d, ok := tryDecision(p, ck, lim, segs)
	if !ok {
		panic("core: wr_decide_begin refused a valid call")
	}
	return d
}

func tryDecision(p Params, ck *CkpHeader, lim *HeadSlot, segs []SegName) (*Decider, bool) {
	d := &Decider{p: cParams(p), segs: make([]C.wr_seg_name, len(segs))}
	for i, s := range segs {
		d.segs[i] = C.wr_seg_name{gen: C.uint64_t(s.Gen), index: C.uint64_t(s.Index)}
	}
	if ck != nil {
		d.ck = &C.wr_ckp_header{
			gen: C.uint64_t(ck.Gen), seq: C.uint64_t(ck.Seq), seg: C.uint64_t(ck.Seg), off: C.uint64_t(ck.Off),
			body_len: C.uint64_t(ck.BodyLen), version: C.uint32_t(ck.Version), rec_crc: C.uint32_t(ck.RecCRC),
			body_crc: C.uint32_t(ck.BodyCRC),
		}
	}
	if lim != nil {
		d.lim = &C.wr_head_slot{
			counter: C.uint64_t(lim.Counter), gen: C.uint64_t(lim.Gen), seg: C.uint64_t(lim.Seg),
			end_off: C.uint64_t(lim.EndOff), seq: C.uint64_t(lim.Seq), version: C.uint32_t(lim.Version),
			rec_crc: C.uint32_t(lim.RecCRC),
		}
	}
	if C.wr_decide_begin(&d.d, &d.p, d.ck, d.lim, segsPtr(d.segs), C.size_t(len(d.segs))) != C.WR_OK {
		return nil, false
	}
	return d, true
}

func segsPtr(s []C.wr_seg_name) *C.wr_seg_name {
	if len(s) == 0 {
		return nil
	}
	return &s[0]
}

// Next returns the next event. buf is what the last event of the kind EventRead asked for, which Go passes again until
// the next one; absent says that the file is missing, or shrank while it was read (io.ErrUnexpectedEOF, as
// checkFirstSegment in recover.go takes it): a shorter file passes the bytes it has. It panics if the core refuses the
// call: bytes that are not those asked for, or a call after the end.
func (d *Decider) Next(buf []byte, absent bool) Event {
	ev, ok := d.tryNext(buf, absent)
	if !ok {
		panic("core: wr_decide_next refused a valid call")
	}
	return ev
}

func (d *Decider) tryNext(buf []byte, absent bool) (Event, bool) {
	a := C.int(0)
	if absent {
		a = 1
	}
	st := C.wr_decide_next(&d.d, &d.p, d.ck, d.lim, segsPtr(d.segs), C.size_t(len(d.segs)), bytesPtr(buf), C.size_t(len(buf)),
		a, &d.ev)
	if st != C.WR_OK {
		return Event{}, false
	}
	return eventOf(&d.ev), true
}

func eventOf(e *C.wr_decide_event) Event {
	out := Event{
		Kind: EventKind(e.kind), Gen: uint64(e.gen), Seg: uint64(e.seg), ReadTo: int64(e.read_to), HeadRead: e.head_read != 0,
		Version: uint32(e.version), FirstSeq: uint64(e.first_seq), Salt: uint64(e.salt), Pos: int64(e.pos),
		FrameLen: int64(e.frame_len), BodyLen: int64(e.body_len), Typ: uint8(e.typ), Seq: uint64(e.seq),
		Part: uint64(e.part),
		Ends: Counts{
			Parts: uint64(e.ends.parts), Keys: uint64(e.ends.keys), Objects: uint64(e.ends.objects),
			Events: uint64(e.ends.events), NextEvent: uint64(e.ends.next_event),
		},
		Crc: uint32(e.crc), Records: uint64(e.records), Cut: int64(e.cut), Remove: uint64(e.remove), Ckp: CkpStatus(e.ckp),
		Path: PathKind(e.path),
	}
	if e.kind == C.WR_EV_FAIL {
		out.Fail = failureOf(int(e.fail.kind), &e.fail)
	}
	return out
}

// SegPath is the name of the segment in the directory of the store, as the engine makes it.
func SegPath(gen, index uint64) string {
	return fmt.Sprintf("log/%016x-%016x.log", gen, index)
}

func segPath(gen, index uint64) string { return SegPath(gen, index) }

// The raw calls make a call as it is given, so that tests can make bad ones: a pointer is NULL if nil.

func decideBeginRaw(d unsafe.Pointer, p *Params, ck, lim, segs unsafe.Pointer, n uint64) int {
	return withParams(p, func(cp *C.wr_params) int {
		return int(C.wr_decide_begin((*C.wr_decide)(d), cp, (*C.wr_ckp_header)(ck), (*C.wr_head_slot)(lim),
			(*C.wr_seg_name)(segs), C.size_t(n)))
	})
}

func decideNextRaw(d unsafe.Pointer, p *Params, ck, lim, segs unsafe.Pointer, n uint64, buf unsafe.Pointer, l uint64,
	absent int32, ev unsafe.Pointer) int {
	return withParams(p, func(cp *C.wr_params) int {
		return int(C.wr_decide_next((*C.wr_decide)(d), cp, (*C.wr_ckp_header)(ck), (*C.wr_head_slot)(lim),
			(*C.wr_seg_name)(segs), C.size_t(n), (*C.uint8_t)(buf), C.size_t(l), C.int(absent), (*C.wr_decide_event)(ev)))
	})
}

func abiDecide() []abiSize {
	return []abiSize{
		{"wr_seg_name", abi(C.WR_ABI_SEG_NAME), uint64(C.sizeof_wr_seg_name)},
		{"wr_decide", abi(C.WR_ABI_DECIDE), uint64(C.sizeof_wr_decide)},
		{"wr_decide_event", abi(C.WR_ABI_DECIDE_EVENT), uint64(C.sizeof_wr_decide_event)},
	}
}

// words returns the context as the core keeps it, and setWords makes it what w says: for the tests that forge a context.
func (d *Decider) words() []uint64 {
	w := make([]uint64, len(d.d.w))
	for i := range w {
		w[i] = uint64(d.d.w[i])
	}
	return w
}

func (d *Decider) setWords(w []uint64) {
	for i := range w {
		d.d.w[i] = C.uint64_t(w[i])
	}
}
