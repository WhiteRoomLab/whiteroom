package lintrules

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var (
	nixTitle = regexp.MustCompile(`^\s*title = "(.*)";\s*$`)
	nixCat   = regexp.MustCompile(`^\s*text = "cat \$\{\.\./(.*)\}";\s*$`)
)

// checkNotices checks files against the sections of release.nix and the In: lines of THIRD_PARTY_NOTICES.in; files maps
// the path of each license file of a package of the dependencies to the commands that have the package.
func checkNotices(files map[string][]string, releaseNix, notices string) []string {
	var problems []string
	sectionOf := map[string]string{}
	title, haveTitle := "", false
	for i, line := range strings.Split(releaseNix, "\n") {
		if m := nixTitle.FindStringSubmatch(line); m != nil {
			title, haveTitle = m[1], true
			continue
		}
		m := nixCat.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		file := m[1]
		switch {
		case !haveTitle:
			problems = append(problems, fmt.Sprintf("release.nix:%d: the section of %s has no title before it", i+1, file))
			continue
		case strings.Contains(title, "${"):
			problems = append(problems, fmt.Sprintf("release.nix:%d: the title %q of %s is not a literal", i+1, title, file))
			continue
		}
		sectionOf[file] = title
		if _, ok := files[file]; !ok {
			problems = append(problems, fmt.Sprintf("release.nix:%d: the section %q takes %s, which is not a license file "+
				"of a package that the commands depend on", i+1, title, file))
		}
	}

	noticeLines := strings.Split(notices, "\n")
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	for _, p := range paths {
		title, ok := sectionOf[p]
		if !ok {
			problems = append(problems, fmt.Sprintf("%s: no section of release.nix takes this license file", p))
			continue
		}
		at := slices.Index(noticeLines, "  "+title)
		if at < 0 {
			problems = append(problems, fmt.Sprintf("THIRD_PARTY_NOTICES.in: no line %q for the section of %s", "  "+title, p))
			continue
		}
		if at+1 >= len(noticeLines) {
			problems = append(problems, fmt.Sprintf("THIRD_PARTY_NOTICES.in: no In: line after %q", title))
			continue
		}
		in, ok := strings.CutPrefix(strings.TrimSpace(noticeLines[at+1]), "In: ")
		in, dot := strings.CutSuffix(in, ".")
		if !ok || !dot {
			problems = append(problems,
				fmt.Sprintf("THIRD_PARTY_NOTICES.in:%d: the line after %q is not \"In: ....\"", at+2, title))
			continue
		}
		got := strings.Split(in, ", ")
		want := slices.Clone(files[p])
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			problems = append(problems, fmt.Sprintf("THIRD_PARTY_NOTICES.in:%d: %q is in %v, but %s is in the packages of %v",
				at+2, title, got, p, want))
		}
	}
	return problems
}

func TestThirdPartyNotices(t *testing.T) {
	w := mustLoad(t)
	// The two builds of release/release.nix.
	deps := map[string][]string{
		"whiteroom": goListDeps(t, w.root, []string{"CGO_ENABLED=0"}, "./cmd/whiteroom"),
		"whiteroom-db": goListDeps(t, w.root, []string{"CGO_ENABLED=1"}, "./cmd/whiteroom-db",
			"-tags", "whiteroom_core,osusergo,netgo"),
	}
	files := map[string][]string{}
	for _, cmd := range []string{"whiteroom", "whiteroom-db"} {
		for _, p := range deps[cmd] {
			rel, ok := strings.CutPrefix(p, w.module)
			if !ok || (rel != "" && !strings.HasPrefix(rel, "/")) {
				continue
			}
			dir := strings.TrimPrefix(rel, "/")
			entries, err := os.ReadDir(filepath.Join(w.root, filepath.FromSlash(dir)))
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				if !e.IsDir() && strings.Contains(e.Name(), "LICENSE") {
					f := path.Join(dir, e.Name())
					if !slices.Contains(files[f], cmd) {
						files[f] = append(files[f], cmd)
					}
				}
			}
		}
	}
	if len(files) == 0 {
		t.Fatal("no license file in the packages of the dependencies")
	}

	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(w.root, "release", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for _, p := range checkNotices(files, read("release.nix"), read("THIRD_PARTY_NOTICES.in")) {
		t.Error(p)
	}
}

func TestThirdPartyNoticesRules(t *testing.T) {
	const (
		goSection = "    {\n      title = \"Go ${go.version}\";\n      text = \"tar -xzOf ${go.src} go/LICENSE\";\n    }\n"
		nixA      = "    {\n      title = \"Alpha\";\n      text = \"cat ${../internal/a/A-LICENSE.txt}\";\n    }\n"
		nixB      = "    {\n      title = \"Beta\";\n      text = \"cat ${../internal/b/B-LICENSE.txt}\";\n    }\n"
		notices   = "  Go 1\n      In: whiteroom, whiteroom-db.\n" +
			"  Alpha\n      In: whiteroom.\n      The tables.\n" +
			"  Beta\n      In: whiteroom, whiteroom-db.\n      The text.\n"
	)
	files := func() map[string][]string {
		return map[string][]string{
			"internal/a/A-LICENSE.txt": {"whiteroom"},
			"internal/b/B-LICENSE.txt": {"whiteroom", "whiteroom-db"},
		}
	}
	nix := goSection + nixA + nixB

	cases := []struct {
		name    string
		files   func() map[string][]string
		nix     string
		notices string
		want    string
	}{
		{"fine", files, nix, notices, ""},
		{"commands in another order", files, nix,
			strings.Replace(notices, "whiteroom, whiteroom-db.\n      The text",
				"whiteroom-db, whiteroom.\n      The text", 1), ""},
		{"a license file without a section", func() map[string][]string {
			m := files()
			m["internal/c/C-LICENSE.txt"] = []string{"whiteroom"}
			return m
		}, nix, notices, "internal/c/C-LICENSE.txt: no section"},
		{"a section of a file that is not a dependency", files,
			nix + strings.ReplaceAll(nixA, "internal/a/A-", "internal/d/D-"), notices, "internal/d/D-LICENSE.txt, which is not"},
		{"a title that the notices lack", files, nix,
			strings.Replace(notices, "  Alpha\n", "  Alphabet\n", 1), `no line "  Alpha"`},
		{"a title that is not at the start of the line", files, nix,
			strings.Replace(notices, "  Alpha\n", "Alpha\n", 1), `no line "  Alpha"`},
		{"no In: line", files, nix,
			strings.Replace(notices, "      In: whiteroom.\n", "", 1), `is not "In: ...."`},
		{"no In: line at the end", files, nix,
			"  Go 1\n      In: whiteroom, whiteroom-db.\n  Alpha\n  Beta", `no In: line after "Beta"`},
		{"In: without the period", files, nix,
			strings.Replace(notices, "In: whiteroom.\n", "In: whiteroom\n", 1), `is not "In: ...."`},
		{"a command that the package lacks", files, nix,
			strings.Replace(notices, "In: whiteroom.\n", "In: whiteroom, whiteroom-db.\n", 1),
			`"Alpha" is in [whiteroom whiteroom-db]`},
		{"a command that the notices lack", files, nix,
			strings.Replace(notices, "In: whiteroom, whiteroom-db.\n      The text", "In: whiteroom.\n      The text", 1),
			`"Beta" is in [whiteroom]`},
		{"a title that is not a literal", files,
			goSection + nixA + strings.Replace(nixB, `"Beta"`, `"Beta ${x}"`, 1), notices, "is not a literal"},
		{"a section with no title before it", files,
			nixB[strings.Index(nixB, "      text"):] + nixA, notices, "has no title"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := checkNotices(c.files(), c.nix, c.notices)
			if c.want == "" {
				if len(got) != 0 {
					t.Fatalf("problems for a good input: %q", got)
				}
				return
			}
			if !slices.ContainsFunc(got, func(p string) bool { return strings.Contains(p, c.want) }) {
				t.Fatalf("want a problem with %q, got %q", c.want, got)
			}
		})
	}
}
