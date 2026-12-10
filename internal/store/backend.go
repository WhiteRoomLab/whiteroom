package store

import (
	"context"
	"fmt"

	"github.com/WhiteRoomLab/whiteroom/internal/audit"
	"github.com/WhiteRoomLab/whiteroom/internal/content"
)

// backend keeps the documents, their versions, the objects and the revisions of a store. The shared code makes every
// check, and the errors of the checks; a backend only reads and writes. The store has one backend, the log backend
// (logbackend.go), and the tests compare it with a model (model_test.go).
type backend interface {
	// view and update run f in a transaction as View and Update do; update commits it if f returns nil.
	view(ctx context.Context, f func(backendTx) error) error
	update(ctx context.Context, f func(backendTx) error) error
	verify(ctx context.Context) error // checks what the backend keeps, as Check needs; it writes nothing
	close() error
}

// indexTable is a table that the store keeps beside those of the documents (index.go): the summaries of the current
// documents and the references between them, which are derived from the documents, and the operations, the accounts, the
// sessions and the marks of the lost objects and originals, which are records.
type indexTable int

const (
	indexSummaries indexTable = iota
	indexReferences
	indexOperations
	indexAccounts
	indexSessions
	indexLost
	numIndexTables
)

// backendTx is a transaction of a backend. Its methods return false for what is missing, and do not check data against
// its hash.
type backendTx interface {
	current(kind content.RefKind, id string) (Version, bool, error)
	addObject(hash string, data []byte) error // unless the store has it
	// addVersion and addRevision return the seq of what they add: one more than that of the last one, from 1.
	addVersion(kind content.RefKind, id, hash, savedAt, by string) (int64, error) // hash "" = deletion
	setCurrent(kind content.RefKind, id string, seq int64) error
	deleteCurrent(kind content.RefKind, id string) error
	document(kind content.RefKind, id string) (Document, bool, error)
	// documents returns the current versions of kind in the order of their IDs. With an error, it also returns those
	// that it has read before it, whose data Documents checks before it returns the error.
	documents(kind content.RefKind) ([]Document, error)
	history(kind content.RefKind, id string) ([]Version, error) // in the order of saving
	object(hash string) ([]byte, bool, error)
	revisionExists(id string) (bool, error)
	addRevision(id, entry, hash, savedAt, by string) (int64, error)
	revision(id string) (Revision, bool, error) // with Data
	revisions(entry string) ([]Revision, error) // in the order of saving, without Data

	// The whole tables history, documents (a deletion decodes), revisions (without Data) and entryRevisions, in the order of
	// their keys, for Check: fn gets each row decoded, until it returns false. A row whose value does not decode is given
	// with an error and what its key says (Kind and ID, and Seq in history; the ID of a revision); a key that does not
	// decode, with a zero value and an error that names the table and the key.
	allVersions(fn func(v Version, err error) bool) error
	allCurrent(fn func(v Version, err error) bool) error
	allRevisions(fn func(r Revision, err error) bool) error
	allEntryRevisions(fn func(entry string, seq int64, id string, err error) bool) error

	// The audit events, which are the records of the audit log (audit.go). addEvent adds one in the Update. events calls
	// fn with the number and the data of each audit event of the commits that the transaction sees, in order, until fn
	// returns false. auditHead returns the head of the chain of log, which a record sets with setAuditHead, and false if
	// the log has none; setAuditHead also sets the line of the head for the export, which headLine returns (false if
	// none). auditReady returns false only for a store of a table schema before 6, which has no audit log, and
	// exportReady false only for one before 7, which has no line of a head for the export.
	addEvent(data []byte) error
	events(ctx context.Context, fn func(number uint64, data []byte) bool) error
	auditHead(log audit.Log) (audit.Head, bool, error)
	setAuditHead(h audit.Head) error
	headLine(log audit.Log) (line string, ok bool, err error)
	auditReady() (bool, error)
	exportReady() (bool, error)
	// currentSchema returns false for a store of a table schema before the current one (logSchemaVersion), which a writer upgrades.
	currentSchema() (bool, error)
	// chainRow returns the value of key in the table chains, and chainRows calls fn with the rows whose keys start with
	// prefix, in order, until fn returns false (dbschema.TableChains): the chain starts, the accepted breaks, the holes and
	// the accepted gaps of the audit logs, which only the maintenance of the daemon writes, and which a store of a table
	// schema before 8 has none of (before 9, no holes, and before 10, no gaps). The backend writes none of them.
	chainRow(key []byte) ([]byte, bool, error)
	chainRows(prefix []byte, fn func(key, value []byte) bool) error
	changed() bool // whether the transaction has written anything but audit events and heads

	// The rows of the index tables, by key. indexScan calls fn with the keys that start with prefix, and their values,
	// in ascending order of the keys, until fn returns false; it scans the table as it is when it begins, also if fn
	// writes. A value that indexGet or indexScan returns must not be changed.
	indexGet(table indexTable, key []byte) ([]byte, bool, error)
	indexPut(table indexTable, key, value []byte) error
	indexDelete(table indexTable, key []byte) error
	indexScan(table indexTable, prefix []byte, fn func(key, value []byte) bool) error
	indexReady() (bool, error)  // false only for a store of the table schema 1, which has no index
	lastNumber() (int64, error) // the largest number that an entry has had; 0 if none
	setLastNumber(n int64) error

	// The reads ahead, which change no result and no error, and which a backend may leave empty: what they could not read,
	// the read that needs it reads and reports. preloadEntries reads what revision and revisions will be asked of the
	// entries, preloadIndex what indexGet will be asked of the rows, preloadObjects what object will be asked of the
	// hashes, and readAhead what current, document, revision and the summaries of indexGet will be asked of the documents
	// sums, docs and the revisions revs; forget drops what they keep.
	preloadEntries(entries []entryRevisions) error
	preloadIndex(rows []indexRow) error
	preloadObjects(hashes []string) error
	readAhead(sums, docs []DocumentID, revs []string) error
	forget()
}

// entryRevisions names the revisions that entryRow reads of an entry besides its last one: those that it names.
type entryRevisions struct {
	entry string
	named []string
}

// indexRow is a row that the index must have.
type indexRow struct {
	table      indexTable
	key, value []byte
}

// chunkSize is how many documents or rows a read ahead covers at a time.
const chunkSize = 256

// versionErr is the error of a backend for the saved_at of the version seq, which does not parse.
func versionErr(seq int64, err error) error {
	return fmt.Errorf("version %d: %w", seq, err)
}

// revisionErr is the error of a backend for the saved_at of the revision id, which does not parse.
func revisionErr(id string, err error) error {
	return fmt.Errorf("revision %s: %w", id, err)
}
