//go:build linux && cgo && whiteroom_core

package logdb

import (
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/simfs"
	"github.com/WhiteRoomLab/whiteroom/internal/logdb/vfs"
)

// sameRecovery says how a and b, what decide and coreDecide have found, differ, or returns "".
func sameRecovery(a, b *recovery) string {
	var diffs []string
	add := func(what string, x, y any) {
		if !reflect.DeepEqual(x, y) {
			diffs = append(diffs, fmt.Sprintf("%s: Go %+v, core %+v", what, x, y))
		}
	}
	add("info", a.info, b.info)
	add("cut", a.cut, b.cut)
	add("remove", a.remove, b.remove)
	add("ckp", a.ckp, b.ckp)
	add("ckpLog", a.ckpLog, b.ckpLog)
	add("applied", len(a.applied), len(b.applied))
	if len(a.applied) == len(b.applied) && !slices.Equal(a.applied, b.applied) {
		diffs = append(diffs, fmt.Sprintf("applied: Go %v, core %v", a.applied, b.applied))
	}
	sa, sb := *a.seg, *b.seg
	sa.f, sb.f = nil, nil
	add("seg", sa, sb)
	x, y := a.st, b.st
	add("gen", x.gen, y.gen)
	add("seq", x.seq, y.seq)
	add("seg", x.seg, y.seg)
	add("off", x.off, y.off)
	add("end", x.end, y.end)
	add("lastCRC", x.lastCRC, y.lastCRC)
	add("nextEvent", x.nextEvent, y.nextEvent)
	add("events", x.events, y.events)
	add("logBytes", x.logBytes, y.logBytes)
	add("segments", x.segments, y.segments)
	if da, db := ckpState(x), ckpState(y); !slices.Equal(da, db) {
		diffs = append(diffs, fmt.Sprintf("state: Go\n%s\ncore\n%s", strings.Join(da, "\n"), strings.Join(db, "\n")))
	}
	return strings.Join(diffs, "\n")
}

// decideTally counts how the decisions that the comparisons ran have ended, to see that the damage reaches the cases.
var decideTally = map[string]int{}

// tallyOf names how a decision ends.
func tallyOf(lim *headSlot, r *recovery, err error) string {
	mode := "writer"
	if lim != nil {
		mode = "reader"
	}
	if err != nil {
		var ce *CorruptError
		var ve *VersionError
		switch {
		case errors.As(err, &ve):
			return mode + " version"
		case errors.As(err, &ce):
			reason := ce.Reason
			if i := strings.IndexAny(reason, "0123456789"); i >= 0 {
				reason = reason[:i]
			}
			return mode + " corrupt: " + reason
		}
		return mode + " error"
	}
	out := mode + " found, checkpoint " + strings.SplitN(r.info.Checkpoint, ":", 2)[0]
	if r.cut >= 0 {
		out += ", cut"
	}
	if r.remove != "" {
		out += ", removed"
	}
	if len(r.info.IgnoredGenerations) > 0 {
		out += ", ignored"
	}
	if r.info.Generation > 1 {
		out += ", generation 2 or more"
	}
	if lim != nil && uint64(lim.gen) < r.info.Generation {
		out += ", base only"
	}
	if lim != nil && uint64(lim.gen) == r.info.Generation && r.ckp.gen != 0 {
		out += ", capped from the checkpoint"
	}
	return out
}

// logTally logs how the comparisons have ended, and checks that each of the endings in want has come up, as a part of it:
// the damage and the crash points must reach the cases that the core decides.
func logTally(t *testing.T, want ...string) {
	t.Helper()
	for _, k := range slices.Sorted(maps.Keys(decideTally)) {
		t.Logf("%7d  %s", decideTally[k], k)
	}
	for _, w := range want {
		if !slices.ContainsFunc(slices.Collect(maps.Keys(decideTally)), func(k string) bool { return strings.Contains(k, w) }) {
			t.Errorf("no decision ended with %q", w)
		}
	}
}

// compareDecide runs decide and coreDecide on the store in fsys, with the limit lim, which is a reader's head, or nil,
// and reads the files with read, and checks that they fail in the same way (the same error, of the same type) or find
// the same.
func compareDecide(t *testing.T, fsys vfs.FS, lim *headSlot, read readFunc, what string) {
	t.Helper()
	a, errA := decide(fsys, lim, read)
	b, errB := coreDecide(fsys, lim, read)
	decideTally[tallyOf(lim, a, errA)]++
	if (errA == nil) != (errB == nil) {
		t.Fatalf("%s (program %d, head %+v): decide %v (%T), the core %v (%T)", what, currentVersion(), lim, errA, errA, errB, errB)
	}
	if errA != nil {
		if reflect.TypeOf(errA) != reflect.TypeOf(errB) || errA.Error() != errB.Error() || !reflect.DeepEqual(errA, errB) {
			t.Fatalf("%s (program %d, head %+v): decide %v (%T), the core %v (%T)", what, currentVersion(), lim, errA, errA, errB, errB)
		}
		return
	}
	if d := sameRecovery(a, b); d != "" {
		t.Fatalf("%s (program %d, head %+v): the core finds something else than decide:\n%s", what, currentVersion(), lim, d)
	}
}

// storeHead returns the head of the store in fsys, or nil if it cannot be read.
func storeHead(fsys vfs.FS) *headSlot {
	f, err := fsys.Open("head")
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	s, _, err := readHead(goCodec{}, f, path.Join(fsys.Name(), "head"))
	if err != nil {
		return nil
	}
	return &s
}

// limitsOf returns the heads that a reader may take as its limit: the store's, and others that are near it, which
// reach the other decisions: a later or an earlier record, another generation or segment, another CRC.
func limitsOf(fsys vfs.FS, rng *rand.Rand) []*headSlot {
	h := storeHead(fsys)
	if h == nil {
		return nil
	}
	out := []*headSlot{h}
	if rng == nil {
		return out
	}
	for range 2 {
		m := *h
		switch rng.IntN(7) {
		case 0:
			m.seq++
		case 1:
			if m.seq > 0 {
				m.seq--
			}
		case 2:
			m.gen++
		case 3:
			if m.gen > 1 {
				m.gen--
			}
		case 4:
			m.seg++
		case 5:
			if m.seg > 1 {
				m.seg--
			}
		case 6:
			m.crc ^= 1
			if rng.IntN(2) == 0 {
				m.end = max(segHeaderSize, m.end-8)
			}
		}
		out = append(out, &m)
	}
	return out
}

// compareDecideAll compares decide and coreDecide on the store in fsys as a writer reads it, and as a reader reads it
// with the heads that limitsOf gives, in the program that is current and in the programs 1, 2 and 3.
func compareDecideAll(t *testing.T, fsys *simfs.FS, rng *rand.Rand, what string) {
	t.Helper()
	run := func() {
		compareDecide(t, fsys, nil, func(s segFile, off, end segOff) ([]byte, error) {
			return readRange(fsys, s.name, off, end, false)
		}, what+", as a writer")
		for _, lim := range limitsOf(fsys, rng) {
			compareDecide(t, fsys, lim, func(s segFile, off, end segOff) ([]byte, error) {
				return readRange(fsys, s.name, off, end, true)
			}, what+", as a reader")
		}
	}
	run()
	eachProgram(run)
}

// damageImage damages one file of a copy of the store of img, in the ways of FuzzOpen: it overwrites bytes, cuts the
// file, replaces it, appends to it, or removes it.
func damageImage(t *testing.T, base *simfs.FS, names []string, rng *rand.Rand) (*simfs.FS, string) {
	t.Helper()
	patterns := [][]byte{{0xff}, {0}, {1}, make([]byte, 40), []byte("whrm-log\x02\x00\x00\x00"), {0xaa, 0xaa, 0xaa, 0xaa, 0xaa, 0xaa, 0xaa, 0xaa}}
	fsys := copyFS(base)
	name := names[rng.IntN(len(names))]
	b := fileData(t, fsys, name)
	at := rng.IntN(len(b) + 1)
	data := patterns[rng.IntN(len(patterns))]
	if rng.IntN(3) == 0 {
		data = make([]byte, 1+rng.IntN(60))
		for i := range data {
			data[i] = byte(rng.IntN(256))
		}
	}
	mode := rng.IntN(5)
	switch mode {
	case 0:
		b = slices.Concat(b[:at], data, b[min(len(b), at+len(data)):])
	case 1:
		b = b[:at]
	case 2:
		b = data
	case 3:
		b = slices.Concat(b, data)
	}
	if mode == 4 {
		removeFile(t, fsys, name)
	} else {
		setFile(t, fsys, name, b)
	}
	return fsys, fmt.Sprintf("%s, mode %d, offset %d, data %x", name, mode, at, data)
}

// TestCoreDecideMatrix damages the stores of the matrices of FuzzOpen and of the salvage in the ways of FuzzOpen, and
// checks that the core decides as decide does: for the writer and for a reader, in each program. 200 damages of each
// store, or 20,000 in the long mode.
func TestCoreDecideMatrix(t *testing.T) {
	images := matrixImages(t)
	iterations := 200
	if longTests() {
		iterations = 20000
	}
	clear(decideTally)
	rng := rand.New(rand.NewPCG(31, 37))
	for n := range iterations * len(images) {
		img := images[n%len(images)]
		restore := func() {}
		if img.mixed {
			restore = setFormatVersion(2)
		}
		fsys, what := damageImage(t, img.fsys, img.names, rng)
		compareDecideAll(t, fsys, rng, fmt.Sprintf("image %d, %s", n%len(images), what))
		restore()
	}
	// The stores themselves, undamaged.
	for i, img := range images {
		restore := func() {}
		if img.mixed {
			restore = setFormatVersion(2)
		}
		compareDecideAll(t, copyFS(img.fsys), rng, fmt.Sprintf("image %d undamaged", i))
		restore()
	}
	logTally(t, "writer found, checkpoint used", "writer found, checkpoint none", "writer found, checkpoint damaged",
		", cut", ", removed", "generation 2 or more", "reader found", "writer version", "reader version",
		"writer corrupt: bad record CRC", "writer corrupt: missing segment", "writer corrupt: the log does not have",
		"reader corrupt: the log does not match head", ", base only", ", capped from the checkpoint")
}

// FuzzCoreDecide damages one file of one of the stores of FuzzOpen and checks that the core decides as decide does.
func FuzzCoreDecide(f *testing.F) {
	for i := range uint8(32) {
		f.Add(i, i, uint8(0), uint32(70), []byte{0xff})
		f.Add(i, i, uint8(1), uint32(100), []byte{})
		f.Add(i, i, uint8(2), uint32(0), []byte("whrm-log\x02\x00\x00\x00"))
		f.Add(i, i, uint8(3), uint32(0), make([]byte, 40))
		f.Add(i, i, uint8(4), uint32(0), []byte{})
	}
	f.Add(uint8(3), uint8(7), uint8(1), uint32(10), []byte{})
	addVersionSeeds(f)
	f.Fuzz(func(t *testing.T, image, file, mode uint8, off uint32, data []byte) {
		base := fuzzStoreOf(t, image)
		defer forImage(image)()
		fsys := copyFS(base.fsys)
		name := base.names[int(file)%len(base.names)]
		b := fileData(t, fsys, name)
		at := int(off % uint32(len(b)+1))
		switch mode % 5 {
		case 0:
			b = slices.Concat(b[:at], data, b[min(len(b), at+len(data)):])
		case 1:
			b = b[:at]
		case 2:
			b = data
		case 3:
			b = slices.Concat(b, data)
		}
		if mode%5 == 4 {
			removeFile(t, fsys, name)
		} else {
			setFile(t, fsys, name, b)
		}
		compareDecideAll(t, fsys, rand.New(rand.NewPCG(uint64(off), uint64(len(data)))), name)
	})
}

// TestCoreDecideCrashImages runs the crash matrix, and checks that the core decides as decide does on each crash image.
func TestCoreDecideCrashImages(t *testing.T) {
	withBaseBytes(t, 400)
	subsets := matrixSize(16, 4, 256)
	clear(decideTally)
	rng := rand.New(rand.NewPCG(41, 43))
	images := 0
	for _, pl := range matrixPlacements {
		o := matrixOptions(pl.p)
		for _, sc := range matrixScenarios() {
			base, m := sc.setup(t, o)
			states := sc.states(m)
			for _, m := range states {
				_ = m.String()
			}
			ops := runClean(t, &sc, base, o, states[len(states)-1]).ops
			for k := range len(ops) + 1 {
				fsys := copyFS(base)
				fsys.CrashAt(k)
				_ = runSteps(fsys, o, sc.steps, nil)
				for _, cm := range crashModels(fsys.Pending(), subsets) {
					compareDecideAll(t, fsys.Crash(cm), rng, fmt.Sprintf("%s/%s/k=%d/%s", pl.name, sc.name, k, cm.Name))
					images++
				}
			}
		}
	}
	t.Logf("%d crash images", images)
	logTally(t, "writer found, checkpoint used", ", cut", ", removed", ", ignored", "reader found", ", base only",
		", capped from the checkpoint")
}

// TestCoreDecideCases runs the stores of generations that the tests of recovery make: a base with its end or without,
// incomplete generations, a checkpoint that pairs with the base-end, that does not, or of an older generation; torn
// tails, torn segments and gaps; with a reader's head at each record.
func TestCoreDecideCases(t *testing.T) {
	base, _ := build(t, Options{}, 3)
	part0 := appendBase(nil, 3, 0, []op{
		{code: opPut, table: 1, key: "k1", value: []byte("value 1.")},
		{code: opPut, table: 1, key: "k2", value: []byte("value 2.")},
		{code: opEvent, number: 2, seq: 1, value: []byte("kept")},
	})
	end := baseEnd{parts: 1, keys: 2, objects: 0, events: 1, nextEvent: 5}
	endF := func(fn func(e *baseEnd)) []byte {
		e := end
		if fn != nil {
			fn(&e)
		}
		return appendBaseEnd(nil, 3, e)
	}
	commit4 := appendCommit(nil, 4, []op{{code: opPut, table: 1, key: "k4", value: []byte("v")}})
	commit5 := appendCommit(nil, 5, []op{{code: opPut, table: 1, key: "k5", value: []byte("w")}})
	commit := func(seq seqNum) []byte {
		return appendCommit(nil, seq, []op{{code: opPut, table: 1, key: "c", value: []byte{byte(seq)}}})
	}
	g21, g22 := segName(2, 1), segName(2, 2)
	hole := func(fsys *simfs.FS, bodies ...[]byte) {
		b, salt := genSeg(2, 1, 3)
		b = append(b, make([]byte, frameLen(len(part0)))...)
		for _, body := range bodies {
			b = appendFrame(b, salt, body)
		}
		setFile(t, fsys, g21, b)
	}
	ckpAt := func(fsys *simfs.FS, gen genNum, seq seqNum, seg segNum, off int64, crc uint32) {
		setFile(t, fsys, "checkpoint", rawCkp(ckpHeader{gen: gen, seq: seq, seg: seg, off: segOff(off), recCRC: crc}, uv(1, 0, 0, 0)))
	}
	cases := []struct {
		name string
		make func(fsys *simfs.FS)
	}{
		{"complete", func(fsys *simfs.FS) { writeSeg(t, fsys, 2, 1, 3, part0, endF(nil), commit4) }},
		{"complete, two segments", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0)
			writeSeg(t, fsys, 2, 2, 3, endF(nil), commit4)
		}},
		{"the checkpoint of the base-end", func(fsys *simfs.FS) {
			offs := writeSeg(t, fsys, 2, 1, 3, part0, endF(nil), commit4)
			ckpAt(fsys, 2, 3, 1, offs[1], crcAt(t, fsys, g21, offs[1]))
		}},
		{"the checkpoint of a commit", func(fsys *simfs.FS) {
			offs := writeSeg(t, fsys, 2, 1, 3, part0, endF(nil), commit4, commit5)
			ckpAt(fsys, 2, 4, 1, offs[2], crcAt(t, fsys, g21, offs[2]))
		}},
		{"the checkpoint of a commit of a later segment", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0, endF(nil))
			offs := writeSeg(t, fsys, 2, 2, 4, commit4, commit5)
			ckpAt(fsys, 2, 4, 2, offs[0], crcAt(t, fsys, g22, offs[0]))
		}},
		{"a checkpoint with another CRC", func(fsys *simfs.FS) {
			offs := writeSeg(t, fsys, 2, 1, 3, part0, endF(nil), commit4)
			ckpAt(fsys, 2, 4, 1, offs[2], crcAt(t, fsys, g21, offs[2])+1)
		}},
		{"a checkpoint at the first record of a segment that names an earlier sequence", func(fsys *simfs.FS) {
			offs := writeSeg(t, fsys, 2, 1, 3, commit4)
			ckpAt(fsys, 2, 4, 1, offs[0], crcAt(t, fsys, g21, offs[0]))
		}},
		{"a checkpoint that names another sequence than its record", func(fsys *simfs.FS) {
			offs := writeSeg(t, fsys, 2, 1, 3, part0, endF(nil), commit4)
			ckpAt(fsys, 2, 5, 1, offs[2], crcAt(t, fsys, g21, offs[2]))
		}},
		{"a base record in generation 1", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 1, 1, 1, appendCommit(nil, 1, nil), appendBase(nil, 2, 0, nil))
		}},
		{"a base-end in generation 1", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 1, 1, 1, appendCommit(nil, 1, nil), appendBaseEnd(nil, 2, end))
		}},
		{"a base part twice", func(fsys *simfs.FS) { writeSeg(t, fsys, 2, 1, 3, part0, part0, endF(nil)) }},
		{"a record again after a lost one", func(fsys *simfs.FS) {
			b, salt := genSeg(2, 1, 3)
			for _, body := range [][]byte{part0, endF(nil), commit4} {
				b = appendFrame(b, salt, body)
			}
			b = append(b, make([]byte, frameLen(len(commit5)))...)
			setFile(t, fsys, g21, appendFrame(b, salt, commit4))
		}},
		{"a record with bytes after its body after a lost one", func(fsys *simfs.FS) {
			b, salt := genSeg(2, 1, 3)
			for _, body := range [][]byte{part0, endF(nil)} {
				b = appendFrame(b, salt, body)
			}
			b = append(b, make([]byte, frameLen(len(commit4)))...)
			at := len(b)
			b = appendFrame(b, salt, commit5)
			b[at+8+len(commit5)] = 1 // the padding of the frame, which its CRC does not cover
			setFile(t, fsys, g21, b)
		}},
		{"a checkpoint of a base record", func(fsys *simfs.FS) {
			offs := writeSeg(t, fsys, 2, 1, 3, part0, endF(nil), commit4)
			ckpAt(fsys, 2, 3, 1, offs[0], crcAt(t, fsys, g21, offs[0]))
		}},
		{"a checkpoint of a segment that is not there", func(fsys *simfs.FS) {
			offs := writeSeg(t, fsys, 2, 1, 3, part0, endF(nil), commit4)
			ckpAt(fsys, 2, 4, 3, offs[2], 0)
		}},
		{"a checkpoint of generation 1", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0, endF(nil), commit4)
			closeDB(t, reopen(t, copyFS(fsys), Options{}))
		}},
		{"stale", func(fsys *simfs.FS) {
			db := reopen(t, fsys, Options{})
			closeDB(t, db)
			writeSeg(t, fsys, 2, 1, 3, part0, endF(nil))
		}},
		{"no base-end", func(fsys *simfs.FS) { writeSeg(t, fsys, 2, 1, 3, part0) }},
		{"a header only", func(fsys *simfs.FS) { writeSeg(t, fsys, 2, 1, 3) }},
		{"a torn base-end", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0, endF(nil))
			b := fileData(t, fsys, g21)
			setFile(t, fsys, g21, b[:len(b)-5])
		}},
		{"a torn header", func(fsys *simfs.FS) {
			b, _ := genSeg(2, 1, 3)
			setFile(t, fsys, g21, b[:30])
		}},
		{"zeros", func(fsys *simfs.FS) { setFile(t, fsys, g21, make([]byte, 200)) }},
		{"a torn second segment", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0, endF(nil))
			b, _ := genSeg(2, 2, 3)
			setFile(t, fsys, g22, b[:40])
		}},
		{"a second segment of zeros", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0, endF(nil))
			setFile(t, fsys, g22, make([]byte, 64))
		}},
		{"a torn commit", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0, endF(nil), commit4)
			b := fileData(t, fsys, g21)
			setFile(t, fsys, g21, b[:len(b)-3])
		}},
		{"two incomplete generations", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0)
			writeSeg(t, fsys, 3, 1, 3, part0)
		}},
		{"a complete generation after an incomplete one", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0, endF(nil))
			writeSeg(t, fsys, 3, 1, 3, part0)
		}},
		{"a gap in a newer generation", func(fsys *simfs.FS) { writeSeg(t, fsys, 2, 2, 3, part0, endF(nil)) }},
		{"a gap in a segment of the base", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0)
			writeSeg(t, fsys, 2, 3, 3, endF(nil))
		}},
		{"a base part missing", func(fsys *simfs.FS) { writeSeg(t, fsys, 2, 1, 3, part0, appendBase(nil, 3, 2, nil), endF(nil)) }},
		{"a base-end with another count", func(fsys *simfs.FS) { writeSeg(t, fsys, 2, 1, 3, part0, endF(func(e *baseEnd) { e.keys = 4 })) }},
		{"a base-end with another count of parts", func(fsys *simfs.FS) { writeSeg(t, fsys, 2, 1, 3, part0, endF(func(e *baseEnd) { e.parts = 2 })) }},
		{"a commit before the end of the base", func(fsys *simfs.FS) { writeSeg(t, fsys, 2, 1, 3, part0, commit4) }},
		{"a base record after the end of the base", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0, endF(nil), appendBase(nil, 4, 1, nil))
		}},
		{"a base record of another sequence number", func(fsys *simfs.FS) { writeSeg(t, fsys, 2, 1, 3, part0, appendBase(nil, 2, 1, nil)) }},
		{"a commit of another sequence number", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0, endF(nil), appendCommit(nil, 6, nil))
		}},
		{"a delete in the base", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, appendBase(nil, 3, 0, []op{{code: opDelete, table: 1, key: "k1"}}))
		}},
		{"a second segment that does not continue the base", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0)
			writeSeg(t, fsys, 2, 2, 4, endF(nil))
		}},
		{"a damaged record before the last segment", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0)
			b := fileData(t, fsys, g21)
			b[segHeaderSize+20] ^= 1
			setFile(t, fsys, g21, b)
			writeSeg(t, fsys, 2, 2, 3, endF(nil))
		}},
		{"a segment before the last without a record", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3)
			writeSeg(t, fsys, 2, 2, 3, part0, endF(nil))
		}},
		{"a base-end after a lost record", func(fsys *simfs.FS) { hole(fsys, endF(nil)) }},
		{"a commit after a lost record", func(fsys *simfs.FS) { hole(fsys, commit4) }},
		{"a base record after a lost one", func(fsys *simfs.FS) { hole(fsys, appendBase(nil, 3, 1, nil)) }},
		{"a checkpoint of an incomplete generation", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0)
			ckpAt(fsys, 2, 3, 1, segHeaderSize, crcAt(t, fsys, g21, segHeaderSize))
		}},
		{"a checkpoint of a generation without segments", func(fsys *simfs.FS) { ckpAt(fsys, 3, 3, 1, segHeaderSize, 0) }},
		{"no complete generation", func(fsys *simfs.FS) {
			removeFile(t, fsys, seg1)
			writeSeg(t, fsys, 2, 1, 3, part0)
		}},
		{"a newer version", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0, endF(nil), commit4)
			b := fileData(t, fsys, g21)
			copy(b[8:], []byte{9, 0, 0, 0})
			setFile(t, fsys, g21, signed(b, 0))
		}},
		{"a checkpoint in a segment whose header names a later first sequence", func(fsys *simfs.FS) {
			offs := writeSeg(t, fsys, 1, 2, 9, commit4, commit5)
			ckpAt(fsys, 1, 5, 2, offs[1], crcAt(t, fsys, segName(1, 2), offs[1]))
		}},
		{"a checkpoint of a base-end in generation 1", func(fsys *simfs.FS) {
			removeFile(t, fsys, seg1)
			offs := writeSeg(t, fsys, 1, 1, 1, commit(1), appendBaseEnd(nil, 2, end), commit(3))
			ckpAt(fsys, 1, 2, 1, offs[1], crcAt(t, fsys, seg1, offs[1]))
		}},
		{"a checkpoint beyond a gap of a newer generation", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0)
			offs := writeSeg(t, fsys, 2, 3, 3, endF(nil))
			writeSeg(t, fsys, 2, 4, 4, commit4, commit5)
			ckpAt(fsys, 2, 3, 3, offs[0], crcAt(t, fsys, segName(2, 3), offs[0]))
		}},
		{"a checkpoint beyond a gap of a newer generation whose base ends before it", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0, endF(nil))
			offs := writeSeg(t, fsys, 2, 3, 4, commit4)
			writeSeg(t, fsys, 2, 4, 5, commit5, commit(6))
			ckpAt(fsys, 2, 4, 3, offs[0], crcAt(t, fsys, segName(2, 3), offs[0]))
		}},
		{"a short segment 1 of an unread version, which a checkpoint skips", func(fsys *simfs.FS) {
			setFile(t, fsys, seg1, append(append([]byte(segMagic), 9, 0, 0, 0), make([]byte, 8)...))
			offs := writeSeg(t, fsys, 1, 2, 4, commit4, commit5)
			ckpAt(fsys, 1, 4, 2, offs[0], crcAt(t, fsys, segName(1, 2), offs[0]))
		}},
		{"a short segment 1 of a read version, which a checkpoint skips", func(fsys *simfs.FS) {
			setFile(t, fsys, seg1, append(append([]byte(segMagic), byte(currentVersion()), 0, 0, 0), make([]byte, 8)...))
			offs := writeSeg(t, fsys, 1, 2, 4, commit4, commit5)
			ckpAt(fsys, 1, 4, 2, offs[0], crcAt(t, fsys, segName(1, 2), offs[0]))
		}},
		{"a base record of another sequence and part", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0, appendBase(nil, 2, 5, nil))
		}},
		{"a base record of another sequence after the end", func(fsys *simfs.FS) {
			writeSeg(t, fsys, 2, 1, 3, part0, endF(nil), appendBase(nil, 7, 1, nil))
		}},
		{"a base record of another sequence in generation 1", func(fsys *simfs.FS) {
			removeFile(t, fsys, seg1)
			writeSeg(t, fsys, 1, 1, 1, commit(1), appendBase(nil, 5, 0, nil))
		}},
		{"a torn new segment of an unread version", func(fsys *simfs.FS) {
			b := make([]byte, 200)
			copy(b, segMagic)
			copy(b[8:], []byte{9, 0, 0, 0})
			setFile(t, fsys, segName(1, 2), b)
		}},
		{"a torn new segment of a read version", func(fsys *simfs.FS) {
			b := make([]byte, 200)
			copy(b, segMagic)
			copy(b[8:], []byte{byte(currentVersion()), 0, 0, 0})
			setFile(t, fsys, segName(1, 2), b)
		}},
		{"the only segment of generation 1, torn in its header", func(fsys *simfs.FS) {
			setFile(t, fsys, seg1, fileData(t, fsys, seg1)[:30])
		}},
		{"the only segment of generation 1, zeros", func(fsys *simfs.FS) {
			setFile(t, fsys, seg1, make([]byte, 200))
		}},
		{"the last record of the last segment with nonzero padding", func(fsys *simfs.FS) {
			b := fileData(t, fsys, seg1)
			b[len(b)-1] = 1
			setFile(t, fsys, seg1, b)
		}},
		{"a valid record 8 bytes after a frame of a bad length", func(fsys *simfs.FS) {
			b, salt := genSeg(1, 1, 1)
			b = appendFrame(b, salt, commit(1))
			b = appendFrame(b, salt, commit(2))
			b = append(b, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff)
			setFile(t, fsys, seg1, appendFrame(b, salt, commit(3)))
		}},
	}
	clear(decideTally)
	rng := rand.New(rand.NewPCG(51, 53))
	t.Cleanup(func() {
		logTally(t, "writer found, checkpoint stale", ", ignored", ", cut", ", removed", "writer corrupt: a valid record follows",
			"writer corrupt: the header names first sequence", "writer corrupt: missing segment", "writer corrupt: no complete generation",
			"writer corrupt: names generation", "writer corrupt: the log does not have", "writer corrupt: no records",
			"writer corrupt: a commit before the end of the base", "writer corrupt: sequence", "writer corrupt: base part",
			"writer corrupt: the base of generation", "writer corrupt: a base record after the end", "reader corrupt: the log does not match head",
			"reader corrupt: names generation", ", base only", ", capped from the checkpoint")
	})
	t.Run("an empty store", func(t *testing.T) {
		empty, _ := build(t, Options{}, 0)
		compareDecideAll(t, empty, rng, "an empty store")
	})
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fsys := copyFS(base)
			c.make(fsys)
			compareDecideAll(t, fsys, rng, c.name)
			// A reader's head at each record of the newest generation that it names, in its segment.
			for _, tail := range []int64{0, 8, 16, 100, 200} {
				h := storeHead(fsys)
				if h == nil {
					continue
				}
				m := *h
				m.end = segOff(max(int64(segHeaderSize), int64(m.end)-tail))
				m.end &^= 7
				compareDecide(t, fsys, &m, func(s segFile, off, end segOff) ([]byte, error) {
					return readRange(fsys, s.name, off, end, true)
				}, c.name+", a head that ends earlier")
			}
			// The heads of the generations and the segments around the store's: older, newer or not there.
			if h := storeHead(fsys); h != nil {
				for _, g := range []genNum{1, 2, 3} {
					for _, n := range []segNum{1, 2, 3, 4} {
						m := *h
						m.gen, m.seg = g, n
						compareDecide(t, fsys, &m, func(s segFile, off, end segOff) ([]byte, error) {
							return readRange(fsys, s.name, off, end, true)
						}, fmt.Sprintf("%s, a head of generation %d, segment %d", c.name, g, n))
					}
				}
			}
		})
	}
}
