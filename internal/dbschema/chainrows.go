package dbschema

import (
	"encoding/binary"
	"encoding/hex"
	"time"

	"github.com/WhiteRoomLab/whiteroom/internal/dbwire"
)

// ChainStart is the row of a log in TableChains, with the log name as its key: the deletion of the oldest records of
// the log has left First as its first record, and Prev is the SHA-256 of the stored bytes of the record before it.
type ChainStart struct {
	First uint64
	Prev  [32]byte
	At    time.Time
}

// ChainBreak is a row of TableChains, with ChainBreakKey as its key: the break at the record of that number is accepted
// as long as the SHA-256 of the stored bytes of that record is Hash.
type ChainBreak struct {
	Hash [32]byte
	At   time.Time
}

// ChainHole is a row of TableChains, with ChainHoleKey as its key: the records of a log from First, the number in the key,
// to Last were lost and dropped by a repair. Hash is the SHA-256 of the stored bytes of the record Last, which is the prev of
// the record after the hole, or, for a hole at the end of the log, the hash of its head. The record after it follows the hole
// as if it were the record Last. The row of an accepted gap (ChainGapKey) has the same value.
type ChainHole struct {
	First, Last uint64
	Hash        [32]byte
	At          time.Time
}

// The sizes of the values of TableChains, in bytes.
const (
	ChainStartSize = 8 + 32 + 8 + 4
	ChainBreakSize = 32 + 8 + 4
	ChainHoleSize  = 8 + 32 + 8 + 4
)

// ChainStartKey returns the key of the chain start of the log named log.
func ChainStartKey(log string) []byte { return []byte(log) }

// ChainBreakKey returns the key of the accepted break at record n of the log named log: the name, 0x00 and n as 8 bytes,
// big-endian. The keys of the breaks of a log start with ChainBreakPrefix.
func ChainBreakKey(log string, n uint64) []byte {
	return binary.BigEndian.AppendUint64(ChainBreakPrefix(log), n)
}

// ChainBreakPrefix returns what the keys of the accepted breaks of the log named log start with.
func ChainBreakPrefix(log string) []byte { return append([]byte(log), 0) }

// ParseChainBreakKey returns the log and the record number of the key of an accepted break.
func ParseChainBreakKey(key []byte) (log string, n uint64, ok bool) {
	if len(key) < 10 || key[len(key)-9] != 0 {
		return "", 0, false
	}
	return string(key[:len(key)-9]), binary.BigEndian.Uint64(key[len(key)-8:]), true
}

// ChainHoleKey returns the key of the hole of the log named log that starts at record first: the name, 0x01 and first as 8
// bytes, big-endian. The keys of the holes of a log start with ChainHolePrefix.
func ChainHoleKey(log string, first uint64) []byte {
	return binary.BigEndian.AppendUint64(ChainHolePrefix(log), first)
}

// ChainHolePrefix returns what the keys of the holes of the log named log start with.
func ChainHolePrefix(log string) []byte { return append([]byte(log), 1) }

// ParseChainHoleKey returns the log and the first record of the key of a hole. It refuses a first of 0.
func ParseChainHoleKey(key []byte) (log string, first uint64, ok bool) {
	return parseChainRangeKey(key, 1)
}

// ChainGapKey returns the key of the gap of the log named log that starts at record first, which whiteroom-db accept-break
// accepts: the name, 0x02 and first as 8 bytes, big-endian. The keys of the gaps of a log start with ChainGapPrefix. The
// value is that of a hole (AppendChainHole, ParseChainHole): First, the number in the key, is the first record that is
// missing, Last the last one, and Hash the SHA-256 of the stored bytes of the record Last, which is the prev that the record
// after the gap has, or, for a gap at the end of the log, the hash of its head.
func ChainGapKey(log string, first uint64) []byte {
	return binary.BigEndian.AppendUint64(ChainGapPrefix(log), first)
}

// ChainGapPrefix returns what the keys of the accepted gaps of the log named log start with.
func ChainGapPrefix(log string) []byte { return append([]byte(log), 2) }

// ParseChainGapKey returns the log and the first record of the key of an accepted gap. It refuses a first of 0.
func ParseChainGapKey(key []byte) (log string, first uint64, ok bool) {
	return parseChainRangeKey(key, 2)
}

// parseChainRangeKey reads the key of a row that has a first record in it: the name, the byte kind and first.
func parseChainRangeKey(key []byte, kind byte) (log string, first uint64, ok bool) {
	if len(key) < 10 || key[len(key)-9] != kind {
		return "", 0, false
	}
	first = binary.BigEndian.Uint64(key[len(key)-8:])
	return string(key[:len(key)-9]), first, first != 0
}

// AppendChainStart appends the value of the chain start c to dst: First as a uint64, Prev, and the seconds since
// 1970-01-01T00:00:00Z as an int64 and the nanoseconds as a uint32 of At, all big-endian.
func AppendChainStart(dst []byte, c ChainStart) []byte {
	dst = binary.BigEndian.AppendUint64(dst, c.First)
	dst = append(dst, c.Prev[:]...)
	return appendTime(dst, c.At)
}

// ParseChainStart returns the chain start that b is the value of. It refuses a First under 2: the deletion of a prefix
// leaves a record that has one before it.
func ParseChainStart(b []byte) (ChainStart, bool) {
	if len(b) != ChainStartSize {
		return ChainStart{}, false
	}
	c := ChainStart{First: binary.BigEndian.Uint64(b)}
	copy(c.Prev[:], b[8:])
	at, ok := parseTime(b[40:])
	if !ok || c.First < 2 {
		return ChainStart{}, false
	}
	c.At = at
	return c, true
}

// AppendChainBreak appends the value of the accepted break c to dst: Hash, and At as AppendChainStart has it.
func AppendChainBreak(dst []byte, c ChainBreak) []byte {
	return appendTime(append(dst, c.Hash[:]...), c.At)
}

// ParseChainBreak returns the accepted break that b is the value of.
func ParseChainBreak(b []byte) (ChainBreak, bool) {
	if len(b) != ChainBreakSize {
		return ChainBreak{}, false
	}
	var c ChainBreak
	copy(c.Hash[:], b)
	at, ok := parseTime(b[32:])
	if !ok {
		return ChainBreak{}, false
	}
	c.At = at
	return c, true
}

// AppendChainHole appends the value of the hole c to dst, which has First in its key: Last as a uint64, Hash, and At as
// AppendChainStart has it.
func AppendChainHole(dst []byte, c ChainHole) []byte {
	dst = binary.BigEndian.AppendUint64(dst, c.Last)
	dst = append(dst, c.Hash[:]...)
	return appendTime(dst, c.At)
}

// ParseChainHole returns the hole that b is the value of, with first, the number of its key. It refuses a first of 0 and a
// Last under first.
func ParseChainHole(first uint64, b []byte) (ChainHole, bool) {
	if len(b) != ChainHoleSize {
		return ChainHole{}, false
	}
	c := ChainHole{First: first, Last: binary.BigEndian.Uint64(b)}
	copy(c.Hash[:], b[8:])
	at, ok := parseTime(b[40:])
	if !ok || c.First == 0 || c.Last < c.First {
		return ChainHole{}, false
	}
	c.At = at
	return c, true
}

// Follows reports whether the record n with the prev text prev, which a walk of a log meets when the record that it expects is
// First, follows the hole c: it is the one after Last, and its prev is the hash Hash. No more is passed than the hole records.
func (c ChainHole) Follows(n uint64, prev string) bool {
	return n > c.Last && n-1 == c.Last && prev == "sha256:"+hex.EncodeToString(c.Hash[:])
}

// ChainRows is what TableChains has of one log: its chain start, the accepted breaks by the number of their records, and the
// holes and the accepted gaps by their first records. A map is nil until its first row.
type ChainRows struct {
	Start       *ChainStart
	Breaks      map[uint64]ChainBreak
	Holes, Gaps map[uint64]ChainHole
}

// ChainRowKind is the kind of a row of TableChains. The zero value is none.
type ChainRowKind uint8

const (
	ChainRowStart ChainRowKind = iota + 1
	ChainRowBreak
	ChainRowHole
	ChainRowGap
)

// ReadChainRows reads the rows of TableChains of the log named log, through get (the value of a key, and whether it is there)
// and scan (the rows whose keys start with prefix, in the order of the keys, until fn returns false): the chain start, then the
// breaks, the holes and the gaps. VerifyAudit of the store and the maintenance of the daemon both read them, and each words the
// errors itself.
//
// It stops at the first row that cannot be read and returns its kind, or at the first error of get or scan and returns it; the
// kind is 0 when err is not nil. The rows read before the stop are returned.
func ReadChainRows(log string, get func(key []byte) ([]byte, bool, error),
	scan func(prefix []byte, fn func(key, value []byte) bool) error) (ChainRows, ChainRowKind, error) {
	var rows ChainRows
	v, ok, err := get(ChainStartKey(log))
	if err != nil {
		return rows, 0, err
	}
	if ok {
		start, valid := ParseChainStart(v)
		if !valid {
			return rows, ChainRowStart, nil
		}
		rows.Start = &start
	}
	var bad ChainRowKind
	if err := scan(ChainBreakPrefix(log), func(key, value []byte) bool {
		name, n, keyOK := ParseChainBreakKey(key)
		b, valueOK := ParseChainBreak(value)
		if !keyOK || !valueOK || name != log || n == 0 {
			bad = ChainRowBreak
			return false
		}
		if rows.Breaks == nil {
			rows.Breaks = map[uint64]ChainBreak{}
		}
		rows.Breaks[n] = b
		return true
	}); err != nil {
		return rows, 0, err
	}
	if bad != 0 {
		return rows, bad, nil
	}
	if err := scan(ChainHolePrefix(log), func(key, value []byte) bool {
		name, first, keyOK := ParseChainHoleKey(key)
		h, valueOK := ParseChainHole(first, value)
		if !keyOK || !valueOK || name != log {
			bad = ChainRowHole
			return false
		}
		if rows.Holes == nil {
			rows.Holes = map[uint64]ChainHole{}
		}
		rows.Holes[first] = h
		return true
	}); err != nil {
		return rows, 0, err
	}
	if bad != 0 {
		return rows, bad, nil
	}
	if err := scan(ChainGapPrefix(log), func(key, value []byte) bool {
		name, first, keyOK := ParseChainGapKey(key)
		g, valueOK := ParseChainHole(first, value)
		if !keyOK || !valueOK || name != log {
			bad = ChainRowGap
			return false
		}
		if rows.Gaps == nil {
			rows.Gaps = map[uint64]ChainHole{}
		}
		rows.Gaps[first] = g
		return true
	}); err != nil {
		return rows, 0, err
	}
	return rows, bad, nil
}

// appendTime appends the seconds of t as an int64 and its nanoseconds as a uint32, big-endian.
func appendTime(dst []byte, t time.Time) []byte {
	sec, nsec := dbwire.TimeFields(t)
	dst = binary.BigEndian.AppendUint64(dst, uint64(sec))
	return binary.BigEndian.AppendUint32(dst, nsec)
}

// parseTime reads the 12 bytes that appendTime writes, as a time in UTC.
func parseTime(b []byte) (time.Time, bool) {
	return dbwire.TimeOf(int64(binary.BigEndian.Uint64(b)), binary.BigEndian.Uint32(b[8:]))
}
