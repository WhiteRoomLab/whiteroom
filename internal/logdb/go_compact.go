package logdb

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"path"
	"slices"
)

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

// goCompaction is the compaction that the Go code writes.
type goCompaction struct {
	*compaction

	// files is whether to write again the files of the objects of the previous version: a compaction of a generation
	// whose first segment is of this version has none, and a repair always looks.
	files bool

	// removed counts the segments of the old generation that finish has removed.
	removed int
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

// replaceSegment replaces the last segment, which is of an older version and has no record, by one of this program's
// version under the same name, with the same generation, index and first sequence number and a new salt. The new one is
// written, synced and renamed into place, never written in place: a torn header of segment 1 of generation 1 is damage
// that Open refuses. The old file stays open for the Views that read it.
func (db *DB) replaceSegment() error {
	old := db.seg
	var salt [8]byte
	if _, err := rand.Read(salt[:]); err != nil {
		return err
	}
	seg := &segment{name: old.name, version: currentVersion(), gen: old.gen, index: old.index, firstSeq: old.firstSeq,
		salt: binary.LittleEndian.Uint64(salt[:]), end: segHeaderSize}
	f, tmp, err := createTempSegment(db.fsys)
	if err != nil {
		return err
	}
	seg.f = f
	h := segHeader{version: seg.version, gen: seg.gen, index: seg.index, firstSeq: seg.firstSeq, salt: seg.salt}
	if err := writeAt(f, db.codec.appendSegHeader(nil, h), 0); err != nil {
		_ = f.Close()
		_ = db.fsys.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return db.fail(err)
	}
	if err := db.fsys.Rename(tmp, seg.name); err != nil {
		_ = f.Close()
		_ = db.fsys.Remove(tmp)
		return err
	}
	db.handles.replace(seg.gen, seg.index, f)
	db.seg = seg
	if err := db.fsys.SyncDir("log"); err != nil {
		return db.fail(err)
	}
	if err := db.fsys.SyncDir("."); err != nil {
		return db.fail(err)
	}
	return nil
}
