//go:build linux && cgo && whiteroom_core

package logdb

import (
	"fmt"
	"math"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/core"
)

// driverBug stops the program when the core and the engine mean something else by the same thing: it is a bug of the
// program, not an error of the store.
func driverBug(format string, args ...any) {
	panic("logdb: core driver: " + fmt.Sprintf(format, args...))
}

// nonNeg returns n, which the core takes as unsigned, and which the engine never makes negative.
func nonNeg(n int64) uint64 {
	if n < 0 {
		driverBug("the negative size %d", n)
	}
	return uint64(n)
}

// smallInt returns u, an index of the core, as an int.
func smallInt(u uint64) int {
	if u > math.MaxInt32 {
		driverBug("the index %d", u)
	}
	return int(u)
}

// coreParams are what Go passes to the core with every call that decodes.
func coreParams() core.Params {
	if maxBody < 0 || maxBody > math.MaxUint32 {
		driverBug("the bound of a body, %d, is no 32-bit size", maxBody)
	}
	return core.Params{Current: currentVersion(), MaxBody: uint32(maxBody)}
}

// The core has checked what it reads from a file, so these values fit the types of the engine; if one does not, the
// core and the engine mean something else by it.
func fromCore64(u uint64) int64 {
	v, ok := toInt64(u)
	if !ok {
		driverBug("the size %d of the core is no int64", u)
	}
	return v
}

func fromCoreInt(u uint64) int {
	v, ok := toInt(u)
	if !ok {
		driverBug("the count %d of the core is no int", u)
	}
	return v
}

func fromCoreByte(u uint32) byte {
	if u > math.MaxUint8 {
		driverBug("the code %d of the core is no byte", u)
	}
	return byte(u)
}

func fromCore32(u uint64) uint32 {
	if u > math.MaxUint32 {
		driverBug("the number %d of the core is no 32-bit number", u)
	}
	return uint32(u)
}

func coreHead(h *headSlot) *core.HeadSlot {
	if h == nil {
		return nil
	}
	return &core.HeadSlot{
		Version: h.version, Counter: h.counter, Gen: uint64(h.gen), Seg: uint64(h.seg), EndOff: nonNeg(int64(h.end)),
		Seq: uint64(h.seq), RecCRC: h.crc,
	}
}

func coreCkpHeader(h ckpHeader) core.CkpHeader {
	return core.CkpHeader{
		Version: h.version, RecCRC: h.recCRC, Gen: uint64(h.gen), Seq: uint64(h.seq), Seg: uint64(h.seg), Off: nonNeg(int64(h.off)),
		BodyLen: nonNeg(h.bodyLen), BodyCRC: h.bodyCRC,
	}
}

func ckpOfCore(h core.CkpHeader) ckpHeader {
	return ckpHeader{
		version: h.Version, gen: genNum(h.Gen), seq: seqNum(h.Seq), seg: segNum(h.Seg), off: segOff(fromCore64(h.Off)),
		recCRC: h.RecCRC, bodyLen: fromCore64(h.BodyLen), bodyCRC: h.BodyCRC,
	}
}

// paramsOf are the parameters that write the version v, or that of the program for 0 (versionOf).
func paramsOf(v uint32) core.Params {
	p := coreParams()
	p.Current = versionOf(v)
	return p
}

func segOfCore(h core.SegHeader) segHeader {
	return segHeader{version: h.Version, gen: genNum(h.Gen), index: segNum(h.Index), firstSeq: seqNum(h.FirstSeq), salt: h.Salt}
}

func slotOfCore(s core.HeadSlot) headSlot {
	return headSlot{
		version: s.Version, counter: s.Counter, gen: genNum(s.Gen), seg: segNum(s.Seg), end: segOff(fromCore64(s.EndOff)),
		seq: seqNum(s.Seq), crc: s.RecCRC,
	}
}
