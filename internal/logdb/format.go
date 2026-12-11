package logdb

import (
	"encoding/binary"
	"fmt"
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

// segHeader is the header of a segment: the segment index of generation gen, whose first record has the sequence
// number firstSeq. salt is in the CRC of every record of the segment.
type segHeader struct {
	version  uint32
	gen      genNum
	index    segNum
	firstSeq seqNum
	salt     uint64
}

// frameLen is the length of the frame of a body of n bytes: 8 bytes of length and CRC, the body, and zeros to a
// multiple of 8.
func frameLen(n int) int {
	return 8 + (n+7)&^7
}

// frameKind says why parseFrame does not accept the bytes at the start of a frame.
type frameKind uint8

const (
	frameValid frameKind = iota
	frameTruncated
	frameBadLength
	frameBadCRC
	framePadding
)

// frameFault is the failure of parseFrame: its kind, and for frameBadLength the length field.
type frameFault struct {
	kind   frameKind
	length uint32
}

func (f frameFault) reason() string {
	switch f.kind {
	case frameTruncated:
		return "truncated record"
	case frameBadLength:
		return fmt.Sprintf("bad record length %d", f.length)
	case frameBadCRC:
		return "bad record CRC"
	case framePadding:
		return "nonzero padding"
	case frameValid:
	}
	return ""
}

// mayBeTorn reports whether a crash while the frame was written can leave f. The others come after the CRC of the
// frame has verified: the record was written completely, and cutting it could lose a commit.
func (f frameFault) mayBeTorn() bool {
	return f.kind == frameTruncated || f.kind == frameBadLength || f.kind == frameBadCRC
}

// crcVerified reports whether the CRC of the frame verified: the frame is valid, or only its padding is damaged.
func (f frameFault) crcVerified() bool {
	return f.kind == frameValid || f.kind == framePadding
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
