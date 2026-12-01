//go:build linux && cgo && whiteroom_core

package logdb

import (
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"os"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/core"
	"github.com/WhiteRoomLab/whiteroom/internal/logdb/simfs"
	"github.com/WhiteRoomLab/whiteroom/internal/logdb/vfs"
)

// coreMismatch is a difference between a step of the core and what salvage.go says at the same place. The scan stops
// at it.
type coreMismatch struct{ msg string }

func (e *coreMismatch) Error() string { return "core: " + e.msg }

// coreSalvageSeen counts what the comparisons met, so that a test can say that its damage covers the cases.
var coreSalvageSeen = map[string]int{}

func seen(what string) { coreSalvageSeen[what]++ }

func mismatch(format string, args ...any) error { return &coreMismatch{fmt.Sprintf(format, args...)} }

func orderOf(q salvageSeq) core.Order {
	return core.Order{Seq: uint64(q.seq), Base: q.base, Part: q.part}
}

func ckpFitHeader(h ckpHeader) core.CkpHeader {
	return core.CkpHeader{
		Version: h.version, RecCRC: h.recCRC, Gen: uint64(h.gen), Seq: uint64(h.seq), Seg: uint64(h.seg), Off: uint64(h.off),
		BodyLen: uint64(h.bodyLen), BodyCRC: h.bodyCRC,
	}
}

// coreCheckpointFit is checkpointFit with the decisions of the core: Go reads the segment of the checkpoint.
func coreCheckpointFit(ctx context.Context, fsys vfs.FS, g generation, ck *checkpoint) (bool, int, error) {
	h := ck.h
	i := slices.IndexFunc(g.segs, func(s segFile) bool { return s.index == h.seg })
	if i < 0 {
		use, n, f := core.CheckpointFit(coreParams(), false, nil, ckpFitHeader(h))
		if f != nil {
			return false, 0, fmt.Errorf("the core fails without a segment: %+v", f)
		}
		return use, n, nil
	}
	if err := ctx.Err(); err != nil {
		return false, 0, err
	}
	b, err := readRange(fsys, g.segs[i].name, 0, -1, false)
	if err != nil {
		return false, 0, err
	}
	use, n, f := core.CheckpointFit(coreParams(), true, b, ckpFitHeader(h))
	if f != nil {
		return false, 0, coreError(path.Join(fsys.Name(), g.segs[i].name), f, b)
	}
	return use, n, nil
}

// coreScanGeneration is scanGeneration with the decisions of the core, and the bookkeeping of Go: the generation loop,
// the records and the spans are Go's, as the methods of logScan that it reuses. Every step of the core is also checked
// against what Go decides at the same place, and a difference is a coreMismatch.
func coreScanGeneration(ctx context.Context, fsys vfs.FS, g generation, ck *checkpoint) (*genResult, error) {
	named := ck != nil && ck.h.gen == g.gen
	res := &genResult{}
	var n int
	if named {
		var err error
		if res.useCk, n, err = coreCheckpointFit(ctx, fsys, g, ck); err != nil {
			return nil, err
		}
		res.paired = res.useCk && n > 0
		seen(fmt.Sprintf("checkpoint named, used %v, paired %v", res.useCk, res.paired))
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
		next.tables = maps.Clone(st.tables)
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
	cs := core.NewSalvage(uint64(g.gen), res.useCk, uint64(sc.ckSeq))
	missing := uint64(0)
	next, i := segNum(1), 0
	for next <= maxIdx {
		if i < len(g.segs) && g.segs[i].index == next {
			if err := coreReadSegment(ctx, fsys, sc, cs, g.segs[i], next == maxIdx); err != nil {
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

// coreReadSegment is readSegment with the decision of the core about the header, and the scan of the core.
func coreReadSegment(ctx context.Context, fsys vfs.FS, sc *logScan, cs *core.Salvage, s segFile, last bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b, err := readRange(fsys, s.name, 0, -1, false)
	if err != nil {
		return err
	}
	p := path.Join(fsys.Name(), s.name)
	info := cs.Segment(coreParams(), b, uint64(s.index), last)

	// What salvage.go decides about the header, with its own functions.
	h, rescued, herr := decodeHeader(p, b, sc.gen, s.index)
	var ve *VersionError
	var ce *CorruptError
	var want core.Decision
	switch {
	case errors.As(herr, &ve):
		if !info.IsVersion || info.Fail.Version() != ve.Version {
			return mismatch("%s: Go refuses the version %d, the core says %+v", p, ve.Version, info)
		}
		return herr
	case errors.As(herr, &ce):
		want = core.DecisionGapWhole
		if last && allZero(b[min(len(b), segHeaderSize):]) && (s.index > 1 || sc.q.base) {
			want = core.DecisionTornSegment
		}
	case herr != nil:
		return herr
	case rescued:
		want = core.DecisionRescued
	case s.index == 1 && sc.q.base && sc.q.seq == 0:
		want = core.DecisionFirst
	default:
		want = core.DecisionScan
	}
	if info.IsVersion || info.Decision != want {
		return mismatch("%s: Go decides %d, the core %+v", p, want, info)
	}
	seen(fmt.Sprintf("header decision %d", want))
	switch want {
	case core.DecisionTornSegment:
		sc.tornSeg = s.name
		return nil
	case core.DecisionGapWhole:
		if got := info.Fail.Reason(b); got != ce.Reason {
			return mismatch("%s: the reason of the header is %q, the core says %q", p, ce.Reason, got)
		}
		sc.gap(p, 0, int64(len(b)), ce.Reason)
		return nil
	case core.DecisionRescued:
		sc.addSpan(p, 0, segHeaderSize, "bad header CRC", false)
	case core.DecisionFirst:
		sc.q.seq = h.firstSeq
	case core.DecisionScan, core.DecisionVersion: // a version that is not read has returned
	}
	if info.Salt != h.salt || (!rescued && info.FirstSeq != uint64(h.firstSeq)) {
		return mismatch("%s: the salt is %d and the first sequence number %d, the core says %+v", p, h.salt, h.firstSeq, info)
	}
	if o := cs.Order(); o != orderOf(sc.q) {
		return mismatch("%s: the order after the header is %+v, the core has %+v", p, sc.q, o)
	}
	sc.segs[s.index] = segMeta{name: s.name, salt: h.salt}
	if err := coreScanBytes(sc, cs, s.index, p, b, h.salt, last); err != nil {
		return err
	}
	return sc.stop
}

// coreScanBytes is scanBytes: the core says what is at each position, which is compared with what readFrame, accepts
// and findNext say, and Go's methods take the events.
func coreScanBytes(sc *logScan, cs *core.Salvage, index segNum, p string, b []byte, salt uint64, last bool) error {
	sc.endPath, sc.endOff = p, segOff(len(b))
	pos := segOff(segHeaderSize)
	for sc.stop == nil {
		ev := cs.Next(coreParams(), b)
		seen(fmt.Sprintf("event %d", ev.Kind))
		if ev.Kind == core.ScanRecord {
			seen(fmt.Sprintf("record lost %v pad %v base %v", ev.Lost, ev.Pad > 0, ev.WasBase))
		}
		if ev.Kind == core.ScanTorn || ev.Kind == core.ScanGapToEnd {
			seen(fmt.Sprintf("event %d, last %v, own lost %v", ev.Kind, last, sc.ownLost()))
		}
		if ev.Kind == core.ScanEnd {
			if pos < segOff(len(b)) {
				return mismatch("%s: the core ends the segment at %d, Go reads on from %d of %d", p, ev.Off, pos, len(b))
			}
			return nil
		}
		if pos >= segOff(len(b)) {
			return mismatch("%s: the core has an event of the kind %d at the end of the segment", p, ev.Kind)
		}
		if segOff(ev.Off) != pos {
			return mismatch("%s: the core's event of the kind %d is at %d, Go is at %d", p, ev.Kind, ev.Off, pos)
		}
		rec, n, pad, _, reason := readFrame(b[pos:], salt)
		lost := false
		if reason == "" {
			lost, reason = sc.accepts(&rec)
		}
		if ev.Kind == core.ScanRecord {
			if reason != "" {
				return mismatch("%s: the core reads a record at %d, Go says %q", p, pos, reason)
			}
			if err := sameRecord(sc, &rec, n, pad, lost, b[pos:], ev); err != nil {
				return fmt.Errorf("%s offset %d: %w", p, pos, err)
			}
			sc.record(index, p, pos, n, pad, &rec, binary.LittleEndian.Uint32(b[pos+4:]), ev.Lost)
			pos += segOff(n)
			if o := orderOf(sc.q); o != ev.Order || sc.lastEv != ev.LastEvent {
				return mismatch("%s offset %d: after the record the order is %+v and the last event %d, the core has %+v and %d",
					p, pos, sc.q, sc.lastEv, ev.Order, ev.LastEvent)
			}
			continue
		}
		if reason == "" {
			return mismatch("%s: the core says the kind %d at %d, Go reads a record", p, ev.Kind, pos)
		}
		if got := ev.Why.Reason(b); got != reason {
			return mismatch("%s offset %d: the reason is %q, the core says %q", p, pos, reason, got)
		}
		if o := orderOf(sc.q); o != ev.Order || sc.lastEv != ev.LastEvent {
			return mismatch("%s offset %d: the order is %+v and the last event %d, the core has %+v and %d", p, pos, sc.q,
				sc.lastEv, ev.Order, ev.LastEvent)
		}
		at := sc.findNext(b, pos, salt)
		switch {
		case ev.Kind == core.ScanGap:
			if at < 0 || uint64(at-pos) != ev.Len {
				return mismatch("%s offset %d: Go finds the next record at %d, the core after %d bytes", p, pos, at, ev.Len)
			}
			sc.gap(p, int64(pos), int64(at-pos), reason)
			pos = at
		case at >= 0:
			return mismatch("%s offset %d: Go finds the next record at %d, the core says the kind %d", p, pos, at, ev.Kind)
		case last && mayBeTorn(reason) && !sc.ownLost():
			if ev.Kind != core.ScanTorn {
				return mismatch("%s offset %d: Go cuts here (%q), the core says the kind %d", p, pos, reason, ev.Kind)
			}
			if !sc.cut {
				sc.torn = &tornTail{name: path.Join("log", path.Base(p)), off: pos}
			}
			return nil
		default:
			if ev.Kind != core.ScanGapToEnd || ev.Len != uint64(segOff(len(b))-pos) {
				return mismatch("%s offset %d: Go has damage up to the end (%q), the core says %+v", p, pos, reason, ev)
			}
			sc.gap(p, int64(pos), int64(segOff(len(b))-pos), reason)
			return nil
		}
	}
	return nil
}

// sameRecord compares the record event of the core with what Go decodes at the same place.
func sameRecord(sc *logScan, rec *record, n, pad int, lost bool, frame []byte, ev core.ScanEvent) error {
	lo, hi := eventBounds(rec)
	bodyLen := binary.LittleEndian.Uint32(frame)
	switch {
	case uint64(n) != ev.Len || uint64(pad) != ev.Pad || bodyLen != ev.BodyLen:
		return mismatch("the frame has %d bytes, %d of padding and a body of %d, the core says %d, %d and %d", n, pad, bodyLen, ev.Len,
			ev.Pad, ev.BodyLen)
	case binary.LittleEndian.Uint32(frame[4:]) != ev.CRC:
		return mismatch("the CRC is %08x, the core says %08x", binary.LittleEndian.Uint32(frame[4:]), ev.CRC)
	case ev.Typ != uint8(rec.typ) || ev.Seq != uint64(rec.seq) || ev.Part != rec.part || ev.OpCount != uint64(len(rec.ops)):
		return mismatch("the record is %d, %d, %d with %d ops, the core says %d, %d, %d with %d ops", rec.typ, rec.seq, rec.part,
			len(rec.ops), ev.Typ, ev.Seq, ev.Part, ev.OpCount)
	case ev.Counts != (core.Counts{Parts: rec.end.parts, Keys: rec.end.keys, Objects: rec.end.objects, Events: rec.end.events,
		NextEvent: rec.end.nextEvent}):
		return mismatch("the counts are %+v, the core says %+v", rec.end, ev.Counts)
	case ev.EvLo != lo || ev.EvHi != hi:
		return mismatch("the events are %d to %d, the core says %d to %d", lo, hi, ev.EvLo, ev.EvHi)
	case ev.Lost != lost || ev.WasBase != sc.q.base:
		return mismatch("records are lost: %v, in the base: %v, the core says %v and %v", lost, sc.q.base, ev.Lost, ev.WasBase)
	}
	if lost {
		if first, last := sc.q.lostRange(rec); ev.LostFirst != uint64(first) || ev.LostLast != uint64(last) {
			return mismatch("the lost records are %d to %d, the core says %d to %d", first, last, ev.LostFirst, ev.LostLast)
		}
	}
	return nil
}

// scanSummary lists what the scan of a generation has decided, for the comparison.
func scanSummary(r *genResult) string {
	sc := r.sc
	var b strings.Builder
	fmt.Fprintf(&b, "complete %v useCk %v paired %v\n", r.complete, r.useCk, r.paired)
	st := r.st
	fmt.Fprintf(&b, "state gen %d seq %d seg %d off %d end %d lastCRC %08x next %d events %d logBytes %d segments %d\n", st.gen, st.seq,
		st.seg, st.off, st.end, st.lastCRC, st.nextEvent, st.events, st.logBytes, st.segments)
	for _, l := range ckpState(st) {
		fmt.Fprintln(&b, l)
	}
	for _, s := range sc.spans {
		fmt.Fprintf(&b, "span %+v\n", s)
	}
	for _, m := range sc.meta {
		fmt.Fprintf(&b, "meta %+v\n", m)
	}
	fmt.Fprintf(&b, "pend %v pendEv %v\n", sc.pend, sc.pendEv)
	for _, k := range sc.kept {
		fmt.Fprintf(&b, "kept %+v\n", k)
	}
	if t := sc.trunc; t != nil {
		fmt.Fprintf(&b, "truncation %+v\n", *t)
	}
	for _, k := range slices.Sorted(maps.Keys(sc.segs)) {
		fmt.Fprintf(&b, "segment %d %+v\n", k, sc.segs[k])
	}
	if t := sc.torn; t != nil {
		fmt.Fprintf(&b, "torn %+v\n", *t)
	}
	fmt.Fprintf(&b, "q %+v lastEv %d ckSeq %d ckNext %d cut %v %+v %d refuse %v tornSeg %q sawEnd %v end %q %d stop %v\n", sc.q,
		sc.lastEv, sc.ckSeq, sc.ckNext, sc.cut, sc.cutProb, sc.cutEv, sc.refuse, sc.tornSeg, sc.sawEnd, sc.endPath, sc.endOff, sc.stop)
	if e := sc.refuse; e != nil {
		fmt.Fprintf(&b, "refusal %T %v\n", e, e)
	}
	return b.String()
}

func errorSummary(err error) string {
	if err == nil {
		return ""
	}
	return fmt.Sprintf("%T %v", err, err)
}

// compareScans runs scanGeneration and coreScanGeneration on every generation that analyze scans, and fails if they
// differ.
func compareScans(t *testing.T, what string, fsys vfs.FS) {
	t.Helper()
	ctx := context.Background()
	load := func() (*checkpoint, []generation, bool) {
		ck, _, err := readCheckpoint(fsys)
		if err != nil {
			return nil, nil, false
		}
		segs, err := listSegments(fsys)
		if err != nil {
			return nil, nil, false
		}
		gens := generations(segs)
		if ck != nil && !slices.ContainsFunc(gens, func(g generation) bool { return g.gen == ck.h.gen }) {
			gens = append(gens, generation{gen: ck.h.gen})
			slices.SortFunc(gens, func(a, b generation) int { return cmp.Compare(a.gen, b.gen) })
		}
		return ck, gens, true
	}
	ckGo, gens, ok := load()
	if !ok {
		return
	}
	ckCore, _, _ := load()
	for i := len(gens) - 1; i >= 0; i-- {
		want, wantErr := scanGeneration(ctx, fsys, gens[i], ckGo)
		got, gotErr := coreScanGeneration(ctx, fsys, gens[i], ckCore)
		var cm *coreMismatch
		if errors.As(gotErr, &cm) {
			t.Fatalf("%s, generation %d: %v\nGo: %v", what, gens[i].gen, gotErr, errorSummary(wantErr))
		}
		if errorSummary(wantErr) != errorSummary(gotErr) {
			t.Fatalf("%s, generation %d: Go fails with %q, the core with %q", what, gens[i].gen, errorSummary(wantErr), errorSummary(gotErr))
		}
		if wantErr != nil {
			return
		}
		if w, g := scanSummary(want), scanSummary(got); w != g {
			t.Fatalf("%s, generation %d:\nGo\n%s\nthe core\n%s", what, gens[i].gen, w, g)
		}
		if want.complete {
			return
		}
	}
}

// compareStore compares the scans of the store under the version of the program, and under 1, 2 and 3, and with a low
// bound of a record body.
func compareStore(t *testing.T, what string, fsys vfs.FS) {
	t.Helper()
	compareScans(t, fmt.Sprintf("%s, version %d", what, currentVersion()), fsys)
	lowerMaxBody(100, func() { compareScans(t, what+", bound 100", fsys) })
	own := currentVersion()
	for _, v := range []uint32{1, 2, 3} {
		if v == own {
			continue
		}
		func() {
			defer setFormatVersion(v)()
			compareScans(t, fmt.Sprintf("%s, version %d", what, v), fsys)
		}()
	}
}

// TestCoreSalvageMatrix damages one file of a store in the ways of TestSalvageDamageMatrix, and compares the scan of
// salvage.go and that of the core.
func TestCoreSalvageMatrix(t *testing.T) {
	clear(coreSalvageSeen)
	images := matrixImages(t)
	iterations := 200
	if os.Getenv("WHITEROOM_LONG_TESTS") != "" {
		iterations = 20000
	}
	rng := rand.New(rand.NewPCG(7, 11))
	patterns := [][]byte{{0xff}, {0}, {1}, make([]byte, 40), []byte("whrm-log\x02\x00\x00\x00"), {0xaa, 0xaa, 0xaa, 0xaa, 0xaa, 0xaa, 0xaa, 0xaa}}
	for n := range iterations * len(images) {
		img := images[n%len(images)]
		restore := func() {}
		if img.mixed {
			restore = setFormatVersion(2)
		}
		fsys := copyFS(img.fsys)
		name := img.names[rng.IntN(len(img.names))]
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
		compareStore(t, fmt.Sprintf("image %d, %s, mode %d, offset %d, data %x", n%len(images), name, mode, at, data), fsys)
		restore()
	}
	t.Logf("met %v", coreSalvageSeen)
	for _, what := range []string{
		"event 0", "event 1", "event 2", "event 3", "event 4", "header decision 0", "header decision 1", "header decision 2",
		"header decision 3", "header decision 4", "record lost true pad false base false", "record lost false pad true base false",
		"record lost false pad false base true", "event 3, last true, own lost false", "event 4, last false, own lost false",
		"checkpoint named, used true, paired true",
	} {
		if coreSalvageSeen[what] == 0 {
			t.Errorf("the damage never met %q", what)
		}
	}
}

// FuzzCoreSalvage damages one file of a store, as FuzzRepair does, and compares the scan of salvage.go and that of the
// core.
func FuzzCoreSalvage(f *testing.F) {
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
		compareStore(t, fmt.Sprintf("image %d, %s, mode %d, offset %d, data %x", image, name, mode%5, at, data), fsys)
	})
}

// TestCoreSalvageCases runs the explicit tests of Salvage, which build the stores of its cases, and compares the scans of
// salvage.go and of the core on every store that they salvage.
func TestCoreSalvageCases(t *testing.T) {
	clear(coreSalvageSeen)
	salvageObserver = func(t *testing.T, fsys vfs.FS) { compareStore(t, "Salvage of a store of "+t.Name(), fsys) }
	defer func() { salvageObserver = nil }()
	for _, c := range []struct {
		name string
		test func(*testing.T)
	}{
		{"RecordBeforeCheckpoint", TestSalvageRecordBeforeCheckpoint},
		{"SegmentBeforeCheckpoint", TestSalvageSegmentBeforeCheckpoint},
		{"CheckpointRecord", TestSalvageCheckpointRecord},
		{"ForeignCheckpoint", TestSalvageForeignCheckpoint},
		{"RecordAfterCheckpoint", TestSalvageRecordAfterCheckpoint},
		{"NoCheckpoint", TestSalvageNoCheckpoint},
		{"DamagedCheckpoint", TestSalvageDamagedCheckpoint},
		{"Base", TestSalvageBase},
		{"Generations", TestSalvageGenerations},
		{"CheckpointGeneration", TestSalvageCheckpointGeneration},
		{"NewerVersion", TestSalvageNewerVersion},
		{"InconsistentRecord", TestSalvageInconsistentRecord},
		{"EventsAroundCheckpoint", TestSalvageEventsAroundCheckpoint},
		{"Sound", TestSalvageSound},
	} {
		t.Run(c.name, c.test)
	}
	t.Logf("met %v", coreSalvageSeen)
	for _, what := range []string{
		"event 1", "event 2", "event 3", "event 4", "header decision 0", "header decision 1", "header decision 2",
		"header decision 4", "record lost true pad false base false", "record lost true pad false base true",
		"event 3, last true, own lost false", "event 4, last true, own lost true", "checkpoint named, used true, paired true",
		"checkpoint named, used true, paired false", "checkpoint named, used false, paired false",
	} {
		if coreSalvageSeen[what] == 0 {
			t.Errorf("the cases never met %q", what)
		}
	}
}

// TestCoreSalvageEdges compares the scans of stores of one segment that holds a body or a header at the edge of what a
// decoder refuses.
func TestCoreSalvageEdges(t *testing.T) {
	const salt = 9
	start := func(typ recType, seq seqNum) []byte { return appendBodyStart(nil, typ, seq) }
	commitOps := func(ops ...byte) []byte { return append(binary.AppendUvarint(start(recCommit, 1), 1), ops...) }
	bodies := map[string][2][]byte{ // the generation, and the body
		"a commit without the count of its ops":    {{1}, start(recCommit, 1)},
		"a base without the count of its ops":      {{2}, binary.AppendUvarint(start(recBase, 5), 0)},
		"a base without its part":                  {{2}, start(recBase, 5)},
		"a base-end without its counts":            {{2}, start(recBaseEnd, 5)},
		"a commit with a byte after its ops":       {{1}, append(binary.AppendUvarint(start(recCommit, 1), 0), 0)},
		"a base-end with a byte after its counts":  {{2}, append(appendBaseEnd(start(recBaseEnd, 5)[:0], 5, baseEnd{parts: 1, nextEvent: 1}), 0)},
		"an unknown type":                          {{1}, start(7, 1)},
		"a commit with an op that is cut":          {{1}, append(binary.AppendUvarint(start(recCommit, 1), 1), 1)},
		"a base with the part 2^64-1":              {{2}, binary.AppendUvarint(binary.AppendUvarint(start(recBase, 5), math.MaxUint64), 0)},
		"a commit with an event numbered 2^64-1":   {{1}, appendCommit(nil, 1, []op{{code: opEvent, number: math.MaxUint64, seq: 1}})},
		"a commit with an event of another commit": {{1}, appendCommit(nil, 2, []op{{code: opEvent, number: 1, seq: 1}})},
		"a base with an event without a sequence":  {{2}, appendBase(nil, 5, 0, []op{{code: opEvent, number: 1}})},
		// The failures of an op that have an argument, and the counts of a base-end.
		"an unknown op":            {{1}, commitOps(9)},
		"a put with table 0":       {{1}, commitOps(1, 0)},
		"a put with a long key":    {{1}, binary.AppendUvarint(commitOps(1, 1), 5000)},
		"a put with an envelope 7": {{1}, commitOps(1, 1, 0, 7, 0)},
		"a file with a bad size":   {{1}, binary.AppendUvarint(append(commitOps(4), make([]byte, 32)...), 1<<63)},
		"a base-end with the counts 1 to 5": {{2}, appendBaseEnd(nil, 5,
			baseEnd{parts: 1, keys: 2, objects: 3, events: 4, nextEvent: 5})},
	}
	// A base-end that is cut after each of its counts.
	cutEnd := start(recBaseEnd, 5)
	for i := range 4 {
		cutEnd = binary.AppendUvarint(cutEnd, uint64(i+1))
		bodies[fmt.Sprintf("a base-end with %d counts", i+1)] = [2][]byte{{2}, slices.Clone(cutEnd)}
	}
	for name, c := range bodies {
		gen := genNum(c[0][0])
		fsys := simfs.New(simDir)
		if err := fsys.Mkdir("log", 0o700); err != nil {
			t.Fatal(err)
		}
		seg := slices.Concat(appendSegHeader(nil, segHeader{gen: gen, index: 1, firstSeq: 1 + 4*seqNum(gen-1), salt: salt}),
			appendFrame(nil, salt, c[1]))
		setFile(t, fsys, segName(gen, 1), seg)
		compareStore(t, name, fsys)
		// With a damaged padding, and cut.
		for _, cut := range []int{len(seg) - 1, len(seg) - 3, segHeaderSize + 9} {
			setFile(t, fsys, segName(gen, 1), seg[:cut])
			compareStore(t, fmt.Sprintf("%s, cut at %d", name, cut), fsys)
		}
	}
	zero := make([]byte, segHeaderSize)
	for name, c := range map[string]struct {
		gen   genNum
		index segNum
		b     []byte
	}{
		"a zero first segment of a base":            {2, 1, zero},
		"a zero first segment of generation 1":      {1, 1, zero},
		"a zero header and a byte after it":         {1, 2, append(slices.Clone(zero), 1)},
		"a zero header and zeros after it":          {1, 2, append(slices.Clone(zero), 0, 0)},
		"a short header":                            {1, 1, zero[:10]},
		"no bytes":                                  {2, 1, nil},
		"a header with the name of another segment": {1, 2, appendSegHeader(nil, segHeader{gen: 1, index: 3, firstSeq: 1, salt: salt})},
	} {
		fsys := simfs.New(simDir)
		if err := fsys.Mkdir("log", 0o700); err != nil {
			t.Fatal(err)
		}
		if c.index > 1 {
			setFile(t, fsys, segName(c.gen, 1), appendSegHeader(nil, segHeader{gen: c.gen, index: 1, firstSeq: 1, salt: salt}))
		}
		setFile(t, fsys, segName(c.gen, c.index), c.b)
		compareStore(t, name, fsys)
	}
}

// BenchmarkScanSegment reads the 1 MiB segment of small commits record by record: with readFrame of salvage.go, which
// decodes the frame and the body, and with the core, which also checks the order and the events and keeps the position,
// one event per call.
func BenchmarkScanSegment(b *testing.B) {
	const salt = 5
	seg := appendSegHeader(nil, segHeader{gen: 1, index: 1, firstSeq: 1, salt: salt})
	for seq := seqNum(1); len(seg) < 1<<20; seq++ {
		seg = appendFrame(seg, salt, appendCommit(nil, seq, []op{{code: opPut, table: 1, key: "key", value: []byte("a value of some length")}}))
	}
	b.Run("Go", func(b *testing.B) {
		b.SetBytes(int64(len(seg)))
		for range b.N {
			for off := segOff(segHeaderSize); off < segOff(len(seg)); {
				_, n, _, _, reason := readFrame(seg[off:], salt)
				if reason != "" {
					b.Fatal(reason)
				}
				off += segOff(n)
			}
		}
	})
	b.Run("core", func(b *testing.B) {
		b.SetBytes(int64(len(seg)))
		for range b.N {
			cs := core.NewSalvage(1, false, 0)
			if info := cs.Segment(coreParams(), seg, 1, true); info.Decision != core.DecisionScan {
				b.Fatal(info)
			}
			for {
				ev := cs.Next(coreParams(), seg)
				if ev.Kind == core.ScanEnd {
					break
				}
				if ev.Kind != core.ScanRecord {
					b.Fatalf("%+v", ev)
				}
			}
		}
	})
}
