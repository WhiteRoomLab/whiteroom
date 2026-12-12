//go:build linux && cgo && whiteroom_core

package logdb

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"maps"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/core"
)

// compareFrame runs the parseFrame of both codecs and the core on b, in a segment with salt, and compares the failure
// and its reason, the length of the frame, the body and the CRC; a valid frame is written again by both, and the core
// reads what it writes.
func compareFrame(t *testing.T, b []byte, salt uint64) {
	t.Helper()
	body, n, crc, fault := goCodec{}.parseFrame(b, salt)
	cbody, cn, ccrc, cfault := coreCodec{}.parseFrame(b, salt)
	if cfault != fault || cn != n || ccrc != crc || !bytes.Equal(cbody, body) || (cbody == nil) != (body == nil) {
		t.Fatalf("frame of %x with salt %d: Go %q, %d, %08x, %+v, core %q, %d, %08x, %+v",
			b, salt, body, n, crc, fault, cbody, cn, ccrc, cfault)
	}
	reason := fault.reason()
	bl, rn, rcrc, f := core.ParseFrame(coreParams(), b, salt)
	if got := coreWhy(f, b); got != reason {
		t.Fatalf("frame of %x with salt %d: Go %q, core %q", b, salt, reason, got)
	}
	if rn != n {
		t.Fatalf("frame of %x with salt %d: Go length %d, core %d (%q)", b, salt, n, rn, reason)
	}
	if n != 0 && bl != int(binary.LittleEndian.Uint32(b)) || n == 0 && bl != 0 {
		t.Fatalf("frame of %x: the core says the body has %d bytes, the length is %d", b, bl, n)
	}
	if reason != "" {
		if rcrc != 0 {
			t.Fatalf("frame of %x: the core says CRC %08x of a frame with the reason %q", b, rcrc, reason)
		}
		return
	}
	if bl != len(body) || rcrc != crc || crc != binary.LittleEndian.Uint32(b[4:]) {
		t.Fatalf("frame of %x: the core says body %d bytes and CRC %08x", b, bl, rcrc)
	}
	// The core writes the frame as Go does, and reads what it has written: the link that the proof leaves to this test.
	want := appendFrame(nil, salt, body)
	got := core.AppendFrame(coreParams(), nil, salt, body)
	if !bytes.Equal(got, want) || !bytes.Equal(got, b[:n]) {
		t.Fatalf("frame of %x: the core writes\n%x, Go\n%x", b, got, want)
	}
	if g, c := (goCodec{}).crcOfFrame(want), (coreCodec{}).crcOfFrame(got); g != crc || c != crc {
		t.Fatalf("frame of %x: CRC %08x from parseFrame, %08x from Go, %08x from the core", b, crc, g, c)
	}
	compareFrameRead(t, got, salt, body)
	with := core.AppendFrame(coreParams(), []byte("prefix"), salt, body)
	if !bytes.Equal(with[:6], []byte("prefix")) || !bytes.Equal(with[6:], want) {
		t.Fatalf("frame of %x appended to a prefix: %x", b, with)
	}
}

// compareFrameRead checks that the frame, which the core has written for body, is read by Go and by the core.
func compareFrameRead(t *testing.T, frame []byte, salt uint64, body []byte) {
	t.Helper()
	gb, gn, _, gf := parseFrame(frame, salt)
	if gf.kind != frameValid || gn != len(frame) || !bytes.Equal(gb, body) {
		t.Fatalf("Go reads the frame\n%x of the body\n%x: %d bytes, %q", frame, body, gn, gf.reason())
	}
	cl, cn, _, f := core.ParseFrame(coreParams(), frame, salt)
	if f != nil || cn != len(frame) || cl != len(body) {
		t.Fatalf("the core reads the frame\n%x of the body\n%x: %d and %d bytes, %v", frame, body, cl, cn, f)
	}
}

// FuzzCoreFrame checks that the core reads a frame as parseFrame does, and writes it as appendFrame does.
func FuzzCoreFrame(f *testing.F) {
	for _, s := range frameSeeds() {
		f.Add(s.b, s.salt)
	}
	f.Fuzz(func(t *testing.T, b []byte, salt uint64) {
		for _, c := range [][]byte{b, signedFrame(b, salt)} {
			compareFrame(t, c, salt)
		}
	})
}

// lowerMaxBody runs fn with the bound of a body at n, which is what tests do to reach it with a short body.
func lowerMaxBody(n int, fn func()) {
	defer func(old int) { testKnobs.maxBody = old }(testKnobs.maxBody)
	testKnobs.maxBody = n
	fn()
}

// TestCoreFrameEncoder writes frames of random bodies and salts with the core, and reads them with Go and with the core.
func TestCoreFrameEncoder(t *testing.T) {
	r := rand.New(rand.NewPCG(11, 12))
	lowerMaxBody(1000, func() {
		for range 3000 {
			body := make([]byte, minBody+r.IntN(maxBody()-minBody+1))
			for i := range body {
				body[i] = byte(r.Uint32())
			}
			salt := r.Uint64()
			frame := core.AppendFrame(coreParams(), nil, salt, body)
			if want := appendFrame(nil, salt, body); !bytes.Equal(frame, want) {
				t.Fatalf("body of %d bytes: the core writes\n%x, Go\n%x", len(body), frame, want)
			}
			compareFrameRead(t, frame, salt, body)
			compareFrame(t, frame, salt)
			c := slices.Clone(frame)
			c[r.IntN(len(c))] ^= 1 << r.IntN(8)
			compareFrame(t, c, salt)
		}
	})
}

// TestCoreMaxBody runs the frames and the checkpoints with the bound of a body lowered to 200, 400 and 1000, which Go
// passes to the core with every call.
func TestCoreMaxBody(t *testing.T) {
	seeds := frameSeeds()
	for _, limit := range []int{200, 400, 1000} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			lowerMaxBody(limit, func() {
				for _, size := range []int{minBody, limit - 1, limit, limit + 1, limit + 2} {
					frame := appendFrameUnchecked(size, 5)
					compareFrame(t, frame, 5)
					compareFrame(t, signedFrame(frame, 5), 5)
					compareFrame(t, frame[:len(frame)-1], 5)
				}
				for _, s := range seeds {
					compareFrame(t, s.b, s.salt)
				}
				for _, size := range []int{limit - 1, limit, limit + 1, 1 << 40, 1<<63 - 1 - 80} {
					compareCheckpoint(t, objectCheckpoint(placeInline, 1, 100, size))
				}
			})
		})
	}
}

// appendFrameUnchecked returns the frame of a body of size bytes whose length field says size, with the CRC of a salt
// of 5, whatever the bound of a body is.
func appendFrameUnchecked(size int, salt uint64) []byte {
	frame := make([]byte, frameLen(size))
	binary.LittleEndian.PutUint32(frame, uint32(size))
	for i := range size {
		frame[8+i] = byte(i*3 + 1)
	}
	binary.LittleEndian.PutUint32(frame[4:], frameCRC(salt, frame[:4], frame[8:8+size]))
	return frame
}

// objectCheckpoint returns a checkpoint of generation 1, sequence 1, segment 3, with one table and one object of the
// place, which is in the segment seg at the offset off and has size bytes.
func objectCheckpoint(place objPlace, seg, off uint64, size int) []byte {
	h := hashOf(9)
	object := slices.Concat(h[:], []byte{byte(place)})
	if place == placeInline {
		object = slices.Concat(object, uv(seg, off, uint64(size)))
	} else {
		object = slices.Concat(object, uv(uint64(size)))
	}
	body := slices.Concat(uv(5, 2, 1), uv(1, 1), kv("k", "v"), uv(1), object)
	return rawCkp(ckpHeader{gen: 1, seq: 1, seg: 3, off: 64}, body)
}

// coreOps reads the ops of the body b with the cursor, as many as there are, and the failure that ends them.
func coreOps(t *testing.T, b []byte) (core.BodyInfo, []core.Op, *core.Failure) {
	t.Helper()
	cur, info, f := core.BeginOps(b)
	if f != nil {
		return info, nil, f
	}
	var ops []core.Op
	buf := make([]core.Op, 100)
	for cur.Left() > 0 {
		n, f := cur.Next(b, buf)
		ops = append(ops, buf[:n]...)
		if f != nil {
			return info, ops, f
		}
		if n == 0 {
			t.Fatalf("body %x: the cursor has %d ops left and gives none", b, cur.Left())
		}
	}
	return info, ops, nil
}

// coreEncode writes the record r with the encoders of the core, and checks the places that they give.
func coreEncode(t *testing.T, r record) []byte {
	t.Helper()
	dst := core.AppendBodyStart(nil, uint8(r.typ), uint64(r.seq))
	switch r.typ { //nolint:exhaustive // a commit has only its ops
	case recBaseEnd:
		return core.AppendBaseEnd(dst, core.Counts{
			Parts: r.end.parts, Keys: r.end.keys, Objects: r.end.objects, Events: r.end.events,
			NextEvent: r.end.nextEvent,
		})
	case recBase:
		dst = core.AppendUvarint(dst, r.part)
	}
	dst = core.AppendUvarint(dst, uint64(len(r.ops)))
	for i := range r.ops {
		o := &r.ops[i]
		in := core.OpIn{
			Code: uint8(o.code), Table: o.table, Key: []byte(o.key), Value: o.value, Hash: o.hash, Size: uint64(o.size),
			Number: o.number, Seq: uint64(o.seq),
		}
		at := len(dst)
		var d core.Op
		dst, d = core.AppendOp(dst, &in)
		if o.valueOff != 0 && int(d.ValueOff)+at != o.valueOff || o.valueOff == 0 && d.ValueOff != 0 {
			t.Fatalf("op %d (%+v): the core puts the value at %d from %d, Go at %d", i, *o, d.ValueOff, at, o.valueOff)
		}
		if n, ok := core.OpSize(&in); !ok || n != len(dst)-at {
			t.Fatalf("op %d: size %d, %v, written %d bytes", i, n, ok, len(dst)-at)
		}
	}
	return dst
}

// compareBody runs parseBody and the core on b, and compares the reason, the record and the ops (by the cursor, which
// reads the same first failure), and the bytes that the encoders of both write for the record.
func compareBody(t *testing.T, b []byte) {
	t.Helper()
	r, reason := parseBody(b)
	info, f := core.ParseBody(b)
	if got := coreWhy(f, b); got != reason {
		t.Fatalf("body %x: Go %q, core %q", b, reason, got)
	}
	cinfo, ops, cf := coreOps(t, b)
	if got := coreWhy(cf, b); got != reason {
		t.Fatalf("body %x: Go %q, the cursor of the core %q", b, reason, got)
	}
	if reason != "" {
		return
	}
	if info != cinfo {
		t.Fatalf("body %x: ParseBody %+v, BeginOps %+v", b, info, cinfo)
	}
	if info.Typ != uint8(r.typ) || info.Seq != uint64(r.seq) || info.Part != r.part ||
		info.Counts != (core.Counts{
			Parts: r.end.parts, Keys: r.end.keys, Objects: r.end.objects, Events: r.end.events, NextEvent: r.end.nextEvent,
		}) || int(info.OpCount) != len(r.ops) || len(ops) != len(r.ops) {
		t.Fatalf("body %x: Go %+v, core %+v with %d ops", b, r, info, len(ops))
	}
	for i, o := range r.ops {
		d := ops[i]
		if d.Code != uint8(o.code) || d.Size != uint64(o.size) || d.Number != o.number || d.Seq != uint64(o.seq) ||
			d.Table != o.table {
			t.Fatalf("body %x, op %d: Go %+v, core %+v", b, i, o, d)
		}
		// What the code does not use is 0.
		if o.code != opPut && o.code != opDelete && (d.KeyOff != 0 || d.KeyLen != 0) ||
			(o.code == opDelete || o.code == opFile) && (d.ValueOff != 0 || d.ValueLen != 0) ||
			o.code != opInline && o.code != opFile && d.HashOff != 0 {
			t.Fatalf("body %x, op %d: %+v has places for what the code does not use", b, i, d)
		}
		switch o.code { //nolint:exhaustive // the codes that have a key
		case opPut, opDelete:
			if string(b[d.KeyOff:d.KeyOff+d.KeyLen]) != o.key {
				t.Fatalf("body %x, op %d: Go key %q, core %q", b, i, o.key, b[d.KeyOff:d.KeyOff+d.KeyLen])
			}
		}
		switch o.code { //nolint:exhaustive // the codes that have a value
		case opPut, opInline, opEvent:
			if !bytes.Equal(b[d.ValueOff:d.ValueOff+d.ValueLen], o.value) || int(d.ValueOff) != o.valueOff {
				t.Fatalf("body %x, op %d: Go value %q at %d, core %d bytes at %d", b, i, o.value, o.valueOff, d.ValueLen,
					d.ValueOff)
			}
		}
		switch o.code { //nolint:exhaustive // the codes that have a hash
		case opInline, opFile:
			if !bytes.Equal(b[d.HashOff:d.HashOff+32], o.hash[:]) {
				t.Fatalf("body %x, op %d: Go hash %x, core at %d", b, i, o.hash, d.HashOff)
			}
		}
	}
	if got := coreEncode(t, r); !bytes.Equal(got, b) || !bytes.Equal(encodeRecord(r), b) {
		t.Fatalf("body\n%x written again by the core as\n%x", b, got)
	}
}

// FuzzCoreBody checks that the core reads a record body as parseBody does, op by op, and writes it as encodeRecord does.
func FuzzCoreBody(f *testing.F) {
	for _, b := range bodySeeds() {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		compareBody(t, b)
	})
}

// TestCoreBodyErrors runs the bodies of TestBodyErrors, each of which parseBody refuses for its own reason, through the core.
func TestCoreBodyErrors(t *testing.T) {
	for _, c := range bodyErrorCases() {
		t.Run(c.name, func(t *testing.T) {
			compareBody(t, c.body)
			if len(c.body) < 300 {
				eachChange(c.body, func(_ int, d []byte) { compareBody(t, d) })
			}
		})
	}
}

// TestCoreBodyEveryCut compares parseBody and the core on every cut and every changed byte of the seeds.
func TestCoreBodyEveryCut(t *testing.T) {
	for _, b := range bodySeeds() {
		for k := range len(b) + 1 {
			compareBody(t, b[:k])
		}
		compareBody(t, append(slices.Clone(b), 0))
		if len(b) < 400 {
			eachChange(b, func(_ int, c []byte) { compareBody(t, c) })
		}
	}
}

// TestCoreBodyRandom writes random records with the encoders of Go and compares the readers.
func TestCoreBodyRandom(t *testing.T) {
	rng := rand.New(rand.NewPCG(21, 22))
	for range 500 {
		ops := randomOps(rng, rng.IntN(40))
		for _, body := range [][]byte{
			appendCommit(nil, seqNum(rng.Uint64()), ops),
			appendBase(nil, seqNum(rng.Uint64()), rng.Uint64(), ops),
			appendBaseEnd(nil, seqNum(rng.Uint64()), baseEnd{rng.Uint64(), rng.Uint64(), rng.Uint64(), rng.Uint64(), rng.Uint64()}),
		} {
			compareBody(t, body)
			if len(body) > 0 {
				c := slices.Clone(body)
				c[rng.IntN(len(c))] ^= byte(1 + rng.IntN(255))
				compareBody(t, c)
			}
		}
	}
}

// ckpState lists what decodeCheckpoint made: the tables and the objects.
func ckpState(st *state) []string {
	var out []string
	for _, id := range slices.Sorted(maps.Keys(st.tables)) {
		m := st.tables[id]
		m.Ascend("", func(k string, v []byte) bool {
			out = append(out, fmt.Sprintf("table %d %q %q", id, k, v))
			return true
		})
		if m.Len() == 0 {
			out = append(out, fmt.Sprintf("table %d empty", id))
		}
	}
	st.objects.Ascend("", func(k string, loc objLoc) bool {
		out = append(out, fmt.Sprintf("object %x %d %d %d %d", k, loc.placement, loc.seg, loc.off, loc.size))
		return true
	})
	return append(out, fmt.Sprintf("events %d next %d", st.events, st.nextEvent))
}

// coreCkpState reads the body of a checkpoint with the cursor of the core, with the limits of the header h, and lists
// what it holds as ckpState does; with the failure that the cursor ends in, which it also checks for the keys that fromSorted
// takes, and the body that the primitives of the core write for the elements. It asks for batch elements at a time.
func coreCkpState(t *testing.T, h ckpHeader, body []byte, batch int) ([]string, *core.Failure) {
	t.Helper()
	cur, head, f := core.BeginCheckpoint(body)
	if f != nil {
		return nil, f
	}
	var items []core.CkpItem
	buf := make([]core.CkpItem, batch)
	for {
		n, done, f := cur.Next(coreParams(), uint64(h.seg), body, buf)
		items = append(items, buf[:n]...)
		if f != nil {
			return nil, f
		}
		if done {
			break
		}
		if n == 0 {
			t.Fatalf("body %x: no element and no end", body)
		}
	}
	var out []string
	rebuilt := core.AppendCkpHead(nil, head)
	tables := 0
	var keys []string
	var vals [][]byte
	var table uint64
	flush := func() {
		if table != 0 {
			if _, err := fromSorted(new(owner), keys, vals); err != nil {
				t.Fatalf("body %x: the core gave the keys of table %d, which fromSorted refuses: %v", body, table, err)
			}
		}
		keys, vals = nil, nil
	}
	objects := 0
	var hashes []string
	for _, it := range items {
		switch it.Kind {
		case core.CkpTable:
			flush()
			table = it.ID
			tables++
			rebuilt = core.AppendCkpTable(rebuilt, uint32(it.ID), it.Count)
		case core.CkpEntry:
			k := string(body[it.KeyOff : it.KeyOff+it.KeyLen])
			v := body[it.ValOff : it.ValOff+it.ValLen]
			keys, vals = append(keys, k), append(vals, v)
			out = append(out, fmt.Sprintf("table %d %q %q", table, k, v))
			rebuilt = core.AppendCkpEntry(rebuilt, []byte(k), v)
		case core.CkpObjects:
			flush()
			table = 0
			if uint64(tables) != head.Tables {
				t.Fatalf("body %x: %d tables, the head says %d", body, tables, head.Tables)
			}
			rebuilt = core.AppendUvarint(rebuilt, it.Count)
			objects = int(it.Count)
		case core.CkpObject:
			hash := [32]byte(body[it.HashOff : it.HashOff+32])
			hashes = append(hashes, string(hash[:]))
			if it.Placement == core.PlaceInline {
				out = append(out, fmt.Sprintf("object %x %d %d %d %d", hash[:], it.Placement, it.Seg, it.Off, it.Size))
			} else {
				out = append(out, fmt.Sprintf("object %x %d %d %d %d", hash[:], it.Placement, 0, 0, it.Size))
			}
			rebuilt = core.AppendCkpObject(rebuilt, &hash, it.Placement, it.Seg, it.Off, it.Size)
		}
	}
	if objects != len(hashes) {
		t.Fatalf("body %x: %d objects, the count says %d", body, len(hashes), objects)
	}
	if !bytes.Equal(rebuilt, body) {
		t.Fatalf("body\n%x written again by the primitives of the core as\n%x", body, rebuilt)
	}
	out = append(out, fmt.Sprintf("events %d next %d", head.Events, head.NextEvent))
	return out, nil
}

// coreWhyOf is why the core cursor failed with f, or the zero ckpWhy.
func coreWhyOf(f *core.Failure, body []byte) ckpWhy {
	if f == nil {
		return ckpWhy{}
	}
	return coreCkpWhy(f, body)
}

// compareCheckpoint runs decodeCheckpoint and the cursor of the core on the body of the checkpoint b, if its header is
// valid, and compares the reason and the state.
func compareCheckpoint(t *testing.T, b []byte) {
	t.Helper()
	h, body, err := parseCheckpoint(ckpPath, b)
	if err != nil {
		return
	}
	st, why := decodeCheckpoint(h, body, new(owner))
	reason := why.text()
	got, cf := coreCkpState(t, h, body, 100)
	if text := coreWhy(cf, body); text != reason {
		t.Fatalf("checkpoint %x: Go %q, core %q", b, reason, text)
	}
	if cw := coreWhyOf(cf, body); cw != why {
		t.Fatalf("checkpoint %x: Go %+v, core %+v", b, why, cw)
	}
	if _, pw := (coreCodec{}).decodeCheckpoint(h, body, new(owner)); pw != why {
		t.Fatalf("checkpoint %x: Go %+v, the core codec %+v", b, why, pw)
	}
	// What the cursor carries from one call of the core to the next gives the same elements and the same failure when
	// a call has room for one, two, three, 64 and 65 elements, and, in a body that has more than a call of the core
	// fills, 1024, 1025 and 2048.
	batches := []int{1, 2, 3, 64, 65}
	if len(body) > 3*core.CkpBatch {
		batches = append(batches, core.CkpBatch, core.CkpBatch+1, 2*core.CkpBatch)
	}
	for _, batch := range batches {
		again, af := coreCkpState(t, h, body, batch)
		if text := coreWhy(af, body); text != reason || coreWhyOf(af, body) != why || !slices.Equal(again, got) {
			t.Fatalf("checkpoint %x with batches of %d: %q, want %q, and\n%s\nwant\n%s", b, batch, text, reason,
				strings.Join(again, "\n"), strings.Join(got, "\n"))
		}
	}
	if reason != "" {
		return
	}
	// The order of the lines is that of the cursor: the tables in order, the keys in order, then the objects.
	want := ckpState(st)
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(want, got) {
		t.Fatalf("checkpoint %x: Go\n%s\ncore\n%s", b, strings.Join(want, "\n"), strings.Join(got, "\n"))
	}
}

// FuzzCoreCheckpoint checks that the core reads the body of a checkpoint as decodeCheckpoint does, and writes it with its
// primitives as writeCheckpoint does, in the programs 1, 2 and 3.
func FuzzCoreCheckpoint(f *testing.F) {
	for _, seed := range checkpointSeeds() {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		eachProgram(func() {
			for _, c := range [][]byte{b, signedCkp(b)} {
				compareCheckpoint(t, c)
			}
		})
	})
}

// TestCoreCheckpointEveryCut compares decodeCheckpoint and the core on every cut and every changed byte of the seeds
// whose header is valid.
func TestCoreCheckpointEveryCut(t *testing.T) {
	for _, seed := range checkpointSeeds() {
		for k := ckpHeaderSize; k <= len(seed); k++ {
			compareCheckpoint(t, signedCkp(seed[:k]))
		}
		if len(seed) < 400 {
			eachChange(seed[ckpHeaderSize:], func(_ int, c []byte) {
				compareCheckpoint(t, signedCkp(slices.Concat(seed[:ckpHeaderSize], c)))
			})
		}
	}
}

// TestCoreCheckpointStatusKeys reads a checkpoint whose keys are out of order through readCheckpoint with both codecs:
// the status has the kind, the reason and the quoted keys apart, and its texts are as Open and a plan say them.
func TestCoreCheckpointStatusKeys(t *testing.T) {
	fsys, db := newSim(t, Options{CheckpointBytes: -1})
	putKey(t, db, 1, "k", "v")
	closeDB(t, db)
	h := ckpOf(t, fsys)
	for name, c := range map[string]struct {
		body   []byte
		detail string
	}{
		"keys":   {slices.Concat(uv(1, 0, 1, 1, 2), kv("KEYB", "V"), kv("KEYA", "V")), `: "KEYA" after "KEYB"`},
		"equal":  {slices.Concat(uv(1, 0, 1, 1, 3), kv("a", "V"), kv("b", "V"), kv("b", "V")), `: "b" after "b"`},
		"binary": {slices.Concat(uv(1, 0, 1, 1, 2), kv("\xff\x00", "V"), kv("\x80", "V")), `: "\x80" after "\xff\x00"`},
	} {
		setFile(t, fsys, "checkpoint", rawCkp(h, c.body))
		want := ckpStatus{kind: CheckpointDamaged, why: ckpWhy{reason: "keys out of order", detail: c.detail}}
		for cname, codec := range map[string]codec{"go": goCodec{}, "core": coreCodec{}} {
			ck, got, err := readCheckpoint(codec, fsys)
			if err != nil || ck != nil || got != want {
				t.Errorf("%s, %s: %v, %+v, %v; want %+v", name, cname, ck, got, err, want)
			}
			if got.text() != "damaged: keys out of order"+c.detail || got.plain() != "damaged: keys out of order" {
				t.Errorf("%s, %s: the texts are %q and %q", name, cname, got.text(), got.plain())
			}
		}
	}
}

// TestCoreCheckpointOrder runs the cases in which the order of the failures matters: the keys of a table that are out of
// order are refused after the whole table has been read, so that a later failure of the table is what is reported, and
// with the first pair of keys that is out of order named when there are several.
func TestCoreCheckpointOrder(t *testing.T) {
	h1, h2 := hashOf(1), hashOf(2)
	place := func(o ...[]byte) []byte { return slices.Concat(o...) }
	file := func(h [32]byte) []byte { return place(h[:], []byte{byte(placeFile)}, uv(7)) }
	cases := map[string][]byte{
		"keys out of order":              slices.Concat(uv(5, 2, 1, 1, 2), kv("b", "1"), kv("a", "2"), uv(0)),
		"equal keys":                     slices.Concat(uv(5, 2, 1, 1, 2), kv("a", "1"), kv("a", "2"), uv(0)),
		"keys out of order, truncated":   slices.Concat(uv(5, 2, 1, 1, 3), kv("b", "1"), kv("a", "2"), []byte{1}),
		"keys out of order, sealed":      slices.Concat(uv(5, 2, 1, 1, 3), kv("b", "1"), kv("a", "2"), uv(1), []byte{1, 1, 'c', 1}),
		"keys out of order, last":        slices.Concat(uv(5, 2, 2, 1, 2), kv("b", "1"), kv("a", "2"), uv(2, 1), kv("a", "")),
		"keys out of order, descending":  slices.Concat(uv(5, 2, 1, 1, 3), kv("c", "1"), kv("b", "2"), kv("a", "3"), uv(0)),
		"keys out of order, then equal":  slices.Concat(uv(5, 2, 1, 1, 3), kv("b", "1"), kv("a", "2"), kv("a", "3"), uv(0)),
		"keys out of order, three pairs": slices.Concat(uv(5, 2, 1, 1, 4), kv("b", "1"), kv("a", "2"), kv("c", "3"), kv("a", "4"), uv(0)),
		"tables out of order":            slices.Concat(uv(5, 2, 2, 2, 1), kv("a", ""), uv(1, 1), kv("a", ""), uv(0)),
		"tables out of order, no keys":   slices.Concat(uv(5, 2, 2, 2, 1), kv("a", ""), uv(1, 0), uv(0)),
		"tables out of order, cut":       slices.Concat(uv(5, 2, 2, 2, 1), kv("a", ""), uv(1)),
		"table without keys":             slices.Concat(uv(5, 2, 1, 1, 0), uv(0)),
		"table 0":                        slices.Concat(uv(5, 2, 1, 0, 1), kv("a", ""), uv(0)),
		"objects out of order":           slices.Concat(uv(5, 2, 0, 2), file(h2), file(h1)),
		"objects equal":                  slices.Concat(uv(5, 2, 0, 2), file(h1), file(h1)),
		"objects, the second cut":        slices.Concat(uv(5, 2, 0, 2), file(h1), h1[:31]),
		"object, bad placement":          slices.Concat(uv(5, 2, 0, 1), h1[:], []byte{3}, uv(1)),
		"object, truncated placement":    slices.Concat(uv(5, 2, 0, 1), h1[:]),
		"object, out of order and bad":   slices.Concat(uv(5, 2, 0, 2), file(h2), h1[:], []byte{9}),
		"trailing bytes":                 slices.Concat(uv(5, 2, 0, 0), []byte{0}),
		"bad event counts":               slices.Concat(uv(5, 5, 0, 0)),
		"no next event":                  slices.Concat(uv(0, 0, 0, 0)),
		"valid, one of each":             slices.Concat(uv(5, 2, 1, 1, 1), kv("a", "1"), uv(2), file(h1), place(h2[:], []byte{byte(placeInline)}, uv(3, 80, 10))),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			compareCheckpoint(t, rawCkp(ckpHeader{gen: 2, seq: 9, seg: 3, off: 4096, recCRC: 7}, body))
		})
	}
	// The place of an object: every bound, with a segment of 3 in the header.
	for _, c := range []struct{ seg, off, size uint64 }{
		{0, 80, 1}, {3, 80, 1}, {4, 80, 1}, {3, 71, 1}, {3, 72, 1}, {1<<63 - 1, 80, 1}, {3, 1 << 63, 1}, {3, 1<<63 - 1, 1},
		{3, 100, 1<<63 - 101}, {3, 100, 1<<63 - 100}, {3, 100, 1<<63 - 99}, {3, 100, 1 << 63}, {3, 100, 1<<28 + 1},
		{3, 100, 1 << 28}, {2, 72, 0}, {3, 1<<63 - 2, 1},
	} {
		body := slices.Concat(uv(5, 2, 0, 1), h1[:], []byte{byte(placeInline)}, uv(c.seg, c.off, c.size))
		compareCheckpoint(t, rawCkp(ckpHeader{gen: 2, seq: 9, seg: 3, off: 4096}, body))
	}
}

// manyElementsCheckpoint returns the body of a checkpoint with 3 tables of 30 keys and 80 objects, 174 elements, which
// takes three calls of the core with batches of 64.
func manyElementsCheckpoint() []byte {
	body := uv(9, 4, 3)
	for _, id := range []uint64{2, 5, 300} {
		body = slices.Concat(body, uv(id, 30))
		for k := range 30 {
			body = slices.Concat(body, kv(fmt.Sprintf("key-%02d", k), strings.Repeat("v", k)))
		}
	}
	body = slices.Concat(body, uv(80))
	for k := range 80 {
		h := hashOf(byte(k))
		if k%2 == 0 {
			body = slices.Concat(body, h[:], []byte{byte(placeInline)}, uv(3, 100+uint64(k), 1+uint64(k)))
		} else {
			body = slices.Concat(body, h[:], []byte{byte(placeFile)}, uv(uint64(k)<<33))
		}
	}
	return body
}

// TestCoreCheckpointMany compares a checkpoint of 174 elements, which takes three calls of 64, whole and cut at every byte, and with a key out
// of order in each of its tables.
func TestCoreCheckpointMany(t *testing.T) {
	h := ckpHeader{gen: 2, seq: 9, seg: 3, off: 4096, recCRC: 7}
	body := manyElementsCheckpoint()
	compareCheckpoint(t, rawCkp(h, body))
	for k := range len(body) + 1 {
		compareCheckpoint(t, rawCkp(h, body[:k]))
	}
	compareCheckpoint(t, rawCkp(h, append(slices.Clone(body), 0)))
	for _, key := range []string{"key-07", "key-29"} {
		// The key that comes after the first key of the table is out of order by being changed to one before it.
		c := bytes.Replace(body, []byte(key), []byte("key-00"), 3)
		compareCheckpoint(t, rawCkp(h, c))
	}
}

// hugeCheckpoint returns the body of a checkpoint with 3 tables of 700 keys and 150 objects, 2254 elements, which takes
// more than one call of the core with a batch of any size; swap is the index of a key of each table that
// is exchanged with the next one, or -1.
func hugeCheckpoint(swap int) []byte {
	body := uv(9, 4, 3)
	for _, id := range []uint64{2, 5, 300} {
		keys := make([]string, 700)
		for k := range keys {
			keys[k] = fmt.Sprintf("key-%04d", k)
		}
		if swap >= 0 {
			keys[swap], keys[swap+1] = keys[swap+1], keys[swap]
		}
		body = slices.Concat(body, uv(id, uint64(len(keys))))
		for k, key := range keys {
			body = slices.Concat(body, kv(key, strings.Repeat("v", k%7)))
		}
	}
	body = slices.Concat(body, uv(150))
	for k := range 150 {
		h := hashOf(byte(k))
		body = slices.Concat(body, h[:], []byte{byte(placeFile)}, uv(uint64(k)<<33))
	}
	return body
}

// TestCoreCheckpointHuge compares a checkpoint of more than 2048 elements, which the cursor reads in several calls of the
// core whatever the batch is, whole, cut at some places, and with a pair of keys that is out of order at the places where
// the calls end.
func TestCoreCheckpointHuge(t *testing.T) {
	h := ckpHeader{gen: 2, seq: 9, seg: 3, off: 4096, recCRC: 7}
	body := hugeCheckpoint(-1)
	compareCheckpoint(t, rawCkp(h, body))
	compareCheckpoint(t, rawCkp(h, append(slices.Clone(body), 0)))
	for k := len(body) - 1; k > 0; k -= 997 {
		compareCheckpoint(t, rawCkp(h, body[:k]))
	}
	for k := len(body) - 1; k > len(body)-40; k-- {
		compareCheckpoint(t, rawCkp(h, body[:k]))
	}
	for _, swap := range []int{0, 320, 321, 322, 643, 644, 645, 698} {
		compareCheckpoint(t, rawCkp(h, hugeCheckpoint(swap)))
	}
}

// TestCoreCheckpointKeyOrder compares the order of two keys and of two hashes, which the core checks eight bytes at a
// time, with the Go decoder: keys of lengths around the multiples of 8 that differ at every place by one, keys that share
// a prefix, and hashes that differ at each of their bytes.
func TestCoreCheckpointKeyOrder(t *testing.T) {
	h := ckpHeader{gen: 2, seq: 9, seg: 3, off: 4096, recCRC: 7}
	alpha := []byte{0x00, 0x01, 0x7f, 0x80, 0xfe, 0xff}
	r := rand.New(rand.NewPCG(1, 2))
	random := func(n int) []byte {
		b := make([]byte, n)
		for i := range b {
			b[i] = alpha[r.IntN(len(alpha))]
		}
		return b
	}
	var inOrder, refused int
	check := func(body []byte) {
		t.Helper()
		b := rawCkp(h, body)
		hh, bb, err := parseCheckpoint(ckpPath, b)
		if err != nil {
			t.Fatalf("header refused: %v", err)
		}
		if _, why := decodeCheckpoint(hh, bb, new(owner)); why == (ckpWhy{}) {
			inOrder++
		} else {
			refused++
		}
		compareCheckpoint(t, b)
	}
	keys := func(a, b []byte) []byte {
		return slices.Concat(uv(5, 2, 1, 1, 2), kv(string(a), "1"), kv(string(b), "2"), uv(0))
	}
	lens := []int{0, 1, 7, 8, 9, 15, 16, 17, 24, 25}
	for _, la := range lens {
		for _, lb := range lens {
			for p := 0; p <= max(la, lb); p++ {
				for _, d := range []int{-1, 0, 1} {
					a := random(la)
					b := slices.Clone(a)
					if lb <= la {
						b = b[:lb]
					} else {
						b = append(b, random(lb-la)...)
					}
					if p < len(a) && p < len(b) && d != 0 {
						if d < 0 && a[p] > 0 {
							b[p] = a[p] - 1
						} else if d > 0 && a[p] < 255 {
							b[p] = a[p] + 1
						}
					}
					check(keys(a, b))
				}
			}
		}
	}
	for range 5000 {
		a := random(r.IntN(20))
		check(keys(a, slices.Concat(a[:r.IntN(len(a)+1)], random(r.IntN(20)))))
	}
	file := func(h [32]byte) []byte { return slices.Concat(h[:], []byte{byte(placeFile)}, uv(7)) }
	for p := range 32 {
		for _, d := range []int{-1, 1} {
			var h1 [32]byte
			copy(h1[:], random(32))
			h1[p] = 0x80
			h2 := h1
			h2[p] = byte(int(h1[p]) + d)
			check(slices.Concat(uv(5, 2, 0, 2), file(h1), file(h2)))
		}
	}
	if inOrder == 0 || refused == 0 {
		t.Fatalf("%d pairs in order and %d refused: the cases do not cover both", inOrder, refused)
	}
}

// TestCoreRecordManyOps compares the record that the Go decoder and the core make of a body with more ops than the core
// fills in a call (core.OpsBatch), around one, two and three calls, whole and cut, by parseBody of the core and by the
// ops that a scan adds to the record whose header it knows.
func TestCoreRecordManyOps(t *testing.T) {
	rng := rand.New(rand.NewPCG(31, 32))
	var scratch bodyScratch
	for _, n := range []int{core.OpsBatch - 1, core.OpsBatch, core.OpsBatch + 1, 2 * core.OpsBatch, 2*core.OpsBatch + 1, 3 * core.OpsBatch} {
		ops := randomOps(rng, n)
		for _, body := range [][]byte{appendCommit(nil, 7, ops), appendBase(nil, 8, 3, ops)} {
			compareBody(t, body)
			want, reason := parseBody(body)
			if reason != "" || len(want.ops) != n {
				t.Fatalf("%d ops: Go %q with %d ops", n, reason, len(want.ops))
			}
			got, reason := coreCodec{}.parseBody(body)
			if reason != "" || !reflect.DeepEqual(got, want) {
				t.Fatalf("%d ops: parseBody of the core %q, %+v, want %+v", n, reason, got, want)
			}
			rec := want
			rec.ops = nil
			scanned, err := coreRecordOps(body, rec, &scratch)
			if err != nil || !reflect.DeepEqual(scanned, want) {
				t.Fatalf("%d ops: coreRecordOps %v, %+v, want %+v", n, err, scanned, want)
			}
			for _, k := range []int{len(body) - 1, len(body) / 2, 12} {
				cut, reason := parseBody(body[:k])
				if got, why := (coreCodec{}).parseBody(body[:k]); why != reason || !reflect.DeepEqual(got, cut) {
					t.Fatalf("%d ops cut at %d: parseBody of the core %q, want %q", n, k, why, reason)
				}
			}
		}
	}
}

// lowerCoreOps sets the start and the most of the room for the descriptors of ops of coreDecide, until the end of t.
func lowerCoreOps(t *testing.T, start, most int) {
	t.Helper()
	oldStart, oldMost := testKnobs.coreOpsStart, testKnobs.coreOpsMax
	testKnobs.coreOpsStart, testKnobs.coreOpsMax = start, most
	t.Cleanup(func() { testKnobs.coreOpsStart, testKnobs.coreOpsMax = oldStart, oldMost })
}

// roomOps makes n ops that apply to the state: puts of distinct keys, and, if del, a delete of the key before it for
// every second op.
func roomOps(n int, del bool) []op {
	ops := make([]op, n)
	for i := range ops {
		ops[i] = op{code: opPut, table: 1, key: fmt.Sprintf("k%07d", i), value: []byte{byte(i), byte(i >> 8)}}
		if del && i%2 == 1 {
			ops[i] = op{code: opDelete, table: 1, key: fmt.Sprintf("k%07d", i-1)}
		}
	}
	return ops
}

// TestCoreDecideOpsRoom compares decide and coreDecide on logs whose records have as many ops as the room for the
// descriptors of the core holds, one more, and more than the room grows to, in orders that grow the room and that find
// it grown, and on records with a damaged body, which both refuse the same whatever the room is.
func TestCoreDecideOpsRoom(t *testing.T) {
	base, _ := build(t, Options{}, 3)
	clear(decideTally)
	t.Cleanup(func() { logTally(t, "writer found", "writer corrupt") })
	// A log of generation 1 and one of generation 2 whose records have ns ops; for generation 2, the first is the base.
	check := func(t *testing.T, ns []int, damage func(b []byte) []byte) {
		t.Helper()
		for _, gen := range []genNum{1, 2} {
			fsys := copyFS(base)
			removeFile(t, fsys, seg1)
			var bodies [][]byte
			seq, rest := seqNum(1), ns
			if gen == 2 {
				bodies = append(bodies, appendBase(nil, 3, 0, roomOps(ns[0], false)),
					appendBaseEnd(nil, 3, baseEnd{parts: 1, keys: uint64(ns[0]), nextEvent: 1}))
				seq, rest = 4, ns[1:]
			}
			for i, n := range rest {
				body := appendCommit(nil, seq, roomOps(n, true))
				if damage != nil && i == len(rest)/2 {
					body = damage(body)
				}
				bodies = append(bodies, body)
				seq++
			}
			first := seqNum(1)
			if gen == 2 {
				first = 3
			}
			writeSeg(t, fsys, gen, 1, first, bodies...)
			what := fmt.Sprintf("generation %d, %v ops, start %d, most %d", gen, ns, coreOpsStart(), coreOpsMax())
			compareDecideAll(t, fsys, what)
			if damage == nil {
				if _, err := decide(fsys, func(s segFile, off, end segOff) ([]byte, error) {
					return readRange(fsys, s.name, off, end, false)
				}); err != nil {
					t.Fatalf("%s: decide: %v", what, err)
				}
			}
		}
	}
	damages := []struct {
		name string
		do   func(b []byte) []byte
	}{
		{"cut in an op", func(b []byte) []byte { return b[:max(len(b)-2, minBody)] }},
		{"a byte after the ops", func(b []byte) []byte { return append(slices.Clone(b), 0) }},
		{"cut before the ops", func(b []byte) []byte { return b[:minBody] }},
	}
	for _, c := range []struct{ start, most int }{{4, 16}, {0, 16}, {1, 1}, {0, 0}, {3, 3}, {256, 1 << 16}} {
		t.Run(fmt.Sprintf("room %d to %d", c.start, c.most), func(t *testing.T) {
			lowerCoreOps(t, c.start, c.most)
			s, m := c.start, c.most
			whole := [][]int{
				{s}, {s + 1}, {0, s, s + 1, s, s + 1, 0}, {s + 1, s + 1, s}, {s + 3, s + 2, s + 1, s},
				{m}, {m + 1}, {m + 1, m + 1}, {m, m + 1, m, 3}, {s + 1, m - 1, m, m + 1, m, s, m + 1},
			}
			for _, ns := range whole {
				if slices.Min(ns) < 0 {
					continue
				}
				check(t, ns, nil)
			}
			for _, d := range damages {
				t.Run(d.name, func(t *testing.T) {
					for _, n := range []int{1, s, s + 1, m, m + 1} {
						if m > 1000 && n > 1000 {
							continue // the default room: the long records are whole
						}
						check(t, []int{2, n, 3}, d.do)
						check(t, []int{n, 0, n}, d.do)
					}
				})
			}
		})
	}
}
