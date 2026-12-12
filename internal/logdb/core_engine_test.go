//go:build linux && cgo && whiteroom_core

package logdb

import (
	"path"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb/core"
)

// coreEngine runs the write paths of the engine as the instructions of the core: the core says which file operation or
// hook comes next, and the driver does what it says, with the same calls, flags, offsets and reads of crypto/rand as the
// Go driver.
var coreEngine = coreEngineSeeing(nil)

// coreEngineSeeing is coreEngine that calls seen, if not nil, with the operation, each instruction of the core that it
// does, and what came of it, after it has done it; an end comes with the outcome OK. seen may be called from more than
// one goroutine.
func coreEngineSeeing(seen func(runMode, core.Instr, core.Outcome)) engine {
	return engine{name: "core", apply: func(o *Options) {
		im := *coreImpl
		im.newDriver = func(db *DB) writeDriver { return &coreDriver{db: db, seen: seen} }
		o.impl = &im
	}}
}

func TestCoreObjDirName(t *testing.T) {
	for i := range 256 {
		var h [32]byte
		h[0] = byte(i)
		if got, want := objDirName(uint64(i)), path.Dir(objName(h)); got != want {
			t.Errorf("objDirName(%d) = %q, want %q", i, got, want)
		}
	}
}
