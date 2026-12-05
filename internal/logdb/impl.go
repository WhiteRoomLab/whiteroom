package logdb

import "github.com/WhiteRoomLab/whiteroom/internal/logdb/vfs"

// impl is what a DB runs where the code of the Go engine and the core overlap (3.6): the write paths and the decision
// of what a store holds. goImpl is the Go engine; a build with the tag whiteroom_core also has coreImpl and makes it the
// default.
type impl struct {
	name           string
	newDriver      func(*DB) writeDriver
	decide         func(fsys vfs.FS, lim *headSlot, read readFunc) (*recovery, error)
	readCheckpoint func(fsys vfs.FS) (*checkpoint, string, error)
}

var goImpl = &impl{
	name: "go", newDriver: func(db *DB) writeDriver { return goDriver{db} }, decide: decide, readCheckpoint: readCheckpoint,
}
