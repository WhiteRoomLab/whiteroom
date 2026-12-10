//go:build !(darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd)

package vfs

import (
	"fmt"
	"path/filepath"
	"runtime"
)

// Lock fails as LockPath does.
func (f *rootFS) Lock(name string, mode LockMode) (unlock func() error, err error) {
	return LockPath(filepath.Join(f.r.Name(), name), mode)
}

// LockPath fails: file locks are flock(2) locks, which this system does not have.
func LockPath(name string, mode LockMode) (unlock func() error, err error) {
	return nil, fmt.Errorf("cannot lock %s: file locks need flock(2), which %s does not have", name, runtime.GOOS)
}
