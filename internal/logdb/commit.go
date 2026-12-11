package logdb

import (
	"context"
	"fmt"
)

// View runs f in a transaction that only reads, and that sees the store as it was when f first read it. A View that
// runs when Close is called can go on reading until it ends.
func (db *DB) View(ctx context.Context, f func(*Tx) error) error {
	if !db.handles.enter() {
		return errClosed
	}
	defer db.handles.leave()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := (&Tx{db: db, rd: &db.reader}).run(f); err != nil {
		return err
	}
	return ctx.Err()
}

// Update runs f in a transaction that writes, and commits it if f returns nil and ctx has not ended; otherwise nothing
// that f has written stays. When Update returns nil, the commit is durable. Updates run one at a time: Update waits
// for the others until ctx ends. f must not call Update of db, which would wait for itself. After a sync of the engine
// has failed, every Update fails with ErrFailed until the store is opened again, after a restart of the machine.
func (db *DB) Update(ctx context.Context, f func(*Tx) error) error {
	if db.closed.Load() {
		return errClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case db.sem <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-db.sem }()
	switch {
	case db.closed.Load():
		return errClosed
	case ctx.Err() != nil:
		return ctx.Err()
	case db.failed != nil:
		return db.failed
	}
	tx := &Tx{db: db, rd: &db.reader, st: db.cur.Load(), write: true, owner: new(owner)}
	if err := tx.run(f); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(tx.ops) == 0 {
		return nil
	}
	return db.writer().commit(tx)
}

// prepareCommit numbers the events of tx and returns the sequence number and the body of its record, or the error of
// a body that is too large.
func (db *DB) prepareCommit(tx *Tx) (seqNum, []byte, error) {
	seq := tx.st.seq + 1
	number := tx.st.nextEvent
	for i := range tx.ops {
		if p := &tx.ops[i]; p.code == opEvent {
			p.number, p.seq = number, seq
			number++
		}
	}
	body := db.codec.appendCommit(nil, seq, tx.ops)
	if len(body) > maxCommit() {
		return 0, nil, tooLarge(len(body))
	}
	return seq, body, nil
}

// publishCommit is the bookkeeping at the commit point: the frame of n bytes is in seg, and st is the new state.
func (db *DB) publishCommit(seg *segment, n int64, st *state) {
	seg.end += segOff(n)
	seg.records++
	db.logBytes += n
	db.cur.Store(st)
}

// next returns the state after the commit of tx, whose frame goes after the last record of seg: the state that
// recovery makes of the record.
func (db *DB) next(tx *Tx, seg *segment, frame []byte) *state {
	base := tx.st
	n := int64(len(frame))
	st := &state{gen: base.gen, seq: base.seq + 1, seg: seg.index, off: seg.end, end: seg.end + segOff(n),
		lastCRC: db.codec.crcOfFrame(frame), tables: tx.tables, objects: base.objects,
		nextEvent: base.nextEvent, events: base.events, logBytes: db.logBytes + n, segments: seg.index.count()}
	if st.tables == nil {
		st.tables = base.tables
	}
	for i := range tx.ops {
		switch p := &tx.ops[i]; p.code {
		case opPut, opDelete: // in tx.tables already
		case opInline, opFile, opEvent:
			if reason := st.applyOp(tx.owner, p, st.seq, seg.index, seg.end); reason != "" {
				panic(fmt.Sprintf("logdb: a commit that recovery would refuse: %s", reason))
			}
		}
	}
	return st
}

// fail stops the engine writing after cause, the error of a sync or of an undo, and returns the error of every Update
// from then on. A failed sync is never tried again: Linux may then report success for data that it has lost.
func (db *DB) fail(cause error) error {
	err := fmt.Errorf("%w: %w", ErrFailed, cause)
	db.failed = err
	db.stopped.Store(&err)
	return err
}

// stopErr returns the error of every Update if the engine has stopped writing, else nil. A checkpoint, which runs without
// sem, asks it before each file operation.
func (db *DB) stopErr() error {
	if p := db.stopped.Load(); p != nil {
		return *p
	}
	return nil
}

// writeHead writes the published state to head. Its errors are counted, and fail nothing.
func (db *DB) writeHead() {
	if err := db.head.write(db.cur.Load()); err != nil {
		db.headErrors.Add(1)
	}
}

func (db *DB) hook(point string) error {
	if db.o.Hook == nil {
		return nil
	}
	return db.o.Hook(point)
}
