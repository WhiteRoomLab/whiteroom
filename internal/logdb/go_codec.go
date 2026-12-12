package logdb

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"maps"
	"math"
	"slices"

	"github.com/WhiteRoomLab/whiteroom/internal/vfs"
)

var castagnoli = crc32.MakeTable(crc32.Castagnoli)

// checkStart checks what comes before the CRC of a header: a version that is not read, the size, the magic and the
// version.
func checkStart(path string, b []byte, size int, magic, what string) error {
	if err := unreadable(path, b, magic); err != nil {
		return err
	}
	if len(b) < size {
		return corruptFile(path, "short file")
	}
	if string(b[:8]) != magic {
		return corruptFile(path, "not "+what+" of whiteroom's log")
	}
	if v := binary.LittleEndian.Uint32(b[8:]); v < oldestVersion() || v > currentVersion() {
		return corruptFile(path, fmt.Sprintf("bad format version %d", v))
	}
	return nil
}

func checkCRC(b []byte) bool {
	return crc32.Checksum(b[:60], castagnoli) == binary.LittleEndian.Uint32(b[60:])
}

// envelopeReason says why a value of envelope env cannot be read, or returns "".
func envelopeReason(env envKind) string {
	switch env {
	case envPlain:
		return ""
	case envSealed:
		return "sealed values are not supported by this version"
	}
	return fmt.Sprintf("unknown value envelope %d", env)
}

func appendSegHeader(dst []byte, h segHeader) []byte {
	start := len(dst)
	dst = append(dst, segMagic...)
	dst = binary.LittleEndian.AppendUint32(dst, versionOf(h.version))
	dst = binary.LittleEndian.AppendUint32(dst, segHeaderSize)
	dst = binary.LittleEndian.AppendUint64(dst, uint64(h.gen))
	dst = binary.LittleEndian.AppendUint64(dst, uint64(h.index))
	dst = binary.LittleEndian.AppendUint64(dst, uint64(h.firstSeq))
	dst = binary.LittleEndian.AppendUint64(dst, h.salt)
	dst = append(dst, make([]byte, 12)...)
	return binary.LittleEndian.AppendUint32(dst, crc32.Checksum(dst[start:], castagnoli))
}

// parseSegHeader checks the header at the start of b, the content of the segment at path, which is named for gen
// and index. The continuity of firstSeq is for the caller to check.
func parseSegHeader(path string, b []byte, gen genNum, index segNum) (segHeader, error) {
	if err := checkStart(path, b, segHeaderSize, segMagic, "a segment"); err != nil {
		return segHeader{}, err
	}
	if !checkCRC(b) {
		return segHeader{}, corruptFile(path, "bad header CRC")
	}
	if n := binary.LittleEndian.Uint32(b[12:]); n != segHeaderSize {
		return segHeader{}, corruptFile(path, fmt.Sprintf("bad header size %d", n))
	}
	if !allZero(b[48:60]) {
		return segHeader{}, corruptFile(path, "nonzero reserved bytes")
	}
	h := segHeader{
		version:  binary.LittleEndian.Uint32(b[8:]),
		gen:      genNum(binary.LittleEndian.Uint64(b[16:])),
		index:    segNum(binary.LittleEndian.Uint64(b[24:])),
		firstSeq: seqNum(binary.LittleEndian.Uint64(b[32:])),
		salt:     binary.LittleEndian.Uint64(b[40:]),
	}
	if h.gen != gen || h.index != index {
		return segHeader{}, corruptFile(path, fmt.Sprintf("the header names generation %d, index %d", h.gen, h.index))
	}
	return h, nil
}

func frameCRC(salt uint64, length, body []byte) uint32 {
	var s [8]byte
	binary.LittleEndian.PutUint64(s[:], salt)
	c := crc32.Update(0, castagnoli, s[:])
	c = crc32.Update(c, castagnoli, length)
	return crc32.Update(c, castagnoli, body)
}

// appendFrame appends the frame of body for a segment with salt. It panics if the body could not be read again.
func appendFrame(dst []byte, salt uint64, body []byte) []byte {
	l, ok := toUint32(uint64(len(body)))
	if len(body) < minBody || len(body) > maxBody() || !ok {
		panic(fmt.Sprintf("logdb: a record body of %d bytes", len(body)))
	}
	start := len(dst)
	dst = binary.LittleEndian.AppendUint32(dst, l)
	dst = binary.LittleEndian.AppendUint32(dst, frameCRC(salt, dst[start:], body))
	dst = append(dst, body...)
	return append(dst, make([]byte, frameLen(len(body))-8-len(body))...)
}

// parseFrame reads the frame at the start of b in a segment with salt, and returns why b does not start with a frame.
// n is set whenever the length field is valid, also with a fault, so that a caller that has read the start of a frame
// knows how much to read. body, which aliases b, and crc, the frame's CRC field, are set when the CRC verified (no
// fault, or frameFault padding); otherwise they are nil and 0.
func parseFrame(b []byte, salt uint64) (body []byte, n int, crc uint32, fault frameFault) {
	if len(b) < 8 {
		return nil, 0, 0, frameFault{kind: frameTruncated}
	}
	l := binary.LittleEndian.Uint32(b)
	if l < minBody || int64(l) > int64(maxBody()) {
		return nil, 0, 0, frameFault{kind: frameBadLength, length: l}
	}
	n = frameLen(int(l))
	if len(b) < n {
		return nil, n, 0, frameFault{kind: frameTruncated}
	}
	body = b[8 : 8+l]
	crc = binary.LittleEndian.Uint32(b[4:])
	if crc != frameCRC(salt, b[:4], body) {
		return nil, n, 0, frameFault{kind: frameBadCRC}
	}
	if !allZero(b[8+l : n]) {
		return body, n, crc, frameFault{kind: framePadding}
	}
	return body, n, crc, frameFault{}
}

func appendHeadSlot(dst []byte, s headSlot) []byte {
	start := len(dst)
	dst = append(dst, headMagic...)
	dst = binary.LittleEndian.AppendUint32(dst, versionOf(s.version))
	dst = binary.LittleEndian.AppendUint32(dst, 0)
	dst = binary.LittleEndian.AppendUint64(dst, s.counter)
	dst = binary.LittleEndian.AppendUint64(dst, uint64(s.gen))
	dst = binary.LittleEndian.AppendUint64(dst, uint64(s.seg))
	dst = binary.LittleEndian.AppendUint64(dst, fromInt64(int64(s.end)))
	dst = binary.LittleEndian.AppendUint64(dst, uint64(s.seq))
	dst = binary.LittleEndian.AppendUint32(dst, s.crc)
	return binary.LittleEndian.AppendUint32(dst, crc32.Checksum(dst[start:], castagnoli))
}

// parseHeadSlot checks slot i of the file head at path, whose bytes are b.
func parseHeadSlot(path string, b []byte, i int) (headSlot, error) {
	if err := checkStart(path, b, headSlotSize, headMagic, "a head"); err != nil {
		return headSlot{}, err
	}
	if !checkCRC(b) {
		return headSlot{}, corruptFile(path, "bad slot CRC")
	}
	if binary.LittleEndian.Uint32(b[12:]) != 0 {
		return headSlot{}, corruptFile(path, "nonzero reserved bytes")
	}
	s := headSlot{
		version: binary.LittleEndian.Uint32(b[8:]),
		counter: binary.LittleEndian.Uint64(b[16:]),
		gen:     genNum(binary.LittleEndian.Uint64(b[24:])),
		seg:     segNum(binary.LittleEndian.Uint64(b[32:])),
		seq:     seqNum(binary.LittleEndian.Uint64(b[48:])),
		crc:     binary.LittleEndian.Uint32(b[56:]),
	}
	end := binary.LittleEndian.Uint64(b[40:])
	if s.counter%2 != fromInt(i) || s.gen == 0 || s.seg == 0 || end < segHeaderSize || end%8 != 0 ||
		end > math.MaxInt64 {
		return headSlot{}, corruptFile(path, "bad slot fields")
	}
	s.end = segOff(end)
	return s, nil
}

// parseHead returns the valid slot with the larger counter of the file head at path, whose content is b, and whether
// a slot that has the magic of head is of the version before this program's. A slot of a version that this program does
// not read makes it fail, whatever the other slot holds.
func parseHead(path string, b []byte) (headSlot, bool, error) {
	older := false
	for i := 0; i < min(len(b), headSize); i += headSlotSize {
		if err := unreadable(path, b[i:], headMagic); err != nil {
			return headSlot{}, false, err
		}
		if s := b[i:]; len(s) >= 12 && string(s[:8]) == headMagic {
			if v := binary.LittleEndian.Uint32(s[8:]); v != 0 && v != currentVersion() {
				older = true
			}
		}
	}
	if len(b) != headSize {
		return headSlot{}, older, corruptFile(path, fmt.Sprintf("has %d bytes, want %d", len(b), headSize))
	}
	var slots []headSlot
	for i := range 2 {
		if s, err := parseHeadSlot(path, b[i*headSlotSize:(i+1)*headSlotSize], i); err == nil {
			slots = append(slots, s)
		}
	}
	switch len(slots) {
	case 0:
		return headSlot{}, older, corruptFile(path, "no valid slot")
	case 2:
		if slots[0].counter < slots[1].counter {
			return slots[1], older, nil
		}
	}
	return slots[0], older, nil
}

func appendObjHeader(dst []byte, version uint32) []byte {
	dst = append(dst, objMagic...)
	dst = binary.LittleEndian.AppendUint32(dst, version)
	return append(dst, byte(envPlain), 0, 0, 0)
}

// parseObjHeader checks the header at the start of b, the content of the object file at path, and returns its
// version. The size is for the caller to check.
func parseObjHeader(path string, b []byte) (uint32, error) {
	if err := checkStart(path, b, objHeaderSize, objMagic, "an object"); err != nil {
		return 0, err
	}
	if r := envelopeReason(envKind(b[12])); r != "" {
		return 0, corruptFile(path, r)
	}
	if !allZero(b[13:16]) {
		return 0, corruptFile(path, "nonzero reserved bytes")
	}
	return binary.LittleEndian.Uint32(b[8:]), nil
}

func appendCkpHeader(dst []byte, h ckpHeader) []byte {
	start := len(dst)
	dst = append(dst, ckpMagic...)
	dst = binary.LittleEndian.AppendUint32(dst, versionOf(h.version))
	dst = binary.LittleEndian.AppendUint32(dst, h.recCRC)
	dst = binary.LittleEndian.AppendUint64(dst, uint64(h.gen))
	dst = binary.LittleEndian.AppendUint64(dst, uint64(h.seq))
	dst = binary.LittleEndian.AppendUint64(dst, uint64(h.seg))
	dst = binary.LittleEndian.AppendUint64(dst, fromInt64(int64(h.off)))
	dst = binary.LittleEndian.AppendUint64(dst, fromInt64(h.bodyLen))
	dst = binary.LittleEndian.AppendUint32(dst, h.bodyCRC)
	return binary.LittleEndian.AppendUint32(dst, crc32.Checksum(dst[start:], castagnoli))
}

// parseCkpHeader checks the header at the start of b, the content of the checkpoint at path.
func parseCkpHeader(path string, b []byte) (ckpHeader, error) {
	if err := checkStart(path, b, ckpHeaderSize, ckpMagic, "a checkpoint"); err != nil {
		return ckpHeader{}, err
	}
	if !checkCRC(b) {
		return ckpHeader{}, corruptFile(path, "bad header CRC")
	}
	h := ckpHeader{
		version: binary.LittleEndian.Uint32(b[8:]),
		recCRC:  binary.LittleEndian.Uint32(b[12:]),
		gen:     genNum(binary.LittleEndian.Uint64(b[16:])),
		seq:     seqNum(binary.LittleEndian.Uint64(b[24:])),
		seg:     segNum(binary.LittleEndian.Uint64(b[32:])),
		bodyCRC: binary.LittleEndian.Uint32(b[56:]),
	}
	off, n := binary.LittleEndian.Uint64(b[40:]), binary.LittleEndian.Uint64(b[48:])
	if h.gen == 0 || h.seq == 0 || h.seg == 0 || off < segHeaderSize || off%8 != 0 || off > math.MaxInt64 ||
		n > math.MaxInt64-ckpHeaderSize {
		return ckpHeader{}, corruptFile(path, "bad header fields")
	}
	h.off, h.bodyLen = segOff(off), int64(n)
	return h, nil
}

// parseCheckpoint checks the checkpoint at path, whose content is b, and returns its header and its body, which
// aliases b.
func parseCheckpoint(path string, b []byte) (ckpHeader, []byte, error) {
	h, err := parseCkpHeader(path, b)
	if err != nil {
		return ckpHeader{}, nil, err
	}
	if want := ckpHeaderSize + h.bodyLen; int64(len(b)) != want {
		return ckpHeader{}, nil, corruptFile(path, fmt.Sprintf("has %d bytes, want %d", len(b), want))
	}
	body := b[ckpHeaderSize:]
	if crc32.Checksum(body, castagnoli) != h.bodyCRC {
		return ckpHeader{}, nil, corruptFile(path, "bad body CRC")
	}
	return h, body, nil
}

func appendBodyStart(dst []byte, typ recType, seq seqNum) []byte {
	return binary.LittleEndian.AppendUint64(append(dst, byte(typ)), uint64(seq))
}

func appendCommit(dst []byte, seq seqNum, ops []op) []byte {
	start := len(dst)
	return appendOps(appendBodyStart(dst, recCommit, seq), start, ops)
}

func appendBase(dst []byte, seq seqNum, part uint64, ops []op) []byte {
	start := len(dst)
	return appendOps(binary.AppendUvarint(appendBodyStart(dst, recBase, seq), part), start, ops)
}

func appendBaseEnd(dst []byte, seq seqNum, e baseEnd) []byte {
	dst = appendBodyStart(dst, recBaseEnd, seq)
	for _, v := range [...]uint64{e.parts, e.keys, e.objects, e.events, e.nextEvent} {
		dst = binary.AppendUvarint(dst, v)
	}
	return dst
}

// appendOps appends ops to a body that starts at dst[start], and sets the valueOff of the ops with a value. It panics
// on an op that decodeOps would refuse.
func appendOps(dst []byte, start int, ops []op) []byte {
	dst = binary.AppendUvarint(dst, uint64(len(ops)))
	for i := range ops {
		o := &ops[i]
		o.valueOff = 0
		dst = append(dst, byte(o.code))
		switch o.code {
		case opPut, opDelete:
			if o.table == 0 || len(o.key) > MaxKey {
				panic(fmt.Sprintf("logdb: op %d with table %d and a key of %d bytes", o.code, o.table, len(o.key)))
			}
			dst = binary.AppendUvarint(dst, uint64(o.table))
			dst = binary.AppendUvarint(dst, uint64(len(o.key)))
			dst = append(dst, o.key...)
			if o.code == opPut {
				dst = appendValue(dst, start, o)
			}
		case opInline:
			dst = appendValue(append(dst, o.hash[:]...), start, o)
		case opFile:
			if o.size < 0 {
				panic(fmt.Sprintf("logdb: file object of %d bytes", o.size))
			}
			dst = binary.AppendUvarint(append(dst, o.hash[:]...), uint64(o.size))
		case opEvent:
			dst = binary.AppendUvarint(binary.AppendUvarint(dst, o.number), uint64(o.seq))
			dst = appendValue(dst, start, o)
		default:
			panic(fmt.Sprintf("logdb: unknown op %d", o.code))
		}
	}
	return dst
}

func appendValue(dst []byte, start int, o *op) []byte {
	dst = binary.AppendUvarint(append(dst, byte(envPlain)), uint64(len(o.value)))
	o.valueOff = len(dst) - start
	return append(dst, o.value...)
}

func (d *decoder) table() uint32 {
	t := d.uvarint()
	id, ok := toUint32(t)
	if d.reason == "" && (!ok || id == 0) {
		d.fail(fmt.Sprintf("invalid table %d", t))
	}
	return id
}

func (d *decoder) key() string {
	n := d.uvarint()
	if d.reason == "" && n > MaxKey {
		d.fail(fmt.Sprintf("key too long: %d bytes (max %d)", n, MaxKey))
	}
	return string(d.bytes(n))
}

// value reads a value and returns it with its offset in the body, which starts base bytes before d.b.
func (d *decoder) value(base int) ([]byte, int) {
	if r := envelopeReason(envKind(d.u8())); r != "" {
		d.fail(r)
	}
	n := d.uvarint()
	off := base + d.i
	return d.bytes(n), off
}

// size reads the size of an object.
func (d *decoder) size() int64 {
	v := d.uvarint()
	size, ok := toInt64(v)
	if d.reason == "" && !ok {
		d.fail(fmt.Sprintf("bad object size %d", v))
	}
	return size
}

func (d *decoder) hash() (h [32]byte) {
	copy(h[:], d.bytes(32))
	return h
}

// decodeOps decodes the ops in p, which is the rest of a record body after its first base bytes, or says why it
// cannot. Keys are copied; values alias p.
func decodeOps(p []byte, base int) ([]op, string) {
	d := &decoder{b: p, short: "truncated op"}
	count := d.uvarint()
	ops := make([]op, 0, min(count, uint64(len(p))/3)) // an op has at least 3 bytes
	for range count {
		if d.reason != "" {
			break
		}
		o := op{code: opCode(d.u8())}
		switch o.code {
		case opPut, opDelete:
			o.table = d.table()
			o.key = d.key()
			if o.code == opPut {
				o.value, o.valueOff = d.value(base)
			}
		case opInline:
			o.hash = d.hash()
			o.value, o.valueOff = d.value(base)
		case opFile:
			o.hash = d.hash()
			o.size = d.size()
		case opEvent:
			o.number = d.uvarint()
			o.seq = seqNum(d.uvarint())
			o.value, o.valueOff = d.value(base)
		default:
			d.fail(fmt.Sprintf("unknown op %d", o.code))
		}
		ops = append(ops, o)
	}
	if d.reason == "" && d.i != len(p) {
		d.fail("trailing bytes")
	}
	if d.reason != "" {
		return nil, d.reason
	}
	return ops, ""
}

// parseBody decodes a record body, which aliases b as decodeOps says, or says why it cannot. The sequence of the
// records and the meaning of their ops are for the caller to check.
func parseBody(b []byte) (record, string) {
	if len(b) < minBody {
		return record{}, "truncated body"
	}
	r := record{typ: recType(b[0]), seq: seqNum(binary.LittleEndian.Uint64(b[1:]))}
	d := &decoder{b: b, i: minBody, short: "truncated body"}
	switch r.typ {
	case recCommit:
	case recBase:
		r.part = d.uvarint()
	case recBaseEnd:
		r.end.parts = d.uvarint()
		r.end.keys = d.uvarint()
		r.end.objects = d.uvarint()
		r.end.events = d.uvarint()
		r.end.nextEvent = d.uvarint()
		if d.reason == "" && d.i != len(b) {
			d.fail("trailing bytes")
		}
		if d.reason != "" {
			return record{}, d.reason
		}
		return r, ""
	default:
		return record{}, fmt.Sprintf("unknown record type %d", r.typ)
	}
	if d.reason != "" {
		return record{}, d.reason
	}
	ops, reason := decodeOps(b[d.i:], d.i)
	if reason != "" {
		return record{}, reason
	}
	r.ops = ops
	return r, ""
}

// decodeCheckpoint returns the state in body, the body of a checkpoint whose header is h, with nodes of own, or says
// why it cannot. The end, the segments and the size of the log are for the caller to set.
func decodeCheckpoint(h ckpHeader, body []byte, own *owner) (*state, ckpWhy) {
	d := &decoder{b: body, short: "truncated body"}
	st := &state{gen: h.gen, seq: h.seq, seg: h.seg, off: h.off, lastCRC: h.recCRC, tables: tableMap{}}
	st.nextEvent = d.uvarint()
	st.events = d.uvarint()
	tables := d.uvarint()
	var prev uint32
	for range tables {
		if d.reason != "" {
			break
		}
		id := d.table()
		if d.reason == "" && id <= prev {
			d.fail(fmt.Sprintf("tables out of order: %d after %d", id, prev))
		}
		m := d.ckpTable(id, own)
		if d.reason == "" {
			st.tables[id], prev = m, id
		}
	}
	st.objects = d.ckpObjects(h, own)
	switch {
	case d.reason == "" && d.i != len(body):
		d.fail("trailing bytes")
	case d.reason == "" && (st.nextEvent == 0 || st.events >= st.nextEvent):
		d.fail(fmt.Sprintf("bad event counts: %d events, next event %d", st.events, st.nextEvent))
	}
	if d.reason != "" {
		return nil, ckpWhy{reason: d.reason, detail: d.detail}
	}
	return st, ckpWhy{}
}

// left returns how many bytes d has not read.
func (d *decoder) left() uint64 {
	return uint64(len(d.b[d.i:]))
}

// failSorted fails with the error of fromSorted, keeping the detail of keys that are out of order.
func (d *decoder) failSorted(err error) {
	var oe *orderError
	if d.reason == "" && errors.As(err, &oe) {
		w := oe.why()
		d.reason, d.detail = w.reason, w.detail
		return
	}
	d.fail(err.Error())
}

// ckpTable reads the keys of the table id in a checkpoint body.
func (d *decoder) ckpTable(id uint32, own *owner) pmap[[]byte] {
	count := d.uvarint()
	if d.reason == "" && count == 0 {
		d.fail(fmt.Sprintf("table %d has no keys", id))
	}
	keys := make([]string, 0, min(count, d.left()/3)) // a key has at least 3 bytes
	vals := make([][]byte, 0, cap(keys))
	for range count {
		if d.reason != "" {
			break
		}
		k := d.key()
		v, _ := d.value(0)
		keys, vals = append(keys, k), append(vals, clone(v))
	}
	if d.reason != "" {
		return pmap[[]byte]{}
	}
	m, err := fromSorted(own, keys, vals)
	if err != nil {
		d.failSorted(err)
	}
	return m
}

// ckpObjects reads the objects of a checkpoint body whose header is h.
func (d *decoder) ckpObjects(h ckpHeader, own *owner) pmap[objLoc] {
	count := d.uvarint()
	keys := make([]string, 0, min(count, d.left()/34)) // an object has at least 34 bytes
	locs := make([]objLoc, 0, cap(keys))
	for range count {
		if d.reason != "" {
			break
		}
		hash := d.hash()
		if k := string(hash[:]); d.reason == "" && len(keys) > 0 && k <= keys[len(keys)-1] {
			d.fail(fmt.Sprintf("object %x out of order", hash[:]))
		}
		loc := objLoc{placement: objPlace(d.u8())}
		switch loc.placement {
		case placeInline:
			seg := d.uvarint()
			off, okOff := toInt64(d.uvarint())
			size, okSize := toInt64(d.uvarint())
			// An object in a record is no larger than a body. Open does not read the record to check it.
			if d.reason == "" && (seg == 0 || seg > uint64(h.seg) || !okOff || off < segHeaderSize+8 || !okSize ||
				size > int64(maxBody()) || size > math.MaxInt64-off) {
				d.fail(fmt.Sprintf("bad location of object %x", hash[:]))
			}
			loc.seg, loc.off, loc.size = segNum(seg), segOff(off), size
		case placeFile:
			loc.size = d.size()
		default:
			d.fail(fmt.Sprintf("unknown placement %d", loc.placement))
		}
		keys, locs = append(keys, string(hash[:])), append(locs, loc)
	}
	if d.reason != "" {
		return pmap[objLoc]{}
	}
	m, err := fromSorted(own, keys, locs)
	if err != nil {
		d.failSorted(err)
	}
	return m
}

// writeCheckpointBody writes 64 zero bytes, which the header goes in, and the body of the checkpoint of st to f, through
// a buffer, and returns the length and the CRC of the body. It calls stop before each write to f.
func writeCheckpointBody(f vfs.File, st *state, stop func() error) (int64, uint32, error) {
	w := &ckpWriter{w: bufio.NewWriterSize(stopWriter{f, stop}, 64<<10)}
	_, _ = w.w.Write(make([]byte, ckpHeaderSize))
	w.uvarint(st.nextEvent)
	w.uvarint(st.events)
	w.uvarint(uint64(len(st.tables)))
	for _, id := range slices.Sorted(maps.Keys(st.tables)) {
		m := st.tables[id]
		w.uvarint(uint64(id))
		w.uvarint(fromInt(m.Len()))
		m.Ascend("", func(k string, v []byte) bool {
			w.uvarint(uint64(len(k)))
			w.str(k)
			w.u8(byte(envPlain))
			w.uvarint(uint64(len(v)))
			w.write(v)
			return true
		})
	}
	w.uvarint(fromInt(st.objects.Len()))
	st.objects.Ascend("", func(k string, loc objLoc) bool {
		w.str(k)
		w.u8(byte(loc.placement))
		if loc.placement == placeInline {
			w.uvarint(uint64(loc.seg))
			w.uvarint(fromInt64(int64(loc.off)))
		}
		w.uvarint(fromInt64(loc.size))
		return true
	})
	if err := w.w.Flush(); err != nil {
		return 0, 0, err
	}
	return w.n, w.crc, nil
}

// ckpWriter writes the body of a checkpoint to w, and keeps its length and its CRC. The first error of w is that of
// its Flush.
type ckpWriter struct {
	w   *bufio.Writer
	n   int64
	crc uint32
	buf []byte
}

func (c *ckpWriter) write(b []byte) {
	c.n += int64(len(b))
	c.crc = crc32.Update(c.crc, castagnoli, b)
	_, _ = c.w.Write(b)
}

func (c *ckpWriter) str(s string) {
	c.buf = append(c.buf[:0], s...)
	c.write(c.buf)
}

func (c *ckpWriter) u8(b byte) {
	c.buf = append(c.buf[:0], b)
	c.write(c.buf)
}

func (c *ckpWriter) uvarint(v uint64) {
	c.buf = binary.AppendUvarint(c.buf[:0], v)
	c.write(c.buf)
}

type goCodec struct{}

func (goCodec) parseSegHeader(path string, b []byte, gen genNum, index segNum) (segHeader, error) {
	return parseSegHeader(path, b, gen, index)
}

func (goCodec) appendSegHeader(dst []byte, h segHeader) []byte { return appendSegHeader(dst, h) }

func (goCodec) parseFrame(b []byte, salt uint64) ([]byte, int, uint32, frameFault) {
	return parseFrame(b, salt)
}

func (goCodec) appendFrame(dst []byte, salt uint64, body []byte) []byte {
	return appendFrame(dst, salt, body)
}

func (goCodec) crcOfFrame(frame []byte) uint32 { return binary.LittleEndian.Uint32(frame[4:]) }

func (goCodec) parseBody(b []byte) (record, string) { return parseBody(b) }

func (goCodec) appendCommit(dst []byte, seq seqNum, ops []op) []byte {
	return appendCommit(dst, seq, ops)
}

func (goCodec) appendBase(dst []byte, seq seqNum, part uint64, ops []op) []byte {
	return appendBase(dst, seq, part, ops)
}

func (goCodec) appendBaseEnd(dst []byte, seq seqNum, e baseEnd) []byte {
	return appendBaseEnd(dst, seq, e)
}

func (goCodec) parseHead(path string, b []byte) (headSlot, bool, error) { return parseHead(path, b) }

func (goCodec) appendHeadSlot(dst []byte, s headSlot) []byte { return appendHeadSlot(dst, s) }

func (goCodec) parseObjHeader(path string, b []byte) (uint32, error) { return parseObjHeader(path, b) }

func (goCodec) appendObjHeader(dst []byte, version uint32) []byte {
	return appendObjHeader(dst, version)
}

func (goCodec) parseCheckpoint(path string, b []byte) (ckpHeader, []byte, error) {
	return parseCheckpoint(path, b)
}

func (goCodec) decodeCheckpoint(h ckpHeader, body []byte, own *owner) (*state, ckpWhy) {
	return decodeCheckpoint(h, body, own)
}

func (goCodec) appendCkpHeader(dst []byte, h ckpHeader) []byte { return appendCkpHeader(dst, h) }

func (goCodec) writeCheckpointBody(f vfs.File, st *state, stop func() error) (int64, uint32, error) {
	return writeCheckpointBody(f, st, stop)
}
