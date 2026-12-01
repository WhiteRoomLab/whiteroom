//go:build linux && cgo && whiteroom_core

package core

import (
	"encoding/binary"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"unsafe"
)

// tinySegment is a segment of the generation gen with the records from first on: commits without ops. It returns its
// bytes, and where each record starts, with the CRC of its frame.
func tinySegment(p Params, gen, index, first, salt uint64, records int) (b []byte, offs []int, crcs []uint32) {
	b = PutSegHeader(p, SegHeader{Version: p.Current, Gen: gen, Index: index, FirstSeq: first, Salt: salt})
	for i := range records {
		body := AppendUvarint(AppendBodyStart(nil, 1, first+uint64(i)), 0)
		offs = append(offs, len(b))
		b = AppendFrame(p, b, salt, body)
		crcs = append(crcs, binary.LittleEndian.Uint32(b[offs[i]+4:]))
	}
	return b, offs, crcs
}

func nextEvent(t *testing.T, d *Decider, buf []byte, absent bool) Event {
	t.Helper()
	ev, ok := d.tryNext(buf, absent)
	if !ok {
		t.Fatal("Next: bad call")
	}
	return ev
}

func TestDecideGo(t *testing.T) {
	p := Params{Current: 1, MaxBody: 1 << 20}
	seg, offs, crcs := tinySegment(p, 1, 1, 1, 77, 3)
	segs := []SegName{{1, 1}}

	d := BeginDecision(p, nil, nil, segs)
	if ev := nextEvent(t, d, nil, false); ev.Kind != EventGeneration || ev.Gen != 1 {
		t.Fatalf("first event: %+v", ev)
	}
	if ev := nextEvent(t, d, nil, false); ev.Kind != EventRead || ev.Gen != 1 || ev.Seg != 1 || ev.ReadTo != -1 || ev.HeadRead {
		t.Fatalf("second event: %+v", ev)
	}
	// Only the first 64 bytes of segment 1 may be absent, and the call that is refused changes nothing.
	if _, ok := d.tryNext(nil, true); ok {
		t.Error("an absent segment is not a bad call")
	}
	for i := range 3 {
		ev := nextEvent(t, d, seg, false)
		if ev.Kind != EventRecord || ev.Seg != 1 || ev.Pos != int64(offs[i]) || ev.Seq != uint64(i+1) || ev.Typ != 1 ||
			ev.Crc != crcs[i] || ev.BodyLen != 10 || ev.FrameLen != 24 {
			t.Fatalf("record %d: %+v", i, ev)
		}
	}
	if ev := nextEvent(t, d, seg, false); ev.Kind != EventSegmentEnd || ev.Seg != 1 || ev.Pos != int64(len(seg)) || ev.Records != 3 ||
		ev.Salt != 77 || ev.FirstSeq != 1 || ev.Version != 1 {
		t.Fatalf("segment end: %+v", ev)
	}
	if ev := nextEvent(t, d, seg, false); ev.Kind != EventRead || ev.Seg != 1 || !ev.HeadRead {
		t.Fatalf("head read: %+v", ev)
	}
	if _, ok := d.tryNext(seg[:65], false); ok {
		t.Error("65 bytes for the read of the first 64 is not a bad call")
	}
	ev := nextEvent(t, d, seg[:64], false)
	if ev.Kind != EventDone || ev.Gen != 1 || ev.Seg != 1 || ev.Pos != int64(len(seg)) || ev.Records != 3 || ev.Cut != -1 ||
		ev.Remove != 0 || ev.Ckp != CkpAsRead {
		t.Fatalf("done: %+v", ev)
	}
	if _, ok := d.tryNext(seg, false); ok {
		t.Error("a call after the end is not a bad call")
	}

	t.Run("a torn tail is cut", func(t *testing.T) {
		torn := append(slices.Clone(seg), 1, 2, 3, 4, 5, 6, 7, 8, 9)
		d := BeginDecision(p, nil, nil, segs)
		nextEvent(t, d, nil, false)
		nextEvent(t, d, nil, false)
		for range 3 {
			nextEvent(t, d, torn, false)
		}
		if ev := nextEvent(t, d, torn, false); ev.Kind != EventSegmentEnd || ev.Pos != int64(len(seg)) || ev.Records != 3 {
			t.Fatalf("segment end: %+v", ev)
		}
		nextEvent(t, d, torn, false)
		if ev := nextEvent(t, d, torn[:64], false); ev.Kind != EventDone || ev.Cut != int64(len(seg)) {
			t.Fatalf("done: %+v", ev)
		}
	})

	t.Run("a valid record after a bad one is damage", func(t *testing.T) {
		bad := slices.Clone(seg)
		bad[offs[1]+9] ^= 1
		d := BeginDecision(p, nil, nil, segs)
		nextEvent(t, d, nil, false)
		nextEvent(t, d, nil, false)
		nextEvent(t, d, bad, false)
		ev := nextEvent(t, d, bad, false)
		if ev.Kind != EventFail || ev.Path != PathSegment || ev.Fail == nil || ev.Fail.Code != ReasonRecordFollows ||
			ev.Fail.Args[0] != uint64(offs[2]) || ev.Fail.Offset != int64(offs[1]) {
			t.Fatalf("fail: %+v %+v", ev, ev.Fail)
		}
	})

	t.Run("a checkpoint pairs with the log", func(t *testing.T) {
		ck := &CkpHeader{Version: 1, RecCRC: crcs[1], Gen: 1, Seq: 2, Seg: 1, Off: uint64(offs[1])}
		d := BeginDecision(p, ck, nil, segs)
		if ev := nextEvent(t, d, nil, false); ev.Kind != EventRead || ev.Seg != 1 || ev.ReadTo != -1 {
			t.Fatalf("read: %+v", ev)
		}
		if _, ok := d.tryNext(nil, true); ok {
			t.Error("an absent segment of the checkpoint is not a bad call")
		}
		ev := nextEvent(t, d, seg, false)
		if ev.Kind != EventFromCheckpoint || ev.Seg != 1 || ev.Pos != int64(offs[2]) || ev.Salt != 77 {
			t.Fatalf("from checkpoint: %+v", ev)
		}
		if ev := nextEvent(t, d, seg, false); ev.Kind != EventRecord || ev.Seq != 3 || ev.Pos != int64(offs[2]) {
			t.Fatalf("record: %+v", ev)
		}
		if ev := nextEvent(t, d, seg, false); ev.Kind != EventSegmentEnd || ev.Records != 2 {
			t.Fatalf("segment end: %+v", ev)
		}
		nextEvent(t, d, seg, false)
		if ev := nextEvent(t, d, seg[:64], false); ev.Kind != EventDone || ev.Ckp != CkpUsed || ev.Records != 1 {
			t.Fatalf("done: %+v", ev)
		}
	})

	t.Run("the head of a reader", func(t *testing.T) {
		lim := &HeadSlot{Version: 1, Counter: 1, Gen: 1, Seg: 1, EndOff: uint64(offs[2]), Seq: 2, RecCRC: crcs[1]}
		d := BeginDecision(p, nil, lim, segs)
		nextEvent(t, d, nil, false)
		if ev := nextEvent(t, d, nil, false); ev.Kind != EventRead || ev.ReadTo != int64(offs[2]) {
			t.Fatalf("read: %+v", ev)
		}
		short := seg[:offs[2]]
		// One byte more than the read asked for is a bad call, which changes nothing.
		if _, ok := d.tryNext(seg[:offs[2]+1], false); ok {
			t.Error("a read of one byte more than the head's record is not a bad call")
		}
		nextEvent(t, d, short, false)
		nextEvent(t, d, short, false)
		nextEvent(t, d, short, false)
		if ev := nextEvent(t, d, short, false); ev.Kind != EventRead || !ev.HeadRead {
			t.Fatalf("head read: %+v", ev)
		}
		if ev := nextEvent(t, d, seg[:64], false); ev.Kind != EventDone || ev.Records != 2 || ev.Cut != -1 {
			t.Fatalf("done: %+v", ev)
		}
	})
}

func TestGuardsDecide(t *testing.T) {
	p := Params{Current: 1, MaxBody: 1 << 20}
	seg, _, _ := tinySegment(p, 1, 1, 1, 77, 3)
	sentinelEv := func() []uint64 {
		s := make([]uint64, abi(16)/8)
		refill(s)
		return s
	}
	dec := make([]uint64, abi(15)/8)
	dp := unsafe.Pointer(&dec[0])
	cp := &p
	one := []uint64{1, 1}
	sp := unsafe.Pointer(&one[0])

	for _, c := range []struct {
		name string
		d    unsafe.Pointer
		p    *Params
		segs unsafe.Pointer
		n    uint64
	}{
		{"NULL context", nil, cp, sp, 1},
		{"NULL params", dp, nil, sp, 1},
		{"NULL list", dp, cp, nil, 1},
		{"a list that is too long", dp, cp, sp, 1 << 41},
		{"a list that no offset holds", dp, cp, sp, 1<<62 + 1},
		{"a list of 2^63", dp, cp, sp, 1 << 63},
		{"a list of 2^64 - 1", dp, cp, sp, ^uint64(0)},
		{"params that are not valid", dp, &Params{Current: 0, MaxBody: 100}, sp, 1},
	} {
		refill(dec)
		if st := decideBeginRaw(c.d, c.p, nil, nil, c.segs, c.n); st != statusBadCall {
			t.Errorf("begin, %s: %d", c.name, st)
		}
		if c.d != nil && !slices.Equal(dec, make([]uint64, len(dec))) {
			t.Errorf("begin, %s: the context is not zero: %x", c.name, dec)
		}
	}
	// The fields of a name are the generation, then the index: (1,3) and (2,1) are in order, (3,1) and (1,2) are not.
	if st := decideBeginRaw(dp, cp, nil, nil, unsafe.Pointer(&[]uint64{1, 3, 2, 1}[0]), 2); st != statusOK {
		t.Errorf("begin, the list (1,3) (2,1): %d", st)
	}
	for _, list := range [][]uint64{{3, 1, 1, 2}, {1, 2, 1, 1}, {1, 1, 1, 1}, {0, 1}, {1, 0}, {2, 1, 1, 1}} {
		if st := decideBeginRaw(dp, cp, nil, nil, unsafe.Pointer(&list[0]), uint64(len(list)/2)); st != statusBadCall {
			t.Errorf("begin, list %v: %d", list, st)
		}
	}
	if st := decideBeginRaw(dp, cp, nil, nil, nil, 0); st != statusOK {
		t.Errorf("begin, no segments: %d", st)
	}
	// A checkpoint or a head whose fields no decoder gives.
	one1 := []SegName{{1, 1}}
	for _, ck := range []CkpHeader{
		{Version: 1, Gen: 0, Seq: 1, Seg: 1, Off: 64}, {Version: 1, Gen: 1, Seq: 0, Seg: 1, Off: 64},
		{Version: 1, Gen: 1, Seq: 1, Seg: 0, Off: 64}, {Version: 1, Gen: 1, Seq: 1, Seg: 1, Off: 8},
		{Version: 1, Gen: 1, Seq: 1, Seg: 1, Off: 65}, {Version: 1, Gen: 1, Seq: 1, Seg: 1, Off: 1 << 63},
	} {
		if _, ok := tryDecision(p, &ck, nil, one1); ok {
			t.Errorf("begin, checkpoint %+v", ck)
		}
	}
	for _, lim := range []HeadSlot{
		{Version: 1, Counter: 1, Gen: 0, Seg: 1, EndOff: 64}, {Version: 1, Counter: 1, Gen: 1, Seg: 0, EndOff: 64},
		{Version: 1, Counter: 1, Gen: 1, Seg: 1, EndOff: 8}, {Version: 1, Counter: 1, Gen: 1, Seg: 1, EndOff: 65},
		{Version: 1, Counter: 1, Gen: 1, Seg: 1, EndOff: 1 << 63},
	} {
		if _, ok := tryDecision(p, nil, &lim, one1); ok {
			t.Errorf("begin, head %+v", lim)
		}
	}
	if st := decideBeginRaw(dp, cp, nil, nil, sp, 1); st != statusOK {
		t.Fatalf("begin: %d", st)
	}
	made := slices.Clone(dec)
	next := func(d []uint64, p *Params, ck, lim, segs unsafe.Pointer, n uint64, buf []byte, absent int32) (int, []uint64) {
		ev := sentinelEv()
		st := decideNextRaw(unsafe.Pointer(&d[0]), p, ck, lim, segs, n, bytesPtrOf(buf), uint64(len(buf)), absent, unsafe.Pointer(&ev[0]))
		return st, ev
	}
	// A bad call leaves no event: every word of it is 0.
	zero := func(ev []uint64) bool { return !slices.ContainsFunc(ev, func(w uint64) bool { return w != 0 }) }
	check := func(name string, st int, ev []uint64, d []uint64) {
		t.Helper()
		if st != statusBadCall || !zero(ev) || !slices.Equal(d, made) {
			t.Errorf("%s: status %d, event zero %v, context unchanged %v", name, st, zero(ev), slices.Equal(d, made))
		}
	}
	st, ev := next(slices.Clone(dec), cp, nil, nil, sp, 1, nil, 0)
	if st != statusOK || zero(ev) {
		t.Fatalf("a good call: %d %v", st, ev)
	}
	// Other inputs than those that the context was made for.
	other := []uint64{1, 2}
	d := slices.Clone(made)
	st, ev = next(d, &Params{Current: 1, MaxBody: 1 << 19}, nil, nil, sp, 1, nil, 0)
	check("other params", st, ev, d)
	st, ev = next(d, cp, nil, nil, unsafe.Pointer(&other[0]), 1, nil, 0)
	check("another list", st, ev, d)
	st, ev = next(d, cp, nil, nil, sp, 0, nil, 0)
	check("a shorter list", st, ev, d)
	ckh := []uint64{1, 1, 1, 64, 0, 0, 0, 0}
	st, ev = next(d, cp, unsafe.Pointer(&ckh[0]), nil, sp, 1, nil, 0)
	check("a checkpoint that was not there", st, ev, d)
	lh := make([]uint64, abi(4)/8)
	st, ev = next(d, cp, nil, unsafe.Pointer(&lh[0]), sp, 1, nil, 0)
	check("a head that was not there", st, ev, d)
	// A context that the core did not make.
	for i := range d {
		forged := slices.Clone(made)
		forged[i] ^= 1
		st, ev = next(forged, cp, nil, nil, sp, 1, nil, 0)
		if st != statusBadCall || !zero(ev) {
			t.Errorf("word %d of the context changed: %d", i, st)
		}
	}
	for _, f := range [][]uint64{make([]uint64, len(made)), slices.Repeat([]uint64{^uint64(0)}, len(made))} {
		st, ev = next(f, cp, nil, nil, sp, 1, nil, 0)
		if st != statusBadCall || !zero(ev) {
			t.Errorf("a context of %x: %d", f[:2], st)
		}
	}
	// Bytes: asked for none, or too many, or absent where a file is wanted.
	d = slices.Clone(made)
	st, ev = next(d, cp, nil, nil, sp, 1, seg, 0) // the first event asks for no bytes, and they are not looked at
	if st != statusOK || zero(ev) {
		t.Errorf("bytes that are not asked for: %d", st)
	}
	d = slices.Clone(made)
	st, ev = next(d, cp, nil, nil, sp, 1, nil, 1)
	check("absent where no file is asked", st, ev, d)
	st, ev = next(d, cp, nil, nil, sp, 1, nil, 2)
	check("absent that is not a flag", st, ev, d)
	st, ev = next(d, cp, nil, nil, sp, 1, seg, -1)
	check("absent that is negative", st, ev, d)
	// Counts that no Offset holds, with pointers that are not NULL: refused before anything is looked at.
	for _, n := range []uint64{1 << 41, 1<<62 + 1, 1 << 63, ^uint64(0)} {
		st, ev = next(d, cp, nil, nil, sp, n, nil, 0)
		check(fmt.Sprintf("%d segments", n), st, ev, d)
	}
	for _, l := range []uint64{1<<60 + 1, 1<<62 + 1, 1 << 63, ^uint64(0)} {
		ev = sentinelEv()
		st = decideNextRaw(unsafe.Pointer(&d[0]), cp, nil, nil, sp, 1, unsafe.Pointer(&seg[0]), l, 0, unsafe.Pointer(&ev[0]))
		check(fmt.Sprintf("%d bytes", l), st, ev, d)
	}
	if st := decideNextRaw(nil, nil, nil, nil, nil, 0, nil, 0, 0, nil); st != statusBadCall {
		t.Errorf("NULL everything: %d", st)
	}
	ev = sentinelEv()
	if st := decideNextRaw(nil, cp, nil, nil, sp, 1, nil, 0, 0, unsafe.Pointer(&ev[0])); st != statusBadCall || !zero(ev) {
		t.Errorf("NULL context: %d", st)
	}
	ev = sentinelEv()
	if st := decideNextRaw(dp, cp, nil, nil, sp, 1, nil, 5, 0, unsafe.Pointer(&ev[0])); st != statusBadCall || !zero(ev) {
		t.Errorf("NULL bytes with a length: %d", st)
	}
	if st := decideNextRaw(dp, cp, nil, nil, sp, 1, nil, 1<<61, 0, unsafe.Pointer(&ev[0])); st != statusBadCall || !zero(ev) {
		t.Errorf("a length over 2^60: %d", st)
	}
	if st := decideNextRaw(dp, cp, nil, nil, sp, 1, nil, 0, 0, nil); st != statusBadCall {
		t.Errorf("NULL event: %d", st)
	}
}

// The bytes that the core gets when a slice is empty are NULL.
func bytesPtrOf(b []byte) unsafe.Pointer {
	if len(b) == 0 {
		return nil
	}
	return unsafe.Pointer(&b[0])
}

// BenchmarkDecide measures the events of a decision per record, on a log of small records.
func BenchmarkDecide(b *testing.B) {
	p := Params{Current: 1, MaxBody: 1 << 20}
	seg, _, _ := tinySegment(p, 1, 1, 1, 77, 5000)
	segs := []SegName{{1, 1}}
	events := 0
	b.ResetTimer()
	for range b.N {
		d := BeginDecision(p, nil, nil, segs)
		buf := []byte(nil)
		for {
			ev := d.Next(buf, false)
			events++
			if ev.Kind == EventRead && !ev.HeadRead {
				buf = seg
			}
			if ev.Kind == EventRead && ev.HeadRead {
				buf = seg[:64]
			}
			if ev.Kind == EventDone {
				break
			}
		}
	}
	b.ReportMetric(float64(events)/float64(b.N)/5000, "events/record")
}

// BenchmarkDecideList measures an event of a decision against the length of the list of log/: the newest generation
// is read, and the older segments are only in the list, which every call checks again.
func BenchmarkDecideList(b *testing.B) {
	p := Params{Current: 1, MaxBody: 1 << 20}
	seg, _, _ := baseSegment(p, 3, 2000)
	for _, older := range []int{0, 100, 1000} {
		b.Run(fmt.Sprintf("%d segments", older+1), func(b *testing.B) {
			segs := make([]SegName, 0, older+1)
			for i := range older {
				segs = append(segs, SegName{1, uint64(i + 1)})
			}
			segs = append(segs, SegName{2, 1})
			events := 0
			b.ResetTimer()
			for range b.N {
				d := BeginDecision(p, nil, nil, segs)
				var buf []byte
				for {
					ev := d.Next(buf, false)
					events++
					if ev.Kind == EventRead {
						buf = seg
						if ev.HeadRead {
							buf = seg[:64]
						}
					}
					if ev.Kind == EventDone {
						break
					}
					if ev.Kind == EventFail {
						b.Fatalf("%+v", ev.Fail)
					}
				}
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(events), "ns/event")
		})
	}
}

// sealWords makes the check word of a context that has been changed, as the core makes it for the inputs, so that a
// forged context is one that only the validity of its numbers can refuse.
func sealWords(w []uint64, p Params, ck *CkpHeader, lim *HeadSlot, segs []SegName) {
	mix := func(h, v uint64) uint64 { return (h ^ v) * 0x100000001B3 }
	flag := func(b bool) uint64 {
		if b {
			return 1
		}
		return 0
	}
	h := uint64(0xCBF29CE484222325)
	h = mix(mix(h, uint64(p.Current)), uint64(p.MaxBody))
	h = mix(mix(h, flag(ck != nil)), flag(lim != nil))
	if ck != nil {
		for _, v := range []uint64{ck.Gen, ck.Seq, ck.Seg, ck.Off, uint64(ck.RecCRC)} {
			h = mix(h, v)
		}
	}
	if lim != nil {
		for _, v := range []uint64{lim.Gen, lim.Seg, lim.EndOff, lim.Seq, uint64(lim.RecCRC)} {
			h = mix(h, v)
		}
	}
	h = mix(h, uint64(len(segs)))
	for _, s := range segs {
		h = mix(mix(h, s.Gen), s.Index)
	}
	for _, v := range w[:len(w)-1] {
		h = mix(h, v)
	}
	w[len(w)-1] = h
}

// baseSegment is segment 1 of the generation 2: a base of one part, the end of the base, and commits.
func baseSegment(p Params, first uint64, commits int) (b []byte, offs []int, crcs []uint32) {
	const salt = 78
	b = PutSegHeader(p, SegHeader{Version: p.Current, Gen: 2, Index: 1, FirstSeq: first, Salt: salt})
	bodies := [][]byte{
		AppendUvarint(AppendUvarint(AppendBodyStart(nil, 2, first), 0), 0),
		AppendBaseEnd(AppendBodyStart(nil, 3, first), Counts{Parts: 1, NextEvent: 1}),
	}
	for i := range commits {
		bodies = append(bodies, AppendUvarint(AppendBodyStart(nil, 1, first+1+uint64(i)), 0))
	}
	for _, body := range bodies {
		offs = append(offs, len(b))
		b = AppendFrame(p, b, salt, body)
		crcs = append(crcs, binary.LittleEndian.Uint32(b[offs[len(offs)-1]+4:]))
	}
	return b, offs, crcs
}

// TestGuardsForged changes the words of a context that the core made, in the ways that a context of another program
// would differ, and seals it: the core must refuse it or go on, but never read outside its bytes or its list (a check
// that fails in the core aborts the process).
func TestGuardsForged(t *testing.T) {
	p := Params{Current: 1, MaxBody: 1 << 20}
	seg1, offs1, crcs1 := tinySegment(p, 1, 1, 1, 77, 4)
	seg2, offs2, crcs2 := baseSegment(p, 3, 2)
	files := map[SegName][]byte{{1, 1}: seg1, {2, 1}: seg2}
	serve := func(ev Event) []byte {
		b := files[SegName{ev.Gen, ev.Seg}]
		switch {
		case ev.HeadRead:
			return b[:min(64, len(b))]
		case ev.ReadTo >= 0:
			return b[:min(int(ev.ReadTo), len(b))]
		}
		return b
	}
	lists := [][]SegName{{{1, 1}}, {{1, 1}, {2, 1}}}
	ckLim := []struct {
		ck  *CkpHeader
		lim *HeadSlot
	}{
		{nil, nil},
		{&CkpHeader{Version: 1, RecCRC: crcs1[1], Gen: 1, Seq: 2, Seg: 1, Off: uint64(offs1[1])}, nil},
		{nil, &HeadSlot{Version: 1, Counter: 1, Gen: 1, Seg: 1, EndOff: uint64(offs1[3]), Seq: 3, RecCRC: crcs1[2]}},
		{&CkpHeader{Version: 1, RecCRC: crcs1[1], Gen: 1, Seq: 2, Seg: 1, Off: uint64(offs1[1])},
			&HeadSlot{Version: 1, Counter: 1, Gen: 1, Seg: 1, EndOff: uint64(offs1[3]), Seq: 3, RecCRC: crcs1[2]}},
		{&CkpHeader{Version: 1, RecCRC: crcs2[1], Gen: 2, Seq: 3, Seg: 1, Off: uint64(offs2[1])}, nil},
		{&CkpHeader{Version: 1, RecCRC: crcs2[2], Gen: 2, Seq: 4, Seg: 1, Off: uint64(offs2[2])},
			&HeadSlot{Version: 1, Counter: 1, Gen: 2, Seg: 1, EndOff: uint64(offs2[3]), Seq: 4, RecCRC: crcs2[2]}},
		{nil, &HeadSlot{Version: 1, Counter: 1, Gen: 1, Seg: 1, EndOff: uint64(offs1[3]), Seq: 3, RecCRC: crcs1[2]}},
	}
	bufs := [][]byte{nil, seg1, seg2, seg1[:64], seg1[:100], make([]byte, 24), seg1[:offs1[2]+5], seg2[:offs2[2]+1]}
	values := []uint64{0, 1, 2, 7, 8, 63, 64, 65, 100, 1 << 20, 1 << 32, 1<<60 - 1, 1 << 60, 1<<60 + 1, 1 << 62, 1<<63 - 1, 1 << 63,
		^uint64(0) - 1, ^uint64(0)}
	rng := rand.New(rand.NewPCG(5, 6))
	accepted, refused := 0, 0
	for _, segs := range lists {
		for _, in := range ckLim {
			if in.ck != nil && in.ck.Gen == 2 && len(segs) == 1 {
				continue
			}
			// The contexts that a decision passes through, with the bytes that go with each.
			d := BeginDecision(p, in.ck, in.lim, segs)
			type step struct {
				words []uint64
				buf   []byte
			}
			var steps []step
			var buf []byte
			for range 60 {
				steps = append(steps, step{d.words(), buf})
				ev := d.Next(buf, false)
				if ev.Kind == EventDone || ev.Kind == EventFail {
					break
				}
				if ev.Kind == EventRead {
					buf = serve(ev)
				}
			}
			for _, st := range steps {
				// What the core made is accepted when it is sealed again: the seal is the core's.
				same := slices.Clone(st.words)
				sealWords(same, p, in.ck, in.lim, segs)
				if !slices.Equal(same, st.words) {
					t.Fatalf("the seal of %x is %x", st.words, same)
				}
				for range 1000 {
					w := slices.Clone(st.words)
					for range 1 + rng.IntN(3) {
						i := rng.IntN(len(w) - 1)
						w[i] = values[rng.IntN(len(values))]
						if rng.IntN(4) == 0 {
							w[i] = st.words[i] + uint64(rng.IntN(5)) - 2
						}
					}
					sealWords(w, p, in.ck, in.lim, segs)
					f := BeginDecision(p, in.ck, in.lim, segs)
					f.setWords(w)
					b := bufs[rng.IntN(len(bufs))]
					if rng.IntN(2) == 0 {
						b = st.buf
					}
					if _, ok := f.tryNext(b, rng.IntN(8) == 0); !ok {
						refused++
					} else {
						accepted++
					}
				}
			}
		}
	}
	t.Logf("%d forged contexts refused, %d went on", refused, accepted)
	if refused == 0 || accepted == 0 {
		t.Error("the forged contexts do not reach both")
	}
}
