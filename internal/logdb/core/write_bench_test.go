//go:build linux && cgo && whiteroom_core

package core

import "testing"

// benchCommit measures the calls of the core for one commit, answered Ok to every instruction: the instructions of Go
// are not done, so the time is the core's, the cgo calls and the conversions of the binding.
func benchCommit(b *testing.B, cin CommitIn, dirs []DirEntry) {
	w, first := OpenWriter(wp, stdOpen)
	for got := first; !got.Kind.Terminal(); {
		got = w.Next(OutcomeOK)
	}
	b.ReportAllocs()
	calls := 0
	for b.Loop() {
		got := w.BeginCommit(cin, dirs)
		calls++
		for !got.Kind.Terminal() {
			got = w.Next(OutcomeOK)
			calls++
		}
	}
	b.ReportMetric(float64(calls)/float64(b.N), "calls/op")
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(calls), "ns/call")
}

// BenchmarkWriteCommit measures a commit with no object file: 9 calls, 3 of them I/O (the record, its sync and the head).
func BenchmarkWriteCommit(b *testing.B) {
	benchCommit(b, commitIn(0, bigLimit), nil)
}

// BenchmarkWriteCommitObjects measures a commit of 3 object files in two directories that are known: 26 calls.
func BenchmarkWriteCommitObjects(b *testing.B) {
	benchCommit(b, commitIn(3, bigLimit), []DirEntry{{0x0a, 0}, {0x0b, 2}})
}

// BenchmarkWriteCheckpoint measures a checkpoint, answered Ok to every instruction: 12 calls.
func BenchmarkWriteCheckpoint(b *testing.B) {
	b.ReportAllocs()
	calls := 0
	for b.Loop() {
		w, got := BeginCheckpointWriter(false)
		calls++
		for !got.Kind.Terminal() {
			got = w.Next(OutcomeOK, false)
			calls++
		}
	}
	b.ReportMetric(float64(calls)/float64(b.N), "calls/op")
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(calls), "ns/call")
}
