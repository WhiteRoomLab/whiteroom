//go:build linux && cgo && whiteroom_core

package core

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"math/rand/v2"
	"slices"
	"testing"
	"unsafe"
)

// refill sets the stretch s of 8-byte words to the bytes that a caller has not written.
func refill(s []uint64) {
	for i := range s {
		s[i] = 0xa5a5a5a5a5a5a5a5
	}
}

// refFrame is the frame of body for a segment with salt, written as go_codec.go does.
func refFrame(salt uint64, body []byte) []byte {
	var s [8]byte
	binary.LittleEndian.PutUint64(s[:], salt)
	length := binary.LittleEndian.AppendUint32(nil, uint32(len(body)))
	c := crc32.Update(0, castagnoli, s[:])
	c = crc32.Update(c, castagnoli, length)
	c = crc32.Update(c, castagnoli, body)
	frame := binary.LittleEndian.AppendUint32(length, c)
	frame = append(frame, body...)
	return append(frame, make([]byte, FrameLen(len(body))-8-len(body))...)
}

func TestFramesGo(t *testing.T) {
	r := rand.New(rand.NewPCG(31, 32))
	p := Params{3, 1000}
	for range 2000 {
		body := randBytes(r, MinBody+r.IntN(300))
		salt := r.Uint64()
		want := refFrame(salt, body)
		got := AppendFrame(p, []byte("xy"), salt, body)
		if !bytes.Equal(got[:2], []byte("xy")) || !bytes.Equal(got[2:], want) {
			t.Fatalf("body of %d bytes: %x, want %x", len(body), got[2:], want)
		}
		bl, n, crc, f := ParseFrame(p, want, salt)
		if f != nil || bl != len(body) || n != len(want) || crc != binary.LittleEndian.Uint32(want[4:]) {
			t.Fatalf("frame of a body of %d bytes: %d, %d, %08x, %v", len(body), bl, n, crc, f)
		}
		// With more bytes after the frame, and with the wrong salt.
		if bl, n, _, f := ParseFrame(p, append(slices.Clone(want), 1, 2, 3), salt); f != nil || bl != len(body) || n != len(want) {
			t.Fatalf("frame with bytes after it: %d, %d, %v", bl, n, f)
		}
		if _, n, _, f := ParseFrame(p, want, salt+1); f == nil || f.Code != ReasonBadRecordCRC || n != len(want) {
			t.Fatalf("frame with the wrong salt: %d, %v", n, f)
		}
	}
	frame := refFrame(7, testBodyOf(20))
	for _, c := range []struct {
		name string
		b    []byte
		n    int
		code ReasonCode
		a0   uint64
	}{
		{"empty", nil, 0, ReasonTruncatedRecord, 0},
		{"7 bytes", frame[:7], 0, ReasonTruncatedRecord, 0},
		{"length 8", append(binary.LittleEndian.AppendUint32(nil, 8), make([]byte, 64)...), 0, ReasonBadRecordLength, 8},
		{"length over the bound", append(binary.LittleEndian.AppendUint32(nil, 1001), make([]byte, 64)...), 0, ReasonBadRecordLength, 1001},
		{"huge length", append(binary.LittleEndian.AppendUint32(nil, ^uint32(0)), make([]byte, 64)...), 0, ReasonBadRecordLength, 1<<32 - 1},
		{"cut", frame[:len(frame)-1], len(frame), ReasonTruncatedRecord, 0},
		{"bad CRC", func() []byte { c := slices.Clone(frame); c[9] ^= 1; return c }(), len(frame), ReasonBadRecordCRC, 0},
		{"nonzero padding", func() []byte {
			c := refFrame(7, testBodyOf(18))
			c[len(c)-1] = 1
			binary.LittleEndian.PutUint32(c[4:], crcOfFrame(7, c))
			return c
		}(), FrameLen(18), ReasonNonzeroPadding, 0},
	} {
		_, n, _, f := ParseFrame(p, c.b, 7)
		if f == nil || f.Code != c.code || n != c.n || f.Args[0] != c.a0 {
			t.Errorf("%s: %d, %+v, want %d, reason %d, %d", c.name, n, f, c.n, c.code, c.a0)
		}
	}
	if _, _, _, f := ParseFrame(p, refFrame(7, testBodyOf(1000)), 7); f != nil {
		t.Errorf("a body of the bound: %v", f)
	}
}

func testBodyOf(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*7 + 1)
	}
	return b
}

// crcOfFrame is the CRC of the frame c, with its length field, for a segment with salt.
func crcOfFrame(salt uint64, c []byte) uint32 {
	var s [8]byte
	binary.LittleEndian.PutUint64(s[:], salt)
	l := binary.LittleEndian.Uint32(c)
	x := crc32.Update(0, castagnoli, s[:])
	x = crc32.Update(x, castagnoli, c[:4])
	return crc32.Update(x, castagnoli, c[8:8+l])
}

func TestRecordsGo(t *testing.T) {
	hash := func(b byte) (h [32]byte) {
		for i := range h {
			h[i] = b + byte(i)
		}
		return h
	}
	ins := []OpIn{
		{Code: 1, Table: 1, Key: []byte("k"), Value: []byte("value")},
		{Code: 1, Table: 300, Key: nil, Value: nil},
		{Code: 2, Table: 1<<32 - 1, Key: bytes.Repeat([]byte("d"), MaxKey)},
		{Code: 3, Hash: hash(1), Value: []byte("object")},
		{Code: 3, Hash: hash(2)},
		{Code: 4, Hash: hash(3), Size: 1 << 40},
		{Code: 4, Hash: hash(4), Size: 1<<63 - 1},
		{Code: 5, Number: 1, Seq: 7, Value: []byte("event")},
		{Code: 5, Number: 1 << 50, Seq: 1<<64 - 1},
	}
	for _, typ := range []uint8{1, 2} {
		body := AppendBodyStart(nil, typ, 300)
		if typ == 2 {
			body = AppendUvarint(body, 200)
		}
		body = AppendUvarint(body, uint64(len(ins)))
		var at []int
		var descs []Op
		for i := range ins {
			at = append(at, len(body))
			var d Op
			body, d = AppendOp(body, &ins[i])
			descs = append(descs, d)
		}
		info, f := ParseBody(body)
		if f != nil || info.Typ != typ || info.Seq != 300 || info.OpCount != uint64(len(ins)) || (typ == 2) != (info.Part == 200) {
			t.Fatalf("type %d: %+v, %v", typ, info, f)
		}
		for _, batch := range []int{1, 2, 3, 64, 65, 1000} {
			cur, info2, f := BeginOps(body)
			if f != nil || info2 != info {
				t.Fatalf("BeginOps: %+v, %v", info2, f)
			}
			var got []Op
			for cur.Left() > 0 {
				buf := make([]Op, batch)
				n, f := cur.Next(body, buf)
				if f != nil || n == 0 {
					t.Fatalf("batch %d: %d ops, %v", batch, n, f)
				}
				got = append(got, buf[:n]...)
			}
			if n, f := cur.Next(body, make([]Op, 5)); n != 0 || f != nil {
				t.Fatalf("after the last op: %d, %v", n, f)
			}
			if len(got) != len(ins) {
				t.Fatalf("batch %d: %d ops", batch, len(got))
			}
			for i, o := range got {
				in, d := &ins[i], descs[i]
				if o.Code != in.Code || o.Table != in.Table || o.KeyLen != uint64(len(in.Key)) || o.ValueLen != uint64(len(in.Value)) ||
					o.Size != in.Size || o.Number != in.Number || o.Seq != in.Seq {
					t.Fatalf("op %d: %+v, want %+v", i, o, in)
				}
				if !bytes.Equal(body[o.KeyOff:o.KeyOff+o.KeyLen], in.Key) || !bytes.Equal(body[o.ValueOff:o.ValueOff+o.ValueLen], in.Value) &&
					o.ValueOff != 0 {
					t.Fatalf("op %d: key and value not at %+v", i, o)
				}
				if o.KeyOff != uint64(at[i])+d.KeyOff && d.KeyOff != 0 || o.ValueOff != uint64(at[i])+d.ValueOff && d.ValueOff != 0 {
					t.Fatalf("op %d: %+v, from the encoder %+v at %d", i, o, d, at[i])
				}
				if in.Code == 3 || in.Code == 4 {
					if !bytes.Equal(body[o.HashOff:o.HashOff+32], in.Hash[:]) {
						t.Fatalf("op %d: hash %x at %d", i, in.Hash, o.HashOff)
					}
				}
			}
		}
		// A cut body, and one with a byte too many, fail at once in the same way.
		if _, f := ParseBody(body[:len(body)-1]); f == nil || f.Code != ReasonTruncatedOp {
			t.Errorf("type %d, cut: %v", typ, f)
		}
		if _, f := ParseBody(append(slices.Clone(body), 0)); f == nil || f.Code != ReasonTrailingBytes {
			t.Errorf("type %d, a byte too many: %v", typ, f)
		}
	}
	end := AppendBaseEnd(AppendBodyStart(nil, 3, 16), Counts{Parts: 1, Keys: 2, Objects: 3, Events: 128, NextEvent: 1000})
	if want := []byte{3, 0x10, 0, 0, 0, 0, 0, 0, 0, 1, 2, 3, 0x80, 0x01, 0xe8, 0x07}; !bytes.Equal(end, want) {
		t.Fatalf("base-end %x, want %x", end, want)
	}
	info, f := ParseBody(end)
	if f != nil || info.Typ != 3 || info.Counts != (Counts{1, 2, 3, 128, 1000}) || info.OpCount != 0 || info.OpsFirst != uint64(len(end)) {
		t.Fatalf("base-end: %+v, %v", info, f)
	}
	if cur, _, f := BeginOps(end); f != nil || cur.Left() != 0 {
		t.Fatalf("BeginOps of a base-end: %d, %v", cur.Left(), f)
	}
}

func TestOpEncoderPanics(t *testing.T) {
	for _, in := range []OpIn{
		{Code: 0},
		{Code: 6},
		{Code: 1, Table: 0},
		{Code: 2, Table: 1, Key: make([]byte, MaxKey+1)},
		{Code: 4, Size: 1 << 63},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%+v: no panic", in)
				}
			}()
			AppendOp(nil, &in)
		}()
	}
}

func TestGuardsRecords(t *testing.T) {
	good := &Params{3, 1 << 20}
	buf := make([]byte, 256)
	bp := unsafe.Pointer(&buf[0])
	sizes := map[string]uint64{"failure": abi(2), "info": abi(8), "cursor": abi(9), "op": abi(7), "counts": abi(10)}
	big := []uint64{1<<60 + 1, 1 << 62, 1<<62 + 1, 1 << 63, ^uint64(0)}

	var bl, cr uint32
	var fl uint64
	f := sentinel(sizes["failure"])
	fp := unsafe.Pointer(&f[0])
	if st := frameParseRaw(bp, 16, 1, good, unsafe.Pointer(&bl), unsafe.Pointer(&fl), unsafe.Pointer(&cr), fp); st < 0 {
		t.Fatalf("a good call: %d", st)
	}
	for _, n := range big {
		if st := frameParseRaw(bp, n, 1, good, unsafe.Pointer(&bl), unsafe.Pointer(&fl), unsafe.Pointer(&cr), fp); st != statusBadCall {
			t.Errorf("frame of %d bytes: %d", n, st)
		}
	}
	if st := frameParseRaw(nil, 16, 1, good, unsafe.Pointer(&bl), unsafe.Pointer(&fl), unsafe.Pointer(&cr), fp); st != statusBadCall {
		t.Errorf("NULL buffer: %d", st)
	}
	if st := frameParseRaw(bp, 16, 1, nil, unsafe.Pointer(&bl), unsafe.Pointer(&fl), unsafe.Pointer(&cr), fp); st != statusBadCall {
		t.Errorf("NULL params: %d", st)
	}
	for i := range 4 {
		outs := [4]unsafe.Pointer{unsafe.Pointer(&bl), unsafe.Pointer(&fl), unsafe.Pointer(&cr), fp}
		outs[i] = nil
		if st := frameParseRaw(bp, 16, 1, good, outs[0], outs[1], outs[2], outs[3]); st != statusBadCall {
			t.Errorf("NULL output %d: %d", i, st)
		}
	}
	for _, p := range badParams {
		bl, fl, cr = 7, 7, 7
		refill(f)
		if st := frameParseRaw(bp, 16, 1, &p, unsafe.Pointer(&bl), unsafe.Pointer(&fl), unsafe.Pointer(&cr), fp); st != statusBadCall ||
			bl != 0 || fl != 0 || cr != 0 || !zeroPrefix(f, sizes["failure"]) {
			t.Errorf("params %+v: %d, outputs %d %d %d", p, st, bl, fl, cr)
		}
	}

	var w uint64
	body := make([]byte, 20)
	out := make([]byte, 64)
	op := unsafe.Pointer(&out[0])
	bd := unsafe.Pointer(&body[0])
	room, long := make([]byte, 256), make([]byte, 101)
	if st := framePutRaw(op, 64, 1, bd, 20, good, &w); st != statusOK || w != 32 {
		t.Fatalf("frame put: %d, %d", st, w)
	}
	for _, c := range []struct {
		name     string
		out      unsafe.Pointer
		capacity uint64
		body     unsafe.Pointer
		n        uint64
		p        *Params
	}{
		{"NULL out", nil, 64, bd, 20, good},
		{"NULL body", op, 64, nil, 20, good},
		{"short body", op, 64, bd, 8, good},
		{"body over the bound", op, 64, bd, 1 << 21, good},
		{"body over the bound, room for the frame", unsafe.Pointer(&room[0]), 256, unsafe.Pointer(&long[0]), 101, &Params{3, 100}},
		{"small capacity", op, 31, bd, 20, good},
		{"NULL params", op, 64, bd, 20, nil},
		{"overlap", nil, 64, nil, 20, good},
	} {
		w = 7
		if c.name == "overlap" {
			shared := make([]byte, 64)
			c.out, c.body = unsafe.Pointer(&shared[0]), unsafe.Pointer(&shared[8])
		}
		if st := framePutRaw(c.out, c.capacity, 1, c.body, c.n, c.p, &w); st != statusBadCall || w != 0 {
			t.Errorf("frame put, %s: %d, written %d", c.name, st, w)
		}
	}
	if st := framePutRaw(op, 64, 1, bd, 20, good, nil); st != statusBadCall {
		t.Errorf("frame put, NULL written: %d", st)
	}

	var info, cursor = sentinel(sizes["info"]), sentinel(sizes["cursor"])
	ip, cp := unsafe.Pointer(&info[0]), unsafe.Pointer(&cursor[0])
	for _, n := range big {
		refill(info)
		refill(cursor)
		if st := bodyParseRaw(bp, n, ip, fp); st != statusBadCall || !zeroPrefix(info, sizes["info"]) {
			t.Errorf("body of %d bytes: %d", n, st)
		}
		if st := opsBeginRaw(bp, n, cp, ip, fp); st != statusBadCall || !zeroPrefix(cursor, sizes["cursor"]) {
			t.Errorf("ops of %d bytes: %d", n, st)
		}
	}
	if st := bodyParseRaw(nil, 16, ip, fp); st != statusBadCall {
		t.Errorf("body, NULL buffer: %d", st)
	}
	if st := bodyParseRaw(bp, 16, nil, fp); st != statusBadCall {
		t.Errorf("body, NULL info: %d", st)
	}
	if st := bodyParseRaw(bp, 16, ip, nil); st != statusBadCall {
		t.Errorf("body, NULL failure: %d", st)
	}
	for _, b := range []unsafe.Pointer{nil, bp} {
		if st := bodyParseRaw(b, 0, ip, fp); st != int(KindCorrupt) {
			t.Errorf("an empty body: %d", st)
		}
	}

	// A cursor that was not made for the body is a bad call.
	commit := AppendUvarint(AppendBodyStart(nil, 1, 1), 1)
	commit, _ = AppendOp(commit, &OpIn{Code: 2, Table: 1})
	cur, _, cf := BeginOps(commit)
	if cf != nil {
		t.Fatal(cf)
	}
	ops := make([]byte, 80*4)
	var got uint64
	call := func(c *OpsCursor, b []byte, capacity uint64) int {
		refill(f)
		return opsNextRaw(unsafe.Pointer(unsafe.SliceData(b)), uint64(len(b)), unsafe.Pointer(&c.c), unsafe.Pointer(&ops[0]), capacity, &got, fp)
	}
	other := slices.Clone(commit)
	if st := call(cur, other[:len(other)-1], 4); st != statusBadCall {
		t.Errorf("another body: %d", st)
	}
	for i, mut := range []func(c *OpsCursor){
		func(c *OpsCursor) { c.c.pos = c.c.len + 1 },
		func(c *OpsCursor) { c.c.check++ },
		func(c *OpsCursor) { c.c.len++ },
		func(c *OpsCursor) { c.c.len = 0 },
	} {
		forged := &OpsCursor{c: cur.c}
		mut(forged)
		if st := call(forged, commit, 4); st != statusBadCall {
			t.Errorf("forged cursor %d: %d", i, st)
		}
	}
	if st := call(cur, commit, 4); st != statusOK || got != 1 {
		t.Errorf("the cursor: %d, %d ops", st, got)
	}
	if st := call(cur, commit, 4); st != statusOK || got != 0 {
		t.Errorf("after the last: %d, %d ops", st, got)
	}
	if st := opsNextRaw(bp, 16, nil, unsafe.Pointer(&ops[0]), 4, &got, fp); st != statusBadCall {
		t.Errorf("NULL cursor: %d", st)
	}
	cur, _, _ = BeginOps(commit)
	if st := opsNextRaw(unsafe.Pointer(&commit[0]), uint64(len(commit)), unsafe.Pointer(&cur.c), nil, 4, &got, fp); st != statusBadCall {
		t.Errorf("NULL ops with a capacity: %d", st)
	}
	// A cursor is checked for the length of the body and for the places in it: that of another body of the same length
	// is taken, and reads that body.
	same := AppendUvarint(AppendBodyStart(nil, 1, 1), 1)
	same, _ = AppendOp(same, &OpIn{Code: 2, Table: 2})
	cur, _, _ = BeginOps(commit)
	if len(same) != len(commit) {
		t.Fatal("the bodies differ in length")
	}
	read := make([]Op, 4)
	if n, f := cur.Next(same, read); f != nil || n != 1 || read[0].Table != 2 {
		t.Errorf("a cursor of another body of the same length: %d ops, %v, %+v", n, f, read[0])
	}
	none := AppendUvarint(AppendBodyStart(nil, 1, 1), 0)
	for _, c := range []uint64{1 << 20, 1<<20 + 1, ^uint64(0)} {
		cur, _, _ = BeginOps(none)
		st := opsNextRaw(unsafe.Pointer(&none[0]), uint64(len(none)), unsafe.Pointer(&cur.c), unsafe.Pointer(&ops[0]), c, &got, fp)
		if want := map[bool]int{true: statusBadCall, false: statusOK}[c > 1<<20]; st != want {
			t.Errorf("capacity %d: %d, want %d", c, st, want)
		}
	}

	// The encoders.
	var counts [5]uint64
	for _, c := range []struct {
		name string
		st   int
	}{
		{"start, NULL out", bodyPutStartRaw(nil, 9, 1, 1, &w)},
		{"start, small", bodyPutStartRaw(op, 8, 1, 1, &w)},
		{"start, type 256", bodyPutStartRaw(op, 9, 256, 1, &w)},
		{"start, NULL written", bodyPutStartRaw(op, 9, 1, 1, nil)},
		{"base-end, NULL out", baseEndPutRaw(nil, 50, unsafe.Pointer(&counts[0]), &w)},
		{"base-end, NULL counts", baseEndPutRaw(op, 50, nil, &w)},
		{"base-end, small", baseEndPutRaw(op, 4, unsafe.Pointer(&counts[0]), &w)},
		{"op size, NULL op", opSizeRaw(nil, &w)},
	} {
		if c.st != statusBadCall {
			t.Errorf("%s: %d", c.name, c.st)
		}
	}
	if st := bodyPutStartRaw(op, 9, 1, 1, &w); st != statusOK || w != 9 {
		t.Errorf("start: %d, %d", st, w)
	}
	if st := baseEndPutRaw(op, 5, unsafe.Pointer(&counts[0]), &w); st != statusOK || w != 5 {
		t.Errorf("base-end: %d, %d", st, w)
	}
	hash := make([]byte, 32)
	hp := unsafe.Pointer(&hash[0])
	key := []byte("key")
	opIn := func(in OpIn) []byte {
		co := in.cOp()
		return unsafe.Slice((*byte)(unsafe.Pointer(&co)), unsafe.Sizeof(co))
	}
	put := func(in OpIn, key []byte, value []byte, hash unsafe.Pointer, hlen uint64) int {
		b := opIn(in)
		return opPutRaw(op, 64, unsafe.Pointer(&b[0]), unsafe.Pointer(unsafe.SliceData(key)), uint64(len(key)),
			unsafe.Pointer(unsafe.SliceData(value)), uint64(len(value)), hash, hlen, &w)
	}
	// putAt is put for what the lengths of the slices cannot say: a descriptor, the room, and stretches that overlap out.
	putAt := func(b []byte, capacity uint64, key unsafe.Pointer, klen uint64, value unsafe.Pointer, vlen uint64, hash unsafe.Pointer) int {
		return opPutRaw(op, capacity, unsafe.Pointer(&b[0]), key, klen, value, vlen, hash, 32, &w)
	}
	bigTable := func(in OpIn) []byte {
		co := in.cOp()
		co.table = 1 << 32
		return unsafe.Slice((*byte)(unsafe.Pointer(&co)), unsafe.Sizeof(co))
	}
	kp := unsafe.Pointer(&key[0])
	putIn, inlineIn := OpIn{Code: 1, Table: 1, Key: key}, OpIn{Code: 3}
	putNeed, _ := OpSize(&putIn)
	inlineNeed, _ := OpSize(&inlineIn)
	for _, c := range []struct {
		name string
		st   int
	}{
		{"code 0", put(OpIn{Code: 0}, nil, nil, hp, 32)},
		{"code 6", put(OpIn{Code: 6}, nil, nil, hp, 32)},
		{"put, table 0", put(OpIn{Code: 1}, key, nil, hp, 32)},
		{"put, table 2^32", putAt(bigTable(putIn), 64, kp, 3, nil, 0, hp)},
		{"put, one byte short", putAt(opIn(putIn), uint64(putNeed-1), kp, 3, nil, 0, hp)},
		{"put, key overlaps out", putAt(opIn(putIn), 64, unsafe.Pointer(&out[3]), 3, nil, 0, hp)},
		{"put, value overlaps out", putAt(opIn(putIn), 64, kp, 3, unsafe.Pointer(&out[3]), 3, hp)},
		{"inline, one byte short", putAt(opIn(inlineIn), uint64(inlineNeed-1), nil, 0, nil, 0, hp)},
		{"inline, hash overlaps out", putAt(opIn(inlineIn), 64, nil, 0, nil, 0, unsafe.Pointer(&out[10]))},
		{"event, value of 2^63", putAt(opIn(OpIn{Code: 5}), 64, nil, 0, kp, 1<<63, hp)},
		{"delete with a value", put(OpIn{Code: 2, Table: 1}, key, []byte("v"), hp, 32)},
		{"inline with a key", put(OpIn{Code: 3}, key, nil, hp, 32)},
		{"inline, NULL hash", put(OpIn{Code: 3}, nil, nil, nil, 32)},
		{"inline, hash of 31", put(OpIn{Code: 3}, nil, nil, hp, 31)},
		{"file with a value", put(OpIn{Code: 4}, nil, []byte("v"), hp, 32)},
		{"file, size 2^63", put(OpIn{Code: 4, Size: 1 << 63}, nil, nil, hp, 32)},
		{"event with a key", put(OpIn{Code: 5}, key, nil, hp, 32)},
	} {
		if c.st != statusBadCall {
			t.Errorf("%s: %d", c.name, c.st)
		}
	}
	if st := put(OpIn{Code: 1, Table: 1}, key, []byte("v"), nil, 0); st != statusOK {
		t.Errorf("put: %d", st)
	}
	if st := put(OpIn{Code: 5, Number: 1}, nil, nil, nil, 0); st != statusOK {
		t.Errorf("event: %d", st)
	}
	small := func(in OpIn) int {
		b := opIn(in)
		return opPutRaw(op, 3, unsafe.Pointer(&b[0]), nil, 0, nil, 0, hp, 32, &w)
	}
	if st := small(OpIn{Code: 3}); st != statusBadCall {
		t.Errorf("a small output: %d", st)
	}
}

var sinkInt int

func BenchmarkFrame4K(b *testing.B) {
	p := Params{1, 1 << 28}
	body := randBytes(rand.New(rand.NewPCG(5, 6)), 4096)
	frame := refFrame(9, body)
	b.Run("parse", func(b *testing.B) {
		b.SetBytes(int64(len(frame)))
		for b.Loop() {
			_, n, _, f := ParseFrame(p, frame, 9)
			if f != nil {
				b.Fatal(f)
			}
			sinkInt += n
		}
	})
	b.Run("append", func(b *testing.B) {
		dst := make([]byte, 0, len(frame))
		b.SetBytes(int64(len(frame)))
		for b.Loop() {
			sinkInt += len(AppendFrame(p, dst, 9, body))
		}
	})
}

func BenchmarkBody(b *testing.B) {
	r := rand.New(rand.NewPCG(7, 8))
	body := AppendUvarint(AppendBodyStart(nil, 1, 1), 100)
	for i := range 100 {
		var in OpIn
		switch i % 3 {
		case 0:
			in = OpIn{Code: 1, Table: 1 + uint32(i%5), Key: randBytes(r, 1+r.IntN(16)), Value: randBytes(r, r.IntN(100))}
		case 1:
			in = OpIn{Code: 2, Table: 1, Key: randBytes(r, 8)}
		default:
			in = OpIn{Code: 5, Number: uint64(i), Seq: 7, Value: randBytes(r, 30)}
		}
		body, _ = AppendOp(body, &in)
	}
	b.Run("parse", func(b *testing.B) {
		b.SetBytes(int64(len(body)))
		for b.Loop() {
			info, f := ParseBody(body)
			if f != nil {
				b.Fatal(f)
			}
			sinkInt += int(info.OpCount)
		}
	})
	b.Run("cursor", func(b *testing.B) {
		b.SetBytes(int64(len(body)))
		out := make([]Op, 64)
		for b.Loop() {
			cur, _, f := BeginOps(body)
			if f != nil {
				b.Fatal(f)
			}
			for cur.Left() > 0 {
				n, f := cur.Next(body, out)
				if f != nil {
					b.Fatal(f)
				}
				sinkInt += n
			}
		}
	})
}
