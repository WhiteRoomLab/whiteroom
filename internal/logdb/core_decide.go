//go:build linux && cgo && whiteroom_core

package logdb

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"path"
	"slices"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/core"
	"github.com/WhiteRoomLab/whiteroom/internal/logdb/vfs"
)

// The core has checked what it reads from a file, so these values fit the types of the engine; if one does not, the
// core and the engine mean something else by it.
func fromCore64(u uint64) int64 {
	v, ok := toInt64(u)
	if !ok {
		driverBug("the size %d of the core is no int64", u)
	}
	return v
}

func fromCoreInt(u uint64) int {
	v, ok := toInt(u)
	if !ok {
		driverBug("the count %d of the core is no int", u)
	}
	return v
}

func fromCoreByte(u uint32) byte {
	if u > math.MaxUint8 {
		driverBug("the code %d of the core is no byte", u)
	}
	return byte(u)
}

func fromCore32(u uint64) uint32 {
	if u > math.MaxUint32 {
		driverBug("the number %d of the core is no 32-bit number", u)
	}
	return uint32(u)
}

// coreWhy returns the text of the failure of the core, or "" if there is none.
func coreWhy(f *core.Failure, b []byte) string {
	if f == nil {
		return ""
	}
	if f.Kind != core.KindCorrupt {
		return fmt.Sprintf("failure of the kind %d", f.Kind)
	}
	return f.Reason(b)
}

func coreHead(h *headSlot) *core.HeadSlot {
	if h == nil {
		return nil
	}
	return &core.HeadSlot{
		Version: h.version, Counter: h.counter, Gen: uint64(h.gen), Seg: uint64(h.seg), EndOff: nonNeg(int64(h.end)),
		Seq: uint64(h.seq), RecCRC: h.crc,
	}
}

func coreCkpHeader(h ckpHeader) *core.CkpHeader {
	return &core.CkpHeader{
		Version: h.version, RecCRC: h.recCRC, Gen: uint64(h.gen), Seq: uint64(h.seq), Seg: uint64(h.seg), Off: nonNeg(int64(h.off)),
		BodyLen: nonNeg(h.bodyLen), BodyCRC: h.bodyCRC,
	}
}

// appendCoreOps appends to ops the ops of the descriptors ds of the cursor of the core, in the body that it was read
// from, writing each op where it stays.
func appendCoreOps(body []byte, ops []op, ds []core.Op) []op {
	ops = slices.Grow(ops, len(ds))
	at := len(ops)
	ops = ops[:at+len(ds)]
	for i := range ds {
		fillCoreOp(body, &ops[at+i], &ds[i])
	}
	return ops
}

// appendCoreDescs is appendCoreOps for the descriptors that the core wrote with the event of a record.
func appendCoreDescs(body []byte, ops []op, ds []core.OpDesc) []op {
	ops = slices.Grow(ops, len(ds))
	at := len(ops)
	ops = ops[:at+len(ds)]
	for i := range ds {
		d := &ds[i]
		fillCoreOp(body, &ops[at+i], &core.Op{
			Code: fromCoreByte(d.Code), Table: fromCore32(d.Table), KeyOff: d.KeyOff, KeyLen: d.KeyLen, ValueOff: d.ValueOff,
			ValueLen: d.ValueLen, HashOff: d.HashOff, Size: d.Size, Number: d.Number, Seq: d.Seq,
		})
	}
	return ops
}

func fillCoreOp(body []byte, o *op, d *core.Op) {
	*o = op{code: opCode(d.Code), table: d.Table, size: fromCore64(d.Size), number: d.Number, seq: seqNum(d.Seq)}
	switch o.code { //nolint:exhaustive // the codes that have a key
	case opPut, opDelete:
		o.key = string(body[d.KeyOff : d.KeyOff+d.KeyLen])
	}
	switch o.code { //nolint:exhaustive // the codes that have a value
	case opPut, opInline, opEvent:
		o.value, o.valueOff = body[d.ValueOff:d.ValueOff+d.ValueLen], fromCoreInt(d.ValueOff)
	}
	switch o.code { //nolint:exhaustive // the codes that have a hash
	case opInline, opFile:
		copy(o.hash[:], body[d.HashOff:d.HashOff+32])
	}
}

// coreRecord makes the record that the core has handed out, with the ops that its cursor reads in the body. s is the
// cursor and the buffer for the descriptors that it fills; the caller reuses it for the next record.
func coreRecord(body []byte, ev core.Event, s *bodyScratch) (record, error) {
	return coreRecordOps(body, coreRecordHead(ev), s)
}

// coreRecordHead makes the record of an event of the core, without its ops.
func coreRecordHead(ev core.Event) record {
	return record{typ: recType(ev.Typ), seq: seqNum(ev.Seq), part: ev.Part, end: baseEnd{
		parts: ev.Ends.Parts, keys: ev.Ends.Keys, objects: ev.Ends.Objects, events: ev.Ends.Events, nextEvent: ev.Ends.NextEvent,
	}}
}

// coreRecordOps adds to rec, whose header is known, the ops that the cursor of the core reads in its body.
func coreRecordOps(body []byte, rec record, s *bodyScratch) (record, error) {
	info, f := s.cur.Begin(body)
	if f != nil {
		return rec, fmt.Errorf("core: the cursor refuses the body of a record that was handed out: %s", coreWhy(f, body))
	}
	if info.OpCount > 0 {
		rec.ops = make([]op, 0, min(info.OpCount, uint64(len(body))/3))
	}
	for s.cur.Left() > 0 {
		n, f := s.cur.Next(body, s.ops[:])
		rec.ops = appendCoreOps(body, rec.ops, s.ops[:n])
		if f != nil || n == 0 {
			return rec, fmt.Errorf("core: the cursor of a body that was handed out ends: %s", coreWhy(f, body))
		}
	}
	return rec, nil
}

// coreDecodeCheckpoint is decodeCheckpoint with the cursor of the core: the state of the body of a checkpoint whose
// header is h, with nodes of own, or why not.
func coreDecodeCheckpoint(h ckpHeader, body []byte, own *owner) (*state, string) {
	cur, head, f := core.BeginCheckpoint(body)
	if f != nil {
		return nil, coreWhy(f, body)
	}
	st := &state{gen: h.gen, seq: h.seq, seg: h.seg, off: h.off, lastCRC: h.recCRC, tables: tableMap{},
		nextEvent: head.NextEvent, events: head.Events}
	var (
		table uint32
		keys  []string
		vals  [][]byte
		hash  []string
		locs  []objLoc
	)
	flush := func() string {
		if table == 0 {
			return ""
		}
		m, err := fromSorted(own, keys, vals)
		if err != nil {
			return err.Error()
		}
		st.tables[table] = m
		table, keys, vals = 0, nil, nil
		return ""
	}
	items := make([]core.CkpItem, core.CkpBatch)
	for {
		n, done, f := cur.Next(coreParams(), uint64(h.seg), body, items)
		for _, it := range items[:n] {
			switch it.Kind {
			case core.CkpTable:
				if why := flush(); why != "" {
					return nil, why
				}
				table = fromCore32(it.ID)
				size := fromCoreInt(min(it.Count, uint64(len(body))/3)) // a key has at least 3 bytes
				keys, vals = make([]string, 0, size), make([][]byte, 0, size)
			case core.CkpEntry:
				keys = append(keys, string(body[it.KeyOff:it.KeyOff+it.KeyLen]))
				vals = append(vals, clone(body[it.ValOff:it.ValOff+it.ValLen]))
			case core.CkpObjects:
				if why := flush(); why != "" {
					return nil, why
				}
				size := fromCoreInt(min(it.Count, uint64(len(body))/34)) // an object has at least 34 bytes
				hash, locs = make([]string, 0, size), make([]objLoc, 0, size)
			case core.CkpObject:
				hash = append(hash, string(body[it.HashOff:it.HashOff+32]))
				loc := objLoc{placement: objPlace(fromCoreByte(it.Placement)), size: fromCore64(it.Size)}
				if it.Placement == core.PlaceInline {
					loc.seg, loc.off = segNum(it.Seg), segOff(fromCore64(it.Off))
				}
				locs = append(locs, loc)
			}
		}
		if f != nil {
			return nil, coreWhy(f, body)
		}
		if done {
			break
		}
	}
	objects, err := fromSorted(own, hash, locs)
	if err != nil {
		return nil, err.Error()
	}
	st.objects = objects
	return st, ""
}

// coreReadCheckpoint is readCheckpoint with the decoders of the core.
func coreReadCheckpoint(fsys vfs.FS) (*checkpoint, string, error) {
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
	ch, f := core.CheckCheckpoint(coreParams(), b)
	switch {
	case f != nil && f.Kind == core.KindVersion:
		return nil, "", &VersionError{Path: p, Version: f.Version(), Known: currentVersion()}
	case f != nil:
		return nil, "damaged: " + coreWhy(f, b), nil
	}
	h := ckpOfCore(ch)
	own := new(owner)
	st, reason := coreDecodeCheckpoint(h, b[ckpHeaderSize:], own)
	if reason != "" {
		return nil, "damaged: " + reason, nil
	}
	return &checkpoint{path: p, h: h, st: st, own: own}, "", nil
}

// coreFailure makes the error that the engine returns for the failure of an event of the core.
func coreFailure(fsys vfs.FS, ev core.Event) error {
	var p string
	switch ev.Path {
	case core.PathSegment:
		p = path.Join(fsys.Name(), segName(genNum(ev.Gen), segNum(ev.Seg)))
	case core.PathCheckpoint:
		p = path.Join(fsys.Name(), "checkpoint")
	case core.PathHead:
		p = path.Join(fsys.Name(), "head")
	case core.PathLog:
		p = path.Join(fsys.Name(), "log")
	case core.PathNone:
		return fmt.Errorf("core: a failure that names no file: %+v", ev.Fail)
	}
	f := ev.Fail
	if f.Kind == core.KindVersion {
		return &VersionError{Path: p, Version: f.Version(), Known: currentVersion()}
	}
	reason := f.Reason(nil)
	if f.Code == core.ReasonNotInLog {
		reason = fmt.Sprintf("the log does not have sequence %d at %s offset %d", f.Args[0],
			path.Join(fsys.Name(), segName(genNum(f.Args[1]), segNum(f.Args[2]))), f.Args[3])
	}
	return &CorruptError{Path: p, Offset: f.Offset, Reason: reason}
}

// coreOpsStart is how many descriptors of ops a decision makes room for at first, and coreOpsMax is the most that the
// room grows to (at least twice, for a record that has more); the ops of a record that has more than that are read by
// the cursor. They are vars so that tests can lower them.
var (
	coreOpsStart = 256
	coreOpsMax   = 1 << 16
)

// coreDecide is decide with the decisions of the core: it lists log/, reads the files and applies the records, and the
// core decides which generation, where the log ends and what is damage.
func coreDecide(fsys vfs.FS, read readFunc) (*recovery, error) {
	ck, why, err := coreReadCheckpoint(fsys)
	if err != nil {
		return nil, err
	}
	segs, err := listSegments(fsys)
	if err != nil {
		return nil, err
	}
	names := make([]core.SegName, len(segs))
	for i, s := range segs {
		names[i] = core.SegName{Gen: uint64(s.gen), Index: uint64(s.index)}
	}
	var ckh *core.CkpHeader
	if ck != nil {
		ckh = coreCkpHeader(ck.h)
	}
	dec := core.BeginDecision(coreParams(), ckh, names)
	room := coreOpsStart
	dec.SetOpsCap(room)
	r := &recovery{cut: -1, info: RecoveryInfo{Checkpoint: why, TruncatedAt: -1}, read: read}
	scratch := new(bodyScratch)
	var (
		buf    []byte
		absent bool
		st     *state
		own    *owner
		seg    *segment
		gen    genNum
	)
	for {
		ev := dec.Next(buf, absent)
		switch ev.Kind {
		case core.EventRead:
			gen = genNum(ev.Gen)
			s := segFile{name: segName(gen, segNum(ev.Seg)), gen: gen, index: segNum(ev.Seg)}
			absent = false
			if ev.HeadRead {
				b, err := readPrefix(fsys, s.name, segHeaderSize)
				switch {
				case errors.Is(err, fs.ErrNotExist), errors.Is(err, io.ErrUnexpectedEOF):
					b, absent = nil, true
				case err != nil:
					return nil, err
				}
				buf = b
				continue
			}
			b, err := read(s, 0, segOff(ev.ReadTo))
			if err != nil {
				return nil, err
			}
			buf = b
		case core.EventGeneration:
			gen = genNum(ev.Gen)
			st = &state{gen: gen, seg: 1, end: segHeaderSize, tables: tableMap{}, nextEvent: 1}
			own = new(owner)
		case core.EventFromCheckpoint:
			gen = genNum(ev.Gen)
			st, own = ck.st, ck.own
			st.end = segOff(ev.Pos)
			for i := segNum(1); i < segNum(ev.Seg); i++ {
				info, err := lstatEntry(fsys, segName(gen, i), false)
				if err != nil {
					return nil, err
				}
				st.logBytes += info.Size()
			}
			r.ckp, r.ckpLog = ckpMark{gen: ck.h.gen, seq: ck.h.seq}, st.logBytes+int64(st.end)
		case core.EventRecord:
			body := buf[ev.Pos+8 : ev.Pos+8+ev.BodyLen]
			var rec record
			if ds, n, ok := dec.RecordOps(); ok {
				rec = coreRecordHead(ev)
				if n > 0 {
					rec.ops = appendCoreDescs(body, make([]op, 0, min(n, uint64(len(body))/3)), ds)
				}
			} else {
				var err error
				if rec, err = coreRecord(body, ev, scratch); err != nil {
					return nil, err
				}
				if m, ok := toInt(n); ok && m <= coreOpsMax {
					room = min(max(m, 2*room), coreOpsMax)
					dec.SetOpsCap(room)
				}
			}
			off := segOff(ev.Pos)
			if reason := st.applyRecord(own, &rec, segNum(ev.Seg), off); reason != "" {
				return nil, &CorruptError{Path: path.Join(fsys.Name(), segName(gen, segNum(ev.Seg))), Offset: int64(off), Reason: reason}
			}
			st.seq, st.seg, st.off, st.lastCRC = rec.seq, segNum(ev.Seg), off, ev.Crc
			st.end = off + segOff(ev.FrameLen)
		case core.EventSegmentEnd:
			seg = &segment{name: segName(gen, segNum(ev.Seg)), version: ev.Version, gen: gen, index: segNum(ev.Seg),
				firstSeq: seqNum(ev.FirstSeq), salt: ev.Salt, end: segOff(ev.Pos), records: fromCoreInt(ev.Records)}
			st.logBytes += int64(seg.end)
		case core.EventIgnored:
			r.info.IgnoredGenerations = append(r.info.IgnoredGenerations, ev.Gen)
		case core.EventDone:
			r.st, r.seg, r.cut = st, seg, segOff(ev.Cut)
			r.info.TruncatedAt, r.info.Replayed = ev.Cut, fromCoreInt(ev.Records)
			if ev.Remove > 0 {
				r.remove = segName(gen, segNum(ev.Remove))
				r.info.RemovedSegment = path.Join(fsys.Name(), r.remove)
			}
			switch ev.Ckp {
			case core.CkpUsed:
				r.info.Checkpoint = "used"
			case core.CkpStale:
				r.info.Checkpoint = "stale"
			case core.CkpAsRead:
			}
			slices.Reverse(r.info.IgnoredGenerations)
			r.st.segments = r.seg.index.count()
			r.info.Generation, r.info.Seq = uint64(r.st.gen), uint64(r.st.seq)
			return r, nil
		case core.EventFail:
			return nil, coreFailure(fsys, ev)
		}
	}
}

func ckpOfCore(h core.CkpHeader) ckpHeader {
	return ckpHeader{
		version: h.Version, gen: genNum(h.Gen), seq: seqNum(h.Seq), seg: segNum(h.Seg), off: segOff(fromCore64(h.Off)),
		recCRC: h.RecCRC, bodyLen: fromCore64(h.BodyLen), bodyCRC: h.BodyCRC,
	}
}
