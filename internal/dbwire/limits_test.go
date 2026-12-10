package dbwire

import (
	"testing"
	"time"
)

func TestLimits(t *testing.T) {
	want := Limits{
		Frame: 1 << 20, Commit: 268435446, Object: 64 << 20, Staged: 268435446, Readers: 64,
		SnapshotIdle: 5 * time.Minute, Stall: 30 * time.Second, CommitsPerSecond: 50, MinFree: 1 << 30,
		MinFreeInodes: 1 << 16,
	}
	if got := (Limits{}).WithDefaults(); got != want {
		t.Errorf("the defaults are %+v, want %+v", got, want)
	}
	if got := want.WithDefaults(); got != want {
		t.Errorf("WithDefaults is not idempotent: %+v", got)
	}

	set := Limits{
		Frame: 7, Commit: 8, Object: 9, Staged: 10, Readers: 11,
		SnapshotIdle: time.Second, Stall: 2 * time.Second, CommitsPerSecond: 12, MinFree: 13,
		MinFreeInodes: 14,
	}
	if got := set.WithDefaults(); got != set {
		t.Errorf("a field that is set changed: %+v", got)
	}

	off := Limits{SnapshotIdle: -1, Stall: -1, CommitsPerSecond: -1, MinFree: -1, MinFreeInodes: -1}.WithDefaults()
	if off.SnapshotIdle != -1 || off.Stall != -1 || off.CommitsPerSecond != -1 || off.MinFree != -1 || off.MinFreeInodes != -1 {
		t.Errorf("a negative limit is not kept: %+v", off)
	}
	if off.Frame != want.Frame || off.Commit != want.Commit || off.Readers != want.Readers {
		t.Errorf("the other fields are not the defaults: %+v", off)
	}
	if got := (Limits{Frame: -5}).WithDefaults().Frame; got != -5 {
		t.Errorf("a negative frame changed to %d", got)
	}

	// The commit limit is what the engine allows (2^28 less the largest varint) and the key limit is the engine's.
	if want.Commit != 1<<28-10 || MaxKey != 4096 {
		t.Errorf("Commit %d, MaxKey %d", want.Commit, MaxKey)
	}
}
