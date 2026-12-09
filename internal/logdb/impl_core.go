//go:build linux && cgo && whiteroom_core

package logdb

var coreImpl = &impl{
	codec: coreCodec{}, name: "core", newDriver: func(db *DB) writeDriver { return &coreDriver{db: db} }, decide: coreDecide,
	checkpointFit: coreCheckpointFit, newScanner: func(sc *logScan) segmentScanner { return newCoreScanner(sc, nil) },
}

func defaultImpl() *impl { return coreImpl }
