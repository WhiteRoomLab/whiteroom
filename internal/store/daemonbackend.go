package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"

	"github.com/WhiteRoomLab/whiteroom/internal/audit"
	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/dbclient"
	"github.com/WhiteRoomLab/whiteroom/internal/dbschema"
)

// daemonBackend is the backend of the daemon's engine, which the client of internal/dbclient reaches.
type daemonBackend struct {
	c *dbclient.Client
}

func (b *daemonBackend) view(ctx context.Context, f func(backendTx) error) error {
	return b.c.View(ctx, func(tx *dbclient.Tx) error { return f(&daemonTx{tx: tx}) })
}

func (b *daemonBackend) update(ctx context.Context, f func(backendTx) error) error {
	return b.c.Update(ctx, func(tx *dbclient.Tx) error { return f(&daemonTx{tx: tx}) })
}

func (b *daemonBackend) close() error {
	return b.c.Close()
}

func (b *daemonBackend) verify(ctx context.Context) error {
	return b.c.Verify(ctx)
}

type daemonTx struct {
	tx    *dbclient.Tx
	wrote bool // a write other than those of the audit log has been made
}

func (t *daemonTx) current(kind content.RefKind, id string) (Version, bool, error) {
	key := docKey(kind, id)
	v, ok, err := t.tx.Get(tableDocuments, key)
	if err != nil || !ok {
		return Version{}, false, err
	}
	ver, err := decodeCurrent(key, v, kind, id)
	if err != nil {
		return Version{}, false, err
	}
	return ver, true, nil
}

func (t *daemonTx) addObject(hash string, data []byte) error {
	want, err := digest(hash)
	if err != nil {
		return err
	}
	t.wrote = true
	if got := sha256.Sum256(data); got != want {
		return fmt.Errorf("object %s: the data has the hash %s", hash, hashText(got[:]))
	}
	return t.tx.PutObject(want, data)
}

func (t *daemonTx) addVersion(kind content.RefKind, id, hash, savedAt, by string) (int64, error) {
	var sum []byte // none for a deletion
	if hash != "" {
		d, err := digest(hash)
		if err != nil {
			return 0, err
		}
		sum = d[:]
	}
	t.wrote = true
	seq, err := t.next(metaVersions)
	if err != nil {
		return 0, err
	}
	if err := t.tx.Put(tableHistory, historyKey(kind, id, seq), appendVersion(seq, sum, savedAt, by)); err != nil {
		return 0, err
	}
	return seq, nil
}

func (t *daemonTx) setCurrent(kind content.RefKind, id string, seq int64) error {
	t.wrote = true
	key := historyKey(kind, id, seq)
	v, ok, err := t.tx.Get(tableHistory, key)
	switch {
	case err != nil:
		return err
	case !ok:
		return fmt.Errorf("%s %q: missing", tableNames[tableHistory], key)
	}
	return t.tx.Put(tableDocuments, docKey(kind, id), v)
}

func (t *daemonTx) deleteCurrent(kind content.RefKind, id string) error {
	t.wrote = true
	return t.tx.Delete(tableDocuments, docKey(kind, id))
}

func (t *daemonTx) document(kind content.RefKind, id string) (Document, bool, error) {
	v, ok, err := t.current(kind, id)
	if err != nil || !ok {
		return Document{}, false, err
	}
	data, err := t.data(tableDocuments, docKey(kind, id), v.Hash)
	if err != nil {
		return Document{}, false, err
	}
	return Document{Version: v, Data: data}, true, nil
}

func (t *daemonTx) documents(kind content.RefKind) ([]Document, error) {
	prefix := docKey(kind, "")
	type current struct {
		key []byte
		v   Version
	}
	var rows []current
	var err error
	if serr := t.tx.Scan(tableDocuments, prefix, func(key, value []byte) bool {
		var v Version
		if v, err = decodeCurrent(key, value, kind, string(key[len(prefix):])); err != nil {
			return false
		}
		rows = append(rows, current{key, v})
		return true
	}); err == nil {
		err = serr
	}
	// The data of the rows that the scan gave, the objects of a chunk with one window. The error is the first problem in
	// the order of the IDs, as when each row was read with its data: the error of the scan comes after the rows.
	var docs []Document
	for len(rows) > 0 {
		chunk := rows[:min(chunkSize, len(rows))]
		rows = rows[len(chunk):]
		hashes := make([][sha256.Size]byte, 0, len(chunk))
		for _, r := range chunk {
			if d, derr := digest(r.v.Hash); derr == nil {
				hashes = append(hashes, d)
			}
		}
		// A hint: an object that it could not read is read, and its failure reported, by data.
		_ = t.tx.PrefetchObjects(hashes)
		for _, r := range chunk {
			data, derr := t.data(tableDocuments, r.key, r.v.Hash)
			if derr != nil {
				t.tx.DropPrefetched()
				return docs, derr
			}
			docs = append(docs, Document{Version: r.v, Data: data})
		}
	}
	return docs, err
}

// getMany reads the rows of keys in table into the transaction, chunkSize keys at a time, so that a call holds the
// requests of one window at most.
func (t *daemonTx) getMany(table uint32, keys [][]byte) error {
	for len(keys) > 0 {
		n := min(chunkSize, len(keys))
		if err := t.tx.GetMany(table, keys[:n]); err != nil {
			return err
		}
		keys = keys[n:]
	}
	return nil
}

// prefetchObjects reads the objects with the hashes into the transaction, chunkSize at a time, as getMany does.
func (t *daemonTx) prefetchObjects(hashes [][sha256.Size]byte) error {
	for len(hashes) > 0 {
		n := min(chunkSize, len(hashes))
		if err := t.tx.PrefetchObjects(hashes[:n]); err != nil {
			return err
		}
		hashes = hashes[n:]
	}
	return nil
}

func (t *daemonTx) preloadEntries(entries []entryRevisions) error {
	var keys, prefixes [][]byte
	for _, e := range entries {
		for _, id := range e.named {
			keys = append(keys, []byte(id))
		}
		prefixes = append(prefixes, append([]byte(e.entry), 0))
	}
	if err := t.getMany(tableRevisions, keys); err != nil {
		return err
	}
	if err := t.tx.PrefetchScans(tableEntryRevisions, prefixes); err != nil {
		return err
	}
	// The rows of the revisions that the pages name, and then the data of those that entryRow reads: what cannot be read
	// here is left to the read that needs it.
	last := make([]string, len(entries))
	keys = keys[:0]
	for i, p := range prefixes {
		_ = t.tx.Scan(tableEntryRevisions, p, func(_, id []byte) bool {
			keys = append(keys, id)
			last[i] = string(id)
			return true
		})
	}
	if err := t.getMany(tableRevisions, keys); err != nil {
		return err
	}
	var hashes [][sha256.Size]byte
	for i, e := range entries {
		for _, id := range append(e.named[:len(e.named):len(e.named)], last[i]) {
			if id == "" {
				continue
			}
			if r, ok, err := t.revisionInfo(id); err == nil && ok {
				if d, err := digest(r.Hash); err == nil {
					hashes = append(hashes, d)
				}
			}
		}
	}
	return t.prefetchObjects(hashes)
}

func (t *daemonTx) preloadIndex(rows []indexRow) error {
	var keys [numRowTables][][]byte
	for _, r := range rows {
		keys[r.table] = append(keys[r.table], r.key)
	}
	for table, k := range keys {
		if err := t.getMany(rowTableIDs[table], k); err != nil {
			return err
		}
	}
	return nil
}

func (t *daemonTx) preloadObjects(hashes []string) error {
	sums := make([][sha256.Size]byte, 0, len(hashes))
	for _, h := range hashes {
		if d, err := digest(h); err == nil {
			sums = append(sums, d)
		}
	}
	return t.prefetchObjects(sums)
}

func (t *daemonTx) forget() {
	t.tx.DropPrefetched()
}

func (t *daemonTx) readAhead(sums, docs []DocumentID, revs []string) error {
	t.tx.DropPrefetched()
	keysOf := func(ids []DocumentID) [][]byte {
		keys := make([][]byte, len(ids))
		for i, id := range ids {
			keys[i] = docKey(id.Kind, id.ID)
		}
		return keys
	}
	if len(sums) > 0 {
		// Summary reads the schema before the row.
		if err := t.getMany(tableMeta, [][]byte{schemaKey}); err != nil {
			return err
		}
	}
	if err := t.getMany(tableSummaries, keysOf(sums)); err != nil {
		return err
	}
	docKeys := keysOf(docs)
	if err := t.getMany(tableDocuments, docKeys); err != nil {
		return err
	}
	revKeys := make([][]byte, len(revs))
	for i, id := range revs {
		revKeys[i] = []byte(id)
	}
	if err := t.getMany(tableRevisions, revKeys); err != nil {
		return err
	}
	// The data of the versions and the revisions that are there and can be read; the others are left to their reads.
	var hashes [][sha256.Size]byte
	for i, id := range docs {
		if v, ok, err := t.tx.Get(tableDocuments, docKeys[i]); err == nil && ok {
			if ver, err := decodeCurrent(docKeys[i], v, id.Kind, id.ID); err == nil {
				if d, err := digest(ver.Hash); err == nil {
					hashes = append(hashes, d)
				}
			}
		}
	}
	for _, id := range revs {
		if r, ok, err := t.revisionInfo(id); err == nil && ok {
			if d, err := digest(r.Hash); err == nil {
				hashes = append(hashes, d)
			}
		}
	}
	return t.prefetchObjects(hashes)
}

func (t *daemonTx) history(kind content.RefKind, id string) ([]Version, error) {
	var versions []Version
	var err error
	if serr := t.tx.Scan(tableHistory, append(docKey(kind, id), 0), func(key, value []byte) bool {
		var v Version
		if v, err = decodeVersion(tableHistory, key, value, kind, id); err != nil {
			return false
		}
		versions = append(versions, v)
		return true
	}); err == nil {
		err = serr
	}
	if err != nil {
		return nil, err
	}
	return versions, nil
}

// object returns false only if the store does not have the object: an object whose data cannot be read is an error.
func (t *daemonTx) object(hash string) ([]byte, bool, error) {
	d, err := digest(hash)
	if err != nil {
		return nil, false, err
	}
	return t.tx.Object(d)
}

// data returns the data of the object hash, which the value of key in table names, and which the store must have.
func (t *daemonTx) data(table uint32, key []byte, hash string) ([]byte, error) {
	data, ok, err := t.object(hash)
	switch {
	case err != nil:
		return nil, err
	case !ok:
		return nil, fmt.Errorf("%s %q: the object %s is missing", tableNames[table], key, hash)
	}
	return data, nil
}

func (t *daemonTx) revisionExists(id string) (bool, error) {
	_, ok, err := t.tx.Get(tableRevisions, []byte(id))
	return ok, err
}

func (t *daemonTx) addRevision(id, entry, hash, savedAt, by string) (int64, error) {
	sum, err := digest(hash)
	if err != nil {
		return 0, err
	}
	t.wrote = true
	seq, err := t.next(metaRevisions)
	if err != nil {
		return 0, err
	}
	if err := t.tx.Put(tableRevisions, []byte(id), appendRevision(seq, entry, sum, savedAt, by)); err != nil {
		return 0, err
	}
	if err := t.tx.Put(tableEntryRevisions, entryKey(entry, seq), []byte(id)); err != nil {
		return 0, err
	}
	return seq, nil
}

func (t *daemonTx) revision(id string) (Revision, bool, error) {
	r, ok, err := t.revisionInfo(id)
	if err != nil || !ok {
		return Revision{}, false, err
	}
	if r.Data, err = t.data(tableRevisions, []byte(id), r.Hash); err != nil {
		return Revision{}, false, err
	}
	return r, true, nil
}

// revisionInfo returns the revision with id without Data.
func (t *daemonTx) revisionInfo(id string) (Revision, bool, error) {
	v, ok, err := t.tx.Get(tableRevisions, []byte(id))
	if err != nil || !ok {
		return Revision{}, false, err
	}
	r, err := decodeRevision(id, v)
	if err != nil {
		return Revision{}, false, err
	}
	return r, true, nil
}

func (t *daemonTx) revisions(entry string) ([]Revision, error) {
	type named struct{ key, id []byte }
	var rows []named
	serr := t.tx.Scan(tableEntryRevisions, append([]byte(entry), 0), func(key, id []byte) bool {
		rows = append(rows, named{key, id})
		return true
	})
	ids := make([][]byte, len(rows))
	for i, r := range rows {
		ids[i] = r.id
	}
	// A hint: a row that it could not read is read, and its failure reported, by revisionInfo.
	_ = t.getMany(tableRevisions, ids)
	var revs []Revision
	for _, row := range rows {
		r, ok, err := t.revisionInfo(string(row.id))
		if err == nil && !ok {
			err = fmt.Errorf("%s %q: the revision %s is missing", tableNames[tableEntryRevisions], row.key, row.id)
		}
		if err != nil {
			return nil, err
		}
		revs = append(revs, r)
	}
	if serr != nil {
		return nil, serr
	}
	return revs, nil
}

func (t *daemonTx) allVersions(fn func(Version, error) bool) error {
	return t.tx.Scan(tableHistory, nil, func(key, value []byte) bool {
		kind, id, seq, ok := splitHistoryKey(key)
		if !ok {
			return fn(Version{}, invalidRowKey(tableHistory, key))
		}
		v, err := decodeVersion(tableHistory, key, value, kind, id)
		if err != nil {
			// Not err itself: the text of a time that does not parse has the row's value.
			return fn(Version{Seq: seq, Kind: kind, ID: id}, invalidValue(tableHistory, key))
		}
		return fn(v, nil)
	})
}

func (t *daemonTx) allCurrent(fn func(Version, error) bool) error {
	return t.tx.Scan(tableDocuments, nil, func(key, value []byte) bool {
		name, idName, ok := bytes.Cut(key, []byte{0})
		if !ok || len(name) == 0 {
			return fn(Version{}, invalidRowKey(tableDocuments, key))
		}
		kind, id := content.RefKind(name), string(idName)
		v, err := decodeVersion(tableDocuments, key, value, kind, id)
		if err != nil {
			return fn(Version{Kind: kind, ID: id}, invalidValue(tableDocuments, key))
		}
		return fn(v, nil)
	})
}

func (t *daemonTx) allRevisions(fn func(Revision, error) bool) error {
	return t.tx.Scan(tableRevisions, nil, func(key, value []byte) bool {
		id := string(key)
		r, err := decodeRevision(id, value)
		if err != nil {
			return fn(Revision{ID: id}, invalidValue(tableRevisions, key))
		}
		return fn(r, nil)
	})
}

func (t *daemonTx) allEntryRevisions(fn func(entry string, seq int64, id string, err error) bool) error {
	return t.tx.Scan(tableEntryRevisions, nil, func(key, value []byte) bool {
		if len(key) < 9 || key[len(key)-9] != 0 || binary.BigEndian.Uint64(key[len(key)-8:]) > math.MaxInt64 {
			return fn("", 0, "", invalidRowKey(tableEntryRevisions, key))
		}
		return fn(string(key[:len(key)-9]), int64(binary.BigEndian.Uint64(key[len(key)-8:])), string(value), nil)
	})
}

func (t *daemonTx) addEvent(data []byte) error {
	return t.tx.AppendEvent(data)
}

// events reads the events of the commits up to that of the snapshot of t, and not those that a later commit has added, so
// that the heads that t reads are those of the events. The marks of the daemon are among them.
func (t *daemonTx) events(ctx context.Context, fn func(number uint64, data []byte) bool) error {
	return t.tx.Events(ctx, fn)
}

var metaHeads = map[audit.Log]string{audit.LoginLog: metaLoginLog, audit.ActivityLog: metaActivityLog}

func (t *daemonTx) auditHead(log audit.Log) (audit.Head, bool, error) {
	key := metaHeads[log]
	v, ok, err := t.tx.Get(tableMeta, []byte(key))
	if err != nil || !ok {
		return audit.Head{}, false, err
	}
	r := valueReader{b: v}
	h := audit.Head{Log: log, N: r.uvarint()}
	copy(h.Hash[:], r.bytes(sha256.Size))
	if !r.done() || h.N == 0 {
		return audit.Head{}, false, invalidValue(tableMeta, []byte(key))
	}
	return h, true, nil
}

func (t *daemonTx) setAuditHead(h audit.Head) error {
	value := append(binary.AppendUvarint(nil, h.N), h.Hash[:]...)
	if err := t.tx.Put(tableMeta, []byte(metaHeads[h.Log]), value); err != nil {
		return err
	}
	return t.putHeadLine(h)
}

// putHeadLine puts the line of h in heads, where the daemon finds it to write it out.
func (t *daemonTx) putHeadLine(h audit.Head) error {
	return t.tx.Put(tableHeads, []byte(h.Log), []byte(h.String()))
}

func (t *daemonTx) headLine(log audit.Log) (string, bool, error) {
	v, ok, err := t.tx.Get(tableHeads, []byte(log))
	return string(v), ok, err
}

func (t *daemonTx) schemaAtLeast(version uint64) (bool, error) {
	v, ok, err := t.tx.Get(tableMeta, schemaKey)
	if err != nil {
		return false, err
	}
	stored, valid := decodeUint(v)
	if !ok || !valid {
		return false, invalidValue(tableMeta, schemaKey)
	}
	return stored >= version, nil
}

func (t *daemonTx) auditReady() (bool, error) {
	return t.schemaAtLeast(auditSchema)
}

func (t *daemonTx) exportReady() (bool, error) {
	return t.schemaAtLeast(exportSchema)
}

func (t *daemonTx) currentSchema() (bool, error) {
	return t.schemaAtLeast(dbschema.TableVersion)
}

func (t *daemonTx) chainRow(key []byte) ([]byte, bool, error) {
	return t.tx.Get(tableChains, key)
}

func (t *daemonTx) chainRows(prefix []byte, fn func(key, value []byte) bool) error {
	return t.tx.Scan(tableChains, prefix, fn)
}

func (t *daemonTx) changed() bool {
	return t.wrote
}

func (t *daemonTx) rowGet(table rowTable, key []byte) ([]byte, bool, error) {
	return t.tx.Get(rowTableIDs[table], key)
}

func (t *daemonTx) rowPut(table rowTable, key, value []byte) error {
	t.wrote = true
	return t.tx.Put(rowTableIDs[table], key, value)
}

func (t *daemonTx) rowDelete(table rowTable, key []byte) error {
	t.wrote = true
	return t.tx.Delete(rowTableIDs[table], key)
}

func (t *daemonTx) rowScan(table rowTable, prefix []byte, fn func(key, value []byte) bool) error {
	return t.tx.Scan(rowTableIDs[table], prefix, fn)
}

func (t *daemonTx) indexReady() (bool, error) {
	return t.schemaAtLeast(indexSchema)
}

func (t *daemonTx) lastNumber() (int64, error) {
	v, ok, err := t.tx.Get(tableMeta, []byte(metaNumbers))
	if err != nil || !ok {
		return 0, err
	}
	n, valid := decodeUint(v)
	if !valid || n > math.MaxInt64 {
		return 0, invalidValue(tableMeta, []byte(metaNumbers))
	}
	return int64(n), nil
}

func (t *daemonTx) setLastNumber(n int64) error {
	t.wrote = true
	return t.tx.Put(tableMeta, []byte(metaNumbers), binary.AppendUvarint(nil, uint64(n)))
}

// next returns the seq of the next version or revision, one more than the last one, whose seq meta has at key, and
// puts it there.
func (t *daemonTx) next(key string) (int64, error) {
	var last uint64
	v, ok, err := t.tx.Get(tableMeta, []byte(key))
	if err != nil {
		return 0, err
	}
	if ok {
		if last, ok = decodeUint(v); !ok || last == math.MaxInt64 {
			return 0, invalidValue(tableMeta, []byte(key))
		}
	}
	if err := t.tx.Put(tableMeta, []byte(key), binary.AppendUvarint(nil, last+1)); err != nil {
		return 0, err
	}
	return int64(last + 1), nil
}
