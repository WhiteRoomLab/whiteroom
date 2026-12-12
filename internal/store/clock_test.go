package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/WhiteRoomLab/whiteroom/internal/audit"
	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/dbclient"
	"github.com/WhiteRoomLab/whiteroom/internal/dbwire"
	"github.com/WhiteRoomLab/whiteroom/internal/logdb"
)

const clockMessage = "the clock of the store gives %s, which an audit record cannot hold " +
	"(after 0001-01-01T00:00:00Z and before the year 10000)"

var refusedClocks = []struct {
	name string
	at   time.Time
	want string // the time in UTC in the error
}{
	{"the zero time", time.Time{}, "0001-01-01T00:00:00Z"},
	{"the first instant in a zone ahead of UTC", time.Date(1, 1, 1, 1, 0, 0, 0, time.FixedZone("", 2*3600)), "0000-12-31T23:00:00Z"},
	{"year 0", time.Date(0, 6, 1, 0, 0, 0, 0, time.UTC), "0000-06-01T00:00:00Z"},
	{"year -1", time.Date(-1, 6, 1, 0, 0, 0, 0, time.UTC), "-0001-06-01T00:00:00Z"},
	{"year 10000", time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC), "10000-01-01T00:00:00Z"},
	{"the last instant of 9999 in a zone behind UTC", time.Date(9999, 12, 31, 23, 0, 0, 0, time.FixedZone("", -2*3600)),
		"10000-01-01T01:00:00Z"},
}

func clockError(want string) string { return strings.Replace(clockMessage, "%s", want, 1) }

func seqOfEngine(t *testing.T, s *Store) uint64 {
	t.Helper()
	var seq uint64
	if err := logDB(t, s).View(t.Context(), func(tx *logdb.Tx) error {
		seq = tx.Seq()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return seq
}

func TestClockRange(t *testing.T) {
	t.Run("an Update with a clock that a record cannot hold", func(t *testing.T) {
		s, _ := newLogStore(t, logdb.Options{})
		update(t, s, func(tx *Tx) error { return tx.Record(eventRecord("first")) })
		lines := recordLines(allRecords(t, s))
		heads, err := s.AuditHeads(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		seq := seqOfEngine(t, s)
		for _, tt := range refusedClocks {
			t.Run(tt.name, func(t *testing.T) {
				s.now = func() time.Time { return tt.at }
				want := clockError(tt.want)
				called := false
				err := s.Update(t.Context(), func(tx *Tx) error {
					called = true
					if _, err := tx.Put(content.RefEntry, entryID, docJSON(content.RefEntry, entryID), userID); err != nil {
						return err
					}
					return tx.Record(eventRecord("refused"))
				})
				if err == nil || err.Error() != want {
					t.Errorf("Update() = %v, want %q", err, want)
				}
				if called {
					t.Error("Update() called f")
				}
				err = s.Update(t.Context(), func(*Tx) error { return nil })
				if err == nil || err.Error() != want {
					t.Errorf("Update() that writes nothing = %v, want %q", err, want)
				}
				s.now = func() time.Time { return testTime }
				if got := recordLines(allRecords(t, s)); strings.Join(got, "\n") != strings.Join(lines, "\n") {
					t.Errorf("the records after the refusal = %q, want %q", got, lines)
				}
				if got, err := s.AuditHeads(t.Context()); err != nil || len(got) != len(heads) || got[0] != heads[0] {
					t.Errorf("AuditHeads() after the refusal = %v, %v; want %v", got, err, heads)
				}
				if got := seqOfEngine(t, s); got != seq {
					t.Errorf("the last commit is %d after the refusal, want %d: nothing is written", got, seq)
				}
			})
		}
	})

	t.Run("an Update with a clock that a record can hold", func(t *testing.T) {
		for _, tt := range []struct {
			name string
			at   time.Time
			want string
		}{
			{"just after the zero time", time.Time{}.Add(time.Nanosecond), "0001-01-01T00:00:00.000000001Z"},
			{"the last instant of 9999", time.Date(9999, 12, 31, 23, 59, 59, 999999999, time.UTC), "9999-12-31T23:59:59.999999999Z"},
			{"year 10000 in a zone ahead of UTC", time.Date(10000, 1, 1, 1, 0, 0, 0, time.FixedZone("", 2*3600)),
				"9999-12-31T23:00:00Z"},
		} {
			t.Run(tt.name, func(t *testing.T) {
				s, _ := newLogStore(t, logdb.Options{})
				s.now = func() time.Time { return tt.at }
				var v Version
				if err := s.Update(t.Context(), func(tx *Tx) error {
					var err error
					if v, err = tx.Put(content.RefEntry, entryID, docJSON(content.RefEntry, entryID), userID); err != nil {
						return err
					}
					return tx.Record(eventRecord("accepted"))
				}); err != nil {
					t.Fatalf("Update() = %v", err)
				}
				if got := v.SavedAt.UTC().Format(time.RFC3339Nano); got != tt.want {
					t.Errorf("SavedAt = %s, want %s", got, tt.want)
				}
				rs := allRecords(t, s)
				if last := rs[len(rs)-1]; last.Detail["event"] != "accepted" || last.At.UTC().Format(time.RFC3339Nano) != tt.want {
					t.Errorf("the last record = %+v, want the one at %s", last, tt.want)
				}
				if err := s.VerifyAudit(t.Context(), nil); err != nil {
					t.Errorf("VerifyAudit() = %v", err)
				}
			})
		}
	})

	badClock := func() time.Time { return time.Time{} }
	want := clockError("0001-01-01T00:00:00Z")

	t.Run("Create", func(t *testing.T) {
		o := logOpts(logdb.Options{})
		dir := newDaemonDir(t, o)
		s, err := start(dir, o, true, func(d dbclient.Dialer) (*Store, error) {
			return createOn(context.Background(), d, badClock, o.client())
		})
		if err == nil || err.Error() != want {
			if s != nil {
				_ = s.Close()
			}
			t.Fatalf("Create() = %v, want %q", err, want)
		}
		s, err = createOnDir(dir, o)
		if err != nil {
			t.Fatalf("Create() after the refusal = %v", err)
		}
		t.Cleanup(func() { _ = s.Close() })
		if rs := allRecords(t, s); len(rs) != 1 || rs[0].Action != audit.StoreCreate {
			t.Errorf("the records after Create() = %+v, want store.create alone", rs)
		}
	})

	t.Run("the upgrade of Open", func(t *testing.T) {
		s, dir := newLogStore(t, logdb.Options{})
		rawUpdate(t, s, func(tx *logdb.Tx) error { return tx.Put(tableMeta, []byte(metaSchema), []byte{10}) })
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		o := logOpts(logdb.Options{})
		snapshot := func() string {
			r, err := openLogReader(dir, o)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = r.Close() }()
			return state(t, r)
		}
		before := snapshot()
		w, err := start(dir, o, true, func(d dbclient.Dialer) (*Store, error) {
			return openOn(context.Background(), d, dbwire.RoleWriter, badClock, dbclient.Options{})
		})
		if err == nil || !strings.HasSuffix(err.Error(), ": "+want) {
			if w != nil {
				_ = w.Close()
			}
			t.Fatalf("Open() = %v, want an error that ends with %q", err, want)
		}
		if after := snapshot(); after != before {
			t.Errorf("a refused Open has changed the store:\n%s\nwant\n%s", after, before)
		}
		w = reopenLog(t, dir, logdb.Options{})
		var found bool
		for _, r := range allRecords(t, w) {
			found = found || r.Action == audit.StoreUpgrade
		}
		if !found {
			t.Error("Open() with the normal clock has not upgraded the store")
		}
	})
}
