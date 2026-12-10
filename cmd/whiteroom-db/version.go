package main

import (
	"fmt"
	"runtime/debug"

	"github.com/WhiteRoomLab/whiteroom/internal/dbserver"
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
	return fmt.Sprintf("whiteroom-db %s (commit %s; engine: %s)", version, rev, dbserver.Engine())
}

// vcsRevision is the revision the go command stamped into the binary, with "-dirty" if the tree was modified.
func vcsRevision() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	return revision(info.Settings)
}

func revision(settings []debug.BuildSetting) string {
	rev, dirty := "", false
	for _, s := range settings {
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

const versionUsage = `Usage: whiteroom-db version

Print the version, the commit and the engine of this build.
`

func runVersion(args []string, e env) int {
	flags := newFlagSet("whiteroom-db version", versionUsage, e.stderr)
	if code, ok := parse(flags, args); !ok {
		return code
	}
	printf(e.stdout, "%s\n", versionLine())
	return 0
}
