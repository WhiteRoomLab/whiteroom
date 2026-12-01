//go:build linux && cgo && whiteroom_core

package core

/*
#include "core.h"
*/
import "C"

import "unsafe"

// Params is what the caller passes with a call that decodes. The core refuses invalid ones.
type Params struct {
	Current uint32 // the format version the program writes
	MaxBody uint32 // the bound of a record body (Go's maxBody)
}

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

const (
	statusOK      = int(C.WR_OK)
	statusBadCall = int(C.WR_BAD_CALL)
)

// crcRaw makes the call as it is given, so that tests can make bad ones.
func crcRaw(p unsafe.Pointer, n uint64, init uint32, out *uint32) int {
	return int(C.wr_crc32c((*C.uint8_t)(p), C.size_t(n), C.uint32_t(init), (*C.uint32_t)(out)))
}

func oldestRaw(p *Params, out *uint32) int {
	if p == nil {
		return int(C.wr_oldest(nil, (*C.uint32_t)(out)))
	}
	cp := C.wr_params{current: C.uint32_t(p.Current), max_body: C.uint32_t(p.MaxBody)}
	return int(C.wr_oldest(&cp, (*C.uint32_t)(out)))
}

func abi(what uint32) uint64 { return uint64(C.wr_abi(C.uint32_t(what))) }

type abiSize struct {
	name     string
	ada, cgo uint64
}

func abiSizes() []abiSize {
	return []abiSize{
		{"wr_params", abi(C.WR_ABI_PARAMS), uint64(C.sizeof_wr_params)},
	}
}

func nop(n uint64) uint64 { return uint64(C.wr_nop(C.size_t(n))) }
