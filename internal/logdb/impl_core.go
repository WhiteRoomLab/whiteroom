//go:build linux && cgo && whiteroom_core

package logdb

var coreImpl = &impl{
	codec: coreCodec{}, name: "core", newDriver: func(db *DB) writeDriver { return &coreDriver{db: db} }, decide: coreDecide,
	scanGeneration: coreScanGeneration,
}

func defaultImpl() *impl { return coreImpl }
