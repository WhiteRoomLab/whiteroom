//go:build darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd

package main

import (
	"crypto/sha256"
	"encoding/json/v2"
	"encoding/xml"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/edit"
	"github.com/WhiteRoomLab/whiteroom/internal/store/storetest"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/wordpress")

const (
	wpEntriesXML    = wpSampleDir + "/entries.xml"
	wpEntriesSchema = wpSampleDir + "/entries-schema.yaml"
	wpGoldenDir     = "testdata/wordpress" // the golden files of the release of the entries sample
)

// wpEntriesUploads writes the copy of the uploads of entries.xml into a new directory.
func wpEntriesUploads(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "uploads")
	if err := os.MkdirAll(filepath.Join(dir, "2026", "10"), 0o755); err != nil {
		t.Fatal(err)
	}
	pdf := "%PDF-1.7\n1 0 obj\n<< /Type /Catalog >>\nendobj\ntrailer\n<< /Root 1 0 R >>\n%%EOF\n"
	for name, data := range map[string][]byte{
		"photo.png": wpPNG(t, 64, 32, 1),
		"share.png": wpPNG(t, 60, 30, 2),
		"guide.pdf": []byte(pdf),
	} {
		if err := os.WriteFile(filepath.Join(dir, "2026", "10", name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// wpObject returns the object at key in the object m, failing the test if it has none.
func wpObject(t *testing.T, m map[string]any, key string) map[string]any {
	t.Helper()
	v, ok := m[key].(map[string]any)
	if !ok {
		t.Fatalf("the proposed settings have no object %q: %v", key, m)
	}
	return v
}

// wpCorrectEntries makes the changes that a person makes in the proposed settings of entries.xml.
func wpCorrectEntries(t *testing.T, s map[string]any) {
	t.Helper()
	site := wpObject(t, s, "site")
	if site["timeZone"] != "" || site["postsPage"] != float64(0) || site["frontPage"] != float64(10) {
		t.Fatalf("the proposed site is not what the corrections are for: %v", site)
	}
	site["timeZone"] = "Asia/Tokyo"
	site["postsPage"] = float64(11)

	tags := wpObject(t, s, "mailTags")
	if addr, ok := tags["_site_admin_email"]; !ok || addr != "" || len(tags) != 1 {
		t.Fatalf("the proposal has the mail tags %v, want only _site_admin_email with no address", tags)
	}
	tags["_site_admin_email"] = "admin@example.jp"

	menus := wpObject(t, s, "menus")
	for name, place := range map[string]string{"main-menu": "header", "footer-menu": "footer"} {
		menu := wpObject(t, menus, name)
		if locations, ok := menu["locations"].([]any); !ok || len(locations) != 0 {
			t.Fatalf("the proposal has the menu %q with %v, want no location", name, menu)
		}
		menu["locations"] = []any{place}
	}

	fields := wpObject(t, wpObject(t, s, "fields"), "works")
	if year, ok := fields["work_year"]; !ok || year != "" {
		t.Fatalf("the proposal has fields.works %v, want work_year with no field", fields)
	}
	fields["work_year"] = "year"

	templates := wpObject(t, s, "pageTemplates")
	for _, key := range []string{"templates/landing.php", "templates/retired.php", "templates/wide.php"} {
		if _, ok := templates[key]; !ok {
			t.Fatalf("the proposal has no page template %q: %v", key, templates)
		}
	}
	templates["templates/wide.php"] = "landing"
	templates["templates/retired.php"] = ""
	delete(templates, "templates/landing.php")
}

// wpOldItem is an item of entries.xml.
type wpOldItem struct {
	Link     string `xml:"link"`
	Type     string `xml:"http://wordpress.org/export/1.2/ post_type"`
	Status   string `xml:"http://wordpress.org/export/1.2/ status"`
	ID       int    `xml:"http://wordpress.org/export/1.2/ post_id"`
	Password string `xml:"http://wordpress.org/export/1.2/ post_password"`
}

// wpOldItems reads the items of the WXR file.
func wpOldItems(t *testing.T, file string) []wpOldItem {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var rss struct {
		Items []wpOldItem `xml:"channel>item"`
	}
	if err := xml.Unmarshal(data, &rss); err != nil {
		t.Fatal(err)
	}
	return rss.Items
}

// wpDrafts returns the numbers of the entries in the site directory that are drafts.
func wpDrafts(t *testing.T, site string) []int {
	t.Helper()
	names, err := filepath.Glob(filepath.Join(site, "entries", "*.json"))
	if err != nil || len(names) == 0 {
		t.Fatalf("no entries in %s (%v)", site, err)
	}
	var drafts []int
	for _, name := range names {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		var e content.Entry
		if err := e.UnmarshalJSON(data); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if e.Status == content.StatusDraft {
			drafts = append(drafts, e.Number)
		}
	}
	slices.Sort(drafts)
	return drafts
}

// wpListFiles returns the paths of the files under dir, in order.
func wpListFiles(t *testing.T, dir string) []string {
	t.Helper()
	var files []string
	err := fs.WalkDir(os.DirFS(dir), ".", func(name string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, name)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(files)
	return files
}

// wpManifest returns a line for each file of the release in dir: its path, its size and the hex digits of its SHA-256.
func wpManifest(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	for _, name := range wpListFiles(t, dir) {
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, "%s %d %x\n", name, len(data), sha256.Sum256(data))
	}
	return b.String()
}

func wpRead(t *testing.T, file string) string {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// wpCheckGolden compares got with the golden file, which go test -update writes instead.
func wpCheckGolden(t *testing.T, file, got string) {
	t.Helper()
	if *update {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(file)
	switch {
	case err != nil:
		t.Errorf("%v; go test -update writes it", err)
	case got != string(want):
		t.Errorf("%s differs from what the commands wrote, %s; go test -update rewrites it", file, wpFirstDiff(got, string(want)))
	}
}

// wpFirstDiff returns the first line in which got and want, two different texts, differ, with its number.
func wpFirstDiff(got, want string) string {
	g, w := strings.SplitAfter(got, "\n"), strings.SplitAfter(want, "\n")
	i := 0
	for i < len(g)-1 && i < len(w)-1 && g[i] == w[i] {
		i++
	}
	if i >= len(g) || i >= len(w) {
		return fmt.Sprintf("in length: %d lines, want %d", len(g), len(w))
	}
	return fmt.Sprintf("at line %d: %q, want %q", i+1, g[i], w[i])
}

// wpPagePath returns the path in the public directory of the release of the page at the path of a URL.
func wpPagePath(urlPath string) string {
	if strings.HasSuffix(urlPath, "/") {
		return "public" + urlPath + "index.html"
	}
	return "public" + urlPath
}

// TestWordPressSampleSite imports entries.xml, the sample WordPress site of internal/wpimport, as a person would, builds
// the site directory with the example theme, and compares the release with the golden files in testdata/wordpress, which
// go test -update rewrites: manifest.txt, a line for each file of the release; warnings.txt, the warnings of the build;
// propose.txt and import.txt, the reports; and, in out/, copies of server.json, nginx.conf and the pages. It checks that
// the old site's published posts and pages are served at their old paths or redirected, that a second import into another
// directory makes the same files, and that whiteroom init would accept the site directory.
func TestWordPressSampleSite(t *testing.T) {
	base := t.TempDir()
	work, site, site2 := filepath.Join(base, "work"), filepath.Join(base, "site"), filepath.Join(base, "site2")
	out, cache := filepath.Join(base, "out"), filepath.Join(base, "cache")
	uploads := wpEntriesUploads(t)

	code, _, stderr := runCmd(t, "wordpress", "propose", "-schema", wpEntriesSchema, wpEntriesXML, work)
	if code != 0 {
		t.Fatalf("whiteroom wordpress propose = %d, with stderr:\n%s", code, stderr)
	}
	wpEditSettings(t, work, func(s map[string]any) { wpCorrectEntries(t, s) })

	importArgs := func(site string) []string {
		return wpImportArgs(t, wpEntriesXML, work, site, "-theme", exampleTheme, "-uploads", uploads)
	}
	code, _, stderr = runCmd(t, importArgs(site)...)
	if code != 0 || stderr != "" {
		t.Fatalf("whiteroom wordpress import = %d, with stderr:\n%s", code, stderr)
	}
	importTxt := wpRead(t, filepath.Join(work, "import.txt"))

	code, _, stderr = runCmd(t, "build", "-theme", exampleTheme, "-out", out, "-cache", cache, site)
	if code != 0 {
		t.Fatalf("whiteroom build = %d, with stderr:\n%s", code, stderr)
	}
	release := filepath.Join(out, "releases", currentOf(t, out))

	golden := map[string]string{
		"manifest.txt": wpManifest(t, release),
		"warnings.txt": strings.ReplaceAll(stderr, site, "SITE"),
		"propose.txt":  wpRead(t, filepath.Join(work, "propose.txt")),
		"import.txt":   importTxt,
	}
	for _, name := range []string{"server.json", "nginx.conf"} {
		golden["out/"+name] = wpRead(t, filepath.Join(release, name))
	}
	for _, name := range wpListFiles(t, filepath.Join(release, "public")) {
		if path.Ext(name) == ".html" {
			golden["out/public/"+name] = wpRead(t, filepath.Join(release, "public", filepath.FromSlash(name)))
		}
	}
	if *update {
		if err := os.RemoveAll(wpGoldenDir); err != nil {
			t.Fatal(err)
		}
	}
	names := slices.Sorted(maps.Keys(golden))
	for _, name := range names {
		wpCheckGolden(t, filepath.Join(wpGoldenDir, filepath.FromSlash(name)), golden[name])
	}
	if got := wpListFiles(t, wpGoldenDir); !slices.Equal(got, names) {
		t.Errorf("%s has %q, want %q", wpGoldenDir, got, names)
	}
	for name, text := range golden {
		if strings.Contains(text, base) {
			t.Errorf("the golden file %s has the temporary directory %s", name, base)
		}
	}

	t.Run("old URLs", func(t *testing.T) { wpCheckOldURLs(t, release, site) })

	t.Run("same import", func(t *testing.T) {
		code, _, stderr := runCmd(t, importArgs(site2)...)
		if code != 0 {
			t.Fatalf("the second whiteroom wordpress import = %d, with stderr:\n%s", code, stderr)
		}
		if got := wpRead(t, filepath.Join(work, "import.txt")); got != importTxt {
			t.Errorf("the second import wrote another import.txt, %s", wpFirstDiff(got, importTxt))
		}
		first, second := wpTree(t, site), wpTree(t, site2)
		if len(first) < 20 || !equalTrees(first, second) {
			t.Errorf("the two imports of the same input made different directories (%d and %d paths)", len(first), len(second))
		}
	})

	t.Run("init", func(t *testing.T) {
		s, err := storetest.Create(filepath.Join(t.TempDir(), "data"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()
		src, closeSite, err := openSite(site, exampleTheme)
		if err != nil {
			t.Fatal(err)
		}
		defer closeSite()
		if _, err := edit.TryImport(t.Context(), s, src, edit.ImportOptions{}); err != nil {
			t.Errorf("TryImport of the site directory = %v, want none: whiteroom init would refuse it", err)
		}
	})
}

// skippedOldPosts are the numbers of the published posts and pages of entries.xml that the import makes drafts, so that
// the release has no path for them: 18 is under the page 17, which is a draft, 111 has no title and 116 has a password.
var skippedOldPosts = []int{18, 111, 116}

// wpCheckOldURLs checks that the path of the link of each published post and page of entries.xml is a page of the release
// or the from of a redirect to a page of it, except for the posts that skippedOldPosts names, which are drafts of site.
func wpCheckOldURLs(t *testing.T, release, site string) {
	t.Helper()
	var server struct {
		Redirects []struct {
			From string `json:"from"`
			To   string `json:"to"`
		} `json:"redirects"`
	}
	if err := json.Unmarshal([]byte(wpRead(t, filepath.Join(release, "server.json"))), &server); err != nil {
		t.Fatal(err)
	}
	redirects := make(map[string]string)
	for _, r := range server.Redirects {
		redirects[r.From] = r.To
	}
	isPage := func(urlPath string) bool {
		_, err := os.Stat(filepath.Join(release, filepath.FromSlash(wpPagePath(urlPath))))
		return err == nil
	}

	unescape := func(p string) string {
		u, err := url.PathUnescape(p)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	// The link of the post 102 has the category with the smaller term_id; Yoast SEO has the other as its primary category.
	if got := redirects["/events/autumn-event/"]; got != "/columns/autumn-event/" {
		t.Errorf("the redirect from the old path of the post 102 goes to %q, want /columns/autumn-event/", got)
	}

	var skipped, served []int
	for _, item := range wpOldItems(t, wpEntriesXML) {
		if (item.Type != "post" && item.Type != "page") || item.Status != "publish" {
			continue
		}
		u, err := url.Parse(item.Link)
		if err != nil {
			t.Fatal(err)
		}
		old := (&url.URL{Path: u.Path, RawQuery: u.RawQuery}).String()
		to, redirected := redirects[old]
		switch {
		case isPage(u.Path):
			served = append(served, item.ID)
		case redirected && isPage(unescape(to)):
			served = append(served, item.ID)
		case redirected:
			t.Errorf("%d: the redirect from %s goes to %s, which is not a page of the release", item.ID, old, to)
		default:
			skipped = append(skipped, item.ID)
		}
	}
	slices.Sort(skipped)
	if !slices.Equal(skipped, skippedOldPosts) {
		t.Errorf("the published posts and pages of the old site with no page or redirect are %v, want %v (served: %v)",
			skipped, skippedOldPosts, served)
	}
	drafts := wpDrafts(t, site)
	for _, id := range skipped {
		if !slices.Contains(drafts, id) {
			t.Errorf("%d is not served and has no draft in the site directory (drafts: %v)", id, drafts)
		}
	}
	if len(served) == 0 {
		t.Errorf("no published post or page of the old site is served")
	}
}
