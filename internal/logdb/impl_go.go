//go:build !(linux && cgo && whiteroom_core)

package logdb

func defaultImpl() *impl { return goImpl }
