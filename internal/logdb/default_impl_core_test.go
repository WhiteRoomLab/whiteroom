//go:build linux && cgo && whiteroom_core

package logdb

import (
	"reflect"
	"slices"
	"testing"
)

const (
	wantDefaultImpl   = "core"
	wantDefaultDriver = "*logdb.coreDriver"
	wantDefaultCodec  = "logdb.coreCodec"
)

// TestDefaultDecidesWithCore checks that a build with the core opens a store and scans it for a repair by the decisions
// of the core, and finds what the Go engine finds in a store with a torn tail.
func TestDefaultDecidesWithCore(t *testing.T) {
	im := defaultImpl()
	if reflect.ValueOf(im.decide).Pointer() != reflect.ValueOf(coreDecide).Pointer() ||
		reflect.ValueOf(im.checkpointFit).Pointer() != reflect.ValueOf(coreCheckpointFit).Pointer() {
		t.Fatal("the default impl does not decide and scan with the core")
	}
	if _, ok := im.newScanner(&logScan{}).(*coreScanner); !ok {
		t.Fatalf("the default impl scans with %T, not the core", im.newScanner(&logScan{}))
	}
	if _, ok := im.codec.(coreCodec); !ok {
		t.Fatalf("the default impl encodes and decodes with %T, not the core", im.codec)
	}
	base, dumps := build(t, Options{}, 2)
	full := fileData(t, base, seg1)
	setFile(t, base, seg1, append(slices.Clone(full), make([]byte, 100)...))
	byCore := reopen(t, copyFS(base), Options{})
	byGo := reopen(t, copyFS(base), goEngine.options(Options{}))
	if got, want := byCore.Recovery(), byGo.Recovery(); !equalInfo(got, want) {
		t.Errorf("Recovery by the core %+v, by the Go engine %+v", got, want)
	}
	if got := dump(t, byCore); got != dump(t, byGo) || got != dumps[2] {
		t.Errorf("dump by the core:\n%s\nwant:\n%s", got, dumps[2])
	}
}
