package logdb

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"maps"
	"path"
	"slices"
)

// Rewrite says what a compaction keeps of the state, and how it changes it. A nil function keeps everything.
type Rewrite struct {
	// Value returns the value to keep for key in table, or false to drop the key. It must not change value.
	Value func(table uint32, key, value []byte) (newValue []byte, keep bool)
	// Event returns the data to keep for the event e, which keeps its number and sequence number, or false to drop it.
	Event func(e Event) (data []byte, keep bool)
	// Object reports whether to keep the object hash. The file of an object that it drops stays until a GC. A compaction
	// may ask it more than once for a hash, and it must answer the same.
	Object func(hash [32]byte) (keep bool)
}

// baseBytes is about the size of the ops of a base record; an op that is larger goes alone. It is a var so that tests
// can lower it.
var baseBytes = 4 << 20

// compact writes the state, as r changes it, as the base of a new generation, goes on in that generation, and removes
// the old one. If the first segment of the old generation is not of this program's version, as it is not in the first
// compaction after an upgrade, it first writes again the files of the objects that it keeps that are of the previous
// version, and syncs the directories of every file that it has looked at, and fails, before it makes the new generation,
// if it cannot; else it touches no file of an object. A store that has no commit and whose first segment is empty has no
// new generation to make: that segment is replaced, if it is of the previous version. The caller holds sem, and no other
// process uses the store. A crash at any point leaves the old generation, with the new one incomplete, or the new one
// complete, which Open then takes. An error before the base-end is written leaves the store in the old generation and
// usable, unless a sync failed; from its WriteAt on, an error stops the store, as a failed sync does: whether the new
// generation is complete is then not known.
func (db *DB) compact(ctx context.Context, r Rewrite) error {
	switch {
	case db.closed.Load():
		return errClosed
	case db.failed != nil:
		return db.failed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	old := db.cur.Load()
	// The first segment is read before anything is written: readLog fails the same way if it is refused. A generation
	// whose first segment is of the version V has no object file older than V, so that is all that the pass needs to know.
	base, err := db.baseVersion(old.gen)
	if err != nil {
		return err
	}
	if old.seq == 0 {
		// A new generation for nothing is not made, and there is no checkpoint of it: the store of whiteroom-db init
		// keeps its generation, and a first segment of the previous version, which only a writer's first commit would
		// replace, goes now, as the next release refuses it. A generation that a repair has written has a base: it is
		// compacted as any other.
		switch {
		case base == currentVersion():
			return nil
		case old.gen == 1 && db.seg.records == 0:
			return db.writer().replaceEmpty()
		}
	}
	return db.writer().compact(ctx, old, r, base != currentVersion())
}

func (db *DB) newCompaction(old *state, r Rewrite) *compaction {
	return &compaction{db: db, old: old, r: r, own: new(owner),
		st: &state{gen: old.gen + 1, seq: old.seq, tables: tableMap{}, nextEvent: 1}}
}

func newGoCompaction(db *DB, old *state, r Rewrite) *goCompaction {
	c := &goCompaction{compaction: db.newCompaction(old, r)}
	c.sink = c.write
	return c
}

// commit writes the new generation up to its base-end, the commit point, and abandons its files if it fails.
func (c *goCompaction) commit(ctx context.Context) error {
	if err := c.writeBase(ctx); err != nil {
		c.abandon()
		return err
	}
	if err := c.writeEnd(); err != nil {
		c.abandon()
		return err
	}
	return nil
}

// removeOthers removes the segments of the generations other than gen: incomplete newer ones, which a compaction that
// failed has left, and older ones. It removes the last one first and syncs log/ after each, so that a crash leaves no
// gap in a newer generation. It returns how many it has removed.
func (db *DB) removeOthers(gen genNum) (int, error) {
	segs, err := listSegments(db.fsys)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, s := range slices.Backward(segs) {
		if s.gen == gen {
			continue
		}
		if err := db.fsys.Remove(s.name); err != nil {
			return n, err
		}
		n++
		if err := db.fsys.SyncDir("log"); err != nil {
			return n, db.fail(err)
		}
	}
	return n, nil
}

// compaction is what the writers of the base of a new generation share: the Go writer, goCompaction, and the core's
// driver, which directs the writes with the core: the old state, what it keeps, the new state as the frames make it, and
// the bookkeeping of the frames.
type compaction struct {
	db   *DB
	old  *state
	r    Rewrite
	st   *state // the state of the new generation, as recovery makes it of the records written so far
	own  *owner
	segs []*segment // of the new generation
	part uint64
	ops  []op // of the next base record
	size int

	// sink takes the frames of the base: the Go writer's write, or the core's driver's frame.
	sink func(body []byte, rec *record, end bool) error

	// A repair's. events gives the events that the old state keeps, if they are not in its log; puts, in the order of
	// their tables and keys, and added, with their numbers and sequence number, go in the base besides what the old
	// state has.
	events func(ctx context.Context, fn func(p *op) error) error
	puts   []op
	added  []op
}

// goCompaction is the compaction that the Go code writes.
type goCompaction struct {
	*compaction

	// files is whether to write again the files of the objects of the previous version: a compaction of a generation
	// whose first segment is of this version has none, and a repair always looks.
	files bool

	// removed counts the segments of the old generation that finish has removed.
	removed int
}

func (c *compaction) last() *segment {
	return c.segs[len(c.segs)-1]
}

// abandon closes the files of the new generation, which is not complete. They stay, for the next compaction to remove.
func (c *goCompaction) abandon() {
	for _, s := range c.segs {
		_ = s.f.Close()
	}
}

// writeBase writes the base records of the new generation, and syncs them: the tables, the objects and the events of
// the old one, as c.r changes them.
func (c *goCompaction) writeBase(ctx context.Context) error {
	if err := c.upgradeFiles(ctx); err != nil {
		return err
	}
	seg, err := createSegment(c.db.codec, c.db.fsys, c.st.gen, 1, c.st.seq)
	if err != nil {
		return err
	}
	c.segs = append(c.segs, seg)
	c.st.logBytes = segHeaderSize
	if err := c.durable(seg); err != nil {
		return err
	}
	if err := c.fill(ctx); err != nil {
		return err
	}
	if err := c.last().f.Sync(); err != nil {
		return c.db.fail(err)
	}
	return c.db.hook("compact:base")
}

// fill adds the tables, the objects and the events to the base, and writes what is left.
func (c *compaction) fill(ctx context.Context) error {
	for _, add := range []func(context.Context) error{c.addTables, c.addObjects, c.addEvents, c.flush} {
		if err := add(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (c *compaction) addTables(ctx context.Context) error {
	puts := c.puts
	for _, id := range c.tableIDs() {
		n := 0
		for n < len(puts) && puts[n].table == id {
			n++
		}
		var mine []op // the puts in the table id
		mine, puts = puts[:n], puts[n:]
		var err error
		c.old.tables[id].Ascend("", func(k string, v []byte) bool {
			for len(mine) > 0 && mine[0].key <= k {
				p := mine[0]
				mine = mine[1:]
				if err = c.add(ctx, p); err != nil || p.key == k {
					return err == nil // a put takes the place of the row with its key
				}
			}
			v = v[:len(v):len(v)]
			if c.r.Value != nil {
				nv, keep := c.r.Value(id, []byte(k), v)
				if !keep {
					return true
				}
				v = clone(nv)
			}
			err = c.add(ctx, op{code: opPut, table: id, key: k, value: v})
			return err == nil
		})
		if err != nil {
			return err
		}
		for _, p := range mine {
			if err := c.add(ctx, p); err != nil {
				return err
			}
		}
	}
	return nil
}

// tableIDs returns the tables that the old state has and those that the puts are in, in ascending order.
func (c *compaction) tableIDs() []uint32 {
	ids := slices.Sorted(maps.Keys(c.old.tables))
	for _, p := range c.puts {
		if i, found := slices.BinarySearch(ids, p.table); !found {
			ids = slices.Insert(ids, i, p.table)
		}
	}
	return ids
}

// addObjects adds the objects that c.r keeps: those in records with their data, which it reads from the old segments
// and checks, so that a damaged byte does not get a valid CRC in the new generation; those in files with their size.
func (c *compaction) addObjects(ctx context.Context) error {
	var err error
	c.old.objects.Ascend("", func(k string, loc objLoc) bool {
		hash := [32]byte([]byte(k))
		if c.r.Object != nil && !c.r.Object(hash) {
			return true
		}
		p := op{code: opFile, hash: hash, size: loc.size}
		if loc.placement == placeInline {
			var data []byte
			if data, err = c.db.readObject(c.old.gen, hash, loc); err != nil {
				return false
			}
			if got := sha256.Sum256(data); got != hash {
				err = fmt.Errorf("object %x: the data has the hash %x", hash[:], got[:])
				return false
			}
			p = op{code: opInline, hash: hash, value: data}
		}
		err = c.add(ctx, p)
		return err == nil
	})
	return err
}

// upgradeFiles is the pass over the files of the objects that c.r keeps, if c.files: a file of the previous version, whose
// data has its hash, is written again as this program's version; any other file that is not of this version fails it,
// before anything of the new generation is made. So a generation whose first segment is of the version V has no object
// file older than V, which Verify and Salvage rely on. It then syncs the directory of every file that it has looked at,
// once, whether it wrote the file or found it written: a file that an attempt that failed, or was killed, has written
// again is renamed over its name, and no sync of that attempt may have reached its directory.
func (c *goCompaction) upgradeFiles(ctx context.Context) error {
	if !c.files {
		return nil
	}
	var dirs []string // in ascending order, as the hashes are
	if err := c.eachFile(ctx, func(hash [32]byte, size int64) error {
		dir, err := c.upgradeObjectFile(hash, size)
		if err != nil {
			return err
		}
		if len(dirs) == 0 || dirs[len(dirs)-1] != dir {
			dirs = append(dirs, dir)
		}
		return nil
	}); err != nil {
		return err
	}
	for _, dir := range dirs {
		if err := c.db.fsys.SyncDir(dir); err != nil {
			return c.db.fail(err)
		}
	}
	return nil
}

// eachFile calls fn for each object of the old state that is in a file and that c.r keeps, in the order of the hashes,
// until fn fails or ctx ends, and returns that error.
func (c *compaction) eachFile(ctx context.Context, fn func(hash [32]byte, size int64) error) error {
	var err error
	c.old.objects.Ascend("", func(k string, loc objLoc) bool {
		hash := [32]byte([]byte(k))
		if loc.placement == placeInline || c.r.Object != nil && !c.r.Object(hash) {
			return true
		}
		if err = ctx.Err(); err != nil {
			return false
		}
		err = fn(hash, loc.size)
		return err == nil
	})
	return err
}

// upgradeObjectFile writes the file of the object hash again, as this program's version, if it is of the version
// before, and returns its directory, also for a file of this program's version. Any other file fails the compaction
// with the error of previousObjectFile.
func (c *goCompaction) upgradeObjectFile(hash [32]byte, size int64) (string, error) {
	db := c.db
	name := objName(hash)
	data, old, err := db.previousObjectFile(hash, size)
	if err != nil {
		return "", err
	}
	if old {
		if err := db.writeObjectFile(name, data); err != nil {
			return "", err
		}
	}
	return path.Dir(name), nil
}

// addEvents adds the events that c.r keeps, which it reads from the log of the old generation, or gets from c.events,
// and then the events of c.added.
func (c *compaction) addEvents(ctx context.Context) error {
	var err error
	if c.events != nil {
		err = c.events(ctx, func(p *op) error { return c.addEvent(ctx, p) })
	} else {
		err = readLog(ctx, c.db.codec, c.db.handles, c.old, func(lr logRecord) (bool, error) {
			for i := range lr.rec.ops {
				if p := &lr.rec.ops[i]; p.code == opEvent {
					if err := c.addEvent(ctx, p); err != nil {
						return false, err
					}
				}
			}
			return true, nil
		})
	}
	if err != nil {
		return err
	}
	for _, p := range c.added {
		if err := c.add(ctx, p); err != nil {
			return err
		}
	}
	return nil
}

// addEvent adds the event p of the old state, as c.r changes it, unless c.r drops it.
func (c *compaction) addEvent(ctx context.Context, p *op) error {
	data := p.value[:len(p.value):len(p.value)]
	if c.r.Event != nil {
		d, keep := c.r.Event(Event{Number: p.number, Seq: uint64(p.seq), Data: clone(p.value)})
		if !keep {
			return nil
		}
		data = clone(d)
	}
	return c.add(ctx, op{code: opEvent, number: p.number, seq: p.seq, value: data})
}

// add adds p to the next base record, which it writes first if p would take it past baseBytes.
func (c *compaction) add(ctx context.Context, p op) error {
	n := len(p.key) + len(p.value) + 64 // with the hash and the varints of an op
	if len(c.ops) > 0 && c.size+n > baseBytes {
		if err := c.flush(ctx); err != nil {
			return err
		}
	}
	c.ops = append(c.ops, p)
	c.size += n
	return nil
}

// flush writes the ops that add has collected as a base record.
func (c *compaction) flush(ctx context.Context) error {
	if len(c.ops) == 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	rec := record{typ: recBase, seq: c.st.seq, part: c.part, ops: c.ops}
	if err := c.put(c.db.codec.appendBase(nil, c.st.seq, c.part, c.ops), &rec, false); err != nil {
		return err
	}
	c.part++
	clear(c.ops)
	c.ops, c.size = c.ops[:0], 0
	return nil
}

// writeEnd writes the base-end and syncs it: the commit point of the compaction.
func (c *goCompaction) writeEnd() error {
	body, rec := c.endRecord()
	if err := c.write(body, &rec, true); err != nil {
		return err
	}
	if err := c.last().f.Sync(); err != nil {
		return c.db.fail(err)
	}
	// The new generation is complete: from here on the hooks can only block.
	_ = c.db.hook("compact:base-end")
	return nil
}

// endRecord returns the body and the record of the base-end.
func (c *compaction) endRecord() ([]byte, record) {
	keys := 0
	for _, m := range c.st.tables {
		keys += m.Len()
	}
	e := baseEnd{parts: c.part, keys: fromInt(keys), objects: fromInt(c.st.objects.Len()), events: c.st.events,
		nextEvent: max(c.old.nextEvent, c.st.nextEvent)}
	return c.db.codec.appendBaseEnd(nil, c.st.seq, e), record{typ: recBaseEnd, seq: c.st.seq, end: e}
}

// put hands a frame of the base to the sink.
func (c *compaction) put(body []byte, rec *record, end bool) error {
	return c.sink(body, rec, end)
}

// write appends the frame of body, which holds rec, to the new generation, in a new segment if it does not fit in the
// last one, and applies rec to c.st as recovery does. If end, rec is the base-end, and an error of its WriteAt stops
// the store.
func (c *goCompaction) write(body []byte, rec *record, end bool) error {
	if err := checkBase(body); err != nil {
		return err
	}
	n := int64(frameLen(len(body)))
	if seg := c.last(); seg.records > 0 && int64(seg.end)+n > c.db.o.SegmentBytes {
		if err := c.rollover(); err != nil {
			return err
		}
	}
	seg := c.last()
	frame := c.frame(seg, body, rec, n)
	if err := seg.append(frame); err != nil {
		if end {
			return c.db.fail(err)
		}
		return err
	}
	c.appended(seg, frame, n)
	return nil
}

// checkBase returns an error if body is too large for the record of a base.
func checkBase(body []byte) error {
	if len(body) > maxBody {
		return fmt.Errorf("a base record is too large: %d bytes (max %d)", len(body), maxBody)
	}
	return nil
}

// frame returns the frame of body, which holds rec and goes after the last record of seg, n bytes long, and applies rec to
// c.st as recovery does.
func (c *compaction) frame(seg *segment, body []byte, rec *record, n int64) []byte {
	frame := c.db.codec.appendFrame(make([]byte, 0, n), seg.salt, body)
	if reason := c.st.applyRecord(c.own, rec, seg.index, seg.end); reason != "" {
		panic(fmt.Sprintf("logdb: a base that recovery would refuse: %s", reason))
	}
	return frame
}

// appended is the bookkeeping once frame, n bytes long, is in seg.
func (c *compaction) appended(seg *segment, frame []byte, n int64) {
	c.st.seg, c.st.off, c.st.lastCRC = seg.index, seg.end, binary.LittleEndian.Uint32(frame[4:])
	seg.end += segOff(n)
	seg.records++
	c.st.end = seg.end
	c.st.logBytes += n
}

// rollover goes on in a new segment of the new generation, once the last one is synced.
func (c *goCompaction) rollover() error {
	seg := c.last()
	if err := seg.f.Sync(); err != nil {
		return c.db.fail(err)
	}
	next, err := createSegment(c.db.codec, c.db.fsys, seg.gen, seg.index+1, c.st.seq)
	if err != nil {
		return err
	}
	c.segs = append(c.segs, next)
	c.st.logBytes += segHeaderSize
	return c.durable(next)
}

// durable syncs seg, a new segment, and log/, which has its name.
func (c *goCompaction) durable(seg *segment) error {
	if err := seg.f.Sync(); err != nil {
		return c.db.fail(err)
	}
	if err := c.db.fsys.SyncDir("log"); err != nil {
		return c.db.fail(err)
	}
	return nil
}

// finish goes on in the new generation, which is complete: it publishes its state, writes its checkpoint and head, and
// removes the old generation, unless the checkpoint failed.
func (c *goCompaction) finish() error {
	db, st := c.db, c.st
	c.switchTo()
	db.cur.Store(st)
	db.ckptMu.Lock()
	err := db.checkpointLocked(st)
	db.ckptMu.Unlock()
	if err == nil {
		_ = db.hook("compact:checkpoint")
	}
	db.writeHead()
	if err != nil {
		return err
	}
	c.removed, err = db.removeGeneration(c.old.gen)
	return err
}

// switchTo makes the writer go on in the last segment of the new generation, before the state is published.
func (c *compaction) switchTo() {
	db, st := c.db, c.st
	st.segments = c.last().index.count()
	for _, s := range c.segs {
		db.handles.add(s.gen, s.index, s.f)
	}
	db.seg, db.logBytes, db.autoFrom = c.last(), st.logBytes, st.logBytes
}

// removeGeneration removes the segments of the old generation gen, and returns how many it has removed. It opens them
// first, so that the Views that read the old state can go on reading objects in them; the handles close them with the
// store.
func (db *DB) removeGeneration(gen genNum) (int, error) {
	segs, err := listSegments(db.fsys)
	if err != nil {
		return 0, err
	}
	var old []segFile
	for _, s := range segs {
		if s.gen == gen {
			if _, err := db.handles.file(s.gen, s.index); err != nil {
				return 0, err
			}
			old = append(old, s)
		}
	}
	n := 0
	for _, s := range slices.Backward(old) {
		_ = db.hook("compact:delete")
		if err := db.fsys.Remove(s.name); err != nil {
			return n, err
		}
		n++
	}
	if err := db.fsys.SyncDir("log"); err != nil {
		return n, db.fail(err)
	}
	return n, nil
}
