//go:build darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd

package main

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

const wpSampleDir = "../../internal/wpimport/testdata" // the sample WordPress site of internal/wpimport

var (
	wpSampleXML      = filepath.Join(wpSampleDir, "site.xml")
	wpSampleSchema   = filepath.Join(wpSampleDir, "schema.yaml")
	wpSampleSnapshot = filepath.Join(wpSampleDir, "site-rest.json")
)

// wpPNG is a PNG of w by h pixels that does not change with the version of Go: its data is not compressed.
func wpPNG(t *testing.T, w, h int, seed byte) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, color.NRGBA{R: byte(x) + seed, G: byte(y), B: seed, A: 255})
		}
	}
	var b bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.NoCompression}).Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// wpUploads writes the copy of the uploads of the sample site, which has the logo and the icon, into a new directory.
func wpUploads(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "uploads")
	if err := os.MkdirAll(filepath.Join(dir, "2026", "10"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"logo.png": wpPNG(t, 48, 16, 1), "icon.png": wpPNG(t, 16, 16, 2)} {
		if err := os.WriteFile(filepath.Join(dir, "2026", "10", name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// wpProposeSample proposes the settings of the sample site into the directory work.
func wpProposeSample(t *testing.T, work string) (stdout string) {
	t.Helper()
	code, stdout, stderr := runCmd(t, "wordpress", "propose", "-schema", wpSampleSchema, "-snapshot", wpSampleSnapshot,
		wpSampleXML, work)
	if code != 0 {
		t.Fatalf("whiteroom wordpress propose = %d, with stderr:\n%s", code, stderr)
	}
	return stdout
}

func wpImportArgs(t *testing.T, xml, work, site string, extra ...string) []string {
	t.Helper()
	return append(append([]string{"wordpress", "import"}, extra...), xml, work, site)
}

// wpEditSettings changes the settings file in work with edit, which gets its top-level object.
func wpEditSettings(t *testing.T, work string, edit func(settings map[string]any)) {
	t.Helper()
	path := filepath.Join(work, "settings.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var settings map[string]any
	if err := json.Unmarshal(data, &settings); err != nil {
		t.Fatal(err)
	}
	edit(settings)
	if data, err = json.Marshal(settings); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// wpTree returns the contents of the files under dir, by slash path, with "/" for each directory.
func wpTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := make(map[string]string)
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			out[filepath.ToSlash(rel)+"/"] = ""
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			out[filepath.ToSlash(rel)] = "-> " + target
			return err
		}
		b, err := os.ReadFile(path)
		out[filepath.ToSlash(rel)] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func wpNames(t *testing.T, dir string) []string {
	t.Helper()
	names, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, n := range names {
		out = append(out, n.Name())
	}
	return out
}

func wpExists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Lstat(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return err == nil
}

var createdByPattern = regexp.MustCompile(`"createdBy":"(usr_[^"]+)"`)

// wpCreators returns the IDs of the accounts that created the entries in the site directory site.
func wpCreators(t *testing.T, site string) []string {
	t.Helper()
	names, err := filepath.Glob(filepath.Join(site, "entries", "*.json"))
	if err != nil || len(names) == 0 {
		t.Fatalf("no entries in %s (%v)", site, err)
	}
	var ids []string
	for _, name := range names {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		m := createdByPattern.FindSubmatch(data)
		if m == nil {
			t.Fatalf("%s has no createdBy:\n%s", name, data)
		}
		if id := string(m[1]); !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

func TestWordPressImport(t *testing.T) {
	base := t.TempDir()
	work, site, site2 := filepath.Join(base, "work"), filepath.Join(base, "site"), filepath.Join(base, "site2")
	uploads := wpUploads(t)

	stdout := wpProposeSample(t, work)
	if want := "wrote the proposed settings to " + filepath.Join(work, "settings.json") + ": "; !strings.HasPrefix(stdout, want) {
		t.Errorf("propose stdout = %q, want it to start with %q", stdout, want)
	}
	if !regexp.MustCompile(`(?m)^report: \d+ review notes?, \d+ changed notes?, \d+ skipped notes?, in ` +
		regexp.QuoteMeta(filepath.Join(work, "propose.txt")) + `$`).MatchString(stdout) {
		t.Errorf("propose stdout has no summary of the report:\n%s", stdout)
	}
	want := []string{"propose.json", "propose.txt", "rest.json", "schema.yaml", "settings.json"}
	if got := wpNames(t, work); !slices.Equal(got, want) {
		t.Fatalf("WORK after propose has %v, want %v", got, want)
	}
	schema, err := os.ReadFile(wpSampleSchema)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(work, "schema.yaml")); !bytes.Equal(got, schema) {
		t.Errorf("WORK/schema.yaml is not the schema file that -schema gave")
	}

	code, stdout, stderr := runCmd(t, wpImportArgs(t, wpSampleXML, work, site, "-theme", exampleTheme, "-uploads", uploads)...)
	if code != 0 || stderr != "" {
		t.Fatalf("whiteroom wordpress import = %d, with stderr:\n%s", code, stderr)
	}
	if !strings.HasPrefix(stdout, "imported "+wpSampleXML+" into "+site+"\nreport: ") ||
		!strings.HasSuffix(stdout, ", in "+filepath.Join(work, "import.txt")+"\n") {
		t.Errorf("import stdout = %q", stdout)
	}
	tree := wpTree(t, site)
	for _, name := range []string{"site/settings.json", "site/schema.yaml"} {
		if _, ok := tree[name]; !ok {
			t.Errorf("SITE has no %s", name)
		}
	}
	counts := make(map[string]int)
	for name := range tree {
		if dir, rest, ok := strings.Cut(name, "/"); ok && rest != "" {
			counts[dir]++
		}
	}
	if counts["entries"] == 0 || counts["revisions"] == 0 || counts["files"] != 2 {
		t.Errorf("SITE has entries/%d, revisions/%d and files/%d, want some of the first two and 2 originals", counts["entries"],
			counts["revisions"], counts["files"])
	}
	if _, ok := tree["theme/"]; ok {
		t.Errorf("the theme was copied into SITE")
	}
	want = []string{"import.json", "import.txt", "propose.json", "propose.txt", "rest.json", "schema.yaml", "settings.json"}
	if got := wpNames(t, work); !slices.Equal(got, want) {
		t.Errorf("WORK after import has %v, want %v", got, want)
	}

	// The same input makes the same account, and the import replaces the report of the earlier run.
	if err := os.WriteFile(filepath.Join(work, "import.txt"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, stderr = runCmd(t, wpImportArgs(t, wpSampleXML, work, site2, "-theme", exampleTheme, "-uploads", uploads)...)
	if code != 0 {
		t.Fatalf("the second whiteroom wordpress import = %d, with stderr:\n%s", code, stderr)
	}
	if got, _ := os.ReadFile(filepath.Join(work, "import.txt")); string(got) == "old" {
		t.Errorf("the second import did not replace WORK/import.txt")
	}
	first, second := wpCreators(t, site), wpCreators(t, site2)
	if len(first) != 1 || !slices.Equal(first, second) {
		t.Errorf("the entries are created by %v, then by %v; want one account ID, the same", first, second)
	}
	if !slices.Equal(wpNames(t, site), wpNames(t, site2)) {
		t.Errorf("the two imports made different directories")
	}
}

func TestWordPressUsage(t *testing.T) {
	code, stdout, stderr := runCmd(t, "wordpress", "help")
	if code != 0 || stderr != "" || stdout != wordpressUsage {
		t.Errorf("whiteroom wordpress help = %d, with stdout %q and stderr %q", code, stdout, stderr)
	}
	for _, arg := range []string{"-h", "-help", "--help"} {
		if code, stdout, _ := runCmd(t, "wordpress", arg); code != 0 || stdout != wordpressUsage {
			t.Errorf("whiteroom wordpress %s = %d, with stdout %q", arg, code, stdout)
		}
	}
	code, stdout, stderr = runCmd(t, "wordpress", "propose", "-h")
	if code != 0 || stdout != "" || !strings.HasPrefix(stderr, wordpressProposeUsage) {
		t.Errorf("whiteroom wordpress propose -h = %d, with stdout %q and stderr:\n%s", code, stdout, stderr)
	}
	for _, name := range []string{"-rest", "-rest-api URL", "-schema FILE", "-snapshot FILE"} {
		if !strings.Contains(stderr, "\n  "+name+"\n") {
			t.Errorf("the usage of whiteroom wordpress propose has no flag %s:\n%s", name, stderr)
		}
	}
	code, stdout, stderr = runCmd(t, "wordpress", "import", "-h")
	if code != 0 || stdout != "" || !strings.HasPrefix(stderr, wordpressImportUsage) {
		t.Errorf("whiteroom wordpress import -h = %d, with stdout %q and stderr:\n%s", code, stdout, stderr)
	}
	for _, name := range []string{"-download", "-download-host HOST", "-theme DIR", "-uploads DIR"} {
		if !strings.Contains(stderr, "\n  "+name+"\n") {
			t.Errorf("the usage of whiteroom wordpress import has no flag %s:\n%s", name, stderr)
		}
	}
	for _, line := range []string{"whiteroom wordpress propose [flags] WXR WORK", "whiteroom wordpress import [flags] WXR WORK SITE"} {
		if !strings.Contains(usage, "\n  "+line+"\n") {
			t.Errorf("the list of the commands has no %s:\n%s", line, usage)
		}
	}
	if !strings.Contains(usage, `"whiteroom wordpress propose -h"`) || !strings.Contains(usage, `"whiteroom wordpress import -h"`) {
		t.Errorf("the list of the commands does not point to the flags of the two subcommands:\n%s", usage)
	}

	base := t.TempDir()
	work, site := filepath.Join(base, "work"), filepath.Join(base, "site")
	wpProposeSample(t, work)
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"alone", []string{"wordpress"}, "Usage:\n  whiteroom wordpress propose"},
		{"unknown", []string{"wordpress", "x"}, "whiteroom wordpress: unknown subcommand \"x\"\nRun \"whiteroom help\" for usage.\n"},
		{"propose without arguments", []string{"wordpress", "propose"}, "whiteroom wordpress propose: give the WXR and the work"},
		{"propose with one", []string{"wordpress", "propose", wpSampleXML}, "whiteroom wordpress propose: give the WXR and the work"},
		{"propose with three", []string{"wordpress", "propose", wpSampleXML, work, site}, "whiteroom wordpress propose: give the WXR and the work"},
		{"propose with a flag after", []string{"wordpress", "propose", wpSampleXML, work, "-rest"},
			"whiteroom wordpress propose: give the WXR and the work"},
		{"propose -rest with -snapshot", []string{"wordpress", "propose", "-rest", "-snapshot", wpSampleSnapshot, wpSampleXML, work},
			"whiteroom wordpress propose: -snapshot cannot be given with -rest or -rest-api"},
		{"propose -rest-api with -snapshot", []string{"wordpress", "propose", "-rest-api", "https://example.com/wp-json/", "-snapshot",
			wpSampleSnapshot, wpSampleXML, work}, "whiteroom wordpress propose: -snapshot cannot be given with -rest or -rest-api"},
		{"propose unknown flag", []string{"wordpress", "propose", "-x"}, "flag provided but not defined: -x"},
		{"import with two", []string{"wordpress", "import", "-theme", exampleTheme, "-download", wpSampleXML, work},
			"whiteroom wordpress import: give the WXR, the work directory WORK and the new site directory SITE"},
		{"import with four", []string{"wordpress", "import", "-theme", exampleTheme, "-download", wpSampleXML, work, site, site},
			"whiteroom wordpress import: give the WXR, the work directory WORK and the new site directory SITE"},
		{"import with a flag after", []string{"wordpress", "import", wpSampleXML, work, site, "-download"},
			"whiteroom wordpress import: give the WXR, the work directory WORK and the new site directory SITE"},
		{"import without theme", []string{"wordpress", "import", "-download", wpSampleXML, work, site},
			"whiteroom wordpress import: no theme: give -theme"},
		{"import without media", []string{"wordpress", "import", "-theme", exampleTheme, wpSampleXML, work, site},
			"whiteroom wordpress import: no source of the media: give -uploads or -download"},
		{"import -download-host without -download", []string{"wordpress", "import", "-theme", exampleTheme, "-uploads", "u",
			"-download-host", "cdn.example.com", wpSampleXML, work, site}, "whiteroom wordpress import: -download-host needs -download"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := runCmd(t, tt.args...)
			if code != 2 || stdout != "" || !strings.Contains(stderr, tt.want) {
				t.Errorf("whiteroom %s = %d, with stdout %q and stderr:\n%s\nwant 2 and %q", strings.Join(tt.args, " "), code, stdout,
					stderr, tt.want)
			}
		})
	}
	if wpExists(t, site) {
		t.Errorf("a usage error made SITE")
	}
}

func TestWordPressDirectories(t *testing.T) {
	base := t.TempDir()
	work, site := filepath.Join(base, "work"), filepath.Join(base, "site")
	wpProposeSample(t, work)
	uploads := wpUploads(t)
	importArgs := func(work, site string) []string {
		return wpImportArgs(t, wpSampleXML, work, site, "-theme", exampleTheme, "-uploads", uploads)
	}
	proposeArgs := func(work string) []string {
		return []string{"wordpress", "propose", "-snapshot", wpSampleSnapshot, wpSampleXML, work}
	}

	file := filepath.Join(base, "file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	full := filepath.Join(base, "full")
	if err := os.MkdirAll(filepath.Join(full, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(full, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	orphan := filepath.Join(base, "no", "parent")
	before := wpTree(t, base)

	tests := []struct {
		name string
		args []string
		want string
	}{
		{"propose WORK is a file", proposeArgs(file), file + " is not a directory"},
		{"propose WORK is not empty", proposeArgs(full), full + " is not empty"},
		{"propose WORK has no parent", proposeArgs(orphan), "no such file or directory"},
		{"import SITE is a file", importArgs(work, file), file + " is not a directory"},
		{"import SITE is not empty", importArgs(work, full), full + " is not empty"},
		{"import SITE has no parent", importArgs(work, orphan), "no such file or directory"},
		{"import WORK is missing", importArgs(filepath.Join(base, "none"), site), "no such file or directory"},
		{"import WORK is a file", importArgs(file, site), file + " is not a directory"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := runCmd(t, tt.args...)
			if code != 1 || stdout != "" || !strings.Contains(stderr, tt.want) ||
				!strings.HasPrefix(stderr, "whiteroom wordpress ") {
				t.Errorf("whiteroom %s = %d, with stdout %q and stderr:\n%s\nwant 1 and %q", strings.Join(tt.args, " "), code, stdout,
					stderr, tt.want)
			}
			if after := wpTree(t, base); !equalTrees(before, after) {
				t.Errorf("the command changed what is in %s:\nbefore: %v\nafter:  %v", base, before, after)
			}
		})
	}
}

// TestWordPressThroughLink runs propose and import with WORK and SITE as link/../name, where link is a symbolic link to
// a directory: they use the directory that the kernel takes the path for, not the one that the cleaned path names.
func TestWordPressThroughLink(t *testing.T) {
	base := t.TempDir()
	sep := string(filepath.Separator)
	if err := os.MkdirAll(filepath.Join(base, "a", "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "a", "b"), filepath.Join(base, "link")); err != nil {
		t.Fatal(err)
	}
	via := func(name string) string { return base + sep + "link" + sep + ".." + sep + name } // not filepath.Join, which cleans
	work, site := via("work"), via("site")
	realWork, realSite := filepath.Join(base, "a", "work"), filepath.Join(base, "a", "site")

	wpProposeSample(t, work)
	if got, want := wpNames(t, realWork), []string{"propose.json", "propose.txt", "rest.json", "schema.yaml", "settings.json"}; !slices.Equal(got, want) {
		t.Fatalf("the directory of WORK has %v after propose, want %v", got, want)
	}
	wpEditSettings(t, realWork, func(settings map[string]any) { settings["site"].(map[string]any)["timeZone"] = "Asia/Tokyo" })

	code, stdout, stderr := runCmd(t, wpImportArgs(t, wpSampleXML, work, site, "-theme", exampleTheme, "-uploads", wpUploads(t))...)
	if code != 0 || stderr != "" {
		t.Fatalf("whiteroom wordpress import %s %s = %d, with stderr:\n%s", work, site, code, stderr)
	}
	if !strings.HasPrefix(stdout, "imported "+wpSampleXML+" into "+site+"\nreport: ") ||
		!strings.HasSuffix(stdout, ", in "+work+sep+"import.txt\n") {
		t.Errorf("import stdout = %q", stdout)
	}
	if !wpExists(t, filepath.Join(realWork, "import.txt")) {
		t.Errorf("import wrote no import.txt in the directory of WORK")
	}
	for _, name := range []string{"site/settings.json", "files"} {
		if !wpExists(t, filepath.Join(realSite, name)) {
			t.Errorf("the directory of SITE has no %s", name)
		}
	}
	for _, name := range []string{"work", "site"} {
		if wpExists(t, filepath.Join(base, name)) {
			t.Errorf("%s was made next to the link, not next to what it points to", name)
		}
	}
}

func equalTrees(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

// TestWordPressSameDirectory checks that SITE is refused if it is the directory WORK, however it is spelled: by what the
// two directories are, not by their names.
func TestWordPressSameDirectory(t *testing.T) {
	base := t.TempDir()
	uploads := wpUploads(t)
	work := filepath.Join(base, "work")
	wpProposeSample(t, work)
	empty := filepath.Join(base, "empty")
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(work, link); err != nil {
		t.Fatal(err)
	}
	emptyLink := filepath.Join(base, "empty-link")
	if err := os.Symlink(empty, emptyLink); err != nil {
		t.Fatal(err)
	}
	before := wpTree(t, base)

	tests := []struct{ name, work, site string }{
		{"trailing slash", work, work + string(filepath.Separator)},
		{"dot dot", work, filepath.Join(base, "work", "..", "work")},
		{"symlink", work, link},
		{"symlink the other way", link, work},
		{"an empty directory", empty, empty + string(filepath.Separator)},
		{"a symlink to an empty directory", emptyLink, empty},
		{"an empty directory with dot dot", empty, filepath.Join(empty, "..", "empty")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := runCmd(t, wpImportArgs(t, wpSampleXML, tt.work, tt.site, "-theme", exampleTheme, "-uploads", uploads)...)
			if code != 1 || stdout != "" || !strings.Contains(stderr, "is the work directory") {
				t.Errorf("whiteroom wordpress import = %d, with stdout %q and stderr:\n%s\nwant 1 and \"is the work directory\"", code,
					stdout, stderr)
			}
			if after := wpTree(t, base); !equalTrees(before, after) {
				t.Errorf("the command changed what is in %s", base)
			}
		})
	}
}

func TestWordPressSettingsErrors(t *testing.T) {
	base := t.TempDir()
	work, site := filepath.Join(base, "work"), filepath.Join(base, "site")
	wpProposeSample(t, work)
	uploads := wpUploads(t)
	args := wpImportArgs(t, wpSampleXML, work, site, "-theme", exampleTheme, "-uploads", uploads)

	wpEditSettings(t, work, func(settings map[string]any) { settings["site"].(map[string]any)["foo"] = "x" })
	code, stdout, stderr := runCmd(t, args...)
	re := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(filepath.Join(work, "settings.json")) + `:\d+:\d+: /site/foo: unknown key$`)
	if code != 1 || stdout != "" || !re.MatchString(stderr) {
		t.Errorf("whiteroom wordpress import with an unknown key = %d, with stdout %q and stderr:\n%s", code, stdout, stderr)
	}
	if wpExists(t, site) {
		t.Errorf("SITE exists after the settings were refused")
	}

	if err := os.WriteFile(filepath.Join(work, "settings.json"), []byte("{\n  \"site\": {,}\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, stderr = runCmd(t, args...)
	if code != 1 || !strings.HasPrefix(stderr, filepath.Join(work, "settings.json")+":2:") {
		t.Errorf("whiteroom wordpress import with a settings file that is not JSON = %d, with stderr:\n%s", code, stderr)
	}

	if err := os.Remove(filepath.Join(work, "settings.json")); err != nil {
		t.Fatal(err)
	}
	code, _, stderr = runCmd(t, args...)
	if code != 1 || !strings.HasPrefix(stderr, "whiteroom wordpress import: open "+filepath.Join(work, "settings.json")) {
		t.Errorf("whiteroom wordpress import without settings = %d, with stderr:\n%s", code, stderr)
	}

	// Files that are not what they should be.
	code, _, stderr = runCmd(t, "wordpress", "propose", "-snapshot", wpSampleXML, wpSampleXML, filepath.Join(base, "w2"))
	if code != 1 || !strings.HasPrefix(stderr, "whiteroom wordpress propose: "+wpSampleXML+": ") || wpExists(t, filepath.Join(base, "w2")) {
		t.Errorf("whiteroom wordpress propose with a snapshot that is not one = %d, with stderr:\n%s", code, stderr)
	}
	code, _, stderr = runCmd(t, "wordpress", "propose", "-schema", wpSampleSnapshot, wpSampleXML, filepath.Join(base, "w2"))
	if code != 1 || !strings.HasPrefix(stderr, wpSampleSnapshot+":") || wpExists(t, filepath.Join(base, "w2")) {
		t.Errorf("whiteroom wordpress propose with a schema file that is not one = %d, with stderr:\n%s", code, stderr)
	}
	code, _, stderr = runCmd(t, "wordpress", "propose", wpSampleSchema, filepath.Join(base, "w2"))
	if code != 1 || !strings.HasPrefix(stderr, wpSampleSchema+":") || wpExists(t, filepath.Join(base, "w2")) {
		t.Errorf("whiteroom wordpress propose with a WXR that is not one = %d, with stderr:\n%s", code, stderr)
	}
	code, _, stderr = runCmd(t, "wordpress", "propose", filepath.Join(base, "none.xml"), filepath.Join(base, "w2"))
	if code != 1 || !strings.HasPrefix(stderr, "whiteroom wordpress propose: open ") || wpExists(t, filepath.Join(base, "w2")) {
		t.Errorf("whiteroom wordpress propose with a WXR that is missing = %d, with stderr:\n%s", code, stderr)
	}
	code, _, stderr = runCmd(t, "wordpress", "import", "-theme", filepath.Join(base, "none"), "-uploads", uploads, wpSampleXML, work, site)
	if code != 1 || !strings.Contains(stderr, "no such file or directory") || wpExists(t, site) {
		t.Errorf("whiteroom wordpress import with a theme that is missing = %d, with stderr:\n%s", code, stderr)
	}
	code, _, stderr = runCmd(t, "wordpress", "import", "-theme", wpSampleXML, "-uploads", uploads, wpSampleXML, work, site)
	if code != 1 || !strings.Contains(stderr, wpSampleXML+" is not a directory") || wpExists(t, site) {
		t.Errorf("whiteroom wordpress import with a theme that is a file = %d, with stderr:\n%s", code, stderr)
	}
}

// TestWordPressCleanup checks what a failed import and a failed proposal leave behind: nothing, and the directory that
// they found empty is empty again.
func TestWordPressCleanup(t *testing.T) {
	for _, existed := range []bool{false, true} {
		name := "created"
		if existed {
			name = "empty"
		}
		t.Run("import "+name, func(t *testing.T) {
			base := t.TempDir()
			work, site := filepath.Join(base, "work"), filepath.Join(base, "site")
			wpProposeSample(t, work)
			wpEditSettings(t, work, func(settings map[string]any) { settings["site"].(map[string]any)["timeZone"] = "" })
			if existed {
				if err := os.Mkdir(site, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			for _, f := range []string{"import.txt", "import.json"} {
				if err := os.WriteFile(filepath.Join(work, f), []byte("old"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			code, stdout, stderr := runCmd(t, wpImportArgs(t, wpSampleXML, work, site, "-theme", exampleTheme, "-uploads", wpUploads(t))...)
			located := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(filepath.Join(work, "settings.json")) +
				`:\d+:\d+: /site/timeZone: missing timeZone$`)
			if code != 1 || stdout != "" || !located.MatchString(stderr) {
				t.Errorf("whiteroom wordpress import = %d, with stdout %q and stderr:\n%s", code, stdout, stderr)
			}
			switch {
			case existed && !wpExists(t, site):
				t.Errorf("the directory SITE that existed is gone")
			case existed:
				if names := wpNames(t, site); len(names) != 0 {
					t.Errorf("SITE has %v after the failed import", names)
				}
			case wpExists(t, site):
				t.Errorf("SITE that the command made is still there, with %v", wpNames(t, site))
			}
			for _, f := range []string{"import.txt", "import.json"} {
				if wpExists(t, filepath.Join(work, f)) {
					t.Errorf("WORK/%s is there after a failed import: the report of an earlier run, or a new one", f)
				}
			}
		})

		t.Run("propose "+name, func(t *testing.T) {
			base := t.TempDir()
			work := filepath.Join(base, "work")
			if existed {
				if err := os.Mkdir(work, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			// The snapshot is that of another site than the WXR: the proposal fails after WORK is made.
			xml := filepath.Join(base, "other.xml")
			if err := os.WriteFile(xml, []byte(smallWXR("https://other.example.org", [][3]string{{"1", "post", "hello"}})), 0o644); err != nil {
				t.Fatal(err)
			}
			code, stdout, stderr := runCmd(t, "wordpress", "propose", "-snapshot", wpSampleSnapshot, xml, work)
			if code != 1 || stdout != "" || !strings.Contains(stderr, "whiteroom wordpress propose: the REST API is that of") {
				t.Errorf("whiteroom wordpress propose = %d, with stdout %q and stderr:\n%s", code, stdout, stderr)
			}
			switch {
			case existed && !wpExists(t, work):
				t.Errorf("the directory WORK that existed is gone")
			case existed:
				if names := wpNames(t, work); len(names) != 0 {
					t.Errorf("WORK has %v after the failed proposal", names)
				}
			case wpExists(t, work):
				t.Errorf("WORK that the command made is still there, with %v", wpNames(t, work))
			}
		})
	}
}

// TestWordPressLocatedErrors checks that the problems of the import, which the settings and the schema file in WORK have,
// name the file that they are in, with the position.
func TestWordPressLocatedErrors(t *testing.T) {
	base := t.TempDir()
	work, site := filepath.Join(base, "work"), filepath.Join(base, "site")
	wpProposeSample(t, work)
	wpEditSettings(t, work, func(settings map[string]any) { settings["site"].(map[string]any)["timeZone"] = "" })
	schema := filepath.Join(work, "schema.yaml")
	if err := os.WriteFile(schema, []byte("schemaVersion: 1\ntypes:\n  post:\n    fields:\n      x: {type: nope}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := runCmd(t, wpImportArgs(t, wpSampleXML, work, site, "-theme", exampleTheme, "-uploads", wpUploads(t))...)
	if code != 1 || stdout != "" {
		t.Fatalf("whiteroom wordpress import = %d, with stdout %q and stderr:\n%s", code, stdout, stderr)
	}
	for file, problem := range map[string]string{
		"schema.yaml":   `:5:\d+: /types/post/fields/x/type: unknown field type "nope"`,
		"settings.json": `:\d+:\d+: /site/timeZone: missing timeZone`,
	} {
		line := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(filepath.Join(work, file)) + problem + `$`)
		if !line.MatchString(stderr) {
			t.Errorf("stderr has no line of %s like %q:\n%s", file, line, stderr)
		}
	}
	if wpExists(t, site) {
		t.Errorf("SITE is there after the failed import")
	}

	// Without a schema file, all the problems are in settings.json.
	if err := os.Remove(schema); err != nil {
		t.Fatal(err)
	}
	code, _, stderr = runCmd(t, wpImportArgs(t, wpSampleXML, work, site, "-theme", exampleTheme, "-uploads", wpUploads(t))...)
	if code != 1 || !strings.Contains(stderr, filepath.Join(work, "settings.json")+":") || strings.Contains(stderr, "schema.yaml") {
		t.Errorf("whiteroom wordpress import without a schema file = %d, with stderr:\n%s", code, stderr)
	}
}

// runWithFIFO runs the command with args, one of which is the FIFO file fifo, which the command reads, and calls during
// with the write end of the FIFO as soon as the command has opened it: what the command does next comes after during
// returns, which closes the FIFO.
func runWithFIFO(t *testing.T, ctx context.Context, args []string, fifo string, during func(w io.Writer)) (code int, stdout, stderr string) {
	t.Helper()
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	var o, e bytes.Buffer
	done := make(chan int, 1)
	go func() { done <- run(ctx, args, testEnv(strings.NewReader(""), &o, &e)) }()
	// Opening the write end without O_NONBLOCK would wait for ever if the command never opens the FIFO.
	var w *os.File
	for w == nil {
		f, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		switch {
		case err == nil:
			w = f
		case !errors.Is(err, syscall.ENXIO):
			t.Fatal(err)
		default:
			select {
			case code := <-done:
				t.Fatalf("the command ended with %d before it opened %s:\n%s", code, fifo, e.String())
			case <-time.After(time.Millisecond):
			}
		}
	}
	during(w)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return <-done, o.String(), e.String()
}

// TestWordPressForeignFiles checks that propose and import do not remove or replace a file that something else made in
// WORK or SITE while they ran. A file made while WriteSite writes is checked in internal/wpimport: the media cannot be
// read from a named pipe, so nothing here stops import between the making of SITE and the end of its writing.
func TestWordPressForeignFiles(t *testing.T) {
	snapshot, err := os.ReadFile(wpSampleSnapshot)
	if err != nil {
		t.Fatal(err)
	}
	proposeArgs := func(xml, fifo, work string) []string {
		return []string{"wordpress", "propose", "-snapshot", fifo, xml, work}
	}
	foreign := func(t *testing.T, dir, name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte("keep"), 0o644); err != nil {
			t.Error(err)
		}
	}
	// wantOnly checks that dir holds the file name, as foreign made it, and nothing else.
	wantOnly := func(t *testing.T, dir, name string) {
		t.Helper()
		if got, want := wpTree(t, dir), map[string]string{"./": "", name: "keep"}; !equalTrees(got, want) {
			t.Errorf("%s holds %v, want only the file %s that the test made", dir, got, name)
		}
	}

	t.Run("propose fails", func(t *testing.T) {
		base := t.TempDir()
		work := filepath.Join(base, "work")
		if err := os.Mkdir(work, 0o755); err != nil {
			t.Fatal(err)
		}
		xml := filepath.Join(base, "other.xml")
		if err := os.WriteFile(xml, []byte(smallWXR("https://other.example.org", [][3]string{{"1", "post", "hello"}})), 0o644); err != nil {
			t.Fatal(err)
		}
		// The snapshot is that of another site than the WXR: the proposal fails after WORK is checked.
		code, _, stderr := runWithFIFO(t, t.Context(), proposeArgs(xml, filepath.Join(base, "rest.fifo"), work),
			filepath.Join(base, "rest.fifo"), func(w io.Writer) {
				foreign(t, work, "notes.txt")
				if _, err := w.Write(snapshot); err != nil {
					t.Error(err)
				}
			})
		if code != 1 || !strings.Contains(stderr, "the REST API is that of") {
			t.Errorf("whiteroom wordpress propose = %d, with stderr:\n%s", code, stderr)
		}
		wantOnly(t, work, "notes.txt")
	})

	t.Run("propose finds a file of its own name", func(t *testing.T) {
		base := t.TempDir()
		work := filepath.Join(base, "work")
		if err := os.Mkdir(work, 0o755); err != nil {
			t.Fatal(err)
		}
		// propose.json is the last file that it writes.
		fifo := filepath.Join(base, "rest.fifo")
		code, _, stderr := runWithFIFO(t, t.Context(), proposeArgs(wpSampleXML, fifo, work), fifo, func(w io.Writer) {
			foreign(t, work, "propose.json")
			if _, err := w.Write(snapshot); err != nil {
				t.Error(err)
			}
		})
		if code != 1 || !strings.Contains(stderr, "propose.json") || !strings.Contains(stderr, "exists") {
			t.Errorf("whiteroom wordpress propose = %d, with stderr:\n%s", code, stderr)
		}
		wantOnly(t, work, "propose.json")
	})

	t.Run("import into an empty SITE that gets a file", func(t *testing.T) {
		base := t.TempDir()
		work, site := filepath.Join(base, "work"), filepath.Join(base, "site")
		wpProposeSample(t, work)
		if err := os.Mkdir(site, 0o755); err != nil {
			t.Fatal(err)
		}
		wxr, err := os.ReadFile(wpSampleXML)
		if err != nil {
			t.Fatal(err)
		}
		// The WXR is read after SITE is checked, and before it is written.
		fifo := filepath.Join(base, "site.fifo")
		args := wpImportArgs(t, fifo, work, site, "-theme", exampleTheme, "-uploads", wpUploads(t))
		code, _, stderr := runWithFIFO(t, t.Context(), args, fifo, func(w io.Writer) {
			foreign(t, site, "keep.txt")
			if _, err := w.Write(wxr); err != nil {
				t.Error(err)
			}
		})
		if code != 1 || !strings.Contains(stderr, "is not empty") {
			t.Errorf("whiteroom wordpress import = %d, with stderr:\n%s", code, stderr)
		}
		wantOnly(t, site, "keep.txt")
	})
}

func TestWordPressInterrupted(t *testing.T) {
	base := t.TempDir()
	work, site := filepath.Join(base, "work"), filepath.Join(base, "site")
	wpProposeSample(t, work)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var stdout, stderr bytes.Buffer
	code := run(ctx, wpImportArgs(t, wpSampleXML, work, site, "-theme", exampleTheme, "-uploads", wpUploads(t)),
		testEnv(strings.NewReader(""), &stdout, &stderr))
	if code != 1 || stdout.Len() != 0 || stderr.String() != "whiteroom wordpress import: interrupted\n" {
		t.Errorf("whiteroom wordpress import = %d, with stdout %q and stderr %q", code, stdout.String(), stderr.String())
	}
	if wpExists(t, site) || wpExists(t, filepath.Join(work, "import.txt")) {
		t.Errorf("an interrupted import left SITE or the report")
	}
}

// smallWXR is a WXR of a site at link with one author and the items, each an ID, a post type and a slug, all published.
func smallWXR(link string, items [][3]string) string {
	var b strings.Builder
	fmt.Fprintf(&b, `<?xml version="1.0" encoding="UTF-8" ?>
<rss version="2.0"
	xmlns:excerpt="http://wordpress.org/export/1.2/excerpt/"
	xmlns:content="http://purl.org/rss/1.0/modules/content/"
	xmlns:wfw="http://wellformedweb.org/CommentAPI/"
	xmlns:dc="http://purl.org/dc/elements/1.1/"
	xmlns:wp="http://wordpress.org/export/1.2/"
>
<channel>
	<title>Small site</title>
	<link>%[1]s</link>
	<description>A site of two items</description>
	<language>en-US</language>
	<wp:wxr_version>1.2</wp:wxr_version>
	<wp:base_site_url>%[1]s</wp:base_site_url>
	<wp:base_blog_url>%[1]s</wp:base_blog_url>
	<wp:author><wp:author_id>1</wp:author_id><wp:author_login><![CDATA[admin]]></wp:author_login><wp:author_email><![CDATA[admin@example.com]]></wp:author_email><wp:author_display_name><![CDATA[Admin]]></wp:author_display_name><wp:author_first_name><![CDATA[]]></wp:author_first_name><wp:author_last_name><![CDATA[]]></wp:author_last_name></wp:author>
`, link)
	for _, it := range items {
		id, typ, slug := it[0], it[1], it[2]
		fmt.Fprintf(&b, `	<item>
		<title><![CDATA[%[3]s]]></title>
		<link>%[4]s/%[3]s/</link>
		<pubDate>Mon, 05 Oct 2026 00:30:00 +0000</pubDate>
		<dc:creator><![CDATA[admin]]></dc:creator>
		<guid isPermaLink="false">%[4]s/?p=%[1]s</guid>
		<description></description>
		<content:encoded><![CDATA[<!-- wp:paragraph -->
<p>Text.</p>
<!-- /wp:paragraph -->]]></content:encoded>
		<excerpt:encoded><![CDATA[]]></excerpt:encoded>
		<wp:post_id>%[1]s</wp:post_id>
		<wp:post_date><![CDATA[2026-10-05 09:30:00]]></wp:post_date>
		<wp:post_date_gmt><![CDATA[2026-10-05 00:30:00]]></wp:post_date_gmt>
		<wp:post_modified><![CDATA[2026-10-05 09:30:00]]></wp:post_modified>
		<wp:post_modified_gmt><![CDATA[2026-10-05 00:30:00]]></wp:post_modified_gmt>
		<wp:comment_status><![CDATA[closed]]></wp:comment_status>
		<wp:ping_status><![CDATA[closed]]></wp:ping_status>
		<wp:post_name><![CDATA[%[3]s]]></wp:post_name>
		<wp:status><![CDATA[publish]]></wp:status>
		<wp:post_parent>0</wp:post_parent>
		<wp:menu_order>0</wp:menu_order>
		<wp:post_type><![CDATA[%[2]s]]></wp:post_type>
		<wp:post_password><![CDATA[]]></wp:post_password>
		<wp:is_sticky>0</wp:is_sticky>
	</item>
`, id, typ, slug, link)
	}
	b.WriteString("</channel>\n</rss>\n")
	return b.String()
}

// TestWordPressCheckFailure imports a site whose post and page have the same output path, which the check of the build finds
// after the import has written the site.
func TestWordPressCheckFailure(t *testing.T) {
	base := t.TempDir()
	work, site := filepath.Join(base, "work"), filepath.Join(base, "site")
	xml := filepath.Join(base, "small.xml")
	if err := os.WriteFile(xml, []byte(smallWXR("https://example.com", [][3]string{{"10", "post", "about"}, {"11", "page", "about"}})),
		0o644); err != nil {
		t.Fatal(err)
	}
	uploads := filepath.Join(base, "uploads")
	if err := os.Mkdir(uploads, 0o755); err != nil {
		t.Fatal(err)
	}
	code, _, stderr := runCmd(t, "wordpress", "propose", xml, work)
	if code != 0 {
		t.Fatalf("whiteroom wordpress propose = %d, with stderr:\n%s", code, stderr)
	}
	wpEditSettings(t, work, func(settings map[string]any) {
		settings["site"].(map[string]any)["timeZone"] = "Asia/Tokyo"
		settings["urls"].(map[string]any)["post"] = "/{slug}/"
	})

	code, stdout, stderr := runCmd(t, wpImportArgs(t, xml, work, site, "-theme", exampleTheme, "-uploads", uploads)...)
	if code != 1 || stdout != "" {
		t.Fatalf("whiteroom wordpress import = %d, with stdout %q and stderr:\n%s", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "is also that of") {
		t.Errorf("stderr does not tell that two outputs are the same:\n%s", stderr)
	}
	lines := strings.Split(strings.TrimSuffix(stderr, "\n"), "\n")
	if last := lines[len(lines)-1]; !strings.HasPrefix(last, "whiteroom wordpress import: the site in "+site+" does not pass the checks of the build") {
		t.Errorf("the last line of stderr is %q", last)
	}
	for _, name := range []string{"entries", "revisions"} {
		if !wpExists(t, filepath.Join(site, name)) {
			t.Errorf("SITE has no %s after the check failed", name)
		}
	}
	for _, f := range []string{"import.txt", "import.json"} {
		if !wpExists(t, filepath.Join(work, f)) {
			t.Errorf("WORK/%s is gone after the check failed", f)
		}
	}
}

func TestWordPressSkippedNotesDoNotFail(t *testing.T) {
	// The proposal of the sample has notes in all kinds, and exits 0.
	work := filepath.Join(t.TempDir(), "work")
	stdout := wpProposeSample(t, work)
	if strings.Contains(stdout, " 0 review notes") {
		t.Errorf("the proposal of the sample site has no review notes:\n%s", stdout)
	}
	txt, err := os.ReadFile(filepath.Join(work, "propose.txt"))
	if err != nil || !bytes.Contains(txt, []byte("review:")) {
		t.Errorf("WORK/propose.txt = %q (%v), want it to have review notes", txt, err)
	}
}
