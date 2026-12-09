//go:build linux && cgo && whiteroom_core

package logdb

import (
	"context"
	"fmt"
	"path"
	"slices"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/core"
	"github.com/WhiteRoomLab/whiteroom/internal/logdb/vfs"
)

// scanProbe is what a test sets to look at the steps of the scan of the core: each function is called at the place where
// the core has decided and Go has not yet acted, so that it can say what Go would have decided there. Production passes
// nil, and the scan does not call any of them. An error that a function returns ends the scan.
type scanProbe struct {
	fit    func(useCk, paired bool)                                                                        // a checkpoint names the generation
	header func(sc *logScan, p string, b []byte, s segFile, last bool, info core.SegmentInfo) error        // before the decision is used
	headed func(sc *logScan, cs *core.Salvage, p string, b []byte, s segFile, info core.SegmentInfo) error // after it
	event  func(sc *logScan, p string, b []byte, pos segOff, salt uint64, last bool, ev core.ScanEvent) error
	// after is called when sc has taken the record at pos, which the core handed out and Go decoded as rec.
	after func(sc *logScan, p string, pos segOff, ev core.ScanEvent, rec *record) error
}

// coreError makes the error that the engine returns for the failure f of the core, for the file at p that holds b.
func coreError(p string, f *core.Failure, b []byte) error {
	switch {
	case f == nil:
		return nil
	case f.Kind == core.KindVersion:
		return &VersionError{Path: p, Version: f.Version(), Known: currentVersion()}
	case f.Kind == core.KindCorrupt:
		return &CorruptError{Path: p, Offset: f.Offset, Reason: f.Reason(b)}
	}
	return fmt.Errorf("failure %+v", f)
}

func ckpFitHeader(h ckpHeader) core.CkpHeader {
	return core.CkpHeader{
		Version: h.version, RecCRC: h.recCRC, Gen: uint64(h.gen), Seq: uint64(h.seq), Seg: uint64(h.seg), Off: nonNeg(int64(h.off)),
		BodyLen: nonNeg(h.bodyLen), BodyCRC: h.bodyCRC,
	}
}

// coreCheckpointFit is checkpointFit with the decisions of the core: Go reads the segment of the checkpoint.
func coreCheckpointFit(ctx context.Context, fsys vfs.FS, g generation, ck *checkpoint) (bool, int, error) {
	h := ck.h
	i := slices.IndexFunc(g.segs, func(s segFile) bool { return s.index == h.seg })
	if i < 0 {
		use, n, f := core.CheckpointFit(coreParams(), false, nil, ckpFitHeader(h))
		if f != nil {
			return false, 0, fmt.Errorf("the core fails without a segment: %+v", f)
		}
		return use, n, nil
	}
	if err := ctx.Err(); err != nil {
		return false, 0, err
	}
	b, err := readRange(fsys, g.segs[i].name, 0, -1, false)
	if err != nil {
		return false, 0, err
	}
	use, n, f := core.CheckpointFit(coreParams(), true, b, ckpFitHeader(h))
	if f != nil {
		return false, 0, coreError(path.Join(fsys.Name(), g.segs[i].name), f, b)
	}
	return use, n, nil
}

// coreScanner is the scan of the segments of one generation: the core says what is in them, and sc takes it.
type coreScanner struct {
	sc      *logScan
	cs      *core.Salvage
	probe   *scanProbe
	scratch *bodyScratch // the cursor of the core and its buffer, reused by every record
}

// newCoreScanner makes the scan of the core for the generation that sc scans, which has its checkpoint set. probe may be nil.
func newCoreScanner(sc *logScan, probe *scanProbe) *coreScanner {
	return &coreScanner{sc: sc, cs: core.NewSalvage(uint64(sc.gen), sc.useCk, uint64(sc.ckSeq)), probe: probe, scratch: new(bodyScratch)}
}

// readSegment is goScanner.readSegment with the decision of the core about the header, and the scan of the core.
func (r *coreScanner) readSegment(ctx context.Context, fsys vfs.FS, s segFile, last bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b, err := readRange(fsys, s.name, 0, -1, false)
	if err != nil {
		return err
	}
	sc := r.sc
	p := path.Join(fsys.Name(), s.name)
	info := r.cs.Segment(coreParams(), b, uint64(s.index), last)
	if pr := r.probe; pr != nil && pr.header != nil {
		if err := pr.header(sc, p, b, s, last, info); err != nil {
			return err
		}
	}
	if info.IsVersion {
		return coreError(p, info.Fail, b)
	}
	switch info.Decision {
	case core.DecisionTornSegment:
		sc.tornSeg = s.name
		return nil
	case core.DecisionGapWhole:
		sc.gap(p, 0, int64(len(b)), info.Fail.Reason(b))
		return nil
	case core.DecisionRescued:
		sc.addSpan(p, 0, segHeaderSize, "bad header CRC", false)
	case core.DecisionFirst:
		sc.q.seq = seqNum(info.FirstSeq)
	case core.DecisionScan:
	case core.DecisionVersion:
		driverBug("the core decides on a version without a failure")
	}
	if pr := r.probe; pr != nil && pr.headed != nil {
		if err := pr.headed(sc, r.cs, p, b, s, info); err != nil {
			return err
		}
	}
	sc.segs[s.index] = segMeta{name: s.name, salt: info.Salt}
	if err := r.scanBytes(s.index, p, b, info.Salt, last); err != nil {
		return err
	}
	return sc.stop
}

// scanBytes is logScan.scanBytes: the core says what is at each position, and the methods of sc take the events.
func (r *coreScanner) scanBytes(index segNum, p string, b []byte, salt uint64, last bool) error {
	sc := r.sc
	sc.endPath, sc.endOff = p, segOff(len(b))
	pos := segOff(segHeaderSize)
	for sc.stop == nil {
		ev := r.cs.Next(coreParams(), b)
		if pr := r.probe; pr != nil && pr.event != nil {
			if err := pr.event(sc, p, b, pos, salt, last, ev); err != nil {
				return err
			}
		}
		if ev.Kind == core.ScanEnd {
			return nil
		}
		if fromCore64(ev.Off) != int64(pos) {
			driverBug("the core's event is at %d, Go is at %d", ev.Off, pos)
		}
		switch ev.Kind {
		case core.ScanRecord:
			n, pad := fromCoreInt(ev.Len), fromCoreInt(ev.Pad)
			from, to := int64(pos)+8, int64(pos)+8+fromCore64(uint64(ev.BodyLen))
			if to > int64(len(b)) || int64(pos)+int64(n) > int64(len(b)) {
				driverBug("the core's record at %d runs past the end of the segment", pos)
			}
			rec, err := coreRecordOps(b[from:to], record{typ: recType(ev.Typ), seq: seqNum(ev.Seq), part: ev.Part, end: baseEnd{
				parts: ev.Counts.Parts, keys: ev.Counts.Keys, objects: ev.Counts.Objects, events: ev.Counts.Events,
				nextEvent: ev.Counts.NextEvent,
			}}, r.scratch)
			if err != nil {
				return fmt.Errorf("%s offset %d: %w", p, pos, err)
			}
			sc.record(index, p, pos, n, pad, &rec, ev.CRC, ev.Lost)
			if pr := r.probe; pr != nil && pr.after != nil {
				if err := pr.after(sc, p, pos, ev, &rec); err != nil {
					return err
				}
			}
			pos += segOff(n)
		case core.ScanGap:
			sc.gap(p, int64(pos), fromCore64(ev.Len), ev.Why.Reason(b))
			pos += segOff(fromCore64(ev.Len))
		case core.ScanTorn:
			if !sc.cut { // what Open cuts. A record that the checkpoint names is no torn tail: it was synced.
				sc.torn = &tornTail{name: path.Join("log", path.Base(p)), off: pos}
			}
			return nil
		case core.ScanGapToEnd:
			sc.gap(p, int64(pos), fromCore64(ev.Len), ev.Why.Reason(b))
			return nil
		case core.ScanEnd:
		}
	}
	return nil
}
