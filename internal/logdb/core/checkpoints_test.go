//go:build linux && cgo && whiteroom_core

package core

import (
	"bytes"
	"fmt"
	"testing"
	"unsafe"
)

// smallCheckpoint is the body of a checkpoint with two tables, three keys and two objects; k2 is the second key of the
// first table.
func smallCheckpoint(k2 string) []byte {
	b := AppendCkpHead(nil, CkpHead{NextEvent: 5, Events: 2, Tables: 2})
	b = AppendCkpTable(b, 1, 2)
	b = AppendCkpEntry(b, []byte("a"), []byte("1"))
	b = AppendCkpEntry(b, []byte(k2), nil)
	b = AppendCkpTable(b, 7, 1)
	b = AppendCkpEntry(b, nil, []byte("x"))
	b = AppendUvarint(b, 2)
	var h1, h2 [32]byte
	h1[0], h2[0] = 1, 2
	b = AppendCkpObject(b, &h1, PlaceInline, 3, 80, 10)
	return AppendCkpObject(b, &h2, PlaceFile, 0, 0, 1<<40)
}

// ckpElem is an element of a checkpoint body as it was written: what the cursor must give back for it.
type ckpElem struct {
	item     CkpItem // the kind, and the numbers that are not places in the body
	key, val []byte
	hash     [32]byte
}

// bigCheckpoint is the body of a checkpoint with 3 tables of 30 entries and 80 objects, which are 174 elements: a call
// of the cursor of 64 elements does not read it all.
func bigCheckpoint() ([]byte, []ckpElem) { return makeCheckpoint(30, 80) }

// hugeCheckpoint is the body of a checkpoint with 3 tables of 700 entries and 150 objects, which are 2254 elements: more
// than the two calls of the core that a batch of 1025 or 2048 takes, and the three that one of 1024 or less takes.
func hugeCheckpoint() ([]byte, []ckpElem) { return makeCheckpoint(700, 150) }

func makeCheckpoint(entries, objects int) ([]byte, []ckpElem) {
	b := AppendCkpHead(nil, CkpHead{NextEvent: 9, Events: 4, Tables: 3})
	var elems []ckpElem
	for _, id := range []uint32{2, 5, 300} {
		b = AppendCkpTable(b, id, uint64(entries))
		elems = append(elems, ckpElem{item: CkpItem{Kind: CkpTable, ID: uint64(id), Count: uint64(entries)}})
		for k := range entries {
			key, val := fmt.Appendf(nil, "key-%04d", k), bytes.Repeat([]byte{byte(k)}, k%40)
			b = AppendCkpEntry(b, key, val)
			elems = append(elems, ckpElem{item: CkpItem{Kind: CkpEntry}, key: key, val: val})
		}
	}
	b = AppendUvarint(b, uint64(objects))
	elems = append(elems, ckpElem{item: CkpItem{Kind: CkpObjects, Count: uint64(objects)}})
	for k := range objects {
		var h [32]byte
		h[0], h[31] = byte(k), byte(k)
		it := CkpItem{Kind: CkpObject, Placement: PlaceFile, Size: uint64(k) << 33}
		if k%2 == 0 {
			it = CkpItem{Kind: CkpObject, Placement: PlaceInline, Seg: 3, Off: 100 + uint64(k), Size: 1 + uint64(k)}
		}
		b = AppendCkpObject(b, &h, it.Placement, it.Seg, it.Off, it.Size)
		elems = append(elems, ckpElem{item: it, hash: h})
	}
	return b, elems
}

// sameElem checks that the item is the element, with the key, the value and the hash at the places that it gives.
func sameElem(t *testing.T, body []byte, i int, it CkpItem, e ckpElem) {
	t.Helper()
	switch e.item.Kind {
	case CkpEntry:
		if !bytes.Equal(body[it.KeyOff:it.KeyOff+it.KeyLen], e.key) || !bytes.Equal(body[it.ValOff:it.ValOff+it.ValLen], e.val) {
			t.Fatalf("element %d: %+v, key %q and value %q were written", i, it, e.key, e.val)
		}
	case CkpObject:
		if !bytes.Equal(body[it.HashOff:it.HashOff+32], e.hash[:]) {
			t.Fatalf("element %d: %+v, hash %x was written", i, it, e.hash)
		}
	}
	it.KeyOff, it.KeyLen, it.ValOff, it.ValLen, it.HashOff = 0, 0, 0, 0, 0
	if it != e.item {
		t.Fatalf("element %d: %+v, written %+v", i, it, e.item)
	}
}

// walkCheckpoint reads body to its end or to its failure with calls of Next that ask for batch elements, and returns the
// elements that it got and the reason of the failure.
func walkCheckpoint(t *testing.T, body []byte, batch int) ([]CkpItem, string) {
	t.Helper()
	cur, _, f := BeginCheckpoint(body)
	if f != nil {
		return nil, f.Reason(body)
	}
	var items []CkpItem
	buf := make([]CkpItem, batch)
	for {
		n, done, f := cur.Next(Params{3, 1 << 20}, 3, body, buf)
		items = append(items, buf[:n]...)
		if f != nil {
			return items, f.Reason(body)
		}
		if done {
			if n, d, f := cur.Next(Params{3, 1 << 20}, 3, body, buf); n != 0 || !d || f != nil {
				t.Fatalf("after the end: %d elements, done %v, %v", n, d, f)
			}
			return items, ""
		}
		if n == 0 {
			t.Fatalf("batch %d: no element and no end after %d elements", batch, len(items))
		}
	}
}

// TestCheckpointsGo reads bodies of more than a call of the core (CkpBatch elements) holds, with batches of every size
// around 64 and CkpBatch, and refuses broken bodies in the same way whatever the batch is: the state that the cursor
// carries from one call to the next is the order of the tables, the keys and the hashes, and a key that is out of order.
func TestCheckpointsGo(t *testing.T) {
	body, elems := bigCheckpoint()
	hugeBody, hugeElems := hugeCheckpoint()
	if len(hugeElems) <= 2*CkpBatch {
		t.Fatalf("%d elements are not more than two calls of %d", len(hugeElems), CkpBatch)
	}
	for _, batch := range []int{1, 2, 3, 63, 64, 65, 100, 1000, CkpBatch - 1, CkpBatch, CkpBatch + 1, 2 * CkpBatch} {
		for _, c := range []struct {
			body  []byte
			elems []ckpElem
		}{{body, elems}, {hugeBody, hugeElems}} {
			if _, head, f := BeginCheckpoint(c.body); f != nil || head != (CkpHead{NextEvent: 9, Events: 4, Tables: 3}) {
				t.Fatalf("BeginCheckpoint: %+v, %v", head, f)
			}
			items, reason := walkCheckpoint(t, c.body, batch)
			if reason != "" || len(items) != len(c.elems) {
				t.Fatalf("batch %d: %d elements, %q, want %d", batch, len(items), reason, len(c.elems))
			}
			for i, it := range items {
				sameElem(t, c.body, i, it, c.elems[i])
			}
		}
	}

	small := func(keys ...string) []byte {
		b := AppendCkpHead(nil, CkpHead{NextEvent: 5, Events: 2, Tables: 1})
		b = AppendCkpTable(b, 1, uint64(len(keys)))
		for _, k := range keys {
			b = AppendCkpEntry(b, []byte(k), nil)
		}
		return AppendUvarint(b, 0)
	}
	var h1, h2 [32]byte
	h1[0], h2[0] = 1, 2
	objects := func(hs ...*[32]byte) []byte {
		b := AppendCkpHead(nil, CkpHead{NextEvent: 5, Events: 2, Tables: 0})
		b = AppendUvarint(b, uint64(len(hs)))
		for _, h := range hs {
			b = AppendCkpObject(b, h, PlaceFile, 0, 0, 1)
		}
		return b
	}
	tables := AppendCkpHead(nil, CkpHead{NextEvent: 5, Events: 2, Tables: 2})
	for _, id := range []uint32{5, 4} {
		tables = AppendCkpTable(tables, id, 1)
		tables = AppendCkpEntry(tables, []byte("a"), nil)
	}
	tables = AppendUvarint(tables, 0)
	for _, c := range []struct {
		name string
		body []byte
		want string
	}{
		{"keys, one violation", small("b", "a"), `keys out of order: "a" after "b"`},
		{"keys, equal", small("a", "a"), `keys out of order: "a" after "a"`},
		// The first pair that is out of order is the one that is named.
		{"keys, descending", small("c", "b", "a"), `keys out of order: "b" after "c"`},
		{"keys, descending, equal", small("b", "a", "a"), `keys out of order: "a" after "b"`},
		{"keys, three pairs", small("b", "a", "c", "a"), `keys out of order: "a" after "b"`},
		{"keys, in order", small("a", "b", "c"), ""},
		{"tables", tables, "tables out of order: 4 after 5"},
		{"objects", objects(&h2, &h1), fmt.Sprintf("object %x out of order", h1)},
		{"objects, equal", objects(&h1, &h1), fmt.Sprintf("object %x out of order", h1)},
		{"objects, in order", objects(&h1, &h2), ""},
		{"cut, in the big body", body[:len(body)-40], "truncated body"},
		{"trailing byte, in the big body", append(bytes.Clone(body), 0), "trailing bytes"},
		{"cut, in the huge body", hugeBody[:len(hugeBody)-40], "truncated body"},
		{"trailing byte, in the huge body", append(bytes.Clone(hugeBody), 0), "trailing bytes"},
	} {
		var first []CkpItem
		for i, batch := range []int{3000, 1, 2, 3, 64, 65, CkpBatch, CkpBatch + 1, 2 * CkpBatch} {
			items, reason := walkCheckpoint(t, c.body, batch)
			if reason != c.want {
				t.Errorf("%s, batch %d: %q, want %q", c.name, batch, reason, c.want)
			}
			if i == 0 {
				first = items
			} else if len(items) != len(first) || !equalItems(items, first) {
				t.Errorf("%s, batch %d: %d elements, %d with batch 3000", c.name, batch, len(items), len(first))
			}
		}
	}
}

// TestCkpCursorNextAllocs checks that a cursor that has begun a body takes no allocation to read it, in calls that
// fill out and more calls than the cursor makes of the core at once.
func TestCkpCursorNextAllocs(t *testing.T) {
	body, elems := bigCheckpoint()
	cur, _, f := BeginCheckpoint(body)
	if f != nil {
		t.Fatal(f)
	}
	start := cur.c
	out := make([]CkpItem, 50)
	got := 0
	walk := func() {
		cur.c, got = start, 0
		for {
			n, done, f := cur.Next(Params{3, 1 << 20}, 3, body, out)
			if f != nil {
				t.Fatal(f)
			}
			got += n
			if done {
				return
			}
		}
	}
	if allocs := testing.AllocsPerRun(20, walk); allocs != 0 || got != len(elems) {
		t.Fatalf("%v allocations per walk of %d elements, want 0 of %d", allocs, got, len(elems))
	}
}

func equalItems(a, b []CkpItem) bool {
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestGuardsCheckpoints calls the entry points of the checkpoint with bad arguments, forged cursors and writers that
// have too little room.
func TestGuardsCheckpoints(t *testing.T) {
	good := &Params{3, 1 << 20}
	body := smallCheckpoint("b")
	sizes := map[string]uint64{"failure": abi(2), "head": abi(11), "cursor": abi(12), "item": abi(13)}
	f := sentinel(sizes["failure"])
	items := make([]uint64, 64*sizes["item"]/8)
	var got uint64
	var done uint32
	next := func(c *CkpCursor, b []byte, p *Params, capacity uint64, it unsafe.Pointer) int {
		refill(f)
		got, done = 7, 7
		return ckpNextRaw(unsafe.Pointer(unsafe.SliceData(b)), uint64(len(b)), 3, p, unsafe.Pointer(&c.c), it, capacity, &got,
			&done, unsafe.Pointer(&f[0]))
	}
	ip := unsafe.Pointer(&items[0])
	begin := func() *CkpCursor {
		c, _, fail := BeginCheckpoint(body)
		if fail != nil {
			t.Fatal(fail)
		}
		return c
	}

	// A cursor that is in a table, after its first key, so that it has the key that the next one is compared with.
	mid := begin()
	if st := next(mid, body, good, 2, ip); st != statusOK || got != 2 {
		t.Fatalf("two elements: %d, %d", st, got)
	}
	if mid.c.section != 1 || mid.c.has_prev_key != 1 {
		t.Fatalf("the cursor after two elements: %+v", mid.c)
	}
	for _, c := range []struct {
		name string
		mut  func(c *CkpCursor)
	}{
		{"check", func(c *CkpCursor) { c.c.check++ }},
		{"len", func(c *CkpCursor) { c.c.len++ }},
		{"pos past the end", func(c *CkpCursor) { c.c.pos = c.c.len + 1 }},
		{"section 4", func(c *CkpCursor) { c.c.section = 4 }},
		{"entries without keys", func(c *CkpCursor) { c.c.keys_left = 0 }},
		{"prev key past the end", func(c *CkpCursor) { c.c.prev_key_off = c.c.len }},
		{"prev key too long", func(c *CkpCursor) { c.c.prev_key_len = c.c.len }},
		{"prev key flag 2, far", func(c *CkpCursor) { c.c.has_prev_key = 2; c.c.prev_key_off = 1 << 62 }},
		{"prev key flag 2, past the end", func(c *CkpCursor) {
			c.c.has_prev_key = 2
			c.c.prev_key_off = c.c.len - 1
			c.c.prev_key_len = 2
		}},
		{"no prev key, far", func(c *CkpCursor) { c.c.has_prev_key = 0; c.c.prev_key_off = 1 << 63 }},
		{"viol, key past the end", func(c *CkpCursor) { c.c.viol = 1; c.c.viol_key_off = c.c.len + 1 }},
		{"viol, prev past the end", func(c *CkpCursor) { c.c.viol = 1; c.c.viol_prev_len = c.c.len + 1 }},
		{"viol 3, far", func(c *CkpCursor) { c.c.viol = 3; c.c.viol_key_len = 1 << 61 }},
		{"prev hash at the end", func(c *CkpCursor) { c.c.has_prev_hash = 1; c.c.prev_hash_off = c.c.len - 31 }},
		{"no prev hash, far", func(c *CkpCursor) { c.c.prev_hash_off = c.c.len + 1 }},
	} {
		forged := &CkpCursor{c: mid.c}
		c.mut(forged)
		if st := next(forged, body, good, 4, ip); st != statusBadCall || got != 0 || done != 0 || !zeroPrefix(f, sizes["failure"]) {
			t.Errorf("forged cursor, %s: %d, got %d, done %d", c.name, st, got, done)
		}
	}

	// A cursor that says that it is done answers so, whatever else it holds.
	finished := &CkpCursor{c: mid.c}
	finished.c.section = 3
	if st := next(finished, body, good, 4, ip); st != statusOK || got != 0 || done != 1 {
		t.Errorf("a cursor in the last section: %d, got %d, done %d", st, got, done)
	}

	// A cursor is checked for the length of the body and for the places in it: that of another body of the same length
	// is taken, and reads that body.
	other := smallCheckpoint("c")
	if len(other) != len(body) {
		t.Fatal("the bodies differ in length")
	}
	if st := next(begin(), other, good, 64, ip); st != statusOK || got != 8 || done != 1 {
		t.Errorf("a cursor of another body of the same length: %d, got %d, done %d", st, got, done)
	}

	n := uint64(len(body))
	bp := unsafe.Pointer(&body[0])
	fp := unsafe.Pointer(&f[0])
	for _, c := range []struct {
		name string
		st   int
	}{
		{"NULL items", next(begin(), body, good, 4, nil)},
		{"capacity over 2^20", next(begin(), body, good, 1<<20+1, ip)},
		{"NULL params", next(begin(), body, nil, 4, ip)},
		{"bad params", next(begin(), body, &Params{0, 100}, 4, ip)},
		{"length over 2^60", ckpNextRaw(bp, 1<<60+1, 3, good, unsafe.Pointer(&begin().c), ip, 4, &got, &done, fp)},
		{"NULL got", ckpNextRaw(bp, n, 3, good, unsafe.Pointer(&begin().c), ip, 4, nil, &done, fp)},
		{"NULL done", ckpNextRaw(bp, n, 3, good, unsafe.Pointer(&begin().c), ip, 4, &got, nil, fp)},
		{"NULL failure", ckpNextRaw(bp, n, 3, good, unsafe.Pointer(&begin().c), ip, 4, &got, &done, nil)},
		{"NULL cursor", ckpNextRaw(bp, n, 3, good, nil, ip, 4, &got, &done, fp)},
	} {
		if c.st != statusBadCall {
			t.Errorf("next, %s: %d", c.name, c.st)
		}
	}

	cur, head := sentinel(sizes["cursor"]), sentinel(sizes["head"])
	for _, c := range []struct {
		name string
		b    unsafe.Pointer
		n    uint64
	}{{"NULL body", nil, 8}, {"body over 2^60", bp, 1<<60 + 1}} {
		refill(cur)
		refill(head)
		if st := ckpBeginRaw(c.b, c.n, unsafe.Pointer(&cur[0]), unsafe.Pointer(&head[0]), fp); st != statusBadCall ||
			!zeroPrefix(cur, sizes["cursor"]) || !zeroPrefix(head, sizes["head"]) {
			t.Errorf("begin, %s: %d", c.name, st)
		}
	}

	// The writers, with arguments that they refuse and room that is one byte short.
	out := make([]byte, 64+8192)
	op := unsafe.Pointer(&out[0])
	var w uint64
	key := make([]byte, 4097)
	kp := unsafe.Pointer(&key[0])
	hash := make([]byte, 32)
	hp := unsafe.Pointer(&hash[0])
	for _, c := range []struct {
		name string
		st   int
	}{
		{"entry, key of 4097", ckpEntryPutRaw(op, 8192, kp, 4097, nil, 0, &w)},
		{"entry, small", ckpEntryPutRaw(op, 4, kp, 3, nil, 0, &w)},
		{"entry, one byte short", ckpEntryPutRaw(op, 1+3+1+1-1, kp, 3, nil, 0, &w)},
		{"entry, key overlaps out", ckpEntryPutRaw(op, 64, unsafe.Pointer(&out[2]), 3, nil, 0, &w)},
		{"entry, value overlaps out", ckpEntryPutRaw(op, 64, nil, 0, unsafe.Pointer(&out[2]), 3, &w)},
		{"entry, NULL key", ckpEntryPutRaw(op, 64, nil, 3, nil, 0, &w)},
		{"entry, NULL written", ckpEntryPutRaw(op, 64, nil, 0, nil, 0, nil)},
		{"object, placement 0", ckpObjectPutRaw(op, 64, hp, 32, 0, 0, 0, 1, &w)},
		{"object, placement 3", ckpObjectPutRaw(op, 64, hp, 32, 3, 0, 0, 1, &w)},
		{"object, placement 258", ckpObjectPutRaw(op, 64, hp, 32, 258, 0, 0, 1, &w)},
		{"object, file with a segment", ckpObjectPutRaw(op, 64, hp, 32, 2, 1, 0, 1, &w)},
		{"object, file of 2^63", ckpObjectPutRaw(op, 64, hp, 32, 2, 0, 0, 1<<63, &w)},
		{"object, hash of 31", ckpObjectPutRaw(op, 64, hp, 31, 1, 1, 80, 1, &w)},
		{"object, one byte short", ckpObjectPutRaw(op, 32+1+1+1+1-1, hp, 32, 1, 1, 80, 1, &w)},
		{"object, hash overlaps out", ckpObjectPutRaw(op, 64, unsafe.Pointer(&out[8]), 32, 1, 1, 80, 1, &w)},
		{"table 0", ckpTablePutRaw(op, 20, 0, 1, &w)},
		{"table, one byte short", ckpTablePutRaw(op, 1, 1, 1, &w)},
		{"head, one byte short", ckpHeadPutRaw(op, 2, unsafe.Pointer(&[3]uint64{1, 1, 1}), &w)},
		{"head, NULL head", ckpHeadPutRaw(op, 30, nil, &w)},
	} {
		if c.st != statusBadCall {
			t.Errorf("%s: %d", c.name, c.st)
		}
	}
}
