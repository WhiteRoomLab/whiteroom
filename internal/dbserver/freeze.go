package dbserver

import (
	"errors"
	"io/fs"
	"os"
	"sync/atomic"

	"github.com/WhiteRoomLab/whiteroom/internal/vfs"
)

// errFrozen is the error of a call that writes, after the file system is frozen.
var errFrozen = errors.New("the daemon has refused the data directory after it opened: nothing more is written")

// ErrFrozen is errFrozen, which the tests of other packages tell apart.
var ErrFrozen = errFrozen

// freezeFS is the outer FS that the engine runs on. Once frozen is set, every write call fails, without a
// call of the FS, and so does every OpenFile that may write or make a file: reads go on.
type freezeFS struct {
	vfs.FS
	frozen *atomic.Bool
}

func (z *freezeFS) OpenFile(name string, flag int, perm fs.FileMode) (vfs.File, error) {
	// Before the checkpoint names: the file of a checkpoint is not wrapped, so its writes would not be refused.
	if z.frozen.Load() && flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC) != 0 {
		return nil, errFrozen
	}
	f, err := z.FS.OpenFile(name, flag, perm)
	if err != nil || checkpointName(name) {
		return f, err
	}
	return &freezeFile{File: f, frozen: z.frozen}, nil
}

func (z *freezeFS) Mkdir(name string, perm fs.FileMode) error {
	if z.frozen.Load() {
		return errFrozen
	}
	return z.FS.Mkdir(name, perm)
}

func (z *freezeFS) Remove(name string) error {
	if z.frozen.Load() {
		return errFrozen
	}
	return z.FS.Remove(name)
}

func (z *freezeFS) Rename(oldname, newname string) error {
	if z.frozen.Load() {
		return errFrozen
	}
	return z.FS.Rename(oldname, newname)
}

func (z *freezeFS) SyncDir(name string) error {
	if z.frozen.Load() {
		return errFrozen
	}
	return z.FS.SyncDir(name)
}

func (z *freezeFS) Sub(name string) (vfs.FS, error) {
	sub, err := z.FS.Sub(name)
	if err != nil {
		return nil, err
	}
	return &freezeFS{FS: sub, frozen: z.frozen}, nil
}

type freezeFile struct {
	vfs.File
	frozen *atomic.Bool
}

func (f *freezeFile) Write(b []byte) (int, error) {
	if f.frozen.Load() {
		return 0, errFrozen
	}
	return f.File.Write(b)
}

func (f *freezeFile) WriteAt(b []byte, off int64) (int, error) {
	if f.frozen.Load() {
		return 0, errFrozen
	}
	return f.File.WriteAt(b, off)
}

func (f *freezeFile) Sync() error {
	if f.frozen.Load() {
		return errFrozen
	}
	return f.File.Sync()
}

func (f *freezeFile) Truncate(size int64) error {
	if f.frozen.Load() {
		return errFrozen
	}
	return f.File.Truncate(size)
}
