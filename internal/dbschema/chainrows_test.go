package dbschema

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestChainRows(t *testing.T) {
	var prev, hash [32]byte
	for i := range prev {
		prev[i], hash[i] = byte(i+1), byte(0xF0-i)
	}
	at := time.Date(2026, 11, 23, 10, 20, 30, 123456789, time.UTC)
	atBytes := appendTime(nil, at)
	if want := []byte{0, 0, 0, 0, byte(at.Unix() >> 24), byte(at.Unix() >> 16), byte(at.Unix() >> 8), byte(at.Unix()), 0x07, 0x5B, 0xCD, 0x15}; !bytes.Equal(atBytes, want) {
		t.Fatalf("the bytes of the time are %x, want %x", atBytes, want)
	}

	if ChainStartSize != 52 || ChainBreakSize != 44 || ChainHoleSize != 52 {
		t.Errorf("the sizes are %d, %d and %d, want 52, 44 and 52", ChainStartSize, ChainBreakSize, ChainHoleSize)
	}
	start := ChainStart{First: 0x0102030405060708, Prev: prev, At: at}
	b := AppendChainStart(nil, start)
	want := append(append([]byte{1, 2, 3, 4, 5, 6, 7, 8}, prev[:]...), atBytes...)
	if !bytes.Equal(b, want) || len(b) != ChainStartSize {
		t.Errorf("the value of a chain start is %x, want %x", b, want)
	}
	if got, ok := ParseChainStart(b); !ok || got.First != start.First || got.Prev != prev || !got.At.Equal(at) || got.At.Location() != time.UTC {
		t.Errorf("ParseChainStart = %+v, %v, want %+v", got, ok, start)
	}
	if got := AppendChainStart([]byte("xy"), start); string(got[:2]) != "xy" || !bytes.Equal(got[2:], b) {
		t.Errorf("AppendChainStart does not keep dst: %x", got)
	}

	brk := ChainBreak{Hash: hash, At: at}
	b = AppendChainBreak(nil, brk)
	want = append(bytes.Clone(hash[:]), atBytes...)
	if !bytes.Equal(b, want) || len(b) != ChainBreakSize {
		t.Errorf("the value of a break is %x, want %x", b, want)
	}
	if got, ok := ParseChainBreak(b); !ok || got.Hash != hash || !got.At.Equal(at) || got.At.Location() != time.UTC {
		t.Errorf("ParseChainBreak = %+v, %v, want %+v", got, ok, brk)
	}
	if got := AppendChainBreak([]byte("xy"), brk); string(got[:2]) != "xy" || !bytes.Equal(got[2:], b) {
		t.Errorf("AppendChainBreak does not keep dst: %x", got)
	}

	// A time of any seconds is read, and written as it was.
	for _, sec := range []int64{math.MaxInt64, math.MinInt64, 1 << 40, -1 << 40, 0, -1} {
		c := ChainStart{First: 2, At: time.Unix(sec, 5)}
		if got, ok := ParseChainStart(AppendChainStart(nil, c)); !ok || !bytes.Equal(AppendChainStart(nil, got), AppendChainStart(nil, c)) {
			t.Errorf("a start at %d seconds: %v, %v", sec, got, ok)
		}
		k := ChainBreak{At: time.Unix(sec, 5)}
		if got, ok := ParseChainBreak(AppendChainBreak(nil, k)); !ok || !bytes.Equal(AppendChainBreak(nil, got), AppendChainBreak(nil, k)) {
			t.Errorf("a break at %d seconds: %v, %v", sec, got, ok)
		}
	}

	good, goodBreak := AppendChainStart(nil, start), AppendChainBreak(nil, brk)
	withNanos := func(b []byte, n uint32) []byte {
		b = bytes.Clone(b)
		for i := range 4 {
			b[len(b)-1-i] = byte(n >> (8 * i))
		}
		return b
	}
	withFirst := func(n uint64) []byte {
		b := bytes.Clone(good)
		for i := range 8 {
			b[7-i] = byte(n >> (8 * i))
		}
		return b
	}
	for name, b := range map[string][]byte{
		"nil":                  nil,
		"empty":                {},
		"51 bytes":             good[:51],
		"53 bytes":             append(bytes.Clone(good), 0),
		"two rows":             append(bytes.Clone(good), good...),
		"the value of a break": goodBreak,
		"1e9 nanoseconds":      withNanos(good, 1e9),
		"all nanoseconds":      withNanos(good, math.MaxUint32),
		"First 0":              withFirst(0),
		"First 1":              withFirst(1),
	} {
		if got, ok := ParseChainStart(b); ok {
			t.Errorf("%s: ParseChainStart = %+v", name, got)
		}
	}
	if got, ok := ParseChainStart(withFirst(2)); !ok || got.First != 2 {
		t.Errorf("First 2: ParseChainStart = %+v, %v", got, ok)
	}
	if got, ok := ParseChainStart(withFirst(math.MaxUint64)); !ok || got.First != math.MaxUint64 {
		t.Errorf("the largest First: ParseChainStart = %+v, %v", got, ok)
	}
	if _, ok := ParseChainStart(withNanos(good, 999999999)); !ok {
		t.Error("999999999 nanoseconds are refused")
	}
	for name, b := range map[string][]byte{
		"nil":                  nil,
		"43 bytes":             goodBreak[:43],
		"45 bytes":             append(bytes.Clone(goodBreak), 0),
		"the value of a start": good,
		"1e9 nanoseconds":      withNanos(goodBreak, 1e9),
		"all nanoseconds":      withNanos(goodBreak, math.MaxUint32),
	} {
		if got, ok := ParseChainBreak(b); ok {
			t.Errorf("%s: ParseChainBreak = %+v", name, got)
		}
	}
	if _, ok := ParseChainBreak(withNanos(goodBreak, 999999999)); !ok {
		t.Error("999999999 nanoseconds are refused")
	}

	// The value of a hole: Last, Hash and the time. The row has First in its key.
	hole := ChainHole{First: 3, Last: 0x0102030405060708, Hash: hash, At: at}
	b = AppendChainHole(nil, hole)
	want = append(append([]byte{1, 2, 3, 4, 5, 6, 7, 8}, hash[:]...), atBytes...)
	if !bytes.Equal(b, want) || len(b) != ChainHoleSize {
		t.Errorf("the value of a hole is %x, want %x", b, want)
	}
	const goldenHole = "0000000000000009" + "f0efeeedecebeae9e8e7e6e5e4e3e2e1e0dfdedddcdbdad9d8d7d6d5d4d3d2d1" + "000000006b04136e075bcd15"
	if got := AppendChainHole(nil, ChainHole{First: 9, Last: 9, Hash: hash, At: at}); hex.EncodeToString(got) != goldenHole {
		t.Errorf("the value of a hole is %x, want %s", got, goldenHole)
	}
	if got, ok := ParseChainHole(3, b); !ok || got != (ChainHole{First: 3, Last: hole.Last, Hash: hash, At: got.At}) || !got.At.Equal(at) || got.At.Location() != time.UTC {
		t.Errorf("ParseChainHole = %+v, %v, want %+v", got, ok, hole)
	}
	if got := AppendChainHole([]byte("xy"), hole); string(got[:2]) != "xy" || !bytes.Equal(got[2:], b) {
		t.Errorf("AppendChainHole does not keep dst: %x", got)
	}
	// A hole of one record, and the largest.
	if got, ok := ParseChainHole(7, AppendChainHole(nil, ChainHole{Last: 7, At: at})); !ok || got.First != 7 || got.Last != 7 {
		t.Errorf("a hole of one record: %+v, %v", got, ok)
	}
	if got, ok := ParseChainHole(1, AppendChainHole(nil, ChainHole{Last: math.MaxUint64, At: at})); !ok || got.Last != math.MaxUint64 {
		t.Errorf("the largest hole: %+v, %v", got, ok)
	}
	goodHole := AppendChainHole(nil, ChainHole{Last: 9, Hash: hash, At: at})
	for name, c := range map[string]struct {
		first uint64
		b     []byte
	}{
		"nil":                       {3, nil},
		"51 bytes":                  {3, goodHole[:51]},
		"53 bytes":                  {3, append(bytes.Clone(goodHole), 0)},
		"two rows":                  {3, append(bytes.Clone(goodHole), goodHole...)},
		"the value of a break":      {3, goodBreak},
		"1e9 nanoseconds":           {3, withNanos(goodHole, 1e9)},
		"all nanoseconds":           {3, withNanos(goodHole, math.MaxUint32)},
		"First 0":                   {0, goodHole},
		"Last under First":          {10, goodHole},
		"Last 0":                    {3, AppendChainHole(nil, ChainHole{Last: 0, Hash: hash, At: at})},
		"the largest First, Last 9": {math.MaxUint64, goodHole},
	} {
		if got, ok := ParseChainHole(c.first, c.b); ok {
			t.Errorf("%s: ParseChainHole = %+v", name, got)
		}
	}
	if _, ok := ParseChainHole(9, goodHole); !ok {
		t.Error("First 9, Last 9 is refused")
	}
	if _, ok := ParseChainHole(3, withNanos(goodHole, 999999999)); !ok {
		t.Error("999999999 nanoseconds are refused")
	}
	// The value of a hole has the size and the layout of that of a chain start: the keys tell them apart. It is no break.
	if _, ok := ParseChainBreak(goodHole); ok {
		t.Error("the value of a hole is read as a break")
	}
	// The value of an accepted gap is that of a hole, with the first record of the key of the gap.
	gapKey := ChainGapKey(LogActivity, 4)
	if _, first, ok := ParseChainGapKey(gapKey); !ok || first != 4 {
		t.Fatalf("ParseChainGapKey(%q) = %d, %v", gapKey, first, ok)
	}
	gap := ChainHole{First: 4, Last: 6, Hash: hash, At: at}
	if got, ok := ParseChainHole(4, AppendChainHole(nil, gap)); !ok || got != (ChainHole{First: 4, Last: 6, Hash: hash, At: got.At}) || !got.At.Equal(at) {
		t.Errorf("the value of a gap is read as %+v, %v, want %+v", got, ok, gap)
	}
}

func TestChainKeys(t *testing.T) {
	if got := ChainStartKey(LogLogin); string(got) != "login" {
		t.Errorf("ChainStartKey = %q", got)
	}
	if got, want := ChainBreakKey(LogActivity, 0x0102030405060708), []byte("activity\x00\x01\x02\x03\x04\x05\x06\x07\x08"); !bytes.Equal(got, want) {
		t.Errorf("ChainBreakKey = %q, want %q", got, want)
	}
	if got := ChainBreakPrefix(LogLogin); string(got) != "login\x00" {
		t.Errorf("ChainBreakPrefix = %q", got)
	}
	for _, c := range []struct {
		log string
		n   uint64
	}{{LogLogin, 1}, {LogActivity, math.MaxUint64}, {LogLogin, 0}, {"x", 7}} {
		key := ChainBreakKey(c.log, c.n)
		// The key of a start is no prefix of the keys of the breaks, and the prefix of the breaks no key of a start.
		if !bytes.HasPrefix(key, ChainBreakPrefix(c.log)) || bytes.HasPrefix(ChainStartKey(c.log), ChainBreakPrefix(c.log)) {
			t.Errorf("%q: the key %q and the prefixes", c.log, key)
		}
		if log, n, ok := ParseChainBreakKey(key); !ok || log != c.log || n != c.n {
			t.Errorf("ParseChainBreakKey(%q) = %q, %d, %v", key, log, n, ok)
		}
	}
	if got, want := ChainHoleKey(LogActivity, 0x0102030405060708), []byte("activity\x01\x01\x02\x03\x04\x05\x06\x07\x08"); !bytes.Equal(got, want) {
		t.Errorf("ChainHoleKey = %q, want %q", got, want)
	}
	if got := ChainHolePrefix(LogLogin); string(got) != "login\x01" {
		t.Errorf("ChainHolePrefix = %q", got)
	}
	for _, c := range []struct {
		log   string
		first uint64
	}{{LogLogin, 1}, {LogActivity, math.MaxUint64}, {"x", 7}} {
		key := ChainHoleKey(c.log, c.first)
		// The prefixes of the holes and of the breaks, and the key of a start, are none a prefix of the keys of another.
		if !bytes.HasPrefix(key, ChainHolePrefix(c.log)) || bytes.HasPrefix(key, ChainBreakPrefix(c.log)) ||
			bytes.HasPrefix(ChainBreakKey(c.log, c.first), ChainHolePrefix(c.log)) || bytes.HasPrefix(ChainStartKey(c.log), ChainHolePrefix(c.log)) {
			t.Errorf("%q: the key %q and the prefixes", c.log, key)
		}
		if log, first, ok := ParseChainHoleKey(key); !ok || log != c.log || first != c.first {
			t.Errorf("ParseChainHoleKey(%q) = %q, %d, %v", key, log, first, ok)
		}
		// A key of a hole is no key of a break, and a key of a break is no key of a hole.
		if log, n, ok := ParseChainBreakKey(key); ok {
			t.Errorf("ParseChainBreakKey(%q) = %q, %d", key, log, n)
		}
		if log, first, ok := ParseChainHoleKey(ChainBreakKey(c.log, c.first)); ok {
			t.Errorf("ParseChainHoleKey(a break) = %q, %d", log, first)
		}
	}
	if got, want := ChainGapKey(LogActivity, 0x0102030405060708), []byte("activity\x02\x01\x02\x03\x04\x05\x06\x07\x08"); !bytes.Equal(got, want) {
		t.Errorf("ChainGapKey = %q, want %q", got, want)
	}
	if got, want := ChainGapKey(LogLogin, 3), []byte("login\x02\x00\x00\x00\x00\x00\x00\x00\x03"); !bytes.Equal(got, want) {
		t.Errorf("ChainGapKey = %q, want %q", got, want)
	}
	if got := ChainGapPrefix(LogLogin); string(got) != "login\x02" {
		t.Errorf("ChainGapPrefix = %q", got)
	}
	for _, c := range []struct {
		log   string
		first uint64
	}{{LogLogin, 1}, {LogActivity, math.MaxUint64}, {"x", 7}} {
		key := ChainGapKey(c.log, c.first)
		// The prefix of the gaps is none of those of the holes and of the breaks, and the key of a start is no prefix of it.
		if !bytes.HasPrefix(key, ChainGapPrefix(c.log)) || bytes.HasPrefix(key, ChainHolePrefix(c.log)) || bytes.HasPrefix(key, ChainBreakPrefix(c.log)) ||
			bytes.HasPrefix(ChainHoleKey(c.log, c.first), ChainGapPrefix(c.log)) || bytes.HasPrefix(ChainBreakKey(c.log, c.first), ChainGapPrefix(c.log)) ||
			bytes.HasPrefix(ChainStartKey(c.log), ChainGapPrefix(c.log)) {
			t.Errorf("%q: the key %q and the prefixes", c.log, key)
		}
		if log, first, ok := ParseChainGapKey(key); !ok || log != c.log || first != c.first {
			t.Errorf("ParseChainGapKey(%q) = %q, %d, %v", key, log, first, ok)
		}
		// A key of a gap is no key of a hole or of a break, and theirs are no key of a gap.
		if log, first, ok := ParseChainHoleKey(key); ok {
			t.Errorf("ParseChainHoleKey(a gap) = %q, %d", log, first)
		}
		if log, n, ok := ParseChainBreakKey(key); ok {
			t.Errorf("ParseChainBreakKey(a gap) = %q, %d", log, n)
		}
		if log, first, ok := ParseChainGapKey(ChainHoleKey(c.log, c.first)); ok {
			t.Errorf("ParseChainGapKey(a hole) = %q, %d", log, first)
		}
		if log, first, ok := ParseChainGapKey(ChainBreakKey(c.log, c.first)); ok {
			t.Errorf("ParseChainGapKey(a break) = %q, %d", log, first)
		}
	}
	for name, key := range map[string][]byte{
		"nil":                      nil,
		"a log":                    []byte("login"),
		"a log and the byte":       []byte("login\x02"),
		"nine bytes":               []byte("\x02\x00\x00\x00\x00\x00\x00\x00\x00"),
		"the number 0":             []byte("login\x02\x00\x00\x00\x00\x00\x00\x00\x00"),
		"the byte of a hole":       []byte("login\x01\x00\x00\x00\x00\x00\x00\x00\x01"),
		"the byte of a break":      []byte("login\x00\x00\x00\x00\x00\x00\x00\x00\x01"),
		"the byte 3":               []byte("login\x03\x00\x00\x00\x00\x00\x00\x00\x01"),
		"a log and a short number": []byte("login\x02\x00\x00\x00\x00\x00\x00\x01"),
	} {
		if log, first, ok := ParseChainGapKey(key); ok {
			t.Errorf("%s: ParseChainGapKey = %q, %d", name, log, first)
		}
	}
	for name, key := range map[string][]byte{
		"nil":                      nil,
		"a log":                    []byte("login"),
		"a log and the byte":       []byte("login\x01"),
		"nine bytes":               []byte("\x01\x00\x00\x00\x00\x00\x00\x00\x00"),
		"the number 0":             []byte("login\x01\x00\x00\x00\x00\x00\x00\x00\x00"),
		"the byte of a break":      []byte("login\x00\x00\x00\x00\x00\x00\x00\x00\x01"),
		"the byte of a gap":        []byte("login\x02\x00\x00\x00\x00\x00\x00\x00\x01"),
		"a log and a short number": []byte("login\x01\x00\x00\x00\x00\x00\x00\x01"),
	} {
		if log, first, ok := ParseChainHoleKey(key); ok {
			t.Errorf("%s: ParseChainHoleKey = %q, %d", name, log, first)
		}
	}
	for name, key := range map[string][]byte{
		"nil":                      nil,
		"a log":                    []byte("login"),
		"a log and the byte":       []byte("login\x00"),
		"nine bytes":               []byte("\x00\x00\x00\x00\x00\x00\x00\x00\x00"),
		"no byte before a number":  []byte("login\x01\x00\x00\x00\x00\x00\x00\x00\x01"),
		"the byte of a gap":        []byte("login\x02\x00\x00\x00\x00\x00\x00\x00\x01"),
		"a log and a short number": []byte("login\x00\x00\x00\x00\x00\x00\x00\x01"),
	} {
		if log, n, ok := ParseChainBreakKey(key); ok {
			t.Errorf("%s: ParseChainBreakKey = %q, %d", name, log, n)
		}
	}
}

func TestChainHoleFollows(t *testing.T) {
	var hash, other [32]byte
	hash[0], other[0] = 1, 2
	text := "sha256:01" + strings.Repeat("00", 31)
	h := ChainHole{First: 3, Last: 5, Hash: hash}
	for _, c := range []struct {
		name string
		n    uint64
		prev string
		want bool
	}{
		{"the record after the hole", 6, text, true},
		{"the record Last", 5, text, false},
		{"two records after", 7, text, false},
		{"the record First", 3, text, false},
		{"the record 0", 0, text, false},
		{"another hash", 6, "sha256:02" + strings.Repeat("00", 31), false},
		{"no hash", 6, "", false},
		{"the hash in upper case", 6, strings.ToUpper(text), false},
		{"a hash without the algorithm", 6, text[len("sha256:"):], false},
	} {
		if got := h.Follows(c.n, c.prev); got != c.want {
			t.Errorf("%s: Follows(%d, %q) = %v, want %v", c.name, c.n, c.prev, got, c.want)
		}
	}
	// The largest hole: the record after it has no number, so none follows it.
	if (ChainHole{First: 1, Last: math.MaxUint64, Hash: hash}).Follows(0, text) {
		t.Error("the record 0 follows the hole that ends with the largest number")
	}
	if !(ChainHole{First: 1, Last: 1, Hash: other}).Follows(2, "sha256:02"+strings.Repeat("00", 31)) {
		t.Error("the record 2 does not follow the hole of the record 1")
	}
}

// fakeChains is TableChains for ReadChainRows: the rows by key, the error that get or the scan of a prefix returns, and the reads.
type fakeChains struct {
	rows    map[string][]byte
	getErr  error
	scanErr map[string]error // by prefix; returned after fn has been called with the rows
	reads   []string
}

func (f *fakeChains) get(key []byte) ([]byte, bool, error) {
	f.reads = append(f.reads, fmt.Sprintf("get %q", key))
	if f.getErr != nil {
		return nil, false, f.getErr
	}
	v, ok := f.rows[string(key)]
	return v, ok, nil
}

func (f *fakeChains) scan(prefix []byte, fn func(key, value []byte) bool) error {
	f.reads = append(f.reads, fmt.Sprintf("scan %q", prefix))
	for _, k := range slices.Sorted(maps.Keys(f.rows)) {
		if strings.HasPrefix(k, string(prefix)) && !fn([]byte(k), f.rows[k]) {
			break
		}
	}
	return f.scanErr[string(prefix)]
}

func TestReadChainRows(t *testing.T) {
	const log = "login"
	at := time.Date(2026, 12, 10, 1, 2, 3, 4, time.UTC)
	h := func(n byte) (sum [32]byte) { sum[0] = n; return sum }
	startVal := AppendChainStart(nil, ChainStart{First: 5, Prev: h(4), At: at})
	breakVal := func(n byte) []byte { return AppendChainBreak(nil, ChainBreak{Hash: h(n), At: at}) }
	rangeVal := func(last uint64, n byte) []byte {
		return AppendChainHole(nil, ChainHole{Last: last, Hash: h(n), At: at})
	}
	key := func(k []byte) string { return string(k) }
	// The rows of another log are in the table, and are never read.
	other := map[string][]byte{
		key(ChainStartKey("activity")):    startVal,
		key(ChainBreakKey("activity", 1)): breakVal(9),
		key(ChainHoleKey("activity", 1)):  rangeVal(1, 9),
		key(ChainGapKey("activity", 1)):   rangeVal(1, 9),
	}
	rowsOf := func(kv ...any) map[string][]byte {
		m := maps.Clone(other)
		for i := 0; i < len(kv); i += 2 {
			m[key(kv[i].([]byte))] = kv[i+1].([]byte)
		}
		return m
	}
	reads := func(n int) []string {
		all := []string{
			fmt.Sprintf("get %q", ChainStartKey(log)),
			fmt.Sprintf("scan %q", ChainBreakPrefix(log)),
			fmt.Sprintf("scan %q", ChainHolePrefix(log)),
			fmt.Sprintf("scan %q", ChainGapPrefix(log)),
		}
		return all[:n]
	}
	errGet, errBreaks, errHoles, errGaps := errors.New("get"), errors.New("breaks"), errors.New("holes"), errors.New("gaps")
	goodStart := []any{ChainStartKey(log), startVal}
	goodBreaks := []any{ChainBreakKey(log, 2), breakVal(2), ChainBreakKey(log, 7), breakVal(7)}
	goodHoles := []any{ChainHoleKey(log, 3), rangeVal(4, 4), ChainHoleKey(log, 9), rangeVal(9, 9)}
	goodGaps := []any{ChainGapKey(log, 11), rangeVal(12, 12)}
	cat := func(parts ...[]any) []any {
		var all []any
		for _, p := range parts {
			all = append(all, p...)
		}
		return all
	}

	type want struct {
		start               bool
		breaks, holes, gaps []uint64
	}
	for _, tt := range []struct {
		name    string
		rows    map[string][]byte
		getErr  error
		scanErr map[string]error
		want    want
		kind    ChainRowKind
		err     error
		reads   int
	}{
		{name: "no rows", rows: rowsOf(), reads: 4},
		{name: "every kind", rows: rowsOf(cat(goodStart, goodBreaks, goodHoles, goodGaps)...),
			want: want{true, []uint64{2, 7}, []uint64{3, 9}, []uint64{11}}, reads: 4},
		{name: "only a start", rows: rowsOf(goodStart...), want: want{start: true}, reads: 4},
		{name: "only gaps", rows: rowsOf(goodGaps...), want: want{gaps: []uint64{11}}, reads: 4},

		{name: "a start that is too short", rows: rowsOf(append(cat(goodBreaks, goodHoles), ChainStartKey(log), startVal[1:])...), kind: ChainRowStart, reads: 1},
		{name: "a start of a first under 2", rows: rowsOf(append(cat(goodBreaks, goodGaps), ChainStartKey(log), AppendChainStart(nil, ChainStart{First: 1, At: at}))...),
			kind: ChainRowStart, reads: 1},

		{name: "a break of a value that is too short", rows: rowsOf(append(cat(goodStart, goodBreaks, goodHoles, goodGaps), ChainBreakKey(log, 8), breakVal(8)[1:])...),
			want: want{start: true, breaks: []uint64{2, 7}}, kind: ChainRowBreak, reads: 2},
		{name: "a break of a time that is not valid", rows: rowsOf(append(cat(goodStart, goodHoles), ChainBreakKey(log, 3),
			append(breakVal(3)[:ChainBreakSize-4], 0x3B, 0x9A, 0xCA, 0x00))...),
			want: want{start: true}, kind: ChainRowBreak, reads: 2},
		{name: "a break of a key that is too short", rows: rowsOf(append(cat(goodStart, goodBreaks, goodHoles), append(ChainBreakPrefix(log), 0, 0, 0), breakVal(1))...),
			want: want{start: true}, kind: ChainRowBreak, reads: 2},
		{name: "a break of a number 0", rows: rowsOf(append(cat(goodStart, goodBreaks, goodHoles), ChainBreakKey(log, 0), breakVal(1))...),
			want: want{start: true}, kind: ChainRowBreak, reads: 2},
		{name: "a break of another name", rows: rowsOf(append(cat(goodStart, goodHoles), ChainBreakKey(log+"\x00", 1), breakVal(1))...),
			want: want{start: true}, kind: ChainRowBreak, reads: 2},
		{name: "a break after a row that is read, and a break after the bad row", rows: rowsOf(append(cat(goodStart, goodBreaks), ChainBreakKey(log, 3), breakVal(3)[1:])...),
			want: want{start: true, breaks: []uint64{2}}, kind: ChainRowBreak, reads: 2},

		{name: "a hole of a value that is too short", rows: rowsOf(append(cat(goodStart, goodBreaks, goodHoles, goodGaps), ChainHoleKey(log, 10), rangeVal(10, 10)[1:])...),
			want: want{start: true, breaks: []uint64{2, 7}, holes: []uint64{3, 9}}, kind: ChainRowHole, reads: 3},
		{name: "a hole of a last under its first", rows: rowsOf(append(cat(goodStart, goodBreaks, goodGaps), ChainHoleKey(log, 3), rangeVal(2, 2))...),
			want: want{start: true, breaks: []uint64{2, 7}}, kind: ChainRowHole, reads: 3},
		{name: "a hole of a first 0", rows: rowsOf(append(cat(goodStart, goodBreaks, goodGaps), ChainHoleKey(log, 0), rangeVal(2, 2))...),
			want: want{start: true, breaks: []uint64{2, 7}}, kind: ChainRowHole, reads: 3},
		{name: "a hole of another name", rows: rowsOf(append(cat(goodBreaks, goodHoles, goodGaps), ChainHoleKey(log+"\x01", 12), rangeVal(12, 12))...),
			want: want{breaks: []uint64{2, 7}, holes: []uint64{3, 9}}, kind: ChainRowHole, reads: 3},

		{name: "a gap of a value that is too short", rows: rowsOf(append(cat(goodStart, goodBreaks, goodHoles, goodGaps), ChainGapKey(log, 13), rangeVal(13, 13)[1:])...),
			want: want{start: true, breaks: []uint64{2, 7}, holes: []uint64{3, 9}, gaps: []uint64{11}}, kind: ChainRowGap, reads: 4},
		{name: "a gap of a last under its first", rows: rowsOf(append(cat(goodStart, goodBreaks, goodHoles), ChainGapKey(log, 3), rangeVal(2, 2))...),
			want: want{start: true, breaks: []uint64{2, 7}, holes: []uint64{3, 9}}, kind: ChainRowGap, reads: 4},
		{name: "a gap of a first 0", rows: rowsOf(append(cat(goodHoles), ChainGapKey(log, 0), rangeVal(2, 2))...),
			want: want{holes: []uint64{3, 9}}, kind: ChainRowGap, reads: 4},
		{name: "a gap of another name", rows: rowsOf(append(cat(goodGaps), ChainGapKey(log+"\x02", 14), rangeVal(14, 14))...),
			want: want{gaps: []uint64{11}}, kind: ChainRowGap, reads: 4},

		{name: "an error of get", rows: rowsOf(cat(goodStart, goodBreaks)...), getErr: errGet, err: errGet, reads: 1},
		{name: "an error of the scan of the breaks", rows: rowsOf(cat(goodStart, goodBreaks, goodHoles)...),
			scanErr: map[string]error{string(ChainBreakPrefix(log)): errBreaks}, want: want{start: true, breaks: []uint64{2, 7}}, err: errBreaks, reads: 2},
		{name: "an error of the scan of the holes", rows: rowsOf(cat(goodStart, goodBreaks, goodHoles, goodGaps)...),
			scanErr: map[string]error{string(ChainHolePrefix(log)): errHoles}, want: want{start: true, breaks: []uint64{2, 7}, holes: []uint64{3, 9}}, err: errHoles, reads: 3},
		{name: "an error of the scan of the gaps", rows: rowsOf(cat(goodStart, goodGaps)...),
			scanErr: map[string]error{string(ChainGapPrefix(log)): errGaps}, want: want{start: true, gaps: []uint64{11}}, err: errGaps, reads: 4},
		{name: "an error of a scan that has met a bad row, which wins", rows: rowsOf(append(cat(goodStart, goodBreaks), ChainBreakKey(log, 8), breakVal(8)[1:])...),
			scanErr: map[string]error{string(ChainBreakPrefix(log)): errBreaks}, want: want{start: true, breaks: []uint64{2, 7}}, err: errBreaks, reads: 2},
		{name: "an error of the scan of the holes that has met a bad row", rows: rowsOf(append(cat(goodStart), ChainHoleKey(log, 0), rangeVal(1, 1))...),
			scanErr: map[string]error{string(ChainHolePrefix(log)): errHoles}, want: want{start: true}, err: errHoles, reads: 3},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeChains{rows: tt.rows, getErr: tt.getErr, scanErr: tt.scanErr}
			rows, kind, err := ReadChainRows(log, f.get, f.scan)
			if kind != tt.kind || !errors.Is(err, tt.err) {
				t.Errorf("kind, err = %d, %v, want %d, %v", kind, err, tt.kind, tt.err)
			}
			if (rows.Start != nil) != tt.want.start || rows.Start != nil && rows.Start.First != 5 {
				t.Errorf("Start = %+v, want a start: %v", rows.Start, tt.want.start)
			}
			for _, c := range []struct {
				name  string
				got   []uint64
				isNil bool
				want  []uint64
			}{
				{"Breaks", slices.Sorted(maps.Keys(rows.Breaks)), rows.Breaks == nil, tt.want.breaks},
				{"Holes", slices.Sorted(maps.Keys(rows.Holes)), rows.Holes == nil, tt.want.holes},
				{"Gaps", slices.Sorted(maps.Keys(rows.Gaps)), rows.Gaps == nil, tt.want.gaps},
			} {
				if !slices.Equal(c.got, c.want) || c.isNil != (c.want == nil) {
					t.Errorf("%s = %v (nil %v), want %v", c.name, c.got, c.isNil, c.want)
				}
			}
			if want := reads(tt.reads); !slices.Equal(f.reads, want) {
				t.Errorf("reads = %q, want %q", f.reads, want)
			}
		})
	}
}

func TestReadChainRowsValues(t *testing.T) {
	const log = "login"
	at := time.Date(2026, 12, 10, 1, 2, 3, 4, time.UTC)
	var hash [32]byte
	hash[0] = 7
	f := &fakeChains{rows: map[string][]byte{
		string(ChainStartKey(log)):    AppendChainStart(nil, ChainStart{First: 5, Prev: hash, At: at}),
		string(ChainBreakKey(log, 6)): AppendChainBreak(nil, ChainBreak{Hash: hash, At: at}),
		string(ChainHoleKey(log, 2)):  AppendChainHole(nil, ChainHole{Last: 3, Hash: hash, At: at}),
		string(ChainGapKey(log, 8)):   AppendChainHole(nil, ChainHole{Last: 9, Hash: hash, At: at}),
	}}
	rows, kind, err := ReadChainRows(log, f.get, f.scan)
	if kind != 0 || err != nil {
		t.Fatalf("kind, err = %d, %v", kind, err)
	}
	if want := (ChainStart{First: 5, Prev: hash, At: at}); rows.Start == nil || *rows.Start != want {
		t.Errorf("Start = %+v, want %+v", rows.Start, want)
	}
	if want := (ChainBreak{Hash: hash, At: at}); rows.Breaks[6] != want || len(rows.Breaks) != 1 {
		t.Errorf("Breaks = %+v, want {6: %+v}", rows.Breaks, want)
	}
	if want := (ChainHole{First: 2, Last: 3, Hash: hash, At: at}); rows.Holes[2] != want || len(rows.Holes) != 1 {
		t.Errorf("Holes = %+v, want {2: %+v}", rows.Holes, want)
	}
	if want := (ChainHole{First: 8, Last: 9, Hash: hash, At: at}); rows.Gaps[8] != want || len(rows.Gaps) != 1 {
		t.Errorf("Gaps = %+v, want {8: %+v}", rows.Gaps, want)
	}
}
