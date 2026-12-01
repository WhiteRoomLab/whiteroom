package logdb

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"math"
)

// The files of the engine start with these magics, followed by the format version.
const (
	segMagic  = "whrm-log"
	ckpMagic  = "whrm-ckp"
	headMagic = "whrm-hed"
	objMagic  = "whrm-obj"

	formatVersion = 1

	segHeaderSize = 64
	headSlotSize  = 64
	headSize      = 2 * headSlotSize
	objHeaderSize = 16
	ckpHeaderSize = 64
)

// MaxKey is the largest key, in bytes.
const MaxKey = 4096

// maxBody bounds the body of a record. It is a var so that tests can lower it.
var maxBody = 1 << 28

// maxCommit returns the bound of the body of a commit record, and so of a transaction. A compaction writes each op
// again in a base record, whose body also has the number of its part.
func maxCommit() int {
	return maxBody - binary.MaxVarintLen64
}

// minBody is the length of a body without payload: its type and sequence number.
const minBody = 9

// recType is the type of a record.
type recType byte

const (
	recCommit  recType = 1
	recBase    recType = 2
	recBaseEnd recType = 3
)

// opCode is the code of an op.
type opCode byte

const (
	opPut    opCode = 1
	opDelete opCode = 2
	opInline opCode = 3 // an object in the record
	opFile   opCode = 4 // an object in a file of objects/
	opEvent  opCode = 5
)

// envKind is the envelope of a value.
type envKind byte

const (
	envPlain  envKind = 0
	envSealed envKind = 1
)

// objPlace is the placement of an object in a checkpoint.
type objPlace byte

const (
	placeInline objPlace = 1
	placeFile   objPlace = 2
)

// genNum is the number of a generation, segNum the index of a segment in its generation, seqNum the sequence number of
// a record, and segOff an offset in a segment. They are distinct types, so that one is not taken for another.
type (
	genNum uint64
	segNum uint64
	seqNum uint64
	segOff int64
)

var castagnoli = crc32.MakeTable(crc32.Castagnoli)

func corruptFile(path, reason string) error {
	return &CorruptError{Path: path, Offset: -1, Reason: reason}
}

func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

// formatOverride is 0, or the version that a test has made this program's own; forbidigo keeps it to tests.
var formatOverride uint32

// SetFormatVersion makes v the version of this program, which writes it and reads it and the one before, until restore
// is called. It is for the tests of other packages, which forbidigo keeps it to: they must not run in parallel with a
// test that opens a store, and must call restore after every store that they have opened is closed.
//
//nolint:forbidigo // the one place that writes formatOverride: tests call it
func SetFormatVersion(v uint32) (restore func()) {
	old := formatOverride
	formatOverride = v
	return func() { formatOverride = old }
}

// currentVersion is the version that this program writes, and reads with the one before it.
func currentVersion() uint32 {
	if v := formatOverride; v != 0 { //nolint:forbidigo // the one place that reads it: tests set it
		return v
	}
	return formatVersion
}

// oldestVersion is the oldest version that this program reads.
func oldestVersion() uint32 {
	return max(1, currentVersion()-1)
}

// versionOf returns v, or the version of this program if v is 0, which a header made without one has.
func versionOf(v uint32) uint32 {
	if v == 0 {
		return currentVersion()
	}
	return v
}

// unreadable refuses b if it starts with magic and a version, other than 0, that this program does not read, whatever
// follows: another version may change everything after its version, the size too.
func unreadable(path string, b []byte, magic string) error {
	if len(b) >= 12 && string(b[:8]) == magic {
		if v := binary.LittleEndian.Uint32(b[8:]); v != 0 && (v > currentVersion() || v < oldestVersion()) {
			return &VersionError{Path: path, Version: v, Known: currentVersion()}
		}
	}
	return nil
}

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

// segHeader is the header of a segment: the segment index of generation gen, whose first record has the sequence
// number firstSeq. salt is in the CRC of every record of the segment.
type segHeader struct {
	version  uint32
	gen      genNum
	index    segNum
	firstSeq seqNum
	salt     uint64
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

// frameLen is the length of the frame of a body of n bytes: 8 bytes of length and CRC, the body, and zeros to a
// multiple of 8.
func frameLen(n int) int {
	return 8 + (n+7)&^7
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
	if len(body) < minBody || len(body) > maxBody || !ok {
		panic(fmt.Sprintf("logdb: a record body of %d bytes", len(body)))
	}
	start := len(dst)
	dst = binary.LittleEndian.AppendUint32(dst, l)
	dst = binary.LittleEndian.AppendUint32(dst, frameCRC(salt, dst[start:], body))
	dst = append(dst, body...)
	return append(dst, make([]byte, frameLen(len(body))-8-len(body))...)
}

// parseFrame reads the frame at the start of b in a segment with salt, and returns its body, which aliases b, and its
// length, or why b does not start with a frame: "truncated record", "bad record length %d" or "bad record CRC", which
// is also what a crash can leave, or "nonzero padding" after a valid CRC. n is set whenever the length field is
// valid, also with a reason, so that a caller that has read the start of a frame knows how much to read.
func parseFrame(b []byte, salt uint64) (body []byte, n int, reason string) {
	if len(b) < 8 {
		return nil, 0, "truncated record"
	}
	l := binary.LittleEndian.Uint32(b)
	if l < minBody || int64(l) > int64(maxBody) {
		return nil, 0, fmt.Sprintf("bad record length %d", l)
	}
	n = frameLen(int(l))
	if len(b) < n {
		return nil, n, "truncated record"
	}
	body = b[8 : 8+l]
	if binary.LittleEndian.Uint32(b[4:]) != frameCRC(salt, b[:4], body) {
		return nil, n, "bad record CRC"
	}
	if !allZero(b[8+l : n]) {
		return nil, n, "nonzero padding"
	}
	return body, n, ""
}

// headSlot is a slot of the file head: the durable end of the log after the head update numbered counter, in the
// slot counter%2. crc is the CRC (the frame's) of the record that ends at end, or 0 if there is none.
type headSlot struct {
	version uint32
	counter uint64
	gen     genNum
	seg     segNum
	end     segOff
	seq     seqNum
	crc     uint32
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

// ckpHeader is the header of a checkpoint: the state after the record seq of generation gen, whose frame is at off in
// the segment seg and has the CRC recCRC, in a body of bodyLen bytes with the CRC bodyCRC.
type ckpHeader struct {
	version uint32
	gen     genNum
	seq     seqNum
	seg     segNum
	off     segOff
	recCRC  uint32
	bodyLen int64
	bodyCRC uint32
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
