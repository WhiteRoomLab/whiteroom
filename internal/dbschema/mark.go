package dbschema

import (
	"encoding/binary"
	"time"

	"github.com/WhiteRoomLab/whiteroom/internal/dbwire"
)

// DaemonEvent starts the events that the daemon adds to the log. An audit record is JSON and starts with '{', and the
// daemon refuses an event of a writer that is empty or starts with DaemonEvent.
const DaemonEvent byte = 0x00

// EventKind is the second byte of an event of the daemon, after DaemonEvent.
type EventKind byte

const (
	EventCommitMark EventKind = 0x01

	// EventDeleted is the event of the deletion of the oldest records of a log, EventAccepted that of the acceptance of a
	// break in a log, EventHole that of a hole that a repair has made in a log, and EventGap that of the acceptance of a
	// gap in a log, which the maintenance of the daemon adds with the rows of TableChains that it writes.
	EventDeleted  EventKind = 0x02
	EventAccepted EventKind = 0x03
	EventHole     EventKind = 0x04
	EventGap      EventKind = 0x05
)

const (
	CommitMarkSize    = 14
	DeletedEventSize  = 3 + 8 + 32 + 12
	AcceptedEventSize = 3 + 8 + 32
	HoleEventSize     = 3 + 8 + 8 + 32
	GapEventSize      = HoleEventSize
)

// The byte that names a log in the events EventDeleted, EventAccepted, EventHole and EventGap.
const (
	logLoginByte    byte = 1
	logActivityByte byte = 2
)

// AppendCommitMark appends the mark of the commit at t to dst: DaemonEvent, EventCommitMark, the seconds since 1970-01-01T00:00:00Z
// as an int64 and the nanoseconds as a uint32, both big-endian.
func AppendCommitMark(dst []byte, t time.Time) []byte {
	sec, nsec := dbwire.TimeFields(t)
	dst = append(dst, DaemonEvent, byte(EventCommitMark))
	dst = binary.BigEndian.AppendUint64(dst, uint64(sec))
	return binary.BigEndian.AppendUint32(dst, nsec)
}

// ParseCommitMark returns the time of a mark, in UTC.
func ParseCommitMark(b []byte) (time.Time, bool) {
	if len(b) != CommitMarkSize || b[0] != DaemonEvent || EventKind(b[1]) != EventCommitMark {
		return time.Time{}, false
	}
	return dbwire.TimeOf(int64(binary.BigEndian.Uint64(b[2:])), binary.BigEndian.Uint32(b[10:]))
}

// DeletedEvent is the event of the deletion of the records of the log named Log before First, the first that remains: Prev is
// the SHA-256 of the stored bytes of the record before it, and Cutoff the time that the records are older than.
type DeletedEvent struct {
	Log    string
	First  uint64
	Prev   [32]byte
	Cutoff time.Time
}

// AcceptedEvent is the event of the acceptance of the break at record N of the log named Log, whose stored bytes have the
// SHA-256 Hash.
type AcceptedEvent struct {
	Log  string
	N    uint64
	Hash [32]byte
}

// HoleEvent is the event of the hole of the records First to Last of the log named Log, whose last, the record Last, has the
// SHA-256 Hash of its stored bytes, which a repair has dropped. The event of an accepted gap (AppendGap) has the same fields.
type HoleEvent struct {
	Log         string
	First, Last uint64
	Hash        [32]byte
}

// AppendDeleted appends the event d to dst: DaemonEvent, EventDeleted, the log as a byte (1 login, 2 activity; 0 for a
// name that is neither), First as a uint64, Prev, and the Cutoff as AppendCommitMark has its time.
func AppendDeleted(dst []byte, d DeletedEvent) []byte {
	dst = append(dst, DaemonEvent, byte(EventDeleted), logByte(d.Log))
	dst = binary.BigEndian.AppendUint64(dst, d.First)
	dst = append(dst, d.Prev[:]...)
	return appendTime(dst, d.Cutoff)
}

// ParseDeleted returns the event that b is. It refuses a First under 2.
func ParseDeleted(b []byte) (DeletedEvent, bool) {
	if len(b) != DeletedEventSize || b[0] != DaemonEvent || EventKind(b[1]) != EventDeleted {
		return DeletedEvent{}, false
	}
	log, ok := logName(b[2])
	if !ok {
		return DeletedEvent{}, false
	}
	d := DeletedEvent{Log: log, First: binary.BigEndian.Uint64(b[3:])}
	copy(d.Prev[:], b[11:])
	cutoff, ok := parseTime(b[43:])
	if !ok || d.First < 2 {
		return DeletedEvent{}, false
	}
	d.Cutoff = cutoff
	return d, true
}

// AppendAccepted appends the event a to dst: DaemonEvent, EventAccepted, the log as AppendDeleted has it, N as a uint64
// and Hash.
func AppendAccepted(dst []byte, a AcceptedEvent) []byte {
	dst = append(dst, DaemonEvent, byte(EventAccepted), logByte(a.Log))
	dst = binary.BigEndian.AppendUint64(dst, a.N)
	return append(dst, a.Hash[:]...)
}

// ParseAccepted returns the event that b is. It refuses an N of 0.
func ParseAccepted(b []byte) (AcceptedEvent, bool) {
	if len(b) != AcceptedEventSize || b[0] != DaemonEvent || EventKind(b[1]) != EventAccepted {
		return AcceptedEvent{}, false
	}
	log, ok := logName(b[2])
	if !ok {
		return AcceptedEvent{}, false
	}
	a := AcceptedEvent{Log: log, N: binary.BigEndian.Uint64(b[3:])}
	copy(a.Hash[:], b[11:])
	if a.N == 0 {
		return AcceptedEvent{}, false
	}
	return a, true
}

// AppendHole appends the event h to dst: DaemonEvent, EventHole, the log as AppendDeleted has it, First and Last as uint64s
// and Hash.
func AppendHole(dst []byte, h HoleEvent) []byte { return appendRange(dst, EventHole, h) }

// ParseHole returns the event that b is. It refuses a First of 0 and a Last under First.
func ParseHole(b []byte) (HoleEvent, bool) { return parseRange(b, EventHole) }

// AppendGap appends the event of the acceptance of the gap h to dst: as AppendHole, with EventGap.
func AppendGap(dst []byte, h HoleEvent) []byte { return appendRange(dst, EventGap, h) }

// ParseGap returns the event that b is. It refuses what ParseHole refuses and any other kind.
func ParseGap(b []byte) (HoleEvent, bool) { return parseRange(b, EventGap) }

func appendRange(dst []byte, kind EventKind, h HoleEvent) []byte {
	dst = append(dst, DaemonEvent, byte(kind), logByte(h.Log))
	dst = binary.BigEndian.AppendUint64(dst, h.First)
	dst = binary.BigEndian.AppendUint64(dst, h.Last)
	return append(dst, h.Hash[:]...)
}

func parseRange(b []byte, kind EventKind) (HoleEvent, bool) {
	if len(b) != HoleEventSize || b[0] != DaemonEvent || EventKind(b[1]) != kind {
		return HoleEvent{}, false
	}
	log, ok := logName(b[2])
	if !ok {
		return HoleEvent{}, false
	}
	h := HoleEvent{Log: log, First: binary.BigEndian.Uint64(b[3:]), Last: binary.BigEndian.Uint64(b[11:])}
	copy(h.Hash[:], b[19:])
	if h.First == 0 || h.Last < h.First {
		return HoleEvent{}, false
	}
	return h, true
}

// ValidDaemonEvent reports whether b is an event that the daemon adds: a commit mark, or an EventDeleted, EventAccepted, EventHole or
// EventGap event whose fields are valid.
func ValidDaemonEvent(b []byte) bool {
	if len(b) < 2 || b[0] != DaemonEvent {
		return false
	}
	switch EventKind(b[1]) {
	case EventCommitMark:
		_, ok := ParseCommitMark(b)
		return ok
	case EventDeleted:
		_, ok := ParseDeleted(b)
		return ok
	case EventAccepted:
		_, ok := ParseAccepted(b)
		return ok
	case EventHole:
		_, ok := ParseHole(b)
		return ok
	case EventGap:
		_, ok := ParseGap(b)
		return ok
	}
	return false
}

func logByte(name string) byte {
	switch name {
	case LoginLog:
		return logLoginByte
	case ActivityLog:
		return logActivityByte
	}
	return 0
}

func logName(b byte) (string, bool) {
	switch b {
	case logLoginByte:
		return LoginLog, true
	case logActivityByte:
		return ActivityLog, true
	}
	return "", false
}

// IsDaemonEvent reports whether b is an event of the daemon.
func IsDaemonEvent(b []byte) bool {
	return len(b) > 0 && b[0] == DaemonEvent
}
