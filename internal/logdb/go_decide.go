package logdb

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/vfs"
)

// decide reads the log and the checkpoint of the store in fsys with read, and decides, without changing a file, what
// the state is: that of the newest complete generation, the first or one whose base-end is valid. Newer ones are left
// for a compaction to remove; older ones are not read.
func decide(fsys vfs.FS, read readFunc) (*recovery, error) {
	ck, why, err := readCheckpoint(fsys)
	if err != nil {
		return nil, err
	}
	segs, err := listSegments(fsys)
	if err != nil {
		return nil, err
	}
	r := &recovery{cut: -1, info: RecoveryInfo{Checkpoint: why, TruncatedAt: -1}, read: read}
	gens := generations(segs)
	found := false
	for i := len(gens) - 1; i >= 0 && !found; i-- {
		g := gens[i]
		if ck != nil && ck.h.gen > g.gen {
			return nil, ck.incomplete()
		}
		if err := g.consecutive(fsys); err != nil {
			return nil, err
		}
		if found, err = r.recover(fsys, g, ck); err != nil {
			return nil, err
		}
		if !found {
			r.info.IgnoredGenerations = append(r.info.IgnoredGenerations, uint64(g.gen))
		}
	}
	switch {
	case !found && ck != nil:
		return nil, ck.incomplete()
	case !found:
		return nil, corruptFile(path.Join(fsys.Name(), "log"), "no complete generation")
	case ck != nil && ck.h.gen < r.st.gen:
		r.info.Checkpoint = "stale"
	case ck != nil:
		r.info.Checkpoint = "used"
	}
	slices.Reverse(r.info.IgnoredGenerations)
	if err := checkFirstSegment(fsys, r.st.gen); err != nil {
		return nil, err
	}
	r.st.segments = r.seg.index.count()
	r.info.Generation, r.info.Seq = uint64(r.st.gen), uint64(r.st.seq)
	return r, nil
}

// checkFirstSegment returns the VersionError of the header of segment 1 of the generation gen, which recovery chose, or
// nil. Damage of the header, or of the file, is for the scan and for Verify, Check and Salvage to report, but a read
// that fails fails Open, as any read does. A checkpoint lets recovery skip the segments before its own, and the version
// of segment 1 bounds the others: versions never decrease within a generation, and no object file of it is older than
// segment 1. So a version that is not read stops here, before anything is written.
func checkFirstSegment(fsys vfs.FS, gen genNum) error {
	name := segName(gen, 1)
	b, err := readPrefix(fsys, name, segHeaderSize)
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, io.ErrUnexpectedEOF):
		return nil
	case err != nil:
		return err
	}
	var ve *VersionError
	if _, err := parseSegHeader(path.Join(fsys.Name(), name), b, gen, 1); errors.As(err, &ve) {
		return err
	}
	return nil
}

// recover replays the generation g, from the checkpoint ck if it is of g and pairs with the log, and reports whether
// g is complete; then r has its state. A checkpoint of a complete generation that does not pair with it is corruption.
func (r *recovery) recover(fsys vfs.FS, g generation, ck *checkpoint) (bool, error) {
	ours := ck != nil && ck.h.gen == g.gen
	if ours {
		if paired, err := r.fromCheckpoint(fsys, g, ck); paired || err != nil {
			return paired, err
		}
		if g.gen == 1 {
			return false, ck.notInLog(fsys) // the first generation is complete
		}
	}
	st := &state{gen: g.gen, seg: 1, end: segHeaderSize, tables: tableMap{}, nextEvent: 1}
	q := newSequence(g.gen)
	sc := &scan{fsys: fsys, g: g, st: st, q: &q, own: new(owner), read: r.read}
	out, err := sc.run(0, segHeader{}, 0, nil)
	switch {
	case err != nil:
		return false, err
	case !out.complete:
		return false, nil
	case ours:
		return false, ck.notInLog(fsys)
	}
	r.use(fsys, out)
	return true, nil
}

// fromCheckpoint replays g after the record of the checkpoint ck, if the log has it there: a valid frame of a commit,
// or of a base-end, with the sequence number and the CRC that ck names. The segments before that of the record are not
// read.
func (r *recovery) fromCheckpoint(fsys vfs.FS, g generation, ck *checkpoint) (bool, error) {
	h := ck.h
	i, ok := g.at(h.seg)
	if !ok {
		return false, nil
	}
	s := g.segs[i]
	b, err := r.read(s, 0, -1)
	if err != nil {
		return false, err
	}
	sh, n, err := ck.pairs(goCodec{}, path.Join(fsys.Name(), s.name), b)
	if n == 0 || err != nil {
		return false, err
	}
	st := ck.st
	st.end = h.off + segOff(n)
	for _, prev := range g.segs[:i] {
		info, err := lstatEntry(fsys, prev.name, false)
		if err != nil {
			return false, err
		}
		st.logBytes += info.Size()
	}
	r.ckp, r.ckpLog = ckpMark{gen: h.gen, seq: h.seq}, st.logBytes+int64(st.end)
	q := sequence{gen: g.gen, seq: h.seq}
	sc := &scan{fsys: fsys, g: g, st: st, q: &q, own: ck.own, read: r.read}
	out, err := sc.run(i, sh, st.end, b[st.end:])
	if err != nil {
		return false, err
	}
	r.use(fsys, out)
	return true, nil
}

// use makes out, the scan sc of the current generation, what r has found.
func (r *recovery) use(fsys vfs.FS, out replayed) {
	r.st, r.seg, r.cut, r.info.TruncatedAt, r.info.Replayed = out.st, out.seg, out.cut, int64(out.cut), out.records
	if out.remove != "" {
		r.remove, r.info.RemovedSegment = out.remove, path.Join(fsys.Name(), out.remove)
	}
}

// scan applies the records of the generation g to st, in the order of q, with nodes of own, reading the segments with
// read. The log may end with a torn tail or a torn last segment, which it marks to be cut or removed; in the base,
// which a compaction writes before anything depends on it, such a tail leaves the generation incomplete.
type scan struct {
	fsys vfs.FS
	g    generation
	st   *state
	q    *sequence
	own  *owner
	read readFunc
}

// replayed is what a scan has found in a generation.
type replayed struct {
	complete bool     // its base, if it has one, is complete
	st       *state   // with every record that the scan has read applied
	seg      *segment // the last segment that stays
	cut      segOff   // where seg has a torn tail, or -1
	remove   string   // a torn last segment, or ""
	records  int      // applied
}

// run scans the segments of g from g.segs[i]: from its start if off is 0; else after the record that ends at off in it,
// whose header is h, with b, if not nil, the bytes of the segment from off on.
func (sc *scan) run(i int, h segHeader, off segOff, b []byte) (replayed, error) {
	out := replayed{st: sc.st, cut: -1}
	for ; i < len(sc.g.segs) && out.cut < 0 && out.remove == ""; i++ {
		if err := sc.segment(&out, i, h, off, b); err != nil {
			return out, err
		}
		off, b = 0, nil
	}
	out.complete = !sc.q.base
	return out, nil
}

// segment scans g.segs[i] from off, as run says, and adds what it has found to out.
func (sc *scan) segment(out *replayed, i int, h segHeader, off segOff, b []byte) error {
	s := sc.g.segs[i]
	st, q := sc.st, sc.q
	last := i == len(sc.g.segs)-1
	p := path.Join(sc.fsys.Name(), s.name)
	seg := &segment{name: s.name, gen: sc.g.gen, index: s.index}
	if off > segHeaderSize {
		seg.records = 1 // the record that ends at off
	}
	var err error
	switch {
	case off == 0:
		if b, err = sc.read(s, 0, -1); err != nil {
			return err
		}
		h, err = parseSegHeader(p, b, sc.g.gen, s.index)
		var ce *CorruptError
		if last && errors.As(err, &ce) && allZero(b[min(len(b), segHeaderSize):]) &&
			(s.index > 1 || q.base) {
			// A crash while the segment was begun: no record was in it.
			out.remove = s.name
			return nil
		}
		if err != nil {
			return err
		}
		if err := q.first(p, h); err != nil {
			return err
		}
		off, b = segHeaderSize, b[segHeaderSize:]
	case b == nil:
		if b, err = sc.read(s, off, -1); err != nil {
			return err
		}
	}
	seg.version, seg.firstSeq, seg.salt = h.version, h.firstSeq, h.salt
	from := off
	for off < from+segOff(len(b)) {
		fb := b[off-from:]
		body, n, reason := parseFrame(fb, h.salt)
		if reason != "" {
			if !last || !mayBeTorn(reason) {
				return &CorruptError{Path: p, Offset: int64(off), Reason: reason}
			}
			if at := findRecord(b, off-from, h.salt, q.follows); at >= 0 {
				return &CorruptError{Path: p, Offset: int64(off), Reason: fmt.Sprintf("a valid record follows at offset %d", from+at)}
			}
			out.cut = off
			break
		}
		rec, reason := parseBody(body)
		if reason == "" {
			reason = q.check(&rec)
		}
		if reason == "" {
			reason = st.applyRecord(sc.own, &rec, s.index, off)
		}
		if reason != "" {
			return &CorruptError{Path: p, Offset: int64(off), Reason: reason}
		}
		q.advance(&rec)
		st.seq, st.seg, st.off, st.lastCRC = rec.seq, s.index, off, binary.LittleEndian.Uint32(fb[4:])
		off += segOff(n)
		st.end = off
		seg.records++
		out.records++
	}
	seg.end = off
	if !last && seg.records == 0 {
		return corruptFile(p, "no records")
	}
	st.logBytes += int64(seg.end)
	out.seg = seg
	return nil
}

// mayBeTorn reports whether reason, of parseFrame, is one that a crash while the frame was written can leave. The
// others come after the CRC of the frame has verified: the record was written completely, and cutting it could lose
// a commit.
func mayBeTorn(reason string) bool {
	return reason == "truncated record" || reason == "bad record CRC" || strings.HasPrefix(reason, "bad record length ")
}

// findRecord returns the first offset after off in b, a segment with salt, of a frame whose CRC verifies and whose
// record follows accepts by its type and sequence number, or -1.
func findRecord(b []byte, off segOff, salt uint64, follows func(typ recType, seq seqNum) bool) segOff {
	for at := off + 8; at+8 <= segOff(len(b)); at += 8 {
		if _, _, reason := parseFrame(b[at:], salt); reason != "" && mayBeTorn(reason) {
			continue
		}
		if follows(recType(b[at+8]), seqNum(binary.LittleEndian.Uint64(b[at+9:]))) { // the frame is complete: its body has type and seq
			return at
		}
	}
	return -1
}

func (ck *checkpoint) incomplete() error {
	return corruptFile(ck.path, fmt.Sprintf("names generation %d, which is incomplete", ck.h.gen))
}

func (ck *checkpoint) notInLog(fsys vfs.FS) error {
	seg := path.Join(fsys.Name(), segName(ck.h.gen, ck.h.seg))
	return corruptFile(ck.path, fmt.Sprintf("the log does not have sequence %d at %s offset %d", ck.h.seq, seg, ck.h.off))
}

// readCheckpoint reads the file checkpoint of the store in fsys. If it is missing or damaged, it returns nil and why:
// "none" or "damaged: " and the reason. A crash cannot damage it, as it is renamed into place after its Sync, and the
// log has everything that it has, so a damaged checkpoint is not used. A version that is not read fails.
func readCheckpoint(fsys vfs.FS) (*checkpoint, string, error) {
	p := path.Join(fsys.Name(), "checkpoint")
	info, err := fsys.Lstat("checkpoint")
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, "none", nil
	case err != nil:
		return nil, "", entryError(p, err, false)
	}
	if err := checkType(p, info.Mode(), false); err != nil {
		return nil, "", err
	}
	b, err := readFile(fsys, "checkpoint")
	if err != nil {
		return nil, "", err
	}
	h, body, err := parseCheckpoint(p, b)
	var ce *CorruptError
	switch {
	case errors.As(err, &ce):
		return nil, "damaged: " + ce.Reason, nil
	case err != nil:
		return nil, "", err
	}
	own := new(owner)
	st, reason := decodeCheckpoint(h, body, own)
	if reason != "" {
		return nil, "damaged: " + reason, nil
	}
	return &checkpoint{path: p, h: h, st: st, own: own}, "", nil
}
