package logdb

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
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

// objDir is the directory of objects/ that has the files of the objects whose hash starts with the byte b.
func objDir(b byte) string {
	return objectsDir + "/" + hex.EncodeToString([]byte{b})
}

// objName is the name of the file of the object hash: objDir of its first byte, a slash and all 64 hex digits.
func objName(hash [32]byte) string {
	return objDir(hash[0]) + "/" + hex.EncodeToString(hash[:])
}

// isObjectFile reports whether name, in the directory dir of objects/, is the file of an object.
func isObjectFile(dir, name string) bool {
	return isHex(name, 64) && name[:2] == dir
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

// isRootTemp reports whether name, in the directory of a store, is a temporary file of a checkpoint or of a segment.
func isRootTemp(name string) bool {
	return strings.HasPrefix(name, checkpointTempPrefix) || strings.HasPrefix(name, tempSegmentPrefix)
}

// isObjectTemp reports whether name, in a directory of objects/, is a temporary file of an object.
func isObjectTemp(name string) bool {
	return strings.HasPrefix(name, objectTempPrefix)
}

// isObjectDir reports whether d, an entry of objects/, is a directory of objects.
func isObjectDir(d fs.DirEntry) bool {
	return d.IsDir() && isHex(d.Name(), 2)
}

// rootTemps lists the temporary files in the directory of the store, in the order of ReadDir.
func rootTemps(fsys vfs.FS) ([]string, error) {
	entries, err := fsys.ReadDir(".")
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.Type().IsRegular() && isRootTemp(e.Name()) {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

// otherSegments returns the segments that are not of gen, in their order.
func otherSegments(segs []segFile, gen genNum) []segFile {
	var out []segFile
	for _, s := range segs {
		if s.gen != gen {
			out = append(out, s)
		}
	}
	return out
}

// removeOtherSegments removes the segments of the generations other than gen with remove, from the last one, and syncs
// log/ after each, so that a crash leaves no gap in a newer generation, which recovery refuses. It returns how many it
// has removed.
func (db *DB) removeOtherSegments(gen genNum, remove func(name string) error) (int, error) {
	segs, err := listSegments(db.fsys)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, s := range slices.Backward(otherSegments(segs, gen)) {
		if err := remove(s.name); err != nil {
			return n, err
		}
		n++
		if err := db.fsys.SyncDir(logDir); err != nil {
			return n, db.fail(err)
		}
	}
	return n, nil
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
