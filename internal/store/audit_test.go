package store

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/WhiteRoomLab/whiteroom/internal/audit"
	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/dbmaint"
	"github.com/WhiteRoomLab/whiteroom/internal/dbschema"
	"github.com/WhiteRoomLab/whiteroom/internal/dbserver"
	"github.com/WhiteRoomLab/whiteroom/internal/logdb"
	"github.com/WhiteRoomLab/whiteroom/internal/vfs"
)

// createRecordJSON is the record store.create of a store that was made at testTime.
const createRecordJSON = `{"log":"activity","n":1,"at":"2026-11-03T08:00:00.12Z","actor":"system",` +
	`"action":"store.create"}`

func createRecordSum() []byte {
	sum := sha256.Sum256([]byte(createRecordJSON))
	return sum[:]
}

// rawEvents returns the events of the audit records of the engine of s as it keeps them, without the marks of the daemon,
// which allEvents has too. The Number of an event counts the marks.
func rawEvents(t *testing.T, s *Store) []logdb.Event {
	t.Helper()
	var got []logdb.Event
	for _, e := range allEvents(t, s) {
		if !dbschema.IsDaemonEvent(e.Data) {
			got = append(got, e)
		}
	}
	return got
}

// allEvents returns the events of the engine of s as it keeps them: the audit records and the marks of the daemon.
func allEvents(t *testing.T, s *Store) []logdb.Event {
	t.Helper()
	var got []logdb.Event
	if err := logDB(t, s).Events(t.Context(), func(e logdb.Event) bool {
		got = append(got, e)
		return true
	}); err != nil {
		t.Fatalf("Events() of the engine = %v", err)
	}
	return got
}

func headOf(t *testing.T, s *Store, log audit.Log) (audit.Head, bool) {
	t.Helper()
	heads, err := s.AuditHeads(t.Context())
	if err != nil {
		t.Fatalf("AuditHeads() = %v", err)
	}
	for _, h := range heads {
		if h.Log == log {
			return h, true
		}
	}
	return audit.Head{}, false
}

// loginRecord returns a record of the login history.
func loginRecord(action audit.Action, login string) audit.Record {
	return audit.Record{Log: audit.LoginLog, Action: action, Login: login,
		Client: audit.Client{Addr: "192.0.2.1", UserAgent: "test"}}
}

// closeAndRewrite closes s, rewrites the engine of its data directory dir with r, as a maintenance does, and opens the
// store again.
func closeAndRewrite(t *testing.T, s *Store, dir string, r logdb.Rewrite) *Store {
	t.Helper()
	if err := s.Close(); err != nil {
		t.Fatalf("Close() = %v", err)
	}
	rewriteEngine(t, dir, r)
	return reopenLog(t, dir, logdb.Options{})
}

// rewriteEngine compacts the engine of the data directory dir, which no process has open, as r says.
func rewriteEngine(t *testing.T, dir string, r logdb.Rewrite) {
	t.Helper()
	fsys, err := vfs.OpenRoot(filepath.Join(dir, "logdb"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fsys.Close() }()
	rewriteEngineIn(t, fsys, r)
}

// rewriteEngineIn compacts the engine in fsys, its directory logdb/, which no process has open, as r says.
func rewriteEngineIn(t *testing.T, fsys vfs.FS, r logdb.Rewrite) {
	t.Helper()
	if err := logdb.Maintain(t.Context(), fsys, logdb.Options{}, func(m *logdb.Maintenance) error {
		return m.Compact(t.Context(), r)
	}); err != nil {
		t.Fatalf("Compact() = %v", err)
	}
}

func TestCreateRecord(t *testing.T) {
	s, dir := newLogStore(t, logdb.Options{})
	// The schema, the record store.create and its head are in the one commit of Create.
	var seq uint64
	if err := logDB(t, s).View(t.Context(), func(tx *logdb.Tx) error {
		seq = tx.Seq()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if seq != 1 {
		t.Errorf("the last commit after Create() is %d, want 1", seq)
	}
	events := rawEvents(t, s)
	if len(events) != 1 || string(events[0].Data) != createRecordJSON || events[0].Number != 1 || events[0].Seq != 1 {
		t.Errorf("the events after Create() = %+v, want the record %s", events, createRecordJSON)
	}
	if got, want := rawTable(t, s, tableMeta), [][2]string{{"activityLog", "\x01" + string(createRecordSum())},
		{"schema", "\x0b"}}; !slices.Equal(got, want) {
		t.Errorf("meta after Create() = %q, want %q", got, want)
	}
	if got, want := rawTable(t, s, tableHeads), [][2]string{{"activity", fmt.Sprintf("audit head activity 1 sha256:%x",
		createRecordSum())}}; !slices.Equal(got, want) {
		t.Errorf("heads after Create() = %q, want %q", got, want)
	}
	heads, err := s.AuditHeads(t.Context())
	if want := []audit.Head{{Log: audit.ActivityLog, N: 1, Hash: [32]byte(createRecordSum())}}; err != nil ||
		!slices.Equal(heads, want) {
		t.Errorf("AuditHeads() = %v, %v; want %v", heads, err, want)
	}
	r := allRecords(t, s)
	if len(r) != 1 || r[0].Action != audit.StoreCreate || r[0].Actor != audit.System || r[0].N != 1 || r[0].Prev != "" ||
		!r[0].At.Equal(testTime) {
		t.Errorf("the records after Create() = %+v, want store.create of the system", r)
	}
	if err := s.VerifyAudit(t.Context(), nil); err != nil {
		t.Errorf("VerifyAudit() after Create() = %v", err)
	}

	// Open adds nothing to a store that is of the schema 10 already.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = reopenLog(t, dir, logdb.Options{})
	if got := len(rawEvents(t, s)); got != 1 {
		t.Errorf("the events after open() = %d, want 1", got)
	}
}

func TestRecordNumbers(t *testing.T) {
	forBackends(t, allBackends, func(t *testing.T, tb testBackend) {
		s, dir := newStore(t, tb)
		var puts []Version
		later := testTime.Add(90 * time.Second)
		steps := []struct {
			at   time.Time
			logs []audit.Record
		}{
			{testTime, []audit.Record{loginRecord(audit.Login, "a"), eventRecord("1"), loginRecord(audit.Logout, "a")}},
			{later, []audit.Record{eventRecord("2")}},
			{later.Add(time.Second), []audit.Record{loginRecord(audit.LoginFailure, "b"), loginRecord(audit.SessionEnd, "")}},
		}
		for _, st := range steps {
			s.now = func() time.Time { return st.at }
			update(t, s, func(tx *Tx) error {
				for _, r := range st.logs {
					if err := tx.Record(r); err != nil {
						return err
					}
				}
				// The versions and the records of an Update have the time at which it began.
				v, err := tx.Put(content.RefEntry, entryID, docJSON(content.RefEntry, entryID), userID)
				if err != nil {
					return err
				}
				puts = append(puts, v)
				return nil
			})
		}
		records := allRecords(t, s)
		// The numbers of a log start at 1, and the records of an Update are in the order of their calls.
		wantLogs := []audit.Log{audit.ActivityLog, audit.LoginLog, audit.ActivityLog, audit.LoginLog, audit.ActivityLog,
			audit.LoginLog, audit.LoginLog}
		wantN := []uint64{1, 1, 2, 2, 3, 3, 4}
		wantActions := []audit.Action{audit.StoreCreate, audit.Login, audit.StoreWrite, audit.Logout, audit.StoreWrite,
			audit.LoginFailure, audit.SessionEnd}
		if len(records) != len(wantN) {
			t.Fatalf("the records = %d, want %d", len(records), len(wantN))
		}
		events := rawEvents(t, s)
		var prevSum = map[audit.Log]string{}
		for i, r := range records {
			if r.Log != wantLogs[i] || r.N != wantN[i] || r.Action != wantActions[i] {
				t.Errorf("record %d is %s %d %s, want %s %d %s", i, r.Log, r.N, r.Action, wantLogs[i], wantN[i],
					wantActions[i])
			}
			if prev, want := r.Prev, prevSum[r.Log]; prev != want {
				t.Errorf("record %d has prev %q, want %q: the hash of the record before it in its log", i, prev, want)
			}
			sum := sha256.Sum256(events[i].Data)
			prevSum[r.Log] = "sha256:" + hex.EncodeToString(sum[:])
		}
		// The time is that of the Update, which the version has too.
		wantAt := []time.Time{testTime, testTime, testTime, testTime, later, later.Add(time.Second), later.Add(time.Second)}
		for i, r := range records {
			if !r.At.Equal(wantAt[i]) || r.At.Location() != time.UTC {
				t.Errorf("record %d has the time %v, want %v in UTC", i, r.At, wantAt[i])
			}
		}
		if !puts[0].SavedAt.Equal(records[1].At) {
			t.Errorf("the version saved at %v and the record at %v differ", puts[0].SavedAt, records[1].At)
		}
		// The heads are those of the last records.
		for _, log := range []audit.Log{audit.LoginLog, audit.ActivityLog} {
			h, ok := headOf(t, s, log)
			last := slices.IndexFunc(records, func(r audit.Record) bool { return r.Log == log })
			for i, r := range records {
				if r.Log == log {
					last = i
				}
			}
			if want := sha256.Sum256(events[last].Data); !ok || h.N != records[last].N || h.Hash != want {
				t.Errorf("the head of %s = %+v, %v; want %d and %x", log, h, ok, records[last].N, want)
			}
		}
		heads, err := s.AuditHeads(t.Context())
		if err != nil || len(heads) != 2 || heads[0].Log != audit.LoginLog || heads[1].Log != audit.ActivityLog {
			t.Errorf("AuditHeads() = %v, %v; want the login history and the activity log, in this order", heads, err)
		}
		if err := s.VerifyAudit(t.Context(), heads); err != nil {
			t.Errorf("VerifyAudit() = %v", err)
		}

		// The numbers go on after the store is closed and opened again.
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		s = reopenLog(t, dir, *tb.log)
		update(t, s, func(tx *Tx) error { return tx.Record(loginRecord(audit.Login, "c")) })
		all := allRecords(t, s)
		if last := all[len(all)-1]; last.Log != audit.LoginLog || last.N != 5 || last.Login != "c" {
			t.Errorf("the last record after open() = %+v, want the login 5", last)
		}
		if err := s.VerifyAudit(t.Context(), nil); err != nil {
			t.Errorf("VerifyAudit() after open() = %v", err)
		}
	})
}

func TestRecordRefused(t *testing.T) {
	s, _ := newLogStore(t, logdb.Options{})
	update(t, s, func(tx *Tx) error { return tx.Record(eventRecord("first")) })
	before := recordLines(allRecords(t, s))
	headsBefore, err := s.AuditHeads(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	seq := func() uint64 {
		var seq uint64
		if err := logDB(t, s).View(t.Context(), func(tx *logdb.Tx) error {
			seq = tx.Seq()
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return seq
	}
	seqBefore := seq()
	for _, tt := range []struct {
		name   string
		change func(r *audit.Record)
		want   string
	}{
		{"a number", func(r *audit.Record) { r.N = 7 }, "audit record: the store sets n, prev and at"},
		{"a prev", func(r *audit.Record) { r.Prev = "sha256:" + strings.Repeat("0", 64) }, "audit record: the store sets"},
		{"a time", func(r *audit.Record) { r.At = testTime }, "audit record: the store sets"},
		{"an action of the other log", func(r *audit.Record) { r.Action = audit.Login }, "audit record: action:"},
		{"an actor that is no user", func(r *audit.Record) { r.Actor = "alice" }, "audit record: actor:"},
		{"a long detail", func(r *audit.Record) { r.Detail = map[string]string{"a": strings.Repeat("x", 2049)} },
			"audit record: detail a: too long"},
		{"no log", func(r *audit.Record) { r.Log = "" }, "audit record: log:"},
		{"a client in the activity log", func(r *audit.Record) { r.Client = audit.Client{Addr: "192.0.2.1", UserAgent: "test"} },
			"audit record: client: the activity log has none"},
		{"a login name in the activity log", func(r *audit.Record) { r.Login = "yamada" },
			"audit record: login: the activity log has none"},
		{"a session in the activity log", func(r *audit.Record) { r.Session = strings.Repeat("0f", 32) },
			"audit record: session: the activity log has none"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := eventRecord("refused")
			tt.change(&r)
			// The Update ignores the error, so that it commits what it has written, which is nothing.
			update(t, s, func(tx *Tx) error {
				if err := tx.Record(r); err == nil || !strings.HasPrefix(err.Error(), tt.want) {
					t.Errorf("Record() = %v, want an error that starts with %q", err, tt.want)
				}
				return nil
			})
			if got := recordLines(allRecords(t, s)); !slices.Equal(got, before) {
				t.Errorf("the records after the refusal = %q, want %q", got, before)
			}
			if heads, err := s.AuditHeads(t.Context()); err != nil || !slices.Equal(heads, headsBefore) {
				t.Errorf("AuditHeads() after the refusal = %v, %v; want %v", heads, err, headsBefore)
			}
			if got := seq(); got != seqBefore {
				t.Errorf("the last commit is %d after the refusal, want %d: nothing is written", got, seqBefore)
			}
		})
	}

	// A record that is refused leaves the ones that the Update has added before it.
	update(t, s, func(tx *Tx) error {
		if err := tx.Record(eventRecord("kept")); err != nil {
			return err
		}
		bad := eventRecord("bad")
		bad.Actor = "alice"
		if err := tx.Record(bad); err == nil {
			t.Errorf("Record() of a record that Check refuses = nil")
		}
		return tx.Record(eventRecord("after"))
	})
	want := append(before, "activity 3 store.write kept", "activity 4 store.write after")
	if got := recordLines(allRecords(t, s)); !slices.Equal(got, want) {
		t.Errorf("the records = %q, want %q", got, want)
	}
	if err := s.VerifyAudit(t.Context(), nil); err != nil {
		t.Errorf("VerifyAudit() = %v", err)
	}
}

func TestRecordAtomic(t *testing.T) {
	errTest := errors.New("test")
	for _, tt := range []struct {
		name string
		run  func(t *testing.T, s *Store, records func(tx *Tx) error)
	}{
		{"the function fails", func(t *testing.T, s *Store, records func(tx *Tx) error) {
			err := s.Update(t.Context(), func(tx *Tx) error { return errors.Join(records(tx), errTest) })
			if !errors.Is(err, errTest) {
				t.Errorf("Update() = %v, want the error of f", err)
			}
		}},
		{"the function panics", func(t *testing.T, s *Store, records func(tx *Tx) error) {
			defer func() {
				if recover() == nil {
					t.Errorf("Update() has not panicked")
				}
			}()
			_ = s.Update(t.Context(), func(tx *Tx) error {
				_ = records(tx)
				panic("test")
			})
		}},
		{"the context ends", func(t *testing.T, s *Store, records func(tx *Tx) error) {
			ctx, cancel := context.WithCancel(t.Context())
			err := s.Update(ctx, func(tx *Tx) error {
				err := records(tx)
				cancel()
				return err
			})
			if !errors.Is(err, context.Canceled) {
				t.Errorf("Update() = %v, want context.Canceled", err)
			}
		}},
		{"the hook of the store fails at the commit", func(t *testing.T, s *Store, records func(tx *Tx) error) {
			failAt(s, "commit", errTest)
			if err := s.Update(t.Context(), records); !errors.Is(err, errTest) {
				t.Errorf("Update() = %v, want the error of the hook", err)
			}
			s.hook = nil
		}},
		{"the engine fails before its commit point", func(t *testing.T, s *Store, records func(tx *Tx) error) {
			failAt(s, "logdb:update:written", errTest)
			if err := s.Update(t.Context(), records); !failedAtHook(err, errTest, "logdb:update:written") {
				t.Errorf("Update() = %v, want the refusal of the daemon, whose engine's hook has failed", err)
			}
			s.hook = nil
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := newLogStore(t, logdb.Options{})
			update(t, s, func(tx *Tx) error { return tx.Record(eventRecord("first")) })
			update(t, s, func(tx *Tx) error { return tx.Record(loginRecord(audit.Login, "a")) })
			records := recordLines(allRecords(t, s))
			heads, err := s.AuditHeads(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			tt.run(t, s, func(tx *Tx) error {
				return errors.Join(tx.Record(eventRecord("lost")), tx.Record(loginRecord(audit.Logout, "a")),
					tx.Record(eventRecord("lost too")))
			})
			if got := recordLines(allRecords(t, s)); !slices.Equal(got, records) {
				t.Errorf("the records = %q, want %q: the Update has left none", got, records)
			}
			if got, err := s.AuditHeads(t.Context()); err != nil || !slices.Equal(got, heads) {
				t.Errorf("AuditHeads() = %v, %v; want %v: the Update has left none", got, err, heads)
			}
			if got := len(rawEvents(t, s)); got != len(records) {
				t.Errorf("the events = %d, want %d", got, len(records))
			}
			// The next record has the next number, and the chain is whole.
			update(t, s, func(tx *Tx) error { return tx.Record(eventRecord("next")) })
			want := append(records, "activity 3 store.write next")
			if got := recordLines(allRecords(t, s)); !slices.Equal(got, want) {
				t.Errorf("the records after the next Update = %q, want %q", got, want)
			}
			if err := s.VerifyAudit(t.Context(), nil); err != nil {
				t.Errorf("VerifyAudit() = %v", err)
			}
		})
	}
}

// TestChanged checks which writes make Changed true, in the model and in the daemon backend: those that write
// something, and not a Put of the data that the document has, nor a RebuildIndex of an index that is right, nor a
// record.
func TestChanged(t *testing.T) {
	data := docJSON(content.RefEntry, entryID)
	eachStore(t, func(t *testing.T, s *Store) {
		update(t, s, func(tx *Tx) error {
			if _, err := tx.Put(content.RefEntry, entryID, data, userID); err != nil {
				return err
			}
			if _, err := tx.AddRevision(entryID, revisionID, revJSON("A"), userID); err != nil {
				return err
			}
			return errors.Join(tx.PutAccount(userID, []byte("row")), tx.PutSession(sessionKeyOf("a"), []byte("s")),
				tx.PutOperation("op_B", []byte("b")))
		})
		for _, tt := range []struct {
			name string
			do   func(tx *Tx) error
			want bool
		}{
			{"nothing", func(tx *Tx) error { return nil }, false},
			{"reads", func(tx *Tx) error {
				_, err := tx.Document(content.RefEntry, entryID)
				if err == nil {
					_, err = tx.Revisions(entryID)
				}
				if err == nil {
					_, _, err = tx.Operation("op_A")
				}
				return err
			}, false},
			{"a Put of a new document", func(tx *Tx) error {
				_, err := tx.Put(content.RefEntry, pageID, docJSON(content.RefEntry, pageID), userID)
				return err
			}, true},
			{"a Put of the data that the document has", func(tx *Tx) error {
				_, err := tx.Put(content.RefEntry, entryID, data, otherUser)
				return err
			}, false},
			{"a Put of other data", func(tx *Tx) error {
				_, err := tx.Put(content.RefEntry, entryID, entryJSON(entryID, `"number": 2`), userID)
				return err
			}, true},
			{"a Delete", func(tx *Tx) error {
				_, err := tx.Delete(content.RefEntry, entryID, userID)
				return err
			}, true},
			{"a Delete of a document that is missing", func(tx *Tx) error {
				_, err := tx.Delete(content.RefEntry, pageID, userID)
				if err == nil {
					return errors.New("Delete() of a document that is missing = nil")
				}
				return nil
			}, false},
			{"an AddRevision", func(tx *Tx) error {
				_, err := tx.AddRevision(entryID, revision2, revJSON("B"), userID)
				return err
			}, true},
			{"a PutOperation", func(tx *Tx) error { return tx.PutOperation("op_A", []byte("x")) }, true},
			{"a DeleteOperation", func(tx *Tx) error { return tx.DeleteOperation("op_B") }, true},
			{"a DeleteOperation of an operation that has no data", func(tx *Tx) error { return tx.DeleteOperation("op_Z") }, false},
			{"a PutAccount", func(tx *Tx) error { return tx.PutAccount(otherUser, []byte("row")) }, true},
			{"a DeleteAccount", func(tx *Tx) error { return tx.DeleteAccount(userID) }, true},
			{"a PutSession", func(tx *Tx) error { return tx.PutSession(sessionKeyOf("b"), []byte("s")) }, true},
			{"a DeleteSession", func(tx *Tx) error { return tx.DeleteSession(sessionKeyOf("a")) }, true},
			{"a DeleteSession of a session that is missing", func(tx *Tx) error {
				if err := tx.DeleteSession(sessionKeyOf("z")); err == nil {
					return errors.New("DeleteSession() of a row that is missing = nil")
				}
				return nil
			}, false},
			{"a RebuildIndex of an index that is right", func(tx *Tx) error { return tx.RebuildIndex() }, false},
			{"a write that fails", func(tx *Tx) error {
				if _, err := tx.Put(content.RefEntry, "ent_x", data, userID); err == nil {
					return errors.New("Put() with an invalid ID = nil")
				}
				return nil
			}, false},
		} {
			t.Run(tt.name, func(t *testing.T) {
				var before, after bool
				err := s.Update(t.Context(), func(tx *Tx) error {
					before = tx.Changed()
					if err := tt.do(tx); err != nil {
						return err
					}
					after = tx.Changed()
					return errors.New("not committed") // each case starts from the same store
				})
				if err == nil || err.Error() != "not committed" {
					t.Fatalf("Update() = %v", err)
				}
				if before || after != tt.want {
					t.Errorf("Changed() before and after = %v and %v, want false and %v", before, after, tt.want)
				}
			})
		}
		t.Run("a View", func(t *testing.T) {
			view(t, s, func(tx *Tx) error {
				if tx.Changed() {
					t.Errorf("Changed() in a View = true")
				}
				return nil
			})
		})
	})

	// A RebuildIndex that writes rows. The model has no index to damage from outside.
	forBackends(t, allBackends, func(t *testing.T, tb testBackend) {
		s, _ := newStore(t, tb)
		fillIndexStore(t, s)
		rawUpdate(t, s, func(tx *logdb.Tx) error {
			return tx.Delete(tableSummaries, docKey(content.RefEntry, entryID))
		})
		update(t, s, func(tx *Tx) error {
			if err := tx.RebuildIndex(); err != nil {
				return err
			}
			if !tx.Changed() {
				t.Errorf("Changed() after a RebuildIndex that writes rows = false")
			}
			return nil
		})
		update(t, s, func(tx *Tx) error {
			if err := tx.RebuildIndex(); err != nil {
				return err
			}
			if tx.Changed() {
				t.Errorf("Changed() after a RebuildIndex of the index that is right = true")
			}
			return nil
		})
	})

	// A record changes nothing that Changed tells of, and a write after it does.
	forBackends(t, allBackends, func(t *testing.T, tb testBackend) {
		s, _ := newStore(t, tb)
		update(t, s, func(tx *Tx) error {
			if err := errors.Join(tx.Record(eventRecord("a")), tx.Record(loginRecord(audit.Login, "x"))); err != nil {
				return err
			}
			if tx.Changed() {
				t.Errorf("Changed() after records = true")
			}
			if _, err := tx.Put(content.RefEntry, entryID, data, userID); err != nil {
				return err
			}
			if !tx.Changed() {
				t.Errorf("Changed() after records and a Put = false")
			}
			return tx.Record(eventRecord("b"))
		})
	})
}

func TestReadAudit(t *testing.T) {
	s, dir := newLogStore(t, logdb.Options{})
	entryRec := func(action audit.Action, id, actor string) audit.Record {
		return audit.Record{Log: audit.ActivityLog, Actor: actor, Action: action, Target: audit.Target{Kind: "entry", ID: id}}
	}
	// The records, with the minutes after testTime at which the Update that adds them begins.
	steps := []struct {
		minute int
		recs   []audit.Record
	}{
		{1, []audit.Record{
			entryRec(audit.EntryCreate, entryID, userID),
			{Log: audit.LoginLog, Action: audit.Login, Account: userID, Session: strings.Repeat("a", 64)},
		}},
		{2, []audit.Record{
			entryRec(audit.EntryPublish, pageID, otherUser),
			{Log: audit.ActivityLog, Actor: userID, Action: audit.AccountUpdate,
				Target: audit.Target{Kind: "user", ID: otherUser}},
		}},
		{3, []audit.Record{
			{Log: audit.ActivityLog, Actor: audit.System, Action: audit.TermCreate,
				Target: audit.Target{Kind: "term", ID: termID}},
			loginRecord(audit.LoginFailure, "x"),
			entryRec(audit.EntryDelete, entryID, userID),
		}},
	}
	for _, st := range steps {
		s.now = func() time.Time { return testTime.Add(time.Duration(st.minute) * time.Minute) }
		update(t, s, func(tx *Tx) error {
			for _, r := range st.recs {
				if err := tx.Record(r); err != nil {
					return err
				}
			}
			return nil
		})
	}
	all := []string{
		"activity 1 store.create", "activity 2 entry.create", "login 1 login", "activity 3 entry.publish",
		"activity 4 account.update", "activity 5 term.create", "login 2 login.failure", "activity 6 entry.delete",
	}
	read := func(t *testing.T, s *Store, f audit.Filter) []string {
		t.Helper()
		var got []string
		if err := s.ReadAudit(t.Context(), f, func(r audit.Record) bool {
			got = append(got, fmt.Sprintf("%s %d %s", r.Log, r.N, r.Action))
			return true
		}); err != nil {
			t.Fatalf("ReadAudit(%+v) = %v", f, err)
		}
		return got
	}
	minute := func(n int) time.Time { return testTime.Add(time.Duration(n) * time.Minute) }
	for _, tt := range []struct {
		name string
		f    audit.Filter
		want []string
	}{
		{"all", audit.Filter{}, all},
		{"the activity log", audit.Filter{Log: audit.ActivityLog},
			[]string{all[0], all[1], all[3], all[4], all[5], all[7]}},
		{"the login history", audit.Filter{Log: audit.LoginLog}, []string{all[2], all[6]}},
		{"from a time", audit.Filter{From: minute(2)}, all[3:]},
		{"from the time of the first", audit.Filter{From: testTime}, all},
		{"up to a time", audit.Filter{To: minute(2)}, all[:3]},
		{"between two times", audit.Filter{From: minute(1), To: minute(3)}, all[1:5]},
		{"an empty range", audit.Filter{From: minute(3), To: minute(1)}, nil},
		{"the actor", audit.Filter{Account: userID}, []string{all[1], all[2], all[4], all[7]}},
		{"the actor of an Update", audit.Filter{Account: otherUser}, []string{all[3], all[4]}},
		{"the system", audit.Filter{Account: audit.System}, []string{all[0], all[5]}},
		{"an action", audit.Filter{Action: "entry.create"}, []string{all[1]}},
		{"a prefix", audit.Filter{Action: "entry."}, []string{all[1], all[3], all[7]}},
		{"a prefix of the login history", audit.Filter{Action: "login."}, []string{all[6]}},
		{"the target", audit.Filter{Target: audit.Target{Kind: "entry", ID: entryID}}, []string{all[1], all[7]}},
		{"the kind of the target", audit.Filter{Target: audit.Target{Kind: "term"}}, []string{all[5]}},
		{"the ID of the target", audit.Filter{Target: audit.Target{ID: pageID}}, []string{all[3]}},
		{"a target that nothing has", audit.Filter{Target: audit.Target{Kind: "media"}}, nil},
		{"every field", audit.Filter{Log: audit.ActivityLog, From: minute(1), To: minute(4), Account: userID,
			Action: "entry.", Target: audit.Target{Kind: "entry", ID: entryID}}, []string{all[1], all[7]}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := read(t, s, tt.f); !slices.Equal(got, tt.want) {
				t.Errorf("ReadAudit(%+v) = %q, want %q", tt.f, got, tt.want)
			}
		})
	}

	t.Run("a filter that is wrong", func(t *testing.T) {
		called := false
		err := s.ReadAudit(t.Context(), audit.Filter{Action: "entry.teleport"}, func(audit.Record) bool {
			called = true
			return true
		})
		if err == nil || called || !strings.HasPrefix(err.Error(), "filter action:") {
			t.Errorf("ReadAudit() with a filter that Check refuses = %v (called: %v), want its error", err, called)
		}
	})

	t.Run("the records are whole", func(t *testing.T) {
		var got []audit.Record
		if err := s.ReadAudit(t.Context(), audit.Filter{Action: "entry.publish"}, func(r audit.Record) bool {
			got = append(got, r)
			return true
		}); err != nil {
			t.Fatal(err)
		}
		want := entryRec(audit.EntryPublish, pageID, otherUser)
		if len(got) != 1 {
			t.Fatalf("records = %d, want 1", len(got))
		}
		r := got[0]
		if r.N != 3 || r.Prev == "" || !r.At.Equal(minute(2)) || r.Log != want.Log || r.Actor != want.Actor ||
			r.Action != want.Action || r.Target != want.Target {
			t.Errorf("record = %+v, want the one that was added with the number 3 and the time %v", r, minute(2))
		}
	})

	t.Run("it stops", func(t *testing.T) {
		n := 0
		stopAtThird := func(audit.Record) bool { n++; return n < 3 }
		if err := s.ReadAudit(t.Context(), audit.Filter{}, stopAtThird); err != nil || n != 3 {
			t.Errorf("ReadAudit() that stops after the third = %v after %d records, want nil after 3", err, n)
		}
		n = 0
		stopAtFirst := func(audit.Record) bool { n++; return false }
		if err := s.ReadAudit(t.Context(), audit.Filter{Log: audit.LoginLog}, stopAtFirst); err != nil || n != 1 {
			t.Errorf("ReadAudit() that stops at the first of the login history = %v after %d records, want nil after 1", err, n)
		}
	})

	t.Run("a reader", func(t *testing.T) {
		r, err := openLogReader(dir, options{})
		if err != nil {
			t.Fatalf("openLogReader() = %v", err)
		}
		t.Cleanup(func() { _ = r.Close() })
		if got := read(t, r, audit.Filter{}); !slices.Equal(got, all) {
			t.Errorf("ReadAudit() of the reader = %q, want %q", got, all)
		}
		heads, err := r.AuditHeads(t.Context())
		if want, _ := s.AuditHeads(t.Context()); err != nil || !slices.Equal(heads, want) || len(heads) != 2 {
			t.Errorf("AuditHeads() of the reader = %v, %v; want %v", heads, err, want)
		}
		if err := r.VerifyAudit(t.Context(), heads); err != nil {
			t.Errorf("VerifyAudit() of the reader = %v", err)
		}
		// What the writer adds after, the reader reads in its next call.
		update(t, s, func(tx *Tx) error { return tx.Record(loginRecord(audit.Logout, "x")) })
		want := []string{all[2], all[6], "login 3 logout"}
		if got := read(t, r, audit.Filter{Log: audit.LoginLog}); !slices.Equal(got, want) {
			t.Errorf("ReadAudit() of the reader after the writer has added a record = %q, want %q", got, want)
		}
		if got, err := r.AuditHeads(t.Context()); err != nil || len(got) != 2 || got[0].N != 3 {
			t.Errorf("AuditHeads() of the reader after the writer has added a record = %v, %v", got, err)
		}
		if err := r.Update(t.Context(), func(tx *Tx) error { return tx.Record(eventRecord("x")) }); err == nil ||
			err.Error() != "read-only transaction" {
			t.Errorf("Update() of the reader = %v, want read-only transaction", err)
		}
	})

	t.Run("a canceled context", func(t *testing.T) {
		canceled, cancel := context.WithCancel(t.Context())
		cancel()
		all := func(audit.Record) bool { return true }
		if err := s.ReadAudit(canceled, audit.Filter{}, all); !errors.Is(err, context.Canceled) {
			t.Errorf("ReadAudit() = %v, want context.Canceled", err)
		}
		if _, err := s.AuditHeads(canceled); !errors.Is(err, context.Canceled) {
			t.Errorf("AuditHeads() = %v, want context.Canceled", err)
		}
		if err := s.VerifyAudit(canceled, nil); !errors.Is(err, context.Canceled) {
			t.Errorf("VerifyAudit() = %v, want context.Canceled", err)
		}
	})

	t.Run("an event that is no record", func(t *testing.T) {
		next := nextEvent(t, s)
		rawUpdate(t, s, func(tx *logdb.Tx) error { return tx.AppendEvent([]byte("not a record")) })
		n := 0
		err := s.ReadAudit(t.Context(), audit.Filter{}, func(audit.Record) bool { n++; return true })
		want := fmt.Sprintf("audit event %d: not a record of the audit log", next)
		if !errors.Is(err, audit.ErrBroken) || err == nil || err.Error() != want || n != 9 {
			t.Errorf("ReadAudit() = %v after %d records, want %q that wraps audit.ErrBroken after 9", err, n, want)
		}
	})
}

// TestRecordEachStore checks the records in the model and in the daemon backend.
func TestRecordEachStore(t *testing.T) {
	eachStore(t, func(t *testing.T, s *Store) {
		before := allRecords(t, s)
		var activity, login uint64
		for _, r := range before {
			if r.Log == audit.ActivityLog {
				activity = r.N
			}
		}
		update(t, s, func(tx *Tx) error {
			return errors.Join(tx.Record(eventRecord("a")), tx.Record(loginRecord(audit.Login, "x")),
				tx.Record(eventRecord("b")))
		})
		update(t, s, func(tx *Tx) error { return tx.Record(loginRecord(audit.Logout, "x")) })
		// An Update that fails leaves no record and no head.
		errTest := errors.New("test")
		if err := s.Update(t.Context(), func(tx *Tx) error {
			return errors.Join(tx.Record(eventRecord("lost")), tx.Record(loginRecord(audit.Login, "lost")), errTest)
		}); !errors.Is(err, errTest) {
			t.Errorf("Update() = %v, want the error of f", err)
		}
		got := allRecords(t, s)[len(before):]
		want := []string{
			fmt.Sprintf("activity %d store.write a", activity+1), fmt.Sprintf("login %d login ", login+1),
			fmt.Sprintf("activity %d store.write b", activity+2), fmt.Sprintf("login %d logout ", login+2),
		}
		if lines := recordLines(got); !slices.Equal(lines, want) {
			t.Errorf("the records = %q, want %q", lines, want)
		}
		heads, err := s.AuditHeads(t.Context())
		if err != nil || len(heads) != 2 || heads[0].N != login+2 || heads[1].N != activity+2 {
			t.Errorf("AuditHeads() = %v, %v; want the numbers %d and %d", heads, err, login+2, activity+2)
		}
		if err := s.VerifyAudit(t.Context(), heads); err != nil {
			t.Errorf("VerifyAudit() = %v", err)
		}
		if got := len(allRecords(t, s)); got != len(before)+4 {
			t.Errorf("the records = %d, want %d", got, len(before)+4)
		}
	})
}

// TestAuditHeads checks the heads of the two logs.
func TestAuditHeads(t *testing.T) {
	s, _ := newLogStore(t, logdb.Options{})
	// The activity log has the record store.create; the login history has none.
	if h, ok := headOf(t, s, audit.LoginLog); ok {
		t.Errorf("the head of the login history = %+v, want none", h)
	}
	update(t, s, func(tx *Tx) error { return tx.Record(loginRecord(audit.Login, "a")) })
	events := rawEvents(t, s)
	heads, err := s.AuditHeads(t.Context())
	want := []audit.Head{
		{Log: audit.LoginLog, N: 1, Hash: sha256.Sum256(events[1].Data)},
		{Log: audit.ActivityLog, N: 1, Hash: sha256.Sum256(events[0].Data)},
	}
	if err != nil || !slices.Equal(heads, want) {
		t.Errorf("AuditHeads() = %v, %v; want %v", heads, err, want)
	}
	if got := heads[0].String(); got != fmt.Sprintf("audit head login 1 sha256:%x", sha256.Sum256(events[1].Data)) {
		t.Errorf("the line of the head = %q", got)
	}
	// A head is the one that ParseHead reads.
	for _, h := range heads {
		if got, err := audit.ParseHead("journal: " + h.String()); err != nil || got != h {
			t.Errorf("ParseHead(%q) = %+v, %v; want %+v", h.String(), got, err, h)
		}
	}
}

func TestAuditHeadInvalid(t *testing.T) {
	// A head that cannot be read is an error.
	for name, value := range map[string][]byte{
		"empty": {}, "without the hash": {1}, "a hash that is short": append([]byte{1}, make([]byte, 31)...),
		"a byte after the hash": append([]byte{1}, make([]byte, 33)...),
		"the number 0":          append([]byte{0}, make([]byte, 32)...),
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := newLogStore(t, logdb.Options{})
			rawUpdate(t, s, func(tx *logdb.Tx) error { return tx.Put(tableMeta, []byte(metaActivityLog), value) })
			const want = `meta "activityLog": invalid value`
			if _, err := s.AuditHeads(t.Context()); err == nil || err.Error() != want {
				t.Errorf("AuditHeads() = %v, want %q", err, want)
			}
			err := s.Update(t.Context(), func(tx *Tx) error { return tx.Record(eventRecord("x")) })
			if err == nil || err.Error() != want {
				t.Errorf("Record() = %v, want %q", err, want)
			}
			if err := s.VerifyAudit(t.Context(), nil); err == nil || err.Error() != want {
				t.Errorf("VerifyAudit() = %v, want %q", err, want)
			}
		})
	}
}

// toSchema5 makes the store in dir, which s has open, one of the table schema 5: it has no audit log, as the program
// before the schema 6 left it. s is closed.
func toSchema5(t *testing.T, s *Store, dir string) {
	t.Helper()
	rawUpdate(t, s, func(tx *logdb.Tx) error { return tx.Put(tableMeta, []byte(metaSchema), []byte{5}) })
	if err := s.Close(); err != nil {
		t.Fatalf("Close() = %v", err)
	}
	dropAudit(t, dir)
}

// dropHeads is the Value of a rewrite that removes the heads of the audit logs from meta, and the table heads.
func dropHeads(table uint32, key, value []byte) ([]byte, bool) {
	inMeta := table == tableMeta && (string(key) == metaLoginLog || string(key) == metaActivityLog)
	return value, !inMeta && table != tableHeads
}

// dropAuditRewrite is the rewrite that removes the audit events and the heads from a store.
func dropAuditRewrite() logdb.Rewrite {
	return logdb.Rewrite{Event: func(logdb.Event) ([]byte, bool) { return nil, false }, Value: dropHeads}
}

// dropAudit removes the audit events and the heads from the store in dir, which no process has open.
func dropAudit(t *testing.T, dir string) {
	t.Helper()
	rewriteEngine(t, dir, dropAuditRewrite())
}

func TestNoAuditLog(t *testing.T) {
	s, dir := newLogStore(t, logdb.Options{})
	putWithRevision(t, s)
	toSchema5(t, s, dir)
	r, err := openLogReader(dir, options{})
	if err != nil {
		t.Fatalf("openLogReader() of a store of the schema 5 = %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	if got := len(rawEvents(t, r)); got != 0 {
		t.Fatalf("the store of the schema 5 has %d events, want none", got)
	}
	called := false
	errs := map[string]error{
		"ReadAudit":   r.ReadAudit(t.Context(), audit.Filter{}, func(audit.Record) bool { called = true; return true }),
		"VerifyAudit": r.VerifyAudit(t.Context(), nil),
	}
	_, errs["AuditHeads"] = r.AuditHeads(t.Context())
	for name, err := range errs {
		if !errors.Is(err, ErrNoAuditLog) {
			t.Errorf("%s() of a reader of the table schema 5 = %v, want ErrNoAuditLog", name, err)
		}
	}
	const want = "the store has a table schema before 6, which has no audit log; open it as its writer once to upgrade it"
	if ErrNoAuditLog.Error() != want {
		t.Errorf("ErrNoAuditLog = %q, want %q", ErrNoAuditLog, want)
	}
	if called {
		t.Errorf("ReadAudit() has called its function")
	}

	// Its writer upgrades it, and the reader that was opened first reads the audit log then.
	w := reopenLog(t, dir, logdb.Options{})
	if got := recordLines(allRecords(t, w)); !slices.Equal(got, []string{"activity 1 store.upgrade "}) {
		t.Errorf("the records after the upgrade = %q, want store.upgrade", got)
	}
	if got := recordLines(allRecords(t, r)); !slices.Equal(got, []string{"activity 1 store.upgrade "}) {
		t.Errorf("the records of the reader after the upgrade = %q, want store.upgrade", got)
	}
	if err := w.VerifyAudit(t.Context(), nil); err != nil {
		t.Errorf("VerifyAudit() after the upgrade = %v", err)
	}
}

// TestUpgradeTrialEvent checks that the upgrade of a store of the table schema 5 does not look at the audit events that
// it may have, which a trial before the schema 6 wrote (a store in use has none): they are no records, and VerifyAudit
// and ReadAudit find them.
func TestUpgradeTrialEvent(t *testing.T) {
	s, dir := newLogStore(t, logdb.Options{})
	rawUpdate(t, s, func(tx *logdb.Tx) error { return tx.Put(tableMeta, []byte(metaSchema), []byte{5}) })
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	rewriteEngine(t, dir, logdb.Rewrite{
		Event: func(e logdb.Event) ([]byte, bool) {
			if dbschema.IsDaemonEvent(e.Data) {
				return e.Data, true
			}
			return []byte("pair 1"), true
		},
		Value: dropHeads,
	})

	w := reopenLog(t, dir, logdb.Options{})
	events := rawEvents(t, w)
	const upgrade = `{"log":"activity","n":1,"at":"2026-11-03T08:00:00.12Z","actor":"system","action":"store.upgrade",` +
		`"detail":{"from":"5","to":"11"}}`
	if len(events) != 2 || string(events[0].Data) != "pair 1" || string(events[1].Data) != upgrade {
		t.Fatalf("the events after the upgrade = %d, want the trial event and the record store.upgrade", len(events))
	}
	const want = "audit event 1: not a record of the audit log"
	err := w.ReadAudit(t.Context(), audit.Filter{}, func(audit.Record) bool { return true })
	if !errors.Is(err, audit.ErrBroken) || err == nil || err.Error() != want {
		t.Errorf("ReadAudit() = %v, want %q that wraps audit.ErrBroken", err, want)
	}
	if err := w.VerifyAudit(t.Context(), nil); !errors.Is(err, audit.ErrBroken) || err == nil || err.Error() != want {
		t.Errorf("VerifyAudit() = %v, want %q that wraps audit.ErrBroken", err, want)
	}
	// The records go on from the record of the upgrade.
	update(t, w, func(tx *Tx) error { return tx.Record(eventRecord("after")) })
	if h, ok := headOf(t, w, audit.ActivityLog); !ok || h.N != 2 {
		t.Errorf("the head of the activity log = %+v, %v; want the record 2", h, ok)
	}
}

// openReaderOf opens the store in dir as a reader, for the end of the test.
func openReaderOf(t *testing.T, dir string) *Store {
	t.Helper()
	r, err := openLogReader(dir, options{})
	if err != nil {
		t.Fatalf("openLogReader() = %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

// appendRawEvents appends events to the engine of s, in one commit, past the store, as the daemon adds its marks.
func appendRawEvents(t *testing.T, s *Store, events ...[]byte) {
	t.Helper()
	rawUpdate(t, s, func(tx *logdb.Tx) error {
		for _, e := range events {
			if err := tx.AppendEvent(e); err != nil {
				return err
			}
		}
		return nil
	})
}

// testMark is the mark of the second after testTime.
func testMark(second int) []byte {
	return dbschema.AppendCommitMark(nil, testTime.Add(time.Duration(second)*time.Second))
}

// markedStore makes a store whose events are 1 a mark, 2 store.create (activity 1), 3 a mark, 4 activity 2, 5 login 1,
// 6, 7 and 8 marks, 9 activity 3, and 10 and 11 marks. The daemon has added the marks 1 (after store.create, before the
// swap below), 6 and 10, one after each commit, and the others are those of appendRawEvents. It returns it with its data
// directory and its heads.
func markedStore(t *testing.T) (s *Store, dir string, heads []audit.Head) {
	t.Helper()
	s, dir = newLogStore(t, logdb.Options{})
	appendRawEvents(t, s, testMark(1))
	update(t, s, func(tx *Tx) error {
		return errors.Join(tx.Record(eventRecord("a")), tx.Record(loginRecord(audit.Login, "x")))
	})
	appendRawEvents(t, s, testMark(2), testMark(3))
	update(t, s, func(tx *Tx) error { return tx.Record(eventRecord("b")) })
	appendRawEvents(t, s, testMark(4))
	heads, err := s.AuditHeads(t.Context())
	if err != nil || len(heads) != 2 {
		t.Fatalf("AuditHeads() = %v, %v", heads, err)
	}
	// The engine has the mark where store.create was, and store.create after it: that changes places with the mark that
	// was the second event, so that a mark is the first event and the last.
	events := allEvents(t, s)
	if len(events) != 11 {
		t.Fatalf("the events = %d, want 11", len(events))
	}
	s = closeAndRewrite(t, s, dir, rewriteEvents(map[uint64][]byte{1: events[1].Data, 2: events[0].Data}, nil, nil))
	got := allEvents(t, s)
	for i, mark := range []bool{true, false, true, false, false, true, true, true, false, true, true} {
		if dbschema.IsDaemonEvent(got[i].Data) != mark {
			t.Fatalf("the event %d is a mark: %v, want %v", i+1, !mark, mark)
		}
	}
	return s, dir, heads
}

// TestMarksAreSkipped checks that the marks that the daemon adds to the events (dbschema.AppendCommitMark) are no records of
// the audit log: ReadAudit passes none of them to its function, VerifyAudit goes past them, and the numbers of the
// events in its errors are those of the engine, which count them. An event of the daemon that is not a mark is broken.
func TestMarksAreSkipped(t *testing.T) {
	t.Run("marks between the records", func(t *testing.T) {
		s, dir, heads := markedStore(t)
		want := []string{"activity 1 store.create ", "activity 2 store.write a", "login 1 login ", "activity 3 store.write b"}
		for who, st := range map[string]*Store{"the writer": s, "a reader": openReaderOf(t, dir)} {
			if got := recordLines(allRecords(t, st)); !slices.Equal(got, want) {
				t.Errorf("ReadAudit() of %s = %q, want %q: the records, and no mark", who, got, want)
			}
			for _, anchors := range [][]audit.Head{nil, heads} {
				if err := st.VerifyAudit(t.Context(), anchors); err != nil {
					t.Errorf("VerifyAudit(%d anchors) of %s = %v", len(anchors), who, err)
				}
			}
			if got, err := st.AuditHeads(t.Context()); err != nil || !slices.Equal(got, heads) {
				t.Errorf("AuditHeads() of %s = %v, %v; want %v", who, got, err, heads)
			}
			// A function that stops, and a filter, as without marks.
			n := 0
			stopAtSecond := func(audit.Record) bool { n++; return n < 2 }
			if err := st.ReadAudit(t.Context(), audit.Filter{}, stopAtSecond); err != nil || n != 2 {
				t.Errorf("ReadAudit() that stops after the second record of %s = %v after %d records", who, err, n)
			}
			if got := recordLines(readFiltered(t, st, audit.Filter{Log: audit.LoginLog})); !slices.Equal(got, want[2:3]) {
				t.Errorf("ReadAudit() of the login history of %s = %q, want %q", who, got, want[2:3])
			}
		}
	})

	// The numbers of the events in an error count the marks: the record 3 of the activity log is the event 9, and a
	// change of the record 2, the event 4, makes the prev of the record 3 wrong.
	for _, tt := range []struct {
		name   string
		number uint64 // of the record of the activity log that changes
		old    string
		want   string // with the %d of the event of the record 3
	}{
		{"the last record of a log changed", 3, `"event":"b"`,
			`audit log "activity": record 3 (event %d): its hash is not that of the head in the table`},
		{"a record before it changed", 2, `"event":"a"`,
			`audit log "activity": record 3 (event %d): prev is not the hash of record 2`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, dir, _ := markedStore(t)
			number := eventOf(t, s, audit.ActivityLog, tt.number)
			var old []byte
			for _, e := range allEvents(t, s) {
				if e.Number == number {
					old = e.Data
				}
			}
			want := fmt.Sprintf(tt.want, eventOf(t, s, audit.ActivityLog, 3))
			data := replaced(t, old, tt.old, `"event":"X"`)
			s = closeAndRewrite(t, s, dir, rewriteEvents(map[uint64][]byte{number: data}, nil, nil))
			for who, st := range map[string]*Store{"the writer": s, "a reader": openReaderOf(t, dir)} {
				err := st.VerifyAudit(t.Context(), nil)
				if err == nil || err.Error() != want || !errors.Is(err, audit.ErrBroken) {
					t.Errorf("VerifyAudit() of %s = %v, want %q that wraps audit.ErrBroken", who, err, want)
				}
			}
		})
	}

	// An event of the daemon that is not a mark, after a mark and a record, and the marks of the commits.
	withNanos := func(nanos uint32) []byte {
		b := testMark(1)
		binary.BigEndian.PutUint32(b[10:], nanos)
		return b
	}
	for _, tt := range []struct {
		name string
		data []byte
	}{
		{"a kind that is not known", []byte{0x00, 0x02}},
		{"the first byte alone", []byte{0x00}},
		{"a mark of the kind 0", append([]byte{0x00, 0x00}, testMark(1)[2:]...)},
		{"13 bytes after 0x00 0x01", testMark(1)[:13]},
		{"15 bytes after 0x00 0x01", append(testMark(1), 0)},
		{"nanoseconds of 1e9", withNanos(1e9)},
		{"nanoseconds of 2^32-1", withNanos(1<<32 - 1)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, dir := newLogStore(t, logdb.Options{})
			appendRawEvents(t, s, testMark(1))
			update(t, s, func(tx *Tx) error { return tx.Record(eventRecord("a")) })
			want := fmt.Sprintf("audit event %d: not a record of the audit log", nextEvent(t, s))
			appendRawEvents(t, s, tt.data)
			for who, st := range map[string]*Store{"the writer": s, "a reader": openReaderOf(t, dir)} {
				n := 0
				err := st.ReadAudit(t.Context(), audit.Filter{}, func(audit.Record) bool { n++; return true })
				if err == nil || err.Error() != want || !errors.Is(err, audit.ErrBroken) || n != 2 {
					t.Errorf("ReadAudit() of %s = %v after %d records, want %q that wraps audit.ErrBroken after 2", who, err, n,
						want)
				}
				if err := st.VerifyAudit(t.Context(), nil); err == nil || err.Error() != want || !errors.Is(err, audit.ErrBroken) {
					t.Errorf("VerifyAudit() of %s = %v, want %q that wraps audit.ErrBroken", who, err, want)
				}
			}
		})
	}

	// The marks that the daemon adds to the commits of a store: one valid mark, after the records, in each commit.
	t.Run("the marks of the daemon", func(t *testing.T) {
		s, dir := newLogStore(t, logdb.Options{})
		update(t, s, func(tx *Tx) error {
			return errors.Join(tx.Record(eventRecord("a")), tx.Record(loginRecord(audit.Login, "x")))
		})
		update(t, s, func(tx *Tx) error { return tx.Record(eventRecord("b")) })
		update(t, s, putDoc(content.RefEntry, entryID, docJSON(content.RefEntry, entryID)))
		events := allEvents(t, s)
		// store.create, a, login x, b and the record of the Put, and a mark at the end of each of the four commits.
		var records, marks []uint64
		for i, e := range events {
			if _, ok := dbschema.ParseCommitMark(e.Data); ok {
				marks = append(marks, e.Seq)
				if i == 0 || events[i-1].Seq != e.Seq || dbschema.IsDaemonEvent(events[i-1].Data) {
					t.Errorf("the mark %d is not after a record of its commit: %+v", i+1, events)
				}
				if i+1 < len(events) && events[i+1].Seq == e.Seq {
					t.Errorf("the mark %d is not the last event of its commit: %+v", i+1, events)
				}
				continue
			}
			if dbschema.IsDaemonEvent(e.Data) {
				t.Errorf("the event %d is of the daemon, and no mark: %q", i+1, e.Data)
			}
			records = append(records, e.Seq)
		}
		if !slices.Equal(marks, []uint64{1, 2, 3, 4}) || !slices.Equal(records, []uint64{1, 2, 2, 3, 4}) {
			t.Errorf("the commits of the marks are %v and those of the records %v, want 1 to 4 and 1, 2, 2, 3, 4", marks, records)
		}
		want := []string{"activity 1 store.create ", "activity 2 store.write a", "login 1 login ", "activity 3 store.write b",
			"activity 4 store.write "}
		for who, st := range map[string]*Store{"the writer": s, "a reader": openReaderOf(t, dir)} {
			if got := recordLines(allRecords(t, st)); !slices.Equal(got, want) {
				t.Errorf("ReadAudit() of %s = %q, want %q: the records, and no mark", who, got, want)
			}
			if err := st.VerifyAudit(t.Context(), nil); err != nil {
				t.Errorf("VerifyAudit() of %s = %v", who, err)
			}
		}
	})

	// A mark of any time is a mark: the seconds are not looked at.
	t.Run("marks of any time", func(t *testing.T) {
		s, dir := newLogStore(t, logdb.Options{})
		appendRawEvents(t, s, dbschema.AppendCommitMark(nil, time.Unix(0, 0)), dbschema.AppendCommitMark(nil, time.Unix(1<<40, 999999999)),
			dbschema.AppendCommitMark(nil, time.Unix(-5, 1)))
		for who, st := range map[string]*Store{"the writer": s, "a reader": openReaderOf(t, dir)} {
			if got := recordLines(allRecords(t, st)); !slices.Equal(got, []string{"activity 1 store.create "}) {
				t.Errorf("ReadAudit() of %s = %q, want store.create", who, got)
			}
			if err := st.VerifyAudit(t.Context(), nil); err != nil {
				t.Errorf("VerifyAudit() of %s = %v", who, err)
			}
		}
	})
}

// readFiltered returns the records of s that f selects.
func readFiltered(t *testing.T, s *Store, f audit.Filter) []audit.Record {
	t.Helper()
	var got []audit.Record
	if err := s.ReadAudit(t.Context(), f, func(r audit.Record) bool {
		got = append(got, r)
		return true
	}); err != nil {
		t.Fatalf("ReadAudit(%+v) = %v", f, err)
	}
	return got
}

// headRows returns the rows that the table heads must have for heads: the line of each, by the name of its log, in the
// order of the keys.
func headRows(heads []audit.Head) [][2]string {
	var rows [][2]string
	for _, h := range heads {
		rows = append(rows, [2]string{string(h.Log), fmt.Sprintf("audit head %s %d sha256:%x", h.Log, h.N, h.Hash)})
	}
	slices.SortFunc(rows, func(a, b [2]string) int { return strings.Compare(a[0], b[0]) })
	return rows
}

// storeHeadRows returns the rows that the table heads of s must have for its heads.
func storeHeadRows(t *testing.T, s *Store) [][2]string {
	t.Helper()
	heads, err := s.AuditHeads(t.Context())
	if err != nil {
		t.Fatalf("AuditHeads() = %v", err)
	}
	return headRows(heads)
}

// TestHeadsRows checks the table heads: each record puts the line of its head there, in the Update of the record and
// without a change that Changed tells of, and VerifyAudit finds a row that is not the line of the head in meta.
func TestHeadsRows(t *testing.T) {
	t.Run("the records", func(t *testing.T) {
		s, _ := newLogStore(t, logdb.Options{})
		// A new store has the row of the activity log, and none of the login history, which has no record.
		if got, want := rawTable(t, s, tableHeads), storeHeadRows(t, s); len(want) != 1 || want[0][0] != "activity" ||
			!slices.Equal(got, want) {
			t.Errorf("heads of a new store = %q, want %q: the row of the activity log", got, want)
		}

		// An Update that only records does not change, and puts the rows with the records, in both logs.
		changed := true
		if err := s.Update(t.Context(), func(tx *Tx) error {
			if err := errors.Join(tx.Record(eventRecord("a")), tx.Record(loginRecord(audit.Login, "x"))); err != nil {
				return err
			}
			changed = tx.Changed()
			return nil
		}); err != nil || changed {
			t.Fatalf("Update() that only records = %v, Changed() = %v; want nil and false", err, changed)
		}
		want := storeHeadRows(t, s)
		if got := rawTable(t, s, tableHeads); len(want) != 2 || want[0][0] != "activity" || want[1][0] != "login" ||
			!slices.Equal(got, want) {
			t.Errorf("heads after the records = %q, want %q: a row of each log", got, want)
		}

		// The rows are written in the Update of the record: one that fails leaves them as they were.
		errTest := errors.New("test")
		if err := s.Update(t.Context(), func(tx *Tx) error {
			return errors.Join(tx.Record(eventRecord("lost")), tx.Record(loginRecord(audit.Logout, "lost")), errTest)
		}); !errors.Is(err, errTest) {
			t.Fatalf("Update() = %v, want the error of f", err)
		}
		if got := rawTable(t, s, tableHeads); !slices.Equal(got, want) {
			t.Errorf("heads after an Update that fails = %q, want %q", got, want)
		}

		// Each record moves the row of its log only.
		update(t, s, func(tx *Tx) error { return tx.Record(loginRecord(audit.Logout, "x")) })
		got := rawTable(t, s, tableHeads)
		if got[0] != want[0] || got[1] == want[1] || !slices.Equal(got, storeHeadRows(t, s)) {
			t.Errorf("heads after a record of the login history = %q, was %q: only the row of the login history changes", got,
				want)
		}
		update(t, s, func(tx *Tx) error { return tx.Record(eventRecord("b")) })
		after := rawTable(t, s, tableHeads)
		if after[0] == got[0] || after[1] != got[1] || !slices.Equal(after, storeHeadRows(t, s)) {
			t.Errorf("heads after a record of the activity log = %q, was %q: only the row of the activity log changes", after,
				got)
		}
	})

	// Another line, a missing row, and a row of a log that has no record.
	const broken = `the row of the head for the export is not the head in the table`
	for _, tt := range []struct {
		name    string
		fresh   bool // a store with no record of the login history, and the 1st and the 2nd of the activity log
		change  func(tx *logdb.Tx, rows map[string]string, older string) error
		wantLog audit.Log
	}{
		{"a line of an older head", false, func(tx *logdb.Tx, _ map[string]string, older string) error {
			return tx.Put(tableHeads, []byte("activity"), []byte(older))
		}, audit.ActivityLog},
		{"a line with a character more", false, func(tx *logdb.Tx, rows map[string]string, _ string) error {
			return tx.Put(tableHeads, []byte("login"), []byte(rows["login"]+" "))
		}, audit.LoginLog},
		{"a line of the other log", false, func(tx *logdb.Tx, rows map[string]string, _ string) error {
			return tx.Put(tableHeads, []byte("login"), []byte(rows["activity"]))
		}, audit.LoginLog},
		{"an empty line", false, func(tx *logdb.Tx, _ map[string]string, _ string) error {
			return tx.Put(tableHeads, []byte("activity"), []byte{})
		}, audit.ActivityLog},
		{"the row of the activity log deleted", false, func(tx *logdb.Tx, _ map[string]string, _ string) error {
			return tx.Delete(tableHeads, []byte("activity"))
		}, audit.ActivityLog},
		{"the row of the login history deleted", false, func(tx *logdb.Tx, _ map[string]string, _ string) error {
			return tx.Delete(tableHeads, []byte("login"))
		}, audit.LoginLog},
		{"both rows deleted", false, func(tx *logdb.Tx, _ map[string]string, _ string) error {
			return errors.Join(tx.Delete(tableHeads, []byte("login")), tx.Delete(tableHeads, []byte("activity")))
		}, audit.LoginLog},
		{"a row of the login history that has no record", true, func(tx *logdb.Tx, _ map[string]string, _ string) error {
			h := audit.Head{Log: audit.LoginLog, N: 1, Hash: sha256.Sum256([]byte("x"))}
			return tx.Put(tableHeads, []byte("login"), []byte(h.String()))
		}, audit.LoginLog},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var s *Store
			var dir string
			var heads []audit.Head
			if tt.fresh {
				s, dir = newLogStore(t, logdb.Options{})
				update(t, s, func(tx *Tx) error { return tx.Record(eventRecord("a")) })
				heads, _ = s.AuditHeads(t.Context())
			} else {
				s, dir, heads = auditFixture(t)
			}
			events := rawEvents(t, s)
			// The line of an older head of the activity log, a record that the store had.
			last := heads[len(heads)-1] // the head of the activity log
			older := audit.Head{Log: audit.ActivityLog, N: last.N - 1, Hash: sha256.Sum256(events[0].Data)}.String()
			if got, want := rawTable(t, s, tableHeads), storeHeadRows(t, s); !slices.Equal(got, want) {
				t.Fatalf("heads before the change = %q, want %q", got, want)
			}
			rows := map[string]string{}
			for _, kv := range rawTable(t, s, tableHeads) {
				rows[kv[0]] = kv[1]
			}
			rawUpdate(t, s, func(tx *logdb.Tx) error { return tt.change(tx, rows, older) })
			wantErr := fmt.Sprintf("audit log %q: %s", tt.wantLog, broken)
			for who, v := range map[string]*Store{"the writer": s, "a reader": openReaderOf(t, dir)} {
				for _, anchors := range [][]audit.Head{nil, heads} {
					err := v.VerifyAudit(t.Context(), anchors)
					if err == nil || err.Error() != wantErr || !errors.Is(err, audit.ErrBroken) {
						t.Errorf("VerifyAudit(%d anchors) of %s = %v, want %q that wraps audit.ErrBroken", len(anchors), who, err,
							wantErr)
					}
				}
				// What ReadAudit and AuditHeads read is not what is wrong.
				if got, err := v.AuditHeads(t.Context()); err != nil || !slices.Equal(got, heads) {
					t.Errorf("AuditHeads() of %s = %v, %v; want %v", who, got, err, heads)
				}
				if err := v.ReadAudit(t.Context(), audit.Filter{}, func(audit.Record) bool { return true }); err != nil {
					t.Errorf("ReadAudit() of %s = %v", who, err)
				}
			}
		})
	}

	// The chain and the head in meta are checked first: an error of them is the one that VerifyAudit reports.
	t.Run("the head in meta is wrong too", func(t *testing.T) {
		s, _, heads := auditFixture(t)
		h := heads[1]
		h.N = 5
		rawUpdate(t, s, func(tx *logdb.Tx) error { return tx.Put(tableMeta, []byte(metaActivityLog), headValue(h)) })
		want := renumber(rawEvents(t, s), `audit log "activity": the head in the table is record 5, but the last record is record 6 (event 8)`)
		if err := s.VerifyAudit(t.Context(), nil); err == nil || err.Error() != want {
			t.Errorf("VerifyAudit() = %v, want %q", err, want)
		}
	})

	// A store of the table schema 6, which a reader opens, has no rows, and is verified as it was: the rows are not
	// looked at, so that a store of the schema 6 with rows that are wrong passes as well.
	t.Run("a reader of the schema 6", func(t *testing.T) {
		s, dir, heads := auditFixture(t)
		rawUpdate(t, s, func(tx *logdb.Tx) error {
			return errors.Join(tx.Delete(tableHeads, []byte("login")), tx.Delete(tableHeads, []byte("activity")),
				tx.Put(tableMeta, []byte(metaSchema), []byte{6}))
		})
		if got := rawTable(t, s, tableHeads); len(got) != 0 {
			t.Fatalf("heads of a store of the schema 6 = %q, want none", got)
		}
		r := openReaderOf(t, dir)
		check := func(when string) {
			t.Helper()
			for _, anchors := range [][]audit.Head{nil, heads} {
				if err := r.VerifyAudit(t.Context(), anchors); err != nil {
					t.Errorf("VerifyAudit(%d anchors) of a reader of the schema 6 %s = %v", len(anchors), when, err)
				}
			}
			if got, err := r.AuditHeads(t.Context()); err != nil || !slices.Equal(got, heads) {
				t.Errorf("AuditHeads() of a reader of the schema 6 %s = %v, %v; want %v", when, got, err, heads)
			}
			if got := len(allRecords(t, r)); got != 9 {
				t.Errorf("ReadAudit() of a reader of the schema 6 %s reads %d records, want 9", when, got)
			}
		}
		check("without rows")
		rawUpdate(t, s, func(tx *logdb.Tx) error { return tx.Put(tableHeads, []byte("activity"), []byte("junk")) })
		check("with a row that is wrong")
	})
}

// auditFixture makes a store with 6 records of the activity log and 3 of the login history, interleaved, and returns it
// with its data directory and its heads, which stand for the heads that were written outside it. The events are 1
// store.create (activity 1), 2 event 0 (activity 2), 3 a failure (login 1), 4 event 1 (activity 3), 5 event 2
// (activity 4), 6 a failure (login 2), 7 event 3 (activity 5), 8 event 4 (activity 6) and 9 a failure (login 3).
func auditFixture(t *testing.T) (s *Store, dir string, heads []audit.Head) {
	t.Helper()
	s, dir = newLogStore(t, logdb.Options{})
	for i := range 5 {
		s.now = func() time.Time { return testTime.Add(time.Duration(i) * time.Second) }
		update(t, s, func(tx *Tx) error {
			if err := tx.Record(eventRecord(fmt.Sprint(i))); err != nil {
				return err
			}
			if i%2 == 0 {
				return tx.Record(loginRecord(audit.LoginFailure, fmt.Sprint(i)))
			}
			return nil
		})
	}
	heads, err := s.AuditHeads(t.Context())
	if err != nil || len(heads) != 2 || heads[0].N != 3 || heads[1].N != 6 {
		t.Fatalf("AuditHeads() = %v, %v", heads, err)
	}
	if err := s.VerifyAudit(t.Context(), heads); err != nil {
		t.Fatalf("VerifyAudit() of the store before the changes = %v", err)
	}
	return s, dir, heads
}

// headValue is the value of the head h in meta.
func headValue(h audit.Head) []byte {
	return append(binary.AppendUvarint(nil, h.N), h.Hash[:]...)
}

// replaced returns data with the first old in it replaced by new, which must be there.
func replaced(t *testing.T, data []byte, old, new string) []byte {
	t.Helper()
	s := string(data)
	if !strings.Contains(s, old) {
		t.Fatalf("%q is not in %s", old, s)
	}
	return []byte(strings.Replace(s, old, new, 1))
}

// rewriteEvents is the rewrite that replaces the data of the events replace, by their numbers, drops those of drop, and
// sets the heads in meta, and their lines in the table heads, to heads (a log without a head loses them; the other
// logs keep theirs): a rewrite of the records that also makes everything that the store keeps of the heads agree.
func rewriteEvents(replace map[uint64][]byte, drop []uint64, heads map[audit.Log]*audit.Head) logdb.Rewrite {
	return logdb.Rewrite{
		Event: func(e logdb.Event) ([]byte, bool) {
			if slices.Contains(drop, e.Number) {
				return nil, false
			}
			if data, ok := replace[e.Number]; ok {
				return data, true
			}
			return e.Data, true
		},
		Value: func(table uint32, key, value []byte) ([]byte, bool) {
			switch table {
			case tableMeta:
				for log, name := range metaHeads {
					if string(key) != name {
						continue
					}
					if h, ok := heads[log]; ok {
						if h == nil {
							return nil, false
						}
						return headValue(*h), true
					}
				}
			case tableHeads:
				if h, ok := heads[audit.Log(key)]; ok {
					if h == nil {
						return nil, false
					}
					return []byte(h.String()), true
				}
			}
			return value, true
		},
	}
}

// rewriteRecords is rewriteEvents with the records, and not the events, counted from 1 in the order of the log: a mark
// of the daemon is kept, and has no position, so that a test says "the third record" as it did when the log had none.
func rewriteRecords(replace map[uint64][]byte, drop []uint64, heads map[audit.Log]*audit.Head) logdb.Rewrite {
	r := rewriteEvents(nil, nil, heads)
	pos := uint64(0)
	r.Event = func(e logdb.Event) ([]byte, bool) {
		if dbschema.IsDaemonEvent(e.Data) {
			return e.Data, true
		}
		pos++
		if slices.Contains(drop, pos) {
			return nil, false
		}
		if data, ok := replace[pos]; ok {
			return data, true
		}
		return e.Data, true
	}
	return r
}

var eventNumber = regexp.MustCompile(`\(event ([0-9]+)\)|audit event ([0-9]+):`)

// renumber returns text, an error of the audit log whose numbers of events are those of a log that has no marks, with
// the numbers of events of the log of events, which are the records of a store, as the engine numbers them with the
// marks of the daemon in between.
func renumber(events []logdb.Event, text string) string {
	return eventNumber.ReplaceAllStringFunc(text, func(m string) string {
		sub := eventNumber.FindStringSubmatch(m)
		digits := sub[1] + sub[2]
		k, err := strconv.Atoi(digits)
		if err != nil || k < 1 || k > len(events) {
			return m
		}
		return strings.Replace(m, digits, strconv.FormatUint(events[k-1].Number, 10), 1)
	})
}

// nextEvent returns the number that the next event of s will have.
func nextEvent(t *testing.T, s *Store) uint64 {
	t.Helper()
	events := allEvents(t, s)
	if len(events) == 0 {
		return 1
	}
	return events[len(events)-1].Number + 1
}

// eventOf returns the number of the event of the record n of log in s.
func eventOf(t *testing.T, s *Store, log audit.Log, n uint64) uint64 {
	t.Helper()
	for _, e := range rawEvents(t, s) {
		if r, err := audit.Decode(e.Data); err == nil && r.Log == log && r.N == n {
			return e.Number
		}
	}
	t.Fatalf("no event of the record %d of the %s log", n, log)
	return 0
}

// rechain returns the events with the records of log from the number from on made again by change, as a chain that
// holds: each has the hash of the one before it, which is a new one after the first that change has made. It returns
// the head of log that goes with them. The keys of replace are the positions of the records, as rewriteRecords has them.
func rechain(t *testing.T, events []logdb.Event, log audit.Log, from uint64, change func(r *audit.Record)) (
	replace map[uint64][]byte, head audit.Head) {
	t.Helper()
	replace = map[uint64][]byte{}
	var prev *[sha256.Size]byte
	for i, e := range events {
		r, err := audit.Decode(e.Data)
		if err != nil {
			t.Fatal(err)
		}
		if r.Log != log {
			continue
		}
		data := e.Data
		if r.N >= from {
			change(&r)
			r.Prev = ""
			if prev != nil {
				r.Prev = hashText(prev[:])
			}
			if data, err = audit.Encode(r); err != nil {
				t.Fatal(err)
			}
			replace[uint64(i+1)] = data
		}
		sum := sha256.Sum256(data)
		prev, head = &sum, audit.Head{Log: log, N: r.N, Hash: sum}
	}
	return replace, head
}

func TestVerifyAudit(t *testing.T) {
	type fixture struct {
		events []logdb.Event
		heads  []audit.Head
	}
	const same = "same as without the heads"
	for _, tt := range []struct {
		name     string
		rewrite  func(t *testing.T, f fixture) logdb.Rewrite
		want     string // the error of VerifyAudit(nil); "" for none
		anchored string // the error of VerifyAudit(heads) with the heads before the rewrite; same, or "" for none
	}{
		{"a record changed", func(t *testing.T, f fixture) logdb.Rewrite {
			data := replaced(t, f.events[3].Data, `"event":"1"`, `"event":"X"`)
			return rewriteRecords(map[uint64][]byte{4: data}, nil, nil)
		}, `audit log "activity": record 4 (event 5): prev is not the hash of record 3`, same},
		{"the last record of a log changed", func(t *testing.T, f fixture) logdb.Rewrite {
			data := replaced(t, f.events[7].Data, `"event":"4"`, `"event":"Z"`)
			return rewriteRecords(map[uint64][]byte{8: data}, nil, nil)
		}, `audit log "activity": record 6 (event 8): its hash is not that of the head in the table`,
			`audit log "activity": record 6 (event 8): its hash is not that of the head kept outside the store`},
		{"the last record of the other log changed", func(t *testing.T, f fixture) logdb.Rewrite {
			data := replaced(t, f.events[8].Data, `"login":"4"`, `"login":"Z"`)
			return rewriteRecords(map[uint64][]byte{9: data}, nil, nil)
		}, `audit log "login": record 3 (event 9): its hash is not that of the head in the table`,
			`audit log "login": record 3 (event 9): its hash is not that of the head kept outside the store`},
		{"a record dropped", func(t *testing.T, f fixture) logdb.Rewrite {
			return rewriteRecords(nil, []uint64{4}, nil)
		}, `audit log "activity": record 4 (event 5): the number does not follow that of record 2`, same},
		{"a record dropped from the other log", func(t *testing.T, f fixture) logdb.Rewrite {
			return rewriteRecords(nil, []uint64{6}, nil)
		}, `audit log "login": record 3 (event 9): the number does not follow that of record 1`, same},
		{"the first record dropped", func(t *testing.T, f fixture) logdb.Rewrite {
			return rewriteRecords(nil, []uint64{1}, nil)
		}, `audit log "activity": record 2 (event 2): the first record of a log is number 1`, same},
		{"the last record dropped", func(t *testing.T, f fixture) logdb.Rewrite {
			return rewriteRecords(nil, []uint64{9}, nil)
		}, `audit log "login": the head in the table is record 3, but the last record is record 2 (event 6)`, same},
		{"records out of order", func(t *testing.T, f fixture) logdb.Rewrite {
			return rewriteRecords(map[uint64][]byte{4: f.events[4].Data, 5: f.events[3].Data}, nil, nil)
		}, `audit log "activity": record 4 (event 4): the number does not follow that of record 2`, same},
		{"a record twice", func(t *testing.T, f fixture) logdb.Rewrite {
			return rewriteRecords(map[uint64][]byte{5: f.events[3].Data}, nil, nil)
		}, `audit log "activity": record 3 (event 5): the number does not follow that of record 3`, same},
		{"the first record with a prev", func(t *testing.T, f fixture) logdb.Rewrite {
			r, err := audit.Decode(f.events[2].Data)
			if err != nil {
				t.Fatal(err)
			}
			r.Prev = "sha256:" + strings.Repeat("0", 64)
			data, err := audit.Encode(r)
			if err != nil {
				t.Fatal(err)
			}
			return rewriteRecords(map[uint64][]byte{3: data}, nil, nil)
		}, `audit log "login": record 1 (event 3): the first record has the hash of one before it`, same},
		{"the hash of the head changed", func(t *testing.T, f fixture) logdb.Rewrite {
			h := f.heads[1]
			h.Hash[0] ^= 1
			return rewriteRecords(nil, nil, map[audit.Log]*audit.Head{audit.ActivityLog: &h})
		}, `audit log "activity": record 6 (event 8): its hash is not that of the head in the table`, same},
		{"the number of the head changed", func(t *testing.T, f fixture) logdb.Rewrite {
			h := f.heads[1]
			h.N = 5
			return rewriteRecords(nil, nil, map[audit.Log]*audit.Head{audit.ActivityLog: &h})
		}, `audit log "activity": the head in the table is record 5, but the last record is record 6 (event 8)`, same},
		{"the number of the head raised", func(t *testing.T, f fixture) logdb.Rewrite {
			h := f.heads[0]
			h.N = 4
			return rewriteRecords(nil, nil, map[audit.Log]*audit.Head{audit.LoginLog: &h})
		}, `audit log "login": the head in the table is record 4, but the last record is record 3 (event 9)`, same},
		{"the head dropped", func(t *testing.T, f fixture) logdb.Rewrite {
			return rewriteRecords(nil, nil, map[audit.Log]*audit.Head{audit.ActivityLog: nil})
		}, `audit log "activity": the table has no head, but the log has records, the last of which is record 6 (event 8)`,
			same},
		{"the head of a log without records", func(t *testing.T, f fixture) logdb.Rewrite {
			return rewriteRecords(nil, []uint64{3, 6, 9}, nil)
		}, `audit log "login": the table has the head of record 3, but the log has no record`, same},
		{"an event that is no record", func(t *testing.T, f fixture) logdb.Rewrite {
			return rewriteRecords(map[uint64][]byte{5: []byte("junk")}, nil, nil)
		}, `audit event 5: not a record of the audit log`, same},
		{"an event with a JSON that is not a record", func(t *testing.T, f fixture) logdb.Rewrite {
			return rewriteRecords(map[uint64][]byte{5: []byte(`{"log":"activity","n":4}`)}, nil, nil)
		}, `audit event 5: not a record of the audit log`, same},
		{"the last record dropped with the head", func(t *testing.T, f fixture) logdb.Rewrite {
			h := audit.Head{Log: audit.ActivityLog, N: 5, Hash: sha256.Sum256(f.events[6].Data)}
			return rewriteRecords(nil, []uint64{8}, map[audit.Log]*audit.Head{audit.ActivityLog: &h})
		}, "", `audit log "activity": the head kept outside the store is record 6, but the log ends with record 5 (event 7)`},
		{"the records of a log dropped with the head", func(t *testing.T, f fixture) logdb.Rewrite {
			return rewriteRecords(nil, []uint64{3, 6, 9}, map[audit.Log]*audit.Head{audit.LoginLog: nil})
		}, "", `audit log "login": the head kept outside the store is record 3, but the log has no record`},
		{"the chain made again from a record on", func(t *testing.T, f fixture) logdb.Rewrite {
			replace, head := rechain(t, f.events, audit.ActivityLog, 3, func(r *audit.Record) {
				r.Detail = map[string]string{"event": "forged"}
			})
			return rewriteRecords(replace, nil, map[audit.Log]*audit.Head{audit.ActivityLog: &head})
		}, "", `audit log "activity": record 6 (event 8): its hash is not that of the head kept outside the store`},
		{"the chain made again from the first", func(t *testing.T, f fixture) logdb.Rewrite {
			replace, head := rechain(t, f.events, audit.ActivityLog, 1, func(r *audit.Record) {
				r.At = r.At.Add(time.Hour)
			})
			return rewriteRecords(replace, nil, map[audit.Log]*audit.Head{audit.ActivityLog: &head})
		}, "", `audit log "activity": record 6 (event 8): its hash is not that of the head kept outside the store`},
		{"the chain of the login history made again from its second record", func(t *testing.T, f fixture) logdb.Rewrite {
			replace, head := rechain(t, f.events, audit.LoginLog, 2, func(r *audit.Record) {
				r.Login = "forged"
			})
			return rewriteRecords(replace, nil, map[audit.Log]*audit.Head{audit.LoginLog: &head})
		}, "", `audit log "login": record 3 (event 9): its hash is not that of the head kept outside the store`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, dir, heads := auditFixture(t)
			events := rawEvents(t, s)
			s = closeAndRewrite(t, s, dir, tt.rewrite(t, fixture{events, heads}))
			tt.want, tt.anchored = renumber(events, tt.want), renumber(events, tt.anchored)
			reader, err := openLogReader(dir, options{})
			if err != nil {
				t.Fatalf("openLogReader() = %v", err)
			}
			t.Cleanup(func() { _ = reader.Close() })
			for who, st := range map[string]*Store{"the writer": s, "a reader": reader} {
				anchored := tt.anchored
				if anchored == same {
					anchored = tt.want
				}
				for _, c := range []struct {
					anchors []audit.Head
					want    string
				}{{nil, tt.want}, {heads, anchored}} {
					err := st.VerifyAudit(t.Context(), c.anchors)
					switch {
					case c.want == "" && err != nil:
						t.Errorf("VerifyAudit(%d anchors) of %s = %v, want nil", len(c.anchors), who, err)
					case c.want != "" && (err == nil || err.Error() != c.want || !errors.Is(err, audit.ErrBroken)):
						t.Errorf("VerifyAudit(%d anchors) of %s = %v, want %q that wraps audit.ErrBroken", len(c.anchors), who,
							err, c.want)
					}
				}
			}
			// The records that can be read are read: ReadAudit does not verify.
			if tt.name == "a record dropped" {
				if got := len(allRecords(t, s)); got != 8 {
					t.Errorf("ReadAudit() reads %d records, want the 8 that are there", got)
				}
			}
		})
	}
}

// TestVerifyAuditNeedsTheActivityLog checks that a store of the table schema 6 whose activity log has neither a record nor
// a head is found without heads that were kept outside the store: every such store has store.create or store.upgrade as
// the first record of its activity log. The login history may have none.
func TestVerifyAuditNeedsTheActivityLog(t *testing.T) {
	const missing = `audit log "activity": the log has no record, but every store of the table schema 6 or later has ` +
		`store.create or store.upgrade as its first`
	check := func(t *testing.T, dir string, writer *Store, want string) {
		t.Helper()
		reader, err := openLogReader(dir, options{})
		if err != nil {
			t.Fatalf("openLogReader() = %v", err)
		}
		t.Cleanup(func() { _ = reader.Close() })
		for who, st := range map[string]*Store{"the writer": writer, "a reader": reader} {
			err := st.VerifyAudit(t.Context(), nil)
			switch {
			case want == "" && err != nil:
				t.Errorf("VerifyAudit() of %s = %v, want nil", who, err)
			case want != "" && (err == nil || err.Error() != want || !errors.Is(err, audit.ErrBroken)):
				t.Errorf("VerifyAudit() of %s = %v, want %q that wraps audit.ErrBroken", who, err, want)
			}
		}
	}

	t.Run("a store with documents whose records and heads are all gone", func(t *testing.T) {
		s, dir := newLogStore(t, logdb.Options{})
		putWithRevision(t, s)
		s = closeAndRewrite(t, s, dir, dropAuditRewrite())
		if heads, err := s.AuditHeads(t.Context()); err != nil || len(heads) != 0 {
			t.Fatalf("AuditHeads() = %v, %v; want no head", heads, err)
		}
		check(t, dir, s, missing)
	})

	// The events of auditFixture are 1, 2, 4, 5, 7 and 8 of the activity log, and 3, 6 and 9 of the login history.
	for _, tt := range []struct {
		name    string
		rewrite logdb.Rewrite
		want    string
	}{
		{"every record and both heads dropped", dropAuditRewrite(), missing},
		{"the activity log dropped with its head",
			rewriteRecords(nil, []uint64{1, 2, 4, 5, 7, 8}, map[audit.Log]*audit.Head{audit.ActivityLog: nil}), missing},
		{"the activity log dropped, and its head kept",
			rewriteRecords(nil, []uint64{1, 2, 4, 5, 7, 8}, nil),
			`audit log "activity": the table has the head of record 6, but the log has no record`},
		{"the login history dropped with its head",
			rewriteRecords(nil, []uint64{3, 6, 9}, map[audit.Log]*audit.Head{audit.LoginLog: nil}), ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, dir, heads := auditFixture(t)
			s = closeAndRewrite(t, s, dir, tt.rewrite)
			check(t, dir, s, tt.want)
			// The heads that were kept outside the store find what the store alone does not: the login history is gone.
			if tt.want == "" {
				err := s.VerifyAudit(t.Context(), heads)
				if want := `audit log "login": the head kept outside the store is record 3, but the log has no record`; err == nil ||
					err.Error() != want {
					t.Errorf("VerifyAudit() with the heads kept outside = %v, want %q", err, want)
				}
			}
		})
	}
}

func TestVerifyAuditAnchors(t *testing.T) {
	s, _, heads := auditFixture(t)
	events := rawEvents(t, s)
	wrong := sha256.Sum256([]byte("another record"))
	for _, tt := range []struct {
		name    string
		anchors []audit.Head
		want    string
	}{
		{"none", nil, ""},
		{"the heads", heads, ""},
		{"the heads twice", append(slices.Clone(heads), heads...), ""},
		{"one log", heads[1:], ""},
		{"a number past the end", []audit.Head{{Log: audit.ActivityLog, N: 9, Hash: wrong}},
			`audit log "activity": the head kept outside the store is record 9, but the log ends with record 6 (event 8)`},
		{"the number past the end by one", []audit.Head{{Log: audit.LoginLog, N: 4, Hash: heads[0].Hash}},
			`audit log "login": the head kept outside the store is record 4, but the log ends with record 3 (event 9)`},
		{"a hash that is wrong", []audit.Head{{Log: audit.LoginLog, N: 2, Hash: wrong}},
			`audit log "login": record 2 (event 6): its hash is not that of the head kept outside the store`},
		{"a hash of the other log", []audit.Head{{Log: audit.LoginLog, N: 3, Hash: heads[1].Hash}},
			`audit log "login": record 3 (event 9): its hash is not that of the head kept outside the store`},
		{"two that differ at a number", []audit.Head{heads[0], {Log: audit.LoginLog, N: 3, Hash: wrong}},
			`audit log "login": record 3 (event 9): its hash is not that of the head kept outside the store`},
		{"a log that is not one", []audit.Head{{Log: "audit", N: 1}}, "anchor 1: not the head of an audit log"},
		{"no log", []audit.Head{heads[0], {N: 1}}, "anchor 2: not the head of an audit log"},
		{"the number 0", []audit.Head{{Log: audit.LoginLog}}, "anchor 1: not the head of an audit log"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.want = renumber(events, tt.want)
			err := s.VerifyAudit(t.Context(), tt.anchors)
			switch {
			case tt.want == "" && err != nil:
				t.Errorf("VerifyAudit() = %v, want nil", err)
			case tt.want != "" && (err == nil || err.Error() != tt.want):
				t.Errorf("VerifyAudit() = %v, want %q", err, tt.want)
			case strings.HasPrefix(tt.want, "anchor") && errors.Is(err, audit.ErrBroken):
				t.Errorf("VerifyAudit() = %v wraps audit.ErrBroken: the anchors are wrong, the log is not", err)
			}
		})
	}

	// The heads of an earlier time are right as long as the log has the records, and a log that has grown has them.
	update(t, s, func(tx *Tx) error {
		return errors.Join(tx.Record(eventRecord("more")), tx.Record(loginRecord(audit.Logout, "more")))
	})
	if err := s.VerifyAudit(t.Context(), heads); err != nil {
		t.Errorf("VerifyAudit() with the heads from before the last Update = %v", err)
	}
	newer, err := s.AuditHeads(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.VerifyAudit(t.Context(), append(slices.Clone(heads), newer...)); err != nil {
		t.Errorf("VerifyAudit() with the heads from before and after = %v", err)
	}

	// A store without a record of the login history has no head to be kept outside.
	fresh, _ := newLogStore(t, logdb.Options{})
	err = fresh.VerifyAudit(t.Context(), []audit.Head{{Log: audit.LoginLog, N: 1, Hash: wrong}})
	want := `audit log "login": the head kept outside the store is record 1, but the log has no record`
	if err == nil || err.Error() != want || !errors.Is(err, audit.ErrBroken) {
		t.Errorf("VerifyAudit() with a head of a log that has no record = %v, want %q", err, want)
	}
}

// TestVerifyAuditWhileWriting checks that VerifyAudit, which reads the events and the heads of one snapshot, finds
// nothing wrong in a store whose writer goes on writing, and that ReadAudit sees the records grow.
func TestVerifyAuditWhileWriting(t *testing.T) {
	s, _ := newLogStore(t, logdb.Options{})
	done := make(chan struct{})
	var werr error
	go func() {
		defer close(done)
		for i := range 400 {
			if werr = s.Update(context.Background(), func(tx *Tx) error {
				return errors.Join(tx.Record(eventRecord(fmt.Sprint(i))), tx.Record(loginRecord(audit.Login, "a")))
			}); werr != nil {
				return
			}
		}
	}()
	verified, last := 0, 0
	for running := true; running; verified++ {
		select {
		case <-done:
			running = false
		default:
		}
		if err := s.VerifyAudit(t.Context(), nil); err != nil {
			t.Errorf("VerifyAudit() while the writer writes = %v", err)
			break
		}
		n := len(allRecords(t, s))
		if n < last {
			t.Errorf("the records = %d after %d", n, last)
		}
		last = n
	}
	<-done
	if werr != nil {
		t.Fatalf("Update() = %v", werr)
	}
	if want := 1 + 2*400; last > want {
		t.Errorf("the records = %d, at most %d", last, want)
	}
	if err := s.VerifyAudit(t.Context(), nil); err != nil {
		t.Errorf("VerifyAudit() at the end = %v", err)
	}
	t.Logf("%d verifications while the writer wrote 800 records", verified)
}

// compactLoginOf runs CompactLogin at now in a maintenance of the data directory dir, which no process has open, whose
// engine calls hook at its points; the harness's daemon of dir must have been released.
func compactLoginOf(t *testing.T, dir string, now time.Time, hook func(point string) error) (dbmaint.CompactResult, error) {
	t.Helper()
	var d dbmaint.CompactResult
	err := dbmaint.Maintain(t.Context(), dir, dbserver.Options{Log: logdb.Options{Placement: logdb.Hybrid, Hook: hook}},
		func(m *logdb.Maintenance) (err error) {
			d, err = dbmaint.CompactLogin(t.Context(), m, now)
			return err
		})
	return d, err
}

// agedStore is a store whose commit i has the activity record of the event i, a login failure when the login history is
// to have a record, and the mark of a daemon whose clock was at the time that months[i] says: that many months before
// chainTime, and chainTime itself for the last commit. It returns the store, open, with its directory, and the heads of the
// logs after each of the commits.
func agedStore(t *testing.T, months []int, login []bool) (s *Store, dir string, heads [][]audit.Head) {
	t.Helper()
	var clock atomic.Value
	clock.Store(chainTime.AddDate(0, -months[0], 0))
	o := options{log: &logdb.Options{Placement: logdb.Hybrid}, now: func() time.Time { return clock.Load().(time.Time) }}
	dir = filepath.Join(t.TempDir(), "data")
	s, err := create(dir, o)
	if err != nil {
		t.Fatalf("create() = %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	for i, m := range months {
		clock.Store(chainTime.AddDate(0, -m, 0))
		update(t, s, func(tx *Tx) error {
			if err := tx.Record(eventRecord(fmt.Sprint(i))); err != nil {
				return err
			}
			if login[i] {
				return tx.Record(loginRecord(audit.LoginFailure, fmt.Sprint(i)))
			}
			return nil
		})
		heads = append(heads, headsOf(t, s))
	}
	return s, dir, heads
}

func headsOf(t *testing.T, s *Store) []audit.Head {
	t.Helper()
	heads, err := s.AuditHeads(t.Context())
	if err != nil {
		t.Fatalf("AuditHeads() = %v", err)
	}
	return heads
}

// recordsOf returns the lines of the records of log in s.
func recordsOf(t *testing.T, s *Store, log audit.Log) []string {
	t.Helper()
	var got []audit.Record
	for _, r := range allRecords(t, s) {
		if r.Log == log {
			got = append(got, r)
		}
	}
	return recordLines(got)
}

// TestAuditCompactLogin checks the store after the deletion of the login records that are older than one year, which
// whiteroom-db compact does with the marks of the daemon: VerifyAudit passes and tells the start of the chain, the
// records that remain are those of before, the activity log and the heads are as they were, and the heads that were
// kept outside the store are checked as far as the store still has their records.
func TestAuditCompactLogin(t *testing.T) {
	// The records of the login history are the commits 0, 2, 4, 5, 6 and 7; the marks of the commits 0 and 2 are 40 and 30
	// months old, that of the commit 4 is 14 months and that of 5 13 months old, those of 6 and 7 are 11 months and 2.
	months := []int{40, 40, 30, 30, 14, 13, 11, 2, 0}
	login := []bool{true, false, true, false, true, true, true, true, false}
	s, dir, heads := agedStore(t, months, login)
	wantHeads := headsOf(t, s)
	loginBefore, activityBefore := recordsOf(t, s, audit.LoginLog), recordsOf(t, s, audit.ActivityLog)
	if len(loginBefore) != 6 {
		t.Fatalf("the login history has %d records, want 6", len(loginBefore))
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	d, err := compactLoginOf(t, dir, chainTime, nil)
	if err != nil {
		t.Fatalf("CompactLogin() = %v", err)
	}
	if want := (dbmaint.CompactResult{First: 1, Last: 4, Cutoff: chainTime.AddDate(-1, 0, 0)}); d.First != want.First || d.Last != want.Last ||
		!d.Cutoff.Equal(want.Cutoff) || d.Stopped != "" {
		t.Fatalf("CompactLogin() = %+v, want %+v", d, want)
	}

	s = reopenLog(t, dir, logdb.Options{})
	// The records 1 to 4 are gone, and the chain is checked from the record 5.
	checkVerify(t, s, dir, nil, nil, "", startNote(5))
	if got, want := recordsOf(t, s, audit.LoginLog), loginBefore[4:]; !slices.Equal(got, want) {
		t.Errorf("the login records are %v, want %v", got, want)
	}
	if got := recordsOf(t, s, audit.ActivityLog); !slices.Equal(got, activityBefore) {
		t.Errorf("the activity records are %v, want %v", got, activityBefore)
	}
	if got := headsOf(t, s); !slices.Equal(got, wantHeads) {
		t.Errorf("the heads are %v, want %v", got, wantHeads)
	}
	checkNoProblem(t, s)

	// A head that was kept outside the store before the deletion names a record that is gone, or the one before the first
	// that remains, which the chain start has the hash of, or a record that is there.
	login3, login4 := headOfLog(t, heads[4], audit.LoginLog), headOfLog(t, heads[5], audit.LoginLog)
	checkVerify(t, s, dir, nil, []audit.Head{login3}, "", startNote(5), uncheckedNote(1))
	checkVerify(t, s, dir, nil, []audit.Head{login4}, "", startNote(5))
	checkVerify(t, s, dir, nil, wantHeads, "", startNote(5))
	wrongHead := login4
	wrongHead.Hash = wrong
	checkVerify(t, s, dir, nil, []audit.Head{wrongHead},
		`audit log "login": the head kept outside the store is record 4, whose hash is not the hash that the chain start has`,
		startNote(5))

	// The history goes on: the next record has the hash of the last one, which the head in the table has.
	update(t, s, func(tx *Tx) error { return tx.Record(loginRecord(audit.LoginFailure, "after")) })
	checkVerify(t, s, dir, nil, nil, "", startNote(5))
	if got := recordsOf(t, s, audit.LoginLog); len(got) != 3 || !strings.HasPrefix(got[2], "login 7 ") {
		t.Errorf("the login records are %v after a new one", got)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// A second call has nothing to delete, and keeps the start.
	if d, err := compactLoginOf(t, dir, chainTime, nil); err != nil || d.First != 0 {
		t.Errorf("a second CompactLogin() = %+v, %v", d, err)
	}
	s = reopenLog(t, dir, logdb.Options{})
	checkVerify(t, s, dir, nil, nil, "", startNote(5))
}

// headOfLog returns the head of log among heads.
func headOfLog(t *testing.T, heads []audit.Head, log audit.Log) audit.Head {
	t.Helper()
	for _, h := range heads {
		if h.Log == log {
			return h
		}
	}
	t.Fatalf("no head of the %s log in %v", log, heads)
	return audit.Head{}
}

// TestAuditCompactLoginEvery checks that when every login record is old, the store has none left, VerifyAudit checks the
// head in the table against the chain start, and the history goes on from that head.
func TestAuditCompactLoginEvery(t *testing.T) {
	months := []int{40, 38, 36, 0}
	login := []bool{true, true, true, false}
	s, dir, heads := agedStore(t, months, login)
	wantHeads := headsOf(t, s)
	activityBefore := recordsOf(t, s, audit.ActivityLog)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	d, err := compactLoginOf(t, dir, chainTime, nil)
	if err != nil || d.First != 1 || d.Last != 3 || d.Stopped != "" {
		t.Fatalf("CompactLogin() = %+v, %v, want the records 1 to 3", d, err)
	}
	s = reopenLog(t, dir, logdb.Options{})
	checkVerify(t, s, dir, nil, nil, "", startNote(4))
	checkVerify(t, s, dir, nil, wantHeads, "", startNote(4))
	checkVerify(t, s, dir, nil, []audit.Head{headOfLog(t, heads[1], audit.LoginLog)}, "", startNote(4), uncheckedNote(1))
	if got := recordsOf(t, s, audit.LoginLog); len(got) != 0 {
		t.Errorf("the login records are %v, want none", got)
	}
	if got := recordsOf(t, s, audit.ActivityLog); !slices.Equal(got, activityBefore) {
		t.Errorf("the activity records are %v, want %v", got, activityBefore)
	}
	if got := headsOf(t, s); !slices.Equal(got, wantHeads) {
		t.Errorf("the heads are %v, want %v", got, wantHeads)
	}
	checkNoProblem(t, s)
	update(t, s, func(tx *Tx) error { return tx.Record(loginRecord(audit.LoginFailure, "after")) })
	checkVerify(t, s, dir, nil, nil, "", startNote(4))
	if got := recordsOf(t, s, audit.LoginLog); len(got) != 1 || !strings.HasPrefix(got[0], "login 4 ") {
		t.Errorf("the login records are %v after a new one", got)
	}
}

// TestAuditCompactLoginInterrupted checks the store after a deletion that has stopped between its commit and the end of its
// compaction: it opens, VerifyAudit passes and tells that the records before the start are still there, and the next call
// drops them, with the start that the first one wrote, and with one event of the deletion.
func TestAuditCompactLoginInterrupted(t *testing.T) {
	months := []int{40, 40, 30, 30, 14, 13, 11, 2, 0}
	login := []bool{true, false, true, false, true, true, true, true, false}
	s, dir, _ := agedStore(t, months, login)
	loginBefore, activityBefore := recordsOf(t, s, audit.LoginLog), recordsOf(t, s, audit.ActivityLog)
	wantHeads := headsOf(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	hookErr := errors.New("hook failed")
	_, err := compactLoginOf(t, dir, chainTime, func(point string) error {
		if point == "compact:base" {
			return hookErr
		}
		return nil
	})
	if !errors.Is(err, hookErr) {
		t.Fatalf("CompactLogin() = %v, want the error of the hook", err)
	}
	s = reopenLog(t, dir, logdb.Options{})
	checkVerify(t, s, dir, nil, nil, "", startNote(5), leftNote("the records 1 to 4 are", 5))
	checkVerify(t, s, dir, nil, wantHeads, "", startNote(5), leftNote("the records 1 to 4 are", 5))
	if got := recordsOf(t, s, audit.LoginLog); !slices.Equal(got, loginBefore) {
		t.Errorf("the login records are %v, want all of %v", got, loginBefore)
	}
	checkNoProblem(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	d, err := compactLoginOf(t, dir, chainTime, nil)
	if err != nil || d.First != 1 || d.Last != 4 {
		t.Fatalf("the second CompactLogin() = %+v, %v, want the records 1 to 4", d, err)
	}
	s = reopenLog(t, dir, logdb.Options{})
	checkVerify(t, s, dir, nil, nil, "", startNote(5))
	if got, want := recordsOf(t, s, audit.LoginLog), loginBefore[4:]; !slices.Equal(got, want) {
		t.Errorf("the login records are %v, want %v", got, want)
	}
	if got := recordsOf(t, s, audit.ActivityLog); !slices.Equal(got, activityBefore) {
		t.Errorf("the activity records are %v, want %v", got, activityBefore)
	}
	deletions := 0
	for _, e := range allEvents(t, s) {
		if _, ok := dbschema.ParseDeleted(e.Data); ok {
			deletions++
		}
	}
	rows := 0
	if err := logDB(t, s).View(t.Context(), func(tx *logdb.Tx) error {
		tx.Scan(tableChains, nil, func(_, _ []byte) bool { rows++; return true })
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if deletions != 1 || rows != 1 {
		t.Errorf("the store has %d events of a deletion and %d rows of the table chains, want one each", deletions, rows)
	}
	checkNoProblem(t, s)
}

// acceptBreakOf runs AcceptBreak at chainTime in a maintenance of the data directory dir, which no process has open.
func acceptBreakOf(t *testing.T, dir string, log audit.Log, n uint64) error {
	t.Helper()
	_, err := acceptOf(t, dir, log, n)
	return err
}

// acceptOf is acceptBreakOf that also returns what it accepted.
func acceptOf(t *testing.T, dir string, log audit.Log, n uint64) (acc dbmaint.Acceptance, err error) {
	t.Helper()
	err = dbmaint.Maintain(t.Context(), dir, dbserver.Options{Log: logdb.Options{Placement: logdb.Hybrid}},
		func(m *logdb.Maintenance) (err error) {
			acc, err = dbmaint.AcceptBreak(t.Context(), m, string(log), n, chainTime)
			return err
		})
	return acc, err
}

// closeAcceptReopen closes s, accepts the break at record n of log in its data directory dir, and opens the store again.
func closeAcceptReopen(t *testing.T, s *Store, dir string, log audit.Log, n uint64) *Store {
	t.Helper()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := acceptBreakOf(t, dir, log, n); err != nil {
		t.Fatalf("AcceptBreak(%s, %d) = %v", log, n, err)
	}
	return reopenLog(t, dir, logdb.Options{})
}

// TestAuditAcceptBreak checks the store after the acceptance of a break, which whiteroom-db accept-break does: a record of
// each log is rewritten through the engine, so that the next one does not follow it, and VerifyAudit fails there. After the
// acceptance of the break at that record VerifyAudit passes and tells the break; a later rewrite of another record is still
// found; a rewrite of the accepted record itself undoes the acceptance, until it is accepted again; and the log goes on.
func TestAuditAcceptBreak(t *testing.T) {
	type replacement struct {
		position uint64 // the position of the record, as rewriteRecords has it
		old, new string // the text of the record that is replaced
	}
	for _, tt := range []struct {
		name   string
		log    audit.Log
		n      uint64      // the number of the record that is the break
		first  replacement // the record before it, which is rewritten: the record n does not follow it
		broken string      // the failure of VerifyAudit that comes of it
		// The record n itself, which is rewritten to undo the acceptance, with the failure that comes of it at the record after
		// it, and another record that is rewritten after the acceptance, with the failure that comes of that.
		accepted, other   replacement
		nextErr, otherErr string
		more              audit.Record // a record that the store adds
	}{
		{"login", audit.LoginLog, 2, replacement{3, `"login":"0"`, `"login":"X"`},
			`audit log "login": record 2 (event 6): prev is not the hash of record 1`,
			replacement{6, `"login":"2"`, `"login":"Z"`}, replacement{7, `"event":"3"`, `"event":"Q"`},
			`audit log "login": record 3 (event 9): prev is not the hash of record 2`,
			`audit log "activity": record 6 (event 8): prev is not the hash of record 5`, loginRecord(audit.LoginFailure, "more")},
		{"activity", audit.ActivityLog, 4, replacement{4, `"event":"1"`, `"event":"X"`},
			`audit log "activity": record 4 (event 5): prev is not the hash of record 3`,
			replacement{5, `"event":"2"`, `"event":"Y"`}, replacement{6, `"login":"2"`, `"login":"Z"`},
			`audit log "activity": record 5 (event 7): prev is not the hash of record 4`,
			`audit log "login": record 3 (event 9): prev is not the hash of record 2`, eventRecord("more")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rewrite := func(t *testing.T, s *Store, dir string, events []logdb.Event, r replacement) *Store {
				t.Helper()
				data := replaced(t, events[r.position-1].Data, r.old, r.new)
				return closeAndRewrite(t, s, dir, rewriteRecords(map[uint64][]byte{r.position: data}, nil, nil))
			}
			// start returns a store whose break at the record n is accepted.
			start := func(t *testing.T) (s *Store, dir string, events []logdb.Event, heads []audit.Head) {
				t.Helper()
				s, dir, heads = auditFixture(t)
				events = rawEvents(t, s)
				s = rewrite(t, s, dir, events, tt.first)
				checkVerify(t, s, dir, events, nil, tt.broken)
				checkVerify(t, s, dir, events, heads, tt.broken)
				return closeAcceptReopen(t, s, dir, tt.log, tt.n), dir, events, heads
			}
			note := breakNote(string(tt.log), tt.n)

			t.Run("accepted", func(t *testing.T) {
				s, dir, events, heads := start(t)
				checkVerify(t, s, dir, events, nil, "", note)
				checkVerify(t, s, dir, events, heads, "", note)
				checkNoProblem(t, s)
				// The log goes on from its head: the new record has the hash of the last one.
				update(t, s, func(tx *Tx) error { return tx.Record(tt.more) })
				checkVerify(t, s, dir, events, nil, "", note)
			})
			t.Run("another record is rewritten", func(t *testing.T) {
				s, dir, events, _ := start(t)
				s = rewrite(t, s, dir, events, tt.other)
				checkVerify(t, s, dir, events, nil, tt.otherErr, note)
			})
			t.Run("the accepted record is rewritten", func(t *testing.T) {
				s, dir, events, _ := start(t)
				s = rewrite(t, s, dir, events, tt.accepted)
				// Its hash is no longer that of the acceptance: the break is reported again, and told no more.
				checkVerify(t, s, dir, events, nil, tt.broken)
				// The operator accepts it as it is now, and the record after it, which has the hash of the one that was there,
				// does not follow it.
				s = closeAcceptReopen(t, s, dir, tt.log, tt.n)
				checkVerify(t, s, dir, events, nil, tt.nextErr, note)
				s = closeAcceptReopen(t, s, dir, tt.log, tt.n+1)
				checkVerify(t, s, dir, events, nil, "", note, breakNote(string(tt.log), tt.n+1))
			})
		})
	}
}

// TestAuditAcceptBreakThenCompact checks the store after a deletion of the old login records that goes across an accepted
// break: VerifyAudit passes and tells the start of the chain and not the break, which is gone with its record, and the row
// and the event of the acceptance stay, which VerifyAudit ignores.
func TestAuditAcceptBreakThenCompact(t *testing.T) {
	months := []int{40, 39, 38, 37, 36, 35, 5, 0}
	login := []bool{true, true, true, true, true, true, true, true}
	s, dir, _ := agedStore(t, months, login)
	// The record 2 of the login history is another one, and the record 3 is the break.
	var data []byte
	var number uint64
	for _, e := range rawEvents(t, s) {
		if r, err := audit.Decode(e.Data); err == nil && r.Log == audit.LoginLog && r.N == 2 {
			data, number = changedRecord(t, e.Data, func(r *audit.Record) { r.Login = "forged" }), e.Number
		}
	}
	s = closeAndRewrite(t, s, dir, rewriteEvents(map[uint64][]byte{number: data}, nil, nil))
	checkVerify(t, s, dir, nil, nil, fmt.Sprintf(`audit log "login": record 3 (event %d): prev is not the hash of record 2`,
		eventOf(t, s, audit.LoginLog, 3)))
	s = closeAcceptReopen(t, s, dir, audit.LoginLog, 3)
	checkVerify(t, s, dir, nil, nil, "", breakNote("login", 3))
	loginBefore := recordsOf(t, s, audit.LoginLog)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	d, err := compactLoginOf(t, dir, chainTime, nil)
	if err != nil || d.First != 1 || d.Last != 6 || d.Stopped != "" {
		t.Fatalf("CompactLogin() = %+v, %v, want the records 1 to 6, across the break", d, err)
	}
	s = reopenLog(t, dir, logdb.Options{})
	checkVerify(t, s, dir, nil, nil, "", startNote(7))
	if got, want := recordsOf(t, s, audit.LoginLog), loginBefore[6:]; !slices.Equal(got, want) {
		t.Errorf("the login records are %v, want %v", got, want)
	}
	accepted, rows := 0, 0
	for _, e := range allEvents(t, s) {
		if a, ok := dbschema.ParseAccepted(e.Data); ok && a.Log == dbschema.LoginLog && a.N == 3 {
			accepted++
		}
	}
	if err := logDB(t, s).View(t.Context(), func(tx *logdb.Tx) error {
		tx.Scan(tableChains, nil, func(_, _ []byte) bool { rows++; return true })
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if accepted != 1 || rows != 2 {
		t.Errorf("the store has %d events of the acceptance and %d rows of the table chains, want 1 and 2 (the start and the break)",
			accepted, rows)
	}
	checkNoProblem(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// The record is gone: its break cannot be accepted again.
	want := "record 3 of the audit log login is not in the store: the records before record 7 were deleted"
	if err := acceptBreakOf(t, dir, audit.LoginLog, 3); err == nil || err.Error() != want {
		t.Errorf("AcceptBreak() of the record that was deleted = %v, want %q", err, want)
	}
}

// TestAuditCompactLoginOlderSchema checks that a compact of a store of the table schema 7 drops no login record, and that
// once its writer has opened it, which upgrades it to the schema 10, the next compact drops them and VerifyAudit passes.
func TestAuditCompactLoginOlderSchema(t *testing.T) {
	months := []int{40, 40, 30, 30, 14, 13, 11, 2, 0}
	login := []bool{true, false, true, false, true, true, true, true, false}
	s, dir, _ := agedStore(t, months, login)
	loginBefore := recordsOf(t, s, audit.LoginLog)
	rawUpdate(t, s, func(tx *logdb.Tx) error { return tx.Put(tableMeta, []byte(metaSchema), []byte{7}) })
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	d, err := compactLoginOf(t, dir, chainTime, nil)
	if err != nil || d.First != 0 || d.Last != 0 || d.Schema != 7 {
		t.Fatalf("CompactLogin() of a store of the schema 7 = %+v, %v, want nothing dropped and the schema 7", d, err)
	}
	r := openReaderOf(t, dir)
	checkVerify(t, r, dir, nil, nil, "")
	if got := recordsOf(t, r, audit.LoginLog); !slices.Equal(got, loginBefore) {
		t.Errorf("the login records are %v, want all of %v", got, loginBefore)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}

	// The writer upgrades the store.
	w := reopenLog(t, dir, logdb.Options{})
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	d, err = compactLoginOf(t, dir, chainTime, nil)
	if err != nil || d.First != 1 || d.Last != 4 || d.Schema != 0 {
		t.Fatalf("CompactLogin() after the upgrade = %+v, %v, want the records 1 to 4", d, err)
	}
	s = reopenLog(t, dir, logdb.Options{})
	checkVerify(t, s, dir, nil, nil, "", startNote(5))
	if got, want := recordsOf(t, s, audit.LoginLog), loginBefore[4:]; !slices.Equal(got, want) {
		t.Errorf("the login records are %v, want %v", got, want)
	}
	checkNoProblem(t, s)
}

// TestAuditCompactLoginInterruptedLostEvent checks the store after a deletion that stopped before its compaction when the event of
// the deletion is lost too, as damage to the engine leaves it: VerifyAudit passes and tells that the records before the start are
// still there, and the next call drops them, with the chain start as it is, and says that the store has no event of the deletion.
func TestAuditCompactLoginInterruptedLostEvent(t *testing.T) {
	months := []int{40, 40, 30, 30, 14, 13, 11, 2, 0}
	login := []bool{true, false, true, false, true, true, true, true, false}
	s, dir, _ := agedStore(t, months, login)
	loginBefore, activityBefore := recordsOf(t, s, audit.LoginLog), recordsOf(t, s, audit.ActivityLog)
	wantHeads := headsOf(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	hookErr := errors.New("hook failed")
	if _, err := compactLoginOf(t, dir, chainTime, func(point string) error {
		if point == "compact:base" {
			return hookErr
		}
		return nil
	}); !errors.Is(err, hookErr) {
		t.Fatalf("CompactLogin() = %v, want the error of the hook", err)
	}
	s = reopenLog(t, dir, logdb.Options{})
	var lost []uint64
	for _, e := range allEvents(t, s) {
		if _, ok := dbschema.ParseDeleted(e.Data); ok {
			lost = append(lost, e.Number)
		}
	}
	if len(lost) != 1 {
		t.Fatalf("the events of the deletion are %v, want one", lost)
	}
	s = closeAndRewrite(t, s, dir, rewriteEvents(nil, lost, nil))
	checkVerify(t, s, dir, nil, nil, "", startNote(5), leftNote("the records 1 to 4 are", 5))
	checkVerify(t, s, dir, nil, wantHeads, "", startNote(5), leftNote("the records 1 to 4 are", 5))
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	d, err := compactLoginOf(t, dir, chainTime.AddDate(1, 0, 0), nil)
	if err != nil || d.First != 1 || d.Last != 4 || d.Stopped != "" || d.LeftBefore != 5 || d.LeftLast != 4 || !d.LeftBy.Equal(chainTime) {
		t.Fatalf("the second CompactLogin() = %+v, %v, want the records 1 to 4 that the deletion of chainTime left, with no stop", d, err)
	}
	s = reopenLog(t, dir, logdb.Options{})
	checkVerify(t, s, dir, nil, nil, "", startNote(5))
	checkVerify(t, s, dir, nil, wantHeads, "", startNote(5))
	if got, want := recordsOf(t, s, audit.LoginLog), loginBefore[4:]; !slices.Equal(got, want) {
		t.Errorf("the login records are %v, want %v", got, want)
	}
	if got := recordsOf(t, s, audit.ActivityLog); !slices.Equal(got, activityBefore) {
		t.Errorf("the activity records are %v, want %v", got, activityBefore)
	}
	checkNoProblem(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if again, err := compactLoginOf(t, dir, chainTime, nil); err != nil || again.First != 0 || again.Stopped != "" {
		t.Errorf("a third CompactLogin() = %+v, %v, want nothing to do", again, err)
	}
}

// TestAuditCompactLoginLostMark checks the login records of a commit whose mark is lost, as damage to the engine leaves them:
// they have the time of the next mark, which makes them old, or not. Without a mark they were never dropped, nor the records
// after them, however old, and VerifyAudit and whiteroom doctor said nothing.
func TestAuditCompactLoginLostMark(t *testing.T) {
	for _, tt := range []struct {
		name   string
		months []int // the age of the marks of the five commits, the last of which has no login record
		last   uint64
	}{
		{"the next mark is old", []int{40, 39, 38, 37, 0}, 4},
		{"the next mark is not", []int{40, 39, 5, 4, 0}, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, dir, _ := agedStore(t, tt.months, []bool{true, true, true, true, false})
			loginBefore := recordsOf(t, s, audit.LoginLog)
			// The mark of the commit of the record 2 is lost.
			ev := eventOf(t, s, audit.LoginLog, 2)
			var seq uint64
			var drop []uint64
			for _, e := range allEvents(t, s) {
				if e.Number == ev {
					seq = e.Seq
				}
				if _, ok := dbschema.ParseCommitMark(e.Data); ok && seq != 0 && e.Seq == seq && e.Number > ev {
					drop = append(drop, e.Number)
				}
			}
			if len(drop) != 1 {
				t.Fatalf("the marks of the commit of the record 2 are %v, want one", drop)
			}
			s = closeAndRewrite(t, s, dir, rewriteEvents(nil, drop, nil))
			checkVerify(t, s, dir, nil, nil, "")
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			d, err := compactLoginOf(t, dir, chainTime, nil)
			if err != nil || d.First != 1 || d.Last != tt.last || d.Stopped != "" {
				t.Fatalf("CompactLogin() = %+v, %v, want the records 1 to %d, with no stop", d, err, tt.last)
			}
			s = reopenLog(t, dir, logdb.Options{})
			checkVerify(t, s, dir, nil, nil, "", startNote(tt.last+1))
			if got, want := recordsOf(t, s, audit.LoginLog), loginBefore[tt.last:]; !slices.Equal(got, want) {
				t.Errorf("the login records are %v, want %v", got, want)
			}
			checkNoProblem(t, s)
		})
	}
}
