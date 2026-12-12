package logdb

import (
	"errors"
	"io"
	"io/fs"
	"path"

	"github.com/WhiteRoomLab/whiteroom/internal/vfs"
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

// CheckpointKind says what a repair or Open makes of the file checkpoint. The zero value is no kind.
type CheckpointKind int

const (
	CheckpointNone    CheckpointKind = iota + 1 // there is no file
	CheckpointUsed                              // it is of the store's generation, and the log has its record
	CheckpointStale                             // it is of an older generation than the store
	CheckpointDamaged                           // it cannot be read
	CheckpointForeign                           // it is of the store's generation, but the log does not have its record
)

// ckpWhy is why a checkpoint is damaged. detail is what only the full text has: the keys that a body quotes when they
// are out of order.
type ckpWhy struct {
	reason, detail string
}

func (w ckpWhy) text() string { return w.reason + w.detail }

// ckpStatus is what readCheckpoint and a decision make of the checkpoint. The zero value is a checkpoint that was read
// and is not yet decided, whose texts are "".
type ckpStatus struct {
	kind CheckpointKind
	why  ckpWhy
}

// text is the text of RecoveryInfo.Checkpoint: for a damaged checkpoint, with the keys of a body that is out of order.
func (s ckpStatus) text() string {
	if s.kind == CheckpointDamaged {
		return "damaged: " + s.why.text()
	}
	return s.plain()
}

// plain is the text of RepairPlan.Checkpoint and of the problems: without those keys.
func (s ckpStatus) plain() string {
	switch s.kind {
	case CheckpointNone:
		return "none"
	case CheckpointUsed:
		return "used"
	case CheckpointStale:
		return "stale"
	case CheckpointDamaged:
		return "damaged: " + s.why.reason
	case CheckpointForeign:
		return "not this log's"
	}
	return ""
}

// readCheckpoint reads the file checkpoint of the store in fsys. If it is missing or damaged, it returns nil and the
// status that says so. A crash cannot damage it, as it is renamed into place after its Sync, and the log has everything
// that it has, so a damaged checkpoint is not used. A version that is not read fails. A checkpoint that it reads has
// the zero status, for the caller to decide.
func readCheckpoint(c codec, fsys vfs.FS) (*checkpoint, ckpStatus, error) {
	p := path.Join(fsys.Name(), CheckpointFile)
	info, err := fsys.Lstat(CheckpointFile)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, ckpStatus{kind: CheckpointNone}, nil
	case err != nil:
		return nil, ckpStatus{}, entryError(p, err, false)
	}
	if err := checkType(p, info.Mode(), false); err != nil {
		return nil, ckpStatus{}, err
	}
	b, err := readFile(fsys, CheckpointFile)
	if err != nil {
		return nil, ckpStatus{}, err
	}
	h, body, err := c.parseCheckpoint(p, b)
	var ce *CorruptError
	switch {
	case errors.As(err, &ce):
		return nil, ckpStatus{kind: CheckpointDamaged, why: ckpWhy{reason: ce.Reason}}, nil
	case err != nil:
		return nil, ckpStatus{}, err
	}
	own := new(owner)
	st, why := c.decodeCheckpoint(h, body, own)
	if why != (ckpWhy{}) {
		return nil, ckpStatus{kind: CheckpointDamaged, why: why}, nil
	}
	return &checkpoint{path: p, h: h, st: st, own: own}, ckpStatus{}, nil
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

// checkpointHeader is the header of the checkpoint of st, whose body has n bytes and the CRC crc.
func checkpointHeader(st *state, n int64, crc uint32) ckpHeader {
	return ckpHeader{version: currentVersion(), gen: st.gen, seq: st.seq, seg: st.seg, off: st.off, recCRC: st.lastCRC,
		bodyLen: n, bodyCRC: crc}
}
