package lintrules

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/yaml"
)

const configFile = ".golangci.yml"

// compileGlob, matches, search and allowed follow depguard v2.2.1, which golangci-lint v2.15.0 uses.

// entry is one allow or deny value. idx is its index in the YAML list, and gostd marks the names that $gostd expands to.
type entry struct {
	s     string
	idx   int
	gostd bool
}

type glob struct {
	raw string
	idx int
	neg bool
	re  *regexp.Regexp
}

type denyPkg struct {
	pkg string
	idx int
}

type rule struct {
	name    string
	line    int
	strict  bool
	globs   []glob
	allow   []entry
	deny    []entry
	denyPkg []denyPkg
	ptr     string
}

type goFile struct {
	abs     string
	rel     string
	imports []string
}

type world struct {
	root     string
	module   string
	rules    []*rule
	files    []goFile
	prodDirs map[string]bool
	pos      map[string]yaml.Position
}

type finding struct{ key, msg string }

var loaded = sync.OnceValues(load)

func mustLoad(t *testing.T) *world {
	t.Helper()
	w, err := loaded()
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func report(t *testing.T, found []finding) {
	t.Helper()
	sort.SliceStable(found, func(i, j int) bool { return found[i].key < found[j].key })
	for _, f := range found {
		t.Error(f.msg)
	}
}

func escapePointer(s string) string {
	return strings.NewReplacer("~", "~0", "/", "~1").Replace(s)
}

func load() (*world, error) {
	root, err := filepath.Abs("../..")
	if err != nil {
		return nil, err
	}
	gomod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return nil, err
	}
	w := &world{root: root, prodDirs: make(map[string]bool)}
	for _, l := range strings.Split(string(gomod), "\n") {
		if m, ok := strings.CutPrefix(l, "module "); ok {
			w.module = strings.TrimSpace(m)
			break
		}
	}
	if w.module == "" {
		return nil, errors.New("go.mod has no module line")
	}
	gostd, err := goStdNames()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(root, configFile))
	if err != nil {
		return nil, err
	}
	js, pos, err := yaml.ToJSON(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", configFile, err)
	}
	w.pos = pos
	if err := w.loadRules(js, gostd); err != nil {
		return nil, err
	}
	if err := w.walk(); err != nil {
		return nil, err
	}
	return w, nil
}

func goStdNames() ([]string, error) {
	out, err := exec.CommandContext(context.Background(), "go", "env", "GOROOT").Output()
	if err != nil {
		return nil, fmt.Errorf("go env GOROOT: %w", err)
	}
	ents, err := os.ReadDir(filepath.Join(strings.TrimSpace(string(out)), "src"))
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range ents {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

type rawRule struct {
	ListMode string   `json:"list-mode"`
	Files    []string `json:"files"`
	Allow    []string `json:"allow"`
	Deny     []struct {
		Pkg  string `json:"pkg"`
		Desc string `json:"desc"`
	} `json:"deny"`
}

func (w *world) loadRules(js []byte, gostd []string) error {
	var doc struct {
		Linters struct {
			Settings struct {
				Depguard map[string]json.RawMessage
			}
		}
	}
	if err := json.Unmarshal(js, &doc); err != nil {
		return err
	}
	dg := doc.Linters.Settings.Depguard
	for k := range dg {
		if k != "rules" {
			return fmt.Errorf("%s: depguard setting %q is not supported by this test", configFile, k)
		}
	}
	dec := json.NewDecoder(bytes.NewReader(dg["rules"]))
	dec.DisallowUnknownFields()
	var raws map[string]rawRule
	if err := dec.Decode(&raws); err != nil {
		return fmt.Errorf("%s: depguard rules: %w", configFile, err)
	}
	names := make([]string, 0, len(raws))
	for n := range raws {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		r, err := w.buildRule(n, raws[n], gostd)
		if err != nil {
			return fmt.Errorf("%s:%d: rule %s: %w", configFile, w.line("/linters/settings/depguard/rules/"+escapePointer(n)), n, err)
		}
		w.rules = append(w.rules, r)
	}
	if w.rule("stdlib-only") == nil || w.rule("no-external-modules") == nil {
		return errors.New("rules stdlib-only and no-external-modules must exist")
	}
	return nil
}

func (w *world) line(ptr string) int { return w.pos[ptr].Line }

func (w *world) rule(name string) *rule {
	for _, r := range w.rules {
		if r.name == name {
			return r
		}
	}
	return nil
}

func (w *world) buildRule(name string, raw rawRule, gostd []string) (*rule, error) {
	r := &rule{name: name, ptr: "/linters/settings/depguard/rules/" + escapePointer(name)}
	r.line = w.line(r.ptr)
	switch raw.ListMode {
	case "strict":
		r.strict = true
	case "lax":
	default:
		return nil, fmt.Errorf("unsupported list-mode %q", raw.ListMode)
	}
	for i, g := range raw.Files {
		cg, err := compileGlob(g, i)
		if err != nil {
			return nil, err
		}
		r.globs = append(r.globs, cg)
	}
	var err error
	if r.allow, err = expandEntries(raw.Allow, gostd); err != nil {
		return nil, err
	}
	pkgs := make([]string, len(raw.Deny))
	for i, d := range raw.Deny {
		pkgs[i] = d.Pkg
		r.denyPkg = append(r.denyPkg, denyPkg{d.Pkg, i})
	}
	if r.deny, err = expandEntries(pkgs, gostd); err != nil {
		return nil, err
	}
	return r, nil
}

func expandEntries(list, gostd []string) ([]entry, error) {
	var out []entry
	for i, s := range list {
		switch {
		case s == "$gostd":
			for _, n := range gostd {
				out = append(out, entry{n, i, true})
			}
		case strings.HasPrefix(s, "$"):
			return nil, fmt.Errorf("unsupported variable %q", s)
		default:
			out = append(out, entry{s, i, false})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].s < out[j].s })
	return out, nil
}

var variable = regexp.MustCompile(`\$[A-Za-z]*`)

func compileGlob(raw string, idx int) (glob, error) {
	g := glob{raw: raw, idx: idx}
	s, neg := strings.CutPrefix(raw, "!")
	g.neg = neg
	for _, v := range variable.FindAllString(s, -1) {
		if v != "$all" && v != "$test" {
			return g, fmt.Errorf("unsupported glob %q", raw)
		}
	}
	s = strings.ReplaceAll(s, "$all", "**/*.go")
	s = strings.ReplaceAll(s, "$test", "**/*_test.go")
	if strings.ContainsAny(s, `?[{\$`) {
		return g, fmt.Errorf("unsupported glob %q", raw)
	}
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(s); i++ {
		switch {
		case strings.HasPrefix(s[i:], "**"):
			b.WriteString(".*")
			i++
		case s[i] == '*':
			b.WriteString("[^/]*")
		default:
			b.WriteString(regexp.QuoteMeta(s[i : i+1]))
		}
	}
	b.WriteString("$")
	g.re = regexp.MustCompile("(?s)" + b.String())
	return g, nil
}

// matches reports whether the rule applies to the file: some positive glob matches (or there is none), and no
// exclusion glob matches.
func (r *rule) matches(abs string) bool {
	positive := false
	hit := false
	for _, g := range r.globs {
		m := g.re.MatchString(abs)
		switch {
		case g.neg && m:
			return false
		case !g.neg:
			positive = true
			hit = hit || m
		}
	}
	return hit || !positive
}

// search looks for p in the sorted list the way depguard does: it picks the one element before the first whose
// text (without a trailing $) is greater than p, and looks at that element only.
func search(list []entry, p string) (bool, int) {
	i := sort.Search(len(list), func(i int) bool { return strings.TrimRight(list[i].s, "$") > p }) - 1
	if i < 0 {
		return false, i
	}
	e := list[i].s
	if strings.HasSuffix(e, "$") {
		return p == strings.TrimSuffix(e, "$"), i
	}
	if !strings.ContainsAny(e, "./") && strings.Contains(p, ".") {
		return false, i
	}
	return strings.HasPrefix(p, e), i
}

// allowed reports whether the rule lets a file import p.
func (r *rule) allowed(p string) bool {
	inA, ai := search(r.allow, p)
	inD, di := search(r.deny, p)
	if r.strict {
		return inA && (!inD || len(r.allow[ai].s) > len(r.deny[di].s))
	}
	return !inD || (inA && len(r.allow[ai].s) > len(r.deny[di].s))
}

func (w *world) walk() error {
	fset := token.NewFileSet()
	return filepath.WalkDir(w.root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if p == w.root {
				return nil
			}
			if name == "testdata" || name == "vendor" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(p, "go.mod")); err == nil {
				return filepath.SkipDir
			} else if !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
			return nil
		}
		f, err := parser.ParseFile(fset, p, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(w.root, p)
		if err != nil {
			return err
		}
		gf := goFile{abs: filepath.ToSlash(p), rel: filepath.ToSlash(rel)}
		seen := make(map[string]bool)
		for _, im := range f.Imports {
			v, err := strconv.Unquote(im.Path.Value)
			if err != nil {
				return err
			}
			if v == "C" {
				v = "unsafe"
			}
			if !seen[v] {
				seen[v] = true
				gf.imports = append(gf.imports, v)
			}
		}
		w.files = append(w.files, gf)
		if !strings.HasSuffix(name, "_test.go") {
			w.prodDirs[path.Dir(gf.rel)] = true
		}
		return nil
	})
}

func (w *world) globFindings() []finding {
	var out []finding
	for _, r := range w.rules {
		for _, g := range r.globs {
			if slicesAny(w.files, func(f goFile) bool { return g.re.MatchString(f.abs) }) {
				continue
			}
			kind := "glob"
			if g.neg {
				kind = "exclusion glob"
			}
			out = append(out, finding{r.name + "\x00" + g.raw, fmt.Sprintf("rule %s (%s:%d): %s %q matches no file",
				r.name, configFile, w.line(fmt.Sprintf("%s/files/%d", r.ptr, g.idx)), kind, g.raw)})
		}
	}
	return out
}

func slicesAny[T any](s []T, f func(T) bool) bool {
	for _, v := range s {
		if f(v) {
			return true
		}
	}
	return false
}

func (w *world) denyFindings() []finding {
	var out []finding
	for _, r := range w.rules {
		for _, d := range r.denyPkg {
			at := fmt.Sprintf("rule %s (%s:%d): deny %q", r.name, configFile, w.line(fmt.Sprintf("%s/deny/%d/pkg", r.ptr, d.idx)), d.pkg)
			key := r.name + "\x00" + d.pkg
			switch {
			case strings.HasSuffix(d.pkg, "/"):
				dir, ok := strings.CutPrefix(d.pkg, w.module+"/")
				if !ok {
					out = append(out, finding{key, at + " must be a package of this module that ends with $, or a directory of it that ends with /"})
					break
				}
				found := false
				for k := range w.prodDirs {
					if strings.HasPrefix(k, dir) {
						found = true
						break
					}
				}
				if !found {
					out = append(out, finding{key, at + " names a directory without a package below it"})
				}
			default:
				rest, ok := strings.CutPrefix(strings.TrimSuffix(d.pkg, "$"), w.module+"/")
				switch {
				case !strings.HasSuffix(d.pkg, "$") || !ok:
					out = append(out, finding{key, at + " must be a package of this module that ends with $, or a directory of it that ends with /"})
				case !w.prodDirs[rest]:
					out = append(out, finding{key, at + " names a directory without a non-test Go file"})
				}
			}
		}
	}
	return out
}

func (w *world) coverageFindings() []finding {
	var out []finding
	for _, f := range w.files {
		covered := false
		for _, r := range w.rules {
			if r.strict && r.name != "no-external-modules" && r.matches(f.abs) {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, finding{f.rel, fmt.Sprintf("%s matches neither rule stdlib-only nor a strict rule of its own", f.rel)})
		}
	}
	return out
}

func (w *world) usedFindings() []finding {
	var out []finding
	for _, r := range w.rules {
		if !r.strict {
			continue
		}
		used := make(map[int]bool)
		for _, f := range w.files {
			if !r.matches(f.abs) {
				continue
			}
			for _, p := range f.imports {
				if ok, i := search(r.allow, p); ok {
					used[r.allow[i].idx] = true
				}
			}
		}
		for _, e := range r.allow {
			if !e.gostd && !used[e.idx] {
				out = append(out, finding{r.name + "\x00" + e.s, fmt.Sprintf("rule %s (%s:%d): allow %q is not used by any file the rule matches",
					r.name, configFile, w.line(fmt.Sprintf("%s/allow/%d", r.ptr, e.idx)), e.s)})
			}
		}
	}
	return out
}

func (w *world) importFindings() []finding {
	var out []finding
	for _, f := range w.files {
		for _, r := range w.rules {
			if !r.matches(f.abs) {
				continue
			}
			for _, p := range f.imports {
				if !r.allowed(p) {
					out = append(out, finding{r.name + "\x00" + f.rel + "\x00" + p, fmt.Sprintf("rule %s (%s:%d): %s imports %q, which the rule does not allow",
						r.name, configFile, r.line, f.rel, p)})
				}
			}
		}
	}
	return out
}

func TestDepguardGlobs(t *testing.T) {
	report(t, mustLoad(t).globFindings())
}

func TestDepguardDenyTargets(t *testing.T) {
	report(t, mustLoad(t).denyFindings())
}

func TestDepguardCoverage(t *testing.T) {
	report(t, mustLoad(t).coverageFindings())
}

func TestDepguardAllowsUsed(t *testing.T) {
	report(t, mustLoad(t).usedFindings())
}

func TestDepguardImports(t *testing.T) {
	report(t, mustLoad(t).importFindings())
}

func entries(ss ...string) []entry {
	out := make([]entry, len(ss))
	for i, s := range ss {
		out[i] = entry{s: s, idx: i}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].s < out[j].s })
	return out
}

func TestDepguardMatch(t *testing.T) {
	ruleOf := func(strict bool, globs ...string) *rule {
		r := &rule{strict: strict}
		for i, g := range globs {
			cg, err := compileGlob(g, i)
			if err != nil {
				t.Fatal(err)
			}
			r.globs = append(r.globs, cg)
		}
		return r
	}
	for _, c := range []struct {
		globs []string
		path  string
		want  bool
	}{
		{[]string{"**/internal/x/*.go"}, "/r/internal/x/a.go", true},
		{[]string{"**/internal/x/*.go"}, "/r/internal/x/y/a.go", false},
		{[]string{"**/internal/x/*.go"}, "/r/internal/xx/a.go", false},
		{[]string{"internal/x/*.go"}, "/r/internal/x/a.go", false},
		{[]string{"**/internal/x/**"}, "/r/internal/x/y/a.go", true},
		{[]string{"$all"}, "/r/a.go", true},
		{[]string{"$all"}, "/r/a.txt", false},
		{[]string{"$all", "!$test"}, "/r/a_test.go", false},
		{[]string{"$all", "!$test"}, "/r/a.go", true},
		{[]string{"!$test"}, "/r/deep/a.go", true},
		{[]string{"!$test"}, "/r/deep/a_test.go", false},
		{[]string{"$test"}, "/r/a_test.go", true},
		{[]string{"$all", "!**/internal/x/*.go"}, "/r/internal/x/a.go", false},
		{[]string{"$all", "!**/internal/x/*.go"}, "/r/internal/x/y/a.go", true},
		{[]string{"**/a/*.go", "**/b/*.go"}, "/r/b/c.go", true},
		{[]string{"**/a/*.go", "!**/b/*.go"}, "/r/b/c.go", false},
	} {
		if got := ruleOf(true, c.globs...).matches(c.path); got != c.want {
			t.Errorf("globs %q on %s = %v, want %v", c.globs, c.path, got, c.want)
		}
	}
	for _, bad := range []string{"a?.go", "a[b].go", "{a,b}.go", `a\b.go`, "$tests", "!$x"} {
		if _, err := compileGlob(bad, 0); err == nil {
			t.Errorf("glob %q is accepted", bad)
		}
	}

	std := []entry{{"archive", 0, true}, {"fmt", 0, true}, {"net", 0, true}, {"vendor", 0, true}}
	list := append(append([]entry{}, std...), entries("github.com/W/w/", "github.com/W/w/internal/a$")...)
	sort.SliceStable(list, func(i, j int) bool { return list[i].s < list[j].s })
	for _, c := range []struct {
		p    string
		want bool
	}{
		{"fmt", true},
		{"net/http", true},
		{"net.example/x", false},
		{"github.com/W/w/b", true},
		{"github.com/W/w/internal/b", false},
		{"github.com/W/w/internal/a", true},
		{"github.com/x/net", false},
		{"golang.org/x/text", false},
		{"zzz", false},
	} {
		if got, _ := search(list, c.p); got != c.want {
			t.Errorf("search %q = %v, want %v", c.p, got, c.want)
		}
	}
	// Only the one element before the first greater one is looked at.
	if ok, _ := search(entries("a/", "a/b$"), "a/c"); ok {
		t.Error(`allow ["a/", "a/b$"] allows "a/c"`)
	}
	if ok, _ := search(entries("a$"), "a/b"); ok {
		t.Error(`"a$" matches "a/b"`)
	}
	if ok, _ := search(nil, "a"); ok {
		t.Error("an empty list matches")
	}

	for _, c := range []struct {
		strict      bool
		allow, deny []string
		p           string
		want        bool
	}{
		{true, []string{"a/"}, nil, "a/b", true},
		{true, []string{"a/"}, nil, "b", false},
		{true, []string{"a/"}, []string{"a/b$"}, "a/b", false},
		{true, []string{"a/"}, []string{"a/b$"}, "a/c", true},
		{true, []string{"a/b/c"}, []string{"a/"}, "a/b/c/d", true},
		{true, []string{"a/"}, []string{"a/"}, "a/b", false},
		{false, nil, nil, "x", true},
		{false, nil, []string{"a/b$"}, "a/b", false},
		{false, nil, []string{"a/b$"}, "a/c", true},
		{false, []string{"a/b/c"}, []string{"a/"}, "a/b/c/d", true},
		{false, []string{"a/"}, []string{"a/b$"}, "a/b", false},
		{false, []string{"a/b$"}, []string{"a/"}, "a/b", true},
	} {
		r := &rule{strict: c.strict, allow: entries(c.allow...), deny: entries(c.deny...)}
		if got := r.allowed(c.p); got != c.want {
			t.Errorf("strict=%v allow=%q deny=%q: allowed(%q) = %v, want %v", c.strict, c.allow, c.deny, c.p, got, c.want)
		}
	}
}
