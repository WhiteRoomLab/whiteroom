package logdb

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/vfs"
)

// segment is a segment of the log that the writer has open.
type segment struct {
	f        vfs.File
	name     string // in the engine's directory
	version  uint32 // of its header
	gen      genNum
	index    segNum
	firstSeq seqNum
	salt     uint64
	end      segOff // after its last record
	records  int
}

// count returns i, the index of a segment that exists, as the number of the segments up to it.
func (i segNum) count() int {
	return int(i) //nolint:gosec // G115: at most the number of the files in log/, which fits
}

func segName(gen genNum, index segNum) string {
	return fmt.Sprintf("log/%016x-%016x.log", gen, index)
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

// parseHex parses lower case hex digits.
func parseHex(s string) (uint64, bool) {
	var v uint64
	for i := range len(s) {
		switch c := s[i]; {
		case '0' <= c && c <= '9':
			v = v<<4 | uint64(c-'0')
		case 'a' <= c && c <= 'f':
			v = v<<4 | uint64(c-'a'+10)
		default:
			return 0, false
		}
	}
	return v, true
}

// createSegment makes the file of a new segment and writes its header, without syncing them. If it cannot write the
// header, it removes the file.
func createSegment(c codec, fsys vfs.FS, gen genNum, index segNum, firstSeq seqNum) (*segment, error) {
	var salt [8]byte
	if _, err := rand.Read(salt[:]); err != nil {
		return nil, err
	}
	s := &segment{name: segName(gen, index), version: currentVersion(), gen: gen, index: index, firstSeq: firstSeq,
		salt: binary.LittleEndian.Uint64(salt[:]), end: segHeaderSize}
	f, err := fsys.OpenFile(s.name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	h := segHeader{version: s.version, gen: gen, index: index, firstSeq: firstSeq, salt: s.salt}
	if err := writeAt(f, c.appendSegHeader(nil, h), 0); err != nil {
		_ = f.Close()
		_ = fsys.Remove(s.name)
		return nil, err
	}
	s.f = f
	return s, nil
}

// baseVersion returns the version of the first segment of the generation gen, which the compaction or Create that made
// the generation wrote after it had written every file of an object that it keeps as that version, or failed: no file of
// an object of the generation is older than this.
func (db *DB) baseVersion(gen genNum) (uint32, error) {
	b, err := db.handles.readPrefix(gen, 1, segHeaderSize)
	if err != nil {
		return 0, err
	}
	h, err := db.codec.parseSegHeader(path.Join(db.fsys.Name(), segName(gen, 1)), b, gen, 1)
	return h.version, err
}

// tempSegmentPrefix starts the name of the temporary file of replaceSegment, which is in the directory of the store:
// log/ has only segments.
const tempSegmentPrefix = ".tmp-segment-"

// replaceSegment replaces the last segment, which is of an older version and has no record, by one of this program's
// version under the same name, with the same generation, index and first sequence number and a new salt. The new one is
// written, synced and renamed into place, never written in place: a torn header of segment 1 of generation 1 is damage
// that Open refuses. The old file stays open for the Views that read it.
func (db *DB) replaceSegment() error {
	old := db.seg
	var salt [8]byte
	if _, err := rand.Read(salt[:]); err != nil {
		return err
	}
	seg := &segment{name: old.name, version: currentVersion(), gen: old.gen, index: old.index, firstSeq: old.firstSeq,
		salt: binary.LittleEndian.Uint64(salt[:]), end: segHeaderSize}
	f, tmp, err := createTempSegment(db.fsys)
	if err != nil {
		return err
	}
	seg.f = f
	h := segHeader{version: seg.version, gen: seg.gen, index: seg.index, firstSeq: seg.firstSeq, salt: seg.salt}
	if err := writeAt(f, db.codec.appendSegHeader(nil, h), 0); err != nil {
		_ = f.Close()
		_ = db.fsys.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return db.fail(err)
	}
	if err := db.fsys.Rename(tmp, seg.name); err != nil {
		_ = f.Close()
		_ = db.fsys.Remove(tmp)
		return err
	}
	db.handles.replace(seg.gen, seg.index, f)
	db.seg = seg
	if err := db.fsys.SyncDir("log"); err != nil {
		return db.fail(err)
	}
	if err := db.fsys.SyncDir("."); err != nil {
		return db.fail(err)
	}
	return nil
}

// createTempSegment makes the file in which replaceSegment writes a segment, which the writer reads and truncates too.
func createTempSegment(fsys vfs.FS) (vfs.File, string, error) {
	var err error
	for range 10 {
		var b [8]byte
		if _, err := rand.Read(b[:]); err != nil {
			return nil, "", err
		}
		name := tempSegmentPrefix + hex.EncodeToString(b[:])
		var f vfs.File
		if f, err = fsys.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600); !errors.Is(err, fs.ErrExist) {
			return f, name, err
		}
	}
	return nil, "", err
}

// append writes frame after the last record of s, with one WriteAt.
func (s *segment) append(frame []byte) error {
	return writeAt(s.f, frame, int64(s.end))
}

// truncate cuts s at end, durably.
func (s *segment) truncate(end segOff) error {
	if err := s.f.Truncate(int64(end)); err != nil {
		return err
	}
	return s.f.Sync()
}

func writeAt(f vfs.File, b []byte, off int64) error {
	n, err := f.WriteAt(b, off)
	if err == nil && n != len(b) {
		err = io.ErrShortWrite
	}
	return err
}
