package dbschema

import (
	"encoding/binary"
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/WhiteRoomLab/whiteroom/internal/dbwire"
)

// TableVersion is the version of the table schema of the store that the daemon and the store work with. It changes apart
// from dbwire.Version.
const TableVersion = 11

// The tables of internal/store that the daemon acts on without reading rows.
const (
	TableMeta           uint32 = 1
	TableHistory        uint32 = 3
	TableRevisions      uint32 = 4
	TableEntryRevisions uint32 = 5

	// TableHeads has the name of an audit log as the key and the line of its head as the value, which the daemon
	// writes out as it is.
	TableHeads uint32 = 11

	// TableChains has the chain starts, the accepted breaks, the holes and the accepted gaps of the audit logs (ChainStart,
	// ChainBreak, and ChainHole, which a hole and a gap both use), which only the maintenance of the daemon writes: the daemon
	// refuses a Commit that puts or deletes one of its rows.
	TableChains uint32 = 12
)

// The names of the audit logs in the keys of TableChains.
const (
	LoginLog    = "login"
	ActivityLog = "activity"
)

// MetaSchema is the key of the schema in TableMeta; its value is a uvarint.
const MetaSchema = "schema"

// ParseSchema reads the value of the row meta/schema: one whole uvarint that is not 0.
func ParseSchema(v []byte) (version uint64, valid bool) {
	version, n := binary.Uvarint(v)
	return version, n > 0 && n == len(v) && version != 0
}

// MaxHeadKey bounds the key of a row of TableHeads, in bytes.
const MaxHeadKey = 64

// AppendOnly reports whether the daemon refuses to change or delete a row of table.
func AppendOnly(table uint32) bool {
	return table == TableHistory || table == TableRevisions || table == TableEntryRevisions
}

// ValidHeadRow reports whether key and value may be a row of TableHeads.
func ValidHeadRow(key, value []byte) bool {
	if len(key) < 1 || len(key) > MaxHeadKey {
		return false
	}
	for _, c := range key {
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9', c == '.', c == '_', c == '-':
		default:
			return false
		}
	}
	return dbwire.ValidHeadLine(value)
}

// ParseHeadLine returns the log, the number and the hash of the head that line tells, in the form that audit.Head.String
// writes and no other: "audit head ", the log (login or activity), the number from 1 in decimal digits without a leading
// zero, "sha256:" and 64 lower case hexadecimal digits, each after one space.
func ParseHeadLine(line []byte) (log string, n uint64, hash [32]byte, ok bool) {
	rest, found := strings.CutPrefix(string(line), "audit head ")
	if !found {
		return "", 0, hash, false
	}
	fields := strings.Split(rest, " ")
	if len(fields) != 3 || fields[0] != LoginLog && fields[0] != ActivityLog {
		return "", 0, hash, false
	}
	n, err := strconv.ParseUint(fields[1], 10, 64)
	if err != nil || n < 1 || strconv.FormatUint(n, 10) != fields[1] {
		return "", 0, hash, false
	}
	digits, found := strings.CutPrefix(fields[2], "sha256:")
	if !found || len(digits) != 2*len(hash) || strings.Trim(digits, "0123456789abcdef") != "" {
		return "", 0, hash, false
	}
	if _, err := hex.Decode(hash[:], []byte(digits)); err != nil {
		return "", 0, [32]byte{}, false
	}
	return fields[0], n, hash, true
}
