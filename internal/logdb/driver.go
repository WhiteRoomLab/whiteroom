package logdb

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
}

// goDriver is the write driver of the engine: it calls the code that the engine has always run. goImpl makes it, and the
// driver of the core builds on it.
type goDriver struct {
	db *DB
}

func (g goDriver) commit(tx *Tx) error {
	return g.db.commit(tx)
}

func (g goDriver) checkpoint(st *state) error {
	return g.db.writeCheckpointFile(st)
}

func (g goDriver) open(r *recovery) error {
	db := g.db
	if err := r.apply(db.fsys); err != nil {
		return err
	}
	db.cur.Store(r.st)
	db.writeHead()
	return nil
}

func (g goDriver) closeHead(st *state) error {
	db := g.db
	if err := db.head.write(st); err != nil {
		return err
	}
	return db.head.f.Sync()
}

// writer returns the write driver of db: the Go one for a DB that open did not build.
func (db *DB) writer() writeDriver {
	if db.drv != nil {
		return db.drv
	}
	return goDriver{db}
}
