//go:build linux && cgo && whiteroom_core

package core

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"unsafe"
)

type stats struct {
	commits, rollovers, replaces, undos, closes, adopts, compactAdopts, opens, openFails, objects int
	ends                                                                                          [instrKindCount]int // of the commits
}

func (s *stats) String() string { return fmt.Sprintf("%+v", *s) }

// drive plays an operation to its end: Go answers each instruction, with an error with the probability pf.
func (c *checker) drive(w *Writer, first Instr, r *rand.Rand, pf float64) Instr {
	c.t.Helper()
	got := first
	c.emitted(got)
	steps := 0
	for !terminal(got.Kind) {
		steps++
		if steps > 10000 {
			c.errorf("an operation of 10000 instructions")
		}
		out := OutcomeOK
		if r.Float64() < pf && got.Kind != InstrSwitch && got.Kind != InstrPublish {
			out = failFor(got)
		}
		c.answered(got, out)
		prev := got
		got = w.Next(out)
		if prev.Kind == InstrPoint && prev.Point == PointObjects && out == OutcomeOK {
			c.expectAfterObjects(got)
		}
		c.emitted(got)
	}
	return got
}

// randomOpen makes the segment that Open leaves: of the version current, or of the other of the versions 1 and 2, which
// is the previous one or a newer one.
func randomOpen(r *rand.Rand, current uint32) OpenIn {
	in := OpenIn{
		Gen: uint64(1 + r.IntN(5)), Index: uint64(1 + r.IntN(5)), FirstSeq: uint64(1 + r.IntN(1000)),
		EndOff: uint64(65 + r.IntN(9000)), Cut: -1, Version: current, HasRecords: r.IntN(5) > 0,
	}
	if r.IntN(4) == 0 {
		in.Version = 3 - current
	}
	if !in.HasRecords {
		in.EndOff = 64
	}
	if r.IntN(4) == 0 {
		in.Cut = int64(in.EndOff)
	}
	if r.IntN(4) == 0 {
		in.Torn = uint64(1 + r.IntN(6))
	}
	return in
}

// randomCommit makes the inputs of a commit: objects in a few directories of a small pool, so that the directories that
// are known come back.
func randomCommit(r *rand.Rand, end int64) (CommitIn, []DirEntry) {
	n := uint64(0)
	if r.IntN(3) > 0 {
		n = uint64(r.IntN(7))
	}
	var dirs []DirEntry
	if n > 0 {
		idxs := []uint64{0}
		for range r.IntN(min(int(n), 4)) {
			idxs = append(idxs, uint64(1+r.IntN(int(n))))
		}
		idxs = slices.Compact(slices.Sorted(slices.Values(idxs)))
		idxs = slices.DeleteFunc(idxs, func(v uint64) bool { return v >= n })
		bytes := r.Perm(8)
		for i, ix := range idxs {
			dirs = append(dirs, DirEntry{Dir: uint8(bytes[i]), First: ix})
		}
	}
	cin := CommitIn{N: n, FrameLen: uint64(24 + 8*r.IntN(600)), Seq: uint64(1 + r.IntN(100000)), Limit: 1 << 40, Stopped: r.IntN(100) == 0}
	switch r.IntN(4) {
	case 0:
		cin.Limit = end + int64(cin.FrameLen) + int64(r.IntN(3)) - 1
	case 1:
		cin.Limit = int64(r.IntN(1 << 13))
	}
	return cin, dirs
}

// TestWriteRandom drives writers through opens, commits of random shapes, adopts and closes, with random failures, and
// checks the rules of the proof at every step of every operation, across operations.
func TestWriteRandom(t *testing.T) {
	rounds := 3000
	if testing.Short() {
		rounds = 300
	}
	var st stats
	for round := range rounds {
		r := rand.New(rand.NewPCG(uint64(round), 77))
		p := Params{Current: uint32(1 + r.IntN(2)), MaxBody: wp.MaxBody}
		c := newChecker(t, fmt.Sprintf("round %d", round), p.Current)
		in := randomOpen(r, p.Current)
		pf := []float64{0, 0.02, 0.05, 0.12}[r.IntN(4)]
		w, first := OpenWriter(p, in)
		c.cur, c.end, c.recs, c.ver = seg{in.Gen, in.Index, in.FirstSeq}, int64(in.EndOff), in.HasRecords, in.Version
		c.begin("open", CommitIn{}, nil)
		st.opens++
		if c.drive(w, first, r, pf).Kind == InstrFail {
			st.openFails++
		}
		if _, ok := w.tryNext(OutcomeOK); ok {
			c.errorf("a call after the end of Open was accepted")
		}
		for range 40 {
			if c.dead {
				break
			}
			switch k := r.IntN(100); {
			case k < 82:
				st.commits++
				cin, dirs := randomCommit(r, c.end)
				c.begin("commit", cin, dirs)
				first := w.BeginCommit(cin, dirs)
				if c.stopped {
					c.emitted(first)
					if first != end(InstrStop) {
						c.errorf("a commit after a stop: %+v", first)
					}
					st.ends[InstrStop]++
					c.op = ""
					continue
				}
				last := c.drive(w, first, r, pf)
				st.objects += int(cin.N)
				st.ends[last.Kind]++
				if c.undo != 0 {
					st.undos++
				}
				if c.workRole == RoleNewSeg {
					st.rollovers++
				}
				if c.workRole == RoleSegTemp {
					st.replaces++
				}
				if _, ok := w.tryNext(OutcomeOK); ok {
					c.errorf("a call after the end of a commit was accepted")
				}
			case k < 86:
				st.compactAdopts++
				sc := randomScn(r)
				cc, cfirst := BeginCompact(sc.in)
				pl := &cplayer{scn: sc, fail: func(int, Instr) bool { return r.Float64() < pf }}
				evs := pl.play(t, cc, cfirst)
				last, endOff, switched := segLeft(evs)
				if sc.in.Replace {
					switched = switched && evs[len(evs)-1].ins.Kind == InstrDone
				}
				a := AdoptIn{Gen: last.gen, Index: last.idx, FirstSeq: last.first, EndOff: uint64(endOff), Version: p.Current, HasRecords: endOff > 64}
				if !switched || a.Version != p.Current {
					if w.tryAdoptCompacted(cc, a) {
						c.errorf("a compaction that has not switched was adopted")
					}
					continue
				}
				w.AdoptCompacted(cc, a)
				c.cur, c.end, c.recs, c.ver, c.hdr, c.name = last, endOff, a.HasRecords, a.Version, true, true
			case k < 90:
				st.adopts++
				a := AdoptIn{Gen: c.cur.gen + 1, Index: uint64(1 + r.IntN(4)), FirstSeq: uint64(1 + r.IntN(100000)), Version: p.Current, EndOff: 64}
				if r.IntN(2) == 0 {
					a.EndOff, a.HasRecords = uint64(65+r.IntN(5000)), true
				}
				if r.IntN(4) == 0 {
					a.Version = 3 - p.Current
				}
				w.Adopt(a)
				c.cur, c.end, c.recs, c.ver, c.hdr, c.name = seg{a.Gen, a.Index, a.FirstSeq}, int64(a.EndOff), a.HasRecords, a.Version, true, true
			default:
				st.closes++
				goStop := r.IntN(30) == 0
				c.begin("close", CommitIn{}, nil)
				if goStop {
					c.stopped = true
				}
				first := w.BeginClose(goStop)
				c.dead = true
				if c.stopped {
					c.emitted(first)
					if first != end(InstrDone) {
						c.errorf("a close after a stop: %+v", first)
					}
					c.op = ""
					continue
				}
				c.closeHead(w, first, r, pf)
			}
		}
	}
	t.Logf("%d rounds: %v", rounds, &st)
	if st.rollovers == 0 || st.replaces == 0 || st.undos == 0 || st.ends[InstrStop] == 0 || st.ends[InstrDone] == 0 ||
		st.ends[InstrFail] == 0 || st.adopts == 0 || st.compactAdopts == 0 || st.closes == 0 || st.openFails == 0 {
		t.Errorf("the random runs do not reach everything: %v", &st)
	}
}

// closeHead plays Close's head: the write, then the sync, each failing with the probability pf, and a failure ends it.
func (c *checker) closeHead(w *Writer, first Instr, r *rand.Rand, pf float64) {
	c.t.Helper()
	if first != plain(InstrHeadWrite, RoleHead) {
		c.errorf("a close begins with %+v", first)
	}
	got := first
	for !terminal(got.Kind) {
		out := OutcomeOK
		if r.Float64() < pf {
			out = OutcomeFailed
		}
		want := plain(InstrHeadSync, RoleHead)
		switch {
		case out != OutcomeOK:
			want = end(InstrFail)
		case got.Kind == InstrHeadSync:
			want = end(InstrDone)
		}
		got = w.Next(out)
		if got != want {
			c.errorf("close: %+v, want %+v", got, want)
		}
	}
	c.op = ""
}

// sealWriter makes the check word of a context that has been changed, as the core makes it for the params.
func sealWriter(w []uint64, p Params) {
	mix := func(h, v uint64) uint64 { return (h ^ v) * 0x100000001B3 }
	h := uint64(0xCBF29CE484222325)
	h = mix(mix(h, uint64(p.Current)), uint64(p.MaxBody))
	for _, v := range w[:len(w)-1] {
		h = mix(h, v)
	}
	w[len(w)-1] = h
}

// rawCommit and rawDirs are the words of the inputs of a commit as the raw calls take them.
func rawCommit(c CommitIn) []uint64 {
	return []uint64{c.N, c.FrameLen, c.Seq, uint64(c.Limit), uint64(cFlag(c.Stopped))}
}

func rawDirs(dirs []DirEntry) []uint64 {
	var out []uint64
	for _, d := range dirs {
		out = append(out, d.First, uint64(d.Dir))
	}
	return out
}

func wordsPtr(s []uint64) unsafe.Pointer {
	if len(s) == 0 {
		return nil
	}
	return unsafe.Pointer(&s[0])
}

// TestGuardsForgedWrite changes the words of contexts that the core made, as a context of another program would
// differ, and seals them: the core must refuse each (WR_BAD_CALL, a zero instruction, the context as it was) or go on
// (WR_OK, an instruction), and never read outside its bounds (a check that fails in the core aborts the process). A
// word just past its range is always refused.
func TestGuardsForgedWrite(t *testing.T) {
	p := wp
	insSize := abi(21)
	accepted, refused := 0, 0
	// call makes a call on the words of a context and checks what it did.
	call := func(name string, ctx []uint64, wantRefused bool, f func(ctx, ins unsafe.Pointer) int) {
		t.Helper()
		before := slices.Clone(ctx)
		ins := sentinel(insSize)
		switch st := f(wordsPtr(ctx), wordsPtr(ins)); {
		case st == statusOK && !wantRefused:
			accepted++
			if zeroPrefix(ins, insSize) {
				t.Errorf("%s: accepted, with a zero instruction", name)
			}
		case st == statusBadCall:
			refused++
			if !zeroPrefix(ins, insSize) || !slices.Equal(ctx, before) {
				t.Errorf("%s: refused, with an instruction (zero %v) or a changed context (unchanged %v)", name,
					zeroPrefix(ins, insSize), slices.Equal(ctx, before))
			}
		default:
			t.Errorf("%s: status %d, want a refusal: %v", name, st, wantRefused)
		}
	}
	// the entries that take a context; cin and dirs are the inputs of the commit that it is in, or nil
	next := func(name string, ctx, cin, dirs []uint64, outcome uint32, wantRefused bool) {
		t.Helper()
		call(name+", next", ctx, wantRefused, func(ctx, ins unsafe.Pointer) int {
			return writeNextRaw(ctx, &p, wordsPtr(cin), wordsPtr(dirs), uint64(len(dirs)/2), outcome, ins)
		})
	}
	begin := func(name string, ctx, cin, dirs []uint64, wantRefused bool) {
		t.Helper()
		call(name+", begin", ctx, wantRefused, func(ctx, ins unsafe.Pointer) int {
			return writeCommitRaw(ctx, &p, wordsPtr(cin), wordsPtr(dirs), uint64(len(dirs)/2), ins)
		})
	}
	closeIt := func(name string, ctx []uint64, wantRefused bool) {
		t.Helper()
		call(name+", close", ctx, wantRefused, func(ctx, ins unsafe.Pointer) int { return writeCloseRaw(ctx, &p, 0, ins) })
	}

	// A word of a sealed context just past its range: the phase after the last (Close's head sync), the work role, the
	// flags, the reserved words, and the number of a commit in a context that is not in one.
	closing := openOK(t, stdOpen)
	closing.BeginClose(false)
	closing.Next(OutcomeOK)
	if closing.words()[0] != phXHeadSync {
		t.Fatalf("the phase of Close's head sync is %d", closing.words()[0])
	}
	idle := openOK(t, stdOpen).words()
	opening, _ := OpenWriter(p, stdOpen)
	opened := opening.words()
	running := openOK(t, stdOpen)
	cin, dirs := commitIn(2, bigLimit), []DirEntry{{0x0a, 0}, {0x0b, 1}}
	running.BeginCommit(cin, dirs)
	inCommit := running.words()
	cinW, dirsW := rawCommit(cin), rawDirs(dirs)
	sealed := func(words []uint64, edit func(w []uint64)) []uint64 {
		f := slices.Clone(words)
		edit(f)
		sealWriter(f, p)
		return f
	}
	for _, e := range []struct {
		name string
		edit func(w []uint64)
	}{
		{"the phase one past the last", func(w []uint64) { w[0] = phXHeadSync + 1 }},
		{"the work role one past the last", func(w []uint64) { w[12] = uint64(roleCount) }},
		{"a flag one past the last", func(w []uint64) { w[1] |= 1 << 11 }},
		{"reserved word 18", func(w []uint64) { w[18] = 1 }},
		{"reserved word 40", func(w []uint64) { w[40] = 1 << 20 }},
		{"reserved word 62", func(w []uint64) { w[62] = 1 << 63 }},
	} {
		closeIt(e.name, sealed(idle, e.edit), true)
		begin(e.name, sealed(idle, e.edit), cinW, dirsW, true)
		next(e.name+", in a commit", sealed(inCommit, e.edit), cinW, dirsW, 0, true)
		next(e.name+", in Open", sealed(opened, e.edit), nil, nil, 0, true)
		f := sealed(idle, e.edit)
		before := slices.Clone(f)
		if st := writeAdoptRaw(wordsPtr(f), &p, wordsPtr([]uint64{3, 1, 900, 64, 1})); st != statusBadCall || !slices.Equal(f, before) {
			t.Errorf("%s, adopt: status %d", e.name, st)
		}
	}
	number := func(w []uint64) { w[17] = 1 }
	closeIt("a commit's number in an idle context", sealed(idle, number), true)
	begin("a commit's number in an idle context", sealed(idle, number), cinW, dirsW, true)
	next("a commit's number in Open", sealed(opened, number), nil, nil, 0, true)

	// Words of every shape, changed at random.
	values := []uint64{0, 1, 2, 7, 8, 63, 64, 65, 255, 256, 1 << 20, 1 << 32, 1<<60 - 1, 1 << 60, 1<<60 + 1, 1 << 62, 1<<62 + 1, 1<<63 - 1, 1 << 63,
		^uint64(0) - 1, ^uint64(0)}
	rng := rand.New(rand.NewPCG(5, 6))
	type snap struct {
		words     []uint64
		cin, dirs []uint64 // the inputs of the commit that the context is in, or nil
	}
	var snaps []snap
	for _, sh := range shapes() {
		w := sh.writer(t)
		first := w.BeginCommit(sh.cin, sh.dirs)
		take := func() {
			s := snap{words: w.words()}
			if w.commit != nil {
				s.cin, s.dirs = rawCommit(sh.cin), rawDirs(sh.dirs)
			}
			snaps = append(snaps, s)
		}
		take()
		for got := first; !terminal(got.Kind); {
			got = w.Next(OutcomeOK)
			take()
		}
	}
	for _, s := range snaps {
		same := slices.Clone(s.words)
		sealWriter(same, wp)
		if !slices.Equal(same, s.words) {
			t.Fatalf("the seal of %x is %x", s.words, same)
		}
		for range 300 {
			words := slices.Clone(s.words)
			for range 1 + rng.IntN(3) {
				i := rng.IntN(len(words) - 1)
				if i == 17 && rng.IntN(4) > 0 {
					continue // the number of the commit: changed rarely, so that the other words are reached
				}
				words[i] = values[rng.IntN(len(values))]
				if rng.IntN(4) == 0 {
					words[i] = s.words[i] + uint64(rng.IntN(5)) - 2
				}
			}
			sealWriter(words, wp)
			// the same forged words, in the calls that begin an operation
			next("forged", slices.Clone(words), s.cin, s.dirs, uint32(rng.IntN(3)), false)
			begin("forged", slices.Clone(words), cinW, dirsW, false)
			closeIt("forged", slices.Clone(words), false)
		}
	}
	t.Logf("%d forged contexts refused, %d went on", refused, accepted)
	if refused == 0 || accepted == 0 {
		t.Error("the forged contexts do not reach both")
	}
}
