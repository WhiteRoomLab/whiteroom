// Package dbmaint maintains the data directory of the DB daemon (concept section 3.6): whiteroom-db compact, gc,
// accept-break, check and repair.
// It opens the engine of a directory that no daemon or other process has open, and shares the rule of the stop mark
// with internal/dbserver through dbserver.DirGuard.
package dbmaint

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/WhiteRoomLab/whiteroom/internal/dbserver"
	"github.com/WhiteRoomLab/whiteroom/internal/fspath"
	"github.com/WhiteRoomLab/whiteroom/internal/logdb"
	"github.com/WhiteRoomLab/whiteroom/internal/vfs"
)

// ErrInUse is wrapped by the error of Maintain for a data directory that a process has open.
var ErrInUse = errors.New("the data directory is in use")

// lockWait is how long Maintain waits for the processes that have the data directory open to close it.
const lockWait = 2 * time.Second

// Maintain calls f with the engine of the data directory dir, which no daemon or other process has open: it is
// logdb.Maintain, with the checks of dbserver.OpenDir, and with the rule of dbserver.Open for the table schema. It waits
// for the other processes for up to two seconds, and then fails with an error that wraps ErrInUse and changes nothing. f
// runs without that limit, and has to use the context of its caller for the maintenance that it asks for.
//
// It keeps the rule of dbserver.Open for the mark of a failed sync (dbserver.DirGuard): it refuses a directory whose
// mark is of the boot of the machine (dbserver.ErrNotRestarted), and one that this process cannot write in, before the
// engine changes a file, and removes the mark of an earlier boot. If the maintenance fails with an error that wraps logdb.ErrFailed, it leaves the
// mark: one that f returns, before the engine lets go of its locks, so that no daemon opens the directory between the
// failure and the mark.
func Maintain(ctx context.Context, dir string, o dbserver.Options, f func(*logdb.Maintenance) error) error {
	root, opened, err := vfs.OpenDir(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	return maintain(ctx, root, dir, opened, o, f)
}

// maintain is Maintain on the data directory root, which stays the caller's; dir is its name in errors, and osDir is the
// directory on the OS (empty: another file system).
func maintain(ctx context.Context, root vfs.FS, dir, osDir string, o dbserver.Options, f func(*logdb.Maintenance) error) error {
	o.Log.Accept = dbserver.AcceptSchema(fspath.Join(dir, "logdb"))
	return maintainWith(ctx, root, dir, osDir, o, false, func(ctx context.Context, fsys vfs.FS, entered func(), g func(*logdb.Maintenance) error) error {
		return logdb.Maintain(ctx, fsys, o.Log, func(m *logdb.Maintenance) error {
			entered()
			return g(m)
		})
	}, f)
}

// maintainWith is what the maintenances of the engine have in common: the checks of the data directory and of the mark of a
// failed sync, the wait of two seconds for the other processes, and the mark that a failure with the sentence of the engine
// leaves. open runs the maintenance of the engine in fsys, and calls entered once it holds the locks; f runs inside it.
//
// With readOnly it only looks: the engine's file system refuses every write, no mark is removed or left, and the directory
// need not be writable.
func maintainWith[E any](ctx context.Context, root vfs.FS, dir, osDir string, o dbserver.Options, readOnly bool,
	open func(ctx context.Context, fsys vfs.FS, entered func(), f func(E) error) error, f func(E) error) error {
	g, err := dbserver.GuardDir(root, dir, osDir, o, readOnly)
	if err != nil {
		return err
	}
	if !readOnly && o.Hook != nil {
		_ = o.Hook("maintain:checked")
	}
	engineFS, err := g.EngineFS()
	if err != nil {
		return err
	}
	defer func() { _ = engineFS.Close() }()

	waitCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	timer := time.AfterFunc(lockWait, cancel)
	defer timer.Stop()
	entered, marked := false, false
	var refused error
	err = open(waitCtx, engineFS, func() {
		entered = true
		timer.Stop()
	}, func(e E) error {
		if err := g.Recheck(o.Logf); err != nil {
			refused = err
			return err
		}
		err := f(e)
		if errors.Is(err, logdb.ErrFailed) && !readOnly {
			// Before the engine lets go of its locks: no daemon may open the directory between the failure and the mark.
			marked = true
			err = g.Leave(err)
			if o.Hook != nil {
				_ = o.Hook("maintain:marked")
			}
		}
		return err
	})
	switch {
	case refused != nil:
		return refused
	case err != nil && !entered && ctx.Err() == nil && errors.Is(err, context.Canceled):
		return fmt.Errorf("%s: %w", dir, ErrInUse)
	case err != nil && !marked && !readOnly && errors.Is(err, logdb.ErrFailed):
		// The open of the engine failed, which has let go of its locks.
		return g.Leave(err)
	}
	return err
}

// CollectGarbage is Maintain on the data directory dir with the garbage collection of the engine.
func CollectGarbage(ctx context.Context, dir string, o dbserver.Options) (res logdb.GCResult, err error) {
	err = Maintain(ctx, dir, o, func(m *logdb.Maintenance) (err error) {
		res, err = m.CollectGarbage(ctx)
		return err
	})
	return res, err
}
