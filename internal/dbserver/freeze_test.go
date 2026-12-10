package dbserver

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"sync/atomic"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/vfs"
	"github.com/WhiteRoomLab/whiteroom/internal/vfs/simfs"
)

// TestFreezeFS: until frozen is set, every call goes through; after it, every write call of the file system and of the
// files that it opened before fails with ErrFrozen and leaves the FS as it was, and the reads go on, also of a Sub.
func TestFreezeFS(t *testing.T) {
	var frozen atomic.Bool
	root := &freezeFS{FS: simfs.New("data"), frozen: &frozen}
	ok := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	refused := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, ErrFrozen) {
			t.Errorf("%s after the freeze: %v, want ErrFrozen", name, err)
		}
	}

	ok(root.Mkdir("d", 0o700))
	file, err := root.OpenFile("d/f", os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	ok(err)
	defer func() { _ = file.Close() }()
	if _, isWrapped := file.(*freezeFile); !isWrapped {
		t.Fatalf("OpenFile() returned a %T, want a *freezeFile", file)
	}
	_, err = file.Write([]byte("0123456789"))
	ok(err)
	ok(file.Sync())
	ok(root.SyncDir("d"))
	ok(root.Rename("d/f", "d/g"))
	ok(root.Rename("d/g", "d/f"))

	// The file of a checkpoint is not wrapped: once frozen, only the OpenFile that may write it is refused.
	ck, err := root.OpenFile("checkpoint", os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	ok(err)
	if _, isWrapped := ck.(*freezeFile); isWrapped {
		t.Errorf("the file of the checkpoint is wrapped")
	}
	_, err = ck.Write([]byte("c"))
	ok(err)
	ok(ck.Close())
	sub, err := root.Sub("d")
	ok(err)
	if _, isFreeze := sub.(*freezeFS); !isFreeze {
		t.Fatalf("Sub() returned a %T, want a *freezeFS", sub)
	}

	frozen.Store(true)

	refused("Mkdir", root.Mkdir("e", 0o700))
	refused("Remove", root.Remove("d/f"))
	refused("Rename", root.Rename("d/f", "d/g"))
	refused("SyncDir", root.SyncDir("d"))
	for _, tc := range []struct {
		name string
		path string
		flag int
	}{
		{"O_WRONLY", "d/f", os.O_WRONLY},
		{"O_RDWR", "d/f", os.O_RDWR},
		{"O_CREATE", "d/f", os.O_RDONLY | os.O_CREATE},
		{"O_TRUNC", "d/f", os.O_RDONLY | os.O_TRUNC},
		{"O_CREATE of a new file", "d/new", os.O_RDWR | os.O_CREATE},
		{"O_RDWR of the checkpoint", "checkpoint", os.O_RDWR},
	} {
		f, err := root.OpenFile(tc.path, tc.flag, 0o600)
		if f != nil {
			t.Errorf("OpenFile(%s) returned a file", tc.name)
		}
		refused("OpenFile "+tc.name, err)
	}
	_, err = file.Write([]byte("x"))
	refused("File.Write", err)
	_, err = file.WriteAt([]byte("x"), 0)
	refused("File.WriteAt", err)
	refused("File.Sync", file.Sync())
	refused("File.Truncate", file.Truncate(0))
	_, err = sub.OpenFile("g", os.O_RDWR|os.O_CREATE, 0o600)
	refused("Sub OpenFile", err)
	refused("Sub Mkdir", sub.Mkdir("x", 0o700))
	for _, name := range []string{"e", "d/new", "d/g", "d/x"} {
		if _, err := root.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s exists after a refused call: %v", name, err)
		}
	}

	// Reads.
	info, err := root.Lstat("d/f")
	ok(err)
	if info.Size() != 10 {
		t.Errorf("the size of the file is %d, want 10", info.Size())
	}
	if ents, err := root.ReadDir("d"); err != nil || len(ents) != 1 {
		t.Errorf("ReadDir() = %v, %v, want 1 entry", ents, err)
	}
	if ents, err := sub.ReadDir("."); err != nil || len(ents) != 1 {
		t.Errorf("ReadDir() of the Sub = %v, %v, want 1 entry", ents, err)
	}
	r, err := root.Open("d/f")
	ok(err)
	_ = r.Close()
	r, err = root.OpenFile("d/f", os.O_RDONLY, 0)
	ok(err)
	buf := make([]byte, 4)
	if _, err := r.Read(buf); err != nil || string(buf) != "0123" {
		t.Errorf("Read() = %q, %v", buf, err)
	}
	if _, err := r.ReadAt(buf, 6); err != nil || string(buf) != "6789" {
		t.Errorf("ReadAt() = %q, %v", buf, err)
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		t.Errorf("Seek() = %v", err)
	}
	if _, err := r.Stat(); err != nil {
		t.Errorf("Stat() = %v", err)
	}
	_ = r.Close()
	unlock, err := root.Lock("d/f", vfs.Shared)
	ok(err)
	ok(unlock())
}
