package lintrules

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var (
	wfKeyRE     = regexp.MustCompile(`^([A-Za-z0-9_-]+):\s*(.*)$`)
	wfJobRE     = regexp.MustCompile(`^([A-Za-z0-9_-]+):$`)
	wfUsesRE    = regexp.MustCompile(`^(?:-\s+)?uses:\s*(\S+)`)
	wfPinnedRE  = regexp.MustCompile(`^[^@\s]+@[0-9a-f]{40}$`)
	wfCommentRE = regexp.MustCompile(`\s+#.*$`)
)

type wfLine struct {
	n, indent int
	text      string
}

func wfBelow(ls []wfLine, i int) []wfLine {
	j := i + 1
	for j < len(ls) && ls[j].indent > ls[i].indent {
		j++
	}
	return ls[i+1 : j]
}

func wfKey(text string) (key, value string, ok bool) {
	m := wfKeyRE.FindStringSubmatch(text)
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}

// checkReleaseWorkflow reads the workflow as lines because internal/yaml cannot read its block scalars. It assumes
// that every level is indented by two spaces, and returns the problems as "<line>: <description>".
func checkReleaseWorkflow(text string) []string {
	var problems []string
	add := func(n int, format string, args ...any) {
		problems = append(problems, fmt.Sprintf("%d: %s", n, fmt.Sprintf(format, args...)))
	}

	var lines []wfLine
	for i, raw := range strings.Split(text, "\n") {
		t := strings.TrimLeft(raw, " ")
		if strings.TrimSpace(t) == "" {
			continue
		}
		if t[0] == '\t' {
			add(i+1, "tab in the indentation")
			continue
		}
		indent := len(raw) - len(t)
		t = strings.TrimSpace(t)
		if t[0] == '#' {
			continue
		}
		lines = append(lines, wfLine{i + 1, indent, wfCommentRE.ReplaceAllString(t, "")})
	}

	uses := 0
	for _, l := range lines {
		m := wfUsesRE.FindStringSubmatch(l.text)
		if m == nil {
			continue
		}
		uses++
		if v := strings.Trim(m[1], `"'`); !wfPinnedRE.MatchString(v) {
			add(l.n, "uses: %s is not pinned to a commit SHA of 40 hex digits", v)
		}
	}
	if uses == 0 {
		add(1, "no uses: line")
	}

	perms := func(l wfLine, value string, kids []wfLine, where string, want []string) {
		if value != "" {
			add(l.n, "%s permissions must be a block, not %q", where, value)
			return
		}
		var got []string
		for _, k := range kids {
			got = append(got, strings.Join(strings.Fields(k.text), " "))
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			add(l.n, "%s permissions are %q, want %q", where, got, want)
		}
	}

	var topPerms, jobsAt []int
	for i, l := range lines {
		if l.indent != 0 {
			continue
		}
		switch k, _, _ := wfKey(l.text); k {
		case "permissions":
			topPerms = append(topPerms, i)
		case "jobs":
			jobsAt = append(jobsAt, i)
		}
	}

	if len(topPerms) != 1 {
		add(1, "want one top-level permissions:, have %d", len(topPerms))
	} else {
		l := lines[topPerms[0]]
		_, v, _ := wfKey(l.text)
		perms(l, v, wfBelow(lines, topPerms[0]), "top-level", []string{"contents: read"})
	}

	if len(jobsAt) != 1 {
		add(1, "want one jobs:, have %d", len(jobsAt))
		return problems
	}
	kids := wfBelow(lines, jobsAt[0])
	jobs := 0
	for k := 0; k < len(kids); {
		l := kids[k]
		m := wfJobRE.FindStringSubmatch(l.text)
		if l.indent != 2 || m == nil {
			add(l.n, "%q is not a job", l.text)
			k++
			continue
		}
		jobs++
		name := m[1]
		body := wfBelow(kids, k)
		k += 1 + len(body)

		where := "job " + name + ":"
		hasPerms, hasTimeout := false, false
		for b, bl := range body {
			if bl.indent != 4 {
				continue
			}
			key, v, ok := wfKey(bl.text)
			if !ok {
				continue
			}
			switch key {
			case "permissions":
				hasPerms = true
				if name != "publish" {
					add(bl.n, "job %s: permissions: is only for publish", name)
					continue
				}
				perms(bl, v, wfBelow(body, b), where, []string{"contents: write", "id-token: write", "attestations: write"})
			case "timeout-minutes":
				if v != "" {
					hasTimeout = true
				}
			}
		}
		if name == "publish" && !hasPerms {
			add(l.n, "job publish has no permissions:")
		}
		if !hasTimeout {
			add(l.n, "job %s has no timeout-minutes", name)
		}
	}
	if jobs == 0 {
		add(lines[jobsAt[0]].n, "no job under jobs:")
	}
	return problems
}

func readReleaseWorkflow(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestReleaseWorkflow(t *testing.T) {
	for _, p := range checkReleaseWorkflow(readReleaseWorkflow(t)) {
		t.Errorf("release.yml:%s", p)
	}
}

func wfEdit(re string, f func(match string) string) func(string) string {
	r := regexp.MustCompile(re)
	return func(s string) string {
		loc := r.FindStringIndex(s)
		if loc == nil {
			return s
		}
		return s[:loc[0]] + f(s[loc[0]:loc[1]]) + s[loc[1]:]
	}
}

func wfEditAll(re string, f func(match string) string) func(string) string {
	r := regexp.MustCompile(re)
	return func(s string) string { return r.ReplaceAllStringFunc(s, f) }
}

func wfConst(s string) func(string) string { return func(string) string { return s } }

func wfAppend(s string) func(string) string { return func(m string) string { return m + s } }

func wfReverseLines(m string) string {
	ls := strings.SplitAfter(m, "\n")
	slices.Reverse(ls)
	return strings.Join(ls, "")
}

func TestReleaseWorkflowRules(t *testing.T) {
	base := readReleaseWorkflow(t)
	const timeout = `(?m)^    timeout-minutes:.*\n`
	const publishPerms = `(?m)^    permissions:\n(?:      .*\n)+`

	cases := []struct {
		name   string
		mutate func(string) string
		want   string
	}{
		{"tag instead of a SHA", wfEdit(`@[0-9a-f]{40}`, wfConst("@v7")), "not pinned"},
		{"SHA of 39 digits", wfEdit(`@[0-9a-f]{40}`, func(m string) string { return m[:len(m)-1] }), "not pinned"},
		{"no uses", wfEditAll(`(?m)^.*\buses:.*\n`, wfConst("")), "no uses:"},
		{"more top-level permissions", wfEdit(`(?m)^permissions:\n  contents:.*\n`, wfAppend("  packages: write\n")), "top-level permissions are"},
		{"inline top-level permissions", wfEdit(`(?m)^permissions:\n  contents:.*\n`, wfConst("permissions: read-all\n")), "top-level permissions must be a block"},
		{"permissions in build", wfEdit(timeout, wfAppend("    permissions:\n      contents: read\n")), "only for publish"},
		{"publish with one more", wfEdit(`(?m)^      attestations:.*\n`, wfAppend("      packages: write\n")), "job publish: permissions are"},
		{"publish with one less", wfEdit(`(?m)^      id-token:.*\n`, wfConst("")), "job publish: permissions are"},
		{"inline publish permissions", wfEdit(publishPerms, wfConst("    permissions: write-all\n")), "job publish: permissions must be a block"},
		{"no publish permissions", wfEdit(publishPerms, wfConst("")), "job publish has no permissions:"},
		{"no timeout", wfEdit(timeout, wfConst("")), "no timeout-minutes"},
		{"empty timeout", wfEdit(timeout, wfConst("    timeout-minutes:\n")), "no timeout-minutes"},
		{"no jobs", wfEdit(`(?m)^jobs:`, wfConst("jobz:")), "want one jobs:"},
		{"tab", wfEdit(`(?m)^    timeout-minutes`, wfConst("\ttimeout-minutes")), "tab in the indentation"},
		{"other values and order", wfEditAll(timeout, wfConst("    timeout-minutes: 45 # changed\n")), ""},
		{"permissions in another order", wfEdit(publishPerms, func(m string) string {
			head, rest, _ := strings.Cut(m, "\n")
			return head + "\n" + wfReverseLines(rest)
		}), ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mutated := c.mutate(base)
			if mutated == base {
				t.Fatal("the change did not change release.yml")
			}
			got := strings.Join(checkReleaseWorkflow(mutated), "\n")
			if c.want == "" {
				if got != "" {
					t.Errorf("problems in a valid workflow:\n%s", got)
				}
				return
			}
			if !strings.Contains(got, c.want) {
				t.Errorf("problems do not contain %q:\n%s", c.want, got)
			}
		})
	}

	t.Run("minimal", func(t *testing.T) {
		minimal := "name: x\npermissions:\n  contents: read\njobs:\n  publish:\n    timeout-minutes: 5\n" +
			"    permissions:\n      contents: write\n      id-token: write\n      attestations: write\n" +
			"    steps:\n      - uses: a/b@" + strings.Repeat("a", 40) + " # v1\n"
		if got := checkReleaseWorkflow(minimal); len(got) != 0 {
			t.Errorf("problems in a valid workflow: %q", got)
		}
		if got := checkReleaseWorkflow(""); len(got) == 0 {
			t.Error("no problem in an empty file")
		}
	})
}
