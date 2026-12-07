//go:build linux && cgo && whiteroom_core

package logdb

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"os"
	"path"
	"slices"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/core"
	"github.com/WhiteRoomLab/whiteroom/internal/logdb/vfs"
)

// errCoreEnded is what the code of a compaction gets back from the sink of a frame, once the core has ended the compaction:
// the error of the compaction is in the run.
var errCoreEnded = errors.New("the core has ended the compaction")

func (d *coreDriver) compact(ctx context.Context, old *state, r Rewrite, files bool) error {
	db := d.db
	segs, err := listSegments(db.fsys)
	if err != nil {
		return err
	}
	var others []segFile // in the order that they are removed: the last first
	for _, s := range slices.Backward(segs) {
		if s.gen != old.gen {
			others = append(others, s)
		}
	}
	c := db.newCompaction(old, r)
	c.files = files
	x := &compactRun{d: d, db: db, ctx: ctx, c: c, old: old, others: others}
	c.sink = x.frame
	w, ins := core.BeginCompact(core.CompactIn{OldGen: uint64(old.gen), FirstSeq: uint64(old.seq), Limit: db.o.SegmentBytes,
		NOther: uint64(len(others)), Files: files})
	x.w = w
	x.advance(ins)
	for !x.over() {
		if x.ins.Kind != core.InstrWant {
			driverBug("the compaction waits for an instruction of the kind %d", x.ins.Kind)
		}
		switch x.ins.Index {
		case core.WantObject:
			x.objects()
		case core.WantDir:
			x.syncDirs()
		case core.WantFrame:
			x.base()
		case core.WantEnd:
			x.end()
		case core.WantOld:
			x.removeOld()
		default:
			driverBug("the compaction wants %d", x.ins.Index)
		}
	}
	return x.result()
}

func (d *coreDriver) replaceEmpty() error {
	db := d.db
	s := db.seg
	x := &compactRun{d: d, db: db}
	w, ins := core.BeginCompact(core.CompactIn{OldGen: uint64(s.gen), FirstSeq: uint64(s.firstSeq), Seg: uint64(s.index),
		Replace: true})
	x.w = w
	x.advance(ins)
	if !x.over() {
		driverBug("the replacement of a segment wants %d", x.ins.Index)
	}
	return x.result()
}

// rewrite is the file of an object that a compaction writes again.
type rewrite struct {
	hash [32]byte
	data []byte
	f    vfs.File
	tmp  string
}

// pendingFrame is the frame of a base record that the core has been offered and has not told Go to write.
type pendingFrame struct {
	body []byte
	rec  *record
	n    int64
	seg  int // the segment that it goes in, by the rule of Go
}

// compactRun is one compaction, or the replacement of an empty segment, that the core directs. It keeps what the core does
// not: the names, the files that are open, the salts, and the base records, which the code of the engine makes.
type compactRun struct {
	d   *coreDriver
	db  *DB
	ctx context.Context
	c   *compaction // nil for a replacement
	old *state
	w   *core.CompactWriter
	ins core.Instr // the instruction that waits: a want, or the end

	switched    bool
	first, last error // of the instructions whose outcome counts

	others []segFile // of the generations other than the old one, in the order that they are removed
	olds   []segFile // of the old one, once it is asked for
	dirs   []uint8   // of the files of objects that were offered, in ascending order
	synced int       // of those, how many have been synced
	nrw    int       // how many files are written again
	obj    rewrite   // the last of them

	work     *segment // of the new generation, which has no header yet
	repl     *segment // the replacement of a segment
	tempName string   // of the file of repl
	frameOf  pendingFrame
}

func (x *compactRun) saw(ins core.Instr, out core.Outcome) {
	if x.d.seen != nil {
		x.d.seen(modeCompact, ins, out)
	}
}

func (x *compactRun) over() bool {
	k := x.ins.Kind
	return k == core.InstrDone || k == core.InstrFail || k == core.InstrStop
}

// advance does what the core says, from ins on, until it wants an item or ends.
func (x *compactRun) advance(ins core.Instr) {
	for {
		if k := ins.Kind; k == core.InstrDone || k == core.InstrFail || k == core.InstrStop || k == core.InstrWant {
			x.saw(ins, core.OutcomeOK)
			x.ins = ins
			return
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
		ins = x.w.Next(out)
	}
}

// offer answers the want that waits, and goes on to the next one or to the end.
func (x *compactRun) offer(o core.Offer) {
	if x.ins.Kind != core.InstrWant {
		driverBug("an offer when the core does not want one")
	}
	x.advance(x.w.Offer(o))
}

// abort ends the compaction with err, an error of the engine that the core does not know of.
func (x *compactRun) abort(err error) {
	if x.first == nil {
		x.first = err
	}
	x.offer(core.Offer{Kind: core.OfferAbort})
}

// result returns what the compaction returns, and keeps the segment that it has left for the writer to adopt.
func (x *compactRun) result() error {
	db := x.db
	if x.switched && x.ins.Kind != core.InstrStop {
		x.d.pending = x.w
	}
	switch x.ins.Kind {
	case core.InstrDone:
		return nil
	case core.InstrFail:
		if x.first == nil {
			driverBug("the core ends a compaction with a failure, which none of its instructions had")
		}
		return x.first
	case core.InstrStop:
		if x.last == nil {
			driverBug("the core stops a compaction that no instruction has failed")
		}
		return db.fail(x.last)
	case core.InstrNone, core.InstrCreate, core.InstrWrite, core.InstrSync, core.InstrClose, core.InstrRename,
		core.InstrRemove, core.InstrTruncate, core.InstrMkdir, core.InstrSyncDir, core.InstrHeadWrite, core.InstrHeadSync,
		core.InstrPoint, core.InstrSwitch, core.InstrPublish, core.InstrMark, core.InstrCheckpoint, core.InstrWant:
	}
	driverBug("the end %d of a compaction", x.ins.Kind)
	return nil
}

// objects offers the files of the objects that the compaction looks at, and says which are written again.
func (x *compactRun) objects() {
	err := x.c.eachFile(x.ctx, func(hash [32]byte, size int64) error {
		data, old, err := x.db.previousObjectFile(hash, size)
		if err != nil {
			return err
		}
		if old {
			x.nrw++
			x.obj = rewrite{hash: hash, data: data}
		}
		if len(x.dirs) == 0 || x.dirs[len(x.dirs)-1] != hash[0] {
			x.dirs = append(x.dirs, hash[0])
		}
		x.offer(core.Offer{Kind: core.OfferObject, Dir: hash[0], Rewrite: old})
		if x.over() {
			return errCoreEnded
		}
		return nil
	})
	switch {
	case x.over():
	case err != nil:
		x.abort(err)
	default:
		x.offer(core.Offer{Kind: core.OfferObjectsEnd})
	}
}

// syncDirs offers the directories of the files that were looked at.
func (x *compactRun) syncDirs() {
	for i := 0; !x.over() && x.ins.Kind == core.InstrWant && x.ins.Index == core.WantDir; i++ {
		if i >= len(x.dirs) {
			driverBug("the core wants the directory %d of %d", i, len(x.dirs))
		}
		x.offer(core.Offer{Kind: core.OfferDir, Dir: x.dirs[i]})
	}
}

// base offers the frames of the base records, until there are no more.
func (x *compactRun) base() {
	err := x.c.fill(x.ctx)
	switch {
	case x.over():
	case err != nil:
		x.abort(err)
	default:
		x.offer(core.Offer{Kind: core.OfferBaseDone})
	}
}

// end offers the frame of the base-end, which the core goes on from to the old generation.
func (x *compactRun) end() {
	body, rec := x.c.endRecord()
	if err := checkBase(body); err != nil {
		driverBug("the base-end: %v", err)
	}
	if err := x.frame(body, &rec, true); err != nil && !x.over() {
		driverBug("the base-end is refused: %v", err)
	}
}

// frame is the sink of the frames of the base: it offers the length of the frame, and the core says where it goes.
func (x *compactRun) frame(body []byte, rec *record, end bool) error {
	if x.over() {
		return errCoreEnded
	}
	if err := checkBase(body); err != nil {
		return err
	}
	c := x.c
	n := int64(frameLen(len(body)))
	into := len(c.segs)
	if last := c.last(); last.records > 0 && int64(last.end)+n > x.db.o.SegmentBytes {
		into++
	}
	x.frameOf = pendingFrame{body: body, rec: rec, n: n, seg: into}
	kind := core.OfferFrame
	if end {
		kind = core.OfferEndFrame
	}
	x.offer(core.Offer{Kind: kind, Len: nonNeg(n)})
	if x.over() {
		return errCoreEnded
	}
	return nil
}

// removeOld offers the number of the segments of the old generation, which it opens first, so that the Views that read the
// old state can go on reading objects in them.
func (x *compactRun) removeOld() {
	db := x.db
	segs, err := listSegments(db.fsys)
	if err != nil {
		x.abort(err)
		return
	}
	var olds []segFile
	for _, s := range segs {
		if s.gen == x.old.gen {
			if _, err := db.handles.file(s.gen, s.index); err != nil {
				x.abort(err)
				return
			}
			olds = append(olds, s)
		}
	}
	slices.Reverse(olds)
	x.olds = olds
	x.offer(core.Offer{Kind: core.OfferOld, Len: uint64(len(olds))})
}

func (x *compactRun) exec(ins core.Instr) error {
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
	case core.InstrSyncDir:
		return x.syncDir(ins)
	case core.InstrHeadWrite:
		onHead(ins)
		err := db.head.write(db.cur.Load())
		if err != nil && ins.Count {
			db.headErrors.Add(1)
		}
		return err
	case core.InstrPoint:
		return db.hook(pointName(ins.Point))
	case core.InstrSwitch:
		x.switchSegment(ins)
		return nil
	case core.InstrPublish:
		db.cur.Store(x.compaction().st)
		return nil
	case core.InstrCheckpoint:
		db.ckptMu.Lock()
		err := db.checkpointLocked(x.compaction().st)
		db.ckptMu.Unlock()
		return err
	case core.InstrNone, core.InstrDone, core.InstrFail, core.InstrStop, core.InstrMark, core.InstrTruncate,
		core.InstrMkdir, core.InstrHeadSync, core.InstrWant:
	}
	driverBug("an instruction of the kind %d in a compaction", ins.Kind)
	return nil
}

// compaction returns the compaction, which a replacement of a segment has not.
func (x *compactRun) compaction() *compaction {
	if x.c == nil {
		driverBug("the replacement of a segment goes on in a new generation")
	}
	return x.c
}

// genSeg returns the segment of the new generation that the instruction is about: one that has its header, or the one
// whose file Go has made and whose header it has not written.
func (x *compactRun) genSeg(ins core.Instr) *segment {
	c := x.compaction()
	if ins.Gen != uint64(x.old.gen)+1 || ins.FirstSeq != uint64(x.old.seq) {
		driverBug("the core means the segment %d/%d from %d of the new generation %d from %d", ins.Gen, ins.Seg, ins.FirstSeq,
			x.old.gen+1, x.old.seq)
	}
	n := uint64(len(c.segs))
	switch {
	case ins.Seg >= 1 && ins.Seg <= n:
		return c.segs[ins.Seg-1]
	case ins.Seg == n+1 && x.work != nil:
		return x.work
	}
	driverBug("the core means the segment %d of the new generation, which has %d with a header", ins.Seg, n)
	return nil
}

// replacement returns the segment that replaces the one of the DB, as the core means it.
func (x *compactRun) replacement(ins core.Instr) *segment {
	sameSegment(ins, x.db.seg)
	if x.repl == nil {
		driverBug("the instruction %d on a replacement that is not made", ins.Kind)
	}
	return x.repl
}

// rewriting checks that the instruction is about the file of an object that is written again, the last that was offered.
func (x *compactRun) rewriting(ins core.Instr) {
	if ins.Role != core.RoleObjTemp || smallInt(ins.Index) != x.nrw-1 {
		driverBug("the instruction %d on the role %d, the file %d, of the %d that are written again", ins.Kind, ins.Role,
			ins.Index, x.nrw)
	}
}

// file returns the open file that ins is about.
func (x *compactRun) file(ins core.Instr) vfs.File {
	switch ins.Role {
	case core.RoleObjTemp:
		x.rewriting(ins)
		return x.obj.f
	case core.RoleGenSeg:
		return x.genSeg(ins).f
	case core.RoleSegTemp:
		return x.replacement(ins).f
	case core.RoleNone, core.RoleObjDir, core.RoleObjects, core.RoleCurSeg, core.RoleNewSeg, core.RoleTornSeg, core.RoleLog,
		core.RoleRoot, core.RoleHead, core.RoleCkpTemp, core.RoleOtherSeg, core.RoleOldSeg:
	}
	driverBug("the instruction %d on the role %d, which is no file that is open", ins.Kind, ins.Role)
	return nil
}

func (x *compactRun) create(ins core.Instr) error {
	db := x.db
	switch ins.Role {
	case core.RoleObjTemp:
		x.rewriting(ins)
		f, tmp, err := createTemp(db.fsys, path.Dir(objName(x.obj.hash))+"/.tmp-")
		if err != nil {
			return err
		}
		x.obj.f, x.obj.tmp = f, tmp
		return nil
	case core.RoleGenSeg:
		c := x.compaction()
		if ins.Gen != uint64(x.old.gen)+1 || ins.Seg != uint64(len(c.segs))+1 || ins.FirstSeq != uint64(x.old.seq) {
			driverBug("the core makes the segment %d/%d from %d, after %d, in the new generation %d from %d", ins.Gen, ins.Seg,
				ins.FirstSeq, len(c.segs), x.old.gen+1, x.old.seq)
		}
		x.work = nil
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
		s.f, x.work = f, s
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
		x.repl = &segment{name: old.name, version: currentVersion(), gen: old.gen, index: old.index, firstSeq: old.firstSeq,
			salt: binary.LittleEndian.Uint64(salt[:]), end: segHeaderSize, f: f}
		x.tempName = tmp
		return nil
	case core.RoleNone, core.RoleObjDir, core.RoleObjects, core.RoleCurSeg, core.RoleNewSeg, core.RoleTornSeg, core.RoleLog,
		core.RoleRoot, core.RoleHead, core.RoleCkpTemp, core.RoleOtherSeg, core.RoleOldSeg:
	}
	driverBug("a create of the role %d in a compaction", ins.Role)
	return nil
}

func (x *compactRun) write(ins core.Instr) error {
	switch ins.What {
	case core.WhatObjData:
		x.rewriting(ins)
		if ins.Off != 0 || ins.Size != 0 {
			driverBug("the core writes an object at %d, %d bytes", ins.Off, ins.Size)
		}
		return writeAt(x.obj.f, append(core.PutObjHeader(coreParams()), x.obj.data...), 0)
	case core.WhatSegHeader:
		var s *segment
		if ins.Role == core.RoleSegTemp {
			s = x.replacement(ins)
		} else {
			if ins.Role != core.RoleGenSeg {
				driverBug("the core writes a header on the role %d", ins.Role)
			}
			if s = x.genSeg(ins); s != x.work {
				driverBug("the core writes the header of the segment %d, which has it", ins.Seg)
			}
		}
		h := core.PutSegHeader(coreParams(), core.SegHeader{Version: s.version, Gen: uint64(s.gen), Index: uint64(s.index),
			FirstSeq: uint64(s.firstSeq), Salt: s.salt})
		if ins.Off != 0 || ins.Size != int64(len(h)) {
			driverBug("the core writes a header at %d, %d bytes", ins.Off, ins.Size)
		}
		if err := writeAt(s.f, h, 0); err != nil {
			return err
		}
		if s == x.work {
			c := x.c
			c.segs = append(c.segs, s)
			c.st.logBytes += segHeaderSize
			x.work = nil
		}
		return nil
	case core.WhatBaseFrame:
		return x.writeFrame(ins)
	case core.WhatNone, core.WhatFrame, core.WhatCkpBody, core.WhatCkpHeader:
	}
	driverBug("a write of the kind %d in a compaction", ins.What)
	return nil
}

// writeFrame writes the frame that the core has been offered, in the segment that it says, which is the last one.
func (x *compactRun) writeFrame(ins core.Instr) error {
	c := x.compaction()
	f := x.frameOf
	if f.rec == nil {
		driverBug("the core writes a frame that it was not offered")
	}
	seg := x.genSeg(ins)
	if smallInt(ins.Seg) != f.seg || seg != c.last() || ins.Off != int64(seg.end) || ins.Size != f.n {
		driverBug("the core writes a frame of %d bytes at %d in the segment %d, the engine %d bytes at %d in %d", ins.Size, ins.Off,
			ins.Seg, f.n, seg.end, f.seg)
	}
	x.frameOf = pendingFrame{}
	frame := c.frame(seg, f.body, f.rec, f.n)
	if err := seg.append(frame); err != nil {
		return err
	}
	c.appended(seg, frame, f.n)
	return nil
}

func (x *compactRun) rename(ins core.Instr) error {
	switch ins.Role {
	case core.RoleObjTemp:
		x.rewriting(ins)
		err := x.db.fsys.Rename(x.obj.tmp, objName(x.obj.hash))
		x.obj.data = nil
		return err
	case core.RoleSegTemp:
		s := x.replacement(ins)
		return x.db.fsys.Rename(x.tempName, s.name)
	case core.RoleNone, core.RoleObjDir, core.RoleObjects, core.RoleCurSeg, core.RoleNewSeg, core.RoleTornSeg, core.RoleLog,
		core.RoleRoot, core.RoleHead, core.RoleCkpTemp, core.RoleOtherSeg, core.RoleGenSeg, core.RoleOldSeg:
	}
	driverBug("a rename of the role %d in a compaction", ins.Role)
	return nil
}

// removeName returns the name of the file that ins removes.
func (x *compactRun) removeName(ins core.Instr) string {
	switch ins.Role {
	case core.RoleOtherSeg:
		return segmentToRemove(ins, x.others)
	case core.RoleOldSeg:
		return segmentToRemove(ins, x.olds)
	case core.RoleObjTemp:
		x.rewriting(ins)
		return x.obj.tmp
	case core.RoleGenSeg:
		return x.genSeg(ins).name
	case core.RoleSegTemp:
		x.replacement(ins)
		return x.tempName
	case core.RoleNone, core.RoleObjDir, core.RoleObjects, core.RoleCurSeg, core.RoleNewSeg, core.RoleTornSeg, core.RoleLog,
		core.RoleRoot, core.RoleHead, core.RoleCkpTemp:
	}
	driverBug("a remove of the role %d in a compaction", ins.Role)
	return ""
}

// segmentToRemove returns the name of the segment that ins, the one in the order of their removal that its index says,
// removes from segs.
func segmentToRemove(ins core.Instr, segs []segFile) string {
	if ins.Index >= uint64(len(segs)) {
		driverBug("the core removes the segment %d of %d", ins.Index, len(segs))
	}
	return segs[ins.Index].name
}

func (x *compactRun) syncDir(ins core.Instr) error {
	db := x.db
	switch ins.Role {
	case core.RoleObjDir:
		if x.synced >= len(x.dirs) || ins.Index != uint64(x.dirs[x.synced]) {
			driverBug("the core syncs the directory %d as the %dth of %d", ins.Index, x.synced, len(x.dirs))
		}
		x.synced++
		return db.fsys.SyncDir(objDirName(ins.Index))
	case core.RoleLog:
		return db.fsys.SyncDir("log")
	case core.RoleRoot:
		return db.fsys.SyncDir(".")
	case core.RoleNone, core.RoleObjTemp, core.RoleObjects, core.RoleCurSeg, core.RoleNewSeg, core.RoleSegTemp,
		core.RoleTornSeg, core.RoleHead, core.RoleCkpTemp, core.RoleOtherSeg, core.RoleGenSeg, core.RoleOldSeg:
	}
	driverBug("a sync of the directory of the role %d in a compaction", ins.Role)
	return nil
}

// switchSegment is the bookkeeping of the engine when the core goes on in the segment that the compaction has made.
func (x *compactRun) switchSegment(ins core.Instr) {
	db := x.db
	switch ins.Role {
	case core.RoleGenSeg:
		c := x.compaction()
		if s := x.genSeg(ins); s != c.last() {
			driverBug("the core goes on in the segment %d, which is not the last of %d", ins.Seg, len(c.segs))
		}
		c.switchTo()
	case core.RoleSegTemp:
		s := x.replacement(ins)
		db.handles.replace(s.gen, s.index, s.f)
		db.seg = s
	case core.RoleNone, core.RoleObjTemp, core.RoleObjDir, core.RoleObjects, core.RoleCurSeg, core.RoleNewSeg,
		core.RoleTornSeg, core.RoleLog, core.RoleRoot, core.RoleHead, core.RoleCkpTemp, core.RoleOtherSeg, core.RoleOldSeg:
		driverBug("a switch to the role %d in a compaction", ins.Role)
	}
	x.switched = true
}
