package logdb

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/vfs"
)

// The locks are taken in the order lock/entry, lock/readers, lock (the directory: the mark of a writer that waits for
// lock/writer), lock/writer, everywhere.

// waitMark is held exclusive by a writer that waits for lock/writer; readers then leave lock/writer alone.
const waitMark = "lock"

// lockPoll locks name in mode, and while another holds it, tries again after 10 ms, then less often up to every
// maxDelay, until ctx ends.
func lockPoll(ctx context.Context, fsys vfs.FS, name string, mode vfs.LockMode, maxDelay time.Duration) (func() error, error) {
	delay := min(10*time.Millisecond, maxDelay)
	for {
		unlock, err := fsys.Lock(name, mode)
		if !errors.Is(err, vfs.ErrLocked) {
			return unlock, err
		}
		t := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil, ctx.Err()
		case <-t.C:
		}
		delay = min(2*delay, maxDelay)
	}
}

// pollWriter locks lock/writer exclusive as lockPoll does, holding waitMark meanwhile, which it takes at the first try
// that can. The mark is not waited for: a writer that finds it held, or a reader that probes it, is tried again.
func pollWriter(ctx context.Context, fsys vfs.FS) (func() error, error) {
	var mark func() error
	defer func() {
		if mark != nil {
			_ = mark()
		}
	}()
	for {
		if mark == nil {
			m, err := fsys.Lock(waitMark, vfs.Exclusive)
			switch {
			case err == nil:
				mark = m
			case !errors.Is(err, vfs.ErrLocked):
				return nil, err
			}
		}
		unlock, err := fsys.Lock("lock/writer", vfs.Exclusive)
		if !errors.Is(err, vfs.ErrLocked) {
			return unlock, err
		}
		t := time.NewTimer(10 * time.Millisecond)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil, ctx.Err()
		case <-t.C:
		}
	}
}

// probeWriter takes lock/writer shared, for a reader that reads to the end of the log. It fails with ErrLocked while a
// writer runs or waits for lock/writer.
func probeWriter(fsys vfs.FS) (func() error, error) {
	mark, err := fsys.Lock(waitMark, vfs.Shared)
	if err != nil {
		return nil, err
	}
	if err := mark(); err != nil {
		return nil, err
	}
	return fsys.Lock("lock/writer", vfs.Shared)
}

// acquireWriter takes the locks of the writer: lock/entry shared while it takes the others, lock/readers shared, and
// lock/writer exclusive, which it waits for up to wait. It returns the function that releases them.
func acquireWriter(fsys vfs.FS, wait time.Duration) (func() error, error) {
	dir := fsys.Name()
	entry, err := fsys.Lock("lock/entry", vfs.Shared)
	if err != nil {
		return nil, lockErr(dir, err)
	}
	defer func() { _ = entry() }()
	readers, err := fsys.Lock("lock/readers", vfs.Shared)
	if err != nil {
		return nil, lockErr(dir, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	writer, err := pollWriter(ctx, fsys)
	if err != nil {
		_ = readers()
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, fmt.Errorf("%s: another process holds the writer lock", dir)
		}
		return nil, err
	}
	return func() error { return errors.Join(writer(), readers()) }, nil
}

// acquireReader takes the locks of a reader: lock/entry shared while it takes lock/readers shared. It never waits. It
// returns the function that releases lock/readers.
func acquireReader(fsys vfs.FS) (func() error, error) {
	dir := fsys.Name()
	entry, err := fsys.Lock("lock/entry", vfs.Shared)
	if err != nil {
		return nil, lockErr(dir, err)
	}
	defer func() { _ = entry() }()
	readers, err := fsys.Lock("lock/readers", vfs.Shared)
	if err != nil {
		return nil, lockErr(dir, err)
	}
	return readers, nil
}

// acquireMaintenance takes every lock exclusively, in turn, each once the processes that hold it have released it,
// until ctx ends. Holding lock/entry, it keeps new openers away while it waits for the others. It returns the function
// that releases them in the reverse order.
func acquireMaintenance(ctx context.Context, fsys vfs.FS) (func() error, error) {
	var held []func() error
	release := func() error {
		var errs []error
		for _, unlock := range slices.Backward(held) {
			errs = append(errs, unlock())
		}
		return errors.Join(errs...)
	}
	for _, name := range []string{"lock/entry", "lock/readers", "lock/writer"} {
		unlock, err := lockPoll(ctx, fsys, name, vfs.Exclusive, 100*time.Millisecond)
		if err != nil {
			_ = release()
			return nil, err
		}
		held = append(held, unlock)
	}
	return release, nil
}

// lockErr is the error of a shared lock that an opener does not wait for: only maintenance holds it exclusively.
func lockErr(dir string, err error) error {
	if errors.Is(err, vfs.ErrLocked) {
		return fmt.Errorf("%s: maintenance is running", dir)
	}
	return err
}
