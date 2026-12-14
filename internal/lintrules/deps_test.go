package lintrules

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"
)

// depguard sees only the direct imports of a file, so the closure of the dependencies of a command is checked here.
func TestCommandDeps(t *testing.T) {
	w := mustLoad(t)
	deps := func(t *testing.T, pkg string, flags ...string) []string {
		t.Helper()
		args := append([]string{"list", "-deps"}, flags...)
		args = append(args, "-f", "{{.ImportPath}}", pkg)
		cmd := exec.CommandContext(t.Context(), "go", args...)
		cmd.Dir = w.root
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, stderr.String())
		}
		return strings.Fields(string(out))
	}

	// release/THIRD_PARTY_NOTICES.in says that only whiteroom has the time zone data.
	for _, flags := range [][]string{nil, {"-tags", "whiteroom_core"}} {
		for _, p := range deps(t, "./cmd/whiteroom-db", flags...) {
			if p == "time/tzdata" {
				t.Errorf("cmd/whiteroom-db %v depends on %s", flags, p)
			}
		}
	}

	// Only the daemon opens the engine.
	for _, p := range deps(t, "./cmd/whiteroom") {
		for _, name := range []string{"logdb", "dbserver", "dbmaint"} {
			x := w.module + "/internal/" + name
			if p == x || strings.HasPrefix(p, x+"/") {
				t.Errorf("cmd/whiteroom depends on %s", p)
			}
		}
	}
}
