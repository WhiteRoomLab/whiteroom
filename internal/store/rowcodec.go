package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
)

// docKey is the key of the document of kind with id in documents; with 0x00 after it, that of its versions in history.
func docKey(kind content.RefKind, id string) []byte {
	return append(append([]byte(kind), 0), id...)
}

func historyKey(kind content.RefKind, id string, seq int64) []byte {
	return binary.BigEndian.AppendUint64(append(docKey(kind, id), 0), uint64(seq))
}

// entryKey is the key of the revision seq of the entry entry in entryRevisions.
func entryKey(entry string, seq int64) []byte {
	return binary.BigEndian.AppendUint64(append([]byte(entry), 0), uint64(seq))
}

// appendField appends b after its length in a uvarint.
func appendField(dst, b []byte) []byte {
	return append(binary.AppendUvarint(dst, uint64(len(b))), b...)
}

// appendVersion returns the value of a version, whose JSON has the SHA-256 sum, or which is a deletion if sum is nil.
func appendVersion(seq int64, sum []byte, savedAt, by string) []byte {
	b := binary.AppendUvarint(nil, uint64(seq))
	b = appendField(b, sum)
	b = appendField(b, []byte(savedAt))
	return appendField(b, []byte(by))
}

// appendRevision returns the value of a revision, whose JSON has the SHA-256 sum.
func appendRevision(seq int64, entry string, sum [sha256.Size]byte, savedAt, by string) []byte {
	b := binary.AppendUvarint(nil, uint64(seq))
	b = appendField(b, []byte(entry))
	b = append(b, sum[:]...)
	b = appendField(b, []byte(savedAt))
	return appendField(b, []byte(by))
}

// valueReader reads a value of the tables. What it cannot read makes it bad.
type valueReader struct {
	b   []byte
	bad bool
}

func (r *valueReader) uvarint() uint64 {
	v, n := binary.Uvarint(r.b)
	if n <= 0 {
		r.bad = true
		return 0
	}
	r.b = r.b[n:]
	return v
}

// seq reads a seq, a uvarint that an int64 holds.
func (r *valueReader) seq() int64 {
	v := r.uvarint()
	if v > math.MaxInt64 {
		r.bad = true
	}
	return int64(v)
}

func (r *valueReader) bytes(n uint64) []byte {
	if n > uint64(len(r.b)) {
		r.bad = true
		return nil
	}
	v := r.b[:n]
	r.b = r.b[n:]
	return v
}

// field reads the bytes of appendField.
func (r *valueReader) field() []byte {
	return r.bytes(r.uvarint())
}

// done reports whether r has read the value to its end without a problem.
func (r *valueReader) done() bool {
	return !r.bad && len(r.b) == 0
}

// decodeUint decodes v, a uvarint, which a value of meta is.
func decodeUint(v []byte) (uint64, bool) {
	r := valueReader{b: v}
	n := r.uvarint()
	return n, r.done()
}

// decodeVersion decodes v, the value of key in table, a version of the document of kind with id.
func decodeVersion(table uint32, key, v []byte, kind content.RefKind, id string) (Version, error) {
	r := valueReader{b: v}
	seq := r.seq()
	sum := r.field()
	savedAt := r.field()
	by := r.field()
	if !r.done() || len(sum) != 0 && len(sum) != sha256.Size {
		return Version{}, invalidValue(table, key)
	}
	at, err := parseSavedAt(string(savedAt))
	if err != nil {
		return Version{}, versionErr(seq, err)
	}
	ver := Version{Seq: seq, Kind: kind, ID: id, SavedAt: at, SavedBy: string(by)}
	if len(sum) > 0 {
		ver.Hash = hashText(sum)
	}
	return ver, nil
}

// decodeCurrent decodes v, the value of key in documents, the current version of the document of kind with id, which
// cannot be a deletion.
func decodeCurrent(key, v []byte, kind content.RefKind, id string) (Version, error) {
	ver, err := decodeVersion(tableDocuments, key, v, kind, id)
	if err == nil && ver.Hash == "" {
		return Version{}, invalidValue(tableDocuments, key)
	}
	return ver, err
}

// decodeRevision decodes v, the value of the revision with id in revisions.
func decodeRevision(id string, v []byte) (Revision, error) {
	r := valueReader{b: v}
	seq := r.seq()
	entry := r.field()
	sum := r.bytes(sha256.Size)
	savedAt := r.field()
	by := r.field()
	if !r.done() {
		return Revision{}, invalidValue(tableRevisions, []byte(id))
	}
	at, err := parseSavedAt(string(savedAt))
	if err != nil {
		return Revision{}, revisionErr(id, err)
	}
	return Revision{Seq: seq, ID: id, Entry: string(entry), Hash: hashText(sum), SavedAt: at, SavedBy: string(by)}, nil
}

// splitHistoryKey splits key, a key of history, into the kind, the ID and the seq of the version.
func splitHistoryKey(key []byte) (kind content.RefKind, id string, seq int64, ok bool) {
	name, rest, found := bytes.Cut(key, []byte{0})
	if !found || len(name) == 0 || len(rest) < 9 || rest[len(rest)-9] != 0 {
		return "", "", 0, false
	}
	n := binary.BigEndian.Uint64(rest[len(rest)-8:])
	if n > math.MaxInt64 {
		return "", "", 0, false
	}
	return content.RefKind(name), string(rest[:len(rest)-9]), int64(n), true
}

// invalidRowKey is the error of key in table, which the backend cannot read.
func invalidRowKey(table uint32, key []byte) error {
	return fmt.Errorf("%s %q: invalid key", tableNames[table], key)
}

// invalidValue is the error of the value of key in table, which the backend cannot read.
func invalidValue(table uint32, key []byte) error {
	return fmt.Errorf("%s %q: invalid value", tableNames[table], key)
}
