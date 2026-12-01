package logdb

import (
	"context"
	"errors"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/vfs"
)

// Maintenance is the store while Maintain runs, which no other process has open.
type Maintenance struct {
	db *DB
}

// Maintain waits, until ctx ends, for the other processes that have the store in fsys open to close it, and keeps
// those that open it from then on out: Open and OpenReader fail at once while it runs. Then it opens the store as its
// writer, with o, calls f, and closes it; f must not use the Maintenance after it returns.
func Maintain(ctx context.Context, fsys vfs.FS, o Options, f func(*Maintenance) error) error {
	if err := o.fill(); err != nil {
		return err
	}
	if err := checkLayout(fsys); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	unlock, err := acquireMaintenance(ctx, fsys)
	if err != nil {
		return err
	}
	db, err := open(fsys, o, unlock)
	if err != nil {
		return err
	}
	closed := false
	defer func() {
		if !closed {
			_ = db.Close() // f has panicked
		}
	}()
	err = f(&Maintenance{db: db})
	closed = true
	if cerr := db.Close(); cerr != nil {
		return errors.Join(err, cerr)
	}
	return err
}

// View is the View of the store.
func (m *Maintenance) View(ctx context.Context, f func(*Tx) error) error {
	return m.db.View(ctx, f)
}

// Events is DB.Events of the store: the events that Views see now, in order.
func (m *Maintenance) Events(ctx context.Context, fn func(Event) bool) error {
	return m.db.Events(ctx, fn)
}

// Update is DB.Update of the store: it takes the turn that Compact and CollectGarbage take, waiting for it until ctx ends,
// and fails as DB.Update does after a failed sync. The commit is durable when it returns, and the store has it in what a
// later Compact keeps.
func (m *Maintenance) Update(ctx context.Context, f func(*Tx) error) error {
	return m.db.Update(ctx, f)
}

// Compact writes the state, as r changes it, as the base of a new generation, goes on in it, and removes the old one.
// If the first segment of the old generation is of the previous version, as it is in the first compaction after an
// upgrade, it first writes again each file of an object that is of the previous version, as this program's version, and
// syncs the directories of every file of an object that it has looked at, so that every file of the store is of this
// version, and durable, once Compact and Close have returned; a generation whose first segment is of the version V has
// no object file older than V. A file that it cannot write again (it is missing, or cannot be read, or is damaged, or is
// of a version that is not read, or its data does not have its hash) fails Compact before the new generation is made,
// leaving the old generation, whose first segment is of the previous version still, and the store usable; a repair
// drops what is damaged. It touches no file of an object if that segment is of this version. A store that has no commit
// is migrated too: if its generation has no base, as the store of whiteroom-db init, Compact replaces its only, empty
// segment if that is of the previous version; if it has one, as a repair writes it, Compact writes it again as a new
// generation. A crash leaves the old generation or the new one, never a mix. It waits for a CollectGarbage that runs
// until ctx ends. An error before the new generation is complete leaves the store in the old one, and usable unless a
// sync has failed.
func (m *Maintenance) Compact(ctx context.Context, r Rewrite) error {
	db := m.db
	if err := db.turn(ctx); err != nil {
		return err
	}
	defer func() { <-db.sem }()
	return db.compact(ctx, r)
}

// turn takes sem for a maintenance operation, waiting for the one that runs until ctx ends.
func (db *DB) turn(ctx context.Context) error {
	if db.closed.Load() {
		return errClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case db.sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
