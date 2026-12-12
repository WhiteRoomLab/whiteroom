//go:build linux && cgo && whiteroom_core

package core

/*
#include "core.h"
*/
import "C"

import (
	"unsafe"
)

// SegName names a segment of log/: its generation and its index, both from 1.
type SegName struct{ Gen, Index uint64 }

// EventKind says what Go is to do next, in a decision of the core.
type EventKind uint32

const (
	EventRead           EventKind = C.WR_EV_READ
	EventGeneration     EventKind = C.WR_EV_GENERATION
	EventFromCheckpoint EventKind = C.WR_EV_FROM_CHECKPOINT
	EventRecord         EventKind = C.WR_EV_RECORD
	EventSegmentEnd     EventKind = C.WR_EV_SEGMENT_END
	EventIgnored        EventKind = C.WR_EV_IGNORED
	EventDone           EventKind = C.WR_EV_DONE
	EventFail           EventKind = C.WR_EV_FAIL
)

// PathKind says which file the failure of an event names.
type PathKind uint32

const (
	PathNone       PathKind = C.WR_PATH_NONE
	PathSegment    PathKind = C.WR_PATH_SEGMENT
	PathCheckpoint PathKind = C.WR_PATH_CHECKPOINT
	PathHead       PathKind = C.WR_PATH_HEAD
	PathLog        PathKind = C.WR_PATH_LOG
)

// CkpStatus is what the checkpoint came to in a decision.
type CkpStatus uint32

const (
	CkpAsRead CkpStatus = C.WR_CKP_AS_READ
	CkpUsed   CkpStatus = C.WR_CKP_USED
	CkpStale  CkpStatus = C.WR_CKP_STALE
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

// Decider is a decision of the read of a store (decide in go_decide.go) that the core makes, step by step. It passes
// the inputs with every call.
type Decider struct {
	d    C.wr_decide
	ev   C.wr_decide_event
	p    C.wr_params
	ck   *C.wr_ckp_header
	segs []C.wr_seg_name
	ops  []C.wr_op
	got  C.size_t
}

// MaxOpsCap is the most descriptors that SetOpsCap makes room for (Max_Batch of the core).
const MaxOpsCap = 1 << 20

// OpDesc has the layout of wr_op, so that Go reads the descriptors that the core writes in place. The offsets are
// positions in the body of the record.
type OpDesc struct {
	Table, KeyOff, KeyLen, ValueOff, ValueLen, HashOff, Size, Number, Seq uint64
	Code, Reserved                                                        uint32
}

// SetOpsCap makes room for n descriptors (0 to MaxOpsCap, otherwise the nearest) that the next calls of Next fill with
// the first ops of the record that they return. The room starts at 0. It drops the descriptors of the last event.
func (d *Decider) SetOpsCap(n int) {
	n = min(max(n, 0), MaxOpsCap)
	d.got = 0
	if n != len(d.ops) {
		d.ops = make([]C.wr_op, n)
	}
}

// RecordOps returns the descriptors of the ops of the record of the last event of Next, in place (they are valid until
// the next call of Next or SetOpsCap), and how many ops it has. ok is false if they did not all fit in the room
// (SetOpsCap): then ops is nil, and the first ops of the record are in the room, which is not returned: Go reads the
// ops with an OpsCursor. After any other event it returns no ops and 0.
func (d *Decider) RecordOps() (ops []OpDesc, n uint64, ok bool) {
	n = uint64(d.got)
	if n > uint64(len(d.ops)) {
		return nil, n, false
	}
	if n == 0 {
		return nil, 0, true
	}
	return unsafe.Slice((*OpDesc)(unsafe.Pointer(&d.ops[0])), n), n, true
}

func opsPtr(s []C.wr_op) *C.wr_op {
	if len(s) == 0 {
		return nil
	}
	return &s[0]
}

// BeginDecision starts the decision for the segments segs of log/ (in the order of generation and index), the
// checkpoint ck (nil if there is none, or it is damaged), under the parameters p. It panics if the core refuses them: a
// list that is not sorted, or a checkpoint that no decoder of the core gave.
func BeginDecision(p Params, ck *CkpHeader, segs []SegName) *Decider {
	d, ok := tryDecision(p, ck, segs)
	if !ok {
		panic("core: wr_decide_begin refused a valid call")
	}
	return d
}

func tryDecision(p Params, ck *CkpHeader, segs []SegName) (*Decider, bool) {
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
	if C.wr_decide_begin(&d.d, &d.p, d.ck, segsPtr(d.segs), C.size_t(len(d.segs))) != C.WR_OK {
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
// checkFirstSegment in go_decide.go takes it): a shorter file passes the bytes it has. It panics if the core refuses
// the call: bytes that are not those asked for, or a call after the end.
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
	st := C.wr_decide_next(&d.d, &d.p, d.ck, segsPtr(d.segs), C.size_t(len(d.segs)), bytesPtr(buf), C.size_t(len(buf)),
		a, &d.ev, opsPtr(d.ops), C.size_t(len(d.ops)), &d.got)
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
	if EventKind(e.kind) == EventFail {
		out.Fail = failureOf(int(e.fail.kind), &e.fail)
	}
	return out
}

// The raw calls make a call as it is given, so that tests can make bad ones: a pointer is NULL if nil.

func decideBeginRaw(d unsafe.Pointer, p *Params, ck, segs unsafe.Pointer, n uint64) int {
	return withParams(p, func(cp *C.wr_params) int {
		return int(C.wr_decide_begin((*C.wr_decide)(d), cp, (*C.wr_ckp_header)(ck), (*C.wr_seg_name)(segs),
			C.size_t(n)))
	})
}

func decideNextRaw(d unsafe.Pointer, p *Params, ck, segs unsafe.Pointer, n uint64, buf unsafe.Pointer, l uint64,
	absent int32, ev, ops unsafe.Pointer, capacity uint64, got *uint64) int {
	return withParams(p, func(cp *C.wr_params) int {
		return int(C.wr_decide_next((*C.wr_decide)(d), cp, (*C.wr_ckp_header)(ck), (*C.wr_seg_name)(segs),
			C.size_t(n), (*C.uint8_t)(buf), C.size_t(l), C.int(absent), (*C.wr_decide_event)(ev), (*C.wr_op)(ops),
			C.size_t(capacity), (*C.size_t)(unsafe.Pointer(got))))
	})
}

// opDescLayout is the size, the alignment and the offsets of the fields of wr_op, in the order of OpDesc.
func opDescLayout() (size, align uintptr, offsets []uintptr) {
	var o C.wr_op
	return unsafe.Sizeof(o), unsafe.Alignof(o), []uintptr{
		unsafe.Offsetof(o.table), unsafe.Offsetof(o.key_off), unsafe.Offsetof(o.key_len), unsafe.Offsetof(o.value_off),
		unsafe.Offsetof(o.value_len), unsafe.Offsetof(o.hash_off), unsafe.Offsetof(o.size), unsafe.Offsetof(o.number),
		unsafe.Offsetof(o.seq), unsafe.Offsetof(o.code), unsafe.Offsetof(o.reserved),
	}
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
