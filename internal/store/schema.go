package store

import (
	"context"
	"encoding/binary"
	"fmt"
	"strconv"
	"time"

	"github.com/WhiteRoomLab/whiteroom/internal/audit"
	"github.com/WhiteRoomLab/whiteroom/internal/dbclient"
	"github.com/WhiteRoomLab/whiteroom/internal/dbschema"
)

// The daemon backend keeps a store in the engine of internal/logdb (3.5), which the DB daemon opens in logdb/ of its
// data directory, beside files/, and which the backend reaches through the client of internal/dbclient. The tables of
// its table schema, dbschema.TableVersion:
//
//	meta (1)            "schema", "versions", "revisions", "numbers" -> uvarint: the schema; the last seq of a
//	                    version, of a revision; the largest number that an entry has had (none: 0)
//	                    "loginLog", "activityLog" -> the head of the chain of that log (audit.go): the number of its last
//	                    record in a uvarint, then the SHA-256 of the record as the store keeps it (32 bytes); none while
//	                    the log has no record
//	documents (2)       kind 0x00 id -> the current version, as in history
//	history (3)         kind 0x00 id 0x00 seq (8 bytes, big-endian) -> version
//	revisions (4)       revision ID -> revision
//	entryRevisions (5)  entry ID 0x00 seq (8 bytes, big-endian) -> revision ID
//	summaries (6)       kind 0x00 id -> the JSON of the summary of the current document (index.go)
//	references (7)      target ID 0x00 kind 0x00 id 0x00 role -> nothing: the document of kind with id refers to
//	                    the target, as role says
//	operations (8)      operation ID -> the data that the caller of PutOperation keeps
//	accounts (9)        user ID -> the row of a login account, which internal/account writes and the store does not read
//	sessions (10)       session key -> the row of a session, which internal/account writes and the store does not read
//	heads (11)          the name of an audit log, "login" or "activity" -> the line of the head of its chain
//	                    (audit.Head.String), which the daemon writes out without reading it; none while the log has no
//	                    record
//	chains (12)         the name of the log -> its chain start, the first record that remains after a deletion of the
//	                    oldest ones and the hash of the one before it (dbschema.ChainStart); the name, 0x00 and the number
//	                    of a record (8 bytes, big-endian) -> the break at that record that is accepted (dbschema.ChainBreak),
//	                    for as long as the record has its hash; the name, 0x01 and the number of the first record of a hole
//	                    (8 bytes, big-endian) -> the hole that a repair made in the log: the number of its last record, and the
//	                    hash of that record (dbschema.ChainHole); the name, 0x02 and the number of the first record of a gap
//	                    (8 bytes, big-endian) -> the gap that whiteroom-db accept-break accepted, with the value of a hole.
//	                    Only the maintenance of the daemon writes them, and a store of a schema before 8 has none (of a
//	                    schema before 9, no hole, and of a schema before 10, no gap)
//	lost (13)           0x00 (an object) or 0x01 (an original), then a SHA-256 (32 bytes) -> the time of saving of the
//	                    transaction that marked it lost, as whiteroom accept-loss accepts it (accepted.go); a store of a
//	                    schema before 11 has none
//
// A version is its seq in a uvarint, then the SHA-256 of its JSON (no bytes for a deletion), saved_at and the ID of the
// user, each after its length in a uvarint. A revision is its seq in a uvarint, then the entry ID after its length, the
// SHA-256 of its JSON (32 bytes), and saved_at and the ID of the user after their lengths.
//
// The schema 1, which the tables 1 to 5 make, has no index: Open builds it, and sets the schema dbschema.TableVersion
// (upgradeSchema). The schema 2 has the index without the role scheduled in references and without the scheduled items
// in the entries of summaries, which the schema 3 adds; no program of the schema 2 could save an entry with them, so
// its index is that of the schema 3. The schema 4 adds the table accounts and the schema 5 the table sessions, which a
// store of an older schema has no rows of. The schema 6 adds the audit log: the heads in meta, and the audit events
// that hold its records. The schema 7 adds the table heads, and lets the daemon add its marks to the events, which the
// reads of the audit log skip (audit.go). The schema 8 adds the table chains, and the events of the daemon for the
// deletion of records and the acceptance of a break (dbschema.EventDeleted, dbschema.EventAccepted), which the reads
// skip too. The schema 9 adds the holes of the table chains and the event of the daemon for a hole
// (dbschema.EventHole), which the reads skip as well. The schema 10 adds the accepted gaps of the table chains and the
// event of the daemon for one (dbschema.EventGap), which the reads skip too; no data moves. The schema 11 adds the
// table lost; no data moves. Open sets the schema 11 in a store of the schema 1 to 10 together with the record
// store.upgrade (the first of the activity log, with its head, for one of the schema 1 to 5) and the rows of heads of
// the logs that have a head; one of the schema 2 to 10 gets nothing else and has no document read, and the index of one
// of the schema 1 is built as before.

// indexSchema is the first schema that has the index tables, auditSchema the first that has the audit log, and
// exportSchema the first that has the table heads.
const (
	indexSchema  = 2
	auditSchema  = 6
	exportSchema = 7
)

// The numbers are stored and never renumbered.
const (
	tableMeta                  = dbschema.TableMeta
	tableDocuments      uint32 = 2
	tableHistory               = dbschema.TableHistory
	tableRevisions             = dbschema.TableRevisions
	tableEntryRevisions        = dbschema.TableEntryRevisions
	tableSummaries      uint32 = 6
	tableReferences     uint32 = 7
	tableOperations     uint32 = 8
	tableAccounts       uint32 = 9
	tableSessions       uint32 = 10
)

const (
	tableHeads  = dbschema.TableHeads
	tableChains = dbschema.TableChains
)

// tableLost is not known to the daemon: it keeps no rows of it that it reads.
const tableLost uint32 = 13

var tableNames = map[uint32]string{
	tableMeta: "meta", tableDocuments: "documents", tableHistory: "history", tableRevisions: "revisions",
	tableEntryRevisions: "entryRevisions", tableSummaries: "summaries", tableReferences: "references",
	tableOperations: "operations", tableAccounts: "accounts", tableSessions: "sessions", tableHeads: "heads",
	tableChains: "chains", tableLost: "lost",
}

// rowTableIDs are the tables of the engine that keep the row tables.
var rowTableIDs = [numRowTables]uint32{
	rowSummaries: tableSummaries, rowReferences: tableReferences, rowOperations: tableOperations,
	rowAccounts: tableAccounts, rowSessions: tableSessions, rowLost: tableLost,
}

// The keys of meta.
const (
	metaSchema    = dbschema.MetaSchema
	metaVersions  = "versions"
	metaRevisions = "revisions"
	metaNumbers   = "numbers"

	metaLoginLog    = "loginLog"
	metaActivityLog = "activityLog"
)

var schemaKey = []byte(metaSchema)

// createSchema puts the schema in meta, with the first record of the activity log, store.create, at the time of now, in
// one commit of the store that c is connected to, which must have no commit. name is that of the daemon in errors.
func createSchema(ctx context.Context, c *dbclient.Client, name string, now func() time.Time) error {
	return c.Update(ctx, func(tx *dbclient.Tx) error {
		_, ok, err := tx.Get(tableMeta, schemaKey)
		if err != nil {
			return err
		}
		if ok || tx.Seq() != 0 {
			return fmt.Errorf("%s: the store is not new; a new store needs a data directory that whiteroom-db init has just made",
				name)
		}
		if err := tx.Put(tableMeta, schemaKey, binary.AppendUvarint(nil, dbschema.TableVersion)); err != nil {
			return err
		}
		return recordIn(tx, now, audit.Record{Log: audit.ActivityLog, Actor: audit.System, Action: audit.StoreCreate})
	})
}

// recordIn adds r to the audit log in tx, a transaction of the client, as Tx.Record does in an Update that begins at
// the time of now.
func recordIn(tx *dbclient.Tx, now func() time.Time, r audit.Record) error {
	savedAt, err := savedAtOf(now())
	if err != nil {
		return err
	}
	t := &Tx{b: &daemonTx{tx: tx}, savedAt: savedAt}
	return t.run(func(t *Tx) error { return t.Record(r) })
}

// checkSchema checks that the store of c has a schema that this program knows, and refuses one without the schema, or
// of a newer one. name is that of the daemon in errors.
func checkSchema(ctx context.Context, c *dbclient.Client, name string) error {
	return c.View(ctx, func(tx *dbclient.Tx) error {
		v, ok, err := tx.Get(tableMeta, schemaKey)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("%s: %w", name, ErrNoStore)
		}
		switch version, ok := decodeUint(v); {
		case !ok || version == 0:
			return fmt.Errorf("%s: %w", name, invalidValue(tableMeta, schemaKey))
		case version > dbschema.TableVersion:
			return fmt.Errorf("%s: the store schema is of version %d, newer than this program knows (%d)", name,
				version, dbschema.TableVersion)
		}
		return nil
	})
}

// upgradeSchema brings the store of c, which its writer has just opened, to the schema dbschema.TableVersion in one
// Update, so that a failure leaves the store as it was. A store of the schema 1 gets its index, the schema 11 and the
// record store.upgrade. One of the schema 2 to 10 has the index of the schema 11 already: it gets only the schema 11,
// the record and the rows of heads, and no document, revision or object is read, so a damaged one does not stop Open,
// and only the reads that use it fail. name is that of the daemon in errors, and the record has the time of now.
func upgradeSchema(ctx context.Context, c *dbclient.Client, name string, now func() time.Time) error {
	var version uint64
	upgrade := false
	if err := c.View(ctx, func(tx *dbclient.Tx) error {
		v, _, err := tx.Get(tableMeta, schemaKey)
		if err != nil {
			return err
		}
		var ok bool
		version, ok = decodeUint(v)
		upgrade = ok && version < dbschema.TableVersion
		return nil
	}); err != nil || !upgrade {
		return err
	}
	if err := c.Update(ctx, func(tx *dbclient.Tx) error {
		// The schema first, so that the index methods find the schema that they need.
		if err := tx.Put(tableMeta, schemaKey, binary.AppendUvarint(nil, dbschema.TableVersion)); err != nil {
			return err
		}
		// The index of the schema 2 to 10 is that of the schema 11, and making it again would read every document.
		if version < indexSchema {
			if err := (&Tx{b: &daemonTx{tx: tx}}).run(func(t *Tx) error { return t.RebuildIndex() }); err != nil {
				return err
			}
		}
		upgrade := audit.Record{Log: audit.ActivityLog, Actor: audit.System, Action: audit.StoreUpgrade,
			Detail: map[string]string{"from": strconv.FormatUint(version, 10), "to": strconv.Itoa(dbschema.TableVersion)}}
		if err := recordIn(tx, now, upgrade); err != nil {
			return err
		}
		// The heads of a store of the schema 6 have no rows yet; the record has put that of its log.
		t := &daemonTx{tx: tx}
		for _, log := range auditLogs {
			h, ok, err := t.auditHead(log)
			if err != nil {
				return err
			}
			if ok {
				if err := t.putHeadLine(h); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		return fmt.Errorf("%s: cannot upgrade the table schema to %d: %w", name, dbschema.TableVersion, err)
	}
	return nil
}
