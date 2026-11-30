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

// lostMarks are the objects and the originals that whiteroom accept-loss has marked lost, by their SHA-256. The zero
// value has none.
type lostMarks struct {
	objects, originals map[[sha256.Size]byte]struct{}
}

func (m lostMarks) has(original bool, sum [sha256.Size]byte) bool {
	set := m.objects
	if original {
		set = m.originals
	}
	_, ok := set[sum]
	return ok
}

// hasHash is has for a hash in the text of Version.Hash; a text that is not one has no mark.
func (m lostMarks) hasHash(original bool, hash string) bool {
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

// lostMarks reads every row of lost. A store of a table schema before 11 has none. A row whose key is not a kind and a
// SHA-256, or whose value is not a time, fails it.
func (t *Tx) lostMarks() (lostMarks, error) {
	if err := t.check(false); err != nil {
		return lostMarks{}, err
	}
	m := lostMarks{objects: map[[sha256.Size]byte]struct{}{}, originals: map[[sha256.Size]byte]struct{}{}}
	var rerr error
	if err := t.b.indexScan(indexLost, nil, func(key, value []byte) bool {
		if len(key) != lostKeyLen || key[0] != lostKeyObject && key[0] != lostKeyOriginal {
			rerr = invalidKey(indexLost, key)
			return false
		}
		if _, err := parseSavedAt(string(value)); err != nil {
			rerr = fmt.Errorf("%s %q: invalid value", indexTableNames[indexLost], key)
			return false
		}
		set := m.objects
		if key[0] == lostKeyOriginal {
			set = m.originals
		}
		set[[sha256.Size]byte(key[1:])] = struct{}{}
		return true
	}); err != nil {
		return lostMarks{}, err
	}
	if rerr != nil {
		return lostMarks{}, rerr
	}
	return m, nil
}

// markLost marks the object, or the original, with the SHA-256 sum lost, with the time of saving of t.
func (t *Tx) markLost(original bool, sum [sha256.Size]byte) error {
	if err := t.check(true); err != nil {
		return err
	}
	if err := t.b.indexPut(indexLost, lostKey(original, sum), []byte(t.savedAt)); err != nil {
		return err
	}
	if t.lost != nil {
		t.lost.Store(true)
	}
	return nil
}

// rememberLost finds out whether the table lost has a row, which the writer remembers (Store.lost) so that a store that has
// none saves with no read of the table.
func (s *Store) rememberLost(ctx context.Context) error {
	found := false
	err := s.View(ctx, func(t *Tx) error {
		return t.b.indexScan(indexLost, nil, func(_, _ []byte) bool {
			found = true
			return false
		})
	})
	if err != nil {
		return err
	}
	s.lost.Store(found)
	return nil
}

// unmarkIfLost removes the mark of the object, or the original, with hash, which the Update has saved again, if the writer
// has seen a mark. A hash that is not one has none.
func (t *Tx) unmarkIfLost(original bool, hash string) error {
	if t.lost == nil || !t.lost.Load() {
		return nil
	}
	sum, err := digest(hash)
	if err != nil {
		return nil
	}
	return t.unmarkLost(original, sum)
}

// unmarkLost removes the mark of the object, or the original, with the SHA-256 sum. If there is none, it does nothing.
func (t *Tx) unmarkLost(original bool, sum [sha256.Size]byte) error {
	if err := t.check(true); err != nil {
		return err
	}
	key := lostKey(original, sum)
	if _, ok, err := t.b.indexGet(indexLost, key); err != nil || !ok {
		return err
	}
	return t.b.indexDelete(indexLost, key)
}
