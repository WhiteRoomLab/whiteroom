//go:build linux && cgo && whiteroom_core

package core

import (
	"slices"
	"testing"
	"unsafe"
)

// commitFrame is the frame of a commit record with the sequence number seq and the ops that ops encodes.
func commitFrame(p Params, salt, seq uint64, ops ...OpIn) []byte {
	body := AppendUvarint(AppendBodyStart(nil, 1, seq), uint64(len(ops)))
	for i := range ops {
		body, _ = AppendOp(body, &ops[i])
	}
	return AppendFrame(p, nil, salt, body)
}

// baseWith is the frame of a base record with the sequence number seq, the part 0 and the ops.
func baseWith(p Params, salt, seq uint64, ops ...OpIn) []byte {
	body := AppendUvarint(AppendUvarint(AppendBodyStart(nil, 2, seq), 0), uint64(len(ops)))
	for i := range ops {
		body, _ = AppendOp(body, &ops[i])
	}
	return AppendFrame(p, nil, salt, body)
}

func segmentOf(p Params, gen, index, firstSeq, salt uint64, frames ...[]byte) []byte {
	return slices.Concat(append([][]byte{PutSegHeader(p, SegHeader{Gen: gen, Index: index, FirstSeq: firstSeq, Salt: salt})}, frames...)...)
}

// scanAll calls Next until the segment ends or the scan does, and returns the events, the last being End, Torn or
// GapToEnd.
func scanAll(t *testing.T, s *Salvage, p Params, b []byte) []SalvageEvent {
	t.Helper()
	var out []SalvageEvent
	for range 1000 {
		e := s.Next(p, b)
		out = append(out, e)
		if e.Kind == ScanEnd || e.Kind == ScanTorn || e.Kind == ScanGapToEnd {
			return out
		}
	}
	t.Fatal("the scan does not end")
	return nil
}

func kinds(es []SalvageEvent) []SalvageKind {
	var out []SalvageKind
	for _, e := range es {
		out = append(out, e.Kind)
	}
	return out
}

func TestSalvageScanGo(t *testing.T) {
	p := Params{2, 1 << 20}
	const salt = 77
	f1, f2, f3, f4 := commitFrame(p, salt, 1), commitFrame(p, salt, 2), commitFrame(p, salt, 3), commitFrame(p, salt, 4)
	seg := segmentOf(p, 1, 1, 1, salt, f1, f2, f3)
	cut := slices.Concat(segmentOf(p, 1, 1, 1, salt, f1, f2), f3[:len(f3)-3])
	off3 := uint64(SegHeaderSize + len(f1) + len(f2))

	begin := func(last bool, b []byte) *Salvage {
		s := NewSalvage(1, false, 0)
		info := s.Segment(p, b, 1, last)
		if info.Decision != DecisionScan || info.Salt != salt || info.Fail != nil {
			t.Fatalf("the header: %+v", info)
		}
		return s
	}

	es := scanAll(t, begin(true, seg), p, seg)
	if !slices.Equal(kinds(es), []SalvageKind{ScanRecord, ScanRecord, ScanRecord, ScanEnd}) {
		t.Fatalf("a whole segment: %+v", es)
	}
	for i, e := range es[:3] {
		if e.Seq != uint64(i+1) || e.Typ != 1 || e.Lost || e.Len != uint64(len(f1)) || e.BodyLen != 9+1 || e.Pad != 0 ||
			e.SalvageSeq.Seq != uint64(i+1) || e.SalvageSeq.Base {
			t.Errorf("record %d: %+v", i+1, e)
		}
	}
	if e := es[3]; e.Kind != ScanEnd || e.SalvageSeq.Seq != 3 {
		t.Errorf("the end: %+v", e)
	}

	es = scanAll(t, begin(true, cut), p, cut)
	if !slices.Equal(kinds(es), []SalvageKind{ScanRecord, ScanRecord, ScanTorn}) || es[2].Off != off3 {
		t.Fatalf("a torn tail: %+v", es)
	}
	es = scanAll(t, begin(false, cut), p, cut)
	if !slices.Equal(kinds(es), []SalvageKind{ScanRecord, ScanRecord, ScanGapToEnd}) || es[2].Off != off3 ||
		es[2].Len != uint64(len(f3)-3) || es[2].Why == nil || es[2].Why.Reason(cut) != "truncated record" {
		t.Fatalf("damage up to the end: %+v", es)
	}

	// After a torn tail and after damage up to the end, the scan is at its end.
	for _, last := range []bool{true, false} {
		s := begin(last, cut)
		scanAll(t, s, p, cut)
		if e := s.Next(p, cut); e.Kind != ScanEnd {
			t.Errorf("after the end, last %v: %+v", last, e)
		}
	}

	// A record that can be read after the damage: it is no torn tail, and a record is lost before it.
	hole := slices.Concat(segmentOf(p, 1, 1, 1, salt, f1, f2), make([]byte, 8), f4)
	es = scanAll(t, begin(true, hole), p, hole)
	if !slices.Equal(kinds(es), []SalvageKind{ScanRecord, ScanRecord, ScanGap, ScanRecord, ScanEnd}) {
		t.Fatalf("a record after the damage: %+v", es)
	}
	if g := es[2]; g.Off != off3 || g.Len != 8 || g.Why == nil || g.Why.Reason(hole) != "bad record length 0" {
		t.Errorf("the damage: %+v", g)
	}
	if r := es[3]; r.Seq != 4 || !r.Lost || r.LostFirst != 3 || r.LostLast != 3 || r.Off != off3+8 {
		t.Errorf("the record after the damage: %+v", r)
	}

	// The record of the checkpoint was not read: what cannot be read is no torn tail.
	s := NewSalvage(1, true, 3)
	if info := s.Segment(p, cut, 1, true); info.Decision != DecisionScan {
		t.Fatal(info)
	}
	es = scanAll(t, s, p, cut)
	if !slices.Equal(kinds(es), []SalvageKind{ScanRecord, ScanRecord, ScanGapToEnd}) {
		t.Fatalf("a torn tail that the checkpoint names: %+v", es)
	}

	// Events of a record that the checkpoint covers must follow the last event number.
	ev := func(n, seq uint64) OpIn { return OpIn{Code: 5, Number: n, Seq: seq, Value: []byte("e")} }
	withEvents := slices.Concat(segmentOf(p, 1, 1, 1, salt, commitFrame(p, salt, 1, ev(1, 1), ev(2, 1)),
		commitFrame(p, salt, 2, ev(2, 2))), commitFrame(p, salt, 3, ev(3, 3)))
	s = NewSalvage(1, true, 2)
	if info := s.Segment(p, withEvents, 1, false); info.Decision != DecisionScan {
		t.Fatal(info)
	}
	es = scanAll(t, s, p, withEvents)
	if !slices.Equal(kinds(es), []SalvageKind{ScanRecord, ScanGap, ScanRecord, ScanEnd}) {
		t.Fatalf("events: %+v", es)
	}
	if e := es[0]; e.EvLo != 1 || e.EvHi != 2 || e.LastEvent != 2 {
		t.Errorf("the events of the first record: %+v", e)
	}
	if g := es[1]; g.Why == nil || g.Why.Reason(withEvents) != "event number 2, want 3 or more" {
		t.Errorf("the second record: %+v", g)
	}
	if e := es[2]; e.Seq != 3 || !e.Lost || e.LostFirst != 2 || e.LostLast != 2 || e.EvLo != 3 {
		t.Errorf("the third record: %+v", e)
	}

	// The records that cannot come next: the number 2^64-1 is no event number, the sequence number of an event of a base is
	// from 1 to that of the record, and the order of the records, their events and their parts. The checkpoint covers
	// them all, and the scan ends in the last frame, with its reason.
	basePart := func(seq, part uint64) []byte {
		return AppendFrame(p, nil, salt, AppendUvarint(AppendUvarint(AppendBodyStart(nil, 2, seq), part), 0))
	}
	for _, c := range []struct {
		name   string
		frames [][]byte
		gen    uint64
		first  uint64
		want   string
	}{
		{"the last number", [][]byte{commitFrame(p, salt, 1, ev(^uint64(0), 1))}, 1, 1, "event number 18446744073709551615, want 1 or more"},
		{"a commit with another sequence number", [][]byte{commitFrame(p, salt, 1, ev(1, 2))}, 1, 1, "event sequence 2, want 1"},
		{"a commit with a lower sequence number", [][]byte{commitFrame(p, salt, 2, ev(1, 1))}, 1, 1, "event sequence 1, want 2"},
		{"a base event without a sequence number", [][]byte{baseWith(p, salt, 5, ev(1, 0))}, 2, 5, "event sequence 0, want 1 to 5"},
		{"a base event after the base", [][]byte{baseWith(p, salt, 5, ev(1, 6))}, 2, 5, "event sequence 6, want 1 to 5"},
		// A refusal is kept: the later event, which would be accepted, does not clear it.
		{"a refused event before an accepted one", [][]byte{commitFrame(p, salt, 1, ev(1, 1), ev(2, 1)),
			commitFrame(p, salt, 2, ev(1, 2), ev(5, 2))}, 1, 1, "event number 1, want 3 or more"},
		{"two events with one number", [][]byte{commitFrame(p, salt, 1, ev(1, 1), ev(2, 1)),
			commitFrame(p, salt, 2, ev(3, 2), ev(3, 2))}, 1, 1, "event number 3, want 4 or more"},
		// The order is checked before the events.
		{"a commit again", [][]byte{commitFrame(p, salt, 1, ev(1, 1)), commitFrame(p, salt, 1, ev(1, 1))}, 1, 1, "sequence 1, want 2"},
		{"a base record of another sequence number", [][]byte{basePart(6, 0)}, 2, 5, "sequence 6, want 5"},
		{"a base part again", [][]byte{basePart(5, 0), basePart(5, 0)}, 2, 5, "base part 0, want 1"},
		{"a base-end with fewer parts", [][]byte{basePart(5, 0), basePart(5, 1), AppendFrame(p, nil, salt,
			AppendBaseEnd(AppendBodyStart(nil, 3, 5), Counts{Parts: 1, NextEvent: 1}))}, 2, 5,
			"the base of generation 2 does not match its end record"},
	} {
		b := segmentOf(p, c.gen, 1, c.first, salt, c.frames...)
		s := NewSalvage(c.gen, true, 9)
		s.Segment(p, b, 1, false)
		es := scanAll(t, s, p, b)
		if len(es) != len(c.frames) || es[len(es)-1].Kind != ScanGapToEnd || es[len(es)-1].Why == nil ||
			es[len(es)-1].Why.Reason(b) != c.want {
			t.Errorf("%s: %+v", c.name, es)
		}
	}
	// An event numbered 0 does not move the last event number.
	{
		b := segmentOf(p, 1, 1, 1, salt, commitFrame(p, salt, 1, ev(3, 1)), commitFrame(p, salt, 2, ev(5, 2), ev(0, 2)))
		s := NewSalvage(1, false, 0)
		s.Segment(p, b, 1, false)
		if es := scanAll(t, s, p, b); len(es) != 3 || es[1].Kind != ScanRecord || es[1].EvLo != 5 || es[1].EvHi != 0 || es[1].LastEvent != 3 {
			t.Errorf("an event numbered 0 last: %+v", es)
		}
	}
	{
		b := segmentOf(p, 2, 1, 5, salt, baseWith(p, salt, 5, ev(1, 0)))
		unchecked := NewSalvage(2, false, 0)
		unchecked.Segment(p, b, 1, false)
		if es := scanAll(t, unchecked, p, b); len(es) != 2 || es[0].Kind != ScanRecord || es[0].EvLo != 1 {
			t.Errorf("the events of a record that the checkpoint does not cover are not checked: %+v", es)
		}
	}

	// The base of a generation after the first: the first segment gives S.
	baseSeg := func(parts ...[]byte) []byte { return segmentOf(p, 2, 1, 5, salt, parts...) }
	base := AppendFrame(p, nil, salt, AppendUvarint(AppendUvarint(AppendBodyStart(nil, 2, 5), 0), 0))
	counts := Counts{Parts: 1, Keys: 2, Objects: 3, Events: 4, NextEvent: 5}
	end := AppendFrame(p, nil, salt, AppendBaseEnd(AppendBodyStart(nil, 3, 5), counts))
	b2 := baseSeg(base, end, commitFrame(p, salt, 6))
	s = NewSalvage(2, false, 0)
	info := s.Segment(p, b2, 1, true)
	if info.Decision != DecisionFirst || info.FirstSeq != 5 || info.Seq != 5 || !s.SalvageSeq().Base {
		t.Fatalf("the first segment of a base: %+v", info)
	}
	es = scanAll(t, s, p, b2)
	if !slices.Equal(kinds(es), []SalvageKind{ScanRecord, ScanRecord, ScanRecord, ScanEnd}) {
		t.Fatalf("a base: %+v", es)
	}
	if o := es[0].SalvageSeq; o.Seq != 5 || !o.Base || o.Part != 1 {
		t.Errorf("after the base record: %+v", o)
	}
	if o := es[1].SalvageSeq; o.Seq != 5 || o.Base || es[1].Typ != 3 || es[1].Counts != counts {
		t.Errorf("after the end of the base: %+v %+v", o, es[1])
	}

	// A record whose padding is damaged, in any byte of it, is read, and the padding is told.
	for i := len(f1) - 6; i < len(f1); i++ {
		damaged := slices.Clone(f1)
		damaged[i] = 1
		b := segmentOf(p, 1, 1, 1, salt, damaged)
		s := NewSalvage(1, false, 0)
		s.Segment(p, b, 1, true)
		es := scanAll(t, s, p, b)
		if !slices.Equal(kinds(es), []SalvageKind{ScanRecord, ScanEnd}) || es[0].Pad != 6 || es[0].Len != uint64(len(f1)) {
			t.Errorf("the byte %d of the padding is not zero: %+v", i, es)
		}
	}

	// A body of the bound is read, and one byte more is a length that a crash can leave.
	tight := Params{2, 200}
	bodyOf := func(seq uint64, n int) []byte {
		for v := range 300 {
			body := AppendUvarint(AppendBodyStart(nil, 1, seq), 1)
			body, _ = AppendOp(body, &OpIn{Code: 5, Number: 1, Seq: seq, Value: make([]byte, v)})
			if len(body) == n {
				return body
			}
		}
		t.Fatalf("no body of %d bytes", n)
		return nil
	}
	for _, c := range []struct {
		n    int
		want []SalvageKind
	}{{200, []SalvageKind{ScanRecord, ScanEnd}}, {201, []SalvageKind{ScanTorn}},
		{199, []SalvageKind{ScanRecord, ScanEnd}}} {
		b := slices.Concat(PutSegHeader(tight, SegHeader{Gen: 1, Index: 1, FirstSeq: 1, Salt: salt}),
			AppendFrame(Params{2, 1 << 20}, nil, salt, bodyOf(1, c.n)))
		s := NewSalvage(1, false, 0)
		if info := s.Segment(tight, b, 1, true); info.Decision != DecisionScan {
			t.Fatal(info)
		}
		if es := scanAll(t, s, tight, b); !slices.Equal(kinds(es), c.want) {
			t.Errorf("a body of %d bytes with the bound 200: %+v", c.n, es)
		}
	}

	// The part after the last part number that a base record can have is that number.
	maxPart := AppendFrame(p, nil, salt, AppendUvarint(AppendUvarint(AppendBodyStart(nil, 2, 5), ^uint64(0)), 0))
	s = NewSalvage(2, false, 0)
	b3 := baseSeg(maxPart)
	s.Segment(p, b3, 1, true)
	es = scanAll(t, s, p, b3)
	if len(es) != 2 || es[0].Kind != ScanRecord || !es[0].Lost ||
		es[0].SalvageSeq.Part != ^uint64(0) || es[0].Part != ^uint64(0) {
		t.Errorf("a base record with the part 2^64-1: %+v", es)
	}

	// The headers.
	torn := slices.Concat(make([]byte, 8), make([]byte, 56))
	for _, c := range []struct {
		name  string
		b     []byte
		index uint64
		last  bool
		want  SalvageDecision
	}{
		{"zero header, last, index 2", torn, 2, true, DecisionTornSegment},
		{"zero header, last, index 1", torn, 1, true, DecisionGapWhole},
		{"zero header, not last", torn, 2, false, DecisionGapWhole},
		{"empty", nil, 2, true, DecisionTornSegment},
		{"another index", segmentOf(p, 1, 3, 1, salt, f1), 2, true, DecisionGapWhole},
		{"another index, no frame", segmentOf(p, 1, 3, 1, salt), 2, true, DecisionTornSegment},
	} {
		s := NewSalvage(1, false, 0)
		if info := s.Segment(p, c.b, c.index, c.last); info.Decision != c.want || (c.want == DecisionGapWhole) != (info.Fail != nil) {
			t.Errorf("%s: %+v", c.name, info)
		}
	}
	if info := NewSalvage(1, false, 0).Segment(p, seg, 1, false); info.Seq != 0 || info.FirstSeq != 1 {
		t.Errorf("the order after the header of generation 1: %+v", info)
	}
	padded := slices.Clone(f1)
	padded[len(padded)-1] = 1
	lostPadded := segmentOf(p, 1, 1, 1, salt, padded)
	lostPadded[SegHeaderSize-1] ^= 1
	if info := NewSalvage(1, false, 0).Segment(p, lostPadded, 1, false); info.Decision != DecisionRescued || info.Salt != salt {
		t.Errorf("a lost header, and a first frame with damaged padding: %+v", info)
	}
	lost := slices.Clone(seg)
	lost[SegHeaderSize-1] ^= 1
	s = NewSalvage(1, false, 0)
	if info := s.Segment(p, lost, 1, false); info.Decision != DecisionRescued || info.Salt != salt {
		t.Errorf("a lost header with a frame after it: %+v", info)
	}
	if es := scanAll(t, s, p, lost); len(es) != 4 || es[0].Seq != 1 {
		t.Errorf("a rescued segment: %+v", es)
	}
	lost = lost[:SegHeaderSize]
	if info := NewSalvage(1, false, 0).Segment(p, lost, 1, false); info.Decision != DecisionGapWhole || info.Fail.Reason(lost) != "bad header CRC" {
		t.Errorf("a lost header and no frame: %+v", info)
	}
	newer := PutSegHeader(Params{9, p.MaxBody}, SegHeader{Gen: 1, Index: 1, Salt: salt})
	if info := NewSalvage(1, false, 0).Segment(p, newer, 1, false); !info.IsVersion || info.Decision != DecisionVersion || info.Fail.Version() != 9 {
		t.Errorf("a newer version: %+v", info)
	}
}

func TestCheckpointFitGo(t *testing.T) {
	p := Params{2, 1 << 20}
	const salt = 5
	f1, f2 := commitFrame(p, salt, 1), commitFrame(p, salt, 2)
	seg := segmentOf(p, 1, 1, 1, salt, f1, f2)
	crc := func(f []byte) uint32 { return uint32(f[4]) | uint32(f[5])<<8 | uint32(f[6])<<16 | uint32(f[7])<<24 }
	unreadable := AppendFrame(p, nil, salt, AppendBodyStart(nil, 7, 2))
	padded := slices.Clone(f1)
	padded[len(padded)-1] = 1
	baseRecord := baseWith(p, salt, 5)
	endOfBase := AppendFrame(p, nil, salt, AppendBaseEnd(AppendBodyStart(nil, 3, 5), Counts{Parts: 1, NextEvent: 1}))
	off2 := uint64(SegHeaderSize + len(f1))
	ck := CkpHeader{Gen: 1, Seq: 2, Seg: 1, Off: off2, RecCRC: crc(f2)}
	for _, c := range []struct {
		name    string
		present bool
		b       []byte
		ck      CkpHeader
		use     bool
		n       int
	}{
		{"the record is there", true, seg, ck, true, len(f2)},
		{"the segment is gone", false, nil, ck, true, 0},
		{"another CRC", true, seg, CkpHeader{Gen: 1, Seq: 2, Seg: 1, Off: off2, RecCRC: crc(f2) + 1}, false, 0},
		{"another sequence number", true, seg, CkpHeader{Gen: 1, Seq: 3, Seg: 1, Off: off2, RecCRC: crc(f2)}, false, 0},
		{"the segment starts after it", true, segmentOf(p, 1, 1, 3, salt, f1, f2), ck, false, 0},
		{"the end of the segment", true, seg[:off2], ck, true, 0},
		{"not a frame", true, slices.Concat(seg[:off2], f2[:5]), ck, true, 0},
		{"the first record", true, seg, CkpHeader{Gen: 1, Seq: 1, Seg: 1, Off: SegHeaderSize, RecCRC: crc(f1)}, true, len(f1)},
		{"the first record, S", true, seg, CkpHeader{Gen: 1, Seq: 2, Seg: 1, Off: SegHeaderSize, RecCRC: crc(f1)}, false, 0},
		{"the first record, and the header names another sequence number", true, segmentOf(p, 1, 1, 1, salt, f2),
			CkpHeader{Gen: 1, Seq: 2, Seg: 1, Off: SegHeaderSize, RecCRC: crc(f2)}, false, 0},
		{"the end of a base, in generation 2", true, segmentOf(p, 2, 1, 5, salt, endOfBase),
			CkpHeader{Gen: 2, Seq: 5, Seg: 1, Off: SegHeaderSize, RecCRC: crc(endOfBase)}, true, len(endOfBase)},
		{"the end of a base, in generation 1", true, segmentOf(p, 1, 1, 5, salt, endOfBase),
			CkpHeader{Gen: 1, Seq: 5, Seg: 1, Off: SegHeaderSize, RecCRC: crc(endOfBase)}, false, 0},
		{"a base record", true, segmentOf(p, 2, 1, 5, salt, baseRecord),
			CkpHeader{Gen: 2, Seq: 5, Seg: 1, Off: SegHeaderSize, RecCRC: crc(baseRecord)}, false, 0},
		{"a header that cannot be read", true, seg[:30], ck, true, 0},
		// The CRC is compared before the body is read.
		{"another CRC, a body that cannot be read", true, segmentOf(p, 1, 1, 2, salt, unreadable),
			CkpHeader{Gen: 1, Seq: 2, Seg: 1, Off: SegHeaderSize, RecCRC: crc(unreadable) + 1}, false, 0},
		{"its CRC, a body that cannot be read", true, segmentOf(p, 1, 1, 2, salt, unreadable),
			CkpHeader{Gen: 1, Seq: 2, Seg: 1, Off: SegHeaderSize, RecCRC: crc(unreadable)}, true, 0},
		{"the record with damaged padding", true, segmentOf(p, 1, 1, 1, salt, padded),
			CkpHeader{Gen: 1, Seq: 1, Seg: 1, Off: SegHeaderSize, RecCRC: crc(padded)}, true, len(padded)},
	} {
		use, n, f := CheckpointFit(p, c.present, c.b, c.ck)
		if f != nil || use != c.use || n != c.n {
			t.Errorf("%s: %v, %d, %v", c.name, use, n, f)
		}
	}
	newer := PutSegHeader(Params{9, p.MaxBody}, SegHeader{Gen: 1, Index: 1, Salt: salt})
	if use, n, f := CheckpointFit(p, true, newer, ck); f == nil || f.Kind != KindVersion || f.Version() != 9 || use || n != 0 {
		t.Errorf("a version that is not read: %v, %d, %v", use, n, f)
	}
}

func TestGuardsSalvage(t *testing.T) {
	good := &Params{2, 1 << 20}
	const salt = 5
	f1 := commitFrame(*good, salt, 1)
	seg := segmentOf(*good, 1, 1, 1, salt, f1)
	sp := unsafe.Pointer(&seg[0])
	sizes := map[string]uint64{"ctx": abiSalvage()[0].ada, "seg": abiSalvage()[1].ada, "event": abiSalvage()[2].ada, "failure": abi(2)}
	big := []uint64{1<<60 + 1, 1 << 62, 1<<62 + 1, 1 << 63, ^uint64(0)}

	newCtx := func() *Salvage { return NewSalvage(1, true, 7) }
	ctxPtr := func(s *Salvage) unsafe.Pointer { return unsafe.Pointer(&s.c) }
	sg := sentinel(sizes["seg"])
	segp := unsafe.Pointer(&sg[0])
	ev := sentinel(sizes["event"])
	evp := unsafe.Pointer(&ev[0])

	// wr_salvage_begin.
	if st := salvageBeginRaw(nil, 1, 0, 0); st != statusBadCall {
		t.Errorf("begin, NULL context: %d", st)
	}
	bad := &Salvage{}
	if st := salvageBeginRaw(ctxPtr(bad), 1, 2, 0); st != statusBadCall {
		t.Errorf("begin, use_ck 2: %d", st)
	}
	if st := salvageSegmentRaw(ctxPtr(bad), sp, uint64(len(seg)), good, 1, 0, segp); st != statusBadCall {
		t.Errorf("a context that a bad call of begin left: %d", st)
	}

	// wr_salvage_segment.
	type segCall struct {
		name  string
		ctx   unsafe.Pointer
		b     unsafe.Pointer
		n     uint64
		p     *Params
		last  uint32
		out   unsafe.Pointer
		valid bool
	}
	s := newCtx()
	calls := []segCall{
		{"a good call", ctxPtr(s), sp, uint64(len(seg)), good, 1, segp, true},
		{"NULL context", nil, sp, uint64(len(seg)), good, 0, segp, false},
		{"NULL output", ctxPtr(s), sp, uint64(len(seg)), good, 0, nil, false},
		{"NULL buffer", ctxPtr(s), nil, uint64(len(seg)), good, 0, segp, false},
		{"NULL params", ctxPtr(s), sp, uint64(len(seg)), nil, 0, segp, false},
		{"last 2", ctxPtr(s), sp, uint64(len(seg)), good, 2, segp, false},
		{"a context that begin did not make", unsafe.Pointer(&make([]uint64, sizes["ctx"]/8)[0]), sp, uint64(len(seg)), good, 0, segp, false},
	}
	for _, n := range big {
		calls = append(calls, segCall{"length", ctxPtr(s), sp, n, good, 0, segp, false})
	}
	for _, bp := range badParams {
		calls = append(calls, segCall{"params", ctxPtr(s), sp, uint64(len(seg)), &bp, 0, segp, false})
	}
	for _, c := range calls {
		refill(sg)
		st := salvageSegmentRaw(c.ctx, c.b, c.n, c.p, 1, c.last, c.out)
		switch {
		case c.valid && st != statusOK:
			t.Errorf("segment, %s: %d", c.name, st)
		case !c.valid && st != statusBadCall:
			t.Errorf("segment, %s: %d", c.name, st)
		case !c.valid && c.out != nil && !zeroPrefix(sg, sizes["seg"]):
			t.Errorf("segment, %s: the output is not zero", c.name)
		}
	}
	// A context with a flag that is not 0 or 1 is not one that begin made.
	for i, mut := range []func(c *Salvage){
		func(c *Salvage) { c.c.base = 2 },
		func(c *Salvage) { c.c.use_ck = 2 },
		func(c *Salvage) { c.c.last = 2 },
		func(c *Salvage) { c.c.tag++ },
		func(c *Salvage) { c.c.len = 1<<60 + 1 },
		func(c *Salvage) { c.c.pos = 1<<60 + 1 },
	} {
		forged := newCtx()
		mut(forged)
		if st := salvageSegmentRaw(ctxPtr(forged), sp, uint64(len(seg)), good, 1, 0, segp); st != statusBadCall {
			t.Errorf("segment, forged context %d: %d", i, st)
		}
		if st := salvageNextRaw(ctxPtr(forged), sp, uint64(len(seg)), good, evp); st != statusBadCall {
			t.Errorf("next, forged context %d: %d", i, st)
		}
	}

	// wr_salvage_next: only after a segment was made the context's.
	fresh := newCtx()
	refill(ev)
	if st := salvageNextRaw(ctxPtr(fresh), sp, uint64(len(seg)), good, evp); st != statusBadCall || !zeroPrefix(ev, sizes["event"]) {
		t.Errorf("next, before a segment: %d", st)
	}
	scanning := newCtx()
	if info := scanning.Segment(*good, seg, 1, true); info.Decision != DecisionScan {
		t.Fatal(info)
	}
	for _, c := range []struct {
		name string
		ctx  unsafe.Pointer
		b    unsafe.Pointer
		n    uint64
		p    *Params
		out  unsafe.Pointer
	}{
		{"NULL context", nil, sp, uint64(len(seg)), good, evp},
		{"NULL output", ctxPtr(scanning), sp, uint64(len(seg)), good, nil},
		{"NULL buffer", ctxPtr(scanning), nil, uint64(len(seg)), good, evp},
		{"NULL params", ctxPtr(scanning), sp, uint64(len(seg)), nil, evp},
		{"another length", ctxPtr(scanning), sp, uint64(len(seg)) - 1, good, evp},
		{"a longer buffer", ctxPtr(scanning), sp, uint64(len(seg)) + 1, good, evp},
	} {
		refill(ev)
		if st := salvageNextRaw(c.ctx, c.b, c.n, c.p, c.out); st != statusBadCall || (c.out != nil && !zeroPrefix(ev, sizes["event"])) {
			t.Errorf("next, %s: %d", c.name, st)
		}
	}
	for _, n := range big {
		refill(ev)
		if st := salvageNextRaw(ctxPtr(scanning), sp, n, good, evp); st != statusBadCall || !zeroPrefix(ev, sizes["event"]) {
			t.Errorf("next, length %d: %d", n, st)
		}
	}
	for _, p := range badParams {
		refill(ev)
		if st := salvageNextRaw(ctxPtr(scanning), sp, uint64(len(seg)), &p, evp); st != statusBadCall || !zeroPrefix(ev, sizes["event"]) {
			t.Errorf("next, params %+v: %d", p, st)
		}
	}
	for i, mut := range []func(c *Salvage){
		func(c *Salvage) { c.c.check++ },
		func(c *Salvage) { c.c.len++ },
		func(c *Salvage) { c.c.pos = c.c.len + 1 },
		func(c *Salvage) { c.c.len = 0; c.c.check = 0 },
	} {
		forged := &Salvage{c: scanning.c}
		mut(forged)
		if st := salvageNextRaw(ctxPtr(forged), sp, uint64(len(seg)), good, evp); st != statusBadCall {
			t.Errorf("next, forged scan %d: %d", i, st)
		}
	}
	// A context that points anywhere inside the segment is still safe: Go may set the position to any offset.
	for pos := range uint64(len(seg) + 1) {
		forged := &Salvage{c: scanning.c}
		(*[10]uint64)(unsafe.Pointer(&forged.c))[7] = pos // the 8th word of wr_salvage is pos
		if st := salvageNextRaw(ctxPtr(forged), sp, uint64(len(seg)), good, evp); st != statusOK {
			t.Errorf("next, position %d: %d", pos, st)
		}
	}
	// A buffer is the segment's if it has its length and the salt of its header; anything else of it is read as it is.
	garbage := slices.Repeat([]byte{0xff}, len(seg))
	elsewhere := segmentOf(*good, 1, 1, 1, salt+1, f1)
	if len(elsewhere) != len(seg) {
		t.Fatal("the segments differ in length")
	}
	for name, b := range map[string][]byte{"garbage": garbage, "another salt": elsewhere} {
		refill(ev)
		if st := salvageNextRaw(ctxPtr(scanning), unsafe.Pointer(&b[0]), uint64(len(b)), good, evp); st != statusBadCall ||
			!zeroPrefix(ev, sizes["event"]) {
			t.Errorf("next, %s: %d", name, st)
		}
	}
	damaged := slices.Clone(seg)
	damaged[len(damaged)-1] ^= 1
	if st := salvageNextRaw(ctxPtr(scanning), unsafe.Pointer(&damaged[0]), uint64(len(damaged)), good, evp); st != statusOK {
		t.Errorf("next, a segment with the salt and the length: %d", st)
	}
	// A context for a buffer that is too short to have a header is forged, whatever its length and check word say (the
	// words of wr_salvage: the 8th is pos, the 9th len and the 10th check, which is len and a constant).
	for _, n := range []uint64{0, 10, SegHeaderSize - 1} {
		forged := &Salvage{c: scanning.c}
		w := (*[10]uint64)(unsafe.Pointer(&forged.c))
		w[9] ^= w[8] ^ n
		w[8], w[7] = n, 0
		refill(ev)
		if st := salvageNextRaw(ctxPtr(forged), sp, n, good, evp); st != statusBadCall || !zeroPrefix(ev, sizes["event"]) {
			t.Errorf("next, a context for %d bytes: %d", n, st)
		}
	}

	// An empty buffer, with and without a pointer.
	empty := newCtx()
	if st := salvageSegmentRaw(ctxPtr(empty), nil, 0, good, 2, 1, segp); st != statusOK {
		t.Errorf("segment, empty: %d", st)
	}

	// wr_salvage_fit.
	var use uint32
	var fl uint64
	f := sentinel(sizes["failure"])
	fp := unsafe.Pointer(&f[0])
	cck := [7]uint64{1, 1, 1, SegHeaderSize} // the words of a wr_ckp_header: gen, seq, seg, off, then body_len and 4 x 32 bits
	ckp := unsafe.Pointer(&cck[0])
	for _, c := range []struct {
		name    string
		present uint32
		b       unsafe.Pointer
		n       uint64
		p       *Params
		ck      unsafe.Pointer
		use     unsafe.Pointer
		fl      unsafe.Pointer
		f       unsafe.Pointer
		valid   bool
	}{
		{"a good call", 1, sp, uint64(len(seg)), good, ckp, unsafe.Pointer(&use), unsafe.Pointer(&fl), fp, true},
		{"absent", 0, nil, 0, good, ckp, unsafe.Pointer(&use), unsafe.Pointer(&fl), fp, true},
		{"absent, with a buffer", 0, sp, uint64(len(seg)), good, ckp, unsafe.Pointer(&use), unsafe.Pointer(&fl), fp, true},
		{"present 2", 2, sp, uint64(len(seg)), good, ckp, unsafe.Pointer(&use), unsafe.Pointer(&fl), fp, false},
		{"NULL buffer", 1, nil, uint64(len(seg)), good, ckp, unsafe.Pointer(&use), unsafe.Pointer(&fl), fp, false},
		{"NULL params", 1, sp, uint64(len(seg)), nil, ckp, unsafe.Pointer(&use), unsafe.Pointer(&fl), fp, false},
		{"NULL checkpoint", 1, sp, uint64(len(seg)), good, nil, unsafe.Pointer(&use), unsafe.Pointer(&fl), fp, false},
		{"NULL use", 1, sp, uint64(len(seg)), good, ckp, nil, unsafe.Pointer(&fl), fp, false},
		{"NULL length", 1, sp, uint64(len(seg)), good, ckp, unsafe.Pointer(&use), nil, fp, false},
		{"NULL failure", 1, sp, uint64(len(seg)), good, ckp, unsafe.Pointer(&use), unsafe.Pointer(&fl), nil, false},
		{"bad params", 1, sp, uint64(len(seg)), &badParams[0], ckp, unsafe.Pointer(&use), unsafe.Pointer(&fl), fp, false},
	} {
		use, fl = 7, 7
		refill(f)
		st := salvageFitRaw(c.present, c.b, c.n, c.p, c.ck, c.use, c.fl, c.f)
		switch {
		case c.valid && st != statusOK:
			t.Errorf("fit, %s: %d", c.name, st)
		case !c.valid && st != statusBadCall:
			t.Errorf("fit, %s: %d", c.name, st)
		case !c.valid && c.use != nil && c.fl != nil && c.f != nil && (use != 0 || fl != 0 || !zeroPrefix(f, sizes["failure"])):
			t.Errorf("fit, %s: the outputs are not zero", c.name)
		}
	}
	for _, n := range big {
		use, fl = 7, 7
		if st := salvageFitRaw(1, sp, n, good, ckp, unsafe.Pointer(&use), unsafe.Pointer(&fl), fp); st != statusBadCall || use != 0 || fl != 0 {
			t.Errorf("fit, length %d: %d", n, st)
		}
	}
}

// TestSalvageEdgesGo reads the bodies and the headers that sit at the edges of what a decoder refuses.
func TestSalvageEdgesGo(t *testing.T) {
	p := Params{2, 1 << 20}
	const salt = 9
	scan := func(gen uint64, last bool, b []byte) []SalvageEvent {
		s := NewSalvage(gen, false, 0)
		if info := s.Segment(p, b, 1, last); !info.Decision.Scans() {
			t.Fatalf("the header: %+v", info)
		}
		return scanAll(t, s, p, b)
	}
	start := func(typ uint8, seq uint64) []byte { return AppendBodyStart(nil, typ, seq) }
	for _, c := range []struct {
		name  string
		gen   uint64
		first uint64
		body  []byte
		want  string
	}{
		{"a commit without the count of its ops", 1, 1, start(1, 1), "truncated op"},
		{"a base without the count of its ops", 2, 5, AppendUvarint(start(2, 5), 0), "truncated op"},
		{"a base without its part", 2, 5, start(2, 5), "truncated body"},
		{"a base-end without its counts", 2, 5, start(3, 5), "truncated body"},
		{"a commit with a byte after its ops", 1, 1, append(AppendUvarint(start(1, 1), 0), 0), "trailing bytes"},
		{"a base-end with a byte after its counts", 2, 5, append(AppendBaseEnd(start(3, 5), Counts{Parts: 1, NextEvent: 1}), 0), "trailing bytes"},
		{"an unknown type", 1, 1, start(7, 1), "unknown record type 7"},
		{"a commit with an op that is cut", 1, 1, append(AppendUvarint(start(1, 1), 1), 1), "truncated op"},
	} {
		b := segmentOf(p, c.gen, 1, c.first, salt, AppendFrame(p, nil, salt, c.body))
		es := scan(c.gen, false, b)
		if len(es) != 1 || es[0].Kind != ScanGapToEnd || es[0].Why == nil || es[0].Why.Reason(b) != c.want {
			t.Errorf("%s: %+v", c.name, es)
		}
	}

	// The header of a segment of a base that was being begun, or whose first byte after the header is not zero.
	zero := make([]byte, SegHeaderSize)
	for _, c := range []struct {
		name  string
		gen   uint64
		b     []byte
		index uint64
		want  SalvageDecision
	}{
		{"a zero first segment of a base", 2, zero, 1, DecisionTornSegment},
		{"a zero first segment of generation 1", 1, zero, 1, DecisionGapWhole},
		{"a zero header and a byte after it", 1, append(slices.Clone(zero), 1), 2, DecisionGapWhole},
		{"a zero header and zeros after it", 1, append(slices.Clone(zero), 0, 0), 2, DecisionTornSegment},
	} {
		if info := NewSalvage(c.gen, false, 0).Segment(p, c.b, c.index, true); info.Decision != c.want {
			t.Errorf("%s: %+v", c.name, info)
		}
	}

	// The first segment of a base gives S once: a second one that says it is the first does not change it.
	s := NewSalvage(2, false, 0)
	first := segmentOf(p, 2, 1, 5, salt)
	if info := s.Segment(p, first, 1, false); info.Decision != DecisionFirst || s.SalvageSeq().Seq != 5 {
		t.Fatalf("the first segment: %+v", info)
	}
	if info := s.Segment(p, segmentOf(p, 2, 1, 7, salt), 1, false); info.Decision != DecisionScan ||
		s.SalvageSeq().Seq != 5 {
		t.Errorf("the first segment again: %+v, %+v", info, s.SalvageSeq())
	}
}
