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

// CkpHead is the three numbers that start the body of a checkpoint.
type CkpHead struct {
	NextEvent, Events, Tables uint64
}

// The kinds of the elements of a checkpoint body that a CkpCursor yields.
const (
	CkpTable   = 1 // the head of a table: Id and Count, its keys
	CkpEntry   = 2 // a key and a value: KeyOff, KeyLen, ValOff, ValLen
	CkpObject  = 3 // an object: HashOff, Placement, and Seg, Off, Size or Size
	CkpObjects = 4 // the number of the objects: Count
)

// The places of an object in a checkpoint.
const (
	PlaceInline = 1 // in a record: Seg, Off, Size
	PlaceFile   = 2 // in a file: Size
)

// CkpItem is an element of a checkpoint body. Positions are in the body.
type CkpItem struct {
	Kind                           uint32
	Placement                      uint32
	ID, Count                      uint64
	KeyOff, KeyLen, ValOff, ValLen uint64
	HashOff                        uint64
	Seg, Off, Size                 uint64
}

func ckpItemOf(i *C.wr_ckp_item) CkpItem {
	return CkpItem{
		Kind: uint32(i.kind), Placement: uint32(i.placement), ID: uint64(i.id), Count: uint64(i.count),
		KeyOff: uint64(i.key_off), KeyLen: uint64(i.key_len), ValOff: uint64(i.val_off), ValLen: uint64(i.val_len),
		HashOff: uint64(i.hash_off), Seg: uint64(i.seg), Off: uint64(i.off), Size: uint64(i.size),
	}
}

// CkpCursor walks the body of a checkpoint, which it was made for. It does not hold the body.
type CkpCursor struct {
	c C.wr_ckp_cursor
}

// BeginCheckpoint reads the numbers that start the body of a checkpoint, and returns the cursor for the rest.
func BeginCheckpoint(body []byte) (*CkpCursor, CkpHead, *Failure) {
	c := new(CkpCursor)
	var h C.wr_ckp_head
	var f C.wr_failure
	st := int(C.wr_ckp_begin(bytesPtr(body), C.size_t(len(body)), &c.c, &h, &f))
	if st < 0 {
		panic("core: wr_ckp_begin refused a valid call")
	}
	return c, CkpHead{NextEvent: uint64(h.next_event), Events: uint64(h.events), Tables: uint64(h.tables)}, failureOf(st, &f)
}

// Next reads the next elements of body, which must be the body that the cursor was made for, into out, and returns how
// many, and whether the end was reached, which comes after the check that no byte is left and that the counts of the
// events are valid. seg is the segment of the header of the checkpoint; p.MaxBody bounds the size of an object in a
// record. The failure is that of decodeCheckpoint, with the elements that come before it in out.
func (c *CkpCursor) Next(p Params, seg uint64, body []byte, out []CkpItem) (n int, done bool, f *Failure) {
	var batch [64]C.wr_ckp_item
	var cf C.wr_failure
	cp := cParams(p)
	for n < len(out) && !done {
		var got C.size_t
		var d C.uint32_t
		st := int(C.wr_ckp_next(bytesPtr(body), C.size_t(len(body)), C.uint64_t(seg), &cp, &c.c, &batch[0],
			C.size_t(min(len(out)-n, len(batch))), &got, &d, &cf))
		if st < 0 {
			panic("core: wr_ckp_next refused a valid call")
		}
		for i := range int(got) {
			out[n+i] = ckpItemOf(&batch[i])
		}
		n += int(got)
		done = d != 0
		if fail := failureOf(st, &cf); fail != nil {
			return n, false, fail
		}
	}
	return n, done, nil
}

// AppendCkpHead appends the numbers that start the body of a checkpoint.
func AppendCkpHead(dst []byte, h CkpHead) []byte {
	ch := C.wr_ckp_head{next_event: C.uint64_t(h.NextEvent), events: C.uint64_t(h.Events), tables: C.uint64_t(h.Tables)}
	return appendWith(dst, 3*MaxUvarintSize, func(out *C.uint8_t, capacity C.size_t, w *C.size_t) C.int {
		return C.wr_ckp_head_put(out, capacity, &ch, w)
	})
}

// AppendCkpTable appends the head of a table: its number, which is not 0, and how many keys it has.
func AppendCkpTable(dst []byte, id uint32, count uint64) []byte {
	return appendWith(dst, 2*MaxUvarintSize, func(out *C.uint8_t, capacity C.size_t, w *C.size_t) C.int {
		return C.wr_ckp_table_put(out, capacity, C.uint32_t(id), C.uint64_t(count), w)
	})
}

// AppendCkpEntry appends an entry of a table: a key, of at most MaxKey bytes, and a plain value. It returns the places of
// the key and of the value from the start of the entry.
func AppendCkpEntry(dst, key, value []byte) (out []byte, keyOff, valOff int) {
	out = appendWith(dst, 3*MaxUvarintSize+len(key)+len(value), func(o *C.uint8_t, capacity C.size_t, w *C.size_t) C.int {
		return C.wr_ckp_entry_put(o, capacity, bytesPtr(key), C.size_t(len(key)), bytesPtr(value), C.size_t(len(value)), w)
	})
	// The key follows its length, and the value follows the envelope and its length.
	keyOff = uvarintLen(uint64(len(key)))
	valOff = keyOff + len(key) + 1 + uvarintLen(uint64(len(value)))
	return out, keyOff, valOff
}

// AppendCkpObject appends an object: its hash, and its place, as CkpItem says it.
func AppendCkpObject(dst []byte, hash *[32]byte, placement uint32, seg, off, size uint64) []byte {
	return appendWith(dst, 32+1+3*MaxUvarintSize, func(o *C.uint8_t, capacity C.size_t, w *C.size_t) C.int {
		return C.wr_ckp_object_put(o, capacity, (*C.uint8_t)(unsafe.Pointer(&hash[0])), 32, C.uint32_t(placement),
			C.uint64_t(seg), C.uint64_t(off), C.uint64_t(size), w)
	})
}

// appendWith makes room for need bytes at the end of dst, calls put to write there, and returns dst with what it wrote.
func appendWith(dst []byte, need int, put func(out *C.uint8_t, capacity C.size_t, w *C.size_t) C.int) []byte {
	dst = slices.Grow(dst, need)
	out := dst[len(dst) : len(dst)+need]
	var w C.size_t
	if put(bytesPtr(out), C.size_t(need), &w) != C.WR_OK {
		panic("core: a writer of a checkpoint refused the call")
	}
	return dst[:len(dst)+int(w)]
}

func uvarintLen(v uint64) int {
	n := 1
	for ; v >= 0x80; v >>= 7 {
		n++
	}
	return n
}

func ckpBeginRaw(b unsafe.Pointer, n uint64, cursor, h, f unsafe.Pointer) int {
	return int(C.wr_ckp_begin((*C.uint8_t)(b), C.size_t(n), (*C.wr_ckp_cursor)(cursor), (*C.wr_ckp_head)(h), (*C.wr_failure)(f)))
}

func ckpNextRaw(b unsafe.Pointer, n, seg uint64, p *Params, cursor, items unsafe.Pointer, capacity uint64, got *uint64,
	done *uint32, f unsafe.Pointer) int {
	return withParams(p, func(cp *C.wr_params) int {
		return int(C.wr_ckp_next((*C.uint8_t)(b), C.size_t(n), C.uint64_t(seg), cp, (*C.wr_ckp_cursor)(cursor),
			(*C.wr_ckp_item)(items), C.size_t(capacity), (*C.size_t)(unsafe.Pointer(got)), (*C.uint32_t)(unsafe.Pointer(done)),
			(*C.wr_failure)(f)))
	})
}

func ckpHeadPutRaw(out unsafe.Pointer, capacity uint64, h unsafe.Pointer, w *uint64) int {
	return int(C.wr_ckp_head_put((*C.uint8_t)(out), C.size_t(capacity), (*C.wr_ckp_head)(h), (*C.size_t)(unsafe.Pointer(w))))
}

func ckpTablePutRaw(out unsafe.Pointer, capacity uint64, id uint32, count uint64, w *uint64) int {
	return int(C.wr_ckp_table_put((*C.uint8_t)(out), C.size_t(capacity), C.uint32_t(id), C.uint64_t(count),
		(*C.size_t)(unsafe.Pointer(w))))
}

func ckpEntryPutRaw(out unsafe.Pointer, capacity uint64, key unsafe.Pointer, klen uint64, value unsafe.Pointer, vlen uint64,
	w *uint64) int {
	return int(C.wr_ckp_entry_put((*C.uint8_t)(out), C.size_t(capacity), (*C.uint8_t)(key), C.size_t(klen), (*C.uint8_t)(value),
		C.size_t(vlen), (*C.size_t)(unsafe.Pointer(w))))
}

func ckpObjectPutRaw(out unsafe.Pointer, capacity uint64, hash unsafe.Pointer, hlen uint64, placement uint32, seg, off, size uint64,
	w *uint64) int {
	return int(C.wr_ckp_object_put((*C.uint8_t)(out), C.size_t(capacity), (*C.uint8_t)(hash), C.size_t(hlen),
		C.uint32_t(placement), C.uint64_t(seg), C.uint64_t(off), C.uint64_t(size), (*C.size_t)(unsafe.Pointer(w))))
}

func abiCheckpoints() []abiSize {
	return []abiSize{
		{"wr_ckp_head", abi(C.WR_ABI_CKP_HEAD), uint64(C.sizeof_wr_ckp_head)},
		{"wr_ckp_cursor", abi(C.WR_ABI_CKP_CURSOR), uint64(C.sizeof_wr_ckp_cursor)},
		{"wr_ckp_item", abi(C.WR_ABI_CKP_ITEM), uint64(C.sizeof_wr_ckp_item)},
	}
}
