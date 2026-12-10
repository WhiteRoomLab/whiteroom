package dbserver

import (
	"os"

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
func OpenDir(dir string, o Options) (*Server, error) {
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
