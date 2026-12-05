//go:build linux && cgo && whiteroom_core

package logdb

var coreImpl = &impl{
	name: "core", newDriver: func(db *DB) writeDriver { return &coreDriver{goDriver: goDriver{db}} }, decide: coreDecide,
	readCheckpoint: coreReadCheckpoint,
}

func defaultImpl() *impl { return coreImpl }
