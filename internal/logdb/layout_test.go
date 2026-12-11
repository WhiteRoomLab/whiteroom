package logdb

import (
	"context"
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
