//go:build linux && cgo && whiteroom_core

package core

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unsafe"
)

func TestOpDescLayout(t *testing.T) {
	size, align, offsets := opDescLayout()
	var o OpDesc
	want := []uintptr{
		unsafe.Offsetof(o.Table), unsafe.Offsetof(o.KeyOff), unsafe.Offsetof(o.KeyLen), unsafe.Offsetof(o.ValueOff),
		unsafe.Offsetof(o.ValueLen), unsafe.Offsetof(o.HashOff), unsafe.Offsetof(o.Size), unsafe.Offsetof(o.Number),
		unsafe.Offsetof(o.Seq), unsafe.Offsetof(o.Code), unsafe.Offsetof(o.Reserved),
	}
	if !slices.Equal(offsets, want) {
		t.Errorf("offsets of wr_op %v, of OpDesc %v", offsets, want)
	}
	if size != unsafe.Sizeof(o) || align != unsafe.Alignof(o) {
		t.Errorf("wr_op: size %d, alignment %d; OpDesc: %d, %d", size, align, unsafe.Sizeof(o), unsafe.Alignof(o))
	}
	if got := uint64(size); got != abi(7) {
		t.Errorf("wr_op is %d bytes in cgo, %d in Ada", got, abi(7))
	}
}

// opsOfEvery is the ops of a body of a commit with n ops, which use every code and every field.
func opsOfEvery(n int) []OpIn {
	var hash [32]byte
	ops := make([]OpIn, n)
	for i := range ops {
		hash[0] = byte(i)
		switch i % 5 {
		case 0:
			ops[i] = OpIn{Code: 1, Table: uint32(i + 1), Key: bytes.Repeat([]byte{'k'}, i%7), Value: bytes.Repeat([]byte{'v'}, i%11)}
		case 1:
			ops[i] = OpIn{Code: 2, Table: uint32(1000 + i), Key: bytes.Repeat([]byte{'d'}, 1+i%5)}
		case 2:
			ops[i] = OpIn{Code: 3, Hash: hash, Value: bytes.Repeat([]byte{'o'}, i%13)}
		case 3:
			ops[i] = OpIn{Code: 4, Hash: hash, Size: 1<<40 + uint64(i)}
		default:
			ops[i] = OpIn{Code: 5, Number: uint64(i), Seq: 1 << 50, Value: bytes.Repeat([]byte{'e'}, i%3)}
		}
	}
	return ops
}

func opOfDesc(d OpDesc) Op {
	return Op{
		Code: uint8(d.Code), Table: uint32(d.Table), KeyOff: d.KeyOff, KeyLen: d.KeyLen, ValueOff: d.ValueOff,
		ValueLen: d.ValueLen, HashOff: d.HashOff, Size: d.Size, Number: d.Number, Seq: d.Seq,
	}
}

// walkRecords runs the decision of the segment seg (the generation 1, the segment 1) to its end, with room for capacity
// descriptors, and calls each with every record and what RecordOps says of it. It returns every event.
func walkRecords(t *testing.T, p Params, seg []byte, capacity int, each func(ev Event, d *Decider)) []string {
	t.Helper()
	d := BeginDecision(p, nil, []SegName{{1, 1}})
	d.SetOpsCap(capacity)
	var log []string
	var buf []byte
	for range 100 {
		ev := nextEvent(t, d, buf, false)
		shown := ev
		shown.Fail = nil
		log = append(log, fmt.Sprintf("%+v %+v", shown, ev.Fail))
		if ev.Kind != EventRecord {
			if ops, n, ok := d.RecordOps(); ops != nil || n != 0 || !ok {
				t.Fatalf("event %+v: %d ops (%d, %v) without a record", ev, len(ops), n, ok)
			}
		}
		switch ev.Kind {
		case EventRecord:
			each(ev, d)
		case EventRead:
			buf = seg
			if ev.HeadRead {
				buf = seg[:64]
			}
		case EventDone, EventFail:
			return log
		case EventGeneration, EventFromCheckpoint, EventSegmentEnd, EventIgnored:
		}
	}
	t.Fatal("no end of the decision")
	return nil
}

func TestDecideOps(t *testing.T) {
	p := Params{Current: 1, MaxBody: 1 << 20}
	counts := []int{0, 1, 2, 5, 255, 256, 257, 600}
	var frames [][]byte
	for i, n := range counts {
		frames = append(frames, commitFrame(p, 77, uint64(i+1), opsOfEvery(n)...))
	}
	seg := segmentOf(p, 1, 1, 1, 77, frames...)

	// The ops of each record as the cursor reads them: what the descriptors of the same body must be.
	want := make(map[int64][]Op)
	walkRecords(t, p, seg, 0, func(ev Event, _ *Decider) {
		body := seg[ev.Pos+8 : ev.Pos+8+ev.BodyLen]
		cur, info, f := BeginOps(body)
		if f != nil {
			t.Fatalf("BeginOps: %v", f)
		}
		ops := make([]Op, info.OpCount)
		if n, f := cur.Next(body, ops); f != nil || n != len(ops) {
			t.Fatalf("Next: %d, %v", n, f)
		}
		want[ev.Pos] = ops
	})
	if len(want) != len(counts) {
		t.Fatalf("%d records", len(want))
	}

	var baseline []string
	for _, capacity := range []int{0, 1, 2, 3, 5, 100, 256, 257, 599, 600, 601, 1000, MaxOpsCap, MaxOpsCap + 1, -1} {
		t.Run(fmt.Sprintf("cap %d", capacity), func(t *testing.T) {
			records := 0
			log := walkRecords(t, p, seg, capacity, func(ev Event, d *Decider) {
				records++
				ops, n, ok := d.RecordOps()
				w := want[ev.Pos]
				if n != uint64(len(w)) {
					t.Fatalf("record at %d: %d ops, want %d", ev.Pos, n, len(w))
				}
				room := min(max(capacity, 0), MaxOpsCap)
				if len(w) > room {
					if ok || ops != nil {
						t.Fatalf("record at %d: %d ops in a room of %d: %v, %d", ev.Pos, len(w), room, ok, len(ops))
					}
					// The first ops are in the room all the same.
					var first []OpDesc
					if room > 0 {
						first = unsafe.Slice((*OpDesc)(unsafe.Pointer(&d.ops[0])), room)
					}
					for i := range first {
						if got := opOfDesc(first[i]); got != w[i] {
							t.Fatalf("record at %d, op %d: %+v, want %+v", ev.Pos, i, got, w[i])
						}
					}
					return
				}
				if !ok || len(ops) != len(w) {
					t.Fatalf("record at %d: %d ops, ok %v, want %d", ev.Pos, len(ops), ok, len(w))
				}
				for i := range ops {
					if ops[i].Reserved != 0 {
						t.Errorf("record at %d, op %d: reserved %d", ev.Pos, i, ops[i].Reserved)
					}
					if got := opOfDesc(ops[i]); got != w[i] {
						t.Fatalf("record at %d, op %d: %+v, want %+v", ev.Pos, i, got, w[i])
					}
				}
				// The same room drops the descriptors all the same.
				d.SetOpsCap(capacity)
				if ops, n, ok := d.RecordOps(); ops != nil || n != 0 || !ok {
					t.Fatalf("record at %d after SetOpsCap(%d): %d ops (%d, %v)", ev.Pos, capacity, len(ops), n, ok)
				}
			})
			if records != len(counts) {
				t.Errorf("%d records", records)
			}
			// The events are the same whatever the room is.
			if baseline == nil {
				baseline = log
			} else if !slices.Equal(log, baseline) {
				t.Errorf("the events differ from those of cap 0")
			}
		})
	}
}

// A body that the core refuses ends the decision in the same way with any room for descriptors.
func TestDecideOpsFailures(t *testing.T) {
	p := Params{Current: 1, MaxBody: 1 << 20}
	start := func(typ uint8) []byte { return AppendBodyStart(nil, typ, 2) }
	good := commitFrame(p, 77, 1, opsOfEvery(4)...)
	cut := AppendUvarint(start(1), 3)
	few := opsOfEvery(2)
	for i := range few {
		cut, _ = AppendOp(cut, &few[i])
	}
	for _, c := range []struct {
		name string
		body []byte
	}{
		{"an op that is cut", append(AppendUvarint(start(1), 1), 1)},
		{"fewer ops than the count", cut},
		{"a byte after the ops", append(AppendUvarint(start(1), 0), 0)},
		{"a count with no ops", AppendUvarint(start(1), 1<<40)},
		{"no count", start(1)},
	} {
		t.Run(c.name, func(t *testing.T) {
			seg := segmentOf(p, 1, 1, 1, 77, good, AppendFrame(p, nil, 77, c.body))
			var baseline []string
			for _, capacity := range []int{0, 1, 4, 100} {
				log := walkRecords(t, p, seg, capacity, func(Event, *Decider) {})
				if baseline == nil {
					baseline = log
					if last := log[len(log)-1]; !strings.HasPrefix(last, fmt.Sprintf("{Kind:%d ", EventFail)) {
						t.Fatalf("the last event: %s", last)
					}
				} else if !slices.Equal(log, baseline) {
					t.Errorf("cap %d: the events differ from those of cap 0:\n%v\n%v", capacity, log, baseline)
				}
			}
		})
	}
}

func TestGuardsDecideOps(t *testing.T) {
	p := Params{Current: 1, MaxBody: 1 << 20}
	one := []uint64{1, 1}
	evWords := int(abi(16) / 8)
	type region struct {
		name  string
		start int
		words int
	}
	// The regions are far apart, so that a stretch of descriptors that is not meant to touch one does not.
	ctx := region{"context", 32, 48}
	ev := region{"event", 112, evWords}
	got := region{"got", ev.start + evWords + 32, 1}
	segs := region{"list", got.start + 32, 2}
	buf := region{"bytes", segs.start + 32, 2}
	opsAt := buf.start + 64
	arena := make([]uint64, opsAt+64)
	opWords := int(abi(7) / 8)

	dec := make([]uint64, 48)
	if st := decideBeginRaw(unsafe.Pointer(&dec[0]), &p, nil, unsafe.Pointer(&one[0]), 1); st != statusOK {
		t.Fatalf("begin: %d", st)
	}
	at := func(word int) unsafe.Pointer { return unsafe.Pointer(&arena[word]) }
	// call makes the call on a fresh arena: the context, the list, and the bytes that no event asks for.
	call := func(ops unsafe.Pointer, capacity uint64, gotAt unsafe.Pointer) (st int, ctxW, evW []uint64, g uint64) {
		refill(arena)
		copy(arena[ctx.start:], dec)
		copy(arena[segs.start:], one)
		arena[got.start] = 0xdeadbeef
		st = decideNextRaw(at(ctx.start), &p, nil, at(segs.start), 1, at(buf.start), 16, 0, at(ev.start), ops, capacity,
			(*uint64)(gotAt))
		return st, arena[ctx.start : ctx.start+48], arena[ev.start : ev.start+evWords], arena[got.start]
	}
	bad := func(name string, st int, ctxW, evW []uint64) {
		t.Helper()
		if st != statusBadCall || slices.ContainsFunc(evW, func(w uint64) bool { return w != 0 }) || !slices.Equal(ctxW, dec) {
			t.Errorf("%s: status %d, event %x, context unchanged %v", name, st, evW, slices.Equal(ctxW, dec))
		}
	}

	for _, c := range []struct {
		ops      unsafe.Pointer
		capacity uint64
	}{{nil, 0}, {at(opsAt), 0}, {at(opsAt), 4}, {at(opsAt), 6}} {
		if st, _, _, g := call(c.ops, c.capacity, at(got.start)); st != statusOK || g != 0 {
			t.Errorf("a good call with cap %d: %d, got %d", c.capacity, st, g)
		}
	}
	st, ctxW, evW, _ := call(at(opsAt), 4, nil)
	bad("NULL got", st, ctxW, evW)

	for _, c := range []struct {
		name     string
		ops      unsafe.Pointer
		capacity uint64
	}{
		{"NULL ops with a cap", nil, 1},
		{"a cap over 2^20", at(opsAt), MaxOpsCap + 1},
		{"a cap of 2^40", at(opsAt), 1 << 40},
		{"a cap of 2^63", at(opsAt), 1 << 63},
		{"a cap of 2^64 - 1", at(opsAt), ^uint64(0)},
		{"a cap of 2^64 - 1 and NULL ops", nil, ^uint64(0)},
	} {
		st, ctxW, evW, g := call(c.ops, c.capacity, at(got.start))
		bad(c.name, st, ctxW, evW)
		if g != 0 {
			t.Errorf("%s: got %d", c.name, g)
		}
	}

	// The descriptors are cap * sizeof (wr_op) bytes: they may not share a byte with what the call reads or writes.
	for _, r := range []region{ctx, ev, got, segs, buf} {
		for _, c := range []struct {
			name     string
			word     int
			capacity uint64
			overlaps bool
		}{
			{"starts inside", r.start + r.words/2, 4, true},
			{"starts at the first word", r.start, 1, true},
			{"ends inside", r.start - opWords + 1, 1, true},
			{"covers it", r.start - 3*opWords, 7, true},
			{"ends just before", r.start - opWords, 1, false},
			{"starts just after", r.start + r.words, 1, false},
		} {
			st, ctxW, evW, g := call(at(c.word), c.capacity, at(got.start))
			name := fmt.Sprintf("descriptors over the %s, %s", r.name, c.name)
			if !c.overlaps {
				if st != statusOK {
					t.Errorf("%s: status %d", name, st)
				}
				continue
			}
			bad(name, st, ctxW, evW)
			// A count that shares a byte with the descriptors is not written either.
			want := uint64(0)
			if r == got {
				want = 0xdeadbeef
			}
			if g != want {
				t.Errorf("%s: got %x, want %x", name, g, want)
			}
		}
	}

	// The count is not in a place that the call reads or writes otherwise, and the call writes nothing but the event.
	start := make([]uint64, len(arena))
	refill(start)
	copy(start[ctx.start:], dec)
	copy(start[segs.start:], one)
	start[got.start] = 0xdeadbeef
	for _, r := range []region{ctx, ev, segs, buf} {
		for _, w := range []int{r.start, r.start + r.words - 1} {
			st, ctxW, evW, _ := call(nil, 0, at(w))
			name := fmt.Sprintf("got in the %s at %d", r.name, w)
			bad(name, st, ctxW, evW)
			for i := range arena {
				if (i < ev.start || i >= ev.start+evWords) && arena[i] != start[i] {
					t.Errorf("%s: word %d is %x, was %x", name, i, arena[i], start[i])
				}
			}
		}
	}
}
