package logdb

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"github.com/WhiteRoomLab/whiteroom/internal/vfs"
)

const (
	lockDir     = "lock"
	logDir      = "log"
	objectsDir  = "objects"
	headFile    = "head"
	entryLock   = "lock/entry"
	readersLock = "lock/readers"
)

// WriterLock is the lock that the writer holds, relative to the directory of a store.
const WriterLock = "lock/writer"

// CheckpointFile is the checkpoint, relative to the directory of a store.
const CheckpointFile = "checkpoint"

const (
	checkpointTempPrefix = ".tmp-checkpoint-"
	objectTempPrefix     = ".tmp-"
)

// tempSegmentPrefix starts the name of the temporary file of replaceSegment, which is in the directory of the store:
// log/ has only segments.
const tempSegmentPrefix = ".tmp-segment-"

// IsCheckpointFile reports whether name, relative to the directory of a store, is the checkpoint or a temporary file
// of one, which only the checkpoint writes.
func IsCheckpointFile(name string) bool {
	return name == CheckpointFile || strings.HasPrefix(name, checkpointTempPrefix)
}

func segName(gen genNum, index segNum) string {
	return fmt.Sprintf("%s/%016x-%016x.log", logDir, gen, index)
}

// parseSegName returns the generation and the index of the segment whose file in log/ has the name name, which must
// be as segName makes it.
func parseSegName(name string) (genNum, segNum, bool) {
	if len(name) != 37 || name[16] != '-' || name[33:] != ".log" {
		return 0, 0, false
	}
	gen, ok1 := parseHex(name[:16])
	index, ok2 := parseHex(name[17:33])
	return genNum(gen), segNum(index), ok1 && ok2 && gen > 0 && index > 0
}

// objName is the name of the file of the object hash: objects/, the first 2 of its hex digits, a slash and all 64.
func objName(hash [32]byte) string {
	h := hex.EncodeToString(hash[:])
	return objectsDir + "/" + h[:2] + "/" + h
}

// layout is what the directory of a store has, besides the segments in log/.
var layout = []struct {
	name string
	dir  bool
}{
	{lockDir, true}, {entryLock, false}, {readersLock, false}, {WriterLock, false},
	{logDir, true}, {objectsDir, true}, {headFile, false},
}

func checkLayout(fsys vfs.FS) error {
	for _, e := range layout {
		if err := checkEntry(fsys, e.name, e.dir); err != nil {
			return err
		}
	}
	return nil
}

// checkSalvageLayout is checkLayout without head, which a repair writes again: it must be a regular file if it is there.
func checkSalvageLayout(fsys vfs.FS) error {
	for _, e := range layout {
		if e.name == headFile {
			continue
		}
		if err := checkEntry(fsys, e.name, e.dir); err != nil {
			return err
		}
	}
	p := path.Join(fsys.Name(), headFile)
	info, err := fsys.Lstat(headFile)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return entryError(p, err, false)
	}
	return checkType(p, info.Mode(), false)
}

// makeEntries makes the directories of the layout, then its empty files. head is left to the caller, which writes it
// with data.
func makeEntries(fsys vfs.FS) error {
	for _, e := range layout {
		if e.dir {
			if err := fsys.Mkdir(e.name, 0o700); err != nil {
				return err
			}
		}
	}
	for _, e := range layout {
		if !e.dir && e.name != headFile {
			if err := createFile(fsys, e.name, nil); err != nil {
				return err
			}
		}
	}
	return nil
}
