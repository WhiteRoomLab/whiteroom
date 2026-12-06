package logdb

import (
	"context"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/vfs"
)

// impl is what a DB runs where the code of the Go engine and the core overlap (3.6): the write paths, the decision of
// what a store holds, what a repair reads of a damaged one, and the encoding and decoding of the files. goImpl is the
// Go engine; a build with the tag whiteroom_core also has coreImpl and makes it the default.
type impl struct {
	codec
	name           string
	newDriver      func(*DB) writeDriver
	decide         func(fsys vfs.FS, lim *headSlot, read readFunc) (*recovery, error)
	readCheckpoint func(fsys vfs.FS) (*checkpoint, string, error)
	scanGeneration func(ctx context.Context, fsys vfs.FS, g generation, ck *checkpoint) (*genResult, error)
}

// Engine returns the name of the engine that a DB opened in this build runs: "core" in a build with the tag whiteroom_core
// for linux with cgo, "go" otherwise.
func Engine() string { return defaultImpl().name }

var goImpl = &impl{
	codec: goCodec{}, name: "go", newDriver: func(db *DB) writeDriver { return goDriver{db} }, decide: decide,
	readCheckpoint: readCheckpoint, scanGeneration: scanGeneration,
}

// codec encodes and decodes the shapes of the files (3.6): the headers, the frames, the bodies of the records and of the
// checkpoints, and the slots of head. goCodec is the Go engine's; coreCodec reads and writes the same bytes, with the
// same errors, through the core. Paths are for the errors.
type codec interface {
	parseSegHeader(path string, b []byte, gen genNum, index segNum) (segHeader, error)
	appendSegHeader(dst []byte, h segHeader) []byte
	parseFrame(b []byte, salt uint64) (body []byte, n int, reason string)
	appendFrame(dst []byte, salt uint64, body []byte) []byte
	parseBody(b []byte) (record, string)
	appendCommit(dst []byte, seq seqNum, ops []op) []byte
	appendBase(dst []byte, seq seqNum, part uint64, ops []op) []byte
	appendBaseEnd(dst []byte, seq seqNum, e baseEnd) []byte
	parseHead(path string, b []byte) (headSlot, bool, error)
	appendHeadSlot(dst []byte, s headSlot) []byte
	parseObjHeader(path string, b []byte) (uint32, error)
	appendObjHeader(dst []byte, version uint32) []byte
	parseCheckpoint(path string, b []byte) (ckpHeader, []byte, error)
	appendCkpHeader(dst []byte, h ckpHeader) []byte
	writeCheckpointBody(f vfs.File, st *state, stop func() error) (int64, uint32, error)
}

type goCodec struct{}

func (goCodec) parseSegHeader(path string, b []byte, gen genNum, index segNum) (segHeader, error) {
	return parseSegHeader(path, b, gen, index)
}

func (goCodec) appendSegHeader(dst []byte, h segHeader) []byte { return appendSegHeader(dst, h) }

func (goCodec) parseFrame(b []byte, salt uint64) ([]byte, int, string) { return parseFrame(b, salt) }

func (goCodec) appendFrame(dst []byte, salt uint64, body []byte) []byte {
	return appendFrame(dst, salt, body)
}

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

func (goCodec) appendCkpHeader(dst []byte, h ckpHeader) []byte { return appendCkpHeader(dst, h) }

func (goCodec) writeCheckpointBody(f vfs.File, st *state, stop func() error) (int64, uint32, error) {
	return writeCheckpointBody(f, st, stop)
}
