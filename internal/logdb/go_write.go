package logdb

import "context"

// goDriver is the write driver of the engine: it calls the code that the engine has always run. goImpl makes it.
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

func (g goDriver) compact(ctx context.Context, old *state, r Rewrite, files bool) error {
	db := g.db
	if _, err := db.removeOthers(old.gen); err != nil {
		return err
	}
	c := newGoCompaction(db, old, r)
	c.files = files
	if err := c.commit(ctx); err != nil {
		return err
	}
	return c.finish()
}

func (g goDriver) replaceEmpty() error {
	return g.db.replaceSegment()
}
