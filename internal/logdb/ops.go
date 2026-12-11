package logdb

import (
	"encoding/binary"
)

// op is a change in a record. Its code says which fields it uses: put table, key and value; delete table and key;
// inline object hash and value; file object hash and size; event number, seq and value. valueOff is the offset of
// value in the record body, set by the encoders and by decodeOps.
type op struct {
	code     opCode
	table    uint32
	key      string
	value    []byte
	hash     [32]byte
	size     int64
	number   uint64
	seq      seqNum
	valueOff int
}

// baseEnd is the payload of the record that ends the base of a generation: how many base records came before it,
// and the counts of the state they hold.
type baseEnd struct {
	parts, keys, objects, events, nextEvent uint64
}

// record is a decoded record body.
type record struct {
	typ  recType
	seq  seqNum
	part uint64  // base
	ops  []op    // commit, base
	end  baseEnd // base-end
}

// uvarint is binary.Uvarint that also refuses an encoding longer than needed, so that every value has one encoding.
func uvarint(b []byte) (uint64, int) {
	v, n := binary.Uvarint(b)
	if n > 1 && b[n-1] == 0 {
		return 0, -n
	}
	return v, n
}

// decoder reads the fields of b in turn. After the first problem, whose reason it keeps, every read returns zero.
type decoder struct {
	b      []byte
	i      int
	short  string // the reason when b ends inside a field
	reason string
	detail string // of the reason, if it has one that the full text of a checkpoint's damage adds
}

func (d *decoder) fail(reason string) {
	if d.reason == "" {
		d.reason = reason
	}
}

func (d *decoder) u8() byte {
	if d.reason != "" {
		return 0
	}
	if d.i == len(d.b) {
		d.fail(d.short)
		return 0
	}
	d.i++
	return d.b[d.i-1]
}

func (d *decoder) uvarint() uint64 {
	if d.reason != "" {
		return 0
	}
	v, n := uvarint(d.b[d.i:])
	switch {
	case n == 0:
		d.fail(d.short)
		return 0
	case n < 0:
		d.fail("bad uvarint")
		return 0
	}
	d.i += n
	return v
}

func (d *decoder) bytes(n uint64) []byte {
	if d.reason != "" {
		return nil
	}
	k, ok := toInt(n)
	if !ok || k > len(d.b)-d.i {
		d.fail(d.short)
		return nil
	}
	d.i += k
	return d.b[d.i-k : d.i]
}
