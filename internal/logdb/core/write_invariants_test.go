//go:build linux && cgo && whiteroom_core

package core

import (
	"slices"
	"testing"
)

// The numbers of the phases (the positions in Core.Write_Order.Phase_Kind) that word 0 of a context has.
const (
	phCMkdir          = 7
	phCSyncDir        = 14
	phPSyncLog        = 26
	phPSyncRoot       = 27
	phCFrame          = 28
	phCPointPublished = 33
	phCHead           = 34
	phClRemove        = 38
	phXHeadSync       = 40
)

// TestGuardsInvariantsWrite refuses contexts that the core could not have made, though their words are in range and
// sealed: each of these changes breaks what the phase needs of the context.
func TestGuardsInvariantsWrite(t *testing.T) {
	w := openOK(t, stdOpen)
	w.BeginCommit(commitIn(0, bigLimit), nil)
	phases := []uint64{w.words()[0]}
	for got := w.Next(OutcomeOK); !got.Kind.Terminal(); got = w.Next(OutcomeOK) {
		phases = append(phases, w.words()[0])
	}
	if want := []uint64{15, phCFrame, 29, 30, 31, 32, phCPointPublished, phCHead}; !slices.Equal(phases, want) {
		t.Fatalf("the phases of a commit: %v, want %v", phases, want)
	}

	edits := []struct {
		name    string
		applies func(ph, dirs uint64) bool
		edit    func(w []uint64, n, dirs uint64)
	}{
		{"stopped", func(_, _ uint64) bool { return true }, func(w []uint64, _, _ uint64) { w[1] |= 1 }},
		{"header not durable", func(_, _ uint64) bool { return true }, func(w []uint64, _, _ uint64) { w[1] &^= 4 }},
		{"name not durable", func(ph, _ uint64) bool { return ph != phPSyncLog && ph != phPSyncRoot },
			func(w []uint64, _, _ uint64) { w[1] &^= 8 }},
		{"no room for the frame", func(ph, _ uint64) bool { return ph != phCPointPublished && ph != phCHead },
			func(w []uint64, _, _ uint64) { w[5] = 1<<60 - 10 }},
		{"more objects done than there are", func(_, _ uint64) bool { return true }, func(w []uint64, n, _ uint64) { w[9] = n + 1 }},
		{"more entries started than there are", func(_, _ uint64) bool { return true }, func(w []uint64, _, d uint64) { w[10] = d + 1 }},
		{"more directories synced than there are", func(_, _ uint64) bool { return true }, func(w []uint64, _, d uint64) { w[11] = d + 1 }},
		{"a segment index over 2^62+1", func(_, _ uint64) bool { return true }, func(w []uint64, _, _ uint64) { w[3] = 1<<62 + 2 }},
		{"records that the end does not say", func(_, _ uint64) bool { return true }, func(w []uint64, _, _ uint64) { w[1] ^= 2 }},
		{"an end under the header", func(_, _ uint64) bool { return true }, func(w []uint64, _, _ uint64) { w[5] = 10; w[1] |= 2 }},
		{"a started directory that is not known", func(ph, dirs uint64) bool { return ph >= phCSyncDir && dirs > 0 },
			func(w []uint64, _, _ uint64) { w[13], w[14], w[15], w[16] = 0, 0, 0, 0 }},
	}
	refused, accepted := 0, 0
	for _, sh := range shapes() {
		w := sh.writer(t)
		first := w.BeginCommit(sh.cin, sh.dirs)
		for got := first; !got.Kind.Terminal(); {
			words := w.words()
			ph := words[0]
			if ph >= phCMkdir && ph <= phClRemove {
				f := &Writer{p: w.p, commit: w.commit, dirs: w.dirs}
				f.setWords(slices.Clone(words))
				if _, ok := f.tryNext(OutcomeOK); !ok {
					t.Fatalf("%s: the context of the phase %d is refused", sh.name, ph)
				}
				for _, e := range edits {
					if !e.applies(ph, uint64(len(sh.dirs))) {
						continue
					}
					forged := slices.Clone(words)
					e.edit(forged, sh.cin.N, uint64(len(sh.dirs)))
					sealWriter(forged, wp)
					f := &Writer{p: w.p, commit: w.commit, dirs: w.dirs}
					f.setWords(forged)
					if _, ok := f.tryNext(OutcomeOK); ok {
						accepted++
						t.Errorf("%s, phase %d, %s: the context is accepted", sh.name, ph, e.name)
					} else {
						refused++
					}
				}
			}
			got = w.Next(OutcomeOK)
		}
	}
	t.Logf("%d forged contexts refused", refused)
	if accepted != 0 || refused < 100 {
		t.Errorf("%d accepted, %d refused", accepted, refused)
	}

	// An idle context that has not stopped has its segment durable, and no frame that is neither synced nor cut off.
	idle := openOK(t, stdOpen)
	words := idle.words()
	for _, edit := range []func(w []uint64){func(w []uint64) { w[1] &^= 4 }, func(w []uint64) { w[1] &^= 8 }, func(w []uint64) { w[1] |= 256 }} {
		forged := slices.Clone(words)
		edit(forged)
		sealWriter(forged, wp)
		f := &Writer{p: idle.p}
		f.setWords(forged)
		if _, ok := f.tryBeginCommit(commitIn(0, bigLimit), nil); ok {
			t.Errorf("a commit began in the idle context %x", forged[:2])
		}
		f = &Writer{p: idle.p}
		f.setWords(forged)
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("a close began in the idle context %x", forged[:2])
				}
			}()
			f.BeginClose(false)
		}()
	}
}
