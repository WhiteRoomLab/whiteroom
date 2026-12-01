//go:build linux && cgo && whiteroom_core

package logdb

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math/rand/v2"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/core"
	"github.com/WhiteRoomLab/whiteroom/internal/logdb/simfs"
	"github.com/WhiteRoomLab/whiteroom/internal/logdb/vfs"
)

func coreHead(h *headSlot) *core.HeadSlot {
	if h == nil {
		return nil
	}
	return &core.HeadSlot{
		Version: h.version, Counter: h.counter, Gen: uint64(h.gen), Seg: uint64(h.seg), EndOff: uint64(h.end),
		Seq: uint64(h.seq), RecCRC: h.crc,
	}
}

func coreCkpHeader(h ckpHeader) *core.CkpHeader {
	return &core.CkpHeader{
		Version: h.version, RecCRC: h.recCRC, Gen: uint64(h.gen), Seq: uint64(h.seq), Seg: uint64(h.seg), Off: uint64(h.off),
		BodyLen: uint64(h.bodyLen), BodyCRC: h.bodyCRC,
	}
}

// coreOp makes the op of a descriptor of the cursor of the core, in the body that it was read from.
func coreOp(body []byte, d core.Op) op {
	o := op{code: opCode(d.Code), table: d.Table, size: int64(d.Size), number: d.Number, seq: seqNum(d.Seq)}
	switch o.code { //nolint:exhaustive // the codes that have a key
	case opPut, opDelete:
		o.key = string(body[d.KeyOff : d.KeyOff+d.KeyLen])
	}
	switch o.code { //nolint:exhaustive // the codes that have a value
	case opPut, opInline, opEvent:
		o.value, o.valueOff = body[d.ValueOff:d.ValueOff+d.ValueLen], int(d.ValueOff)
	}
	switch o.code { //nolint:exhaustive // the codes that have a hash
	case opInline, opFile:
		copy(o.hash[:], body[d.HashOff:d.HashOff+32])
	}
	return o
}

// coreRecord makes the record that the core has handed out, with the ops that its cursor reads in the body.
func coreRecord(body []byte, ev core.Event) (record, error) {
	rec := record{typ: recType(ev.Typ), seq: seqNum(ev.Seq), part: ev.Part, end: baseEnd{
		parts: ev.Ends.Parts, keys: ev.Ends.Keys, objects: ev.Ends.Objects, events: ev.Ends.Events, nextEvent: ev.Ends.NextEvent,
	}}
	cur, _, f := core.BeginOps(body)
	if f != nil {
		return rec, fmt.Errorf("core: the cursor refuses the body of a record that was handed out: %s", coreWhy(f, body))
	}
	buf := make([]core.Op, 64)
	for cur.Left() > 0 {
		n, f := cur.Next(body, buf)
		for _, d := range buf[:n] {
			rec.ops = append(rec.ops, coreOp(body, d))
		}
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
	items := make([]core.CkpItem, 64)
	for {
		n, done, f := cur.Next(coreParams(), uint64(h.seg), body, items)
		for _, it := range items[:n] {
			switch it.Kind {
			case core.CkpTable:
				if why := flush(); why != "" {
					return nil, why
				}
				table = uint32(it.ID)
			case core.CkpEntry:
				keys = append(keys, string(body[it.KeyOff:it.KeyOff+it.KeyLen]))
				vals = append(vals, clone(body[it.ValOff:it.ValOff+it.ValLen]))
			case core.CkpObjects:
				if why := flush(); why != "" {
					return nil, why
				}
			case core.CkpObject:
				hash = append(hash, string(body[it.HashOff:it.HashOff+32]))
				loc := objLoc{placement: objPlace(it.Placement), size: int64(it.Size)}
				if it.Placement == core.PlaceInline {
					loc.seg, loc.off = segNum(it.Seg), segOff(it.Off)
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

// coreDecide is decide with the decisions of the core: it lists log/, reads the files and applies the records, and the
// core decides which generation, where the log ends and what is damage.
func coreDecide(fsys vfs.FS, lim *headSlot, read readFunc) (*recovery, error) {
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
	dec := core.BeginDecision(coreParams(), ckh, coreHead(lim), names)
	r := &recovery{cut: -1, info: RecoveryInfo{Checkpoint: why, TruncatedAt: -1}, read: read, lim: lim}
	var (
		buf     []byte
		absent  bool
		st      *state
		own     *owner
		seg     *segment
		applied []segNum
		gen     genNum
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
			own, applied = new(owner), nil
		case core.EventFromCheckpoint:
			gen = genNum(ev.Gen)
			st, own, applied = ck.st, ck.own, nil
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
			rec, err := coreRecord(body, ev)
			if err != nil {
				return nil, err
			}
			off := segOff(ev.Pos)
			if reason := st.applyRecord(own, &rec, segNum(ev.Seg), off); reason != "" {
				return nil, &CorruptError{Path: path.Join(fsys.Name(), segName(gen, segNum(ev.Seg))), Offset: int64(off), Reason: reason}
			}
			st.seq, st.seg, st.off, st.lastCRC = rec.seq, segNum(ev.Seg), off, ev.Crc
			st.end = off + segOff(ev.FrameLen)
			if len(applied) == 0 || applied[len(applied)-1] != segNum(ev.Seg) {
				applied = append(applied, segNum(ev.Seg))
			}
		case core.EventSegmentEnd:
			seg = &segment{name: segName(gen, segNum(ev.Seg)), version: ev.Version, gen: gen, index: segNum(ev.Seg),
				firstSeq: seqNum(ev.FirstSeq), salt: ev.Salt, end: segOff(ev.Pos), records: int(ev.Records)}
			st.logBytes += int64(seg.end)
		case core.EventIgnored:
			r.info.IgnoredGenerations = append(r.info.IgnoredGenerations, ev.Gen)
		case core.EventDone:
			r.st, r.seg, r.cut = st, seg, segOff(ev.Cut)
			r.info.TruncatedAt, r.info.Replayed = ev.Cut, int(ev.Records)
			if ev.Remove > 0 {
				r.remove = segName(gen, segNum(ev.Remove))
				r.info.RemovedSegment = path.Join(fsys.Name(), r.remove)
			}
			if lim == nil || uint64(lim.gen) != ev.Gen {
				r.applied = applied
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

// sameRecovery says how a and b, what decide and coreDecide have found, differ, or returns "".
func sameRecovery(a, b *recovery) string {
	var diffs []string
	add := func(what string, x, y any) {
		if !reflect.DeepEqual(x, y) {
			diffs = append(diffs, fmt.Sprintf("%s: Go %+v, core %+v", what, x, y))
		}
	}
	add("info", a.info, b.info)
	add("cut", a.cut, b.cut)
	add("remove", a.remove, b.remove)
	add("ckp", a.ckp, b.ckp)
	add("ckpLog", a.ckpLog, b.ckpLog)
	add("applied", len(a.applied), len(b.applied))
	if len(a.applied) == len(b.applied) && !slices.Equal(a.applied, b.applied) {
		diffs = append(diffs, fmt.Sprintf("applied: Go %v, core %v", a.applied, b.applied))
	}
	sa, sb := *a.seg, *b.seg
	sa.f, sb.f = nil, nil
	add("seg", sa, sb)
	x, y := a.st, b.st
	add("gen", x.gen, y.gen)
	add("seq", x.seq, y.seq)
	add("seg", x.seg, y.seg)
	add("off", x.off, y.off)
	add("end", x.end, y.end)
	add("lastCRC", x.lastCRC, y.lastCRC)
	add("nextEvent", x.nextEvent, y.nextEvent)
	add("events", x.events, y.events)
	add("logBytes", x.logBytes, y.logBytes)
	add("segments", x.segments, y.segments)
	if da, db := ckpState(x), ckpState(y); !slices.Equal(da, db) {
		diffs = append(diffs, fmt.Sprintf("state: Go\n%s\ncore\n%s", strings.Join(da, "\n"), strings.Join(db, "\n")))
	}
	return strings.Join(diffs, "\n")
}

// decideTally counts how the decisions that the comparisons ran have ended, to see that the damage reaches the cases.
var decideTally = map[string]int{}

// tallyOf names how a decision ends.
func tallyOf(lim *headSlot, r *recovery, err error) string {
	mode := "writer"
	if lim != nil {
		mode = "reader"
	}
	if err != nil {
		var ce *CorruptError
		var ve *VersionError
		switch {
		case errors.As(err, &ve):
			return mode + " version"
		case errors.As(err, &ce):
			reason := ce.Reason
			if i := strings.IndexAny(reason, "0123456789"); i >= 0 {
				reason = reason[:i]
			}
			return mode + " corrupt: " + reason
		}
		return mode + " error"
	}
	out := mode + " found, checkpoint " + strings.SplitN(r.info.Checkpoint, ":", 2)[0]
	if r.cut >= 0 {
		out += ", cut"
	}
	if r.remove != "" {
		out += ", removed"
	}
	if len(r.info.IgnoredGenerations) > 0 {
		out += ", ignored"
	}
	if r.info.Generation > 1 {
		out += ", generation 2 or more"
	}
	if lim != nil && uint64(lim.gen) < r.info.Generation {
		out += ", base only"
	}
	if lim != nil && uint64(lim.gen) == r.info.Generation && r.ckp.gen != 0 {
		out += ", capped from the checkpoint"
	}
	return out
}

// logTally logs how the comparisons have ended, and checks that each of the endings in want has come up, as a part of it:
// the damage and the crash points must reach the cases that the core decides.
func logTally(t *testing.T, want ...string) {
	t.Helper()
	for _, k := range slices.Sorted(maps.Keys(decideTally)) {
		t.Logf("%7d  %s", decideTally[k], k)
	}
	for _, w := range want {
		if !slices.ContainsFunc(slices.Collect(maps.Keys(decideTally)), func(k string) bool { return strings.Contains(k, w) }) {
			t.Errorf("no decision ended with %q", w)
		}
	}
}

// compareDecide runs decide and coreDecide on the store in fsys, with the limit lim, which is a reader's head, or nil,
// and reads the files with read, and checks that they fail in the same way (the same error, of the same type) or find
// the same.
func compareDecide(t *testing.T, fsys vfs.FS, lim *headSlot, read readFunc, what string) {
	t.Helper()
	a, errA := decide(fsys, lim, read)
	b, errB := coreDecide(fsys, lim, read)
	decideTally[tallyOf(lim, a, errA)]++
	if (errA == nil) != (errB == nil) {
		t.Fatalf("%s (program %d, head %+v): decide %v (%T), the core %v (%T)", what, currentVersion(), lim, errA, errA, errB, errB)
	}
	if errA != nil {
		if reflect.TypeOf(errA) != reflect.TypeOf(errB) || errA.Error() != errB.Error() || !reflect.DeepEqual(errA, errB) {
			t.Fatalf("%s (program %d, head %+v): decide %v (%T), the core %v (%T)", what, currentVersion(), lim, errA, errA, errB, errB)
		}
		return
	}
	if d := sameRecovery(a, b); d != "" {
		t.Fatalf("%s (program %d, head %+v): the core finds something else than decide:\n%s", what, currentVersion(), lim, d)
	}
}

// storeHead returns the head of the store in fsys, or nil if it cannot be read.
func storeHead(fsys vfs.FS) *headSlot {
	f, err := fsys.Open("head")
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	s, _, err := readHead(f, path.Join(fsys.Name(), "head"))
	if err != nil {
		return nil
	}
	return &s
}

// limitsOf returns the heads that a reader may take as its limit: the store's, and others that are near it, which
// reach the other decisions: a later or an earlier record, another generation or segment, another CRC.
func limitsOf(fsys vfs.FS, rng *rand.Rand) []*headSlot {
	h := storeHead(fsys)
	if h == nil {
		return nil
	}
	out := []*headSlot{h}
	if rng == nil {
		return out
	}
	for range 2 {
		m := *h
		switch rng.IntN(7) {
		case 0:
			m.seq++
		case 1:
			if m.seq > 0 {
				m.seq--
			}
		case 2:
			m.gen++
		case 3:
			if m.gen > 1 {
				m.gen--
			}
		case 4:
			m.seg++
		case 5:
			if m.seg > 1 {
				m.seg--
			}
		case 6:
			m.crc ^= 1
			if rng.IntN(2) == 0 {
				m.end = max(segHeaderSize, m.end-8)
			}
		}
		out = append(out, &m)
	}
	return out
}

// compareDecideAll compares decide and coreDecide on the store in fsys as a writer reads it, and as a reader reads it
// with the heads that limitsOf gives, in the program that is current and in the programs 1, 2 and 3.
func compareDecideAll(t *testing.T, fsys *simfs.FS, rng *rand.Rand, what string) {
	t.Helper()
	run := func() {
		compareDecide(t, fsys, nil, func(s segFile, off, end segOff) ([]byte, error) {
			return readRange(fsys, s.name, off, end, false)
		}, what+", as a writer")
		for _, lim := range limitsOf(fsys, rng) {
			compareDecide(t, fsys, lim, func(s segFile, off, end segOff) ([]byte, error) {
				return readRange(fsys, s.name, off, end, true)
			}, what+", as a reader")
		}
	}
	run()
	eachProgram(run)
}

// damageImage damages one file of a copy of the store of img, in the ways of FuzzOpen: it overwrites bytes, cuts the
// file, replaces it, appends to it, or removes it.
func damageImage(t *testing.T, base *simfs.FS, names []string, rng *rand.Rand) (*simfs.FS, string) {
	t.Helper()
	patterns := [][]byte{{0xff}, {0}, {1}, make([]byte, 40), []byte("whrm-log\x02\x00\x00\x00"), {0xaa, 0xaa, 0xaa, 0xaa, 0xaa, 0xaa, 0xaa, 0xaa}}
	fsys := copyFS(base)
	name := names[rng.IntN(len(names))]
	b := fileData(t, fsys, name)
	at := rng.IntN(len(b) + 1)
	data := patterns[rng.IntN(len(patterns))]
	if rng.IntN(3) == 0 {
		data = make([]byte, 1+rng.IntN(60))
		for i := range data {
			data[i] = byte(rng.IntN(256))
		}
	}
	mode := rng.IntN(5)
	switch mode {
	case 0:
		b = slices.Concat(b[:at], data, b[min(len(b), at+len(data)):])
	case 1:
		b = b[:at]
	case 2:
		b = data
	case 3:
		b = slices.Concat(b, data)
	}
	if mode == 4 {
		removeFile(t, fsys, name)
	} else {
		setFile(t, fsys, name, b)
	}
	return fsys, fmt.Sprintf("%s, mode %d, offset %d, data %x", name, mode, at, data)
}

// TestCoreDecideMatrix damages the stores of the matrices of FuzzOpen and of the salvage in the ways of FuzzOpen, and
// checks that the core decides as decide does: for the writer and for a reader, in each program. 200 damages of each
// store, or 20,000 in the long mode.
func TestCoreDecideMatrix(t *testing.T) {
	images := matrixImages(t)
	iterations := 200
	if longTests() {
		iterations = 20000
	}
	clear(decideTally)
	rng := rand.New(rand.NewPCG(31, 37))
	for n := range iterations * len(images) {
		img := images[n%len(images)]
		restore := func() {}
		if img.mixed {
			restore = setFormatVersion(2)
		}
		fsys, what := damageImage(t, img.fsys, img.names, rng)
		compareDecideAll(t, fsys, rng, fmt.Sprintf("image %d, %s", n%len(images), what))
		restore()
	}
	// The stores themselves, undamaged.
	for i, img := range images {
		restore := func() {}
		if img.mixed {
			restore = setFormatVersion(2)
		}
		compareDecideAll(t, copyFS(img.fsys), rng, fmt.Sprintf("image %d undamaged", i))
		restore()
	}
	logTally(t, "writer found, checkpoint used", "writer found, checkpoint none", "writer found, checkpoint damaged",
		", cut", ", removed", "generation 2 or more", "reader found", "writer version", "reader version",
		"writer corrupt: bad record CRC", "writer corrupt: missing segment", "writer corrupt: the log does not have",
		"reader corrupt: the log does not match head", ", base only", ", capped from the checkpoint")
}

// FuzzCoreDecide damages one file of one of the stores of FuzzOpen and checks that the core decides as decide does.
func FuzzCoreDecide(f *testing.F) {
	for i := range uint8(32) {
		f.Add(i, i, uint8(0), uint32(70), []byte{0xff})
		f.Add(i, i, uint8(1), uint32(100), []byte{})
		f.Add(i, i, uint8(2), uint32(0), []byte("whrm-log\x02\x00\x00\x00"))
		f.Add(i, i, uint8(3), uint32(0), make([]byte, 40))
		f.Add(i, i, uint8(4), uint32(0), []byte{})
	}
	f.Add(uint8(3), uint8(7), uint8(1), uint32(10), []byte{})
	addVersionSeeds(f)
	f.Fuzz(func(t *testing.T, image, file, mode uint8, off uint32, data []byte) {
		base := fuzzStoreOf(t, image)
		defer forImage(image)()
		fsys := copyFS(base.fsys)
		name := base.names[int(file)%len(base.names)]
		b := fileData(t, fsys, name)
		at := int(off % uint32(len(b)+1))
		switch mode % 5 {
		case 0:
			b = slices.Concat(b[:at], data, b[min(len(b), at+len(data)):])
		case 1:
			b = b[:at]
		case 2:
			b = data
		case 3:
			b = slices.Concat(b, data)
		}
		if mode%5 == 4 {
			removeFile(t, fsys, name)
		} else {
			setFile(t, fsys, name, b)
		}
		compareDecideAll(t, fsys, rand.New(rand.NewPCG(uint64(off), uint64(len(data)))), name)
	})
}

// TestCoreDecideCrashImages runs the crash matrix, and checks that the core decides as decide does on each crash image.
func TestCoreDecideCrashImages(t *testing.T) {
	withBaseBytes(t, 400)
	subsets := matrixSize(16, 4, 256)
	clear(decideTally)
	rng := rand.New(rand.NewPCG(41, 43))
	images := 0
	for _, pl := range matrixPlacements {
		o := matrixOptions(pl.p)
		for _, sc := range matrixScenarios() {
			base, m := sc.setup(t, o)
			states := sc.states(m)
			for _, m := range states {
				_ = m.String()
			}
			ops := runClean(t, &sc, base, o, states[len(states)-1]).ops
			for k := range len(ops) + 1 {
				fsys := copyFS(base)
				fsys.CrashAt(k)
				_ = runSteps(fsys, o, sc.steps, nil)
				for _, cm := range crashModels(fsys.Pending(), subsets) {
					compareDecideAll(t, fsys.Crash(cm), rng, fmt.Sprintf("%s/%s/k=%d/%s", pl.name, sc.name, k, cm.Name))
					images++
				}
			}
		}
	}
	t.Logf("%d crash images", images)
	logTally(t, "writer found, checkpoint used", ", cut", ", removed", ", ignored", "reader found", ", base only",
		", capped from the checkpoint")
}

// TestCoreDecideCases runs the stores of generations that the tests of recovery make: a base with its end or without,
// incomplete generations, a checkpoint that pairs with the base-end, that does not, or of an older generation; torn
// tails, torn segments and gaps; with a reader's head at each record.
func TestCoreDecideCases(t *testing.T) {
	base, _ := build(t, Options{}, 3)
	part0 := appendBase(nil, 3, 0, []op{
		{code: opPut, table: 1, key: "k1", value: []byte("value 1.")},
		{code: opPut, table: 1, key: "k2", value: []byte("value 2.")},
		{code: opEvent, number: 2, seq: 1, value: []byte("kept")},
	})
	end := baseEnd{parts: 1, keys: 2, objects: 0, events: 1, nextEvent: 5}
	endF := func(fn func(e *baseEnd)) []byte {
		e := end
		if fn != nil {
			fn(&e)
		}
		return appendBaseEnd(nil, 3, e)
	}
	commit4 := appendCommit(nil, 4, []op{{code: opPut, table: 1, key: "k4", value: []byte("v")}})
	commit5 := appendCommit(nil, 5, []op{{code: opPut, table: 1, key: "k5", value: []byte("w")}})
	commit := func(seq seqNum) []byte {
		return appendCommit(nil, seq, []op{{code: opPut, table: 1, key: "c", value: []byte{byte(seq)}}})
	}
	g21, g22 := segName(2, 1), segName(2, 2)
	hole := func(fsys *simfs.FS, bodies ...[]byte) {
		b, salt := genSeg(2, 1, 3)
		b = append(b, make([]byte, frameLen(len(part0)))...)
		for _, body := range bodies {
			b = appendFrame(b, salt, body)
		}
		setFile(t, fsys, g21, b)
	}
	ckpAt := func(fsys *simfs.FS, gen genNum, seq seqNum, seg segNum, off int64, crc uint32) {
		setFile(t, fsys, "checkpoint", rawCkp(ckpHeader{gen: gen, seq: seq, seg: seg, off: segOff(off), recCRC: crc}, uv(1, 0, 0, 0)))
	}
	cases := []struct {
		name string
		make func(fsys *simfs.FS)
	}{
		{"complete", func(fsys *simfs.FS) { writeSeg(t, fsys, 2, 1, 3, part0, endF(nil), commit4) }},
		{"complete, two segments", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0)
			writeSeg(t, fsys, 2, 2, 3, endF(nil), commit4)
		}},
		{"the checkpoint of the base-end", func(fsys *simfs.FS) {
			offs := writeSeg(t, fsys, 2, 1, 3, part0, endF(nil), commit4)
			ckpAt(fsys, 2, 3, 1, offs[1], crcAt(t, fsys, g21, offs[1]))
		}},
		{"the checkpoint of a commit", func(fsys *simfs.FS) {
			offs := writeSeg(t, fsys, 2, 1, 3, part0, endF(nil), commit4, commit5)
			ckpAt(fsys, 2, 4, 1, offs[2], crcAt(t, fsys, g21, offs[2]))
		}},
		{"the checkpoint of a commit of a later segment", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0, endF(nil))
			offs := writeSeg(t, fsys, 2, 2, 4, commit4, commit5)
			ckpAt(fsys, 2, 4, 2, offs[0], crcAt(t, fsys, g22, offs[0]))
		}},
		{"a checkpoint with another CRC", func(fsys *simfs.FS) {
			offs := writeSeg(t, fsys, 2, 1, 3, part0, endF(nil), commit4)
			ckpAt(fsys, 2, 4, 1, offs[2], crcAt(t, fsys, g21, offs[2])+1)
		}},
		{"a checkpoint at the first record of a segment that names an earlier sequence", func(fsys *simfs.FS) {
			offs := writeSeg(t, fsys, 2, 1, 3, commit4)
			ckpAt(fsys, 2, 4, 1, offs[0], crcAt(t, fsys, g21, offs[0]))
		}},
		{"a checkpoint that names another sequence than its record", func(fsys *simfs.FS) {
			offs := writeSeg(t, fsys, 2, 1, 3, part0, endF(nil), commit4)
			ckpAt(fsys, 2, 5, 1, offs[2], crcAt(t, fsys, g21, offs[2]))
		}},
		{"a base record in generation 1", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 1, 1, 1, appendCommit(nil, 1, nil), appendBase(nil, 2, 0, nil))
		}},
		{"a base-end in generation 1", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 1, 1, 1, appendCommit(nil, 1, nil), appendBaseEnd(nil, 2, end))
		}},
		{"a base part twice", func(fsys *simfs.FS) { writeSeg(t, fsys, 2, 1, 3, part0, part0, endF(nil)) }},
		{"a record again after a lost one", func(fsys *simfs.FS) {
			b, salt := genSeg(2, 1, 3)
			for _, body := range [][]byte{part0, endF(nil), commit4} {
				b = appendFrame(b, salt, body)
			}
			b = append(b, make([]byte, frameLen(len(commit5)))...)
			setFile(t, fsys, g21, appendFrame(b, salt, commit4))
		}},
		{"a record with bytes after its body after a lost one", func(fsys *simfs.FS) {
			b, salt := genSeg(2, 1, 3)
			for _, body := range [][]byte{part0, endF(nil)} {
				b = appendFrame(b, salt, body)
			}
			b = append(b, make([]byte, frameLen(len(commit4)))...)
			at := len(b)
			b = appendFrame(b, salt, commit5)
			b[at+8+len(commit5)] = 1 // the padding of the frame, which its CRC does not cover
			setFile(t, fsys, g21, b)
		}},
		{"a checkpoint of a base record", func(fsys *simfs.FS) {
			offs := writeSeg(t, fsys, 2, 1, 3, part0, endF(nil), commit4)
			ckpAt(fsys, 2, 3, 1, offs[0], crcAt(t, fsys, g21, offs[0]))
		}},
		{"a checkpoint of a segment that is not there", func(fsys *simfs.FS) {
			offs := writeSeg(t, fsys, 2, 1, 3, part0, endF(nil), commit4)
			ckpAt(fsys, 2, 4, 3, offs[2], 0)
		}},
		{"a checkpoint of generation 1", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0, endF(nil), commit4)
			closeDB(t, reopen(t, copyFS(fsys), Options{}))
		}},
		{"stale", func(fsys *simfs.FS) {
			db := reopen(t, fsys, Options{})
			closeDB(t, db)
			writeSeg(t, fsys, 2, 1, 3, part0, endF(nil))
		}},
		{"no base-end", func(fsys *simfs.FS) { writeSeg(t, fsys, 2, 1, 3, part0) }},
		{"a header only", func(fsys *simfs.FS) { writeSeg(t, fsys, 2, 1, 3) }},
		{"a torn base-end", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0, endF(nil))
			b := fileData(t, fsys, g21)
			setFile(t, fsys, g21, b[:len(b)-5])
		}},
		{"a torn header", func(fsys *simfs.FS) {
			b, _ := genSeg(2, 1, 3)
			setFile(t, fsys, g21, b[:30])
		}},
		{"zeros", func(fsys *simfs.FS) { setFile(t, fsys, g21, make([]byte, 200)) }},
		{"a torn second segment", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0, endF(nil))
			b, _ := genSeg(2, 2, 3)
			setFile(t, fsys, g22, b[:40])
		}},
		{"a second segment of zeros", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0, endF(nil))
			setFile(t, fsys, g22, make([]byte, 64))
		}},
		{"a torn commit", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0, endF(nil), commit4)
			b := fileData(t, fsys, g21)
			setFile(t, fsys, g21, b[:len(b)-3])
		}},
		{"two incomplete generations", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0)
			writeSeg(t, fsys, 3, 1, 3, part0)
		}},
		{"a complete generation after an incomplete one", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0, endF(nil))
			writeSeg(t, fsys, 3, 1, 3, part0)
		}},
		{"a gap in a newer generation", func(fsys *simfs.FS) { writeSeg(t, fsys, 2, 2, 3, part0, endF(nil)) }},
		{"a gap in a segment of the base", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0)
			writeSeg(t, fsys, 2, 3, 3, endF(nil))
		}},
		{"a base part missing", func(fsys *simfs.FS) { writeSeg(t, fsys, 2, 1, 3, part0, appendBase(nil, 3, 2, nil), endF(nil)) }},
		{"a base-end with another count", func(fsys *simfs.FS) { writeSeg(t, fsys, 2, 1, 3, part0, endF(func(e *baseEnd) { e.keys = 4 })) }},
		{"a base-end with another count of parts", func(fsys *simfs.FS) { writeSeg(t, fsys, 2, 1, 3, part0, endF(func(e *baseEnd) { e.parts = 2 })) }},
		{"a commit before the end of the base", func(fsys *simfs.FS) { writeSeg(t, fsys, 2, 1, 3, part0, commit4) }},
		{"a base record after the end of the base", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0, endF(nil), appendBase(nil, 4, 1, nil))
		}},
		{"a base record of another sequence number", func(fsys *simfs.FS) { writeSeg(t, fsys, 2, 1, 3, part0, appendBase(nil, 2, 1, nil)) }},
		{"a commit of another sequence number", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0, endF(nil), appendCommit(nil, 6, nil))
		}},
		{"a delete in the base", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, appendBase(nil, 3, 0, []op{{code: opDelete, table: 1, key: "k1"}}))
		}},
		{"a second segment that does not continue the base", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0)
			writeSeg(t, fsys, 2, 2, 4, endF(nil))
		}},
		{"a damaged record before the last segment", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0)
			b := fileData(t, fsys, g21)
			b[segHeaderSize+20] ^= 1
			setFile(t, fsys, g21, b)
			writeSeg(t, fsys, 2, 2, 3, endF(nil))
		}},
		{"a segment before the last without a record", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3)
			writeSeg(t, fsys, 2, 2, 3, part0, endF(nil))
		}},
		{"a base-end after a lost record", func(fsys *simfs.FS) { hole(fsys, endF(nil)) }},
		{"a commit after a lost record", func(fsys *simfs.FS) { hole(fsys, commit4) }},
		{"a base record after a lost one", func(fsys *simfs.FS) { hole(fsys, appendBase(nil, 3, 1, nil)) }},
		{"a checkpoint of an incomplete generation", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0)
			ckpAt(fsys, 2, 3, 1, segHeaderSize, crcAt(t, fsys, g21, segHeaderSize))
		}},
		{"a checkpoint of a generation without segments", func(fsys *simfs.FS) { ckpAt(fsys, 3, 3, 1, segHeaderSize, 0) }},
		{"no complete generation", func(fsys *simfs.FS) {
			removeFile(t, fsys, seg1)
			writeSeg(t, fsys, 2, 1, 3, part0)
		}},
		{"a newer version", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0, endF(nil), commit4)
			b := fileData(t, fsys, g21)
			copy(b[8:], []byte{9, 0, 0, 0})
			setFile(t, fsys, g21, signed(b, 0))
		}},
		{"a checkpoint in a segment whose header names a later first sequence", func(fsys *simfs.FS) {
			offs := writeSeg(t, fsys, 1, 2, 9, commit4, commit5)
			ckpAt(fsys, 1, 5, 2, offs[1], crcAt(t, fsys, segName(1, 2), offs[1]))
		}},
		{"a checkpoint of a base-end in generation 1", func(fsys *simfs.FS) {
			removeFile(t, fsys, seg1)
			offs := writeSeg(t, fsys, 1, 1, 1, commit(1), appendBaseEnd(nil, 2, end), commit(3))
			ckpAt(fsys, 1, 2, 1, offs[1], crcAt(t, fsys, seg1, offs[1]))
		}},
		{"a checkpoint beyond a gap of a newer generation", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0)
			offs := writeSeg(t, fsys, 2, 3, 3, endF(nil))
			writeSeg(t, fsys, 2, 4, 4, commit4, commit5)
			ckpAt(fsys, 2, 3, 3, offs[0], crcAt(t, fsys, segName(2, 3), offs[0]))
		}},
		{"a checkpoint beyond a gap of a newer generation whose base ends before it", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0, endF(nil))
			offs := writeSeg(t, fsys, 2, 3, 4, commit4)
			writeSeg(t, fsys, 2, 4, 5, commit5, commit(6))
			ckpAt(fsys, 2, 4, 3, offs[0], crcAt(t, fsys, segName(2, 3), offs[0]))
		}},
		{"a short segment 1 of an unread version, which a checkpoint skips", func(fsys *simfs.FS) {
			setFile(t, fsys, seg1, append(append([]byte(segMagic), 9, 0, 0, 0), make([]byte, 8)...))
			offs := writeSeg(t, fsys, 1, 2, 4, commit4, commit5)
			ckpAt(fsys, 1, 4, 2, offs[0], crcAt(t, fsys, segName(1, 2), offs[0]))
		}},
		{"a short segment 1 of a read version, which a checkpoint skips", func(fsys *simfs.FS) {
			setFile(t, fsys, seg1, append(append([]byte(segMagic), byte(currentVersion()), 0, 0, 0), make([]byte, 8)...))
			offs := writeSeg(t, fsys, 1, 2, 4, commit4, commit5)
			ckpAt(fsys, 1, 4, 2, offs[0], crcAt(t, fsys, segName(1, 2), offs[0]))
		}},
		{"a base record of another sequence and part", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0, appendBase(nil, 2, 5, nil))
		}},
		{"a base record of another sequence after the end", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0, endF(nil), appendBase(nil, 7, 1, nil))
		}},
		{"a base record of another sequence in generation 1", func(fsys *simfs.FS) {
			removeFile(t, fsys, seg1)
			writeSeg(t, fsys, 1, 1, 1, commit(1), appendBase(nil, 5, 0, nil))
		}},
		{"a torn new segment of an unread version", func(fsys *simfs.FS) {
			b := make([]byte, 200)
			copy(b, segMagic)
			copy(b[8:], []byte{9, 0, 0, 0})
			setFile(t, fsys, segName(1, 2), b)
		}},
		{"a torn new segment of a read version", func(fsys *simfs.FS) {
			b := make([]byte, 200)
			copy(b, segMagic)
			copy(b[8:], []byte{byte(currentVersion()), 0, 0, 0})
			setFile(t, fsys, segName(1, 2), b)
		}},
		{"the only segment of generation 1, torn in its header", func(fsys *simfs.FS) {
			setFile(t, fsys, seg1, fileData(t, fsys, seg1)[:30])
		}},
		{"the only segment of generation 1, zeros", func(fsys *simfs.FS) {
			setFile(t, fsys, seg1, make([]byte, 200))
		}},
		{"the last record of the last segment with nonzero padding", func(fsys *simfs.FS) {
			b := fileData(t, fsys, seg1)
			b[len(b)-1] = 1
			setFile(t, fsys, seg1, b)
		}},
		{"a valid record 8 bytes after a frame of a bad length", func(fsys *simfs.FS) {
			b, salt := genSeg(1, 1, 1)
			b = appendFrame(b, salt, commit(1))
			b = appendFrame(b, salt, commit(2))
			b = append(b, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff)
			setFile(t, fsys, seg1, appendFrame(b, salt, commit(3)))
		}},
	}
	clear(decideTally)
	rng := rand.New(rand.NewPCG(51, 53))
	t.Cleanup(func() {
		logTally(t, "writer found, checkpoint stale", ", ignored", ", cut", ", removed", "writer corrupt: a valid record follows",
			"writer corrupt: the header names first sequence", "writer corrupt: missing segment", "writer corrupt: no complete generation",
			"writer corrupt: names generation", "writer corrupt: the log does not have", "writer corrupt: no records",
			"writer corrupt: a commit before the end of the base", "writer corrupt: sequence", "writer corrupt: base part",
			"writer corrupt: the base of generation", "writer corrupt: a base record after the end", "reader corrupt: the log does not match head",
			"reader corrupt: names generation", ", base only", ", capped from the checkpoint")
	})
	t.Run("an empty store", func(t *testing.T) {
		empty, _ := build(t, Options{}, 0)
		compareDecideAll(t, empty, rng, "an empty store")
	})
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fsys := copyFS(base)
			c.make(fsys)
			compareDecideAll(t, fsys, rng, c.name)
			// A reader's head at each record of the newest generation that it names, in its segment.
			for _, tail := range []int64{0, 8, 16, 100, 200} {
				h := storeHead(fsys)
				if h == nil {
					continue
				}
				m := *h
				m.end = segOff(max(int64(segHeaderSize), int64(m.end)-tail))
				m.end &^= 7
				compareDecide(t, fsys, &m, func(s segFile, off, end segOff) ([]byte, error) {
					return readRange(fsys, s.name, off, end, true)
				}, c.name+", a head that ends earlier")
			}
			// The heads of the generations and the segments around the store's: older, newer or not there.
			if h := storeHead(fsys); h != nil {
				for _, g := range []genNum{1, 2, 3} {
					for _, n := range []segNum{1, 2, 3, 4} {
						m := *h
						m.gen, m.seg = g, n
						compareDecide(t, fsys, &m, func(s segFile, off, end segOff) ([]byte, error) {
							return readRange(fsys, s.name, off, end, true)
						}, fmt.Sprintf("%s, a head of generation %d, segment %d", c.name, g, n))
					}
				}
			}
		})
	}
}
