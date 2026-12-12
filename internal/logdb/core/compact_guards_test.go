//go:build linux && cgo && whiteroom_core

package core

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"unsafe"
)

// sealCompact makes the check word of a context of a compaction that has been changed, as the core makes it.
func sealCompact(w []uint64) {
	h := uint64(0x6C62272E07BB0142)
	for _, v := range w[:len(w)-1] {
		h = (h ^ v) * 0x100000001B3
	}
	w[len(w)-1] = h
}

// compactDirs reads the directories of a context of a compaction: the set of those that Go has looked at (words 11 to 14),
// the last of them (word 9) and the last that was synced (word 10), -1 for none.
func compactDirs(w []uint64) (set [256]bool, lastDir, lastDone int) {
	for d := range set {
		set[d] = w[11+d/64]>>(d%64)&1 == 1
	}
	return set, int(w[9]) - 1, int(w[10]) - 1
}

// csnap is the context of a compaction at an instruction that waits for its answer (or at the end), and the instruction.
type csnap struct {
	words []uint64
	ins   Instr
}

func compactSnaps(t *testing.T, s *cscn) []csnap {
	t.Helper()
	var snaps []csnap
	c, first := s.begin(t)
	p := &cplayer{scn: s, snap: func(c *CompactWriter, ins Instr) { snaps = append(snaps, csnap{c.words(), ins}) }}
	p.play(t, c, first)
	return snaps
}

func compactInWords(oldGen, first uint64, limit int64, nOther, seg uint64, files, replace uint32) []uint64 {
	return []uint64{oldGen, first, uint64(limit), nOther, seg, uint64(files) | uint64(replace)<<32}
}

func offerWords(kind, dir, rewrite, reserved uint32, n uint64) []uint64 {
	return []uint64{uint64(kind) | uint64(dir)<<32, uint64(rewrite) | uint64(reserved)<<32, n}
}

// outcomeAllowed says which outcomes an instruction of a compaction can be answered with.
func outcomeAllowed(ins Instr, o uint32) bool {
	switch {
	case ins.Kind == InstrWant || ins.Kind.Terminal():
		return false
	case ins.Kind == InstrSwitch || ins.Kind == InstrPublish:
		return o == uint32(OutcomeOK)
	case ins.Kind == InstrPoint:
		return o != uint32(OutcomeFailed) && o <= 2
	}
	return o <= 1
}

// TestGuardsCompact makes bad calls to the entries of a compaction: a NULL pointer, a number out of its range, an offer that
// the want does not take, an outcome that the instruction cannot have, a call after the end. The instruction is zero and
// the context as it was.
func TestGuardsCompact(t *testing.T) {
	insSize := abi(21)
	ptr := func(s []uint64) unsafe.Pointer { return wordsPtr(s) }
	inWords := abi(32) / 8
	cw := make([]uint64, abi(31)/8)
	if len(cw) != 24 || inWords != 6 || abi(33)/8 != 3 {
		t.Fatalf("sizes: context %d words, input %d, offer %d", len(cw), inWords, abi(33)/8)
	}

	// begin
	good := compactInWords(3, 500, 1<<20, 2, 0, 1, 0)
	for _, c := range []struct {
		name string
		w    []uint64
		in   []uint64
		ins  []uint64
	}{
		{"NULL context", nil, good, sentinel(insSize)},
		{"NULL input", cw, nil, sentinel(insSize)},
		{"NULL instruction", cw, good, nil},
		{"files 2", cw, compactInWords(3, 500, 1<<20, 2, 0, 2, 0), sentinel(insSize)},
		{"replace 2", cw, compactInWords(3, 500, 1<<20, 0, 4, 0, 2), sentinel(insSize)},
		{"a flag in the high word", cw, append(slices.Clone(good[:5]), 1<<40), sentinel(insSize)},
		{"generation 0", cw, compactInWords(0, 500, 1<<20, 2, 0, 1, 0), sentinel(insSize)},
		{"generation 2^62", cw, compactInWords(1<<62, 500, 1<<20, 2, 0, 1, 0), sentinel(insSize)},
		{"generation 2^64-1", cw, compactInWords(^uint64(0), 500, 1<<20, 2, 0, 1, 0), sentinel(insSize)},
		{"more than 2^60 other segments", cw, compactInWords(3, 500, 1<<20, 1<<60+1, 0, 1, 0), sentinel(insSize)},
		{"a replacement with other segments", cw, compactInWords(3, 500, 1<<20, 1, 4, 0, 1), sentinel(insSize)},
		{"a replacement with files", cw, compactInWords(3, 500, 1<<20, 0, 4, 1, 1), sentinel(insSize)},
		{"a replacement of segment 0", cw, compactInWords(3, 500, 1<<20, 0, 0, 0, 1), sentinel(insSize)},
		{"a replacement of segment 2^62+1", cw, compactInWords(3, 500, 1<<20, 0, 1<<62+1, 0, 1), sentinel(insSize)},
		{"a segment without a replacement", cw, compactInWords(3, 500, 1<<20, 0, 1, 0, 0), sentinel(insSize)},
	} {
		w := c.w
		if w != nil {
			w = slices.Clone(w)
			refill(w)
		}
		if st := compactBeginRaw(ptr(w), ptr(c.in), ptr(c.ins)); st != statusBadCall {
			t.Errorf("begin, %s: %d", c.name, st)
		}
		if c.ins != nil && !zeroPrefix(c.ins, insSize) {
			t.Errorf("begin, %s: the instruction is not zero", c.name)
		}
		if w != nil && !slices.Equal(w, make([]uint64, len(w))) {
			t.Errorf("begin, %s: the context is not zero", c.name)
		}
	}
	for _, in := range [][]uint64{
		compactInWords(1<<62-1, 0, 0, 1<<60, 0, 1, 0),
		compactInWords(1, ^uint64(0), 1<<62, 0, 0, 0, 0),
		compactInWords(2, 1, 0, 0, 1<<62, 0, 1),
		compactInWords(2, 1, 1<<63-1, 0, 1, 0, 1),
		compactInWords(2, 1, -1, 1, 0, 1, 0),
		compactInWords(2, 1, -1<<63, 1, 0, 0, 0),
	} {
		w, ins := slices.Clone(cw), sentinel(insSize)
		refill(w)
		if st := compactBeginRaw(ptr(w), ptr(in), ptr(ins)); st != statusOK || zeroPrefix(ins, insSize) {
			t.Errorf("begin %v: %d", in, st)
		}
	}

	// next and offer, at every instruction of some shapes, and the end
	var snaps []csnap
	for _, s := range catalog() {
		if s.name == "everything" || s.name == "a replacement" || s.name == "others, files, frames, old segments" ||
			s.name == "rollovers" {
			snaps = append(snaps, compactSnaps(t, s)...)
		}
	}
	call := func(name string, ctx []uint64, wantRefused bool, f func(ctx, ins unsafe.Pointer) int) bool {
		t.Helper()
		before := slices.Clone(ctx)
		ins := sentinel(insSize)
		st := f(ptr(ctx), ptr(ins))
		switch {
		case st == statusOK && !wantRefused:
			// a want that is answered with a file that stays, in the directory of the last, is the one case of no change
			if zeroPrefix(ins, insSize) {
				t.Errorf("%s: accepted, with a zero instruction", name)
			}
			return true
		case st == statusBadCall && wantRefused:
			if !zeroPrefix(ins, insSize) || !slices.Equal(ctx, before) {
				t.Errorf("%s: refused, with an instruction or a changed context", name)
			}
		default:
			t.Errorf("%s: status %d, refused %v", name, st, wantRefused)
		}
		return false
	}
	next := func(name string, ctx []uint64, o uint32, wantRefused bool) bool {
		t.Helper()
		return call(name+", next", ctx, wantRefused, func(c, ins unsafe.Pointer) int { return compactNextRaw(c, o, ins) })
	}
	offer := func(name string, ctx, x []uint64, wantRefused bool) bool {
		t.Helper()
		return call(name+", offer", ctx, wantRefused, func(c, ins unsafe.Pointer) int { return compactOfferRaw(c, ptr(x), ins) })
	}
	if st := compactNextRaw(nil, 0, ptr(sentinel(insSize))); st != statusBadCall {
		t.Errorf("next, NULL context: %d", st)
	}
	if st := compactNextRaw(ptr(slices.Clone(snaps[1].words)), 0, nil); st != statusBadCall {
		t.Errorf("next, NULL instruction: %d", st)
	}
	if st := compactOfferRaw(nil, ptr(offerWords(4, 0, 0, 0, 0)), ptr(sentinel(insSize))); st != statusBadCall {
		t.Errorf("offer, NULL context: %d", st)
	}
	if st := compactOfferRaw(ptr(slices.Clone(snaps[1].words)), nil, ptr(sentinel(insSize))); st != statusBadCall {
		t.Errorf("offer, NULL offer: %d", st)
	}
	if st := compactOfferRaw(ptr(slices.Clone(snaps[1].words)), ptr(offerWords(4, 0, 0, 0, 0)), nil); st != statusBadCall {
		t.Errorf("offer, NULL instruction: %d", st)
	}
	wants, ends := 0, 0
	for _, sn := range snaps {
		want := sn.ins.Kind == InstrWant
		ended := sn.ins.Kind.Terminal()
		if want {
			wants++
		}
		if ended {
			ends++
		}
		for o := range uint32(5) {
			next(fmt.Sprintf("%+v, outcome %d", sn.ins, o), slices.Clone(sn.words), o, !outcomeAllowed(sn.ins, o))
		}
		next(fmt.Sprintf("%+v, outcome 2^32-1", sn.ins), slices.Clone(sn.words), ^uint32(0), true)
		// an offer is refused at every instruction that is not a want
		if !want {
			for _, x := range [][]uint64{offerWords(3, 0, 0, 0, 100), offerWords(4, 0, 0, 0, 0), offerWords(7, 0, 0, 0, 0), offerWords(1, 0, 0, 0, 0)} {
				offer(fmt.Sprintf("%+v", sn.ins), slices.Clone(sn.words), x, true)
			}
		}
		// each word changed and not sealed; and then sealed, in the ways that the core must refuse
		for i := range sn.words {
			forged := slices.Clone(sn.words)
			forged[i] ^= 1
			next(fmt.Sprintf("%+v, word %d changed, not sealed", sn.ins, i), forged, 0, true)
			offer(fmt.Sprintf("%+v, word %d changed, not sealed", sn.ins, i), slices.Clone(forged), offerWords(4, 0, 0, 0, 0), true)
		}
		for _, e := range []struct {
			name string
			edit func(w []uint64)
		}{
			{"the phase one past the last", func(w []uint64) { w[0] = 42 }},
			{"a huge phase", func(w []uint64) { w[0] = ^uint64(0) }},
			{"a flag one past the last", func(w []uint64) { w[1] |= 1 << 13 }},
			{"a huge flag word", func(w []uint64) { w[1] = ^uint64(0) }},
			{"a last directory of 257", func(w []uint64) { w[9] = 257 }},
			{"the last directory done 257", func(w []uint64) { w[10] = 257 }},
			{"the last directory done past the last directory", func(w []uint64) { w[10] = w[9] + 2 }},
			{"the last directory done that is not in the set", func(w []uint64) {
				set, _, _ := compactDirs(w)
				for d := range set {
					if !set[d] {
						w[10] = uint64(d) + 1
						return
					}
				}
			}},
			{"a directory above the last in the set", func(w []uint64) {
				set, last, _ := compactDirs(w)
				if last < 255 {
					w[11+(last+1)/64] |= 1 << ((last + 1) % 64)
				} else if set[255] {
					w[14] &^= 1 << 63
				}
			}},
			{"the last directory not in the set", func(w []uint64) {
				_, last, _ := compactDirs(w)
				if last >= 0 {
					w[11+last/64] &^= 1 << (last % 64)
				} else {
					w[11] |= 1
				}
			}},
			{"the current directory 256", func(w []uint64) { w[15] = 256 }},
			{"a work role one past the last", func(w []uint64) { w[16] = uint64(roleCount) }},
			{"a segment end over 2^60", func(w []uint64) { w[18] = 1<<60 + 1 }},
			{"a huge segment end", func(w []uint64) { w[18] = ^uint64(0) }},
			{"a frame over 2^32", func(w []uint64) { w[19] = 1<<32 + 1 }},
			{"a huge frame", func(w []uint64) { w[19] = ^uint64(0) }},
			{"the old generation 0", func(w []uint64) { w[2] = 0 }},
			{"too many segments", func(w []uint64) { w[17] = ^uint64(0) }},
			{"too many old segments done", func(w []uint64) { w[21] = ^uint64(0) }},
		} {
			forged := slices.Clone(sn.words)
			e.edit(forged)
			sealCompact(forged)
			if slices.Equal(forged, sn.words) {
				continue
			}
			next(fmt.Sprintf("%+v, %s, sealed", sn.ins, e.name), slices.Clone(forged), 0, true)
			offer(fmt.Sprintf("%+v, %s, sealed", sn.ins, e.name), forged, offerWords(4, 0, 0, 0, 0), true)
		}
	}
	if wants == 0 || ends == 0 {
		t.Fatalf("the snapshots: %d wants, %d ends", wants, ends)
	}
	// the directory under sync is the next one that Go looked at: any other byte is refused
	syncs := 0
	for _, sn := range snaps {
		if sn.ins.Kind != InstrSyncDir || sn.ins.Role != RoleObjDir {
			continue
		}
		syncs++
		for _, d := range []uint64{0, 1, 7, 8, 9, 10, 255} {
			if d == sn.words[15] {
				continue
			}
			forged := slices.Clone(sn.words)
			forged[15] = d
			sealCompact(forged)
			next(fmt.Sprintf("%+v, the directory %d under sync, sealed", sn.ins, d), forged, 0, true)
		}
	}
	if syncs == 0 {
		t.Fatal("no directory is under sync in the snapshots")
	}
	next("no context", make([]uint64, 24), 0, true)
	offer("no context", make([]uint64, 24), offerWords(4, 0, 0, 0, 0), true)

	// the offers that each want takes, and the ones that it does not
	canon := map[uint64][]struct {
		name string
		x    []uint64
		ok   bool
	}{
		WantObject: {
			{"an object", offerWords(uint32(OfferObject), 0xff, 1, 0, 0), true},
			{"an object that stays", offerWords(uint32(OfferObject), 0xff, 0, 0, 0), true},
			{"the end of the objects", offerWords(uint32(OfferObjectsEnd), 0, 0, 0, 0), true},
			{"an abort", offerWords(uint32(OfferAbort), 0, 0, 0, 0), true},
			{"a directory", offerWords(uint32(OfferDir), 0, 0, 0, 0), false},
			{"a frame", offerWords(uint32(OfferFrame), 0, 0, 0, 10), false},
			{"the end of the base", offerWords(uint32(OfferBaseDone), 0, 0, 0, 0), false},
			{"the end frame", offerWords(uint32(OfferEndFrame), 0, 0, 0, 10), false},
			{"the old segments", offerWords(uint32(OfferOld), 0, 0, 0, 1), false},
			{"an object with a length", offerWords(uint32(OfferObject), 0xff, 1, 0, 1), false},
			{"an object with a reserved word", offerWords(uint32(OfferObject), 0xff, 1, 1, 0), false},
			{"an object with a rewrite of 2", offerWords(uint32(OfferObject), 0xff, 2, 0, 0), false},
			{"an object with a directory of 256", offerWords(uint32(OfferObject), 256, 1, 0, 0), false},
			{"the end with a directory", offerWords(uint32(OfferObjectsEnd), 1, 0, 0, 0), false},
			{"the end with a rewrite", offerWords(uint32(OfferObjectsEnd), 0, 1, 0, 0), false},
			{"the end with a length", offerWords(uint32(OfferObjectsEnd), 0, 0, 0, 1), false},
			{"an abort with a length", offerWords(uint32(OfferAbort), 0, 0, 0, 1), false},
			{"a kind of 8", offerWords(8, 0, 0, 0, 0), false},
			{"a kind of 2^32-1", offerWords(^uint32(0), 0, 0, 0, 0), false},
		},
		WantDir: {
			{"a directory with a rewrite", offerWords(uint32(OfferDir), 0x07, 1, 0, 0), false},
			{"a directory with a length", offerWords(uint32(OfferDir), 0x07, 0, 0, 1), false},
			{"an abort", offerWords(uint32(OfferAbort), 0, 0, 0, 0), false},
			{"an object", offerWords(uint32(OfferObject), 0x07, 1, 0, 0), false},
			{"the end of the objects", offerWords(uint32(OfferObjectsEnd), 0, 0, 0, 0), false},
		},
		WantFrame: {
			{"a frame", offerWords(uint32(OfferFrame), 0, 0, 0, 100), true},
			{"a frame of 1 byte", offerWords(uint32(OfferFrame), 0, 0, 0, 1), true},
			{"a frame of 2^32 bytes", offerWords(uint32(OfferFrame), 0, 0, 0, 1<<32), true},
			{"the end of the base", offerWords(uint32(OfferBaseDone), 0, 0, 0, 0), true},
			{"an abort", offerWords(uint32(OfferAbort), 0, 0, 0, 0), true},
			{"a frame of 0 bytes", offerWords(uint32(OfferFrame), 0, 0, 0, 0), false},
			{"a frame of 2^32+1 bytes", offerWords(uint32(OfferFrame), 0, 0, 0, 1<<32+1), false},
			{"a frame of 2^60+1 bytes", offerWords(uint32(OfferFrame), 0, 0, 0, 1<<60+1), false},
			{"a frame of 2^64-1 bytes", offerWords(uint32(OfferFrame), 0, 0, 0, ^uint64(0)), false},
			{"a frame with a directory", offerWords(uint32(OfferFrame), 1, 0, 0, 100), false},
			{"a frame with a rewrite", offerWords(uint32(OfferFrame), 0, 1, 0, 100), false},
			{"the end frame", offerWords(uint32(OfferEndFrame), 0, 0, 0, 100), false},
			{"an object", offerWords(uint32(OfferObject), 0, 1, 0, 0), false},
			{"the old segments", offerWords(uint32(OfferOld), 0, 0, 0, 0), false},
		},
		WantEnd: {
			{"the end frame", offerWords(uint32(OfferEndFrame), 0, 0, 0, 100), true},
			{"the end frame of 2^32 bytes", offerWords(uint32(OfferEndFrame), 0, 0, 0, 1<<32), true},
			{"an end frame of 0 bytes", offerWords(uint32(OfferEndFrame), 0, 0, 0, 0), false},
			{"an end frame of 2^32+1 bytes", offerWords(uint32(OfferEndFrame), 0, 0, 0, 1<<32+1), false},
			{"an abort", offerWords(uint32(OfferAbort), 0, 0, 0, 0), false},
			{"a frame", offerWords(uint32(OfferFrame), 0, 0, 0, 100), false},
			{"the end of the base", offerWords(uint32(OfferBaseDone), 0, 0, 0, 0), false},
		},
		WantOld: {
			{"no old segment", offerWords(uint32(OfferOld), 0, 0, 0, 0), true},
			{"old segments", offerWords(uint32(OfferOld), 0, 0, 0, 7), true},
			{"2^60 old segments", offerWords(uint32(OfferOld), 0, 0, 0, 1<<60), true},
			{"an abort", offerWords(uint32(OfferAbort), 0, 0, 0, 0), true},
			{"2^60+1 old segments", offerWords(uint32(OfferOld), 0, 0, 0, 1<<60+1), false},
			{"2^64-1 old segments", offerWords(uint32(OfferOld), 0, 0, 0, ^uint64(0)), false},
			{"old segments with a directory", offerWords(uint32(OfferOld), 3, 0, 0, 1), false},
			{"an end frame", offerWords(uint32(OfferEndFrame), 0, 0, 0, 100), false},
		},
	}
	dirsWants := 0
	for _, sn := range snaps {
		if sn.ins.Kind != InstrWant {
			continue
		}
		for _, c := range canon[sn.ins.Index] {
			offer(fmt.Sprintf("want %d, %s", sn.ins.Index, c.name), slices.Clone(sn.words), c.x, !c.ok)
		}
		if sn.ins.Index == WantDir {
			// only the next directory that Go looked at after the last synced one is taken: not one that it did not look
			// at, not one that is synced, not one that is later than the next
			set, _, done := compactDirs(sn.words)
			var seen []int
			for d := range set {
				if set[d] {
					seen = append(seen, d)
				}
			}
			nextDir, notSeen := -1, -1
			for _, d := range seen {
				if d > done && nextDir < 0 {
					nextDir = d
				}
			}
			for d := range set {
				if !set[d] && notSeen < 0 {
					notSeen = d
				}
			}
			dirOffer := func(d int) []uint64 { return offerWords(uint32(OfferDir), uint32(d), 0, 0, 0) }
			if nextDir < 0 || notSeen < 0 {
				t.Fatalf("a want of a directory with no next one: %v, done %d", seen, done)
			}
			offer(fmt.Sprintf("want %d, the next directory %d", sn.ins.Index, nextDir), slices.Clone(sn.words), dirOffer(nextDir), false)
			offer(fmt.Sprintf("want %d, a directory %d that was not looked at", sn.ins.Index, notSeen), slices.Clone(sn.words), dirOffer(notSeen), true)
			if done >= 0 {
				offer(fmt.Sprintf("want %d, the directory %d that is synced", sn.ins.Index, done), slices.Clone(sn.words), dirOffer(done), true)
			}
			if last := seen[len(seen)-1]; last != nextDir {
				offer(fmt.Sprintf("want %d, the directory %d after the next", sn.ins.Index, last), slices.Clone(sn.words), dirOffer(last), true)
			}
			dirsWants++
		}
		// a call of next at a want: always refused (above)
	}
	if dirsWants < 3 {
		t.Fatalf("%d wants of a directory in the snapshots", dirsWants)
	}
	// An object in a directory under the last one is refused: the second want of an object, in a shape with files.
	for _, s := range catalog() {
		if s.name != "everything" {
			continue
		}
		var objs []csnap
		for _, sn := range compactSnaps(t, s) {
			if sn.ins.Kind == InstrWant && sn.ins.Index == WantObject {
				objs = append(objs, sn)
			}
		}
		if len(objs) < 3 {
			t.Fatalf("%d wants of an object", len(objs))
		}
		offer("an object under the last directory", slices.Clone(objs[1].words), offerWords(uint32(OfferObject), 0x06, 1, 0, 0), true)
		offer("an object in the last directory", slices.Clone(objs[1].words), offerWords(uint32(OfferObject), 0x07, 1, 0, 0), false)
		offer("an object in a later directory", slices.Clone(objs[1].words), offerWords(uint32(OfferObject), 0x08, 0, 0, 0), false)
	}

	// Words of every shape, changed at random and sealed: refused, or gone on with, and never outside its bounds (a check
	// of the core that fails aborts the process).
	values := []uint64{0, 1, 2, 7, 8, 63, 64, 65, 255, 256, 257, 1 << 20, 1 << 32, 1<<32 + 1, 1<<60 - 1, 1 << 60, 1<<60 + 1, 1 << 62,
		1<<62 + 1, 1<<63 - 1, 1 << 63, ^uint64(0) - 1, ^uint64(0)}
	rng := rand.New(rand.NewPCG(7, 8))
	refused, accepted := 0, 0
	for _, sn := range snaps {
		for range 300 {
			words := slices.Clone(sn.words)
			for range 1 + rng.IntN(3) {
				i := rng.IntN(len(words) - 1)
				words[i] = values[rng.IntN(len(values))]
				if rng.IntN(4) == 0 {
					words[i] = sn.words[i] + uint64(rng.IntN(5)) - 2
				}
			}
			sealCompact(words)
			for _, f := range []func(ctx, ins unsafe.Pointer) int{
				func(c, ins unsafe.Pointer) int { return compactNextRaw(c, uint32(rng.IntN(3)), ins) },
				func(c, ins unsafe.Pointer) int {
					return compactOfferRaw(c, ptr(offerWords(uint32(rng.IntN(8)), uint32(rng.IntN(300)), uint32(rng.IntN(2)), 0,
						values[rng.IntN(len(values))])), ins)
				},
			} {
				ctx := slices.Clone(words)
				ins := sentinel(insSize)
				switch st := f(ptr(ctx), ptr(ins)); st {
				case statusOK:
					accepted++
					if zeroPrefix(ins, insSize) {
						t.Errorf("forged words %v: accepted, with a zero instruction", words)
					}
				case statusBadCall:
					refused++
					if !zeroPrefix(ins, insSize) || !slices.Equal(ctx, words) {
						t.Errorf("forged words %v: refused, with an instruction or a changed context", words)
					}
				default:
					t.Errorf("forged words %v: status %d", words, st)
				}
			}
		}
	}
	t.Logf("%d forged contexts refused, %d went on", refused, accepted)
	if refused == 0 || accepted == 0 {
		t.Error("the forged contexts do not reach both")
	}
}

// TestGuardsAdoptCompacted makes bad calls to the adopt of the segment that a compaction left.
func TestGuardsAdoptCompacted(t *testing.T) {
	cp := &wp
	// a compaction that has switched, and its segment
	var s *cscn
	for _, x := range catalog() {
		if x.name == "everything" {
			s = x
		}
	}
	adoptOpen := stdOpen
	adoptOpen.Gen = s.in.OldGen
	idle := openOK(t, adoptOpen).words()
	c, first := s.begin(t)
	p := &cplayer{scn: s}
	evs := p.play(t, c, first)
	last, endOff, _ := segLeft(evs)
	if endOff <= 64 {
		t.Fatalf("the segment that is left has no record: %d", endOff)
	}
	done := c.words()
	good := []uint64{last.gen, last.idx, last.first, uint64(endOff), 1 | 1<<32}
	snaps := compactSnaps(t, s)
	running := openOK(t, adoptOpen)
	running.BeginCommit(commitIn(2, bigLimit), []DirEntry{{0x0a, 0}, {0x0b, 1}})
	commitWords := running.words()

	call := func(name string, w []uint64, p *Params, k, in []uint64, wantRefused bool) {
		t.Helper()
		beforeW, beforeK := slices.Clone(w), slices.Clone(k)
		st := writeAdoptCompactedRaw(wordsPtr(w), p, wordsPtr(k), wordsPtr(in))
		if wantRefused {
			if st != statusBadCall || !slices.Equal(w, beforeW) || !slices.Equal(k, beforeK) {
				t.Errorf("adopt, %s: status %d, or a context changed", name, st)
			}
			return
		}
		if st != statusOK || slices.Equal(w, beforeW) || !slices.Equal(k, beforeK) {
			t.Errorf("adopt, %s: status %d, or the contexts are not as they should be", name, st)
		}
	}
	call("the segment as it is", slices.Clone(idle), cp, slices.Clone(done), slices.Clone(good), false)
	call("NULL writer", nil, cp, slices.Clone(done), slices.Clone(good), true)
	call("NULL params", slices.Clone(idle), nil, slices.Clone(done), slices.Clone(good), true)
	call("NULL compaction", slices.Clone(idle), cp, nil, slices.Clone(good), true)
	call("NULL input", slices.Clone(idle), cp, slices.Clone(done), nil, true)
	call("invalid params", slices.Clone(idle), &Params{Current: 0, MaxBody: 100}, slices.Clone(done), slices.Clone(good), true)
	call("other params", slices.Clone(idle), &Params{Current: 2, MaxBody: 1 << 20}, slices.Clone(done), slices.Clone(good), true)
	call("a version that is not the params'", slices.Clone(idle), cp, slices.Clone(done), []uint64{last.gen, last.idx, last.first, uint64(endOff), 2 | 1<<32}, true)
	call("version 0", slices.Clone(idle), cp, slices.Clone(done), []uint64{last.gen, last.idx, last.first, uint64(endOff), 1 << 32}, true)
	call("an operation that runs", slices.Clone(commitWords), cp, slices.Clone(done), slices.Clone(good), true)
	opening, _ := OpenWriter(wp, adoptOpen)
	call("Open that runs", opening.words(), cp, slices.Clone(done), slices.Clone(good), true)
	call("the writer's context for the compaction's", slices.Clone(idle), cp, slices.Clone(idle[:24:24]), slices.Clone(good), true)
	call("the compaction's context for the writer's", make([]uint64, 64), cp, slices.Clone(done), slices.Clone(good), true)
	for _, e := range []struct {
		name string
		in   []uint64
	}{
		{"another generation", []uint64{last.gen + 1, last.idx, last.first, uint64(endOff), 1 | 1<<32}},
		{"another segment", []uint64{last.gen, last.idx + 1, last.first, uint64(endOff), 1 | 1<<32}},
		{"another first sequence number", []uint64{last.gen, last.idx, last.first + 1, uint64(endOff), 1 | 1<<32}},
		{"another end", []uint64{last.gen, last.idx, last.first, uint64(endOff) + 1, 1 | 1<<32}},
		{"an end at the header", []uint64{last.gen, last.idx, last.first, 64, 1}},
		{"records and no end past the header", []uint64{last.gen, last.idx, last.first, uint64(endOff), 1}},
		{"no records and an end past the header", []uint64{last.gen, last.idx, last.first, uint64(endOff), 1 | 2<<32}},
		{"an end over 2^60", []uint64{last.gen, last.idx, last.first, 1<<60 + 1, 1 | 1<<32}},
		{"an end of 2^64-1", []uint64{last.gen, last.idx, last.first, ^uint64(0), 1 | 1<<32}},
		{"generation 0", []uint64{0, last.idx, last.first, uint64(endOff), 1 | 1<<32}},
		{"index 0", []uint64{last.gen, 0, last.first, uint64(endOff), 1 | 1<<32}},
	} {
		call(e.name, slices.Clone(idle), cp, slices.Clone(done), e.in, true)
	}
	// a writer that is past the compaction: in the generation that it made, or in a later one
	for _, g := range []uint64{s.in.OldGen + 1, s.in.OldGen + 2, 9} {
		in := stdOpen
		in.Gen = g
		call(fmt.Sprintf("a writer in the generation %d", g), openOK(t, in).words(), cp, slices.Clone(done), slices.Clone(good), true)
	}
	// every context of the compaction before its end, before the switch, and each word changed
	for _, sn := range snaps {
		call(fmt.Sprintf("the context at %+v", sn.ins), slices.Clone(idle), cp, slices.Clone(sn.words), slices.Clone(good),
			!sn.ins.Kind.Terminal())
	}
	for i := range done {
		forged := slices.Clone(done)
		forged[i] ^= 1
		call(fmt.Sprintf("word %d changed, not sealed", i), slices.Clone(idle), cp, forged, slices.Clone(good), true)
	}
	for _, e := range []struct {
		name string
		edit func(w []uint64)
	}{
		{"not switched", func(w []uint64) { w[1] &^= 512 }},
		{"the header not durable", func(w []uint64) { w[1] &^= 32 }},
		{"the name not durable", func(w []uint64) { w[1] &^= 64 }},
		{"a phase out of range", func(w []uint64) { w[0] = 42 }},
		{"an end over 2^60", func(w []uint64) { w[18] = 1<<60 + 1 }},
		{"the segment 0", func(w []uint64) { w[17] = 0 }},
		{"too many segments", func(w []uint64) { w[17] = 1 << 62 }},
	} {
		forged := slices.Clone(done)
		e.edit(forged)
		sealCompact(forged)
		call(e.name+", sealed", slices.Clone(idle), cp, forged, slices.Clone(good), true)
	}
	// the writer's own context, changed and sealed
	for _, e := range []struct {
		name string
		edit func(w []uint64)
	}{
		{"the phase one past the last", func(w []uint64) { w[0] = phXHeadSync + 1 }},
		{"a flag one past the last", func(w []uint64) { w[1] |= 1 << 11 }},
		{"a reserved word", func(w []uint64) { w[40] = 1 }},
	} {
		forged := slices.Clone(idle)
		e.edit(forged)
		sealWriter(forged, wp)
		call("the writer's "+e.name, forged, cp, slices.Clone(done), slices.Clone(good), true)
	}

	// The stop of the writer stays, and the flags that the compaction proved are the writer's.
	w := openOK(t, adoptOpen)
	cur := seg{adoptOpen.Gen, 5, 100}
	f := w.BeginCommit(commitIn(0, bigLimit), nil)
	play(t, w, f, []step{{point(PointObjects), OutcomeOK}, {cur.frame(4096, frameSize), OutcomeOK}, {point(PointWritten), OutcomeOK},
		{cur.cur(InstrSync), OutcomeFailed}, {end(InstrStop), 0}}, false)
	w.AdoptCompacted(c, AdoptIn{Gen: last.gen, Index: last.idx, FirstSeq: last.first, EndOff: uint64(endOff), Version: 1, HasRecords: true})
	if got := w.BeginCommit(commitIn(0, bigLimit), nil); got != end(InstrStop) {
		t.Errorf("a commit after an adopt of a context that has stopped: %+v", got)
	}

	// The replacement of the empty segment is taken by the writer that is in that segment, while it is of an older
	// version: not once it is the program's, not in another segment, not with records.
	var rs *cscn
	for _, x := range catalog() {
		if x.in.Replace {
			rs = x
		}
	}
	rc, rfirst := rs.begin(t)
	revs := (&cplayer{scn: rs}).play(t, rc, rfirst)
	rlast, rend, ok := segLeft(revs)
	if !ok || rend != 64 {
		t.Fatalf("the replacement left %+v, %d, %v", rlast, rend, ok)
	}
	rdone := rc.words()
	p2 := &Params{Current: 2, MaxBody: 1 << 20}
	rgood := []uint64{rlast.gen, rlast.idx, rlast.first, 64, 2}
	at := func(in OpenIn) []uint64 {
		t.Helper()
		w, first := OpenWriter(*p2, in)
		play(t, w, first, openSteps(in), false)
		return w.words()
	}
	rin := OpenIn{Gen: rlast.gen, Index: rlast.idx, FirstSeq: rlast.first, EndOff: 64, Cut: -1, Version: 1}
	call("the replacement of the writer's segment", at(rin), p2, slices.Clone(rdone), slices.Clone(rgood), false)
	for _, e := range []struct {
		name string
		edit func(in *OpenIn)
	}{
		{"a segment of the program's version", func(in *OpenIn) { in.Version = 2 }},
		{"another segment", func(in *OpenIn) { in.Index++ }},
		{"another generation", func(in *OpenIn) { in.Gen++ }},
		{"an earlier generation", func(in *OpenIn) { in.Gen-- }},
		{"a segment with records", func(in *OpenIn) { in.EndOff, in.HasRecords = 4096, true }},
	} {
		in := rin
		e.edit(&in)
		call("the replacement, "+e.name, at(in), p2, slices.Clone(rdone), slices.Clone(rgood), true)
	}
	// once taken, the writer is in the segment, of the program's version, and the same replacement is not taken again
	w2, first2 := OpenWriter(*p2, rin)
	play(t, w2, first2, openSteps(rin), false)
	w2.AdoptCompacted(rc, AdoptIn{Gen: rlast.gen, Index: rlast.idx, FirstSeq: rlast.first, EndOff: 64, Version: 2})
	call("the replacement again", w2.words(), p2, slices.Clone(rdone), slices.Clone(rgood), true)
}
