package storetest

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/WhiteRoomLab/whiteroom/internal/audit"
	"github.com/WhiteRoomLab/whiteroom/internal/store"
)

func lastActivity(t *testing.T, s *store.Store) audit.Record {
	t.Helper()
	var last audit.Record
	err := s.ReadAudit(context.Background(), audit.Filter{Log: audit.ActivityLog}, func(r audit.Record) bool {
		last = r
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	return last
}

func TestCreateWithClock(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	at1 := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	at2 := time.Date(2031, 6, 7, 8, 9, 10, 0, time.UTC)

	s, err := CreateWith(dir, Options{Now: func() time.Time { return at1 }})
	if err != nil {
		t.Fatal(err)
	}
	first := lastActivity(t, s)
	if first.Action != audit.StoreCreate || !first.At.Equal(at1) {
		t.Fatalf("create record = %s at %v, want %s at %v", first.Action, first.At, audit.StoreCreate, at1)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s, err = OpenWith(dir, Options{Now: func() time.Time { return at2 }})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	err = s.Update(context.Background(), func(tx *store.Tx) error {
		return tx.Record(audit.Record{Log: audit.ActivityLog, Actor: audit.System, Action: audit.StoreWrite})
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := lastActivity(t, s); got.Action != audit.StoreWrite || !got.At.Equal(at2) {
		t.Fatalf("record = %s at %v, want %s at %v", got.Action, got.At, audit.StoreWrite, at2)
	}
}

func TestDaemonOptions(t *testing.T) {
	bad := Options{Daemon: DaemonOptions{Pulse: -1}}

	if s, err := CreateWith(filepath.Join(t.TempDir(), "data"), bad); err == nil {
		_ = s.Close()
		t.Fatal("CreateWith with a negative pulse succeeded")
	} else if !strings.Contains(err.Error(), "negative") {
		t.Fatalf("CreateWith error = %v, want negative", err)
	}

	dir := filepath.Join(t.TempDir(), "data")
	s, err := Create(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	d, err := Dialer(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if c, ok := d.(interface{ Close() error }); ok {
			_ = c.Close()
		}
	}()
	s, err = OpenWith(dir, bad)
	if err != nil {
		t.Fatalf("OpenWith while the daemon runs: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}
