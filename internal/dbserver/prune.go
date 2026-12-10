package dbserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/WhiteRoomLab/whiteroom/internal/dbschema"
	"github.com/WhiteRoomLab/whiteroom/internal/logdb"
)

// Deleted is what CompactLogin did to the login history.
type Deleted struct {
	// First and Last are the numbers of the first and of the last login record that the compaction dropped: 0 if it
	// dropped none.
	First, Last uint64
	// Cutoff is the time that the dropped records are older than.
	Cutoff time.Time
	// Stopped says where and why the deletion stopped at evidence that would have let it go further, such as
	// "record 7: prev is not the hash of record 6"; "" if it did not.
	Stopped string
	// Schema is the table schema of the store if it is older than dbschema.TableVersion and records were kept for that
	// reason, which is why First and Last are 0; else 0.
	Schema uint64
	// LeftBefore, LeftBy and LeftLast are set when the call dropped records that an earlier deletion left, and the store has no
	// event of that deletion: the first record that the deletion kept, which the chain start names, the time of the chain start, and
	// the last of the records that it left that were dropped (the first is First). Last is LeftLast if those are all that the call
	// dropped, and above it if it dropped new records too. Else they are 0 and the zero time.
	LeftBefore uint64
	LeftBy     time.Time
	LeftLast   uint64
}

// CompactLogin is m.Compact that also drops the oldest records of the login history: those whose commit the daemon marked
// more than one calendar year before the earlier of now and the newest mark of the store. The activity log, and every
// event that is not a login record, are kept.
//
// The records go as a prefix in the order of their events, and only while their chain is whole. A commit that has no mark
// (one that a loss of events has left without it) gives its records the time of the first mark after them in the log, of any
// commit, which they are no younger than. The walk stops at a record that is not old enough or has no mark after it, and at
// evidence: a record that does not follow the one before it (unless a break is accepted for it, by the rule of
// dbschema.BreakHonored, which also lets the first record that is walked go, record 1 or the first that remains after a deletion
// when no record is left before it; or it follows a hole that a repair recorded or a gap that is accepted, as VerifyAudit has
// it), an event that is no record, a chain start or a row of a break, of a hole or of an accepted gap that cannot be read. At
// evidence it also keeps the record before, so that the pair stays for a repair. A record that the walk takes through a break, a
// hole or an accepted gap is never the first that remains: the cut moves back before it, and the rows of the breaks, of the
// holes and of the gaps stay.
//
// If records are to go, one Update first commits the new chain start, the event of the deletion and a mark of now, so that
// VerifyAudit checks the log from the first record that remains at every point. A compaction that stops before its end
// leaves records. The next call drops them, whatever their age and without a new chain start, if they are exactly the
// records before the chain start (K is the first that remains): they follow each other (a hole that a repair recorded or a gap
// that is accepted passes, as for VerifyAudit), and they end with the record K-1, which has the hash that the chain start has,
// or go on through holes and accepted gaps (dbschema.ChainPass) to the first record that is walked or, if none is, to the head of
// the login history (dbschema.ChainEndPass), as VerifyAudit passes them, and the step across K is the one that dbschema.ChainCross
// accepts: the row that ends with K-1 has that hash, or a row holds K-1 and K. The event of the deletion is not needed: the chain
// start says what the deletion left, and a store that has lost the event has it in Deleted.LeftBy. They go also when the walk
// then stops at the first record that remains, which the chain start names (K): a break at it that no row accepts, or a first
// record that is above it. The record before K goes with them: its hash is the one that the chain start (and the event of the
// deletion, if the store has it) keeps. Otherwise they are evidence, and the call keeps them and says where it stopped. The cutoff of a
// call that drops only them is that of the event of the deletion, if the store has it.
//
// The mark that the commit of a deletion or of an acceptance of a break appends is the time of that trace, and not the
// newest mark: a store that has had no commit since is not cut further by the compactions that follow.
//
// A store of a table schema older than dbschema.TableVersion is compacted and nothing is dropped from it: the chain start
// and the event of a deletion are of the schema 8, which the first writer that opens the store (store.Open) makes it.
// Deleted.Schema says so.
//
// It reads every event once before it compacts, and keeps the hash and the time of each login record that it walks up to
// the first that is not old enough.
func CompactLogin(ctx context.Context, m *logdb.Maintenance, now time.Time) (Deleted, error) {
	now = now.UTC()
	p := &loginPass{upper: now.AddDate(-1, 0, 0)}
	if err := m.View(ctx, p.readChains); err != nil {
		return Deleted{}, err
	}
	if err := m.Events(ctx, p.event); err != nil {
		return Deleted{}, err
	}
	p.end()
	d := p.plan(now)
	var schema uint64
	if p.schema != 0 && (d.cut > 0 || d.limit > 0) {
		schema = p.schema
		d.cut, d.limit, d.dropFirst, d.dropLast = 0, 0, 0, 0
		d.leftBefore, d.leftBy, d.leftLast = 0, time.Time{}, 0
	}
	if d.cut > 0 {
		last := p.recs[d.cut-1]
		err := m.Update(ctx, func(tx *logdb.Tx) error {
			start := dbschema.ChainStart{First: d.first, Prev: last.sum, At: now}
			if err := tx.Put(dbschema.TableChains, dbschema.ChainStartKey(dbschema.LogLogin), dbschema.AppendChainStart(nil, start)); err != nil {
				return err
			}
			deleted := dbschema.Deleted{Log: dbschema.LogLogin, First: d.first, Prev: last.sum, Cutoff: d.cutoff}
			if err := tx.AppendEvent(dbschema.AppendDeleted(nil, deleted)); err != nil {
				return err
			}
			return tx.AppendEvent(dbschema.AppendMark(nil, now))
		})
		if err != nil {
			return Deleted{}, err
		}
	}
	var r logdb.Rewrite
	if d.limit > 0 {
		r.Event = func(e logdb.Event) ([]byte, bool) {
			if e.Number <= d.limit && !dbschema.IsDaemonEvent(e.Data) {
				if log, n, _, ok := dbschema.ReadRecordID(e.Data); ok && log == dbschema.LogLogin && n < d.first {
					return nil, false
				}
			}
			return e.Data, true
		}
	}
	if err := m.Compact(ctx, r); err != nil {
		return Deleted{}, err
	}
	return Deleted{First: d.dropFirst, Last: d.dropLast, Cutoff: d.cutoff, Stopped: d.stopped, Schema: schema,
		LeftBefore: d.leftBefore, LeftBy: d.leftBy, LeftLast: d.leftLast}, nil
}

// loginRecord is a login record that the walk has accepted.
type loginRecord struct {
	n, event uint64
	sum      [sha256.Size]byte
	at       time.Time // the time of the mark of its commit; zero if the commit has none
	honored  bool      // the walk took it through a break that is accepted for it, or through a hole or an accepted gap
}

// loginPass is the pass of CompactLogin over the events.
type loginPass struct {
	upper  time.Time // a record that is not older than this is never dropped, so the walk does not keep any after it
	start  *dbschema.ChainStart
	breaks map[uint64][sha256.Size]byte  // by record: the hash that the accepted break at it is for
	holes  map[uint64]dbschema.ChainHole // by their first record
	gaps   map[uint64]dbschema.ChainHole // the accepted gaps, by their first record
	schema uint64                        // the table schema of the store if it is older than dbschema.TableVersion, else 0
	head   *auditHead                    // the head of the login history in the table heads, nil if it has none that can be read

	recs    []loginRecord // the walked records, in the order of their events
	group   int           // recs[group:] are the records of the commits whose mark has not been read: the next mark gives them its time
	blocked bool          // the last commit has no mark after it or is not older than upper: the walk goes no further
	// stop is what ended the walk at evidence, and stopLogin is whether a login record was at or after it.
	stop      string
	stopLogin bool
	left      []leftover // the login records before the chain start that come before the first walked record
	// leftEnded is whether the first walked record has shown that the records before the chain start (if there are any) end where
	// a deletion leaves them: a walk that stops at that record no longer keeps them.
	leftEnded bool
	deleted   *dbschema.Deleted
	newest    time.Time
	haveMark  bool
	// trace is whether the commit of the sequence number traceSeq has a deletion or an acceptance of a break: its mark is
	// the time of that trace, which is not that of a commit of the writer.
	trace    bool
	traceSeq uint64
}

// leftover is a login record before the chain start: one that an earlier deletion left, if the chain start says so.
type leftover struct {
	n, event uint64
	sum      [sha256.Size]byte
}

func (p *loginPass) readChains(tx *logdb.Tx) error {
	p.schema = olderSchema(tx)
	rows := readChainRows(tx, dbschema.LogLogin)
	p.start, p.breaks, p.holes, p.gaps, p.stop = rows.start, rows.breaks, rows.holes, rows.gaps, rows.bad
	p.head = readHead(tx, dbschema.LogLogin)
	return nil
}

// chainRows is what the table chains has of one log: its chain start, the hash that each accepted break is for, by the number
// of its record, and its holes and its accepted gaps, by their first records.
type chainRows struct {
	start  *dbschema.ChainStart
	breaks map[uint64][sha256.Size]byte
	holes  map[uint64]dbschema.ChainHole
	gaps   map[uint64]dbschema.ChainHole
	bad    string // why a row cannot be read, "" if every row can
}

// readChainRows reads the rows of the table chains of the log named log. A row that cannot be read stops the read.
func readChainRows(tx *logdb.Tx, log string) chainRows {
	var rows chainRows
	if v, ok := tx.Get(dbschema.TableChains, dbschema.ChainStartKey(log)); ok {
		start, valid := dbschema.ParseChainStart(v)
		if !valid {
			rows.bad = "the table chains: the chain start cannot be read"
			return rows
		}
		rows.start = &start
	}
	tx.Scan(dbschema.TableChains, dbschema.ChainBreakPrefix(log), func(k, v []byte) bool {
		name, n, keyOK := dbschema.ParseChainBreakKey(k)
		b, valueOK := dbschema.ParseChainBreak(v)
		if !keyOK || !valueOK || name != log || n == 0 {
			rows.bad = "the table chains: a row of an accepted break cannot be read"
			return false
		}
		if rows.breaks == nil {
			rows.breaks = map[uint64][sha256.Size]byte{}
		}
		rows.breaks[n] = b.Hash
		return true
	})
	if rows.bad != "" {
		return rows
	}
	tx.Scan(dbschema.TableChains, dbschema.ChainHolePrefix(log), func(k, v []byte) bool {
		name, first, keyOK := dbschema.ParseChainHoleKey(k)
		h, valueOK := dbschema.ParseChainHole(first, v)
		if !keyOK || !valueOK || name != log {
			rows.bad = "the table chains: a row of a hole cannot be read"
			return false
		}
		if rows.holes == nil {
			rows.holes = map[uint64]dbschema.ChainHole{}
		}
		rows.holes[first] = h
		return true
	})
	if rows.bad != "" {
		return rows
	}
	tx.Scan(dbschema.TableChains, dbschema.ChainGapPrefix(log), func(k, v []byte) bool {
		name, first, keyOK := dbschema.ParseChainGapKey(k)
		g, valueOK := dbschema.ParseChainHole(first, v)
		if !keyOK || !valueOK || name != log {
			rows.bad = "the table chains: a row of an accepted gap cannot be read"
			return false
		}
		if rows.gaps == nil {
			rows.gaps = map[uint64]dbschema.ChainHole{}
		}
		rows.gaps[first] = g
		return true
	})
	return rows
}

// olderSchema returns the table schema of the store if it is older than dbschema.TableVersion, else 0. A row that is invalid
// or newer is refused by Maintain, and a store with no commit has none.
func olderSchema(tx *logdb.Tx) uint64 {
	if v, ok := tx.Get(dbschema.TableMeta, []byte(dbschema.MetaSchema)); ok {
		if version, valid := schemaVersion(v); valid && version < dbschema.TableVersion {
			return version
		}
	}
	return 0
}

func (p *loginPass) event(e logdb.Event) bool {
	if dbschema.IsDaemonEvent(e.Data) {
		switch t, ok := dbschema.ParseMark(e.Data); {
		case ok:
			if (!p.haveMark || t.After(p.newest)) && (!p.trace || e.Seq != p.traceSeq) {
				p.newest, p.haveMark = t, true
			}
			if p.group < len(p.recs) {
				p.settle(t)
			}
		case !dbschema.ValidEvent(e.Data):
			p.fail(fmt.Sprintf("event %d: it is an event of the daemon that cannot be read", e.Number))
		default:
			p.trace, p.traceSeq = true, e.Seq
			if d, valid := dbschema.ParseDeleted(e.Data); valid && d.Log == dbschema.LogLogin && p.start != nil && d.First == p.start.First &&
				d.Prev == p.start.Prev && p.deleted == nil {
				p.deleted = &d
			}
		}
		return true
	}
	if p.blocked {
		return true // the age has ended the walk: only the marks matter now
	}
	switch log, n, prev, ok := dbschema.ReadRecordID(e.Data); {
	case !ok:
		p.fail(fmt.Sprintf("event %d: it is not an audit record", e.Number))
	case log == dbschema.LogLogin:
		p.login(e, n, prev)
	}
	return true
}

// fail ends the walk at what, unless the walk has ended.
func (p *loginPass) fail(what string) {
	if p.stop == "" && !p.blocked {
		p.stop = what
	}
}

// settle gives the records that wait for a mark the time at of the mark that has been read, which is zero if none follows them.
func (p *loginPass) settle(at time.Time) {
	for i := p.group; i < len(p.recs); i++ {
		p.recs[i].at = at
	}
	if at.IsZero() || !at.Before(p.upper) {
		p.blocked = true
	}
	p.group = len(p.recs)
}

// end ends the records that no mark has followed, which stop the walk, and the records before the chain start if no walked
// record has.
func (p *loginPass) end() {
	if p.group < len(p.recs) {
		p.settle(time.Time{})
	}
	if len(p.recs) == 0 && p.stop == "" && p.start != nil {
		if why := p.leftEnd(0, ""); why != "" {
			p.stop, p.stopLogin = why, true
		}
	}
}

func (p *loginPass) login(e logdb.Event, n uint64, prev string) {
	switch {
	case p.stop != "":
		p.stopLogin = true
		return
	case p.blocked:
		return
	}
	sum := sha256.Sum256(e.Data)
	if len(p.recs) == 0 && p.start != nil {
		if n < p.start.First {
			if why := p.leftFollow(n, prev, sum); why != "" {
				p.stop, p.stopLogin = fmt.Sprintf("record %d: %s", n, why), true
				return
			}
			p.left = append(p.left, leftover{n: n, event: e.Number, sum: sum})
			return
		}
		if why := p.leftEnd(n, prev); why != "" {
			p.stop, p.stopLogin = why, true
			return
		}
		p.leftEnded = true
	}
	why := p.follow(n, prev)
	// A record that follows a hole or an accepted gap is taken through it: the cut of a deletion does not land on it, since
	// its prev is not the hash of the record that would come before it.
	honored := why != "" && (p.accepted(n, sum) || p.passed(n, prev))
	if why != "" && !honored {
		p.stop, p.stopLogin = fmt.Sprintf("record %d: %s", n, why), true
		return
	}
	p.recs = append(p.recs, loginRecord{n: n, event: e.Number, sum: sum, honored: honored})
}

// leftFollow returns why the record n with prev, whose stored bytes have the hash sum, does not follow the records before
// the chain start that were met, "" if it does: a break that is accepted for it lets it go, as a hole or an accepted gap
// before it does, as VerifyAudit has it. The first
// of them is checked as VerifyAudit checks the first record that it reads: it has no prev if it is record 1, and has one
// if it is not.
func (p *loginPass) leftFollow(n uint64, prev string, sum [sha256.Size]byte) string {
	if len(p.left) == 0 {
		switch {
		case n == 1 && prev != "":
			return "the first record has the hash of one before it"
		case n != 1 && prev == "":
			return "the record has no hash of the one before it, which only the first record has not"
		}
		return ""
	}
	last := p.left[len(p.left)-1]
	switch {
	case n != last.n+1 && p.passedAfter(last.n, n, prev):
	case n != last.n+1:
		return fmt.Sprintf("the number does not follow that of record %d", last.n)
	case prev != hashText(last.sum) && !p.breakFor(n, sum):
		return fmt.Sprintf("prev is not the hash of record %d", last.n)
	}
	return ""
}

// passedAfter reports whether the record n with prev follows a hole or an accepted gap in a walk that has read the record
// numbered last (0 if none).
func (p *loginPass) passedAfter(last, n uint64, prev string) bool {
	return dbschema.ChainPass(p.holes, p.gaps, p.start, last, n, prev) != nil
}

// lastRead returns the number of the last record that the walk has read, as VerifyAudit counts it: the last that it has walked,
// or, if none, the last of those before the chain start; 0 if none.
func (p *loginPass) lastRead() uint64 {
	switch {
	case len(p.recs) > 0:
		return p.recs[len(p.recs)-1].n
	case len(p.left) > 0:
		return p.left[len(p.left)-1].n
	}
	return 0
}

// passed reports whether the record n with prev follows a hole or an accepted gap, after the last record that the walk has read.
func (p *loginPass) passed(n uint64, prev string) bool {
	return p.passedAfter(p.lastRead(), n, prev)
}

// leftEnd returns why the records before the chain start that were met are not what an earlier deletion leaves, which is the end
// of the records before the chain start, "" if they are or there are none: they end with the record before it, which has the hash
// that the chain start has, or they go on through the holes and the accepted gaps that VerifyAudit passes (dbschema.ChainPass, and, at
// the end of the log, dbschema.ChainEndPass with the head) to the first record that is walked, next, with the text prev, or to the
// head, and the step across the chain start is the one that dbschema.ChainCross accepts. next is 0 if no record comes after them.
func (p *loginPass) leftEnd(next uint64, prev string) string {
	if len(p.left) == 0 {
		return ""
	}
	last := p.left[len(p.left)-1]
	k := p.start.First
	if last.n+1 == k {
		if last.sum != p.start.Prev {
			return fmt.Sprintf("record %d: its hash is not the hash that the chain start has of it", last.n)
		}
		return ""
	}
	var rows []dbschema.PassedRow
	switch {
	case next != 0:
		rows = dbschema.ChainPass(p.holes, p.gaps, p.start, last.n, next, prev)
	case p.head != nil:
		rows = dbschema.ChainEndPass(p.holes, p.gaps, p.start, last.n, p.head.n, p.head.hash)
		if rows != nil && rows[len(rows)-1].Last+1 < k {
			rows = nil // the log would still end before the chain start
		}
	}
	ok, bad := dbschema.ChainCross(p.start, last.n, last.sum, rows)
	switch {
	case rows == nil && next != 0:
		return fmt.Sprintf("record %d: the number does not follow that of record %d", next, last.n)
	case rows == nil:
		return fmt.Sprintf("record %d: the chain starts at record %d, so the records before it end with record %d", last.n, k, k-1)
	case ok:
		return ""
	case next != 0 && bad == &rows[len(rows)-1]:
		// The last row ends with the record before the chain start, which is the first record that is walked and has the hash that
		// the row has as its prev, not the chain start's.
		return fmt.Sprintf("record %d: the number does not follow that of record %d", next, last.n)
	case next != 0:
		return fmt.Sprintf("record %d: %s does not have the hash that the chain start has of record %d", next, rowWords(*bad), k-1)
	}
	return fmt.Sprintf("record %d: %s does not have the hash that the chain start has of record %d", last.n, rowWords(*bad), k-1)
}

// follow returns why the record n with prev does not follow the walked records, "" if it does.
func (p *loginPass) follow(n uint64, prev string) string {
	var last chainLast
	if len(p.recs) > 0 {
		r := p.recs[len(p.recs)-1]
		last = chainLast{n: r.n, sum: r.sum, ok: true}
	}
	return followText(p.start, last, n, prev)
}

// chainLast is the last record that a walk of the records of a log has accepted: its number and the SHA-256 of its stored
// bytes. The zero value is no record.
type chainLast struct {
	n   uint64
	sum [sha256.Size]byte
	ok  bool
}

// followText returns why the record n with prev does not follow the walk that is at last, "" if it does: the first record is
// the chain start (or 1), and each of the others follows its predecessor in number and in hash.
func followText(start *dbschema.ChainStart, last chainLast, n uint64, prev string) string {
	if !last.ok {
		switch {
		case start == nil && n != 1:
			return "the first record of a log is number 1"
		case start == nil && prev != "":
			return "the first record has the hash of one before it"
		case start != nil && n > start.First:
			return fmt.Sprintf("the chain starts at record %d, which is not there", start.First)
		case start != nil && prev != hashText(start.Prev):
			return fmt.Sprintf("prev is not the hash that the chain start has of record %d", start.First-1)
		}
		return ""
	}
	switch {
	case n != last.n+1:
		return fmt.Sprintf("the number does not follow that of record %d", last.n)
	case prev != hashText(last.sum):
		return fmt.Sprintf("prev is not the hash of record %d", last.n)
	}
	return ""
}

// accepted reports whether a break is accepted for the record n whose stored bytes have the hash sum, and honored in the walk by
// the rule of dbschema.BreakHonored, as VerifyAudit has it, with the last record that the walk has read (lastRead).
func (p *loginPass) accepted(n uint64, sum [sha256.Size]byte) bool {
	return p.breakFor(n, sum) && dbschema.BreakHonored(p.start, p.lastRead(), n)
}

// breakFor reports whether a break is accepted for the record n whose stored bytes have the hash sum.
func (p *loginPass) breakFor(n uint64, sum [sha256.Size]byte) bool {
	h, ok := p.breaks[n]
	return ok && h == sum
}

func hashText(sum [sha256.Size]byte) string {
	return "sha256:" + hex.EncodeToString(sum[:])
}

// deletion is what CompactLogin does after the pass.
type deletion struct {
	cutoff time.Time
	cut    int    // how many of the walked records are dropped
	first  uint64 // the first record that remains: the new chain start, or the one that is there if cut is 0
	// limit is the number of the last event that may be dropped, and 0 if none may: an event after it is no record that
	// the walk has passed, whatever its number says.
	limit               uint64
	dropFirst, dropLast uint64
	stopped             string
	// leftBefore, leftBy and leftLast are those of Deleted.
	leftBefore uint64
	leftBy     time.Time
	leftLast   uint64
}

func (p *loginPass) plan(now time.Time) deletion {
	ref := now
	if p.haveMark && p.newest.Before(ref) {
		ref = p.newest
	}
	cutoff := ref.AddDate(-1, 0, 0)
	d := deletion{cutoff: cutoff}
	if p.start != nil {
		d.first = p.start.First
	}
	// The records before the chain start go if they are exactly what the deletion left: the walk has not stopped before its first
	// record (a record before it that does not follow, an event that is no record, a row that cannot be read), and they end where
	// the chain start says, which the first walked record has shown. The walk that stops at that record, K, which no break
	// accepts or which is not the chain start, leaves them to go: the record before K is the pair of that stop, and its hash
	// stays as the chain start has it (and in the event of the deletion, if the store has it). The store need not have the event.
	left := len(p.left) > 0 && (p.stop == "" || len(p.recs) > 0 || p.leftEnded)
	if left {
		d.limit, d.dropFirst, d.dropLast = p.left[len(p.left)-1].event, p.left[0].n, p.left[len(p.left)-1].n
		if p.deleted != nil {
			d.cutoff = p.deleted.Cutoff
		}
	}
	old := 0
	for old < len(p.recs) && !p.recs[old].at.IsZero() && p.recs[old].at.Before(cutoff) {
		old++
	}
	// The record before one that does not follow its predecessor stays, with it.
	eligible := len(p.recs)
	if p.stop != "" && eligible > 0 {
		eligible--
	}
	cut := min(old, eligible)
	// A record that the walk took through a break, a hole or an accepted gap cannot be the first that remains, as VerifyAudit
	// does not honor a break at the chain start while the records before it are still there, which is how the deletion leaves
	// them until it is compacted: the record before it stays, as at evidence.
	for cut > 0 && cut < len(p.recs) && p.recs[cut].honored {
		cut--
	}
	if cut > 0 {
		d.cut = cut
		d.cutoff = cutoff
		d.first = p.recs[cut-1].n + 1
		if cut < len(p.recs) {
			d.first = p.recs[cut].n
		}
		d.limit = p.recs[cut-1].event
		d.dropLast = p.recs[cut-1].n
		if !left {
			d.dropFirst = p.recs[0].n
		}
	}
	if left && p.deleted == nil {
		d.leftBefore, d.leftBy, d.leftLast = p.start.First, p.start.At, p.left[len(p.left)-1].n
	}
	if p.stop != "" && (p.stopLogin || (len(p.left) > 0 && len(p.recs) == 0)) && old == len(p.recs) {
		d.stopped = p.stop
	}
	return d
}
