//go:build darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd

package vfs

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
)

// Lock takes a flock(2) lock on the file name, opened to read only, and unlock closes the file.
func (f *rootFS) Lock(name string, mode LockMode) (unlock func() error, err error) {
	how, err := flockHow(name, mode)
	if err != nil {
		return nil, err
	}
	file, err := f.r.OpenFile(name, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	return flockFile(file, name, how)
}

// LockPath is FS.Lock for the file at the path name, outside any FS.
func LockPath(name string, mode LockMode) (unlock func() error, err error) {
	how, err := flockHow(name, mode)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	return flockFile(file, name, how)
}

func flockHow(name string, mode LockMode) (int, error) {
	switch mode {
	case Shared:
		return syscall.LOCK_SH, nil
	case Exclusive:
		return syscall.LOCK_EX, nil
	}
	return 0, &fs.PathError{Op: "flock", Path: name, Err: syscall.EINVAL}
}

func flockFile(file *os.File, name string, how int) (unlock func() error, err error) {
	for {
		err = syscall.Flock(int(file.Fd()), how|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		_ = file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			err = ErrLocked
		}
		return nil, &fs.PathError{Op: "flock", Path: name, Err: err}
	}
	return file.Close, nil
}
