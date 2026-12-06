// Package logdb is the storage engine of the Content Store (internal/store; concept section 3.5). One append-only log
// of commit records is the source of truth; objects are content-addressed; the tables are persistent maps in memory,
// rebuilt from the log and from checkpoints. It uses the standard library only.
//
// Where the engine overlaps the Ada/SPARK core (3.6) it runs one of two implementations (impl.go): the Go one, and the
// core one, which a build with the tag whiteroom_core (linux, cgo) makes the default. The Go implementation is the engine
// of the builds without the tag or without cgo, and the reference that the tests compare the core with; the production
// code reaches it only through the impl (TestOverlapOnlyThroughImpl).
package logdb
