//go:build linux && cgo && whiteroom_core

package main

// coreBuildTag is the tag with which TestProcesses builds the daemon, so that it runs the engine that this test binary does.
const (
	coreBuildTag = "whiteroom_core"
	daemonEngine = "core"
)
