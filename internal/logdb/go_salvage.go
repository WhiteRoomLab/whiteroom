package logdb

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"math"
	"path"
	"slices"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/vfs"
)

// scanGeneration reads the segments of g, which has no segment if only the checkpoint ck names it, and the state that a
// repair would keep of it. A refusal that depends on g being the one kept is in the scan, not returned.
func scanGeneration(ctx context.Context, fsys vfs.FS, g generation, ck *checkpoint) (*genResult, error) {
	named := ck != nil && ck.h.gen == g.gen
	res := &genResult{}
	var n int
	if named {
		var err error
		if res.useCk, n, err = checkpointFit(ctx, fsys, g, ck); err != nil {
			return nil, err
		}
		res.paired = res.useCk && n > 0
	}
	st := &state{gen: g.gen, seg: 1, end: segHeaderSize, tables: tableMap{}, nextEvent: 1}
	sc := &logScan{gen: g.gen, dir: path.Join(fsys.Name(), "log"), q: salvageSeq{gen: g.gen, base: g.gen > 1},
		useCk: res.useCk, segs: map[segNum]segMeta{}}
	if res.useCk {
		*st = *ck.st
		st.end = ck.h.off + segOff(n)
		sc.ckSeq, sc.ckNext = ck.h.seq, ck.st.nextEvent
	}
	count := 0
	sc.apply = func(rec *record, index segNum, off segOff, n int, crc uint32) string {
		if count++; count%1024 == 0 {
			if sc.stop = ctx.Err(); sc.stop != nil {
				return ""
			}
		}
		next := *st
		next.tables = maps.Clone(st.tables) // a record that fails must leave st as it was
		if reason := next.applyRecord(new(owner), rec, index, off); reason != "" {
			return reason
		}
		next.seq, next.seg, next.off, next.end, next.lastCRC = rec.seq, index, off, off+segOff(n), crc
		*st = next
		return ""
	}
	res.sc, res.st = sc, st
	maxIdx := segNum(0)
	if len(g.segs) > 0 {
		maxIdx = g.segs[len(g.segs)-1].index
	}
	if res.useCk {
		maxIdx = max(maxIdx, ck.h.seg)
	}
	missing := uint64(0)
	next, i := segNum(1), 0
	for next <= maxIdx {
		if i < len(g.segs) && g.segs[i].index == next {
			if err := sc.readSegment(ctx, fsys, g.segs[i], next == maxIdx); err != nil {
				return nil, err
			}
			i++
			next++
			continue
		}
		end := maxIdx
		if i < len(g.segs) {
			end = g.segs[i].index - 1
		}
		if missing += uint64(end-next) + 1; missing > maxMissingSegments {
			return nil, corruptFile(sc.dir, "too many missing segments")
		}
		for ; next <= end; next++ {
			sc.gap(path.Join(fsys.Name(), segName(g.gen, next)), -1, 0, "missing segment")
		}
	}
	sc.finish()
	res.complete = g.gen == 1 || named || sc.sawEnd
	return res, nil
}

// readSegment reads the segment s, the last one of its generation if last, and scans it.
func (sc *logScan) readSegment(ctx context.Context, fsys vfs.FS, s segFile, last bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b, err := readRange(fsys, s.name, 0, -1, false)
	if err != nil {
		return err
	}
	p := path.Join(fsys.Name(), s.name)
	h, rescued, err := decodeHeader(p, b, sc.gen, s.index)
	var ve *VersionError
	var ce *CorruptError
	switch {
	case errors.As(err, &ve):
		return err
	case errors.As(err, &ce):
		// A crash while the segment was begun: no record was in it.
		if last && allZero(b[min(len(b), segHeaderSize):]) && (s.index > 1 || sc.q.base) {
			sc.tornSeg = s.name
			return nil
		}
		sc.gap(p, 0, int64(len(b)), ce.Reason)
		return nil
	case err != nil:
		return err
	case rescued:
		sc.addSpan(p, 0, segHeaderSize, "bad header CRC", false)
	case s.index == 1 && sc.q.base && sc.q.seq == 0:
		sc.q.seq = h.firstSeq
	}
	sc.segs[s.index] = segMeta{name: s.name, salt: h.salt}
	sc.scanBytes(s.index, p, b, h, last)
	return sc.stop
}

// decodeHeader is parseSegHeader that also reads a header whose CRC fails with the salt that it has, if the first frame
// of the segment verifies with it: rescued is then true, and only the salt is known.
func decodeHeader(p string, b []byte, gen genNum, index segNum) (h segHeader, rescued bool, err error) {
	h, err = parseSegHeader(p, b, gen, index)
	var ce *CorruptError
	if err == nil || !errors.As(err, &ce) || ce.Reason != "bad header CRC" {
		return h, false, err
	}
	salt := binary.LittleEndian.Uint64(b[40:])
	if _, _, _, _, reason := readFrame(b[segHeaderSize:], salt); reason == "" {
		return segHeader{version: binary.LittleEndian.Uint32(b[8:]), gen: gen, index: index, salt: salt}, true, nil
	}
	return segHeader{}, false, err
}

// checkpointFit says whether the checkpoint ck, of the generation g, is used, and if its record is in the log, the
// length of its frame. It is used even if its record cannot be read, or its segment is gone: its file is valid, and it
// proves that the record was written. It is not used if the log has another record there, which is not that log's.
func checkpointFit(ctx context.Context, fsys vfs.FS, g generation, ck *checkpoint) (bool, int, error) {
	h := ck.h
	i := slices.IndexFunc(g.segs, func(s segFile) bool { return s.index == h.seg })
	if i < 0 {
		return true, 0, nil
	}
	if err := ctx.Err(); err != nil {
		return false, 0, err
	}
	b, err := readRange(fsys, g.segs[i].name, 0, -1, false)
	if err != nil {
		return false, 0, err
	}
	sh, rescued, err := decodeHeader(path.Join(fsys.Name(), g.segs[i].name), b, g.gen, h.seg)
	var ve *VersionError
	switch {
	case errors.As(err, &ve):
		return false, 0, err
	case err != nil:
		return true, 0, nil
	case !rescued && (sh.firstSeq > h.seq || h.off == segHeaderSize && sh.firstSeq != h.seq):
		return false, 0, nil
	case h.off >= segOff(len(b)):
		return true, 0, nil
	}
	rec, n, _, frame, reason := readFrame(b[h.off:], sh.salt)
	switch {
	case !frame:
		return true, 0, nil
	case binary.LittleEndian.Uint32(b[h.off+4:]) != h.recCRC:
		return false, 0, nil
	case reason != "":
		return true, 0, nil // its frame is that of the checkpoint, but its body cannot be read
	case rec.seq != h.seq || rec.typ != recCommit && (h.gen == 1 || rec.typ != recBaseEnd):
		return false, 0, nil
	}
	return true, n, nil
}

// acceptable is the part of follow that the type and the sequence number tell, for the frames that findNext is to check
// the CRC of.
func (q *salvageSeq) acceptable(typ recType, seq seqNum) bool {
	switch typ {
	case recCommit:
		return seq > q.seq
	case recBase, recBaseEnd:
		return q.base && (q.seq == 0 || seq == q.seq)
	}
	return false
}

// follow says why rec cannot come after the last record, or, if it can, whether records are missing before it.
func (q *salvageSeq) follow(rec *record) (lost bool, reason string) {
	switch rec.typ {
	case recBase, recBaseEnd:
		switch {
		case !q.base && q.gen == 1:
			return false, "a base record in generation 1"
		case !q.base:
			return false, "a base record after the end of the base"
		case q.seq != 0 && rec.seq != q.seq:
			return false, fmt.Sprintf("sequence %d, want %d", rec.seq, q.seq)
		case rec.typ == recBase && rec.part < q.part:
			return false, fmt.Sprintf("base part %d, want %d", rec.part, q.part)
		case rec.typ == recBaseEnd && rec.end.parts < q.part:
			return false, fmt.Sprintf("the base of generation %d does not match its end record", q.gen)
		case rec.typ == recBase:
			return rec.part > q.part, ""
		}
		return rec.end.parts > q.part, ""
	case recCommit:
		if rec.seq <= q.seq {
			return false, fmt.Sprintf("sequence %d, want %d", rec.seq, q.seq+1)
		}
		return q.base || rec.seq > q.seq+1, ""
	}
	return false, fmt.Sprintf("unknown record type %d", rec.typ)
}

// readFrame decodes the frame at the start of b, a segment with salt: its record, the length of the frame, how many
// bytes of padding are not zero in a frame whose CRC is right (the record is then right, and the padding is damaged),
// whether the frame is valid, and, if there is no record, why. A reason with a valid frame is that of its body.
func readFrame(b []byte, salt uint64) (rec record, n, pad int, frame bool, reason string) {
	return readFrameBy(goCodec{}, b, salt)
}

// checkEvents checks the events of rec, a record that the checkpoint covers and that no state applies: they must
// follow the number last, as applying them would check, but with gaps.
func checkEvents(rec *record, last uint64) string {
	for i := range rec.ops {
		p := &rec.ops[i]
		if p.code != opEvent {
			continue
		}
		switch {
		case p.number <= last || p.number == math.MaxUint64:
			return fmt.Sprintf("event number %d, want %d or more", p.number, last+1)
		case rec.typ == recCommit && p.seq != rec.seq:
			return fmt.Sprintf("event sequence %d, want %d", p.seq, rec.seq)
		case rec.typ == recBase && (p.seq == 0 || p.seq > rec.seq):
			return fmt.Sprintf("event sequence %d, want 1 to %d", p.seq, rec.seq)
		}
		last = p.number
	}
	return ""
}

// accepts says whether rec can be the next record, and whether records are missing before it.
func (sc *logScan) accepts(rec *record) (lost bool, reason string) {
	lost, reason = sc.q.follow(rec)
	if reason == "" && sc.useCk && rec.seq <= sc.ckSeq {
		reason = checkEvents(rec, sc.lastEv)
	}
	return lost, reason
}

// findNext returns the first offset after off in b, a segment with salt, of a frame that is a record that accepts. The
// type and the sequence number are checked before the CRC, so that garbage does not cost a CRC of every length.
func (sc *logScan) findNext(b []byte, off segOff, salt uint64) segOff {
	for at := off + 8; at+8+minBody <= segOff(len(b)); at += 8 {
		if !sc.q.acceptable(recType(b[at+8]), seqNum(binary.LittleEndian.Uint64(b[at+9:]))) {
			continue
		}
		rec, _, _, _, reason := readFrame(b[at:], salt)
		if reason != "" {
			continue
		}
		if _, reason := sc.accepts(&rec); reason == "" {
			return at
		}
	}
	return -1
}

// scanBytes decides what b, the bytes of the segment index at path p whose header is h, holds: which frames are
// records, where the bytes that cannot be read begin and end (the spans), and where the first damage after the start of
// the kept state is, from which a repair keeps no commit. last is true for the last segment of the generation, which may
// end with a torn tail.
//
// It does no I/O, and needs none of the state of the store: the records are applied by sc.apply, the caller's, and a
// record that it refuses is the first damage; the records after it, which are already classified, are only counted. It
// is the part of reading the log that the core takes over (3.6 「コアの範囲」, 3.1).
func (sc *logScan) scanBytes(index segNum, p string, b []byte, h segHeader, last bool) {
	sc.endPath, sc.endOff = p, segOff(len(b))
	off := segOff(segHeaderSize)
	for off < segOff(len(b)) && sc.stop == nil {
		rec, n, pad, _, reason := readFrame(b[off:], h.salt)
		lost := false
		if reason == "" {
			lost, reason = sc.accepts(&rec)
		}
		if reason == "" {
			sc.record(index, p, off, n, pad, &rec, binary.LittleEndian.Uint32(b[off+4:]), lost)
			off += segOff(n)
			continue
		}
		switch at := sc.findNext(b, off, h.salt); {
		case at >= 0:
			sc.gap(p, int64(off), int64(at-off), reason)
			off = at
		case last && mayBeTorn(reason) && !sc.ownLost():
			// What Open cuts. A record that the checkpoint names is no torn tail: it was synced.
			if !sc.cut {
				sc.torn = &tornTail{name: path.Join("log", path.Base(p)), off: off}
			}
			return
		default:
			sc.gap(p, int64(off), int64(segOff(len(b))-off), reason)
			return
		}
	}
}
