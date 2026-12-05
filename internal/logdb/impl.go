package logdb

// impl is what a DB runs where the code of the Go engine and the core overlap (3.6): the write paths, so far. goImpl
// is the Go engine; a build with the tag whiteroom_core also has coreImpl and makes it the default.
type impl struct {
	name      string
	newDriver func(*DB) writeDriver
}

var goImpl = &impl{name: "go", newDriver: func(db *DB) writeDriver { return goDriver{db} }}
