//go:build linux && cgo && whiteroom_core

package logdb

var coreImpl = &impl{
	codec: coreCodec{}, name: "core", newDriver: func(db *DB) writeDriver { return &coreDriver{goDriver: goDriver{db}} }, decide: coreDecide,
	readCheckpoint: coreReadCheckpoint, scanGeneration: coreScanGeneration,
}

func defaultImpl() *impl { return coreImpl }
