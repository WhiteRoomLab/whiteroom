//go:build linux && cgo && whiteroom_core

package logdb

import (
	"bufio"
	"encoding/binary"
	"maps"
	"slices"
	"sync"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/core"
	"github.com/WhiteRoomLab/whiteroom/internal/vfs"
)

// coreCodec reads and writes the shapes of the files with the core. What it returns, and the errors, are those of
// goCodec, byte for byte.
type coreCodec struct{}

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

func (coreCodec) parseSegHeader(p string, b []byte, gen genNum, index segNum) (segHeader, error) {
	h, f := core.ParseSegHeader(coreParams(), b, uint64(gen), uint64(index))
	if f != nil {
		return segHeader{}, coreError(p, f, b)
	}
	return segOfCore(h), nil
}

func (coreCodec) appendSegHeader(dst []byte, h segHeader) []byte {
	return append(dst, core.PutSegHeader(paramsOf(h.version), core.SegHeader{Version: versionOf(h.version), Gen: uint64(h.gen),
		Index: uint64(h.index), FirstSeq: uint64(h.firstSeq), Salt: h.salt})...)
}

func (coreCodec) parseFrame(b []byte, salt uint64) ([]byte, int, uint32, frameFault) {
	bodyLen, n, crc, f := core.ParseFrame(coreParams(), b, salt)
	if f == nil {
		return b[8 : 8+bodyLen], n, crc, frameFault{}
	}
	if f.Kind != core.KindCorrupt {
		driverBug("the core refuses a frame with a failure of the kind %d", f.Kind)
	}
	switch f.Code { //nolint:exhaustive // the four codes of a frame; the others panic below
	case core.ReasonTruncatedRecord:
		return nil, n, 0, frameFault{kind: frameTruncated}
	case core.ReasonBadRecordLength:
		l, ok := toUint32(f.Args[0])
		if !ok {
			driverBug("the core refuses a frame of the length %d", f.Args[0])
		}
		return nil, n, 0, frameFault{kind: frameBadLength, length: l}
	case core.ReasonBadRecordCRC:
		return nil, n, 0, frameFault{kind: frameBadCRC}
	case core.ReasonNonzeroPadding:
		// The core returns the CRC only for a valid frame.
		return b[8 : 8+bodyLen], n, binary.LittleEndian.Uint32(b[4:]), frameFault{kind: framePadding}
	}
	driverBug("the core refuses a frame with the reason code %d", f.Code)
	return nil, 0, 0, frameFault{}
}

func (coreCodec) appendFrame(dst []byte, salt uint64, body []byte) []byte {
	return core.AppendFrame(coreParams(), dst, salt, body)
}

func (coreCodec) crcOfFrame(frame []byte) uint32 { return binary.LittleEndian.Uint32(frame[4:]) }

// bodyScratch is what a decoding of a record body uses, kept between records by a pool or by a scan.
type bodyScratch struct {
	cur core.OpsCursor
	ops [core.OpsBatch]core.Op
}

var bodyScratchPool = sync.Pool{New: func() any { return new(bodyScratch) }}

func (coreCodec) parseBody(b []byte) (record, string) {
	s := bodyScratchPool.Get().(*bodyScratch)
	defer bodyScratchPool.Put(s)
	info, f := s.cur.Begin(b)
	if f != nil {
		return record{}, coreWhy(f, b)
	}
	rec := record{typ: recType(info.Typ), seq: seqNum(info.Seq), part: info.Part, end: baseEnd{
		parts: info.Counts.Parts, keys: info.Counts.Keys, objects: info.Counts.Objects, events: info.Counts.Events,
		nextEvent: info.Counts.NextEvent,
	}}
	if info.OpCount > 0 {
		rec.ops = make([]op, 0, min(info.OpCount, uint64(len(b))/3))
	}
	for s.cur.Left() > 0 {
		n, f := s.cur.Next(b, s.ops[:])
		rec.ops = appendCoreOps(b, rec.ops, s.ops[:n])
		if f != nil {
			return record{}, coreWhy(f, b)
		}
		if n == 0 {
			driverBug("the cursor has %d ops left and gives none", s.cur.Left())
		}
	}
	return rec, ""
}

// appendOps appends the encoding of ops to a body that starts at dst[start], and sets the valueOff of the ops as
// appendOps does.
func (coreCodec) appendOps(dst []byte, start int, ops []op) []byte {
	dst = core.AppendUvarint(dst, uint64(len(ops)))
	for i := range ops {
		o := &ops[i]
		in := core.OpIn{Code: uint8(o.code), Table: o.table, Key: []byte(o.key), Value: o.value, Hash: o.hash,
			Size: nonNeg(o.size), Number: o.number, Seq: uint64(o.seq)}
		at := len(dst) - start
		var d core.Op
		dst, d = core.AppendOp(dst, &in)
		o.valueOff = 0
		if d.ValueOff != 0 {
			o.valueOff = at + fromCoreInt(d.ValueOff)
		}
	}
	return dst
}

func (c coreCodec) appendCommit(dst []byte, seq seqNum, ops []op) []byte {
	start := len(dst)
	return c.appendOps(core.AppendBodyStart(dst, uint8(recCommit), uint64(seq)), start, ops)
}

func (c coreCodec) appendBase(dst []byte, seq seqNum, part uint64, ops []op) []byte {
	start := len(dst)
	return c.appendOps(core.AppendUvarint(core.AppendBodyStart(dst, uint8(recBase), uint64(seq)), part), start, ops)
}

func (coreCodec) appendBaseEnd(dst []byte, seq seqNum, e baseEnd) []byte {
	return core.AppendBaseEnd(core.AppendBodyStart(dst, uint8(recBaseEnd), uint64(seq)), core.Counts{
		Parts: e.parts, Keys: e.keys, Objects: e.objects, Events: e.events, NextEvent: e.nextEvent,
	})
}

func (coreCodec) parseHead(p string, b []byte) (headSlot, bool, error) {
	s, older, f := core.ParseHead(coreParams(), b)
	if f != nil {
		return headSlot{}, older, coreError(p, f, b)
	}
	return slotOfCore(s), older, nil
}

func (coreCodec) appendHeadSlot(dst []byte, s headSlot) []byte {
	return append(dst, core.PutHeadSlot(paramsOf(s.version), *coreHead(&s))...)
}

func (coreCodec) parseObjHeader(p string, b []byte) (uint32, error) {
	v, f := core.ParseObjHeader(coreParams(), b)
	if f != nil {
		return 0, coreError(p, f, b)
	}
	return v, nil
}

func (coreCodec) appendObjHeader(dst []byte, version uint32) []byte {
	params := coreParams()
	params.Current = version
	return append(dst, core.PutObjHeader(params)...)
}

func (coreCodec) parseCheckpoint(p string, b []byte) (ckpHeader, []byte, error) {
	h, f := core.CheckCheckpoint(coreParams(), b)
	if f != nil {
		return ckpHeader{}, nil, coreError(p, f, b)
	}
	return ckpOfCore(h), b[ckpHeaderSize:], nil
}

func (coreCodec) decodeCheckpoint(h ckpHeader, body []byte, own *owner) (*state, ckpWhy) {
	return coreDecodeCheckpoint(h, body, own)
}

func (coreCodec) appendCkpHeader(dst []byte, h ckpHeader) []byte {
	return append(dst, core.PutCkpHeader(paramsOf(h.version), *coreCkpHeader(h))...)
}

// ckpChunk is how much of the body of a checkpoint coreCodec encodes before it takes its CRC and passes it on: enough
// for the hardware CRC of the core.
const ckpChunk = 16 << 10

// coreCkpWriter writes the body of a checkpoint to w, and keeps its length and its CRC. buf is the encoding that w has
// not been given yet.
type coreCkpWriter struct {
	w   *bufio.Writer
	n   int64
	crc uint32
	buf []byte
	key []byte
}

func (c *coreCkpWriter) flush() {
	if len(c.buf) == 0 {
		return
	}
	c.n += int64(len(c.buf))
	c.crc = core.CRC32C(c.crc, c.buf)
	_, _ = c.w.Write(c.buf)
	c.buf = c.buf[:0]
}

// piece passes p on as one write, as ckpWriter does, so that a large value is a write of its own to w.
func (c *coreCkpWriter) piece(p []byte) {
	c.n += int64(len(p))
	c.crc = core.CRC32C(c.crc, p)
	_, _ = c.w.Write(p)
}

// entry encodes a row of a table. A value of a chunk or more is written apart from what comes before it, as Go does.
func (c *coreCkpWriter) entry(k string, v []byte) {
	c.key = append(c.key[:0], k...)
	if len(v) < ckpChunk {
		c.buf = core.AppendCkpEntry(c.buf, c.key, v)
		c.full()
		return
	}
	c.flush()
	c.buf = core.AppendCkpEntry(c.buf, c.key, v)
	head := len(c.buf) - len(v)
	c.piece(c.buf[:head])
	c.piece(c.buf[head:])
	c.buf = c.buf[:0]
}

func (c *coreCkpWriter) full() {
	if len(c.buf) >= ckpChunk {
		c.flush()
	}
}

func (coreCodec) writeCheckpointBody(f vfs.File, st *state, stop func() error) (int64, uint32, error) {
	w := &coreCkpWriter{w: bufio.NewWriterSize(stopWriter{f, stop}, 64<<10), buf: make([]byte, 0, 2*ckpChunk)}
	_, _ = w.w.Write(make([]byte, ckpHeaderSize))
	w.buf = core.AppendCkpHead(w.buf, core.CkpHead{NextEvent: st.nextEvent, Events: st.events, Tables: uint64(len(st.tables))})
	for _, id := range slices.Sorted(maps.Keys(st.tables)) {
		m := st.tables[id]
		w.buf = core.AppendCkpTable(w.buf, id, fromInt(m.Len()))
		m.Ascend("", func(k string, v []byte) bool {
			w.entry(k, v)
			return true
		})
	}
	w.buf = core.AppendUvarint(w.buf, fromInt(st.objects.Len()))
	st.objects.Ascend("", func(k string, loc objLoc) bool {
		hash := [32]byte([]byte(k))
		var seg, off uint64
		if loc.placement == placeInline {
			seg, off = uint64(loc.seg), nonNeg(int64(loc.off))
		}
		w.buf = core.AppendCkpObject(w.buf, &hash, uint32(loc.placement), seg, off, nonNeg(loc.size))
		w.full()
		return true
	})
	w.flush()
	if err := w.w.Flush(); err != nil {
		return 0, 0, err
	}
	return w.n, w.crc, nil
}
