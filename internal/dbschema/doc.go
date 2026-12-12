// Package dbschema is what the DB daemon (internal/dbserver, cmd/whiteroom-db) and the store (internal/store) share
// besides the protocol of internal/dbwire, concept sections 3.4, 3.6 and 7.4: the tables and the rows of the heads
// (tables.go), the rows of the table chains and the reader of them (chainrows.go), the rules that a walk of an audit log
// follows over those rows (chainwalk.go), the events that the daemon adds to a log and the commit mark (mark.go), and the
// copy of the shape of audit.Record that the daemon reads a record by (record.go). The table schema version is changed
// apart from the protocol version.
package dbschema
