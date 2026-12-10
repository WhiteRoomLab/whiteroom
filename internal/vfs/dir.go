package vfs

import (
	"fmt"
	"path/filepath"

	"github.com/WhiteRoomLab/whiteroom/internal/fspath"
)

// OpenDir opens the directory dir on the OS, and returns the path that it has opened.
func OpenDir(dir string) (root FS, opened string, err error) {
	// logdb joins the names of its files to the name of the root as text, which drops a ".." after a symbolic link: such a
	// root is opened by its resolved path.
	if fspath.Clean(dir) != filepath.Clean(dir) {
		if dir, err = fspath.Resolve(dir); err != nil {
			return nil, "", err
		}
	}
	if root, err = OpenRoot(dir); err != nil {
		return nil, "", err
	}
	return root, dir, nil
}

func NotEmptyError(dir string) error {
	return fmt.Errorf("%s: not empty; a new data directory needs a missing or empty directory", dir)
}
