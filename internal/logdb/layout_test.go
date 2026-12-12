package logdb

import (
	"context"
	"path"
	"strings"
	"syscall"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/vfs/simfs"
)

func TestIsCheckpointFile(t *testing.T) {
	for name, want := range map[string]bool{
		"checkpoint":                       true,
		".tmp-checkpoint-0123456789abcdef": true,
		".tmp-checkpoint-":                 true,
		"head":                             false,
		"lock/writer":                      false,
		"log/0000000001.seg":               false,
		"checkpoint2":                      false,
		".":                                false,
	} {
		if got := IsCheckpointFile(name); got != want {
			t.Errorf("IsCheckpointFile(%q) = %v, want %v", name, got, want)
		}
	}
	if !IsCheckpointFile(CheckpointFile) || IsCheckpointFile(WriterLock) {
		t.Error("the constants disagree with IsCheckpointFile")
	}
}

// TestCheckpointWritesCheckpointNames checks that the files a checkpoint creates and renames are checkpoint files.
func TestCheckpointWritesCheckpointNames(t *testing.T) {
	fsys, db := newSim(t, Options{CheckpointBytes: -1})
	if err := db.Update(context.Background(), func(tx *Tx) error {
		return tx.Put(1, []byte("k"), []byte("v"))
	}); err != nil {
		t.Fatal(err)
	}
	var created, renamed []string
	fsys.Inject(simfs.Fault{Match: func(op simfs.Op) bool {
		if op.Kind == simfs.OpCreate {
			created = append(created, op.Path)
		}
		if op.Kind == simfs.OpRename {
			renamed = append(renamed, op.Path)
		}
		return false
	}, Err: syscall.EIO})
	if err := db.Checkpoint(); err != nil {
		t.Fatal(err)
	}
	if len(created) == 0 || len(renamed) == 0 {
		t.Fatalf("created %q, renamed %q", created, renamed)
	}
	for _, name := range append(created, renamed...) {
		if !strings.HasPrefix(name, ".tmp-") || !IsCheckpointFile(name) {
			t.Errorf("the checkpoint wrote %q, which is not a temporary file of a checkpoint", name)
		}
	}
	_ = fileData(t, fsys, CheckpointFile)
}

func TestLeftoverNames(t *testing.T) {
	for name, want := range map[string]bool{
		".tmp-checkpoint-0123456789abcdef": true,
		".tmp-segment-0123456789abcdef":    true,
		"checkpoint":                       false,
		".tmp-checkpoint":                  false,
		".tmp-0123456789abcdef":            false,
		"head":                             false,
	} {
		if got := isRootTemp(name); got != want {
			t.Errorf("isRootTemp(%q) = %v, want %v", name, got, want)
		}
	}
	for name, want := range map[string]bool{
		".tmp-0123456789abcdef":  true,
		".tmp-checkpoint-3":      true,
		".tmpx":                  false,
		strings.Repeat("ab", 32): false,
	} {
		if got := isObjectTemp(name); got != want {
			t.Errorf("isObjectTemp(%q) = %v, want %v", name, got, want)
		}
	}
	fsys := simfs.New("store")
	if err := fsys.Mkdir(objectsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := fsys.Mkdir(objectsDir+"/ab", 0o700); err != nil {
		t.Fatal(err)
	}
	f, name, err := createTempSegment(fsys)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if !isRootTemp(name) {
		t.Errorf("createTempSegment made %q, which is not a root temporary file", name)
	}
	f, name, err = createTemp(fsys, checkpointTempPrefix)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if !isRootTemp(name) {
		t.Errorf("createTemp(checkpointTempPrefix) made %q, which is not a root temporary file", name)
	}
	f, name, err = createTemp(fsys, "objects/ab/"+objectTempPrefix)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if !isObjectTemp(path.Base(name)) {
		t.Errorf("createTemp in objects/ab made %q, which is not an object temporary file", name)
	}
}

func TestLayoutNames(t *testing.T) {
	for _, c := range []struct{ name, got, want string }{
		{"lockDir", lockDir, "lock"},
		{"logDir", logDir, "log"},
		{"objectsDir", objectsDir, "objects"},
		{"headFile", headFile, "head"},
		{"entryLock", entryLock, "lock/entry"},
		{"readersLock", readersLock, "lock/readers"},
		{"WriterLock", WriterLock, "lock/writer"},
		{"CheckpointFile", CheckpointFile, "checkpoint"},
		{"checkpointTempPrefix", checkpointTempPrefix, ".tmp-checkpoint-"},
		{"tempSegmentPrefix", tempSegmentPrefix, ".tmp-segment-"},
		{"objectTempPrefix", objectTempPrefix, ".tmp-"},
	} {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
		}
	}
	if got, want := segName(1, 1), "log/0000000000000001-0000000000000001.log"; got != want {
		t.Errorf("segName(1, 1) = %q, want %q", got, want)
	}
	if gen, index, ok := parseSegName(path.Base(segName(0x12, 0x34))); !ok || gen != 0x12 || index != 0x34 {
		t.Errorf("parseSegName(path.Base(segName(0x12, 0x34))) = %d, %d, %v", gen, index, ok)
	}
	var h [32]byte
	h[0] = 0xab
	if got := objName(h); !strings.HasPrefix(got, "objects/ab/") {
		t.Errorf("objName = %q, want the prefix objects/ab/", got)
	}
}
