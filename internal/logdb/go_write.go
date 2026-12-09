package logdb

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/vfs"
)

// goDriver is the write driver of the engine: it calls the code that the engine has always run. goImpl makes it.
type goDriver struct {
	db *DB
}

func (g goDriver) commit(tx *Tx) error {
	return g.db.commit(tx)
}

func (g goDriver) checkpoint(st *state) error {
	return g.db.writeCheckpointFile(st)
}

func (g goDriver) open(r *recovery) error {
	db := g.db
	if err := r.apply(db.fsys); err != nil {
		return err
	}
	db.cur.Store(r.st)
	db.writeHead()
	return nil
}

func (g goDriver) closeHead(st *state) error {
	db := g.db
	if err := db.head.write(st); err != nil {
		return err
	}
	return db.head.f.Sync()
}

func (g goDriver) compact(ctx context.Context, old *state, r Rewrite, files bool) error {
	db := g.db
	if _, err := db.removeOthers(old.gen); err != nil {
		return err
	}
	c := newGoCompaction(db, old, r)
	c.files = files
	if err := c.commit(ctx); err != nil {
		return err
	}
	return c.finish()
}

func (g goDriver) replaceEmpty() error {
	return g.db.replaceSegment()
}

// commit makes the files of the new objects of tx durable, appends its record to the log and publishes its state. The
// commit point is the Sync of the record: an error before it leaves the record out, and the state is published only
// after it.
func (db *DB) commit(tx *Tx) error {
	base := tx.st
	seq := base.seq + 1
	number := base.nextEvent
	for i := range tx.ops {
		if p := &tx.ops[i]; p.code == opEvent {
			p.number, p.seq = number, seq
			number++
		}
	}
	body := db.codec.appendCommit(nil, seq, tx.ops)
	if len(body) > maxCommit() {
		return tooLarge(len(body))
	}
	if err := db.writeObjects(tx); err != nil {
		return err
	}
	if err := db.hook("update:objects"); err != nil {
		return err
	}
	if db.seg.version != currentVersion() {
		// The first record after an upgrade goes in a segment of this program's version, never in an older one.
		var err error
		if db.seg.records > 0 {
			err = db.rollover(seq)
		} else {
			err = db.replaceSegment()
		}
		if err != nil {
			return err
		}
	}
	n := int64(frameLen(len(body)))
	if db.seg.records > 0 && int64(db.seg.end)+n > db.o.SegmentBytes {
		if err := db.rollover(seq); err != nil {
			return err
		}
	}
	seg := db.seg
	frame := db.codec.appendFrame(make([]byte, 0, n), seg.salt, body)
	st := db.next(tx, seg, frame)
	if err := seg.append(frame); err != nil {
		return db.undo(err)
	}
	if err := db.hook("update:written"); err != nil {
		return db.undo(err)
	}
	if err := seg.f.Sync(); err != nil {
		return db.fail(err)
	}
	// The commit point: from here on nothing fails, and the hooks can only block.
	_ = db.hook("update:synced")
	seg.end += segOff(n)
	seg.records++
	db.logBytes += n
	db.cur.Store(st)
	_ = db.hook("update:published")
	db.writeHead()
	db.autoCheckpoint(st)
	return nil
}

// writeObjects writes the files of the objects that tx puts in files, before its record names them: each is synced
// and renamed into place, then the directories that changed are synced, each once.
func (db *DB) writeObjects(tx *Tx) error {
	var dirs []string
	seen := map[string]bool{}
	syncObjects := false
	for _, p := range tx.ops {
		if p.code != opFile {
			continue
		}
		name := objName(p.hash)
		dir := path.Dir(name)
		if !seen[dir] {
			seen[dir] = true
			dirs = append(dirs, dir)
			// A directory that is there already may be one whose name is not durable yet.
			if !db.objDirs[dir] {
				if err := db.fsys.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
					return err
				}
				syncObjects = true
			}
		}
		if err := db.writeObjectFile(name, tx.objs[p.hash]); err != nil {
			return err
		}
	}
	if syncObjects {
		if err := db.fsys.SyncDir("objects"); err != nil {
			return db.fail(err)
		}
		for _, dir := range dirs {
			db.objDirs[dir] = true
		}
	}
	for _, dir := range dirs {
		if err := db.fsys.SyncDir(dir); err != nil {
			return db.fail(err)
		}
	}
	return nil
}

// writeObjectFile writes data as the object file name: it writes a temporary file in the same directory, syncs it,
// and renames it to name, which it replaces.
func (db *DB) writeObjectFile(name string, data []byte) error {
	f, tmp, err := createTemp(db.fsys, path.Dir(name)+"/.tmp-")
	if err != nil {
		return err
	}
	b := append(db.codec.appendObjHeader(make([]byte, 0, objHeaderSize+len(data)), currentVersion()), data...)
	if err := writeAt(f, b, 0); err != nil {
		_ = f.Close()
		_ = db.fsys.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return db.fail(err)
	}
	if err := f.Close(); err != nil {
		_ = db.fsys.Remove(tmp)
		return err
	}
	if err := db.fsys.Rename(tmp, name); err != nil {
		_ = db.fsys.Remove(tmp)
		return err
	}
	return nil
}

// rollover goes on in a new segment, whose first record has the sequence number first. Its header and its name are
// durable before a record goes in it. The file of the old segment stays open for reads. It is also how a store of the
// previous version goes on, in a segment of this program's version.
func (db *DB) rollover(first seqNum) error {
	seg, err := createSegment(db.codec, db.fsys, db.seg.gen, db.seg.index+1, first)
	if err != nil {
		return err
	}
	if err := seg.f.Sync(); err != nil {
		_ = seg.f.Close()
		return db.fail(err)
	}
	if err := db.fsys.SyncDir("log"); err != nil {
		_ = seg.f.Close()
		return db.fail(err)
	}
	db.handles.add(seg.gen, seg.index, seg.f)
	db.seg = seg
	db.logBytes += segHeaderSize
	return nil
}

// undo cuts off what a commit that failed before its commit point may have written, and returns err. If it cannot,
// the engine stops writing.
func (db *DB) undo(err error) error {
	if terr := db.seg.truncate(db.seg.end); terr != nil {
		return db.fail(terr)
	}
	return err
}

// writeCheckpointFile writes the checkpoint of st in a temporary file, which it syncs and renames to checkpoint. Once
// the engine has stopped writing, it does no file operation but the close of the temporary file, and leaves that file
// for CollectGarbage.
func (db *DB) writeCheckpointFile(st *state) error {
	if err := db.stopErr(); err != nil {
		return err
	}
	f, tmp, err := createTemp(db.fsys, ".tmp-checkpoint-")
	if err != nil {
		return err
	}
	err = writeCheckpoint(db.codec, f, st, db.stopErr)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = db.hook("checkpoint:synced")
	}
	if err == nil {
		err = db.stopErr()
	}
	if err == nil {
		err = db.fsys.Rename(tmp, "checkpoint")
	}
	if err != nil {
		if db.stopErr() == nil {
			_ = db.fsys.Remove(tmp)
		}
		return err
	}
	// The checkpoint is in place: the hooks from here on can only block.
	_ = db.hook("checkpoint:renamed")
	if err := db.stopErr(); err != nil {
		return err
	}
	if err := db.fsys.SyncDir("."); err != nil {
		return err
	}
	db.ckp = ckpMark{gen: st.gen, seq: st.seq}
	_ = db.hook("checkpoint:done")
	return nil
}

// writeCheckpoint writes the checkpoint of st to f, a new file, and syncs it: 64 zero bytes and the body, which it
// streams, and then the header, which has the length and the CRC of the body. It calls stop before each write and
// before the sync, and returns its error, if any, without another operation.
func writeCheckpoint(c codec, f vfs.File, st *state, stop func() error) error {
	n, crc, err := c.writeCheckpointBody(f, st, stop)
	if err != nil {
		return err
	}
	if err := stop(); err != nil {
		return err
	}
	if err := writeAt(f, c.appendCkpHeader(nil, checkpointHeader(st, n, crc)), 0); err != nil {
		return err
	}
	if err := stop(); err != nil {
		return err
	}
	return f.Sync()
}

// checkpointHeader is the header of the checkpoint of st, whose body has n bytes and the CRC crc.
func checkpointHeader(st *state, n int64, crc uint32) ckpHeader {
	return ckpHeader{version: currentVersion(), gen: st.gen, seq: st.seq, seg: st.seg, off: st.off, recCRC: st.lastCRC,
		bodyLen: n, bodyCRC: crc}
}

// apply makes the changes that recovery has decided, and makes durable what Open goes on from: a record that a
// killed writer left in the page cache, and the name of a segment that it made.
func (r *recovery) apply(fsys vfs.FS) error {
	if r.remove != "" {
		if err := fsys.Remove(r.remove); err != nil {
			return err
		}
	}
	if r.cut >= 0 {
		if err := r.seg.f.Truncate(int64(r.cut)); err != nil {
			return err
		}
	}
	if err := r.seg.f.Sync(); err != nil {
		return fmt.Errorf("%w: %w", ErrFailed, err)
	}
	if err := fsys.SyncDir("log"); err != nil {
		return fmt.Errorf("%w: %w", ErrFailed, err)
	}
	return nil
}
