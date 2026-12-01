//go:build linux && cgo && whiteroom_core

package core

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"unsafe"
)

// uvarintRef is ops.go's uvarint.
func uvarintRef(b []byte) (uint64, int) {
	v, n := binary.Uvarint(b)
	if n > 1 && b[n-1] == 0 {
		return 0, -n
	}
	return v, n
}

func TestUvarintGo(t *testing.T) {
	check := func(b []byte, from int) {
		t.Helper()
		wv, wn := uvarintRef(b[from:])
		if v, n := Uvarint(b, from); v != wv || n != wn {
			t.Fatalf("%x from %d: (%d, %d), want (%d, %d)", b, from, v, n, wv, wn)
		}
	}
	rep := func(c byte, n int, tail ...byte) []byte { return append(bytes.Repeat([]byte{c}, n), tail...) }
	edge := [][]byte{
		nil, {}, {0}, {1}, {0x7f}, {0x80}, {0x80, 0}, {0x80, 1}, {0xff, 0x7f}, {0xff, 0}, {0xff, 0x80, 0},
		rep(0x80, 9), rep(0x80, 10), rep(0x80, 10, 0), rep(0x80, 10, 1), rep(0x80, 11), rep(0xff, 9), rep(0xff, 10),
		rep(0xff, 10, 0), rep(0xff, 10, 1), rep(0xff, 11), rep(0xff, 9, 1), rep(0xff, 9, 2), rep(0xff, 9, 0),
		rep(0xff, 9, 0x7f), rep(0x80, 9, 1), rep(0x80, 9, 2), rep(0x80, 9, 0), rep(0x80, 8, 0), rep(0x80, 8, 1),
	}
	for _, b := range edge {
		for from := range len(b) + 1 {
			check(b, from)
		}
	}
	if v, n := Uvarint(rep(0xff, 9, 1), 0); v != math.MaxUint64 || n != 10 {
		t.Fatalf("MaxUint64: (%d, %d)", v, n)
	}
	r := rand.New(rand.NewPCG(5, 6))
	for range 100000 {
		b := make([]byte, r.IntN(14))
		for i := range b {
			switch r.IntN(4) {
			case 0:
				b[i] = 0x80
			case 1:
				b[i] = 0xff
			case 2:
				b[i] = byte(r.IntN(3))
			default:
				b[i] = byte(r.Uint32())
			}
		}
		check(b, 0)
		check(b, r.IntN(len(b)+1))
	}
	prefix := []byte("prefix")
	for k := range 65 {
		for _, v := range []uint64{1<<k - 1, 1 << k, 1<<k + 1, r.Uint64() >> k} {
			want := binary.AppendUvarint(slices.Clone(prefix), v)
			got := AppendUvarint(slices.Clone(prefix), v)
			if !bytes.Equal(got, want) {
				t.Fatalf("AppendUvarint(%d) = %x, want %x", v, got, want)
			}
			if gv, n := Uvarint(got, len(prefix)); gv != v || n != len(got)-len(prefix) {
				t.Fatalf("Uvarint of the encoding of %d: (%d, %d)", v, gv, n)
			}
		}
	}
}

// sentinel returns n bytes of 0xa5, in a slice of uint64 so that the C structs in it are aligned.
func sentinel(n uint64) []uint64 {
	s := make([]uint64, (n+7)/8)
	for i := range s {
		s[i] = 0xa5a5a5a5a5a5a5a5
	}
	return s
}

func zeroPrefix(s []uint64, n uint64) bool {
	for _, c := range unsafe.Slice((*byte)(unsafe.Pointer(&s[0])), n) {
		if c != 0 {
			return false
		}
	}
	return true
}

var badParams = []Params{{0, 100}, {1, 0}, {1, 8}, {1, 1<<28 + 1}, {^uint32(0), ^uint32(0)}, {0, 0}}

// TestGuardsFormats checks that every decoder and encoder refuses a bad call with the bad-call status, and that the
// outputs it has been given are zero then.
func TestGuardsFormats(t *testing.T) {
	good := &Params{3, 1 << 20}
	buf := make([]byte, 256)
	bp := unsafe.Pointer(&buf[0])
	sizes := map[string]uint64{"failure": abi(2), "seg": abi(3), "slot": abi(4), "ckp": abi(5), "u32": 4}
	type decoder struct {
		name string
		outs []string // the kinds of the outputs, by their size
		call func(b unsafe.Pointer, n uint64, p *Params, o []unsafe.Pointer) int
	}
	decoders := []decoder{
		{"seg", []string{"seg", "failure"}, func(b unsafe.Pointer, n uint64, p *Params, o []unsafe.Pointer) int {
			return segParseRaw(b, n, p, 1, 1, o[0], o[1])
		}},
		{"slot", []string{"slot", "failure"}, func(b unsafe.Pointer, n uint64, p *Params, o []unsafe.Pointer) int {
			return slotParseRaw(b, n, p, 0, o[0], o[1])
		}},
		{"head", []string{"slot", "u32", "failure"}, func(b unsafe.Pointer, n uint64, p *Params, o []unsafe.Pointer) int {
			return headParseRaw(b, n, p, o[0], o[1], o[2])
		}},
		{"obj", []string{"u32", "failure"}, func(b unsafe.Pointer, n uint64, p *Params, o []unsafe.Pointer) int {
			return objParseRaw(b, n, p, o[0], o[1])
		}},
		{"ckp header", []string{"ckp", "failure"}, func(b unsafe.Pointer, n uint64, p *Params, o []unsafe.Pointer) int {
			return ckpHeaderParseRaw(b, n, p, o[0], o[1])
		}},
		{"ckp", []string{"ckp", "failure"}, func(b unsafe.Pointer, n uint64, p *Params, o []unsafe.Pointer) int {
			return ckpParseRaw(b, n, p, o[0], o[1])
		}},
	}
	for _, d := range decoders {
		t.Run(d.name, func(t *testing.T) {
			run := func(b unsafe.Pointer, n uint64, p *Params, nilOut int) (int, [][]uint64) {
				outs := make([][]uint64, len(d.outs))
				ptrs := make([]unsafe.Pointer, len(d.outs))
				for i, o := range d.outs {
					outs[i] = sentinel(sizes[o])
					if i != nilOut {
						ptrs[i] = unsafe.Pointer(&outs[i][0])
					}
				}
				return d.call(b, n, p, ptrs), outs
			}
			refused := func(what string, b unsafe.Pointer, n uint64, p *Params) {
				t.Helper()
				st, outs := run(b, n, p, -1)
				if st != statusBadCall {
					t.Errorf("%s: status %d", what, st)
				}
				for i, o := range d.outs {
					if !zeroPrefix(outs[i], sizes[o]) {
						t.Errorf("%s: output %d is not zero", what, i)
					}
				}
			}
			refused("NULL buffer", nil, 16, good)
			for _, n := range []uint64{1 << 62, 1<<62 + 1, 1 << 63, ^uint64(0)} {
				refused(fmt.Sprintf("length %d", n), bp, n, good)
			}
			refused("NULL params", bp, 16, nil)
			for _, p := range badParams {
				refused(fmt.Sprintf("params %+v", p), bp, 16, &p)
				refused(fmt.Sprintf("params %+v, no bytes", p), nil, 0, &p)
			}
			for i := range d.outs {
				if st, _ := run(bp, 16, good, i); st != statusBadCall {
					t.Errorf("NULL output %d: status %d", i, st)
				}
			}
			// No bytes, with or without a pointer, is a short file (a head of 0 bytes), not a bad call.
			for _, b := range []unsafe.Pointer{nil, bp} {
				st, outs := run(b, 0, good, -1)
				if st != int(KindCorrupt) {
					t.Errorf("no bytes: status %d", st)
				}
				got := ReasonCode(outs[len(outs)-1][0] >> 32)
				if want := map[bool]ReasonCode{true: ReasonBadFileSize, false: ReasonShortFile}[d.name == "head"]; got != want {
					t.Errorf("no bytes: reason %d, want %d", got, want)
				}
			}
		})
	}
	{
		o := [][]uint64{sentinel(sizes["slot"]), sentinel(sizes["failure"])}
		st := slotParseRaw(bp, 64, good, 2, unsafe.Pointer(&o[0][0]), unsafe.Pointer(&o[1][0]))
		if st != statusBadCall || !zeroPrefix(o[0], sizes["slot"]) || !zeroPrefix(o[1], sizes["failure"]) {
			t.Errorf("slot 2: status %d", st)
		}
	}

	puts := []struct {
		name string
		in   string // the kind of the input struct, or ""
		out  uint64
		call func(out unsafe.Pointer, p *Params, in unsafe.Pointer) int
	}{
		{"seg", "seg", 64, func(out unsafe.Pointer, p *Params, in unsafe.Pointer) int { return segPutRaw(out, p, in) }},
		{"slot", "slot", 64, func(out unsafe.Pointer, p *Params, in unsafe.Pointer) int { return slotPutRaw(out, p, in) }},
		{"obj", "", 16, func(out unsafe.Pointer, p *Params, _ unsafe.Pointer) int { return objPutRaw(out, p) }},
		{"ckp", "ckp", 64, func(out unsafe.Pointer, p *Params, in unsafe.Pointer) int { return ckpPutRaw(out, p, in) }},
	}
	for _, d := range puts {
		t.Run("put "+d.name, func(t *testing.T) {
			out := sentinel(d.out)
			in := sentinel(sizes[d.in] + 8)
			ip := unsafe.Pointer(&in[0])
			if d.in == "" {
				ip = nil
			}
			if st := d.call(unsafe.Pointer(&out[0]), good, ip); st != statusOK {
				t.Fatalf("status %d", st)
			}
			if d.in != "" {
				if st := d.call(unsafe.Pointer(&out[0]), good, nil); st != statusBadCall {
					t.Errorf("NULL input: status %d", st)
				}
			}
			if st := d.call(nil, good, ip); st != statusBadCall {
				t.Errorf("NULL output: status %d", st)
			}
			if st := d.call(unsafe.Pointer(&out[0]), nil, ip); st != statusBadCall {
				t.Errorf("NULL params: status %d", st)
			}
			for _, p := range badParams {
				if st := d.call(unsafe.Pointer(&out[0]), &p, ip); st != statusBadCall {
					t.Errorf("params %+v: status %d", p, st)
				}
			}
		})
	}

	var v, l uint64 = 7, 7
	if st := uvarintGetRaw(bp, 16, 0, nil, &l); st != statusBadCall {
		t.Errorf("uvarint NULL value: status %d", st)
	}
	if st := uvarintGetRaw(bp, 16, 0, &v, nil); st != statusBadCall {
		t.Errorf("uvarint NULL length: status %d", st)
	}
	for _, c := range []struct {
		b    unsafe.Pointer
		n    uint64
		from uint64
	}{{nil, 16, 0}, {bp, 1 << 62, 0}, {bp, ^uint64(0), 0}, {bp, 16, 17}, {nil, 0, 1}} {
		v, l = 7, 7
		if st := uvarintGetRaw(c.b, c.n, c.from, &v, &l); st != statusBadCall || v != 0 || l != 0 {
			t.Errorf("uvarint %+v: status %d, value %d, length %d", c, st, v, l)
		}
	}
	for _, b := range []unsafe.Pointer{nil, bp} {
		v, l = 7, 7
		if st := uvarintGetRaw(b, 0, 0, &v, &l); st != statusShort || v != 0 || l != 0 {
			t.Errorf("uvarint of nothing: status %d, value %d, length %d", st, v, l)
		}
	}
	if st := uvarintPutRaw(nil, 1, &l); st != statusBadCall {
		t.Errorf("uvarint put NULL out: status %d", st)
	}
	if st := uvarintPutRaw(bp, 1, nil); st != statusBadCall {
		t.Errorf("uvarint put NULL length: status %d", st)
	}
}

// TestFormatsGo checks, without the engine, that the decoders read what the encoders write, in the window of versions,
// and that what a decoder accepts of bytes that have been damaged is what the encoder writes for the values that it
// reads, with their version.
func TestFormatsGo(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	damage := func(b []byte) []byte {
		c := slices.Clone(b)
		switch r.IntN(4) {
		case 0:
			c[r.IntN(len(c))] ^= 1 << r.IntN(8)
		case 1:
			c[r.IntN(len(c))] = byte(r.Uint32())
		case 2:
			c = c[:r.IntN(len(c)+1)]
		default:
			c = append(c, byte(r.Uint32()))
		}
		return c
	}
	again := func(v uint32) Params { return Params{v, 1 << 20} }
	for cur := uint32(1); cur <= 4; cur++ {
		p := Params{cur, 1 << 20}
		for v := uint32(1); v <= 5; v++ {
			seg := SegHeader{Version: v, Gen: r.Uint64(), Index: r.Uint64(), FirstSeq: r.Uint64(), Salt: r.Uint64()}
			slot := HeadSlot{Version: v, Counter: 6 + 2*(r.Uint64()>>2), Gen: 1 + r.Uint64()>>1, Seg: 1 + r.Uint64()>>1,
				EndOff: 64 + 8*(r.Uint64()>>5), Seq: r.Uint64(), RecCRC: r.Uint32()}
			ckp := CkpHeader{Version: v, RecCRC: r.Uint32(), Gen: 1 + r.Uint64()>>1, Seq: 1 + r.Uint64()>>1,
				Seg: 1 + r.Uint64()>>1, Off: 64 + 8*(r.Uint64()>>5), BodyLen: r.Uint64() >> 2, BodyCRC: r.Uint32()}
			segB, slotB := PutSegHeader(again(v), seg), PutHeadSlot(again(v), slot)
			ckpB, objB := PutCkpHeader(again(v), ckp), PutObjHeader(again(v))
			in := v <= cur && v+1 >= cur
			if got, f := ParseSegHeader(p, segB, seg.Gen, seg.Index); in != (f == nil) || in && got != seg {
				t.Errorf("seg, program %d, version %d: %+v, %+v", cur, v, got, f)
			}
			if got, f := ParseHeadSlot(p, slotB, int(slot.Counter%2)); in != (f == nil) || in && got != slot {
				t.Errorf("slot, program %d, version %d: %+v, %+v", cur, v, got, f)
			}
			if got, f := ParseCkpHeader(p, ckpB); in != (f == nil) || in && got != ckp {
				t.Errorf("ckp, program %d, version %d: %+v, %+v", cur, v, got, f)
			}
			if got, f := ParseObjHeader(p, objB); in != (f == nil) || in && got != v {
				t.Errorf("obj, program %d, version %d: %d, %+v", cur, v, got, f)
			}
			if _, f := ParseSegHeader(p, segB, seg.Gen, seg.Index); f != nil && !in &&
				(f.Kind != KindVersion || f.Version() != v) {
				t.Errorf("seg, program %d, version %d: %+v", cur, v, f)
			}
			for range 300 {
				b := damage(segB)
				if got, f := ParseSegHeader(p, b, seg.Gen, seg.Index); f == nil &&
					!bytes.Equal(PutSegHeader(again(got.Version), got), b[:SegHeaderSize]) {
					t.Fatalf("seg %x: %+v", b, got)
				}
				b = damage(slotB)
				if got, f := ParseHeadSlot(p, b, int(slot.Counter%2)); f == nil &&
					!bytes.Equal(PutHeadSlot(again(got.Version), got), b[:HeadSlotSize]) {
					t.Fatalf("slot %x: %+v", b, got)
				}
				b = damage(ckpB)
				if got, f := ParseCkpHeader(p, b); f == nil &&
					!bytes.Equal(PutCkpHeader(again(got.Version), got), b[:CkpHeaderSize]) {
					t.Fatalf("ckp %x: %+v", b, got)
				}
				b = damage(objB)
				if got, f := ParseObjHeader(p, b); f == nil && !bytes.Equal(PutObjHeader(again(got)), b[:ObjHeaderSize]) {
					t.Fatalf("obj %x: %d", b, got)
				}
			}
		}
	}
}
