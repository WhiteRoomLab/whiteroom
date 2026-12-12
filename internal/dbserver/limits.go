package dbserver

import (
	"context"
	"sync"
	"time"
)

// bucket limits the rate of commits: it holds up to a second of them and is refilled at the rate, and a commit that
// finds it empty waits for its turn, which the commits behind it wait for too.
type bucket struct {
	mu     sync.Mutex
	rate   float64 // tokens per second; 0: no limit
	max    float64
	tokens float64
	last   time.Time
	now    func() time.Time
	sleep  func(ctx context.Context, d time.Duration) error
}

func newBucket(perSecond int) *bucket {
	b := &bucket{now: time.Now, sleep: sleepContext}
	if perSecond > 0 {
		b.rate = float64(perSecond)
		b.max = b.rate
	}
	return b
}

func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (b *bucket) take(ctx context.Context) error {
	if b.rate == 0 {
		return nil
	}
	b.mu.Lock()
	now := b.now()
	if b.last.IsZero() {
		b.tokens = b.max
	} else if elapsed := now.Sub(b.last); elapsed > 0 {
		b.tokens = min(b.max, b.tokens+elapsed.Seconds()*b.rate)
	}
	b.last = now
	b.tokens--
	var wait time.Duration
	if b.tokens < 0 {
		wait = time.Duration(float64(time.Second) * -b.tokens / b.rate)
	}
	b.mu.Unlock()
	if wait <= 0 {
		return nil
	}
	if err := b.sleep(ctx, wait); err != nil {
		b.mu.Lock()
		b.tokens = min(b.max, b.tokens+1)
		b.mu.Unlock()
		return err
	}
	return nil
}

// Limits are the limits that the daemon keeps; the reply to a Hello tells its clients Frame, Commit, Object and Staged.
// A zero field is the default; a negative SnapshotIdle, Stall, CommitsPerSecond, MinFree or MinFreeInodes turns that limit
// off.
type Limits struct {
	// Frame is the largest payload of a frame.
	Frame int
	// Commit bounds the bytes of the ops of a Commit as they are sent: the sum of the op entries of the body, without
	// the expected seq and the end byte.
	Commit int64
	// Object is the largest object or original.
	Object int64
	// Staged bounds the sum of the sizes of the objects that a writer has put since its Snapshot.
	Staged  int64
	Readers int
	// SnapshotIdle is the time without a request after which a snapshot is released and a reader's connection with none ends.
	SnapshotIdle     time.Duration
	Stall            time.Duration
	CommitsPerSecond int
	MinFree          int64
	MinFreeInodes    int64
}

// WithDefaults returns l with each zero field replaced by its default. A negative field stays as it is.
func (l Limits) WithDefaults() Limits {
	if l.Frame == 0 {
		l.Frame = 1 << 20
	}
	if l.Commit == 0 {
		l.Commit = 268435446
	}
	if l.Object == 0 {
		l.Object = 64 << 20
	}
	if l.Staged == 0 {
		l.Staged = 268435446
	}
	if l.Readers == 0 {
		l.Readers = 64
	}
	if l.SnapshotIdle == 0 {
		l.SnapshotIdle = 5 * time.Minute
	}
	if l.Stall == 0 {
		l.Stall = 30 * time.Second
	}
	if l.CommitsPerSecond == 0 {
		l.CommitsPerSecond = 50
	}
	if l.MinFree == 0 {
		l.MinFree = 1 << 30
	}
	if l.MinFreeInodes == 0 {
		l.MinFreeInodes = 1 << 16
	}
	return l
}
