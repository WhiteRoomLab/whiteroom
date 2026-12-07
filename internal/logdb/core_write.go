//go:build linux && cgo && whiteroom_core

package logdb

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/core"
	"github.com/WhiteRoomLab/whiteroom/internal/logdb/vfs"
)

// coreDriver is the write driver of a DB that runs on the core. It keeps the writer of the core, which holds the context that
// the core fills in between two calls, and the segment that the context has. A checkpoint has a context of its own, made
// for each one, so that the checkpoint, which runs beside the commits, shares nothing with the writer.
type coreDriver struct {
	goDriver
	w    *core.Writer
	seg  *segment
	seen func(runMode, core.Instr, core.Outcome)

	// pending is the compaction that has gone on in a new segment, which the writer adopts at its next commit.
	pending *core.CompactWriter
}

// driverBug stops the program when the core and the engine mean something else by the same thing: it is a bug of the
// program, not an error of the store.
func driverBug(format string, args ...any) {
	panic("logdb: core driver: " + fmt.Sprintf(format, args...))
}

// nonNeg returns n, which the core takes as unsigned, and which the engine never makes negative.
func nonNeg(n int64) uint64 {
	if n < 0 {
		driverBug("the negative size %d", n)
	}
	return uint64(n)
}

// smallInt returns u, an index of the core, as an int.
func smallInt(u uint64) int {
	if u > math.MaxInt32 {
		driverBug("the index %d", u)
	}
	return int(u)
}

// coreParams are what Go passes to the core with every call that decodes.
func coreParams() core.Params {
	if maxBody < 0 || maxBody > math.MaxUint32 {
		driverBug("the bound of a body, %d, is no 32-bit size", maxBody)
	}
	return core.Params{Current: currentVersion(), MaxBody: uint32(maxBody)}
}

func (d *coreDriver) open(r *recovery) error {
	db := d.db
	if db.seg != r.seg {
		driverBug("open: the segment of the DB is not that of the recovery")
	}
	in := core.OpenIn{Gen: uint64(r.seg.gen), Index: uint64(r.seg.index), FirstSeq: uint64(r.seg.firstSeq),
		EndOff: nonNeg(int64(r.seg.end)), Cut: int64(r.cut), Version: r.seg.version, HasRecords: r.seg.records > 0}
	if r.cut >= 0 && r.cut != r.seg.end {
		driverBug("open: the cut %d is not the end %d of the segment", r.cut, r.seg.end)
	}
	if r.remove != "" {
		gen, index, ok := parseSegName(path.Base(r.remove))
		if !ok || gen != r.seg.gen {
			driverBug("open: the segment to remove, %q, is not one of the generation %d", r.remove, r.seg.gen)
		}
		in.Torn = uint64(index)
	}
	w, ins := core.OpenWriter(coreParams(), in)
	d.w, d.seg = w, r.seg
	x := &writeRun{d: d, db: db, mode: modeOpen, r: r}
	return x.end(x.run(ins))
}

func (d *coreDriver) commit(tx *Tx) error {
	db := d.db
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
	d.adopt()
	x := &writeRun{d: d, db: db, mode: modeCommit, tx: tx, body: body, frameLen: int64(frameLen(len(body))), mkdir: -1}
	var seen [256]bool
	for _, p := range tx.ops {
		if p.code != opFile {
			continue
		}
		if !seen[p.hash[0]] {
			seen[p.hash[0]] = true
			x.dirs = append(x.dirs, core.DirEntry{Dir: p.hash[0], First: uint64(len(x.hashes))})
		}
		x.hashes = append(x.hashes, p.hash)
	}
	x.temps = make([]tempFile, len(x.hashes))
	ins := d.w.BeginCommit(core.CommitIn{N: uint64(len(x.hashes)), FrameLen: nonNeg(x.frameLen), Seq: uint64(seq),
		Limit: db.o.SegmentBytes, Stopped: db.failed != nil}, x.dirs)
	return x.end(x.run(ins))
}

func (d *coreDriver) checkpoint(st *state) error {
	x := &ckptRun{db: d.db, st: st, seen: d.seen}
	w, ins := core.BeginCkpt(d.db.stopErr() != nil)
	x.w = w
	return x.end(x.run(ins))
}

func (d *coreDriver) closeHead(st *state) error {
	x := &writeRun{d: d, db: d.db, mode: modeClose, st: st}
	return x.end(x.run(d.w.BeginClose(d.db.failed != nil)))
}

// adopt makes the writer of the core go on in the last segment that a compaction has made, which the core has seen it make
// and sync with its name.
func (d *coreDriver) adopt() {
	s := d.db.seg
	if s == d.seg {
		return
	}
	if d.pending == nil {
		driverBug("the segment %d/%d of the DB is not the one of the writer, and no compaction has left it", s.gen, s.index)
	}
	d.w.AdoptCompacted(d.pending, core.AdoptIn{Gen: uint64(s.gen), Index: uint64(s.index), FirstSeq: uint64(s.firstSeq),
		EndOff: nonNeg(int64(s.end)), Version: s.version, HasRecords: s.records > 0})
	d.seg, d.pending = s, nil
}

type runMode int

const (
	modeOpen runMode = iota
	modeCommit
	modeClose
	modeCheckpoint
	modeCompact
)

// tempFile is the open temporary file of an object, and its name.
type tempFile struct {
	f    vfs.File
	name string
}

// writeRun is one operation of the writer that the core directs: Open's cleanup, a commit, or Close's head. It keeps
// what the core does not: the names, the files that are open, the salts and the bytes.
type writeRun struct {
	d    *coreDriver
	db   *DB
	mode runMode

	r *recovery // Open

	tx       *Tx // a commit
	body     []byte
	frameLen int64
	hashes   [][32]byte      // of the objects that go in files, in the order of tx.ops
	dirs     []core.DirEntry // of those objects
	mkdir    int             // the directory that the core has made since the last file, or -1
	synced   int             // the directories that it has synced
	temps    []tempFile      // of the objects, by their index
	newSeg   *segment        // of a rollover
	segTemp  *segment        // of a replacement
	tempName string          // of the file of segTemp
	next     *state          // that the commit publishes

	st *state // Close: what head gets

	first, last error // of the instructions whose outcome counts
}

// run does what the core says until it ends, and returns the kind of its end.
func (x *writeRun) run(ins core.Instr) core.InstrKind {
	for {
		if k := ins.Kind; k == core.InstrDone || k == core.InstrFail || k == core.InstrStop {
			x.saw(ins, core.OutcomeOK)
			return k
		}
		out := core.OutcomeOK
		if err := x.exec(ins); err != nil {
			out = core.OutcomeFailed
			if ins.Kind == core.InstrPoint {
				out = core.OutcomeAborted
			}
			if !ins.Ignore {
				if x.first == nil {
					x.first = err
				}
				x.last = err
			}
		}
		x.saw(ins, out)
		ins = x.d.w.Next(out)
	}
}

func (x *writeRun) saw(ins core.Instr, out core.Outcome) {
	if x.d.seen != nil {
		x.d.seen(x.mode, ins, out)
	}
}

// end returns what the operation returns when the core ends it with kind: nil, the first error, or the stop of the
// engine, with the last error as its cause.
func (x *writeRun) end(kind core.InstrKind) error {
	db := x.db
	if kind == core.InstrDone {
		if x.mode == modeCommit {
			db.autoCheckpoint(x.next)
		}
		return nil
	}
	if kind == core.InstrFail {
		if x.first == nil {
			driverBug("the core ends an operation with a failure, which none of its instructions had")
		}
		return x.first
	}
	if kind != core.InstrStop {
		driverBug("the end %d", kind)
	}
	switch {
	case x.mode == modeOpen && x.last != nil:
		return fmt.Errorf("%w: %w", ErrFailed, x.last)
	case x.mode == modeCommit && x.last != nil:
		return db.fail(x.last)
	case x.mode == modeCommit && db.failed != nil:
		return db.failed
	}
	driverBug("the core stops an operation (mode %d) with no failure and no stop of the engine", x.mode)
	return nil
}

func (x *writeRun) exec(ins core.Instr) error {
	db := x.db
	switch ins.Kind {
	case core.InstrCreate:
		return x.create(ins)
	case core.InstrWrite:
		return x.write(ins)
	case core.InstrSync:
		return x.file(ins).Sync()
	case core.InstrClose:
		return x.file(ins).Close()
	case core.InstrRename:
		return x.rename(ins)
	case core.InstrRemove:
		return db.fsys.Remove(x.removeName(ins))
	case core.InstrTruncate:
		x.curSeg(ins)
		want := int64(db.seg.end) // the undo of a record
		if x.mode == modeOpen {
			want = int64(x.r.cut)
		}
		if ins.Off != want {
			driverBug("the core cuts the segment at %d, the engine at %d", ins.Off, want)
		}
		return db.seg.f.Truncate(ins.Off)
	case core.InstrMkdir:
		dir := objDirName(ins.Index)
		if db.objDirs[dir] {
			driverBug("the core makes %s, which the engine knows is durable", dir)
		}
		x.mkdir = smallInt(ins.Index)
		if err := db.fsys.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		return nil
	case core.InstrSyncDir:
		return x.syncDir(ins)
	case core.InstrHeadWrite:
		onHead(ins)
		st := db.cur.Load()
		if x.mode == modeClose {
			st = x.st
		}
		err := db.head.write(st)
		if err != nil && ins.Count {
			db.headErrors.Add(1)
		}
		return err
	case core.InstrHeadSync:
		onHead(ins)
		return db.head.f.Sync()
	case core.InstrPoint:
		return db.hook(pointName(ins.Point))
	case core.InstrSwitch:
		x.switchSegment(ins)
		return nil
	case core.InstrPublish:
		x.publish()
		return nil
	case core.InstrNone, core.InstrDone, core.InstrFail, core.InstrStop, core.InstrMark,
		core.InstrCheckpoint, core.InstrWant:
	}
	driverBug("an instruction of the kind %d", ins.Kind)
	return nil
}

// onHead checks that the instruction is about the head, which the engine keeps open.
func onHead(ins core.Instr) {
	if ins.Role != core.RoleHead {
		driverBug("the instruction %d on the role %d, where the head is meant", ins.Kind, ins.Role)
	}
}

func pointName(p core.Point) string {
	switch p {
	case core.PointObjects:
		return "update:objects"
	case core.PointWritten:
		return "update:written"
	case core.PointSynced:
		return "update:synced"
	case core.PointPublished:
		return "update:published"
	case core.PointCkpSynced:
		return "checkpoint:synced"
	case core.PointCkpRenamed:
		return "checkpoint:renamed"
	case core.PointCkpDone:
		return "checkpoint:done"
	case core.PointCompactBase:
		return "compact:base"
	case core.PointCompactBaseEnd:
		return "compact:base-end"
	case core.PointCompactCheckpoint:
		return "compact:checkpoint"
	case core.PointCompactDelete:
		return "compact:delete"
	case core.PointNone:
	}
	driverBug("a point %d", p)
	return ""
}

func objDirName(b uint64) string {
	if b > 255 {
		driverBug("the directory %d of objects/", b)
	}
	return fmt.Sprintf("objects/%02x", b)
}

// sameSegment checks that the core means the segment s, which the engine has, by the identity of the instruction.
func sameSegment(ins core.Instr, s *segment) {
	if ins.Gen != uint64(s.gen) || ins.Seg != uint64(s.index) || ins.FirstSeq != uint64(s.firstSeq) {
		driverBug("the core means the segment %d/%d from %d, the engine %d/%d from %d", ins.Gen, ins.Seg, ins.FirstSeq,
			s.gen, s.index, s.firstSeq)
	}
}

// curSeg checks that the instruction on the current segment is about the segment that the engine writes in.
func (x *writeRun) curSeg(ins core.Instr) {
	if ins.Role != core.RoleCurSeg {
		driverBug("the role %d where the current segment is meant", ins.Role)
	}
	sameSegment(ins, x.db.seg)
}

func (x *writeRun) object(ins core.Instr) int {
	if ins.Index >= uint64(len(x.hashes)) {
		driverBug("the object %d of a commit of %d files", ins.Index, len(x.hashes))
	}
	return smallInt(ins.Index)
}

// file returns the open file that ins is about.
func (x *writeRun) file(ins core.Instr) vfs.File {
	switch ins.Role {
	case core.RoleObjTemp:
		return x.temps[x.object(ins)].f
	case core.RoleNewSeg:
		sameSegment(ins, x.newSeg)
		return x.newSeg.f
	case core.RoleSegTemp:
		sameSegment(ins, x.segTemp)
		return x.segTemp.f
	case core.RoleCurSeg:
		x.curSeg(ins)
		return x.db.seg.f
	case core.RoleNone, core.RoleObjDir, core.RoleObjects, core.RoleTornSeg, core.RoleLog, core.RoleRoot, core.RoleHead,
		core.RoleCkpTemp, core.RoleOtherSeg, core.RoleGenSeg, core.RoleOldSeg:
	}
	driverBug("the instruction %d on the role %d, which is no file that is open", ins.Kind, ins.Role)
	return nil
}

func (x *writeRun) create(ins core.Instr) error {
	db := x.db
	switch ins.Role {
	case core.RoleObjTemp:
		i := x.object(ins)
		dir := path.Dir(objName(x.hashes[i]))
		// The first file in a directory comes after the making of the directory, if the engine does not know that it is
		// durable, and no other file after one.
		want := -1
		for _, e := range x.dirs {
			if e.First == ins.Index && !db.objDirs[dir] {
				want = int(e.Dir)
			}
		}
		if x.mkdir != want {
			driverBug("the file %d, in %s, comes after the making of the directory %d, the engine wants %d", i, dir, x.mkdir, want)
		}
		x.mkdir = -1
		f, tmp, err := createTemp(db.fsys, dir+"/.tmp-")
		if err != nil {
			return err
		}
		x.temps[i] = tempFile{f, tmp}
		return nil
	case core.RoleNewSeg:
		if ins.Gen != uint64(db.seg.gen) || ins.Seg != uint64(db.seg.index)+1 || ins.FirstSeq != uint64(x.tx.st.seq)+1 {
			driverBug("the core makes the segment %d/%d from %d after %d/%d, in the commit %d", ins.Gen, ins.Seg, ins.FirstSeq,
				db.seg.gen, db.seg.index, x.tx.st.seq+1)
		}
		var salt [8]byte
		if _, err := rand.Read(salt[:]); err != nil {
			return err
		}
		s := &segment{name: segName(genNum(ins.Gen), segNum(ins.Seg)), version: currentVersion(), gen: genNum(ins.Gen),
			index: segNum(ins.Seg), firstSeq: seqNum(ins.FirstSeq), salt: binary.LittleEndian.Uint64(salt[:]), end: segHeaderSize}
		f, err := db.fsys.OpenFile(s.name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		s.f, x.newSeg = f, s
		return nil
	case core.RoleSegTemp:
		old := db.seg
		sameSegment(ins, old)
		var salt [8]byte
		if _, err := rand.Read(salt[:]); err != nil {
			return err
		}
		f, tmp, err := createTempSegment(db.fsys)
		if err != nil {
			return err
		}
		x.segTemp = &segment{name: old.name, version: currentVersion(), gen: old.gen, index: old.index, firstSeq: old.firstSeq,
			salt: binary.LittleEndian.Uint64(salt[:]), end: segHeaderSize, f: f}
		x.tempName = tmp
		return nil
	case core.RoleNone, core.RoleObjDir, core.RoleObjects, core.RoleCurSeg, core.RoleTornSeg, core.RoleLog, core.RoleRoot,
		core.RoleHead, core.RoleCkpTemp, core.RoleOtherSeg, core.RoleGenSeg, core.RoleOldSeg:
	}
	driverBug("a create of the role %d", ins.Role)
	return nil
}

func (x *writeRun) write(ins core.Instr) error {
	db := x.db
	switch ins.What {
	case core.WhatObjData:
		i := x.object(ins)
		if ins.Off != 0 || ins.Size != 0 {
			driverBug("the core writes an object at %d, %d bytes", ins.Off, ins.Size)
		}
		b := append(core.PutObjHeader(coreParams()), x.tx.objs[x.hashes[i]]...)
		return writeAt(x.temps[i].f, b, 0)
	case core.WhatSegHeader:
		s := x.newSeg
		if ins.Role == core.RoleSegTemp {
			s = x.segTemp
		}
		sameSegment(ins, s)
		h := core.PutSegHeader(coreParams(), core.SegHeader{Version: s.version, Gen: uint64(s.gen), Index: uint64(s.index),
			FirstSeq: uint64(s.firstSeq), Salt: s.salt})
		if ins.Off != 0 || ins.Size != int64(len(h)) {
			driverBug("the core writes a header at %d, %d bytes", ins.Off, ins.Size)
		}
		return writeAt(s.f, h, 0)
	case core.WhatFrame:
		x.curSeg(ins)
		seg := db.seg
		if ins.Off != int64(seg.end) || ins.Size != x.frameLen {
			driverBug("the core writes a frame of %d bytes at %d, the engine %d at %d", ins.Size, ins.Off, x.frameLen, seg.end)
		}
		frame := core.AppendFrame(coreParams(), make([]byte, 0, x.frameLen), seg.salt, x.body)
		x.next = db.next(x.tx, seg, frame)
		return writeAt(seg.f, frame, int64(seg.end))
	case core.WhatNone, core.WhatCkpBody, core.WhatCkpHeader, core.WhatBaseFrame:
	}
	driverBug("a write of the kind %d", ins.What)
	return nil
}

func (x *writeRun) rename(ins core.Instr) error {
	switch ins.Role {
	case core.RoleObjTemp:
		i := x.object(ins)
		return x.db.fsys.Rename(x.temps[i].name, objName(x.hashes[i]))
	case core.RoleSegTemp:
		sameSegment(ins, x.segTemp)
		return x.db.fsys.Rename(x.tempName, x.segTemp.name)
	case core.RoleNone, core.RoleObjDir, core.RoleObjects, core.RoleCurSeg, core.RoleNewSeg, core.RoleTornSeg, core.RoleLog,
		core.RoleRoot, core.RoleHead, core.RoleCkpTemp, core.RoleOtherSeg, core.RoleGenSeg, core.RoleOldSeg:
	}
	driverBug("a rename of the role %d", ins.Role)
	return nil
}

func (x *writeRun) removeName(ins core.Instr) string {
	switch ins.Role {
	case core.RoleObjTemp:
		return x.temps[x.object(ins)].name
	case core.RoleNewSeg:
		sameSegment(ins, x.newSeg)
		return x.newSeg.name
	case core.RoleSegTemp:
		sameSegment(ins, x.segTemp)
		return x.tempName
	case core.RoleTornSeg:
		if name := segName(genNum(ins.Gen), segNum(ins.Seg)); name == x.r.remove {
			return name
		}
		driverBug("the core removes %d/%d, the recovery %s", ins.Gen, ins.Seg, x.r.remove)
	case core.RoleNone, core.RoleObjDir, core.RoleObjects, core.RoleCurSeg, core.RoleLog, core.RoleRoot, core.RoleHead,
		core.RoleCkpTemp, core.RoleOtherSeg, core.RoleGenSeg, core.RoleOldSeg:
	}
	driverBug("a remove of the role %d", ins.Role)
	return ""
}

func (x *writeRun) syncDir(ins core.Instr) error {
	db := x.db
	switch ins.Role {
	case core.RoleObjects:
		err := db.fsys.SyncDir("objects")
		if err == nil {
			for _, e := range x.dirs {
				db.objDirs[objDirName(uint64(e.Dir))] = true
			}
		}
		return err
	case core.RoleObjDir:
		// The directories are synced in the order of their first file.
		if x.synced >= len(x.dirs) || ins.Index != uint64(x.dirs[x.synced].Dir) {
			driverBug("the core syncs the directory %d as the %dth of %d", ins.Index, x.synced, len(x.dirs))
		}
		x.synced++
		return db.fsys.SyncDir(objDirName(ins.Index))
	case core.RoleLog:
		return db.fsys.SyncDir("log")
	case core.RoleRoot:
		return db.fsys.SyncDir(".")
	case core.RoleNone, core.RoleObjTemp, core.RoleCurSeg, core.RoleNewSeg, core.RoleSegTemp, core.RoleTornSeg, core.RoleHead,
		core.RoleCkpTemp, core.RoleOtherSeg, core.RoleGenSeg, core.RoleOldSeg:
	}
	driverBug("a sync of the directory of the role %d", ins.Role)
	return nil
}

// switchSegment is the bookkeeping of the engine when the core goes on in the segment that the commit has made.
func (x *writeRun) switchSegment(ins core.Instr) {
	db := x.db
	switch ins.Role {
	case core.RoleNewSeg:
		sameSegment(ins, x.newSeg)
		s := x.newSeg
		db.handles.add(s.gen, s.index, s.f)
		db.seg = s
		db.logBytes += segHeaderSize
		x.d.seg = s
	case core.RoleSegTemp:
		sameSegment(ins, x.segTemp)
		s := x.segTemp
		db.handles.replace(s.gen, s.index, s.f)
		db.seg = s
		x.d.seg = s
	case core.RoleNone, core.RoleObjTemp, core.RoleObjDir, core.RoleObjects, core.RoleCurSeg, core.RoleTornSeg, core.RoleLog,
		core.RoleRoot, core.RoleHead, core.RoleCkpTemp, core.RoleOtherSeg, core.RoleGenSeg, core.RoleOldSeg:
		driverBug("a switch to the role %d", ins.Role)
	}
}

// publish is the bookkeeping of the engine at its commit point, or Open's publication of the state that it recovered.
func (x *writeRun) publish() {
	db := x.db
	if x.mode == modeOpen {
		db.cur.Store(x.r.st)
		return
	}
	seg := db.seg
	seg.end += segOff(x.frameLen)
	seg.records++
	db.logBytes += x.frameLen
	db.cur.Store(x.next)
}

// ckptRun is one checkpoint that the core directs: the names, the open file, and the length and the CRC of the body,
// which Go keeps. The core's context is its own, never the writer's.
type ckptRun struct {
	db   *DB
	st   *state
	seen func(runMode, core.Instr, core.Outcome)
	w    *core.CkptWriter

	f     vfs.File
	tmp   string
	n     int64
	crc   uint32
	first error // of the first instruction that fails and does not carry ignore
}

// run does what the core says until it ends, and returns the kind of its end. Every answer says whether the writer has
// stopped by then.
func (x *ckptRun) run(ins core.Instr) core.InstrKind {
	for {
		if k := ins.Kind; k == core.InstrDone || k == core.InstrFail || k == core.InstrStop {
			x.saw(ins, core.OutcomeOK)
			return k
		}
		out := core.OutcomeOK
		if err := x.exec(ins); err != nil {
			out = core.OutcomeFailed
			if ins.Kind == core.InstrPoint {
				out = core.OutcomeAborted
			}
			if !ins.Ignore && x.first == nil {
				x.first = err
			}
		}
		x.saw(ins, out)
		ins = x.w.Next(out, x.db.stopErr() != nil)
	}
}

func (x *ckptRun) saw(ins core.Instr, out core.Outcome) {
	if x.seen != nil {
		x.seen(modeCheckpoint, ins, out)
	}
}

// end returns what the checkpoint returns: nil, the first error, or the stop of the engine.
func (x *ckptRun) end(kind core.InstrKind) error {
	switch kind {
	case core.InstrDone:
		return nil
	case core.InstrFail:
		if x.first == nil {
			driverBug("the core fails a checkpoint, which none of its instructions did")
		}
		return x.first
	case core.InstrStop:
		if x.first != nil {
			driverBug("the core stops a checkpoint that an instruction has failed: %v", x.first)
		}
		if err := x.db.stopErr(); err != nil {
			return err
		}
		driverBug("the core stops a checkpoint of a writer that has not stopped")
	case core.InstrNone, core.InstrCreate, core.InstrWrite, core.InstrSync, core.InstrClose, core.InstrRename,
		core.InstrRemove, core.InstrTruncate, core.InstrMkdir, core.InstrSyncDir, core.InstrHeadWrite, core.InstrHeadSync,
		core.InstrPoint, core.InstrSwitch, core.InstrPublish, core.InstrMark, core.InstrCheckpoint, core.InstrWant:
	}
	driverBug("the end %d of a checkpoint", kind)
	return nil
}

func (x *ckptRun) exec(ins core.Instr) error {
	db := x.db
	switch ins.Kind {
	case core.InstrCreate:
		x.temp(ins)
		f, tmp, err := createTemp(db.fsys, ".tmp-checkpoint-")
		if err != nil {
			return err
		}
		x.f, x.tmp = f, tmp
		return nil
	case core.InstrWrite:
		return x.write(ins)
	case core.InstrSync:
		x.temp(ins)
		return x.f.Sync()
	case core.InstrClose:
		x.temp(ins)
		return x.f.Close()
	case core.InstrRename:
		x.temp(ins)
		return db.fsys.Rename(x.tmp, "checkpoint")
	case core.InstrRemove:
		x.temp(ins)
		return db.fsys.Remove(x.tmp)
	case core.InstrSyncDir:
		if ins.Role != core.RoleRoot {
			driverBug("a checkpoint syncs the directory of the role %d", ins.Role)
		}
		return db.fsys.SyncDir(".")
	case core.InstrPoint:
		return db.hook(pointName(ins.Point))
	case core.InstrMark:
		db.ckp = ckpMark{gen: x.st.gen, seq: x.st.seq}
		return nil
	case core.InstrNone, core.InstrTruncate, core.InstrMkdir, core.InstrHeadWrite, core.InstrHeadSync, core.InstrSwitch,
		core.InstrPublish, core.InstrDone, core.InstrFail, core.InstrStop, core.InstrCheckpoint, core.InstrWant:
	}
	driverBug("an instruction of the kind %d in a checkpoint", ins.Kind)
	return nil
}

// temp checks that the instruction is about the temporary file of the checkpoint.
func (x *ckptRun) temp(ins core.Instr) {
	if ins.Role != core.RoleCkpTemp {
		driverBug("the instruction %d of a checkpoint is on the role %d", ins.Kind, ins.Role)
	}
	if ins.Kind != core.InstrCreate && x.f == nil {
		driverBug("the instruction %d of a checkpoint is on a file that was not made", ins.Kind)
	}
}

func (x *ckptRun) write(ins core.Instr) error {
	x.temp(ins)
	st := x.st
	switch ins.What {
	case core.WhatCkpBody:
		if ins.Off != 0 || ins.Size != 0 {
			driverBug("the core writes the body of a checkpoint at %d, %d bytes", ins.Off, ins.Size)
		}
		n, crc, err := x.db.codec.writeCheckpointBody(x.f, st, x.db.stopErr)
		x.n, x.crc = n, crc
		return err
	case core.WhatCkpHeader:
		h := core.PutCkpHeader(coreParams(), core.CkpHeader{Version: currentVersion(), RecCRC: st.lastCRC, Gen: uint64(st.gen),
			Seq: uint64(st.seq), Seg: uint64(st.seg), Off: nonNeg(int64(st.off)), BodyLen: nonNeg(x.n), BodyCRC: x.crc})
		if ins.Off != 0 || ins.Size != int64(len(h)) {
			driverBug("the core writes the header of a checkpoint at %d, %d bytes", ins.Off, ins.Size)
		}
		return writeAt(x.f, h, 0)
	case core.WhatNone, core.WhatObjData, core.WhatSegHeader, core.WhatFrame, core.WhatBaseFrame:
	}
	driverBug("a write of the kind %d in a checkpoint", ins.What)
	return nil
}
