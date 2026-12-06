package main

import (
	"fmt"
	"runtime/debug"

	"github.com/WhiteRoomLab/whiteroom/internal/logdb"
)

// version and commit are set by the release build with -ldflags -X.
var (
	version = "devel"
	commit  = ""
)

// versionLine is the line "whiteroom-db version" prints.
func versionLine() string {
	rev := commit
	if rev == "" {
		rev = vcsRevision()
	}
	if rev == "" {
		rev = "unknown"
	}
	return fmt.Sprintf("whiteroom-db %s (commit %s; engine: %s)", version, rev, logdb.Engine())
}

// vcsRevision is the revision the go command stamped into the binary, with "-dirty" if the tree was modified.
func vcsRevision() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	rev, dirty := "", false
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if rev != "" && dirty {
		rev += "-dirty"
	}
	return rev
}

func runVersion(args []string, e env) int {
	if len(args) > 0 {
		printf(e.stderr, "whiteroom-db version: unexpected argument %q: the command takes no arguments\n", args[0])
		return 2
	}
	printf(e.stdout, "%s\n", versionLine())
	return 0
}
