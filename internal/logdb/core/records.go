//go:build linux && cgo && whiteroom_core

package core

/*
#include "core.h"
*/
import "C"

import (
	"slices"
	"unsafe"
)

// FrameLen is the length of the frame of a body of n bytes: 8 bytes of length and CRC, the body, and zeros to a
// multiple of 8 (frameLen).
func FrameLen(n int) int { return 8 + (n+7)&^7 }

// ParseFrame reads the frame at the start of b, in a segment with salt, as parseFrame does. The body is at b[8:8+bodyLen].
// n is the length of the frame whenever the length field is valid, also with a failure (0 otherwise), and bodyLen the
// length of the body then. crc is the CRC field of a frame that is valid. The failure is nil if the frame is valid.
func ParseFrame(p Params, b []byte, salt uint64) (bodyLen, n int, crc uint32, f *Failure) {
	var bl, cr C.uint32_t
	var fl C.size_t
	var cf C.wr_failure
	cp := cParams(p)
	st := int(C.wr_frame_parse(bytesPtr(b), C.size_t(len(b)), C.uint64_t(salt), &cp, &bl, &fl, &cr, &cf))
	if st < 0 {
		panic("core: wr_frame_parse refused a valid call")
	}
	return int(bl), int(fl), uint32(cr), failureOf(st, &cf)
}

// AppendFrame appends the frame of body for a segment with salt to dst, as appendFrame does. It panics if the body is
// shorter than MinBody or longer than p.MaxBody.
func AppendFrame(p Params, dst []byte, salt uint64, body []byte) []byte {
	need := FrameLen(len(body))
	dst = slices.Grow(dst, need)
	out := dst[len(dst) : len(dst)+need]
	var w C.size_t
	cp := cParams(p)
	if C.wr_frame_put(bytesPtr(out), C.size_t(need), C.uint64_t(salt), bytesPtr(body), C.size_t(len(body)), &cp, &w) != C.WR_OK {
		panic("core: wr_frame_put refused the call")
	}
	return dst[:len(dst)+int(w)]
}

// BodyInfo is what a record body says before its ops: Typ is 1 for a commit, 2 for a base and 3 for a base-end.
type BodyInfo struct {
	Typ      uint8
	Seq      uint64
	Part     uint64 // base
	Counts   Counts // base-end
	OpCount  uint64 // commit and base
	OpsFirst uint64 // the position of the first op; the length of the body for a base-end
}

// Counts are the five counts that end a base (baseEnd).
type Counts struct {
	Parts, Keys, Objects, Events, NextEvent uint64
}

func infoOf(i *C.wr_body_info) BodyInfo {
	return BodyInfo{
		Typ: uint8(i.typ), Seq: uint64(i.seq), Part: uint64(i.part), Counts: countsOf(&i.counts),
		OpCount: uint64(i.op_count), OpsFirst: uint64(i.ops_first),
	}
}

func countsOf(c *C.wr_counts) Counts {
	return Counts{
		Parts: uint64(c.parts), Keys: uint64(c.keys), Objects: uint64(c.objects), Events: uint64(c.events),
		NextEvent: uint64(c.next_event),
	}
}

// ParseBody checks the record body b, ops and all, as parseBody does.
func ParseBody(b []byte) (BodyInfo, *Failure) {
	var i C.wr_body_info
	var f C.wr_failure
	st := int(C.wr_body_parse(bytesPtr(b), C.size_t(len(b)), &i, &f))
	if st < 0 {
		panic("core: wr_body_parse refused a valid call")
	}
	return infoOf(&i), failureOf(st, &f)
}

// Op is an op of a record body: the code is 1 put, 2 delete, 3 inline object, 4 file object, 5 event. KeyOff,
// ValueOff and HashOff are positions in the body; a delete and a file object have no value, so ValueOff is 0.
type Op struct {
	Code                                        uint8
	Table                                       uint32
	KeyOff, KeyLen, ValueOff, ValueLen, HashOff uint64
	Size, Number, Seq                           uint64
}

func opOf(o *C.wr_op) Op {
	return Op{
		Code: uint8(o.code), Table: uint32(o.table), KeyOff: uint64(o.key_off), KeyLen: uint64(o.key_len),
		ValueOff: uint64(o.value_off), ValueLen: uint64(o.value_len), HashOff: uint64(o.hash_off),
		Size: uint64(o.size), Number: uint64(o.number), Seq: uint64(o.seq),
	}
}

// OpsCursor walks the ops of a record body, which it was made for. It does not hold the body. It keeps the memory that
// the calls of the core fill, so that one cursor can walk the bodies of many records one after the other (Begin).
type OpsCursor struct {
	c     C.wr_ops_cursor
	f     C.wr_failure
	got   C.size_t
	batch [OpsBatch]C.wr_op
}

// OpsBatch is how many ops one call of the core fills; a record that has more takes more calls.
const OpsBatch = 256

// BeginOps checks the head of the record body b, as parseBody does as far as its ops, and returns the cursor for them.
// A body without ops is checked to its end.
func BeginOps(b []byte) (*OpsCursor, BodyInfo, *Failure) {
	c := new(OpsCursor)
	i, f := c.Begin(b)
	return c, i, f
}

// Begin is BeginOps on a cursor that has walked another body: it makes the cursor that of b.
func (c *OpsCursor) Begin(b []byte) (BodyInfo, *Failure) {
	var i C.wr_body_info
	st := int(C.wr_ops_begin(bytesPtr(b), C.size_t(len(b)), &c.c, &i, &c.f))
	if st < 0 {
		panic("core: wr_ops_begin refused a valid call")
	}
	return infoOf(&i), failureOf(st, &c.f)
}

// Left returns how many ops the cursor has left.
func (c *OpsCursor) Left() uint64 { return uint64(c.c.left) }

// Next reads the next len(out) ops of b, which must be the body that the cursor was made for, or those that are left,
// and returns how many. After the last op it checks that no byte is left. The failure is that of parseBody, with the
// ops that come before it in out.
func (c *OpsCursor) Next(b []byte, out []Op) (int, *Failure) {
	n := 0
	for n < len(out) && c.c.left > 0 {
		st := int(C.wr_ops_next(bytesPtr(b), C.size_t(len(b)), &c.c, &c.batch[0], C.size_t(min(len(out)-n, len(c.batch))), &c.got, &c.f))
		if st < 0 {
			panic("core: wr_ops_next refused a valid call")
		}
		for i := range int(c.got) {
			out[n+i] = opOf(&c.batch[i])
		}
		n += int(c.got)
		if fail := failureOf(st, &c.f); fail != nil {
			return n, fail
		}
	}
	return n, nil
}

// AppendBodyStart appends the type and the sequence number that start a record body (appendBodyStart).
func AppendBodyStart(dst []byte, typ uint8, seq uint64) []byte {
	dst = slices.Grow(dst, MinBody)
	out := dst[len(dst) : len(dst)+MinBody]
	var w C.size_t
	if C.wr_body_put_start(bytesPtr(out), MinBody, C.uint32_t(typ), C.uint64_t(seq), &w) != C.WR_OK {
		panic("core: wr_body_put_start refused a valid call")
	}
	return dst[:len(dst)+int(w)]
}

// AppendBaseEnd appends the counts that follow the start of a base-end record (appendBaseEnd).
func AppendBaseEnd(dst []byte, e Counts) []byte {
	ce := C.wr_counts{
		parts: C.uint64_t(e.Parts), keys: C.uint64_t(e.Keys), objects: C.uint64_t(e.Objects),
		events: C.uint64_t(e.Events), next_event: C.uint64_t(e.NextEvent),
	}
	need := 5 * MaxUvarintSize
	dst = slices.Grow(dst, need)
	out := dst[len(dst) : len(dst)+need]
	var w C.size_t
	if C.wr_base_end_put(bytesPtr(out), C.size_t(need), &ce, &w) != C.WR_OK {
		panic("core: wr_base_end_put refused a valid call")
	}
	return dst[:len(dst)+int(w)]
}

// OpIn is an op to encode. Key is for a put and a delete, Value for a put, an inline object and an event, Hash for an
// inline and a file object; Size is that of a file object, Number and Seq those of an event. What the code does not use
// is left out.
type OpIn struct {
	Code        uint8
	Table       uint32
	Key, Value  []byte
	Hash        [32]byte
	Size        uint64
	Number, Seq uint64
}

func (o *OpIn) cOp() C.wr_op {
	return C.wr_op{
		table: C.uint64_t(o.Table), key_len: C.uint64_t(len(o.Key)), value_len: C.uint64_t(len(o.Value)),
		size: C.uint64_t(o.Size), number: C.uint64_t(o.Number), seq: C.uint64_t(o.Seq), code: C.uint32_t(o.Code),
	}
}

// OpSize returns the length of the encoding of o, or false if it cannot be encoded.
func OpSize(o *OpIn) (int, bool) {
	co := o.cOp()
	var n C.size_t
	ok := C.wr_op_size(&co, &n) == C.WR_OK
	return int(n), ok
}

// AppendOp appends the encoding of o to dst, and returns the places of its key, its value and its hash from the start
// of the op (appendOps). It panics if o cannot be encoded.
func AppendOp(dst []byte, o *OpIn) (out []byte, d Op) {
	n, ok := OpSize(o)
	if !ok {
		panic("core: an op that cannot be encoded")
	}
	co := o.cOp()
	dst = slices.Grow(dst, n)
	buf := dst[len(dst) : len(dst)+n]
	var w C.size_t
	st := C.wr_op_put(bytesPtr(buf), C.size_t(n), &co, bytesPtr(o.Key), C.size_t(len(o.Key)), bytesPtr(o.Value),
		C.size_t(len(o.Value)), (*C.uint8_t)(unsafe.Pointer(&o.Hash[0])), C.size_t(len(o.Hash)), &w)
	if st != C.WR_OK {
		panic("core: wr_op_put refused the call")
	}
	return dst[:len(dst)+int(w)], opOf(&co)
}

// The raw calls make a call as it is given, so that tests can make bad ones: a pointer is NULL if nil.

func frameParseRaw(b unsafe.Pointer, n, salt uint64, p *Params, bodyLen, frameLen, crc, f unsafe.Pointer) int {
	return withParams(p, func(cp *C.wr_params) int {
		return int(C.wr_frame_parse((*C.uint8_t)(b), C.size_t(n), C.uint64_t(salt), cp, (*C.uint32_t)(bodyLen),
			(*C.size_t)(frameLen), (*C.uint32_t)(crc), (*C.wr_failure)(f)))
	})
}

func framePutRaw(out unsafe.Pointer, capacity, salt uint64, body unsafe.Pointer, n uint64, p *Params, w *uint64) int {
	return withParams(p, func(cp *C.wr_params) int {
		return int(C.wr_frame_put((*C.uint8_t)(out), C.size_t(capacity), C.uint64_t(salt), (*C.uint8_t)(body), C.size_t(n), cp,
			(*C.size_t)(unsafe.Pointer(w))))
	})
}

func bodyParseRaw(b unsafe.Pointer, n uint64, info, f unsafe.Pointer) int {
	return int(C.wr_body_parse((*C.uint8_t)(b), C.size_t(n), (*C.wr_body_info)(info), (*C.wr_failure)(f)))
}

func opsBeginRaw(b unsafe.Pointer, n uint64, cursor, info, f unsafe.Pointer) int {
	return int(C.wr_ops_begin((*C.uint8_t)(b), C.size_t(n), (*C.wr_ops_cursor)(cursor), (*C.wr_body_info)(info),
		(*C.wr_failure)(f)))
}

func opsNextRaw(b unsafe.Pointer, n uint64, cursor, ops unsafe.Pointer, capacity uint64, got *uint64, f unsafe.Pointer) int {
	return int(C.wr_ops_next((*C.uint8_t)(b), C.size_t(n), (*C.wr_ops_cursor)(cursor), (*C.wr_op)(ops), C.size_t(capacity),
		(*C.size_t)(unsafe.Pointer(got)), (*C.wr_failure)(f)))
}

func bodyPutStartRaw(out unsafe.Pointer, capacity uint64, typ uint32, seq uint64, w *uint64) int {
	return int(C.wr_body_put_start((*C.uint8_t)(out), C.size_t(capacity), C.uint32_t(typ), C.uint64_t(seq),
		(*C.size_t)(unsafe.Pointer(w))))
}

func baseEndPutRaw(out unsafe.Pointer, capacity uint64, e unsafe.Pointer, w *uint64) int {
	return int(C.wr_base_end_put((*C.uint8_t)(out), C.size_t(capacity), (*C.wr_counts)(e), (*C.size_t)(unsafe.Pointer(w))))
}

func opSizeRaw(o unsafe.Pointer, n *uint64) int {
	return int(C.wr_op_size((*C.wr_op)(o), (*C.size_t)(unsafe.Pointer(n))))
}

func opPutRaw(out unsafe.Pointer, capacity uint64, o, key unsafe.Pointer, klen uint64, value unsafe.Pointer, vlen uint64,
	hash unsafe.Pointer, hlen uint64, w *uint64) int {
	return int(C.wr_op_put((*C.uint8_t)(out), C.size_t(capacity), (*C.wr_op)(o), (*C.uint8_t)(key), C.size_t(klen),
		(*C.uint8_t)(value), C.size_t(vlen), (*C.uint8_t)(hash), C.size_t(hlen), (*C.size_t)(unsafe.Pointer(w))))
}

func abiRecords() []abiSize {
	return []abiSize{
		{"wr_op", abi(C.WR_ABI_OP), uint64(C.sizeof_wr_op)},
		{"wr_body_info", abi(C.WR_ABI_BODY_INFO), uint64(C.sizeof_wr_body_info)},
		{"wr_ops_cursor", abi(C.WR_ABI_OPS_CURSOR), uint64(C.sizeof_wr_ops_cursor)},
		{"wr_counts", abi(C.WR_ABI_COUNTS), uint64(C.sizeof_wr_counts)},
	}
}
