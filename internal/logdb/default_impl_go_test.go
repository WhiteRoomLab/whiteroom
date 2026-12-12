//go:build !(linux && cgo && whiteroom_core)

package logdb

const (
	wantDefaultImpl   = "go"
	wantDefaultDriver = "logdb.goDriver"
	wantDefaultCodec  = "logdb.goCodec"
)
