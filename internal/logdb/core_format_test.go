//go:build linux && cgo && whiteroom_core

package logdb

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/core"
)

// coreParams are what Go passes to the core with every call that decodes.
func coreParams() core.Params {
	return core.Params{Current: currentVersion(), MaxBody: uint32(maxBody)}
}

// withVersion is the parameters that write the version v.
func withVersion(v uint32) core.Params {
	return core.Params{Current: v, MaxBody: uint32(maxBody)}
}

// coreError makes the error that the engine returns for the failure f of the core, for the file at path that holds b.
func coreError(path string, f *core.Failure, b []byte) error {
	switch {
	case f == nil:
		return nil
	case f.Kind == core.KindVersion:
		return &VersionError{Path: path, Version: f.Version(), Known: currentVersion()}
	case f.Kind == core.KindCorrupt:
		return &CorruptError{Path: path, Offset: f.Offset, Reason: f.Reason(b)}
	}
	return fmt.Errorf("failure %+v", f)
}

// sameOutcome checks that the engine and the core refuse in the same way: both accept, or the errors have the same
// type, fields and text.
func sameOutcome(t *testing.T, what string, b []byte, goErr, coreErr error) {
	t.Helper()
	if (goErr == nil) != (coreErr == nil) {
		t.Fatalf("%s of %x: Go %v, core %v", what, b, goErr, coreErr)
	}
	if goErr == nil {
		return
	}
	if reflect.TypeOf(goErr) != reflect.TypeOf(coreErr) || !reflect.DeepEqual(goErr, coreErr) ||
		goErr.Error() != coreErr.Error() {
		t.Fatalf("%s of %x (program %d): Go %v (%T), core %v (%T)", what, b, currentVersion(), goErr, goErr, coreErr,
			coreErr)
	}
}

// The encoders of Go write the version of the program for a header of version 0.
func segOfCore(h core.SegHeader) segHeader {
	return segHeader{version: h.Version, gen: genNum(h.Gen), index: segNum(h.Index), firstSeq: seqNum(h.FirstSeq), salt: h.Salt}
}

func slotOfCore(s core.HeadSlot) headSlot {
	return headSlot{
		version: s.Version, counter: s.Counter, gen: genNum(s.Gen), seg: segNum(s.Seg), end: segOff(s.EndOff),
		seq: seqNum(s.Seq), crc: s.RecCRC,
	}
}

func ckpOfCore(h core.CkpHeader) ckpHeader {
	return ckpHeader{
		version: h.Version, gen: genNum(h.Gen), seq: seqNum(h.Seq), seg: segNum(h.Seg), off: segOff(h.Off),
		recCRC: h.RecCRC, bodyLen: int64(h.BodyLen), bodyCRC: h.BodyCRC,
	}
}

// compareSegHeader runs parseSegHeader and the core on b for the generation and the index, and compares what they
// return and what the encoders write for it. It returns whether the header was accepted.
func compareSegHeader(t *testing.T, b []byte, gen, index uint64) bool {
	t.Helper()
	h, goErr := parseSegHeader(segPath, b, genNum(gen), segNum(index))
	ch, f := core.ParseSegHeader(coreParams(), b, gen, index)
	sameOutcome(t, "segment header", b, goErr, coreError(segPath, f, b))
	if goErr != nil {
		return false
	}
	if segOfCore(ch) != h {
		t.Fatalf("segment header of %x: Go %+v, core %+v", b, h, ch)
	}
	// With its own version, the core writes the bytes that were read; with the version of the program, those of Go.
	if got := core.PutSegHeader(withVersion(ch.Version), ch); !bytes.Equal(got, b[:segHeaderSize]) {
		t.Fatalf("segment header of %x written again by the core as %x", b, got)
	}
	h.version = 0
	if got, want := core.PutSegHeader(coreParams(), ch), appendSegHeader(nil, h); !bytes.Equal(got, want) {
		t.Fatalf("segment header %+v: the core writes %x, Go %x", ch, got, want)
	}
	return true
}

func compareHeadSlot(t *testing.T, b []byte, i int) {
	t.Helper()
	s, goErr := parseHeadSlot(headPath, b, i)
	cs, f := core.ParseHeadSlot(coreParams(), b, i)
	sameOutcome(t, fmt.Sprintf("slot %d", i), b, goErr, coreError(headPath, f, b))
	if goErr != nil {
		return
	}
	if slotOfCore(cs) != s {
		t.Fatalf("slot %d of %x: Go %+v, core %+v", i, b, s, cs)
	}
	if got := core.PutHeadSlot(withVersion(cs.Version), cs); !bytes.Equal(got, b[:headSlotSize]) {
		t.Fatalf("slot of %x written again by the core as %x", b, got)
	}
	s.version = 0
	if got, want := core.PutHeadSlot(coreParams(), cs), appendHeadSlot(nil, s); !bytes.Equal(got, want) {
		t.Fatalf("slot %+v: the core writes %x, Go %x", cs, got, want)
	}
}

func compareHead(t *testing.T, b []byte) {
	t.Helper()
	s, older, goErr := parseHead(headPath, b)
	cs, coreOlder, f := core.ParseHead(coreParams(), b)
	sameOutcome(t, "head", b, goErr, coreError(headPath, f, b))
	if older != coreOlder {
		t.Fatalf("head %x: Go says older %v, core %v", b, older, coreOlder)
	}
	for i := range 2 {
		compareHeadSlot(t, b, i)
		if len(b) > headSlotSize {
			compareHeadSlot(t, b[headSlotSize:], i)
		}
	}
	if goErr != nil {
		return
	}
	if slotOfCore(cs) != s {
		t.Fatalf("head %x: Go %+v, core %+v", b, s, cs)
	}
	i := s.counter % 2
	if got := core.PutHeadSlot(withVersion(cs.Version), cs); !bytes.Equal(got, b[i*headSlotSize:][:headSlotSize]) {
		t.Fatalf("head %x: the core writes the slot again as %x", b, got)
	}
	s.version = 0
	if got, want := core.PutHeadSlot(coreParams(), cs), appendHeadSlot(nil, s); !bytes.Equal(got, want) {
		t.Fatalf("head slot %+v: the core writes %x, Go %x", cs, got, want)
	}
}

func compareObjHeader(t *testing.T, b []byte) {
	t.Helper()
	v, goErr := parseObjHeader(objPath, b)
	cv, f := core.ParseObjHeader(coreParams(), b)
	sameOutcome(t, "object header", b, goErr, coreError(objPath, f, b))
	if goErr != nil {
		return
	}
	if v != cv {
		t.Fatalf("object header of %x: Go %d, core %d", b, v, cv)
	}
	if got := core.PutObjHeader(withVersion(v)); !bytes.Equal(got, b[:objHeaderSize]) {
		t.Fatalf("object header of %x written again by the core as %x", b, got)
	}
	if got, want := core.PutObjHeader(coreParams()), appendObjHeader(nil, currentVersion()); !bytes.Equal(got, want) {
		t.Fatalf("object header: the core writes %x, Go %x", got, want)
	}
}

func compareCkpHeader(t *testing.T, b []byte) {
	t.Helper()
	h, goErr := parseCkpHeader(ckpPath, b)
	ch, f := core.ParseCkpHeader(coreParams(), b)
	sameOutcome(t, "checkpoint header", b, goErr, coreError(ckpPath, f, b))
	if goErr == nil {
		if ckpOfCore(ch) != h {
			t.Fatalf("checkpoint header of %x: Go %+v, core %+v", b, h, ch)
		}
		if got := core.PutCkpHeader(withVersion(ch.Version), ch); !bytes.Equal(got, b[:ckpHeaderSize]) {
			t.Fatalf("checkpoint header of %x written again by the core as %x", b, got)
		}
		h.version = 0
		if got, want := core.PutCkpHeader(coreParams(), ch), appendCkpHeader(nil, h); !bytes.Equal(got, want) {
			t.Fatalf("checkpoint header %+v: the core writes %x, Go %x", ch, got, want)
		}
	}
	// The check of the file: the size and the CRC of the body, without decoding it.
	fh, _, goErr := parseCheckpoint(ckpPath, b)
	cfh, f := core.CheckCheckpoint(coreParams(), b)
	sameOutcome(t, "checkpoint file", b, goErr, coreError(ckpPath, f, b))
	if goErr == nil && ckpOfCore(cfh) != fh {
		t.Fatalf("checkpoint file of %x: Go %+v, core %+v", b, fh, cfh)
	}
}

// FuzzCoreUvarint checks that the core reads and writes uvarints as ops.go and binary.AppendUvarint do.
func FuzzCoreUvarint(f *testing.F) {
	rep := func(c byte, n int, tail ...byte) []byte { return append(bytes.Repeat([]byte{c}, n), tail...) }
	seeds := [][]byte{
		nil, {0}, {1}, {0x7f}, {0x80}, {0x80, 0}, {0x80, 1}, {0xff, 0x7f}, {0xff, 0}, rep(0x80, 9), rep(0x80, 10),
		rep(0x80, 10, 0), rep(0x80, 11), rep(0xff, 9, 1), rep(0xff, 9, 2), rep(0xff, 10), rep(0xff, 10, 1),
		uv(0), uv(127), uv(128), uv(1<<14 - 1), uv(1 << 14), uv(1<<63 - 1), uv(1 << 63), uv(1<<64 - 1),
		append(uv(5), uv(1<<40)...), append(uv(5), 0x80, 0x00),
	}
	for _, seed := range seeds {
		for _, from := range []uint8{0, 1, 2, 11} {
			f.Add(seed, from)
		}
	}
	f.Fuzz(func(t *testing.T, b []byte, from uint8) {
		at := int(from) % (len(b) + 1)
		wantV, wantN := uvarint(b[at:])
		gotV, gotN := core.Uvarint(b, at)
		if wantV != gotV || wantN != gotN {
			t.Fatalf("%x from %d: Go (%d, %d), core (%d, %d)", b, at, wantV, wantN, gotV, gotN)
		}
		if wantN > 0 {
			want := binary.AppendUvarint(nil, wantV)
			if got := core.AppendUvarint(nil, wantV); !bytes.Equal(got, want) || !bytes.Equal(want, b[at:at+wantN]) {
				t.Fatalf("%d: the core writes %x, Go %x, read from %x", wantV, got, want, b[at:at+wantN])
			}
		}
	})
}

// FuzzCoreSegHeader checks that the core decodes the header of a segment as parseSegHeader does, and encodes it as
// appendSegHeader does, in the programs 1, 2 and 3.
func FuzzCoreSegHeader(f *testing.F) {
	for _, seed := range segHeaderSeeds() {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		eachProgram(func() {
			for _, c := range [][]byte{b, signed(b, 0)} {
				gen, index := uint64(1), uint64(1)
				if len(c) >= 32 {
					gen, index = binary.LittleEndian.Uint64(c[16:]), binary.LittleEndian.Uint64(c[24:])
				}
				if compareSegHeader(t, c, gen, index) {
					compareSegHeader(t, c, gen+1, index)
					compareSegHeader(t, c, gen, index+1)
				}
				compareSegHeader(t, c, 1, 1)
			}
		})
	})
}

// FuzzCoreHead checks the head and its slots in the same way.
func FuzzCoreHead(f *testing.F) {
	for _, seed := range headSeeds() {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		eachProgram(func() {
			for _, c := range [][]byte{b, signed(signed(b, 0), headSlotSize)} {
				compareHead(t, c)
			}
		})
	})
}

// FuzzCoreObjHeader checks the header of an object file in the same way.
func FuzzCoreObjHeader(f *testing.F) {
	for _, seed := range objHeaderSeeds() {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		eachProgram(func() { compareObjHeader(t, b) })
	})
}

// FuzzCoreCkpHeader checks the header of a checkpoint, and the check of its file, in the same way.
func FuzzCoreCkpHeader(f *testing.F) {
	for _, seed := range checkpointSeeds() {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		eachProgram(func() {
			for _, c := range [][]byte{b, signed(b, 0), signedCkp(b)} {
				compareCkpHeader(t, c)
			}
		})
	})
}

// TestCoreEachChange compares the decoders on every header with every one of its bytes changed to every other value.
func TestCoreEachChange(t *testing.T) {
	slot := headSlot{counter: 6, gen: 1, seg: 2, end: 128, seq: 5, crc: 9}
	other := headSlot{counter: 7, gen: 1, seg: 2, end: 168, seq: 6, crc: 10}
	files := map[string][]byte{
		"segment":    appendSegHeader(nil, segHeader{gen: 1, index: 2, firstSeq: 3, salt: 4}),
		"head":       headBytes(slot, other),
		"object":     appendObjHeader(nil, 1),
		"checkpoint": rawCkp(ckpHeader{gen: 2, seq: 9, seg: 3, off: 4096, recCRC: 7}, uv(1, 0, 0, 0)),
	}
	for prog := uint32(1); prog <= 3; prog++ {
		t.Run(fmt.Sprintf("program %d", prog), func(t *testing.T) {
			withFormatVersion(t, prog)
			for name, file := range files {
				t.Run(name, func(t *testing.T) {
					eachChange(file, func(_ int, c []byte) {
						switch name {
						case "segment":
							compareSegHeader(t, c, 1, 2)
							compareSegHeader(t, signed(c, 0), 1, 2)
						case "head":
							compareHead(t, c)
							compareHead(t, signed(signed(c, 0), headSlotSize))
						case "object":
							compareObjHeader(t, c)
						case "checkpoint":
							compareCkpHeader(t, c)
							compareCkpHeader(t, signed(c, 0))
						}
					})
				})
			}
		})
	}
}

// TestCoreVersionWindow runs the matrix of TestVersionWindow, programs 1 to 3 and files of the versions 0 to 4, with the
// files cut and extended, through the decoders of Go and of the core, and finds no difference.
func TestCoreVersionWindow(t *testing.T) {
	body := testBody(100)
	kinds := []struct {
		name string
		file []byte
		hdr  int
		crc  bool
		both func(t *testing.T, b []byte)
	}{
		{"segment", appendSegHeader(nil, segHeader{gen: 1, index: 2, firstSeq: 3, salt: 4}), segHeaderSize, true,
			func(t *testing.T, b []byte) { compareSegHeader(t, b, 1, 2) }},
		{"object", appendObjHeader(nil, 1), objHeaderSize, false, compareObjHeader},
		{"checkpoint", rawCkp(ckpHeader{gen: 1, seq: 1, seg: 1, off: 64}, body), ckpHeaderSize, true, compareCkpHeader},
	}
	for prog := uint32(1); prog <= 3; prog++ {
		t.Run(fmt.Sprintf("program %d", prog), func(t *testing.T) {
			withFormatVersion(t, prog)
			for _, k := range kinds {
				for v := range uint32(5) {
					t.Run(fmt.Sprintf("%s version %d", k.name, v), func(t *testing.T) {
						b := versioned(k.file, 0, v)
						if k.crc {
							b = signed(b, 0)
						}
						k.both(t, b)
						unsigned := slices.Clone(b)
						unsigned[k.hdr-1] ^= 0xff
						for _, c := range [][]byte{unsigned, append(slices.Clone(b), make([]byte, 64)...)} {
							for n := range len(c) + 1 {
								k.both(t, c[:n])
							}
						}
					})
				}
			}

			slot := headSlot{gen: 1, seg: 2, end: 128, seq: 5, crc: 9}
			for v0 := range uint32(5) {
				for v1 := range uint32(5) {
					for _, counters := range [][2]uint64{{6, 7}, {8, 7}} {
						s0, s1 := slot, slot
						s0.counter, s1.counter = counters[0], counters[1]
						h := signed(signed(versioned(versioned(headBytes(s0, s1), 0, v0), headSlotSize, v1), 0), headSlotSize)
						t.Run(fmt.Sprintf("head versions %d and %d, counters %v", v0, v1, counters), func(t *testing.T) {
							compareHead(t, h)
							for _, n := range []int{0, 11, 12, 64, 75, 76, 127, 129} {
								compareHead(t, append(slices.Clone(h), 0)[:n])
							}
						})
					}
				}
			}
		})
	}
}
