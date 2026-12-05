package logdb

import (
	"context"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/vfs"
)

// impl is what a DB runs where the code of the Go engine and the core overlap (3.6): the write paths, the decision of
// what a store holds, and what a repair reads of a damaged one. goImpl is the Go engine; a build with the tag
// whiteroom_core also has coreImpl and makes it the default.
type impl struct {
	name           string
	newDriver      func(*DB) writeDriver
	decide         func(fsys vfs.FS, lim *headSlot, read readFunc) (*recovery, error)
	readCheckpoint func(fsys vfs.FS) (*checkpoint, string, error)
	scanGeneration func(ctx context.Context, fsys vfs.FS, g generation, ck *checkpoint) (*genResult, error)
}

var goImpl = &impl{
	name: "go", newDriver: func(db *DB) writeDriver { return goDriver{db} }, decide: decide, readCheckpoint: readCheckpoint,
	scanGeneration: scanGeneration,
}
