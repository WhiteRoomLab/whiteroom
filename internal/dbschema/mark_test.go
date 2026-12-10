package dbschema

import (
	"bytes"
	"encoding/hex"
	"math"
	"strings"
	"testing"
	"time"
)

// markTestTime is a time that the tests of the marks and of the records use.
var markTestTime = time.Date(2026, 11, 15, 10, 20, 30, 123456789, time.UTC)

func TestMark(t *testing.T) {
	utc := time.UTC
	for _, c := range []struct {
		name string
		t    time.Time
	}{
		{"now", time.Now()},
		{"2026", time.Date(2026, 11, 15, 10, 20, 30, 123456789, utc)},
		{"the epoch", time.Unix(0, 0)},
		{"a nanosecond after the epoch", time.Unix(0, 1)},
		{"a nanosecond before the epoch", time.Unix(0, -1)},
		{"1969", time.Date(1969, 12, 31, 23, 59, 59, 999999999, utc)},
		{"1900", time.Date(1900, 1, 1, 0, 0, 0, 1, utc)},
		{"the year 1", time.Time{}},
		{"the year 9999", time.Date(9999, 12, 31, 23, 59, 59, 999999999, utc)},
		{"a time of another zone", time.Date(2026, 1, 2, 3, 4, 5, 6, time.FixedZone("x", -9*3600))},
		{"the largest nanoseconds", time.Unix(1, 999999999)},
		{"a second before the epoch", time.Unix(-1, 999999999)},
	} {
		b := AppendMark(nil, c.t)
		if len(b) != MarkSize || b[0] != DaemonEvent || b[1] != MarkKind {
			t.Errorf("%s: the mark is %x", c.name, b)
		}
		got, ok := ParseMark(b)
		if !ok || !got.Equal(c.t) || got.Location() != time.UTC || got.Nanosecond() != c.t.Nanosecond() {
			t.Errorf("%s: ParseMark = %v, %v, want %v in UTC", c.name, got, ok, c.t)
		}
		if !IsDaemonEvent(b) {
			t.Errorf("%s: the mark is not an event of the daemon", c.name)
		}
		if again := AppendMark(nil, got); !bytes.Equal(again, b) {
			t.Errorf("%s: the mark is %x when written again, was %x", c.name, again, b)
		}
	}

	if got, want := AppendMark(nil, time.Unix(0x0102030405, 0x0A0B0C0D)), []byte{0, 1, 0, 0, 0, 1, 2, 3, 4, 5, 0x0A, 0x0B, 0x0C, 0x0D}; !bytes.Equal(got, want) {
		t.Errorf("the layout: %x, want %x", got, want)
	}
	if got, want := AppendMark(nil, time.Unix(-2, 3)), []byte{0, 1, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFE, 0, 0, 0, 3}; !bytes.Equal(got, want) {
		t.Errorf("a time before 1970: %x, want %x", got, want)
	}
	if got := AppendMark([]byte("xy"), time.Unix(1, 2)); string(got[:2]) != "xy" || len(got) != 2+MarkSize || !IsDaemonEvent(got[2:]) {
		t.Errorf("AppendMark does not keep dst: %x", got)
	}

	good := AppendMark(nil, time.Unix(1, 2))
	if _, ok := ParseMark(good); !ok {
		t.Fatal("the mark of a test is not read")
	}
	badNanos := func(n uint32) []byte {
		b := bytes.Clone(good)
		b[10], b[11], b[12], b[13] = byte(n>>24), byte(n>>16), byte(n>>8), byte(n)
		return b
	}
	for name, b := range map[string][]byte{
		"nil":                     nil,
		"empty":                   {},
		"13 bytes":                good[:13],
		"15 bytes":                append(bytes.Clone(good), 0),
		"the first byte 1":        append([]byte{1}, good[1:]...),
		"the first byte '{'":      append([]byte{'{'}, good[1:]...),
		"the kind 0":              append([]byte{0, 0}, good[2:]...),
		"the kind 2":              append([]byte{0, 2}, good[2:]...),
		"1e9 nanoseconds":         badNanos(1e9),
		"1e9+1 nanoseconds":       badNanos(1e9 + 1),
		"all nanoseconds":         badNanos(math.MaxUint32),
		"an audit record":         []byte(`{"n":1,"a":"x"}`),
		"a mark and a record":     append(bytes.Clone(good), `{"n":1}`...),
		"two marks":               append(bytes.Clone(good), good...),
		"a mark with a prefix":    append([]byte{'x'}, good...),
		"the size of a mark of x": bytes.Repeat([]byte{'x'}, MarkSize),
	} {
		if got, ok := ParseMark(b); ok {
			t.Errorf("%s: ParseMark = %v", name, got)
		}
	}
	if _, ok := ParseMark(badNanos(999999999)); !ok {
		t.Error("999999999 nanoseconds are refused")
	}

	// A mark of any seconds is read, and written as it was.
	for _, sec := range []int64{math.MaxInt64, math.MinInt64, 1 << 40, -1 << 40} {
		b := AppendMark(nil, time.Unix(sec, 5))
		if got, ok := ParseMark(b); !ok || !bytes.Equal(AppendMark(nil, got), b) {
			t.Errorf("%d seconds: %v, %v", sec, got, ok)
		}
	}

	for _, c := range []struct {
		b    []byte
		want bool
	}{
		{nil, false}, {[]byte{}, false}, {[]byte{0}, true}, {[]byte{0, 1}, true}, {[]byte("{}"), false},
		{[]byte(`{"n":1}`), false}, {[]byte{1}, false}, {[]byte{0xFF}, false}, {good, true},
	} {
		if got := IsDaemonEvent(c.b); got != c.want {
			t.Errorf("IsDaemonEvent(%q) = %v, want %v", c.b, got, c.want)
		}
	}
}

func TestDaemonEvents(t *testing.T) {
	var prev, hash [32]byte
	for i := range prev {
		prev[i], hash[i] = byte(i+1), byte(0xF0-i)
	}
	cutoff := time.Date(2025, 11, 23, 10, 20, 30, 123456789, time.UTC)

	if DeletedSize != 55 || AcceptedSize != 43 || HoleSize != 51 || GapSize != 51 || DeletedKind != 2 || AcceptedKind != 3 ||
		HoleKind != 4 || GapKind != 5 {
		t.Errorf("the sizes are %d, %d, %d and %d, the kinds %d, %d, %d and %d", DeletedSize, AcceptedSize, HoleSize, GapSize,
			DeletedKind, AcceptedKind, HoleKind, GapKind)
	}
	for log, code := range map[string]byte{LogLogin: 1, LogActivity: 2} {
		d := Deleted{Log: log, First: 0x0102030405060708, Prev: prev, Cutoff: cutoff}
		b := AppendDeleted(nil, d)
		want := append(append([]byte{0, 2, code, 1, 2, 3, 4, 5, 6, 7, 8}, prev[:]...), appendTime(nil, cutoff)...)
		if !bytes.Equal(b, want) || len(b) != DeletedSize || !IsDaemonEvent(b) || !ValidEvent(b) {
			t.Errorf("the deletion event of %s is %x, want %x", log, b, want)
		}
		if got, ok := ParseDeleted(b); !ok || got.Log != log || got.First != d.First || got.Prev != prev || !got.Cutoff.Equal(cutoff) || got.Cutoff.Location() != time.UTC {
			t.Errorf("ParseDeleted = %+v, %v, want %+v", got, ok, d)
		}
		if _, ok := ParseMark(b); ok {
			t.Error("a deletion event is read as a mark")
		}
		if _, ok := ParseAccepted(b); ok {
			t.Error("a deletion event is read as an acceptance")
		}
		if got := AppendDeleted([]byte("xy"), d); string(got[:2]) != "xy" || !bytes.Equal(got[2:], b) {
			t.Errorf("AppendDeleted does not keep dst: %x", got)
		}

		a := Accepted{Log: log, N: 0x0102030405060708, Hash: hash}
		b = AppendAccepted(nil, a)
		want = append([]byte{0, 3, code, 1, 2, 3, 4, 5, 6, 7, 8}, hash[:]...)
		if !bytes.Equal(b, want) || len(b) != AcceptedSize || !IsDaemonEvent(b) || !ValidEvent(b) {
			t.Errorf("the acceptance event of %s is %x, want %x", log, b, want)
		}
		if got, ok := ParseAccepted(b); !ok || got != a {
			t.Errorf("ParseAccepted = %+v, %v, want %+v", got, ok, a)
		}
		if _, ok := ParseMark(b); ok {
			t.Error("an acceptance event is read as a mark")
		}
		if _, ok := ParseDeleted(b); ok {
			t.Error("an acceptance event is read as a deletion")
		}
		if got := AppendAccepted([]byte("xy"), a); string(got[:2]) != "xy" || !bytes.Equal(got[2:], b) {
			t.Errorf("AppendAccepted does not keep dst: %x", got)
		}

		h := Hole{Log: log, First: 0x0102030405060708, Last: 0x1112131415161718, Hash: hash}
		b = AppendHole(nil, h)
		want = append([]byte{0, 4, code, 1, 2, 3, 4, 5, 6, 7, 8, 0x11, 0x12, 0x13, 0x14, 0x15, 0x16, 0x17, 0x18}, hash[:]...)
		if !bytes.Equal(b, want) || len(b) != HoleSize || !IsDaemonEvent(b) || !ValidEvent(b) {
			t.Errorf("the hole event of %s is %x, want %x", log, b, want)
		}
		if got, ok := ParseHole(b); !ok || got != h {
			t.Errorf("ParseHole = %+v, %v, want %+v", got, ok, h)
		}
		if _, ok := ParseMark(b); ok {
			t.Error("a hole event is read as a mark")
		}
		if _, ok := ParseDeleted(b); ok {
			t.Error("a hole event is read as a deletion")
		}
		if _, ok := ParseAccepted(b); ok {
			t.Error("a hole event is read as an acceptance")
		}
		if got := AppendHole([]byte("xy"), h); string(got[:2]) != "xy" || !bytes.Equal(got[2:], b) {
			t.Errorf("AppendHole does not keep dst: %x", got)
		}

		g := Hole{Log: log, First: 0x0102030405060708, Last: 0x1112131415161718, Hash: hash}
		gb := AppendGap(nil, g)
		want = append([]byte{0, 5, code, 1, 2, 3, 4, 5, 6, 7, 8, 0x11, 0x12, 0x13, 0x14, 0x15, 0x16, 0x17, 0x18}, hash[:]...)
		if !bytes.Equal(gb, want) || len(gb) != GapSize || !IsDaemonEvent(gb) || !ValidEvent(gb) {
			t.Errorf("the gap event of %s is %x, want %x", log, gb, want)
		}
		if got, ok := ParseGap(gb); !ok || got != g {
			t.Errorf("ParseGap = %+v, %v, want %+v", got, ok, g)
		}
		// A gap and a hole of the same fields differ in the kind alone, and no parser reads the other's.
		if !bytes.Equal(gb[2:], b[2:]) || gb[1] != GapKind || b[1] != HoleKind {
			t.Errorf("the gap event %x and the hole event %x differ in more than the kind", gb, b)
		}
		if got, ok := ParseHole(gb); ok {
			t.Errorf("ParseHole(a gap event) = %+v", got)
		}
		if got, ok := ParseGap(b); ok {
			t.Errorf("ParseGap(a hole event) = %+v", got)
		}
		if _, ok := ParseMark(gb); ok {
			t.Error("a gap event is read as a mark")
		}
		if _, ok := ParseDeleted(gb); ok {
			t.Error("a gap event is read as a deletion")
		}
		if _, ok := ParseAccepted(gb); ok {
			t.Error("a gap event is read as an acceptance")
		}
		if got := AppendGap([]byte("xy"), g); string(got[:2]) != "xy" || !bytes.Equal(got[2:], gb) {
			t.Errorf("AppendGap does not keep dst: %x", got)
		}
	}
	const goldenGapEvent = "0005" + "01" + "0000000000000002" + "0000000000000009" +
		"f0efeeedecebeae9e8e7e6e5e4e3e2e1e0dfdedddcdbdad9d8d7d6d5d4d3d2d1"
	if got := AppendGap(nil, Hole{Log: LogLogin, First: 2, Last: 9, Hash: hash}); hex.EncodeToString(got) != goldenGapEvent {
		t.Errorf("the gap event is %x, want %s", got, goldenGapEvent)
	}
	const goldenHoleEvent = "0004" + "02" + "0000000000000003" + "0000000000000004" +
		"f0efeeedecebeae9e8e7e6e5e4e3e2e1e0dfdedddcdbdad9d8d7d6d5d4d3d2d1"
	if got := AppendHole(nil, Hole{Log: LogActivity, First: 3, Last: 4, Hash: hash}); hex.EncodeToString(got) != goldenHoleEvent {
		t.Errorf("the hole event is %x, want %s", got, goldenHoleEvent)
	}

	goodDeleted := AppendDeleted(nil, Deleted{Log: LogLogin, First: 2, Prev: prev, Cutoff: cutoff})
	goodAccepted := AppendAccepted(nil, Accepted{Log: LogLogin, N: 1, Hash: hash})
	goodHole := AppendHole(nil, Hole{Log: LogLogin, First: 2, Last: 2, Hash: hash})
	goodGap := AppendGap(nil, Hole{Log: LogLogin, First: 2, Last: 2, Hash: hash})
	goodMark := AppendMark(nil, cutoff)
	with := func(b []byte, i int, v byte) []byte {
		b = bytes.Clone(b)
		b[i] = v
		return b
	}
	nanos := func(b []byte, n uint32) []byte {
		b = bytes.Clone(b)
		for i := range 4 {
			b[len(b)-1-i] = byte(n >> (8 * i))
		}
		return b
	}
	number := func(b []byte, n uint64) []byte {
		b = bytes.Clone(b)
		for i := range 8 {
			b[10-i] = byte(n >> (8 * i))
		}
		return b
	}
	for _, b := range [][]byte{goodMark, goodDeleted, goodAccepted, goodHole, goodGap, nanos(goodDeleted, 999999999), number(goodDeleted, 2),
		number(goodAccepted, math.MaxUint64), AppendHole(nil, Hole{Log: LogActivity, First: 1, Last: math.MaxUint64}),
		AppendGap(nil, Hole{Log: LogActivity, First: 1, Last: math.MaxUint64})} {
		if !ValidEvent(b) {
			t.Errorf("ValidEvent(%x) is false", b)
		}
	}

	// What none of the four parsers reads, and ValidEvent refuses.
	for name, b := range map[string][]byte{
		"nil":                     nil,
		"the byte of the daemon":  {0},
		"a kind and nothing else": {0, 2},
		"the kind 6":              {0, 6, 1, 0, 0, 0, 0, 0, 0, 0, 2},
		"the kind 6 of a gap":     with(goodGap, 1, 6),
		"the kind 4 of 11 bytes":  {0, 4, 1, 0, 0, 0, 0, 0, 0, 0, 2},
		"the kind 5 of 11 bytes":  {0, 5, 1, 0, 0, 0, 0, 0, 0, 0, 2},
		"a hole of 50 bytes":      goodHole[:50],
		"a hole of 52 bytes":      append(bytes.Clone(goodHole), 0),
		"a hole and a mark":       append(bytes.Clone(goodHole), goodMark...),
		"a gap of 50 bytes":       goodGap[:50],
		"a gap of 52 bytes":       append(bytes.Clone(goodGap), 0),
		"a gap and a mark":        append(bytes.Clone(goodGap), goodMark...),
		"the kind 0":              {0, 0},
		"the kind 255":            {0, 255},
		"a record":                []byte(`{"log":"login","n":1}`),
		"the first byte 1":        {1, 1},
		"a mark of 13 bytes":      goodMark[:13],
		"a mark of 15 bytes":      append(bytes.Clone(goodMark), 0),
		"a mark of 1e9 nanos":     nanos(goodMark, 1e9),
		"a mark with the kind 4":  with(goodMark, 1, 4),
		"a mark with the kind 5":  with(goodMark, 1, 5),
		"a mark with the kind 6":  with(goodMark, 1, 6),
	} {
		if ValidEvent(b) {
			t.Errorf("%s: ValidEvent is true for %x", name, b)
		}
	}
	for name, b := range map[string][]byte{
		"nil":                        nil,
		"54 bytes":                   goodDeleted[:54],
		"56 bytes":                   append(bytes.Clone(goodDeleted), 0),
		"a deletion and a mark":      append(bytes.Clone(goodDeleted), goodMark...),
		"with a prefix":              append([]byte{'x'}, goodDeleted...),
		"the log 0":                  with(goodDeleted, 2, 0),
		"the log 3":                  with(goodDeleted, 2, 3),
		"the log 255":                with(goodDeleted, 2, 255),
		"1e9 nanoseconds":            nanos(goodDeleted, 1e9),
		"all nanoseconds":            nanos(goodDeleted, math.MaxUint32),
		"the first record 0":         number(goodDeleted, 0),
		"the first record 1":         number(goodDeleted, 1),
		"the kind of a mark":         with(goodDeleted, 1, MarkKind),
		"the kind of an acceptance":  with(goodDeleted, 1, AcceptedKind),
		"the kind of a hole":         with(goodDeleted, 1, HoleKind),
		"the kind of a gap":          with(goodDeleted, 1, GapKind),
		"the first byte 1":           with(goodDeleted, 0, 1),
		"a mark of the size of one":  bytes.Repeat([]byte{'x'}, DeletedSize),
		"an acceptance of this size": append(bytes.Clone(goodAccepted), make([]byte, DeletedSize-AcceptedSize)...),
	} {
		if got, ok := ParseDeleted(b); ok {
			t.Errorf("%s: ParseDeleted = %+v", name, got)
		}
		if ValidEvent(b) && !bytes.Equal(b, goodMark) {
			t.Errorf("%s: ValidEvent is true", name)
		}
	}
	for name, b := range map[string][]byte{
		"nil":                       nil,
		"42 bytes":                  goodAccepted[:42],
		"44 bytes":                  append(bytes.Clone(goodAccepted), 0),
		"with a prefix":             append([]byte{'x'}, goodAccepted...),
		"the log 0":                 with(goodAccepted, 2, 0),
		"the log 3":                 with(goodAccepted, 2, 3),
		"record 0":                  number(goodAccepted, 0),
		"the kind of a deletion":    with(goodAccepted, 1, DeletedKind),
		"the kind of a hole":        with(goodAccepted, 1, HoleKind),
		"the kind of a gap":         with(goodAccepted, 1, GapKind),
		"the kind of a mark":        with(goodAccepted, 1, MarkKind),
		"the first byte 1":          with(goodAccepted, 0, 1),
		"a deletion of this size":   goodDeleted[:AcceptedSize],
		"a string of x of its size": bytes.Repeat([]byte{'x'}, AcceptedSize),
	} {
		if got, ok := ParseAccepted(b); ok {
			t.Errorf("%s: ParseAccepted = %+v", name, got)
		}
	}
	holeFirst := func(b []byte, n uint64) []byte {
		b = bytes.Clone(b)
		for i := range 8 {
			b[10-i] = byte(n >> (8 * i))
		}
		return b
	}
	holeLast := func(b []byte, n uint64) []byte {
		b = bytes.Clone(b)
		for i := range 8 {
			b[18-i] = byte(n >> (8 * i))
		}
		return b
	}
	for name, b := range map[string][]byte{
		"nil":                         nil,
		"50 bytes":                    goodHole[:50],
		"52 bytes":                    append(bytes.Clone(goodHole), 0),
		"with a prefix":               append([]byte{'x'}, goodHole...),
		"the log 0":                   with(goodHole, 2, 0),
		"the log 3":                   with(goodHole, 2, 3),
		"the log 255":                 with(goodHole, 2, 255),
		"the first record 0":          holeFirst(goodHole, 0),
		"the last record under first": holeLast(goodHole, 1),
		"the last record 0":           holeLast(goodHole, 0),
		"the kind of a deletion":      with(goodHole, 1, DeletedKind),
		"the kind of an acceptance":   with(goodHole, 1, AcceptedKind),
		"the kind of a mark":          with(goodHole, 1, MarkKind),
		"the kind of a gap":           with(goodHole, 1, GapKind),
		"the first byte 1":            with(goodHole, 0, 1),
		"an acceptance of this size":  append(bytes.Clone(goodAccepted), make([]byte, HoleSize-AcceptedSize)...),
		"a deletion of this size":     goodDeleted[:HoleSize],
		"a string of x of its size":   bytes.Repeat([]byte{'x'}, HoleSize),
	} {
		if got, ok := ParseHole(b); ok {
			t.Errorf("%s: ParseHole = %+v", name, got)
		}
	}
	// A hole is no deletion or acceptance, however it is padded or cut to their sizes.
	for _, b := range [][]byte{goodHole, append(bytes.Clone(goodHole), make([]byte, DeletedSize-HoleSize)...), goodHole[:AcceptedSize]} {
		if got, ok := ParseDeleted(b); ok {
			t.Errorf("ParseDeleted(a hole of %d bytes) = %+v", len(b), got)
		}
		if got, ok := ParseAccepted(b); ok {
			t.Errorf("ParseAccepted(a hole of %d bytes) = %+v", len(b), got)
		}
	}
	if got, ok := ParseHole(holeLast(holeFirst(goodHole, 7), 7)); !ok || got.First != 7 || got.Last != 7 {
		t.Errorf("a hole of the record 7: %+v, %v", got, ok)
	}
	if got := AppendHole(nil, Hole{Log: "other", First: 2, Last: 2}); got[2] != 0 || ValidEvent(got) {
		t.Errorf("a hole of a log that does not exist: %x", got)
	}
	if got := AppendDeleted(nil, Deleted{Log: "other", First: 2}); got[2] != 0 || ValidEvent(got) {
		t.Errorf("a deletion of a log that does not exist: %x", got)
	}
	if got := AppendAccepted(nil, Accepted{N: 1}); got[2] != 0 || ValidEvent(got) {
		t.Errorf("an acceptance of no log: %x", got)
	}
}

// TestGoldenMark pins the bytes of the mark of a commit.
func TestGoldenMark(t *testing.T) {
	mark := time.Unix(0x0102030405, 0x0a0b0c0d).UTC()
	want, err := hex.DecodeString(strings.NewReplacer(" ", "").Replace("00 01 0000000102030405 0a0b0c0d"))
	if err != nil {
		t.Fatal(err)
	}
	if got := AppendMark(nil, mark); !bytes.Equal(got, want) {
		t.Errorf("the mark is %x, want %x", got, want)
	}
	if got, ok := ParseMark(want); !ok || !got.Equal(mark) {
		t.Errorf("ParseMark = %v, %v, want %v", got, ok, mark)
	}
}
