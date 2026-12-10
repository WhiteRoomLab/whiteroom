package dbserver

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sync/atomic"
	"time"

	"github.com/WhiteRoomLab/whiteroom/internal/dbwire"
	"github.com/WhiteRoomLab/whiteroom/internal/fspath"
	"github.com/WhiteRoomLab/whiteroom/internal/vfs"
)

// makeDirs makes the directories of CreateDir; a variable for the tests, which look at the call.
var makeDirs = fspath.MakeDirs

// CreateDir makes a data directory at dir, which must be missing or an empty directory: it makes the parents that are
// missing, and syncs the names that it has made (fspath.MakeDirs), and then what Create makes in it. If it fails after
// making something in dir, CreateDir needs dir emptied before it can try again.
func CreateDir(dir string, o Options) error {
	if err := makeDirs(dir); err != nil {
		return err
	}
	if entries, err := os.ReadDir(dir); err != nil {
		return err
	} else if len(entries) > 0 {
		return vfs.NotEmptyError(dir)
	}
	root, _, err := vfs.OpenDir(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	return Create(root, dir, o)
}

// OpenDir opens the data directory dir as the writer of its engine (Open), by the path that the kernel resolves. Unless
// o.FreeSpace is given, the free space is that of the file system of dir (not checked on a system other than Linux), and
// unless o.DataDir is, the identity of dir is its own (unknown on a system other than Linux). It refuses a dir that this
// process cannot write in (not checked on a system other than Linux), since it could not leave the mark of a failed sync.
func OpenDir(dir string, o ServerOptions) (*Server, error) {
	root, resolved, err := vfs.OpenDir(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	o.osDir = resolved
	if o.FreeSpace == nil && spaceChecked {
		o.FreeSpace = func() (Space, error) { return freeSpace(resolved) }
	}
	if o.DataDir == (dbwire.DirID{}) {
		dev, ino, ok, err := fspath.FileID(resolved)
		if err != nil {
			return nil, err
		}
		if ok {
			o.DataDir = dbwire.DirID{Dev: dev, Ino: ino}
		}
	}
	return Open(root, dir, o)
}

// dataDir is a data directory that has passed the checks that come before the engine opens, and what an opener does about
// the mark of a failed sync (stopmark.go; concept section 3.6) before and after the engine has opened. readOnly writes
// nothing and does not look whether the directory is writable. Its root is the caller's, and is used while it opens.
type dataDir struct {
	root     vfs.FS
	name     string
	boot     string
	now      func() time.Time
	readOnly bool
	frozen   *atomic.Bool
}

// checkDataDir checks logdb/ and files/ and the mark of a failed sync (one of an earlier boot is dropped here), and, unless
// readOnly, that this process can write in the directory.
func checkDataDir(root vfs.FS, name string, o Options, readOnly bool) (*dataDir, error) {
	boot, err := bootOf(o)
	if err != nil {
		return nil, err
	}
	for _, dir := range []string{"logdb", "files"} {
		if err := checkDir(root, name, dir); err != nil {
			return nil, err
		}
	}
	if _, err := checkStopMark(root, name, boot); err != nil {
		return nil, err
	}
	if !readOnly {
		if err := checkWritable(name, o.osDir); err != nil {
			return nil, err
		}
	}
	now := o.Now
	if now == nil {
		now = time.Now
	}
	frozen := new(atomic.Bool)
	frozen.Store(readOnly)
	return &dataDir{root: root, name: name, boot: boot, now: now, readOnly: readOnly, frozen: frozen}, nil
}

func checkDir(root vfs.FS, name, dir string) error {
	p := fspath.Join(name, dir)
	info, err := root.Lstat(dir)
	var pe *fs.PathError
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("%s: missing directory", p)
	case errors.As(err, &pe):
		return fmt.Errorf("%s: cannot read: %w", p, pe.Err)
	case err != nil:
		return err
	case info.Mode()&fs.ModeSymlink != 0:
		return fmt.Errorf("%s: symbolic links are not allowed", p)
	case !info.IsDir():
		return fmt.Errorf("%s: must be a directory", p)
	}
	return nil
}

// engineFS returns logdb/ as the file system that the engine runs on, which the caller closes: count, if not nil, counts
// its writes (writeFS), and it refuses every write once d is frozen.
func (d *dataDir) engineFS(count *atomic.Pointer[atomic.Uint64]) (vfs.FS, error) {
	sub, err := d.root.Sub("logdb")
	if err != nil {
		return nil, err
	}
	if count != nil {
		sub = &writeFS{FS: sub, to: count}
	}
	return &freezeFS{FS: sub, frozen: d.frozen}, nil
}

// freeze returns fsys as a file system that refuses every write once d is frozen.
func (d *dataDir) freeze(fsys vfs.FS) vfs.FS { return &freezeFS{FS: fsys, frozen: d.frozen} }

// recheck looks at the mark again, once the engine holds its locks: a process that stopped while this one waited for them has
// left its mark since the check, and the engine must not write what the page cache has and the disk may not. If it refuses,
// d is frozen.
func (d *dataDir) recheck() (*stopMark, error) {
	m, err := checkStopMark(d.root, d.name, d.boot)
	if err != nil {
		d.frozen.Store(true)
		return nil, err
	}
	return m, nil
}

// removeEarlier removes the mark m of an earlier boot, unless readOnly.
func (d *dataDir) removeEarlier(m *stopMark, logf func(format string, args ...any)) {
	if d.readOnly || m == nil {
		return
	}
	removeStopMark(d.root, d.name, m, logf)
}

// leave writes the mark for the failure err, which a failed write of it is added to.
func (d *dataDir) leave(err error) error {
	if werr := writeStopMark(d.root, d.boot, d.now(), err); werr != nil {
		return fmt.Errorf("%w; %s", err, leaveText(d.name, werr))
	}
	return err
}
