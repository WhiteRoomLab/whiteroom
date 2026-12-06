package main

import (
	"errors"
	"flag"
	"fmt"
	"runtime/debug"
)

// version and commit are set by the release build with -ldflags -X.
var (
	version = "devel"
	commit  = ""
)

// versionLine is the line "whiteroom version" prints.
func versionLine() string {
	rev := commit
	if rev == "" {
		rev = vcsRevision()
	}
	if rev == "" {
		rev = "unknown"
	}
	return fmt.Sprintf("whiteroom %s (commit %s)", version, rev)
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

const versionUsage = `Usage: whiteroom version

Print the version and the commit of this build.
`

func runVersion(args []string, e env) int {
	flags := flag.NewFlagSet("whiteroom version", flag.ContinueOnError)
	flags.SetOutput(e.stderr)
	flags.Usage = func() {
		printf(flags.Output(), "%s", versionUsage)
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() > 0 {
		return usageError(flags, "unexpected argument %q: the command takes no arguments", flags.Arg(0))
	}
	printf(e.stdout, "%s\n", versionLine())
	return 0
}
