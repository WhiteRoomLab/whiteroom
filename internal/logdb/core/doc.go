// Package core binds the Ada/SPARK core of the log engine (docs 3.6). The core is under ada/.
// The cgo files need linux, cgo and the tag whiteroom_core, and the object that build.sh makes
// (wrcore_linux_<GOARCH>.syso). Only tests use the package until the engine runs on the core.
package core

//go:generate go run gentables.go
