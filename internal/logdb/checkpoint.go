package logdb

import (
	"errors"
	"io"
	"io/fs"
	"path"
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

// readCheckpoint reads the file checkpoint of the store in fsys. If it is missing or damaged, it returns nil and why:
// "none" or "damaged: " and the reason. A crash cannot damage it, as it is renamed into place after its Sync, and the
// log has everything that it has, so a damaged checkpoint is not used. A version that is not read fails.
func readCheckpoint(c codec, fsys vfs.FS) (*checkpoint, string, error) {
	p := path.Join(fsys.Name(), "checkpoint")
	info, err := fsys.Lstat("checkpoint")
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, "none", nil
	case err != nil:
		return nil, "", entryError(p, err, false)
	}
	if err := checkType(p, info.Mode(), false); err != nil {
		return nil, "", err
	}
	b, err := readFile(fsys, "checkpoint")
	if err != nil {
		return nil, "", err
	}
	h, body, err := c.parseCheckpoint(p, b)
	var ce *CorruptError
	switch {
	case errors.As(err, &ce):
		return nil, "damaged: " + ce.Reason, nil
	case err != nil:
		return nil, "", err
	}
	own := new(owner)
	st, reason := c.decodeCheckpoint(h, body, own)
	if reason != "" {
		return nil, "damaged: " + reason, nil
	}
	return &checkpoint{path: p, h: h, st: st, own: own}, "", nil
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
