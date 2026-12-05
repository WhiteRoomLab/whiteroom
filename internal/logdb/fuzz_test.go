package logdb

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"maps"
	"os"
	"slices"
	"testing"
	"testing/cryptotest"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/simfs"
)

// checkRefusal checks that err, of a parser of a file of the engine, is a CorruptError of the whole file at path, or a
// VersionError of a version that the program does not read.
func checkRefusal(t *testing.T, err error, path string) {
	t.Helper()
	var ce *CorruptError
	var ve *VersionError
	switch {
	case errors.As(err, &ce):
		if ce.Path != path || ce.Offset != -1 || ce.Reason == "" {
			t.Fatalf("error %+v", ce)
		}
	case errors.As(err, &ve):
		if ve.Path != path || ve.Known != currentVersion() || !refusedVersion(currentVersion(), ve.Version) {
			t.Fatalf("error %+v", ve)
		}
	default:
		t.Fatalf("error %v of type %T", err, err)
	}
}

// signed returns b with the CRC of the header of 64 bytes at off set, in a copy, or b if it is too short. The fuzzer
// cannot guess a CRC: with it, it reaches the checks that come after the CRC.
func signed(b []byte, off int) []byte {
	if len(b) < off+64 {
		return b
	}
	c := slices.Clone(b)
	binary.LittleEndian.PutUint32(c[off+60:], crc32.Checksum(c[off:off+60], castagnoli))
	return c
}

// eachProgram calls fn with the version of this program 1, 2 and 3 in turn. The fuzzers that use it are not parallel.
func eachProgram(fn func()) {
	for _, v := range []uint32{1, 2, 3} {
		func() {
			defer setFormatVersion(v)()
			fn()
		}()
	}
}

// versioned returns b with v as the version of the header at off, in a copy.
func versioned(b []byte, off int, v uint32) []byte {
	c := slices.Clone(b)
	binary.LittleEndian.PutUint32(c[off+8:], v)
	return c
}

// segHeaderSeeds are the seeds of the fuzzers of parseSegHeader.
func segHeaderSeeds() [][]byte {
	h := appendSegHeader(nil, segHeader{gen: 1, index: 2, firstSeq: 3, salt: 4})
	seeds := [][]byte{h, append(slices.Clone(h), 1, 2, 3), h[:63], {}}
	newer := slices.Clone(h)
	binary.LittleEndian.PutUint32(newer[8:], 2)
	seeds = append(seeds, newer)
	for v := range uint32(5) {
		seeds = append(seeds, signed(versioned(h, 0, v), 0))
	}
	return seeds
}

// FuzzSegHeader checks that parseSegHeader never panics, refuses with a CorruptError or a VersionError, and accepts
// only a header that appendSegHeader makes, for the generation and the index that it names, whichever of the
// versions 1, 2 and 3 is that of the program.
func FuzzSegHeader(f *testing.F) {
	for _, seed := range segHeaderSeeds() {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		eachProgram(func() {
			for _, c := range [][]byte{b, signed(b, 0)} {
				gen, index := genNum(1), segNum(1)
				if len(c) >= 32 {
					gen, index = genNum(binary.LittleEndian.Uint64(c[16:])), segNum(binary.LittleEndian.Uint64(c[24:]))
				}
				h, err := parseSegHeader(segPath, c, gen, index)
				if err != nil {
					checkRefusal(t, err, segPath)
					continue
				}
				if !inWindow(currentVersion(), h.version) {
					t.Fatalf("accepted the version %d in the program of %d", h.version, currentVersion())
				}
				if again := appendSegHeader(nil, h); !bytes.Equal(again, c[:segHeaderSize]) {
					t.Fatalf("encoded again\n%x, was\n%x", again, c[:segHeaderSize])
				}
				if h.gen != gen || h.index != index {
					t.Fatalf("header %+v for generation %d, index %d", h, gen, index)
				}
				if _, err := parseSegHeader(segPath, c, gen+1, index); err == nil {
					t.Fatalf("accepted for another generation")
				}
				if _, err := parseSegHeader(segPath, c, gen, index+1); err == nil {
					t.Fatalf("accepted for another index")
				}
			}
		})
	})
}

// signedFrame returns b with the CRC of the frame at its start set for salt, in a copy, or b if it has no whole frame.
func signedFrame(b []byte, salt uint64) []byte {
	if len(b) < 8 {
		return b
	}
	l := binary.LittleEndian.Uint32(b)
	if l < minBody || int64(l) > int64(len(b)-8) {
		return b
	}
	c := slices.Clone(b)
	binary.LittleEndian.PutUint32(c[4:], frameCRC(salt, c[:4], c[8:8+l]))
	return c
}

// frameSeed is a seed of the fuzzers of parseFrame.
type frameSeed struct {
	b    []byte
	salt uint64
}

// frameSeeds are the seeds of the fuzzers of parseFrame.
func frameSeeds() []frameSeed {
	var seeds []frameSeed
	for _, body := range sampleBodies() {
		seeds = append(seeds, frameSeed{appendFrame(nil, 7, body), 7})
	}
	frame := appendFrame(nil, 7, testBody(9))
	return append(seeds,
		frameSeed{append(slices.Clone(frame), frame...), 7},
		frameSeed{frame[:len(frame)-1], 7},
		frameSeed{frame, 8},
		frameSeed{make([]byte, 64), 0})
}

// FuzzFrame checks that parseFrame never panics, and accepts only a frame that appendFrame makes for the salt.
func FuzzFrame(f *testing.F) {
	for _, s := range frameSeeds() {
		f.Add(s.b, s.salt)
	}
	f.Fuzz(func(t *testing.T, b []byte, salt uint64) {
		for _, c := range [][]byte{b, signedFrame(b, salt)} {
			body, n, reason := parseFrame(c, salt)
			if reason != "" {
				if body != nil || !mayBeTorn(reason) && reason != "nonzero padding" {
					t.Fatalf("body %x, reason %q", body, reason)
				}
				if n != 0 && (n%8 != 0 || n < frameLen(minBody)) {
					t.Fatalf("length %d with the reason %q", n, reason)
				}
				continue
			}
			if n != frameLen(len(body)) || n > len(c) {
				t.Fatalf("a frame of %d bytes for a body of %d in %d bytes", n, len(body), len(c))
			}
			if again := appendFrame(nil, salt, body); !bytes.Equal(again, c[:n]) {
				t.Fatalf("encoded again\n%x, was\n%x", again, c[:n])
			}
		}
	})
}

// headSeeds are the seeds of the fuzzers of parseHead.
func headSeeds() [][]byte {
	s0 := headSlot{counter: 6, gen: 1, seg: 2, end: 128, seq: 5, crc: 9}
	s1 := headSlot{counter: 7, gen: 1, seg: 2, end: 168, seq: 6, crc: 10}
	seeds := [][]byte{
		headBytes(s0, s1),
		append(appendHeadSlot(nil, s0), make([]byte, 64)...),
		append(make([]byte, 64), appendHeadSlot(nil, s1)...),
		make([]byte, 128),
		headBytes(s0, s1)[:127],
	}
	newer := headBytes(s0, s1)
	binary.LittleEndian.PutUint32(newer[64+8:], 2)
	seeds = append(seeds, newer)
	for v := range uint32(5) {
		seeds = append(seeds,
			signed(signed(versioned(versioned(headBytes(s0, s1), 0, v), 64, v), 0), headSlotSize),
			signed(versioned(headBytes(s0, s1), 0, v), 0),
			signed(versioned(headBytes(s0, s1), 64, v), headSlotSize))
	}
	return seeds
}

// FuzzHead checks that parseHead never panics, and takes only a slot that appendHeadSlot makes: the valid one with
// the larger counter, whichever of the versions 1, 2 and 3 is that of the program.
func FuzzHead(f *testing.F) {
	for _, seed := range headSeeds() {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		eachProgram(func() {
			for _, c := range [][]byte{b, signed(signed(b, 0), headSlotSize)} {
				s, older, err := parseHead(headPath, c)
				if err != nil {
					checkRefusal(t, err, headPath)
					continue
				}
				if len(c) != headSize {
					t.Fatalf("accepted %d bytes", len(c))
				}
				want := false
				for i := range 2 {
					slot := c[i*headSlotSize:]
					v := binary.LittleEndian.Uint32(slot[8:])
					want = want || string(slot[:8]) == headMagic && inWindow(currentVersion(), v) && v != currentVersion()
				}
				if older != want {
					t.Fatalf("reports %v for a slot of the version before the program's, want %v", older, want)
				}
				if !inWindow(currentVersion(), s.version) {
					t.Fatalf("accepted the version %d in the program of %d", s.version, currentVersion())
				}
				i := 0
				if s.counter%2 == 1 {
					i = 1
				}
				if again := appendHeadSlot(nil, s); !bytes.Equal(again, c[i*headSlotSize:][:headSlotSize]) {
					t.Fatalf("slot %d encoded again\n%x, was\n%x", i, again, c[i*headSlotSize:][:headSlotSize])
				}
				// Only the slot that is taken is encoded again: the other one is not valid, or older.
				if o, err := parseHeadSlot(headPath, c[(1-i)*headSlotSize:][:headSlotSize], 1-i); err == nil && o.counter > s.counter {
					t.Fatalf("slot %d has the counter %d, but slot %d with %d was taken", 1-i, o.counter, i, s.counter)
				}
			}
		})
	})
}

// objHeaderSeeds are the seeds of the fuzzers of parseObjHeader.
func objHeaderSeeds() [][]byte {
	h := appendObjHeader(nil, 1)
	sealed := slices.Clone(h)
	sealed[12] = byte(envSealed)
	seeds := [][]byte{h, append(slices.Clone(h), "payload"...), h[:15], sealed}
	for v := range uint32(5) {
		seeds = append(seeds, versioned(h, 0, v))
	}
	return seeds
}

// FuzzObjHeader checks that parseObjHeader never panics, and accepts only a header that appendObjHeader makes with a
// version that the program reads, whichever of the versions 1, 2 and 3 is that of the program.
func FuzzObjHeader(f *testing.F) {
	for _, seed := range objHeaderSeeds() {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		eachProgram(func() {
			v, err := parseObjHeader(objPath, b)
			want := false
			for w := oldestVersion(); w <= currentVersion(); w++ {
				want = want || bytes.HasPrefix(b, appendObjHeader(nil, w))
			}
			if want != (err == nil) {
				t.Fatalf("%x: %v", b, err)
			}
			if err != nil {
				checkRefusal(t, err, objPath)
			} else if !bytes.HasPrefix(b, appendObjHeader(nil, v)) {
				t.Fatalf("%x has the version %d", b, v)
			}
		})
	})
}

// signedCkp returns b as a checkpoint whose header names the length and the CRC of the bytes after it, with its own
// CRC, in a copy, or b if it is too short.
func signedCkp(b []byte) []byte {
	if len(b) < ckpHeaderSize {
		return b
	}
	c := slices.Clone(b)
	binary.LittleEndian.PutUint64(c[48:], uint64(len(c)-ckpHeaderSize))
	binary.LittleEndian.PutUint32(c[56:], crc32.Checksum(c[ckpHeaderSize:], castagnoli))
	return signed(c, 0)
}

// checkpointSeeds are the seeds of the fuzzers of parseCheckpoint.
func checkpointSeeds() [][]byte {
	h := ckpHeader{gen: 2, seq: 9, seg: 3, off: 4096, recCRC: 7}
	h1, h2 := hashOf(1), hashOf(2)
	seeds := [][]byte{
		rawCkp(h, uv(1, 0, 0, 0)),
		rawCkp(h, slices.Concat(uv(5, 2, 2, 1, 2), kv("a", "1"), kv("b", ""), uv(7, 1), kv("", "x"), uv(2),
			h1[:], []byte{byte(placeInline)}, uv(3, 80, 10), h2[:], []byte{byte(placeFile)}, uv(1<<40))),
		append(rawCkp(h, uv(1, 0, 0, 0)), 0, 0),
		rawCkp(h, uv(0, 0, 0, 0)),
	}
	for v := range uint32(5) {
		seeds = append(seeds, signed(versioned(rawCkp(h, uv(1, 0, 0, 0)), 0, v), 0))
	}
	return seeds
}

// FuzzCheckpoint checks that parseCheckpoint and decodeCheckpoint never panic, and accept only a file that
// writeCheckpoint makes of the state that they return, with the version of the program in its header, whichever of the
// versions 1, 2 and 3 is that of the program.
func FuzzCheckpoint(f *testing.F) {
	for _, seed := range checkpointSeeds() {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		eachProgram(func() {
			for _, c := range [][]byte{b, signedCkp(b)} {
				h, body, err := parseCheckpoint(ckpPath, c)
				if err != nil {
					checkRefusal(t, err, ckpPath)
					continue
				}
				if !inWindow(currentVersion(), h.version) {
					t.Fatalf("accepted the version %d in the program of %d", h.version, currentVersion())
				}
				if again := appendCkpHeader(nil, h); !bytes.Equal(again, c[:ckpHeaderSize]) {
					t.Fatalf("header encoded again\n%x, was\n%x", again, c[:ckpHeaderSize])
				}
				st, reason := decodeCheckpoint(h, body, new(owner))
				if reason != "" {
					if st != nil {
						t.Fatalf("a state with the reason %q", reason)
					}
					continue
				}
				fsys := simfs.New(simDir)
				file, err := fsys.OpenFile("checkpoint", os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
				if err != nil {
					t.Fatal(err)
				}
				if err := errors.Join(writeCheckpoint(goCodec{}, file, st, noStop), file.Close()); err != nil {
					t.Fatal(err)
				}
				// The program writes its own version, and signs the header for it.
				want := signed(versioned(c, 0, currentVersion()), 0)
				if again := fileData(t, fsys, "checkpoint"); !bytes.Equal(again, want) {
					t.Fatalf("written again\n%x, was\n%x", again, want)
				}
			}
		})
	})
}

// fuzzStore is a store that FuzzOpen damages: its files, and, by sequence number, what it has in memory after each
// commit (the tables and the objects) and the events that its log has.
type fuzzStore struct {
	fsys   *simfs.FS
	names  []string
	states []string
	events []string
}

var fuzzOptions = Options{Placement: Hybrid, Threshold: 100, SegmentBytes: 400, CheckpointBytes: -1}

// fuzzStores are the stores of FuzzOpen, by image&7, made when first used. Those of the images 4 to 7 are mixed: the
// program of version 1 made the first 5 commits, and that of version 2 made the others, so that they have files of both.
var fuzzStores [8]*fuzzStore

// addVersionSeeds adds the seeds that overwrite the version of a header with 1, 2 and 3, in the first files of the
// stores of both versions: the checkpoint, head, which has the version in both its slots, and the segments.
func addVersionSeeds(f *testing.F) {
	for image := uint8(4); image < 8; image++ {
		for _, v := range []byte{1, 2, 3} {
			for file := range uint8(10) {
				f.Add(image, file, uint8(0), uint32(8), []byte{v, 0, 0, 0})
			}
			for file := range uint8(2) {
				f.Add(image, file, uint8(0), uint32(headSlotSize+8), []byte{v, 0, 0, 0})
			}
		}
	}
}

// fuzzStoreOf returns the store of image&7, made if it is the first use. Call it before forImage: the store has to be
// made by the program of version 1.
func fuzzStoreOf(t *testing.T, image uint8) *fuzzStore {
	t.Helper()
	i := image & 7
	if fuzzStores[i] == nil {
		fuzzStores[i] = newFuzzStore(t, i&1 != 0, i&2 != 0, i&4 != 0)
	}
	return fuzzStores[i]
}

// forImage makes version 2 the version of the program if the image is mixed, and returns the function that restores it,
// which must run after every store that was opened on a copy of the image is closed.
func forImage(image uint8) (restore func()) {
	if image&4 != 0 {
		return setFormatVersion(2)
	}
	return func() {}
}

// inMemory returns the tables and the objects of db, without reading a file.
func inMemory(t *testing.T, db *DB) string {
	t.Helper()
	return dump(t, db) + "\nobjects:\n" + objectList(t, db)
}

// newFuzzStore makes a store with 8 commits of every kind of change, in several segments, and closes it. If compacted,
// a compaction after the commit 5 has written them as the base of generation 2; if mixed, the program of version 2
// makes the commits 6 to 8, in a store that the program of version 1 has closed; if noCheckpoint, the checkpoint of
// Close is removed, so that Open replays the log. The salts are those of the seed 1, so that a failing input fails
// again. It must be called while the program has its own version.
func newFuzzStore(t *testing.T, compacted, noCheckpoint, mixed bool) *fuzzStore {
	return newFuzzStoreWith(t, fuzzOptions, compacted, noCheckpoint, mixed)
}

// newFuzzStoreWith is newFuzzStore with the options o, which may name the engine that writes the store.
func newFuzzStoreWith(t *testing.T, o Options, compacted, noCheckpoint, mixed bool) *fuzzStore {
	t.Helper()
	cryptotest.SetGlobalRandom(t, 1)
	withBaseBytes(t, 300)
	fsys := simfs.New(simDir)
	db, err := Create(fsys, o)
	if err != nil {
		t.Fatal(err)
	}
	restore := func() {}
	defer func() { restore() }()
	s := &fuzzStore{states: []string{inMemory(t, db)}, events: []string{eventLines(t, db)}}
	for i := 1; i <= 8; i++ {
		if mixed && i == 6 {
			closeDB(t, db)
			restore = setFormatVersion(2)
			db = reopen(t, fsys, o)
		}
		change(t, db, i)
		s.states, s.events = append(s.states, inMemory(t, db)), append(s.events, eventLines(t, db))
		if compacted && i == 5 {
			if err := compactDB(db, Rewrite{}); err != nil {
				t.Fatal(err)
			}
		}
	}
	closeDB(t, db)
	restore()
	restore = func() {}
	if noCheckpoint {
		dropCheckpoint(t, fsys)
	}
	versions := engineVersions(fsys)
	for _, prefix := range []string{"log/", "objects/"} {
		if counts := versionCounts(versions, prefix); counts[1] == 0 || (counts[2] != 0) != mixed {
			t.Fatalf("the files of %s have the versions %v, and the store is mixed: %v", prefix, counts, mixed)
		}
	}
	s.fsys = copyFS(fsys)
	s.fsys.Walk(func(p string, _ []byte) { s.names = append(s.names, p) })
	return s
}

// isRefusal reports whether err is a CorruptError or a VersionError, or, if removed names a file that the test has
// removed, the error that names it as missing.
func isRefusal(err error, removed string) bool {
	var ce *CorruptError
	var ve *VersionError
	return errors.As(err, &ce) || errors.As(err, &ve) || removed != "" && err.Error() == simPath(removed)+": missing file"
}

// FuzzOpen damages one file of a store and opens it. Open must not panic. It refuses the store with a CorruptError or
// a VersionError (or names a missing file of the layout) and changes no file, or opens it with the tables and the
// objects after one of its commits; then a reader sees the same, the store opens again the same way, and, if Verify
// passes, the events and the data of the objects are those of that commit too.
func FuzzOpen(f *testing.F) {
	for i := range uint8(32) {
		f.Add(i, i, uint8(0), uint32(70), []byte{0xff})
		f.Add(i, i, uint8(1), uint32(100), []byte{})
		f.Add(i, i, uint8(2), uint32(0), []byte("whrm-log\x02\x00\x00\x00"))
		f.Add(i, i, uint8(3), uint32(0), make([]byte, 40))
		f.Add(i, i, uint8(4), uint32(0), []byte{})
	}
	f.Add(uint8(3), uint8(7), uint8(1), uint32(10), []byte{}) // a torn last segment, which Open removes
	addVersionSeeds(f)
	f.Fuzz(func(t *testing.T, image, file, mode uint8, off uint32, data []byte) {
		base := fuzzStoreOf(t, image)
		defer forImage(image)()
		fsys := copyFS(base.fsys)
		name := base.names[int(file)%len(base.names)]
		b := fileData(t, fsys, name)
		orig := b
		at := int(off % uint32(len(b)+1))
		removed := ""
		switch mode % 5 {
		case 0: // overwrite
			b = slices.Concat(b[:at], data, b[min(len(b), at+len(data)):])
		case 1: // cut
			b = b[:at]
		case 2: // replace
			b = data
		case 3: // append
			b = slices.Concat(b, data)
		case 4: // remove
			removed = name
		}
		damaged := removed != "" || !bytes.Equal(b, orig)
		if removed != "" {
			removeFile(t, fsys, name)
		} else {
			setFile(t, fsys, name, b)
		}
		before := fileMap(fsys)
		forReader := copyFS(fsys)
		db, err := Open(fsys, fuzzOptions)
		if err != nil {
			if !isRefusal(err, removed) || !damaged {
				t.Fatalf("Open: %v (%T), the file is damaged: %v", err, err, damaged)
			}
			checkFilesUnchanged(t, fsys, before)
			if rd, err := OpenReader(forReader, Options{}); err == nil {
				_ = rd.Close()
			} else if !isRefusal(err, removed) {
				t.Fatalf("OpenReader: %v (%T)", err, err)
			}
			return
		}
		info := db.Recovery()
		if info.Seq >= uint64(len(base.states)) {
			t.Fatalf("recovery: %+v", info)
		}
		want := base.states[info.Seq]
		if got := inMemory(t, db); got != want {
			t.Fatalf("after %s was damaged, the state at the sequence %d is\n%s\nwant\n%s", name, info.Seq, got, want)
		}
		rd, err := OpenReader(forReader, Options{})
		if err != nil {
			t.Fatalf("OpenReader: %v", err)
		}
		if got := inMemory(t, rd); got != want {
			t.Fatalf("the reader sees\n%s\nwant\n%s", got, want)
		}
		closeDB(t, rd)
		// Open does not check the records before that of a checkpoint, nor the files of the objects: Verify does.
		if err := db.Verify(context.Background()); err == nil {
			if got, err := events(db); err != nil || got != base.events[info.Seq] {
				t.Fatalf("after Verify, the events are\n%s\n%v, want\n%s", got, err, base.events[info.Seq])
			}
			checkObjects(t, db)
		} else {
			_, _ = events(db)
		}
		closeDB(t, db)
		again, err := Open(fsys, fuzzOptions)
		if err != nil {
			t.Fatalf("the second Open: %v", err)
		}
		defer func() { _ = again.Close() }()
		if got := inMemory(t, again); got != want {
			t.Fatalf("the second Open: the state is\n%s\nwant\n%s", got, want)
		}
		if info2 := again.Recovery(); info2.Seq != info.Seq || info2.TruncatedAt != -1 || info2.RemovedSegment != "" {
			t.Fatalf("the second recovery: %+v after %+v", info2, info)
		}
	})
}

// FuzzAscendAfter makes a pmap of the fields of data, which end at a comma, once by putting them in order and once with
// fromSorted, and checks that AscendAfter gives the keys with prefix that are greater than after, in order and with
// their values, also when fn stops it.
func FuzzAscendAfter(f *testing.F) {
	f.Add([]byte("a,ab,abc,abd,b,ba,c,"), "a", "ab")
	f.Add([]byte("a,ab,abc,abd,b,ba,c,"), "", "")
	f.Add([]byte("a,ab,abc,abd,b,ba,c,"), "a", "")
	f.Add([]byte(",a,,ab,"), "", "")
	f.Add([]byte("b,a,c,a,"), "b", "a")
	f.Add([]byte("a\x00,a\xff,a,"), "a", "a\x00")
	f.Add([]byte("x"), "y", "")
	f.Add([]byte(""), "", "")
	f.Fuzz(func(t *testing.T, data []byte, prefix, after string) {
		last := map[string]int{}
		var put pmap[int]
		for i, field := range bytes.Split(data, []byte(",")) {
			put = put.Put(nil, string(field), i)
			last[string(field)] = i
		}
		sorted := slices.Sorted(maps.Keys(last))
		vals := make([]int, len(sorted))
		for i, k := range sorted {
			vals[i] = last[k]
		}
		built, err := fromSorted(nil, sorted, vals)
		if err != nil {
			t.Fatal(err)
		}
		want := afterWant(sorted, prefix, after)
		limit := (len(prefix) + len(after) + len(data)) % 4
		for name, m := range map[string]pmap[int]{"put": put, "fromSorted": built} {
			var got []string
			m.AscendAfter(prefix, after, func(k string, v int) bool {
				if v != last[k] {
					t.Fatalf("%s: key %q has the value %d, want %d", name, k, v, last[k])
				}
				got = append(got, k)
				return true
			})
			if !slices.Equal(got, want) {
				t.Fatalf("%s: prefix %q after %q: %q, want %q", name, prefix, after, got, want)
			}
			if limit > 0 {
				if got, first := afterGot(m, prefix, after, limit), want[:min(limit, len(want))]; !slices.Equal(got, first) {
					t.Fatalf("%s: prefix %q after %q stopped after %d: %q, want %q", name, prefix, after, limit, got, first)
				}
			}
			// AscendAfter after "" is Ascend without the empty key.
			var all []string
			m.Ascend(prefix, func(k string, _ int) bool {
				all = append(all, k)
				return true
			})
			if len(all) > 0 && all[0] == "" {
				all = all[1:]
			}
			if got := afterGot(m, prefix, "", 0); !slices.Equal(got, all) {
				t.Fatalf("%s: prefix %q: AscendAfter after the empty key %q, Ascend without it %q", name, prefix, got, all)
			}
		}
	})
}
