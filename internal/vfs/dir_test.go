package vfs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOpenDir(t *testing.T) {
	tmp := t.TempDir()
	real := filepath.Join(tmp, "real")
	if err := os.MkdirAll(filepath.Join(real, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}

	t.Run("clean", func(t *testing.T) {
		root, opened, err := OpenDir(real)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = root.Close() }()
		if opened != real {
			t.Fatalf("opened %q, want %q", opened, real)
		}
	})

	t.Run("dotdot after a symbolic link", func(t *testing.T) {
		link := filepath.Join(tmp, "link")
		if err := os.Symlink(filepath.Join(real, "sub"), link); err != nil {
			t.Skip("no symbolic links:", err)
		}
		root, opened, err := OpenDir(link + "/..")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = root.Close() }()
		if opened != real {
			t.Fatalf("opened %q, want %q", opened, real)
		}
	})

	t.Run("missing", func(t *testing.T) {
		if root, _, err := OpenDir(filepath.Join(tmp, "missing")); err == nil {
			_ = root.Close()
			t.Fatal("no error for a missing directory")
		}
	})
}

func TestNotEmptyError(t *testing.T) {
	want := "d: not empty; a new data directory needs a missing or empty directory"
	if err := NotEmptyError("d"); err == nil || err.Error() != want {
		t.Fatalf("got %v, want %q", err, want)
	}
}
