package store

import (
	"context"
	"crypto/sha256"
	"fmt"
)

// The first byte of a key of the table lost: an object, or an original.
const (
	lostKeyObject   byte = 0x00
	lostKeyOriginal byte = 0x01
)

// lostKeyLen is the length of a key of lost: the kind and a SHA-256.
const lostKeyLen = 1 + sha256.Size

// acceptedMarks are the objects and the originals that whiteroom accept-loss has marked lost, by their SHA-256. The
// zero value has none.
type acceptedMarks struct {
	objects, originals map[[sha256.Size]byte]struct{}
}

func (m acceptedMarks) has(original bool, sum [sha256.Size]byte) bool {
	set := m.objects
	if original {
		set = m.originals
	}
	_, ok := set[sum]
	return ok
}

// hasHash is has for a hash in the text of Version.Hash; a text that is not one has no mark.
func (m acceptedMarks) hasHash(original bool, hash string) bool {
	sum, err := digest(hash)
	return err == nil && m.has(original, sum)
}

func lostKey(original bool, sum [sha256.Size]byte) []byte {
	kind := lostKeyObject
	if original {
		kind = lostKeyOriginal
	}
	return append([]byte{kind}, sum[:]...)
}

// acceptedMarks reads every row of lost. A store of a table schema before 11 has none. A row whose key is not a kind
// and a SHA-256, or whose value is not a time, fails it.
func (t *Tx) acceptedMarks() (acceptedMarks, error) {
	if err := t.check(false); err != nil {
		return acceptedMarks{}, err
	}
	m := acceptedMarks{objects: map[[sha256.Size]byte]struct{}{}, originals: map[[sha256.Size]byte]struct{}{}}
	var rerr error
	if err := t.b.rowScan(rowLost, nil, func(key, value []byte) bool {
		if len(key) != lostKeyLen || key[0] != lostKeyObject && key[0] != lostKeyOriginal {
			rerr = invalidKey(rowLost, key)
			return false
		}
		if _, err := parseSavedAt(string(value)); err != nil {
			rerr = fmt.Errorf("%s %q: invalid value", rowTableNames[rowLost], key)
			return false
		}
		set := m.objects
		if key[0] == lostKeyOriginal {
			set = m.originals
		}
		set[[sha256.Size]byte(key[1:])] = struct{}{}
		return true
	}); err != nil {
		return acceptedMarks{}, err
	}
	if rerr != nil {
		return acceptedMarks{}, rerr
	}
	return m, nil
}

// markAccepted marks the object, or the original, with the SHA-256 sum lost, with the time of saving of t.
func (t *Tx) markAccepted(original bool, sum [sha256.Size]byte) error {
	if err := t.check(true); err != nil {
		return err
	}
	if err := t.b.rowPut(rowLost, lostKey(original, sum), []byte(t.savedAt)); err != nil {
		return err
	}
	if t.hasAccepted != nil {
		t.hasAccepted.Store(true)
	}
	return nil
}

// rememberAccepted finds out whether the table lost has a row, which the writer remembers (Store.hasAccepted) so that a store that has
// none saves with no read of the table.
func (s *Store) rememberAccepted(ctx context.Context) error {
	found := false
	err := s.View(ctx, func(t *Tx) error {
		return t.b.rowScan(rowLost, nil, func(_, _ []byte) bool {
			found = true
			return false
		})
	})
	if err != nil {
		return err
	}
	s.hasAccepted.Store(found)
	return nil
}

// unmarkIfAccepted removes the mark of the object, or the original, with hash, which the Update has saved again, if the writer
// has seen a mark. A hash that is not one has none.
func (t *Tx) unmarkIfAccepted(original bool, hash string) error {
	if t.hasAccepted == nil || !t.hasAccepted.Load() {
		return nil
	}
	sum, err := digest(hash)
	if err != nil {
		return nil
	}
	return t.unmarkAccepted(original, sum)
}

// unmarkAccepted removes the mark of the object, or the original, with the SHA-256 sum. If there is none, it does
// nothing.
func (t *Tx) unmarkAccepted(original bool, sum [sha256.Size]byte) error {
	if err := t.check(true); err != nil {
		return err
	}
	key := lostKey(original, sum)
	if _, ok, err := t.b.rowGet(rowLost, key); err != nil || !ok {
		return err
	}
	return t.b.rowDelete(rowLost, key)
}
