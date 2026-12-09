package logdb

import (
	"io"
	"strings"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/vfs"
)

// ckpMark names the state of a checkpoint: its generation and the sequence number of its record.
type ckpMark struct {
	gen genNum
	seq seqNum
}

func (m ckpMark) before(st *state) bool {
	return m.gen < st.gen || m.gen == st.gen && m.seq < st.seq
}

// checkpoint is a checkpoint file whose header and body are valid: the state after the record that its header names,
// whose nodes belong to own.
type checkpoint struct {
	path string
	h    ckpHeader
	st   *state
	own  *owner
}

// withoutKeys returns why, which readCheckpoint gives, without the keys that the reason of a damaged checkpoint quotes.
func withoutKeys(why string) string {
	if strings.HasPrefix(why, "damaged: keys out of order") {
		return "damaged: keys out of order"
	}
	return why
}

// Checkpoint writes a checkpoint of the state that Views see now, unless the last checkpoint has it. It waits for the
// Update that runs and for a checkpoint that runs. Its errors leave the store as it was.
func (db *DB) Checkpoint() error {
	db.sem <- struct{}{}
	closed, failed, st := db.closed.Load(), db.failed, db.cur.Load()
	if !closed && failed == nil {
		db.autoFrom = st.logBytes
	}
	<-db.sem
	switch {
	case closed:
		return errClosed
	case failed != nil:
		return failed
	}
	db.ckptMu.Lock()
	defer db.ckptMu.Unlock()
	if db.closed.Load() {
		return errClosed
	}
	return db.checkpointLocked(st)
}

// autoCheckpoint starts a checkpoint of st, which an Update has just published, if the log has grown by
// CheckpointBytes since the last one began and none runs: in the background, or before it returns with
// SyncCheckpoints. Its errors are only counted. The caller holds sem.
func (db *DB) autoCheckpoint(st *state) {
	if db.o.CheckpointBytes < 0 || st.logBytes-db.autoFrom < db.o.CheckpointBytes || !db.ckptRuns.CompareAndSwap(false, true) {
		return
	}
	db.autoFrom = st.logBytes
	if db.o.SyncCheckpoints {
		db.runCheckpoint(st)
		return
	}
	db.ckptWG.Go(func() { db.runCheckpoint(st) })
}

func (db *DB) runCheckpoint(st *state) {
	defer db.ckptRuns.Store(false)
	_ = db.hook("checkpoint:begin")
	db.ckptMu.Lock()
	err := db.checkpointLocked(st)
	db.ckptMu.Unlock()
	if err != nil {
		db.ckptErrors.Add(1)
		msg := err.Error()
		db.ckptLastError.Store(&msg)
	}
}

// checkpointLocked writes a checkpoint of st, a published state, unless the last checkpoint has it or a newer one. The
// caller holds ckptMu.
func (db *DB) checkpointLocked(st *state) error {
	if st.seq == 0 || !db.ckp.before(st) {
		return nil
	}
	return db.writer().checkpoint(st)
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

// stopWriter writes to w unless stop returns an error, which it returns instead.
type stopWriter struct {
	w    io.Writer
	stop func() error
}

func (s stopWriter) Write(b []byte) (int, error) {
	if err := s.stop(); err != nil {
		return 0, err
	}
	return s.w.Write(b)
}
