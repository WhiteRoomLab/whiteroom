//go:build linux && cgo && whiteroom_core

package core

/*
#include "core.h"
*/
import "C"

import "unsafe"

// What an InstrWant (its Index) asks Go for.
const (
	WantObject uint64 = iota
	WantDir
	WantFrame
	WantEnd
	WantOld
)

// OfferKind is what Go answers to an InstrWant.
type OfferKind uint32

const (
	OfferObject OfferKind = iota
	OfferObjectsEnd
	OfferDir
	OfferFrame
	OfferBaseDone
	OfferEndFrame
	OfferOld
	OfferAbort
)

// CompactIn is what a compaction starts from: the generation that it makes the next of, the first sequence number of the
// base, the size of a segment, the number of segments of other generations that it removes first, whether files of
// objects are written again, and, for the replacement of the empty segment Seg, Replace.
type CompactIn struct {
	OldGen, FirstSeq uint64
	Limit            int64
	NOther, Seg      uint64
	Files, Replace   bool
}

// Offer is an item that Go offers when the core asks for one: Dir and Rewrite for an object, Dir for a directory, Len for
// a frame (the length of its bytes), an end frame, and the number of segments of the old generation.
type Offer struct {
	Kind    OfferKind
	Dir     uint8
	Rewrite bool
	Len     uint64
}

// CompactWriter is the write order of one compaction (or of the replacement of an empty segment): the context that the
// core keeps, which is never the context of the Writer. It is also what the Writer adopts when the compaction has left
// its last segment. A CompactWriter is not safe for concurrent use.
type CompactWriter struct {
	c C.wr_compact
}

// BeginCompact begins a compaction and returns its writer and its first instruction. It panics if the core refuses the
// numbers.
func BeginCompact(in CompactIn) (*CompactWriter, Instr) {
	c, ins, ok := tryBeginCompact(in)
	if !ok {
		panic("core: wr_compact_begin refused a valid call")
	}
	return c, ins
}

func tryBeginCompact(in CompactIn) (*CompactWriter, Instr, bool) {
	c := new(CompactWriter)
	ci := C.wr_compact_in{
		old_gen: C.uint64_t(in.OldGen), first_seq: C.uint64_t(in.FirstSeq), limit: C.int64_t(in.Limit),
		n_other: C.uint64_t(in.NOther), seg: C.uint64_t(in.Seg), files: cFlag(in.Files), replace: cFlag(in.Replace),
	}
	var out C.wr_instr
	if C.wr_compact_begin(&c.c, &ci, &out) != C.WR_OK {
		return nil, Instr{}, false
	}
	return c, instrOf(&out), true
}

// Next answers the instruction that is waiting (not an InstrWant) and returns the next one. It panics if the core refuses
// the call: an outcome that the instruction cannot have, an answer to a want, or a call after an end.
func (c *CompactWriter) Next(o Outcome) Instr {
	ins, ok := c.tryNext(o)
	if !ok {
		panic("core: wr_compact_next refused a valid call")
	}
	return ins
}

func (c *CompactWriter) tryNext(o Outcome) (Instr, bool) {
	var out C.wr_instr
	if C.wr_compact_next(&c.c, C.uint32_t(o), &out) != C.WR_OK {
		return Instr{}, false
	}
	return instrOf(&out), true
}

// Offer answers the InstrWant that is waiting and returns the next instruction. It panics if the core refuses the call:
// an item that the wanted one does not take, a number out of its range, or a call when no want is waiting.
func (c *CompactWriter) Offer(x Offer) Instr {
	ins, ok := c.tryOffer(x)
	if !ok {
		panic("core: wr_compact_offer refused a valid call")
	}
	return ins
}

func (c *CompactWriter) tryOffer(x Offer) (Instr, bool) {
	cx := C.wr_offer{kind: C.uint32_t(x.Kind), dir: C.uint32_t(x.Dir), rewrite: cFlag(x.Rewrite), len: C.uint64_t(x.Len)}
	var out C.wr_instr
	if C.wr_compact_offer(&c.c, &cx, &out) != C.WR_OK {
		return Instr{}, false
	}
	return instrOf(&out), true
}

// AdoptCompacted makes the writer go on in the segment that a compaction has left (its last one, or the replacement),
// which the compaction's context proved: the writer is switched to it, and its header and name are durable. It panics if
// the core refuses the call: a compaction that has not switched to it, or whose syncs after a replacement went wrong, or
// that the writer is already past (the same one again, or an earlier one), or values that are not the compaction's.
func (w *Writer) AdoptCompacted(c *CompactWriter, in AdoptIn) {
	if !w.tryAdoptCompacted(c, in) {
		panic("core: wr_write_adopt_compacted refused a valid call")
	}
}

func (w *Writer) tryAdoptCompacted(c *CompactWriter, in AdoptIn) bool {
	ai := C.wr_adopt_in{
		gen: C.uint64_t(in.Gen), index: C.uint64_t(in.Index), first_seq: C.uint64_t(in.FirstSeq),
		end_off: C.uint64_t(in.EndOff), version: C.uint32_t(in.Version), has_records: cFlag(in.HasRecords),
	}
	return C.wr_write_adopt_compacted(&w.w, &w.p, &c.c, &ai) == C.WR_OK
}

// The raw calls make a call as it is given, so that tests can make bad ones: a pointer is NULL if nil.

func compactBeginRaw(c, in, ins unsafe.Pointer) int {
	return int(C.wr_compact_begin((*C.wr_compact)(c), (*C.wr_compact_in)(in), (*C.wr_instr)(ins)))
}

func compactNextRaw(c unsafe.Pointer, outcome uint32, ins unsafe.Pointer) int {
	return int(C.wr_compact_next((*C.wr_compact)(c), C.uint32_t(outcome), (*C.wr_instr)(ins)))
}

func compactOfferRaw(c, x, ins unsafe.Pointer) int {
	return int(C.wr_compact_offer((*C.wr_compact)(c), (*C.wr_offer)(x), (*C.wr_instr)(ins)))
}

func writeAdoptCompactedRaw(w unsafe.Pointer, p *Params, k, in unsafe.Pointer) int {
	return withParams(p, func(cp *C.wr_params) int {
		return int(C.wr_write_adopt_compacted((*C.wr_writer)(w), cp, (*C.wr_compact)(k), (*C.wr_adopt_in)(in)))
	})
}

func abiCompact() []abiSize {
	return []abiSize{
		{"wr_compact", abi(C.WR_ABI_COMPACT), uint64(C.sizeof_wr_compact)},
		{"wr_compact_in", abi(C.WR_ABI_COMPACT_IN), uint64(C.sizeof_wr_compact_in)},
		{"wr_offer", abi(C.WR_ABI_OFFER), uint64(C.sizeof_wr_offer)},
	}
}

// compactCodes pairs the codes of core.h that the offers and the wants of a compaction use (WR_WANT_ and WR_OFFER_) with
// the constants of the binding.
func compactCodes() []codePair {
	return []codePair{
		{"WR_WANT_OBJECT", uint64(C.WR_WANT_OBJECT), WantObject},
		{"WR_WANT_DIR", uint64(C.WR_WANT_DIR), WantDir},
		{"WR_WANT_FRAME", uint64(C.WR_WANT_FRAME), WantFrame},
		{"WR_WANT_END", uint64(C.WR_WANT_END), WantEnd},
		{"WR_WANT_OLD", uint64(C.WR_WANT_OLD), WantOld},
		{"WR_OFFER_OBJECT", uint64(C.WR_OFFER_OBJECT), uint64(OfferObject)},
		{"WR_OFFER_OBJECTS_END", uint64(C.WR_OFFER_OBJECTS_END), uint64(OfferObjectsEnd)},
		{"WR_OFFER_DIR", uint64(C.WR_OFFER_DIR), uint64(OfferDir)},
		{"WR_OFFER_FRAME", uint64(C.WR_OFFER_FRAME), uint64(OfferFrame)},
		{"WR_OFFER_BASE_DONE", uint64(C.WR_OFFER_BASE_DONE), uint64(OfferBaseDone)},
		{"WR_OFFER_END_FRAME", uint64(C.WR_OFFER_END_FRAME), uint64(OfferEndFrame)},
		{"WR_OFFER_OLD", uint64(C.WR_OFFER_OLD), uint64(OfferOld)},
		{"WR_OFFER_ABORT", uint64(C.WR_OFFER_ABORT), uint64(OfferAbort)},
	}
}

func (c *CompactWriter) words() []uint64 {
	out := make([]uint64, len(c.c.w))
	for i := range out {
		out[i] = uint64(c.c.w[i])
	}
	return out
}

func (c *CompactWriter) setWords(v []uint64) {
	for i := range v {
		c.c.w[i] = C.uint64_t(v[i])
	}
}
