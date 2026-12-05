//go:build linux && cgo && whiteroom_core

package logdb

var coreImpl = &impl{name: "core", newDriver: func(db *DB) writeDriver { return &coreDriver{goDriver: goDriver{db}} }}

func defaultImpl() *impl { return coreImpl }
