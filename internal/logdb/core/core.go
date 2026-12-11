//go:build linux && cgo && whiteroom_core

package core

/*
#include "core.h"
*/
import "C"

import (
	"fmt"
	"slices"
	"unsafe"
)

// Params is what the caller passes with a call that decodes. The core refuses invalid ones.
type Params struct {
	Current uint32 // the format version the program writes
	MaxBody uint32 // the bound of a record body (Go's maxBody)
}

// The sizes of the fixed-size formats.
const (
	SegHeaderSize  = 64
	HeadSlotSize   = 64
	HeadSize       = 2 * HeadSlotSize
	ObjHeaderSize  = 16
	CkpHeaderSize  = 64
	MaxUvarintSize = 10

	// MaxKey is the largest key (the engine's MaxKey), and MinBody the length of a record body without payload.
	MaxKey  = 4096
	MinBody = 9
	hashLen = 32
)

// CRC32C continues a CRC-32C (Castagnoli) from init, as hash/crc32.Update does.
func CRC32C(init uint32, b []byte) uint32 {
	var out uint32
	if st := crcRaw(unsafe.Pointer(unsafe.SliceData(b)), uint64(len(b)), init, &out); st != statusOK {
		panic("core: wr_crc32c refused a valid call")
	}
	return out
}

// Oldest returns the oldest format version the program reads, and false if p is invalid.
func Oldest(p Params) (uint32, bool) {
	var out uint32
	return out, oldestRaw(&p, &out) == statusOK
}

// Kind is the kind of a failure.
type Kind uint32

const (
	KindCorrupt Kind = C.WR_KIND_CORRUPT
	KindVersion Kind = C.WR_KIND_VERSION
)

// ReasonCode says why a decoder refused its input. The values are the positions in Core.Failures.Reason; later
// phases append.
type ReasonCode uint32

const (
	ReasonNone ReasonCode = iota
	ReasonShortFile
	ReasonNotSegment
	ReasonNotHead
	ReasonNotObject
	ReasonNotCheckpoint
	ReasonBadFormatVersion
	ReasonBadHeaderCRC
	ReasonBadSlotCRC
	ReasonBadHeaderSize
	ReasonNonzeroReserved
	ReasonWrongNames
	ReasonBadSlotFields
	ReasonBadFileSize
	ReasonNoValidSlot
	ReasonBadHeaderFields
	ReasonBadBodyCRC
	ReasonSealedEnvelope
	ReasonUnknownEnvelope
	ReasonTruncatedRecord
	ReasonBadRecordLength
	ReasonBadRecordCRC
	ReasonNonzeroPadding
	ReasonTruncatedBody
	ReasonUnknownRecordType
	ReasonBadUvarint
	ReasonTrailingBytes
	ReasonTruncatedOp
	ReasonInvalidTable
	ReasonKeyTooLong
	ReasonBadObjectSize
	ReasonUnknownOp
	ReasonTablesOutOfOrder
	ReasonTableNoKeys
	ReasonKeysOutOfOrder
	ReasonObjectOutOfOrder
	ReasonBadObjectLocation
	ReasonUnknownPlacement
	ReasonBadEventCounts
	ReasonNamesIncomplete
	ReasonHeadMismatch
	ReasonMissingSegment
	ReasonNoCompleteGeneration
	ReasonNotInLog
	ReasonRecordFollows
	ReasonNoRecords
	ReasonBadFirstSeq
	ReasonCommitInBase
	ReasonSeqMismatch
	ReasonPartMismatch
	ReasonBaseEndMismatch
	ReasonBaseInGen1
	ReasonBaseAfterEnd
	ReasonEventNumber
	ReasonEventSequenceExact
	ReasonEventSequenceRange
	reasonCount
)

// Failure is what a decoder reports when it refuses its input: a kind, a reason code and the numbers of its text. Go
// makes the error from it. Spans[i] is the offset and the length of a stretch of the buffer; Offset is the offset of
// the damage in a segment, or -1 for the whole file.
type Failure struct {
	Kind   Kind
	Code   ReasonCode
	Args   [4]uint64
	Spans  [2][2]uint64
	Offset int64
}

// Version returns the version that the program does not read, if f is a failure of the kind KindVersion.
func (f *Failure) Version() uint32 { return uint32(f.Args[0]) }

// Reason formats the reason of a corruption as format.go does. buf is the buffer that the decoder looked at, for the
// reasons that name bytes of it. ReasonNotInLog names the segment by its numbers, where the engine names its file.
func (f *Failure) Reason(buf []byte) string {
	a := f.Args
	switch f.Code {
	case ReasonShortFile:
		return "short file"
	case ReasonNotSegment:
		return "not a segment of whiteroom's log"
	case ReasonNotHead:
		return "not a head of whiteroom's log"
	case ReasonNotObject:
		return "not an object of whiteroom's log"
	case ReasonNotCheckpoint:
		return "not a checkpoint of whiteroom's log"
	case ReasonBadFormatVersion:
		return fmt.Sprintf("bad format version %d", a[0])
	case ReasonBadHeaderCRC:
		return "bad header CRC"
	case ReasonBadSlotCRC:
		return "bad slot CRC"
	case ReasonBadHeaderSize:
		return fmt.Sprintf("bad header size %d", a[0])
	case ReasonNonzeroReserved:
		return "nonzero reserved bytes"
	case ReasonWrongNames:
		return fmt.Sprintf("the header names generation %d, index %d", a[0], a[1])
	case ReasonBadSlotFields:
		return "bad slot fields"
	case ReasonBadFileSize:
		return fmt.Sprintf("has %d bytes, want %d", a[0], a[1])
	case ReasonNoValidSlot:
		return "no valid slot"
	case ReasonBadHeaderFields:
		return "bad header fields"
	case ReasonBadBodyCRC:
		return "bad body CRC"
	case ReasonSealedEnvelope:
		return "sealed values are not supported by this version"
	case ReasonUnknownEnvelope:
		return fmt.Sprintf("unknown value envelope %d", a[0])
	case ReasonTruncatedRecord:
		return "truncated record"
	case ReasonBadRecordLength:
		return fmt.Sprintf("bad record length %d", a[0])
	case ReasonBadRecordCRC:
		return "bad record CRC"
	case ReasonNonzeroPadding:
		return "nonzero padding"
	case ReasonTruncatedBody:
		return "truncated body"
	case ReasonUnknownRecordType:
		return fmt.Sprintf("unknown record type %d", a[0])
	case ReasonBadUvarint:
		return "bad uvarint"
	case ReasonTrailingBytes:
		return "trailing bytes"
	case ReasonTruncatedOp:
		return "truncated op"
	case ReasonInvalidTable:
		return fmt.Sprintf("invalid table %d", a[0])
	case ReasonKeyTooLong:
		return fmt.Sprintf("key too long: %d bytes (max %d)", a[0], MaxKey)
	case ReasonBadObjectSize:
		return fmt.Sprintf("bad object size %d", a[0])
	case ReasonUnknownOp:
		return fmt.Sprintf("unknown op %d", a[0])
	case ReasonTablesOutOfOrder:
		return fmt.Sprintf("tables out of order: %d after %d", a[0], a[1])
	case ReasonTableNoKeys:
		return fmt.Sprintf("table %d has no keys", a[0])
	case ReasonKeysOutOfOrder:
		return fmt.Sprintf("keys out of order: %q after %q", f.Span(buf, 0), f.Span(buf, 1))
	case ReasonObjectOutOfOrder:
		return fmt.Sprintf("object %x out of order", f.Span(buf, 0))
	case ReasonBadObjectLocation:
		return fmt.Sprintf("bad location of object %x", f.Span(buf, 0))
	case ReasonUnknownPlacement:
		return fmt.Sprintf("unknown placement %d", a[0])
	case ReasonBadEventCounts:
		return fmt.Sprintf("bad event counts: %d events, next event %d", a[0], a[1])
	case ReasonNamesIncomplete:
		return fmt.Sprintf("names generation %d, which is incomplete", a[0])
	case ReasonHeadMismatch:
		return "the log does not match head"
	case ReasonMissingSegment:
		return fmt.Sprintf("missing segment %d of generation %d", a[0], a[1])
	case ReasonNoCompleteGeneration:
		return "no complete generation"
	case ReasonNotInLog:
		return fmt.Sprintf("the log does not have sequence %d at segment %d of generation %d offset %d", a[0], a[2], a[1], a[3])
	case ReasonRecordFollows:
		return fmt.Sprintf("a valid record follows at offset %d", a[0])
	case ReasonNoRecords:
		return "no records"
	case ReasonBadFirstSeq:
		return fmt.Sprintf("the header names first sequence %d, want %d", a[0], a[1])
	case ReasonCommitInBase:
		return "a commit before the end of the base"
	case ReasonSeqMismatch:
		return fmt.Sprintf("sequence %d, want %d", a[0], a[1])
	case ReasonPartMismatch:
		return fmt.Sprintf("base part %d, want %d", a[0], a[1])
	case ReasonBaseEndMismatch:
		return fmt.Sprintf("the base of generation %d does not match its end record", a[0])
	case ReasonBaseInGen1:
		return "a base record in generation 1"
	case ReasonBaseAfterEnd:
		return "a base record after the end of the base"
	case ReasonEventNumber:
		return fmt.Sprintf("event number %d, want %d or more", a[0], a[1])
	case ReasonEventSequenceExact:
		return fmt.Sprintf("event sequence %d, want %d", a[0], a[1])
	case ReasonEventSequenceRange:
		return fmt.Sprintf("event sequence %d, want 1 to %d", a[0], a[1])
	case ReasonNone, reasonCount:
	}
	panic(fmt.Sprintf("core: no text for the reason code %d", f.Code))
}

// Span returns the stretch of buf that the failure names as its i-th.
func (f *Failure) Span(buf []byte, i int) string {
	off, n := f.Spans[i][0], f.Spans[i][1]
	return string(buf[off : off+n])
}

// SegHeader is the header of a segment (parseSegHeader).
type SegHeader struct {
	Version  uint32
	Gen      uint64
	Index    uint64
	FirstSeq uint64
	Salt     uint64
}

// HeadSlot is a slot of the file head (parseHeadSlot).
type HeadSlot struct {
	Version uint32
	Counter uint64
	Gen     uint64
	Seg     uint64
	EndOff  uint64
	Seq     uint64
	RecCRC  uint32
}

// CkpHeader is the header of a checkpoint (parseCkpHeader).
type CkpHeader struct {
	Version uint32
	RecCRC  uint32
	Gen     uint64
	Seq     uint64
	Seg     uint64
	Off     uint64
	BodyLen uint64
	BodyCRC uint32
}

// Uvarint decodes the unsigned varint at b[from:] as ops.go's uvarint does: n > 0 is the length of the encoding, 0 means
// that b ends inside it (or is empty there), and n < 0 means that it is not one that the engine writes, with the
// magnitude that binary.Uvarint returns (11 for an eleventh byte, 10 for a tenth over 1), or the length when a longer
// encoding than needed ends with 0.
func Uvarint(b []byte, from int) (v uint64, n int) {
	var l uint64
	st := uvarintGetRaw(unsafe.Pointer(unsafe.SliceData(b)), uint64(len(b)), uint64(from), &v, &l)
	switch st {
	case statusOK:
		return v, int(l)
	case statusShort:
		return 0, 0
	case statusBad:
		return 0, -int(l)
	}
	panic("core: wr_uvarint_get refused a valid call")
}

// AppendUvarint appends the encoding of v to dst, as binary.AppendUvarint does.
func AppendUvarint(dst []byte, v uint64) []byte {
	var out [MaxUvarintSize]byte
	var l uint64
	if uvarintPutRaw(unsafe.Pointer(&out[0]), v, &l) != statusOK {
		panic("core: wr_uvarint_put refused a valid call")
	}
	return append(dst, out[:l]...)
}

// ParseSegHeader checks the header at the start of b, the content of the segment named for gen and index, as
// parseSegHeader does. The failure is nil if the header is valid.
func ParseSegHeader(p Params, b []byte, gen, index uint64) (SegHeader, *Failure) {
	var h C.wr_seg_header
	var f C.wr_failure
	cp := cParams(p)
	st := int(C.wr_seg_header_parse(bytesPtr(b), C.size_t(len(b)), &cp, C.uint64_t(gen), C.uint64_t(index), &h, &f))
	if st < 0 {
		panic("core: wr_seg_header_parse refused a valid call")
	}
	return SegHeader{
		Version: uint32(h.version), Gen: uint64(h.gen), Index: uint64(h.index), FirstSeq: uint64(h.first_seq),
		Salt: uint64(h.salt),
	}, failureOf(st, &f)
}

// PutSegHeader returns the 64 bytes of the header of a segment of the version p.Current, whatever version h has.
func PutSegHeader(p Params, h SegHeader) []byte {
	out := make([]byte, SegHeaderSize)
	ch := C.wr_seg_header{
		gen: C.uint64_t(h.Gen), index: C.uint64_t(h.Index), first_seq: C.uint64_t(h.FirstSeq), salt: C.uint64_t(h.Salt),
		version: C.uint32_t(h.Version),
	}
	cp := cParams(p)
	if C.wr_seg_header_put((*C.uint8_t)(unsafe.Pointer(&out[0])), &cp, &ch) != C.WR_OK {
		panic("core: wr_seg_header_put refused a valid call")
	}
	return out
}

// ParseHeadSlot checks slot i (0 or 1) at the start of b, as parseHeadSlot does.
func ParseHeadSlot(p Params, b []byte, i int) (HeadSlot, *Failure) {
	var s C.wr_head_slot
	var f C.wr_failure
	cp := cParams(p)
	st := int(C.wr_head_slot_parse(bytesPtr(b), C.size_t(len(b)), &cp, C.uint32_t(i), &s, &f))
	if st < 0 {
		panic("core: wr_head_slot_parse refused a valid call")
	}
	return slotOf(&s), failureOf(st, &f)
}

// ParseHead returns the valid slot with the larger counter of the head b, and whether a slot has the version before the
// program's, as parseHead does.
func ParseHead(p Params, b []byte) (slot HeadSlot, older bool, fail *Failure) {
	var s C.wr_head_slot
	var f C.wr_failure
	var o C.uint32_t
	cp := cParams(p)
	st := int(C.wr_head_parse(bytesPtr(b), C.size_t(len(b)), &cp, &s, &o, &f))
	if st < 0 {
		panic("core: wr_head_parse refused a valid call")
	}
	return slotOf(&s), o != 0, failureOf(st, &f)
}

// PutHeadSlot returns the 64 bytes of a slot of the head of the version p.Current, whatever version s has.
func PutHeadSlot(p Params, s HeadSlot) []byte {
	out := make([]byte, HeadSlotSize)
	cs := C.wr_head_slot{
		counter: C.uint64_t(s.Counter), gen: C.uint64_t(s.Gen), seg: C.uint64_t(s.Seg), end_off: C.uint64_t(s.EndOff),
		seq: C.uint64_t(s.Seq), version: C.uint32_t(s.Version), rec_crc: C.uint32_t(s.RecCRC),
	}
	cp := cParams(p)
	if C.wr_head_slot_put((*C.uint8_t)(unsafe.Pointer(&out[0])), &cp, &cs) != C.WR_OK {
		panic("core: wr_head_slot_put refused a valid call")
	}
	return out
}

// ParseObjHeader returns the version of the header at the start of b, the content of an object file, as parseObjHeader
// does.
func ParseObjHeader(p Params, b []byte) (uint32, *Failure) {
	var v C.uint32_t
	var f C.wr_failure
	cp := cParams(p)
	st := int(C.wr_obj_header_parse(bytesPtr(b), C.size_t(len(b)), &cp, &v, &f))
	if st < 0 {
		panic("core: wr_obj_header_parse refused a valid call")
	}
	return uint32(v), failureOf(st, &f)
}

// PutObjHeader returns the 16 bytes of the header of an object file of the version p.Current.
func PutObjHeader(p Params) []byte {
	out := make([]byte, ObjHeaderSize)
	cp := cParams(p)
	if C.wr_obj_header_put((*C.uint8_t)(unsafe.Pointer(&out[0])), &cp) != C.WR_OK {
		panic("core: wr_obj_header_put refused a valid call")
	}
	return out
}

// ParseCkpHeader checks the header at the start of b, the content of a checkpoint, as parseCkpHeader does.
func ParseCkpHeader(p Params, b []byte) (CkpHeader, *Failure) {
	var h C.wr_ckp_header
	var f C.wr_failure
	cp := cParams(p)
	st := int(C.wr_ckp_header_parse(bytesPtr(b), C.size_t(len(b)), &cp, &h, &f))
	if st < 0 {
		panic("core: wr_ckp_header_parse refused a valid call")
	}
	return ckpOf(&h), failureOf(st, &f)
}

// CheckCheckpoint checks the header of the checkpoint b, the size of the file and the CRC of the body, as
// parseCheckpoint does without decoding the body.
func CheckCheckpoint(p Params, b []byte) (CkpHeader, *Failure) {
	var h C.wr_ckp_header
	var f C.wr_failure
	cp := cParams(p)
	st := int(C.wr_ckp_parse(bytesPtr(b), C.size_t(len(b)), &cp, &h, &f))
	if st < 0 {
		panic("core: wr_ckp_parse refused a valid call")
	}
	return ckpOf(&h), failureOf(st, &f)
}

// PutCkpHeader returns the 64 bytes of the header of a checkpoint of the version p.Current, whatever version h has.
func PutCkpHeader(p Params, h CkpHeader) []byte {
	out := make([]byte, CkpHeaderSize)
	ch := C.wr_ckp_header{
		gen: C.uint64_t(h.Gen), seq: C.uint64_t(h.Seq), seg: C.uint64_t(h.Seg), off: C.uint64_t(h.Off),
		body_len: C.uint64_t(h.BodyLen), version: C.uint32_t(h.Version), rec_crc: C.uint32_t(h.RecCRC),
		body_crc: C.uint32_t(h.BodyCRC),
	}
	cp := cParams(p)
	if C.wr_ckp_header_put((*C.uint8_t)(unsafe.Pointer(&out[0])), &cp, &ch) != C.WR_OK {
		panic("core: wr_ckp_header_put refused a valid call")
	}
	return out
}

const (
	statusOK      = int(C.WR_OK)
	statusBadCall = int(C.WR_BAD_CALL)
	statusShort   = int(C.WR_SHORT)
	statusBad     = int(C.WR_BAD)
)

func cParams(p Params) C.wr_params {
	return C.wr_params{current: C.uint32_t(p.Current), max_body: C.uint32_t(p.MaxBody)}
}

func bytesPtr(b []byte) *C.uint8_t { return (*C.uint8_t)(unsafe.Pointer(unsafe.SliceData(b))) }

func cFlag(b bool) C.uint32_t {
	if b {
		return 1
	}
	return 0
}

func failureOf(kind int, f *C.wr_failure) *Failure {
	if kind == int(C.WR_KIND_OK) {
		return nil
	}
	return &Failure{
		Kind:   Kind(f.kind),
		Code:   ReasonCode(f.reason),
		Args:   [4]uint64{uint64(f.args[0]), uint64(f.args[1]), uint64(f.args[2]), uint64(f.args[3])},
		Spans:  [2][2]uint64{{uint64(f.span_off[0]), uint64(f.span_len[0])}, {uint64(f.span_off[1]), uint64(f.span_len[1])}},
		Offset: int64(f.offset),
	}
}

func slotOf(s *C.wr_head_slot) HeadSlot {
	return HeadSlot{
		Version: uint32(s.version), Counter: uint64(s.counter), Gen: uint64(s.gen), Seg: uint64(s.seg),
		EndOff: uint64(s.end_off), Seq: uint64(s.seq), RecCRC: uint32(s.rec_crc),
	}
}

func ckpOf(h *C.wr_ckp_header) CkpHeader {
	return CkpHeader{
		Version: uint32(h.version), RecCRC: uint32(h.rec_crc), Gen: uint64(h.gen), Seq: uint64(h.seq),
		Seg: uint64(h.seg), Off: uint64(h.off), BodyLen: uint64(h.body_len), BodyCRC: uint32(h.body_crc),
	}
}

// The raw calls make a call as it is given, so that tests can make bad ones: p is NULL if nil.

func crcRaw(p unsafe.Pointer, n uint64, init uint32, out *uint32) int {
	return int(C.wr_crc32c((*C.uint8_t)(p), C.size_t(n), C.uint32_t(init), (*C.uint32_t)(out)))
}

// crc32cSoft and crc32cHW are CRC32C by one way only, for the tests; crc32cHW says whether the CPU has the hardware CRC.
func crc32cSoft(init uint32, b []byte) uint32 {
	var out uint32
	if crcSoftRaw(unsafe.Pointer(unsafe.SliceData(b)), uint64(len(b)), init, &out) != statusOK {
		panic("core: wr_crc32c_soft refused a valid call")
	}
	return out
}

func crc32cHW(init uint32, b []byte) (uint32, bool) {
	var out uint32
	return out, C.wr_crc32c_hw(C.uint32_t(init), (*C.uint8_t)(unsafe.Pointer(unsafe.SliceData(b))), C.size_t(len(b)), (*C.uint32_t)(&out)) == 1
}

// crc32cHWWith is wr_crc32c_hw for a given feature word; it returns the path taken (0 none, 1 one stream, 2 interleaved).
func crc32cHWWith(word, init uint32, b []byte, out *uint32) int {
	return int(C.wr_crc32c_hw_with(C.uint32_t(word), C.uint32_t(init), (*C.uint8_t)(unsafe.Pointer(unsafe.SliceData(b))), C.size_t(len(b)), (*C.uint32_t)(out)))
}

func crcSoftRaw(p unsafe.Pointer, n uint64, init uint32, out *uint32) int {
	return int(C.wr_crc32c_soft((*C.uint8_t)(p), C.size_t(n), C.uint32_t(init), (*C.uint32_t)(out)))
}

func oldestRaw(p *Params, out *uint32) int {
	if p == nil {
		return int(C.wr_oldest(nil, (*C.uint32_t)(out)))
	}
	cp := cParams(*p)
	return int(C.wr_oldest(&cp, (*C.uint32_t)(out)))
}

func uvarintGetRaw(b unsafe.Pointer, n, from uint64, v, l *uint64) int {
	return int(C.wr_uvarint_get((*C.uint8_t)(b), C.size_t(n), C.size_t(from), (*C.uint64_t)(v), (*C.size_t)(unsafe.Pointer(l))))
}

func uvarintPutRaw(out unsafe.Pointer, v uint64, l *uint64) int {
	return int(C.wr_uvarint_put((*C.uint8_t)(out), C.uint64_t(v), (*C.size_t)(unsafe.Pointer(l))))
}

func withParams(p *Params, fn func(*C.wr_params) int) int {
	if p == nil {
		return fn(nil)
	}
	cp := cParams(*p)
	return fn(&cp)
}

func segParseRaw(b unsafe.Pointer, n uint64, p *Params, gen, index uint64, h, f unsafe.Pointer) int {
	return withParams(p, func(cp *C.wr_params) int {
		return int(C.wr_seg_header_parse((*C.uint8_t)(b), C.size_t(n), cp, C.uint64_t(gen), C.uint64_t(index),
			(*C.wr_seg_header)(h), (*C.wr_failure)(f)))
	})
}

func segPutRaw(out unsafe.Pointer, p *Params, h unsafe.Pointer) int {
	return withParams(p, func(cp *C.wr_params) int {
		return int(C.wr_seg_header_put((*C.uint8_t)(out), cp, (*C.wr_seg_header)(h)))
	})
}

func slotParseRaw(b unsafe.Pointer, n uint64, p *Params, i uint32, s, f unsafe.Pointer) int {
	return withParams(p, func(cp *C.wr_params) int {
		return int(C.wr_head_slot_parse((*C.uint8_t)(b), C.size_t(n), cp, C.uint32_t(i), (*C.wr_head_slot)(s),
			(*C.wr_failure)(f)))
	})
}

func headParseRaw(b unsafe.Pointer, n uint64, p *Params, s, older, f unsafe.Pointer) int {
	return withParams(p, func(cp *C.wr_params) int {
		return int(C.wr_head_parse((*C.uint8_t)(b), C.size_t(n), cp, (*C.wr_head_slot)(s), (*C.uint32_t)(older),
			(*C.wr_failure)(f)))
	})
}

func slotPutRaw(out unsafe.Pointer, p *Params, s unsafe.Pointer) int {
	return withParams(p, func(cp *C.wr_params) int {
		return int(C.wr_head_slot_put((*C.uint8_t)(out), cp, (*C.wr_head_slot)(s)))
	})
}

func objParseRaw(b unsafe.Pointer, n uint64, p *Params, v, f unsafe.Pointer) int {
	return withParams(p, func(cp *C.wr_params) int {
		return int(C.wr_obj_header_parse((*C.uint8_t)(b), C.size_t(n), cp, (*C.uint32_t)(v), (*C.wr_failure)(f)))
	})
}

func objPutRaw(out unsafe.Pointer, p *Params) int {
	return withParams(p, func(cp *C.wr_params) int { return int(C.wr_obj_header_put((*C.uint8_t)(out), cp)) })
}

func ckpHeaderParseRaw(b unsafe.Pointer, n uint64, p *Params, h, f unsafe.Pointer) int {
	return withParams(p, func(cp *C.wr_params) int {
		return int(C.wr_ckp_header_parse((*C.uint8_t)(b), C.size_t(n), cp, (*C.wr_ckp_header)(h), (*C.wr_failure)(f)))
	})
}

func ckpParseRaw(b unsafe.Pointer, n uint64, p *Params, h, f unsafe.Pointer) int {
	return withParams(p, func(cp *C.wr_params) int {
		return int(C.wr_ckp_parse((*C.uint8_t)(b), C.size_t(n), cp, (*C.wr_ckp_header)(h), (*C.wr_failure)(f)))
	})
}

func ckpPutRaw(out unsafe.Pointer, p *Params, h unsafe.Pointer) int {
	return withParams(p, func(cp *C.wr_params) int {
		return int(C.wr_ckp_header_put((*C.uint8_t)(out), cp, (*C.wr_ckp_header)(h)))
	})
}

func abi(what uint32) uint64 { return uint64(C.wr_abi(C.uint32_t(what))) }

type abiSize struct {
	name     string
	ada, cgo uint64
}

func abiSizes() []abiSize {
	return slices.Concat(abiBase(), abiRecords(), abiCheckpoints(), abiDecide(), abiSalvage(), abiWrite(), abiCompact())
}

func abiBase() []abiSize {
	return []abiSize{
		{"wr_params", abi(C.WR_ABI_PARAMS), uint64(C.sizeof_wr_params)},
		{"wr_failure", abi(C.WR_ABI_FAILURE), uint64(C.sizeof_wr_failure)},
		{"wr_seg_header", abi(C.WR_ABI_SEG_HEADER), uint64(C.sizeof_wr_seg_header)},
		{"wr_head_slot", abi(C.WR_ABI_HEAD_SLOT), uint64(C.sizeof_wr_head_slot)},
		{"wr_ckp_header", abi(C.WR_ABI_CKP_HEADER), uint64(C.sizeof_wr_ckp_header)},
	}
}

func abiReasons() uint64 { return abi(C.WR_ABI_REASONS) }

func nop(n uint64) uint64 { return uint64(C.wr_nop(C.size_t(n))) }
