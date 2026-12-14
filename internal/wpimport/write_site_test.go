package wpimport

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
)

func sampleWriteOptions(t *testing.T) RunOptions {
	t.Helper()
	defs := sampleDefs(t)
	proposed, err := sampleImport(t, true).ProposeSettings(defs)
	if err != nil {
		t.Fatal(err)
	}
	var file bytes.Buffer
	if err := proposed.WriteJSON(&file); err != nil {
		t.Fatal(err)
	}
	settings, err := ReadSettings("settings.json", file.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	files := make(map[string][]byte)
	for name, img := range sampleImages {
		files["2026/10/"+name] = img.data
	}
	return RunOptions{Settings: settings, Defs: defs, Media: MediaOptions{Uploads: uploads(files)}, By: mediaTestBy}
}

// treeFiles returns the contents of the files under dir by slash path.
func treeFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := make(map[string]string)
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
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

func TestWriteSiteSample(t *testing.T) {
	opts := sampleWriteOptions(t)
	dir := t.TempDir()
	imp := sampleImport(t, true)
	if err := imp.WriteSite(context.Background(), dir, opts); err != nil {
		t.Fatalf("WriteSite = %v", err)
	}
	got := treeFiles(t, dir)

	var want, originals []string
	for _, name := range goldenFiles(t, sampleOut) {
		if name != "settings.json" && name != "propose.txt" && name != "import.txt" {
			want = append(want, name)
		}
	}
	var docs []string
	for name, text := range got {
		if rest, ok := strings.CutPrefix(name, "files/"); ok {
			originals = append(originals, rest)
			continue
		}
		docs = append(docs, name)
		if golden := string(readTestdata(t, "out/"+name)); text != golden {
			t.Errorf("%s differs from its golden file", name)
		}
	}
	slices.Sort(docs)
	if !slices.Equal(docs, want) {
		t.Errorf("WriteSite wrote %q, want %q", docs, want)
	}
	hex := regexp.MustCompile(`^[0-9a-f]{64}$`)
	if len(originals) != 2 || !hex.MatchString(originals[0]) || !hex.MatchString(originals[1]) {
		t.Errorf("files/ has %q, want two files named by their hashes", originals)
	}

	dir2 := t.TempDir()
	if err := sampleImport(t, true).WriteSite(context.Background(), dir2, opts); err != nil {
		t.Fatalf("second WriteSite = %v", err)
	}
	got2 := treeFiles(t, dir2)
	if len(got2) != len(got) {
		t.Errorf("the second site has %d files, want %d", len(got2), len(got))
	}
	for name, text := range got {
		if got2[name] != text {
			t.Errorf("%s differs between two writes", name)
		}
	}

	// The note of the draft: site.xml has one draft, the post 22.
	var notes []Note
	for _, n := range imp.Report.Notes() {
		if strings.Contains(n.Message, "only in its revision") {
			notes = append(notes, n)
		}
	}
	if len(notes) != 1 {
		t.Fatalf("the report has %d notes of the draft, want 1: %+v", len(notes), notes)
	}
	n := notes[0]
	file, ok := strings.CutPrefix(n.Target.File, "revisions/")
	if n.Kind != Review || n.Source.Record != recordItem || n.Source.ID != 22 || !ok || n.Target.Pointer != "" {
		t.Errorf("the note of the draft is %+v, want a review at the item 22 with a revision file", n)
	}
	revID := strings.TrimSuffix(file, ".json")
	if _, found := got[n.Target.File]; !found {
		t.Errorf("the note names %q, which was not written", n.Target.File)
	}
	for name, text := range got {
		if strings.HasPrefix(name, "entries/") && strings.Contains(text, revID) {
			t.Errorf("%s points to the revision %s of the draft", name, revID)
		}
	}
	if _, id, ok := imp.IDs.Lookup(Object{Kind: ObjectPost, ID: 22}); !ok || !strings.Contains(got[content.DocumentName(content.RefEntry, id)], `"draft"`) {
		t.Errorf("the entry of the post 22 is not a draft")
	}

	// Run alone adds the other notes: the same count without the note of the draft.
	plain := sampleImport(t, true)
	plainOpts := opts
	plainOpts.Media.Files = filepath.Join(t.TempDir(), "files")
	if _, err := plain.Run(context.Background(), plainOpts, func(*EntryDoc) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if a, b := len(imp.Report.Notes()), len(plain.Report.Notes()); a != b+1 {
		t.Errorf("WriteSite's report has %d notes, Run's has %d, want one more", a, b)
	}
}

func TestWriteSiteDir(t *testing.T) {
	opts := sampleWriteOptions(t)
	base := t.TempDir()
	file := filepath.Join(base, "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	full := filepath.Join(base, "full")
	if err := os.Mkdir(full, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(full, ".keep"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ name, dir string }{
		{"missing", filepath.Join(base, "missing")},
		{"file", file},
		{"not empty", full},
	} {
		t.Run(tt.name, func(t *testing.T) {
			imp := sampleImport(t, true)
			before := len(imp.Report.Notes())
			err := imp.WriteSite(context.Background(), tt.dir, opts)
			if err == nil {
				t.Fatal("WriteSite = nil, want an error")
			}
			if tt.name != "missing" && !strings.Contains(err.Error(), tt.dir) {
				t.Errorf("error %q does not name %s", err, tt.dir)
			}
			if after := len(imp.Report.Notes()); after != before {
				t.Errorf("the report has %d notes, want %d: nothing runs", after, before)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(base, "missing")); err == nil {
		t.Error("WriteSite made the missing directory")
	}
	entries, err := os.ReadDir(full)
	if err != nil || len(entries) != 1 {
		t.Errorf("the directory holds %v, %v, want only .keep", entries, err)
	}
}

// cancelFS cancels a context, and runs once, when a file is opened.
type cancelFS struct {
	fs.FS
	cancel func()
	once   sync.Once
	do     func()
}

func (c *cancelFS) Open(name string) (fs.File, error) {
	c.once.Do(c.do)
	c.cancel()
	return c.FS.Open(name)
}

// TestWriteSiteCancel cancels the context while Run reads the media, before the entries are written: WriteSite removes
// files/ and what Media wrote into it, and not the files that something else made in dir and in files/ meanwhile.
func TestWriteSiteCancel(t *testing.T) {
	opts := sampleWriteOptions(t)
	dir := t.TempDir()
	foreign := filepath.Join(dir, "foreign.txt")
	foreignOriginal := filepath.Join(dir, "files", "foreign.txt")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wrote := false
	opts.Media.Uploads = &cancelFS{FS: opts.Media.Uploads, cancel: cancel, do: func() {
		_, err := os.Stat(filepath.Join(dir, "files"))
		wrote = err == nil
		for _, f := range []string{foreign, foreignOriginal} {
			if err := os.WriteFile(f, []byte("keep"), 0o644); err != nil {
				t.Error(err)
			}
		}
		// What Media would have written: the cleanup removes it.
		if err := os.WriteFile(filepath.Join(dir, "files", strings.Repeat("ab", 32)), nil, 0o644); err != nil {
			t.Error(err)
		}
	}}
	err := sampleImport(t, true).WriteSite(ctx, dir, opts)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("WriteSite = %v, want the error of the context", err)
	}
	if !wrote {
		t.Errorf("files/ was not made before the media were read: the test does not test the removal")
	}
	want := map[string]string{"foreign.txt": "keep", "files/foreign.txt": "keep"}
	if got := treeFiles(t, dir); !maps.Equal(got, want) {
		t.Errorf("dir has %v after the error, want only the files that another process made, %v", got, want)
	}
}

func TestSiteWriterRemove(t *testing.T) {
	dir := t.TempDir()
	foreignDir := filepath.Join(dir, "terms")
	if err := os.Mkdir(foreignDir, 0o755); err != nil {
		t.Fatal(err)
	}
	w := &siteWriter{dir: dir}
	for _, name := range []string{"entries/a.json", "entries/b.json", "terms/c.json", "site/settings.json"} {
		if err := w.writeNew(name, []byte(name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.writeNew("entries/a.json", nil); err == nil {
		t.Error("writeNew overwrote a file")
	}
	foreign := filepath.Join(dir, "entries", "foreign.json")
	if err := os.WriteFile(foreign, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.remove()
	want := map[string]string{"entries/foreign.json": "keep"}
	if got := treeFiles(t, dir); !maps.Equal(got, want) {
		t.Errorf("after remove, dir has %v, want %v", got, want)
	}
	for _, name := range []string{"terms", "site"} {
		_, err := os.Stat(filepath.Join(dir, name))
		if (name == "terms") != (err == nil) {
			t.Errorf("after remove, stat %s = %v: a directory that the writer did not make stays, one that it made goes", name, err)
		}
	}
}

func TestAccountID(t *testing.T) {
	a := sampleImport(t, true).AccountID()
	if err := content.CheckID(content.RefUser, a); err != nil {
		t.Errorf("AccountID %q: %v", a, err)
	}
	if b := sampleImport(t, false).AccountID(); a != b {
		t.Errorf("AccountID is %q and %q for the same WXR", a, b)
	}
	other := sampleImport(t, true)
	other.IDs = NewTable("another seed")
	if b := other.AccountID(); a == b {
		t.Errorf("AccountID is %q for another seed too", b)
	}
}

// TestWriteSiteLogoNotImported checks that WriteSite writes the settings after Media: a logo that Media could not import
// is not in the settings file.
func TestWriteSiteLogoNotImported(t *testing.T) {
	logoOf := func(files map[string][]byte) (logo, icon bool) {
		opts := sampleWriteOptions(t)
		opts.Media.Uploads = uploads(files)
		dir := t.TempDir()
		if err := sampleImport(t, true).WriteSite(context.Background(), dir, opts); err != nil {
			t.Fatalf("WriteSite = %v", err)
		}
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(content.SettingsName)))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Contains(string(b), `"logo"`), strings.Contains(string(b), `"icon"`)
	}
	all := make(map[string][]byte)
	for name, img := range sampleImages {
		all["2026/10/"+name] = img.data
	}
	if logo, icon := logoOf(all); !logo || !icon {
		t.Errorf("with every upload, the settings have the logo %v and the icon %v, want both", logo, icon)
	}
	without := maps.Clone(all)
	delete(without, "2026/10/logo.png")
	if logo, icon := logoOf(without); logo || !icon {
		t.Errorf("without the file of the logo, the settings have the logo %v and the icon %v, want the icon only", logo, icon)
	}
}
