package logdb

var goImpl = &impl{
	codec: goCodec{}, name: "go", newDriver: func(db *DB) writeDriver { return goDriver{db} }, decide: decide,
	checkpointFit: checkpointFit, newScanner: func(sc *logScan) segmentScanner { return goScanner{sc} },
}
