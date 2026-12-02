//go:build linux && cgo && whiteroom_core

package core

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
)

type stats struct {
	commits, rollovers, replaces, undos, closes, adopts, opens, openFails, objects int
	ends                                                                           [instrKindCount]int // of the commits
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

func randomOpen(r *rand.Rand) OpenIn {
	in := OpenIn{
		Gen: uint64(1 + r.IntN(5)), Index: uint64(1 + r.IntN(5)), FirstSeq: uint64(1 + r.IntN(1000)),
		EndOff: uint64(64 + r.IntN(9000)), Cut: -1, Version: 1, HasRecords: r.IntN(5) > 0,
	}
	if r.IntN(4) == 0 {
		in.Version = 2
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
		c := newChecker(t, fmt.Sprintf("round %d", round))
		in := randomOpen(r)
		pf := []float64{0, 0.02, 0.05, 0.12}[r.IntN(4)]
		w, first := OpenWriter(wp, in)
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
			case k < 90:
				st.adopts++
				a := AdoptIn{Gen: c.cur.gen + 1, Index: uint64(1 + r.IntN(4)), FirstSeq: uint64(1 + r.IntN(100000)), Version: 1, EndOff: 64}
				if r.IntN(2) == 0 {
					a.EndOff, a.HasRecords = uint64(64+r.IntN(5000)), true
				}
				if r.IntN(4) == 0 {
					a.Version = 2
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
		st.ends[InstrFail] == 0 || st.adopts == 0 || st.closes == 0 || st.openFails == 0 {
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

// TestGuardsForgedWrite changes the words of contexts that the core made, as a context of another program would
// differ, and seals them: the core must refuse them or go on, but never read outside its bounds (a check that fails in
// the core aborts the process).
func TestGuardsForgedWrite(t *testing.T) {
	values := []uint64{0, 1, 2, 7, 8, 63, 64, 65, 255, 256, 1 << 20, 1 << 32, 1<<60 - 1, 1 << 60, 1<<60 + 1, 1 << 62, 1<<62 + 1, 1<<63 - 1, 1 << 63,
		^uint64(0) - 1, ^uint64(0)}
	rng := rand.New(rand.NewPCG(5, 6))
	type snap struct {
		words []uint64
		cin   CommitIn
		dirs  []DirEntry
		w     *Writer
	}
	var snaps []snap
	for _, sh := range shapes() {
		w := sh.writer(t)
		first := w.BeginCommit(sh.cin, sh.dirs)
		take := func() {
			snaps = append(snaps, snap{words: w.words(), cin: sh.cin, dirs: sh.dirs, w: &Writer{p: w.p, commit: w.commit, dirs: slices.Clone(w.dirs)}})
		}
		take()
		for got := first; !terminal(got.Kind); {
			got = w.Next(OutcomeOK)
			take()
		}
	}
	accepted, refused := 0, 0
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
			f := &Writer{p: s.w.p, commit: s.w.commit, dirs: s.w.dirs}
			f.setWords(words)
			if _, ok := f.tryNext(Outcome(rng.IntN(3))); ok {
				accepted++
			} else {
				refused++
			}
			// the same forged words, in the calls that begin an operation
			f = &Writer{p: s.w.p}
			f.setWords(words)
			if _, ok := f.tryBeginCommit(s.cin, s.dirs); ok {
				accepted++
			} else {
				refused++
			}
			f = &Writer{p: s.w.p}
			f.setWords(words)
			func() {
				defer func() { _ = recover() }() // BeginClose panics on a refusal
				f.BeginClose(false)
				accepted++
			}()
		}
	}
	t.Logf("%d forged contexts refused, %d went on", refused, accepted)
	if refused == 0 || accepted == 0 {
		t.Error("the forged contexts do not reach both")
	}
}
