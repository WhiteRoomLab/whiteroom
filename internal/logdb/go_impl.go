package logdb

var goImpl = &impl{
	codec: goCodec{}, name: "go", newDriver: func(db *DB) writeDriver { return goDriver{db} }, decide: decide,
	scanGeneration: scanGeneration,
}
