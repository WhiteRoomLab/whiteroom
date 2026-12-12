//go:build linux && cgo && whiteroom_core

package core

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"unsafe"
)

// The numbers (the positions in Core.Ckpt_Order.Ckpt_Phase) of the phases that word 0 of the context of a checkpoint has.
const (
	kIdle = iota
	kCreate
	kBody
	kHeader
	kSync
	kClose
	kPointSynced
	kRename
	kPointRenamed
	kSyncDir
	kMark
	kPointDone
	kClClose
	kClRemove
	kPhases
)

// The bits of word 1 of the context of a checkpoint.
const (
	fStopped = 1 << iota
	fCreated
	fOpen
	fTmpSynced
	fRenamed
	fDirSynced
	fSyncFailed
	fCleanRemove
	fCleanStop
	fAll = 1<<iota - 1
)

// kctx is the context of a checkpoint as the tests read its words.
type kctx struct {
	phase                                         uint64
	stopped, created, open, tmpSynced, renamed    bool
	dirSynced, syncFailed, cleanRemove, cleanStop bool
}

func kctxOf(words []uint64) kctx {
	f := words[1]
	return kctx{phase: words[0], stopped: f&fStopped != 0, created: f&fCreated != 0, open: f&fOpen != 0,
		tmpSynced: f&fTmpSynced != 0, renamed: f&fRenamed != 0, dirSynced: f&fDirSynced != 0, syncFailed: f&fSyncFailed != 0,
		cleanRemove: f&fCleanRemove != 0, cleanStop: f&fCleanStop != 0}
}

// phaseOk is what the phases need of the context (Core.Ckpt_Order.Phase_Ok), written again.
func (k kctx) phaseOk() bool {
	writing := k.created && k.open && !k.tmpSynced && !k.renamed && !k.dirSynced && !k.syncFailed && !k.cleanRemove && !k.cleanStop
	closedSynced := k.created && !k.open && k.tmpSynced && !k.renamed && !k.dirSynced && !k.syncFailed && !k.cleanRemove &&
		!k.cleanStop
	placed := k.created && !k.open && k.tmpSynced && k.renamed && !k.syncFailed && !k.cleanRemove && !k.cleanStop
	switch k.phase {
	case kIdle:
		return !k.open
	case kCreate:
		return !k.stopped && !k.created && !k.open && !k.tmpSynced && !k.renamed && !k.dirSynced && !k.syncFailed &&
			!k.cleanRemove && !k.cleanStop
	case kBody, kHeader, kSync:
		return !k.stopped && writing
	case kClose:
		return k.open && k.created && k.tmpSynced && !k.renamed && !k.dirSynced && !k.syncFailed && !k.cleanRemove && !k.cleanStop
	case kPointSynced:
		return closedSynced && !k.dirSynced
	case kRename:
		return !k.stopped && closedSynced && !k.dirSynced
	case kPointRenamed:
		return placed && !k.dirSynced
	case kSyncDir:
		return !k.stopped && placed && !k.dirSynced
	case kMark, kPointDone:
		return placed && k.dirSynced
	case kClClose:
		return k.created && k.open && !k.renamed && !k.dirSynced && k.cleanRemove != k.cleanStop && (!k.cleanStop || k.stopped) &&
			(!k.syncFailed || k.cleanRemove)
	case kClRemove:
		return k.created && !k.open && !k.renamed && !k.dirSynced && !k.stopped && k.cleanRemove && !k.cleanStop
	}
	return false
}

// outcomeOk says which outcomes the instruction of a phase can be answered with: a point Ok or Aborted, the mark Ok, the
// others Ok or Failed.
func outcomeOk(phase uint64, o Outcome) bool {
	switch phase {
	case kIdle:
		return false
	case kPointSynced, kPointRenamed, kPointDone:
		return o != OutcomeFailed
	case kMark:
		return o == OutcomeOK
	}
	return o != OutcomeAborted
}

// The instructions that come while the writer has stopped, and after a failed sync.
var (
	afterStop       = []InstrKind{InstrClose, InstrPoint, InstrMark, InstrDone, InstrFail, InstrStop}
	afterSyncFailed = []InstrKind{InstrClose, InstrRemove, InstrFail}
	writes          = []InstrKind{InstrCreate, InstrWrite, InstrRename, InstrRemove, InstrTruncate, InstrMkdir, InstrHeadWrite}
)

// postErr checks the rules that the proof gives to every step (Core.Ckpt_Order.Ckpt_Post) on a step of the context from
// old to nw, with the outcome o and the stop flag s, which returned ins: it says which rule fails, if any.
func postErr(old, nw kctx, o Outcome, s bool, ins Instr) string {
	if !nw.phaseOk() {
		return "the context is not valid"
	}
	if ins.Kind == InstrNone {
		return "no instruction"
	}
	if nw.stopped != (old.stopped || s) {
		return "the stop is not kept"
	}
	if nw.stopped && !slices.Contains(afterStop, ins.Kind) {
		return fmt.Sprintf("the instruction %d after the stop", ins.Kind)
	}
	if nw.stopped && slices.Contains(writes, ins.Kind) {
		return "a write after the stop"
	}
	if nw.stopped && nw.open && ins.Kind != InstrClose {
		return "an instruction other than the close, with the file open, after the stop"
	}
	// rule 6, the sync
	if nw.syncFailed && !old.syncFailed && (old.phase != kSync || o != OutcomeFailed) {
		return "a sync failed that did not"
	}
	if old.phase == kSync && o == OutcomeFailed && (!nw.syncFailed || ins.Kind != InstrClose || !ins.Ignore) {
		return "a failed sync is not followed by an ignored close"
	}
	if old.syncFailed && !nw.syncFailed {
		return "the failed sync is forgotten"
	}
	if nw.syncFailed && !slices.Contains(afterSyncFailed, ins.Kind) {
		return fmt.Sprintf("the instruction %d after a failed sync", ins.Kind)
	}
	if old.syncFailed && old.phase == kClClose && !nw.stopped && (ins.Kind != InstrRemove || !ins.Ignore) {
		return "a failed sync is not followed by the remove"
	}
	// rule 5 (a)
	if ins.Kind == InstrRename && (!nw.tmpSynced || nw.open || ins.Role != RoleCkpTemp) {
		return "a rename of a file that is not synced and closed"
	}
	if (ins.Kind == InstrCreate || ins.Kind == InstrWrite) && nw.tmpSynced {
		return "a write after the sync"
	}
	if nw.tmpSynced && !old.tmpSynced && (o != OutcomeOK || old.phase != kSync) {
		return "synced, but not by the sync"
	}
	if old.tmpSynced && !nw.tmpSynced {
		return "the sync is forgotten"
	}
	if ins.Kind == InstrSyncDir && (!nw.renamed || ins.Role != RoleRoot) {
		return "the directory is synced before the rename"
	}
	if nw.renamed && !old.renamed && (o != OutcomeOK || old.phase != kRename) {
		return "renamed, but not by the rename"
	}
	if nw.dirSynced && !old.dirSynced && (o != OutcomeOK || old.phase != kSyncDir || !nw.renamed) {
		return "the directory is synced, but not by its sync after the rename"
	}
	if ins.Kind == InstrMark && (!nw.dirSynced || !nw.renamed) {
		return "the mark before the sync of the directory"
	}
	if ins.Kind == InstrDone && !nw.dirSynced {
		return "done before the sync of the directory"
	}
	// the files, and the ends
	if ins.Kind == InstrRemove && (ins.Role != RoleCkpTemp || !ins.Ignore || !nw.created || nw.open || nw.renamed || nw.stopped) {
		return "a remove that should not be"
	}
	if ins.Kind == InstrClose && (ins.Role != RoleCkpTemp || !nw.open || ins.Ignore != (nw.phase == kClClose)) {
		return "a close that should not be"
	}
	if ins.Kind.Terminal() != (nw.phase == kIdle) {
		return "the end and the idle phase do not go together"
	}
	if ins.Kind == InstrStop && (!nw.stopped || nw.syncFailed) {
		return "a stop that should not be"
	}
	// the flags of the file and the kind of an end (Rule_K_Flags)
	if old.open && !nw.open && old.phase != kClose && old.phase != kClClose {
		return "the file was closed, but not by a close"
	}
	if nw.open && !old.open && (old.phase != kCreate || o != OutcomeOK) {
		return "the file is open, but not by its create"
	}
	if nw.created && !old.created && (old.phase != kCreate || o != OutcomeOK) {
		return "the file is made, but not by its create"
	}
	if (old.created && !nw.created) || (old.renamed && !nw.renamed) || (old.dirSynced && !nw.dirSynced) {
		return "what was done is forgotten"
	}
	if nw.cleanRemove && !old.cleanRemove && o == OutcomeOK {
		return "the removal is chosen by an outcome that is Ok"
	}
	if ins.Kind == InstrFail && o == OutcomeOK && !old.cleanRemove {
		return "a failure after an outcome that is Ok, outside the cleanup that removes"
	}
	if ins.Kind == InstrStop && (old.cleanRemove || (o != OutcomeOK && old.phase != kPointRenamed && old.phase != kClClose)) {
		return "a stop after a failed outcome, or in the cleanup that removes"
	}
	if nw.dirSynced && nw.phase == kIdle && ins.Kind != InstrDone {
		return "an end other than done after the sync of the directory"
	}
	return ""
}

func ckptIns(k InstrKind) Instr { return Instr{Kind: k, Role: RoleCkpTemp} }

func ckptIgn(k InstrKind) Instr {
	i := ckptIns(k)
	i.Ignore = true
	return i
}

func ckptBody() Instr {
	i := ckptIns(InstrWrite)
	i.What = WhatCkpBody
	return i
}

func ckptHeader() Instr {
	i := ckptIns(InstrWrite)
	i.What, i.Size = WhatCkpHeader, 64
	return i
}

func ckptPoint(p Point, ignore bool) Instr {
	return Instr{Kind: InstrPoint, Point: p, Ignore: ignore}
}

var (
	ckptSyncDir = Instr{Kind: InstrSyncDir, Role: RoleRoot}
	ckptMark    = Instr{Kind: InstrMark}
)

// kstep is an instruction that the core is to return, what Go answers to it, and whether the writer has stopped by then.
type kstep struct {
	ins  Instr
	out  Outcome
	stop bool
}

// kok is the steps in which Go answers Ok, with the writer not stopped.
func kok(is ...Instr) []kstep {
	out := make([]kstep, len(is))
	for i, x := range is {
		out[i] = kstep{ins: x}
	}
	return out
}

// kend is the step of an end, which has no answer.
func kend(k InstrKind) []kstep { return []kstep{{ins: Instr{Kind: k}}} }

func kcat(parts ...[]kstep) []kstep { return slices.Concat(parts...) }

// kwith returns steps with the outcome and the stop of its last step set.
func kwith(steps []kstep, out Outcome, stop bool) []kstep {
	steps = slices.Clone(steps)
	steps[len(steps)-1].out, steps[len(steps)-1].stop = out, stop
	return steps
}

// The instructions of a checkpoint that goes well, up to and including each.
var (
	kCreateS      = kok(ckptIns(InstrCreate))
	kBodyS        = kok(ckptBody())
	kHeaderS      = kok(ckptHeader())
	kSyncS        = kok(ckptIns(InstrSync))
	kCloseS       = kok(ckptIns(InstrClose))
	kPointSyncedS = kok(ckptPoint(PointCkpSynced, false))
	kRenameS      = kok(ckptIns(InstrRename))
	kPointRenS    = kok(ckptPoint(PointCkpRenamed, true))
	kSyncDirS     = kok(ckptSyncDir)
	kMarkS        = kok(ckptMark)
	kPointDoneS   = kok(ckptPoint(PointCkpDone, true))
)

func kCleanup(remove bool) []kstep {
	if remove {
		return kok(ckptIgn(InstrClose), ckptIgn(InstrRemove))
	}
	return kok(ckptIgn(InstrClose))
}

// kPrefix is the instructions of the happy path before the instruction n (0: the first).
func kPrefix(n int) []kstep {
	all := kcat(kCreateS, kBodyS, kHeaderS, kSyncS, kCloseS, kPointSyncedS, kRenameS, kPointRenS, kSyncDirS, kMarkS, kPointDoneS)
	return all[:n]
}

// playCkpt checks the instructions that the core returns against the script, answering as it says; with flip, the
// instructions that Go does not look at are answered with an error instead (it must change nothing).
func playCkpt(t *testing.T, label string, c *CheckpointWriter, first Instr, script []kstep, flip bool) {
	t.Helper()
	got := first
	for i, s := range script {
		if got != s.ins {
			t.Fatalf("%s: instruction %d: %+v, want %+v", label, i, got, s.ins)
		}
		if s.ins.Kind.Terminal() {
			if i != len(script)-1 {
				t.Fatalf("%s: the end is at %d of %d", label, i, len(script))
			}
			return
		}
		out := s.out
		if flip && s.ins.Ignore {
			out = OutcomeFailed
			if s.ins.Kind == InstrPoint {
				out = OutcomeAborted
			}
		}
		got = c.Next(out, s.stop)
	}
	t.Fatalf("%s: the script has no end", label)
}

func playAll(t *testing.T, label string, script []kstep, stoppedAtBegin bool) {
	t.Helper()
	for _, flip := range []bool{false, true} {
		c, first := BeginCheckpointWriter(stoppedAtBegin)
		playCkpt(t, fmt.Sprintf("%s (flip %v)", label, flip), c, first, script, flip)
		if flip {
			continue
		}
		// An end is the end: no call after it.
		if _, ok := c.tryNext(OutcomeOK, false); ok {
			t.Errorf("%s: a call after the end went on", label)
		}
	}
}

// TestCkptCatalog drives the checkpoint by hand in the order of checkpointLocked: the instructions of a checkpoint that
// goes well, and of each of the 8 exits by a failure, and of the abort of the hook before the rename.
func TestCkptCatalog(t *testing.T) {
	happy := kcat(kCreateS, kBodyS, kHeaderS, kSyncS, kCloseS, kPointSyncedS, kRenameS, kPointRenS, kSyncDirS, kMarkS,
		kPointDoneS, kend(InstrDone))
	playAll(t, "a checkpoint that goes well", happy, false)

	exits := []struct {
		name   string
		prefix int // the instructions that go well
		out    Outcome
		tail   []kstep
	}{
		{"the file is not made", 0, OutcomeFailed, kend(InstrFail)},
		{"the body is not written", 1, OutcomeFailed, kcat(kCleanup(true), kend(InstrFail))},
		{"the header is not written", 2, OutcomeFailed, kcat(kCleanup(true), kend(InstrFail))},
		{"the sync fails", 3, OutcomeFailed, kcat(kCleanup(true), kend(InstrFail))},
		{"the close fails", 4, OutcomeFailed, kcat(kok(ckptIgn(InstrRemove)), kend(InstrFail))},
		{"the hook before the rename aborts", 5, OutcomeAborted, kcat(kok(ckptIgn(InstrRemove)), kend(InstrFail))},
		{"the rename fails", 6, OutcomeFailed, kcat(kok(ckptIgn(InstrRemove)), kend(InstrFail))},
		{"the sync of the directory fails", 8, OutcomeFailed, kend(InstrFail)},
	}
	for _, e := range exits {
		script := kcat(kPrefix(e.prefix), kwith(kPrefix(e.prefix + 1)[e.prefix:], e.out, false), e.tail)
		playAll(t, e.name, script, false)
	}
}

// TestCkptStops drives the checkpoint with the stop of the writer at each answer: nothing but the close of the file, the
// hooks and the mark is asked for after it, and the checkpoint ends with a Stop where Go's engine stops, and with a
// failure after an instruction that failed.
func TestCkptStops(t *testing.T) {
	playAll(t, "stopped at the begin", kend(InstrStop), true)

	type stopCase struct {
		name   string
		prefix int // the instructions before the one that is answered
		out    Outcome
		tail   []kstep
	}
	stop := kend(InstrStop)
	cases := []stopCase{
		{"after the file is made", 0, OutcomeOK, kcat(kCleanup(false), stop)},
		{"after the body", 1, OutcomeOK, kcat(kCleanup(false), stop)},
		{"after the header", 2, OutcomeOK, kcat(kCleanup(false), stop)},
		{"after the sync", 3, OutcomeOK, kcat(kCloseS, kPointSyncedS, stop)},
		{"after the close", 4, OutcomeOK, kcat(kPointSyncedS, stop)},
		{"after the hook before the rename", 5, OutcomeOK, stop},
		{"after the rename", 6, OutcomeOK, kcat(kPointRenS, stop)},
		{"after the hook after the rename", 7, OutcomeOK, stop},
		{"after the sync of the directory", 8, OutcomeOK, kcat(kMarkS, kPointDoneS, kend(InstrDone))},
		{"after the mark", 9, OutcomeOK, kcat(kPointDoneS, kend(InstrDone))},
		{"after the hook that ends", 10, OutcomeOK, kend(InstrDone)},
		// an instruction that fails: its error is the checkpoint's, and the file stays
		{"the body fails", 1, OutcomeFailed, kcat(kCleanup(false), kend(InstrFail))},
		{"the header fails", 2, OutcomeFailed, kcat(kCleanup(false), kend(InstrFail))},
		{"the sync fails", 3, OutcomeFailed, kcat(kCleanup(false), kend(InstrFail))},
		{"the close fails", 4, OutcomeFailed, kend(InstrFail)},
		{"the hook before the rename aborts", 5, OutcomeAborted, kend(InstrFail)},
		{"the rename fails", 6, OutcomeFailed, kend(InstrFail)},
		{"the sync of the directory fails", 8, OutcomeFailed, kend(InstrFail)},
	}
	for _, c := range cases {
		script := kcat(kPrefix(c.prefix), kwith(kPrefix(c.prefix + 1)[c.prefix:], c.out, true), c.tail)
		playAll(t, c.name+", the writer stops", script, false)
	}

	// The stop at the answer of the close that follows a failure: the file stays.
	for _, n := range []int{1, 2, 3} {
		script := kcat(kPrefix(n), kwith(kPrefix(n + 1)[n:], OutcomeFailed, false), kwith(kok(ckptIgn(InstrClose)), OutcomeOK, true),
			kend(InstrFail))
		playAll(t, fmt.Sprintf("the writer stops at the cleanup close after instruction %d", n), script, false)
	}
	// The stop stays: a later answer that says the writer has not stopped does not undo it.
	script := kcat(kPrefix(1), kwith(kPrefix(2)[1:], OutcomeOK, true), kok(ckptIgn(InstrClose)), kend(InstrStop))
	playAll(t, "the stop stays", script, false)
	script = kcat(kPrefix(3), kwith(kPrefix(4)[3:], OutcomeOK, true), kCloseS, kPointSyncedS, kend(InstrStop))
	playAll(t, "the stop stays after the sync", script, false)
}

// TestGuardsCkpt makes bad calls: a NULL pointer, a number out of its range, an outcome that the instruction cannot
// have. The instruction is zero and the context as it was.
func TestGuardsCkpt(t *testing.T) {
	zero := func(s []uint64) bool { return !slices.ContainsFunc(s, func(w uint64) bool { return w != 0 }) }
	sentinel := func() []uint64 {
		s := make([]uint64, abi(21)/8)
		refill(s)
		return s
	}
	ptr := func(s []uint64) unsafe.Pointer {
		if len(s) == 0 {
			return nil
		}
		return unsafe.Pointer(&s[0])
	}
	cw := make([]uint64, abi(30)/8)
	if len(cw) != 8 {
		t.Fatalf("the context has %d words", len(cw))
	}

	// begin
	for _, c := range []struct {
		name    string
		w       unsafe.Pointer
		stopped int32
		ins     unsafe.Pointer
	}{
		{"NULL context", nil, 0, ptr(sentinel())},
		{"NULL instruction", ptr(cw), 0, nil},
		{"stopped 2", ptr(cw), 2, ptr(sentinel())},
		{"stopped -1", ptr(cw), -1, ptr(sentinel())},
	} {
		refill(cw)
		if st := checkpointBeginRaw(c.w, c.stopped, c.ins); st != statusBadCall {
			t.Errorf("begin, %s: %d", c.name, st)
		}
		if c.ins != nil && !zero(unsafe.Slice((*uint64)(c.ins), abi(21)/8)) {
			t.Errorf("begin, %s: the instruction is not zero", c.name)
		}
		if c.w != nil && !zero(cw) {
			t.Errorf("begin, %s: the context is not zero", c.name)
		}
	}
	refill(cw)
	if st := checkpointBeginRaw(ptr(cw), 0, ptr(sentinel())); st != statusOK {
		t.Fatalf("begin: %d", st)
	}

	// next: a context at each phase of a checkpoint that goes well
	var phases [][]uint64
	c, _ := BeginCheckpointWriter(false)
	phases = append(phases, c.words())
	for ins := c.Next(OutcomeOK, false); !ins.Kind.Terminal(); ins = c.Next(OutcomeOK, false) {
		phases = append(phases, c.words())
	}
	if len(phases) != 11 {
		t.Fatalf("%d contexts of a checkpoint", len(phases))
	}
	words := phases[3]
	check := func(name string, w []uint64, out uint32, stopped int32, insNil bool, wantUnchanged bool) {
		t.Helper()
		before := slices.Clone(w)
		ins := sentinel()
		ip := ptr(ins)
		if insNil {
			ip = nil
		}
		if st := checkpointNextRaw(ptr(w), out, stopped, ip); st != statusBadCall {
			t.Errorf("next, %s: status %d", name, st)
		}
		if !insNil && !zero(ins) {
			t.Errorf("next, %s: the instruction is not zero", name)
		}
		if wantUnchanged && !slices.Equal(w, before) {
			t.Errorf("next, %s: the context changed", name)
		}
	}
	check("NULL context", nil, 0, 0, false, false)
	check("NULL instruction", slices.Clone(words), 0, 0, true, true)
	check("outcome 3", slices.Clone(words), 3, 0, false, true)
	check("outcome 2^32-1", slices.Clone(words), ^uint32(0), 0, false, true)
	check("stopped 2", slices.Clone(words), 0, 2, false, true)
	check("stopped -1", slices.Clone(words), 0, -1, false, true)
	check("aborted for a write", slices.Clone(words), uint32(OutcomeAborted), 0, false, true)
	check("failed for a point", slices.Clone(phases[5]), uint32(OutcomeFailed), 0, false, true)
	check("aborted for the mark", slices.Clone(phases[9]), uint32(OutcomeAborted), 0, false, true)
	check("failed for the mark", slices.Clone(phases[9]), uint32(OutcomeFailed), 0, false, true)

	// Contexts that the core did not write: every word, changed or not sealed, and then sealed.
	for _, p := range phases {
		for i := range p {
			forged := slices.Clone(p)
			forged[i] ^= 1
			check(fmt.Sprintf("word %d changed, not sealed", i), forged, 0, 0, false, true)
		}
	}
	for _, edit := range []struct {
		name string
		edit func(w []uint64)
	}{
		{"a reserved word", func(w []uint64) { w[2] = 1 }},
		{"the last reserved word", func(w []uint64) { w[6] = 1 << 63 }},
		{"a phase out of range", func(w []uint64) { w[0] = kPhases }},
		{"a huge phase", func(w []uint64) { w[0] = ^uint64(0) }},
		{"a flag out of range", func(w []uint64) { w[1] |= fAll + 1 }},
		{"a huge flag word", func(w []uint64) { w[1] = ^uint64(0) }},
		{"the idle phase", func(w []uint64) { w[0], w[1] = kIdle, 0 }},
	} {
		forged := slices.Clone(words)
		edit.edit(forged)
		sealCkpt(forged)
		check(edit.name+", sealed", forged, 0, 0, false, true)
	}
	// the first words of a context of the writer
	w, _ := OpenWriter(wp, stdOpen)
	check("a context of the writer", slices.Clone(w.words()[:8]), 0, 0, false, true)
	check("no context", make([]uint64, 8), 0, 0, false, true)

	// The same context is not refused when it is right.
	for _, p := range phases {
		f := &CheckpointWriter{}
		f.setWords(slices.Clone(p))
		if _, ok := f.tryNext(OutcomeOK, false); !ok {
			t.Errorf("the context of the phase %d is refused", p[0])
		}
	}
}

// sealCkpt makes the check word of a context of a checkpoint that has been changed, as the core makes it.
func sealCkpt(w []uint64) {
	h := uint64(0x9E3779B97F4A7C15)
	for _, v := range w[:len(w)-1] {
		h = (h ^ v) * 0x100000001B3
	}
	w[len(w)-1] = h
}

// TestCkptEveryContext asks the core for the step of every context of a checkpoint that it can be given, as the words
// that Go would hold: each phase with each of the 512 values of the flags, sealed, each outcome and each stop flag. The
// core refuses exactly the contexts that the phases do not allow, and the step of every other keeps every rule that the
// proof gives (and reads the flags where the words say).
func TestCkptEveryContext(t *testing.T) {
	accepted, refused, steps := 0, 0, 0
	for phase := uint64(0); phase < kPhases; phase++ {
		for flags := uint64(0); flags <= fAll; flags++ {
			words := make([]uint64, 8)
			words[0], words[1] = phase, flags
			sealCkpt(words)
			old := kctxOf(words)
			for o := OutcomeOK; o <= OutcomeAborted; o++ {
				for _, stop := range []bool{false, true} {
					c := &CheckpointWriter{}
					c.setWords(slices.Clone(words))
					ins, ok := c.tryNext(o, stop)
					want := old.phaseOk() && phase != kIdle && outcomeOk(phase, o)
					if ok != want {
						t.Fatalf("phase %d, flags %b, outcome %d: accepted %v, want %v", phase, flags, o, ok, want)
					}
					if !ok {
						refused++
						if !slices.Equal(c.words(), words) {
							t.Fatalf("phase %d, flags %b: a refused call changed the context", phase, flags)
						}
						continue
					}
					accepted++
					nw := kctxOf(c.words())
					steps++
					if msg := postErr(old, nw, o, stop, ins); msg != "" {
						t.Fatalf("phase %d, flags %b, outcome %d, stop %v: %s: %+v, now phase %d flags %b", phase, flags, o, stop, msg, ins,
							nw.phase, c.words()[1])
					}
				}
			}
		}
	}
	t.Logf("%d steps of valid contexts checked, %d calls accepted, %d refused", steps, accepted, refused)
	if accepted < 100 || refused < 1000 {
		t.Errorf("%d accepted, %d refused", accepted, refused)
	}
}

// ckptChecker checks the rules on the instructions that a checkpoint returns and the answers to them, without the
// context of the core: it knows only what it has seen.
type ckptChecker struct {
	t     *testing.T
	label string

	created, open, closed, renamed, dirSynced, marked bool
	synced, syncFailed, stopped, failed               bool
	bodies, headers                                   int
	last                                              Instr
	lastOut                                           Outcome
	asked                                             int
}

func (c *ckptChecker) errorf(format string, args ...any) {
	c.t.Helper()
	c.t.Errorf("%s, after %d instructions: %s", c.label, c.asked, fmt.Sprintf(format, args...))
}

// answered notes the answer to ins, and whether the writer has stopped by then.
func (c *ckptChecker) answered(ins Instr, out Outcome, stop bool) {
	c.stopped = c.stopped || stop
	ok := out == OutcomeOK
	if ins.Kind == InstrCreate {
		c.created, c.open = ok, ok
	}
	if ins.Kind == InstrWrite {
		c.synced = false
		if ok && ins.What == WhatCkpBody {
			c.bodies++
		}
		if ok && ins.What == WhatCkpHeader {
			c.headers++
		}
	}
	if ins.Kind == InstrSync {
		c.synced, c.syncFailed = ok, !ok
	}
	if ins.Kind == InstrClose {
		c.open, c.closed = false, true
	}
	if ins.Kind == InstrRename {
		c.renamed = ok
	}
	if ins.Kind == InstrSyncDir {
		c.dirSynced = ok
	}
	if ins.Kind == InstrMark {
		c.marked = true
	}
	if !ok && !ins.Ignore {
		c.failed = true
	}
	c.last, c.lastOut = ins, out
}

// emitted checks the instruction that the core returned.
func (c *ckptChecker) emitted(ins Instr) {
	c.t.Helper()
	c.asked++
	if c.stopped {
		if !slices.Contains(afterStop, ins.Kind) {
			c.errorf("the instruction %+v after the stop", ins)
		}
		if c.open && ins.Kind != InstrClose {
			c.errorf("the instruction %+v with the file open after the stop", ins)
		}
	}
	if c.syncFailed {
		if !slices.Contains(afterSyncFailed, ins.Kind) {
			c.errorf("the instruction %+v after the failed sync", ins)
		}
		if ins.Kind == InstrRemove && c.stopped {
			c.errorf("a remove after the stop")
		}
	}
	if ins.Kind == InstrCreate {
		if c.asked != 1 {
			c.errorf("a create that is not the first")
		}
	}
	if ins.Kind == InstrWrite {
		if !c.open || c.synced {
			c.errorf("a write to a file that is not open, or after its sync")
		}
		if ins.What == WhatCkpHeader && c.bodies != 1 {
			c.errorf("the header without the body")
		}
		if ins.What == WhatCkpBody && (c.bodies != 0 || c.headers != 0) {
			c.errorf("the body twice, or after the header")
		}
	}
	if ins.Kind == InstrSync {
		if !c.open || c.bodies != 1 || c.headers != 1 {
			c.errorf("a sync before both writes")
		}
	}
	if ins.Kind == InstrClose {
		if !c.open {
			c.errorf("a close of a file that is not open")
		}
		if ins.Ignore != (c.last.Kind != InstrSync || c.lastOut != OutcomeOK) {
			c.errorf("a close with ignore %v after %+v answered %d", ins.Ignore, c.last, c.lastOut)
		}
	}
	if ins.Kind == InstrRename {
		if !c.synced || !c.closed || c.syncFailed || c.stopped || c.bodies != 1 || c.headers != 1 {
			c.errorf("a rename of a file that was not synced and closed, with nothing written since")
		}
	}
	if ins.Kind == InstrSyncDir {
		if !c.renamed || c.stopped {
			c.errorf("a sync of the directory before the rename, or after the stop")
		}
	}
	if ins.Kind == InstrMark {
		if !c.dirSynced || !c.renamed {
			c.errorf("the mark before the sync of the directory after the rename")
		}
	}
	if ins.Kind == InstrRemove {
		if !c.created || c.open || c.renamed || c.stopped || !ins.Ignore {
			c.errorf("a remove that should not be: %+v", ins)
		}
	}
	if ins.Kind == InstrPoint {
		if (ins.Point == PointCkpSynced) != !ins.Ignore {
			c.errorf("the ignore flag of the point %d is %v", ins.Point, ins.Ignore)
		}
	}
	if ins.Kind == InstrDone {
		if !c.marked || c.failed || c.open {
			c.errorf("done before the mark, after a failure, or with the file open")
		}
	}
	if ins.Kind == InstrFail {
		if !c.failed || c.open {
			c.errorf("a failure that no instruction had, or with the file open")
		}
	}
	if ins.Kind == InstrStop {
		if !c.stopped || c.failed || c.open || c.syncFailed {
			c.errorf("a stop that should not be")
		}
	}
}

func randomCkpt(t *testing.T, r *rand.Rand, label string, pf, ps float64, ends map[InstrKind]int) int {
	c := &ckptChecker{t: t, label: label}
	stopAt := r.Float64() < 0.02
	w, ins := BeginCheckpointWriter(stopAt)
	c.stopped = stopAt
	c.emitted(ins)
	n := 0
	for !ins.Kind.Terminal() {
		n++
		if n > 100 {
			c.errorf("a checkpoint of 100 instructions")
			return n
		}
		out := OutcomeOK
		if r.Float64() < pf && ins.Kind != InstrMark {
			out = OutcomeFailed
			if ins.Kind == InstrPoint {
				out = OutcomeAborted
			}
		}
		stop := r.Float64() < ps
		c.answered(ins, out, stop)
		ins = w.Next(out, stop)
		c.emitted(ins)
	}
	ends[ins.Kind]++
	if _, ok := w.tryNext(OutcomeOK, false); ok {
		c.errorf("a call after the end went on")
	}
	return n
}

// TestCkptRandom drives checkpoints with random failures and random stops of the writer, and checks the rules on the
// instructions alone.
func TestCkptRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(11, 12))
	ends := map[InstrKind]int{}
	total := 0
	for round := range 40000 {
		pf, ps := 0.0, 0.0
		switch round % 4 {
		case 1:
			pf = 0.15
		case 2:
			ps = 0.15
		case 3:
			pf, ps = 0.1, 0.1
		}
		total += randomCkpt(t, r, fmt.Sprintf("round %d", round), pf, ps, ends)
		if t.Failed() {
			return
		}
	}
	t.Logf("40000 checkpoints, %d instructions; ends %v", total, ends)
	for _, k := range []InstrKind{InstrDone, InstrFail, InstrStop} {
		if ends[k] < 1000 {
			t.Errorf("%d checkpoints end with %d", ends[k], k)
		}
	}
}
