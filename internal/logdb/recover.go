package logdb

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/vfs"
)

// layout is what the directory of a store has, besides the segments in log/.
var layout = []struct {
	name string
	dir  bool
}{
	{"lock", true}, {"lock/entry", false}, {"lock/readers", false}, {"lock/writer", false},
	{"log", true}, {"objects", true}, {"head", false},
}

func checkLayout(fsys vfs.FS) error {
	for _, e := range layout {
		if err := checkEntry(fsys, e.name, e.dir); err != nil {
			return err
		}
	}
	return nil
}

// checkEntry checks, with the messages of internal/store, that name is a directory if dir is true, and a regular file
// if not, without following a symbolic link.
func checkEntry(fsys vfs.FS, name string, dir bool) error {
	_, err := lstatEntry(fsys, name, dir)
	return err
}

// lstatEntry is checkEntry that also returns what Lstat says of name.
func lstatEntry(fsys vfs.FS, name string, dir bool) (fs.FileInfo, error) {
	p := path.Join(fsys.Name(), name)
	info, err := fsys.Lstat(name)
	if err != nil {
		return nil, entryError(p, err, dir)
	}
	return info, checkType(p, info.Mode(), dir)
}

// entryError returns err, of looking up the file at path p, or the directory if dir is true, with the messages of
// internal/store. A missing file of the engine is damage: the error does not wrap fs.ErrNotExist.
func entryError(p string, err error, dir bool) error {
	var pe *fs.PathError
	switch {
	case errors.Is(err, fs.ErrNotExist) && dir:
		return fmt.Errorf("%s: missing directory", p)
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("%s: missing file", p)
	case errors.As(err, &pe):
		return fmt.Errorf("%s: cannot read: %w", p, pe.Err)
	}
	return err
}

func checkType(p string, mode fs.FileMode, dir bool) error {
	if reason := typeProblem(mode, dir); reason != "" {
		return fmt.Errorf("%s: %s", p, reason)
	}
	return nil
}

// typeProblem says why a file of the mode mode is not the directory, or the regular file, that the engine wants, or
// returns "".
func typeProblem(mode fs.FileMode, dir bool) string {
	switch {
	case mode&fs.ModeSymlink != 0:
		return "symbolic links are not allowed"
	case dir && !mode.IsDir():
		return "must be a directory"
	case !dir && !mode.IsRegular():
		return "must be a regular file"
	}
	return ""
}

// segFile is a segment in log/.
type segFile struct {
	name  string
	gen   genNum
	index segNum
}

// listSegments returns the segments in log/, in the order of generation and index.
func listSegments(fsys vfs.FS) ([]segFile, error) {
	entries, err := fsys.ReadDir("log")
	if err != nil {
		return nil, err
	}
	segs := make([]segFile, 0, len(entries))
	for _, e := range entries {
		name := "log/" + e.Name()
		p := path.Join(fsys.Name(), name)
		gen, index, ok := parseSegName(e.Name())
		if !ok {
			return nil, corruptFile(p, "not the name of a segment")
		}
		if err := checkType(p, e.Type(), false); err != nil {
			return nil, err
		}
		segs = append(segs, segFile{name: name, gen: gen, index: index})
	}
	if len(segs) == 0 {
		return nil, corruptFile(path.Join(fsys.Name(), "log"), "no segments")
	}
	return segs, nil
}

// generation is a generation of the log with its segments, in the order of their indexes.
type generation struct {
	gen  genNum
	segs []segFile
}

// generations groups segs, which are in the order of generation and index, by generation.
func generations(segs []segFile) []generation {
	var gens []generation
	for _, s := range segs {
		if len(gens) == 0 || gens[len(gens)-1].gen != s.gen {
			gens = append(gens, generation{gen: s.gen})
		}
		g := &gens[len(gens)-1]
		g.segs = append(g.segs, s)
	}
	return gens
}

// at returns where g.segs has the segment index, or false if g does not have it. The segments must be consecutive.
func (g generation) at(index segNum) (int, bool) {
	i, ok := toInt(uint64(index))
	if !ok || i < 1 || i > len(g.segs) {
		return 0, false
	}
	return i - 1, true
}

// consecutive checks that the segments of g have the indexes 1, 2, ... A compaction removes the segments of a newer
// generation from the last one, and syncs log/ after each, so that a crash leaves no gap in it either.
func (g generation) consecutive(fsys vfs.FS) error {
	for i, s := range g.segs {
		if s.index != segNum(i+1) {
			return missingSegment(fsys, segNum(i+1), g.gen)
		}
	}
	return nil
}

func missingSegment(fsys vfs.FS, index segNum, gen genNum) error {
	return corruptFile(path.Join(fsys.Name(), "log"), fmt.Sprintf("missing segment %d of generation %d", index, gen))
}

// sequence follows the order of the records of a generation: in a generation after the first, its base records, with
// the parts 0, 1, ..., and its base-end, all with the sequence number S of its first segment; then the commits S+1,
// S+2, ... In generation 1, the commits 1, 2, ...
type sequence struct {
	gen  genNum
	seq  seqNum // of the last record; S in the base
	base bool   // in the base of a generation after the first
	part uint64 // of the next base record
}

func newSequence(gen genNum) sequence {
	return sequence{gen: gen, base: gen > 1}
}

// first checks the first sequence number in h, the header of the next segment, at path p: that of its first record.
// In the first segment of a generation after the first, it is S.
func (q *sequence) first(p string, h segHeader) error {
	want := q.seq + 1
	switch {
	case h.index == 1 && q.base:
		q.seq = h.firstSeq
		return nil
	case q.base:
		want = q.seq
	}
	if h.firstSeq != want {
		return corruptFile(p, fmt.Sprintf("the header names first sequence %d, want %d", h.firstSeq, want))
	}
	return nil
}

// check says why rec cannot be the next record, or returns "".
func (q *sequence) check(rec *record) string {
	if q.base {
		switch {
		case rec.typ == recCommit:
			return "a commit before the end of the base"
		case rec.seq != q.seq:
			return fmt.Sprintf("sequence %d, want %d", rec.seq, q.seq)
		case rec.typ == recBase && rec.part != q.part:
			return fmt.Sprintf("base part %d, want %d", rec.part, q.part)
		case rec.typ == recBaseEnd && rec.end.parts != q.part:
			return fmt.Sprintf("the base of generation %d does not match its end record", q.gen)
		}
		return ""
	}
	switch {
	case rec.seq != q.seq+1:
		return fmt.Sprintf("sequence %d, want %d", rec.seq, q.seq+1)
	case rec.typ != recCommit && q.gen == 1:
		return "a base record in generation 1"
	case rec.typ != recCommit:
		return "a base record after the end of the base"
	}
	return ""
}

// advance goes on after rec, which check has accepted.
func (q *sequence) advance(rec *record) {
	switch rec.typ {
	case recBase:
		q.part++
	case recBaseEnd:
		q.base = false
	case recCommit:
		q.seq = rec.seq
	}
}

// follows reports whether a record of the type typ with the sequence number seq, after an invalid frame, shows that
// the frame is not a torn tail: a commit after the last one, or, in the base, which is synced before its base-end is
// written, a record that is not a base record.
func (q *sequence) follows(typ recType, seq seqNum) bool {
	if q.base {
		return typ != recBase
	}
	return seq > q.seq
}

// recovery is what Open has found, and what it is to change, which it decides before it changes any file.
type recovery struct {
	st     *state
	seg    *segment // the segment that the next record goes in, open to write
	cut    segOff   // where seg has a torn tail, or -1
	remove string   // a torn last segment, or ""
	head   headWriter
	info   RecoveryInfo
	ckp    ckpMark // the checkpoint that pairs with the log, or zero
	ckpLog int64   // the size of the log up to the end of the record of that checkpoint
	read   readFunc
}

// readFunc reads the bytes of the segment s from off up to end, or to its end if end is negative.
type readFunc func(s segFile, off, end segOff) ([]byte, error)

func (r *recovery) close() {
	if r.seg != nil && r.seg.f != nil {
		_ = r.seg.f.Close()
	}
	if r.head.f != nil {
		_ = r.head.f.Close()
	}
}

// recoverLog reads the log, the checkpoint and the head of the store in fsys, whose locks the writer holds, decides
// what Open recovers, with the decide of im, and opens the files that it goes on with.
func recoverLog(fsys vfs.FS, im *impl) (*recovery, error) {
	r, err := im.decide(fsys, func(s segFile, off, end segOff) ([]byte, error) {
		return readRange(fsys, s.name, off, end, false)
	})
	if err != nil {
		return nil, err
	}
	r.head.c = im.codec
	if err := r.openFiles(fsys); err != nil {
		r.close()
		return nil, err
	}
	return r, nil
}

// pairs checks the checkpoint ck against b, the bytes of the segment of its record from its start: it pairs if the
// segment has a valid header, which a version that is not read fails, and, at the offset of ck, a valid frame of a
// commit, or of a base-end, with the sequence number and the CRC that ck names. It returns the header and the length
// of that frame, or 0 if ck does not pair.
func (ck *checkpoint) pairs(c codec, p string, b []byte) (segHeader, int, error) {
	h := ck.h
	sh, err := c.parseSegHeader(p, b, h.gen, h.seg)
	var ve *VersionError
	switch {
	case errors.As(err, &ve):
		return sh, 0, err
	case err != nil, sh.firstSeq > h.seq, h.off == segHeaderSize && sh.firstSeq != h.seq, h.off >= segOff(len(b)):
		return sh, 0, nil
	}
	body, n, reason := c.parseFrame(b[h.off:], sh.salt)
	if reason != "" || binary.LittleEndian.Uint32(b[h.off+4:]) != h.recCRC {
		return sh, 0, nil
	}
	rec, reason := c.parseBody(body)
	if reason != "" || rec.seq != h.seq || rec.typ != recCommit && (h.gen == 1 || rec.typ != recBaseEnd) {
		return sh, 0, nil
	}
	return sh, n, nil
}

// openFiles opens the segment that the next record goes in, and the file head, whose counter it reads.
func (r *recovery) openFiles(fsys vfs.FS) error {
	f, err := fsys.OpenFile(r.seg.name, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	r.seg.f = f
	if r.head.f, err = fsys.OpenFile("head", os.O_RDWR, 0); err != nil {
		return err
	}
	s, older, err := readHead(r.head.c, r.head.f, path.Join(fsys.Name(), "head"))
	var ce *CorruptError
	switch {
	case errors.As(err, &ce):
		r.head.both = true // written again whole
	case err != nil:
		return err
	default:
		r.head.counter, r.head.both = s.counter+1, older
	}
	return nil
}

// apply makes the changes that recovery has decided, and makes durable what Open goes on from: a record that a
// killed writer left in the page cache, and the name of a segment that it made.
func (r *recovery) apply(fsys vfs.FS) error {
	if r.remove != "" {
		if err := fsys.Remove(r.remove); err != nil {
			return err
		}
	}
	if r.cut >= 0 {
		if err := r.seg.f.Truncate(int64(r.cut)); err != nil {
			return err
		}
	}
	if err := r.seg.f.Sync(); err != nil {
		return fmt.Errorf("%w: %w", ErrFailed, err)
	}
	if err := fsys.SyncDir("log"); err != nil {
		return fmt.Errorf("%w: %w", ErrFailed, err)
	}
	return nil
}

func readFile(fsys vfs.FS, name string) ([]byte, error) {
	return readPrefix(fsys, name, -1)
}

// readPrefix reads the file name to its end, or its first limit bytes if it has more and limit is not negative.
func readPrefix(fsys vfs.FS, name string, limit int64) ([]byte, error) {
	f, err := fsys.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return readOpen(f, path.Join(fsys.Name(), name), limit)
}

// readOpen is readPrefix of f, the file at path p, which is open.
func readOpen(f vfs.File, p string, limit int64) ([]byte, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := info.Size()
	if limit >= 0 {
		size = min(size, limit)
	}
	if size > math.MaxInt {
		return nil, fmt.Errorf("%s: too large to read", p)
	}
	b := make([]byte, size)
	if err := readAt(f, b, 0, p); err != nil {
		return nil, err
	}
	return b, nil
}

// readAt reads len(b) bytes at off of f, the file at path.
func readAt(f vfs.File, b []byte, off int64, path string) error {
	n, err := f.ReadAt(b, off)
	switch {
	case n == len(b):
		return nil
	case err == nil || errors.Is(err, io.EOF):
		return fmt.Errorf("%s: %w", path, io.ErrUnexpectedEOF)
	}
	return err
}

// readRange reads the file name as readFrom does.
func readRange(fsys vfs.FS, name string, off, end segOff, short bool) ([]byte, error) {
	f, err := fsys.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return readFrom(f, path.Join(fsys.Name(), name), off, end, short)
}

// readFrom reads the bytes of f, the file at path p, from off up to end, or to its end if end is negative. If short,
// a file that ends sooner gives the bytes that it has: a writer in another process may cut what it has not committed.
func readFrom(f vfs.File, p string, off, end segOff, short bool) ([]byte, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := segOff(info.Size())
	if end < 0 {
		end = size
	}
	if end < off {
		return nil, nil
	}
	// The file bounds what is allocated: head may name an end that the segment does not have.
	if end > size && !short {
		return nil, fmt.Errorf("%s: %w", p, io.ErrUnexpectedEOF)
	}
	end = max(off, min(end, size))
	if end-off > math.MaxInt {
		return nil, fmt.Errorf("%s: too large to read", p)
	}
	b := make([]byte, end-off)
	n, err := f.ReadAt(b, int64(off))
	switch {
	case n == len(b):
		return b, nil
	case short && (err == nil || errors.Is(err, io.EOF)):
		return b[:n], nil
	case err == nil || errors.Is(err, io.EOF):
		return nil, fmt.Errorf("%s: %w", p, io.ErrUnexpectedEOF)
	}
	return nil, err
}
