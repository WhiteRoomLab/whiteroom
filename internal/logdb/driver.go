package logdb

import "context"

// writeDriver runs the write paths of a DB. The Go driver runs the code of the engine; the core's runs the instructions
// of the core. The impl of the DB makes it: the default of the build, or what the tests set in the unexported field impl
// of Options.
type writeDriver interface {
	// commit makes the transaction tx, which has ops, durable and publishes it (DB.commit).
	commit(tx *Tx) error
	// checkpoint writes the checkpoint of st, which the caller has found newer than the last one, holding ckptMu.
	checkpoint(st *state) error
	// open makes durable what Open goes on from, once recovery r is decided, and publishes its state and its head.
	open(r *recovery) error
	// closeHead writes the head of st and syncs it, when Close finds the store not failed.
	closeHead(st *state) error
	// compact writes old, as r changes it, as a new generation, goes on in it and removes the old one (DB.compact, once it
	// has found there is one to make). files says whether to write again the files of the objects of the previous version.
	compact(ctx context.Context, old *state, r Rewrite, files bool) error
	// replaceEmpty replaces the last segment, which is of the previous version and has no record, by one of this version.
	replaceEmpty() error
}

// writer returns the write driver of db: the Go one for a DB that open did not build.
func (db *DB) writer() writeDriver {
	if db.drv != nil {
		return db.drv
	}
	return goDriver{db}
}
