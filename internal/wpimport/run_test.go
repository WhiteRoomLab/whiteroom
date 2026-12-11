package wpimport

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
)

// runSampleSettings gives the corrected settings of the sample site, as another import proposes them.
func runSampleSettings(t *testing.T) *Settings {
	t.Helper()
	proposed, err := sampleImport(t, true).ProposeSettings(sampleDefs(t))
	if err != nil {
		t.Fatal(err)
	}
	return proposed
}

// runSampleUploads is a copy of the uploads of the sample site.
func runSampleUploads() map[string][]byte {
	files := make(map[string][]byte)
	for name, img := range sampleImages {
		files["2026/10/"+name] = img.data
	}
	return files
}

// runLateNote reports whether the note is one that Menus, Redirects or TermCopies adds in the input of runPolylangInput.
func runLateNote(n Note) bool {
	return strings.HasPrefix(n.Target.File, "menus/") || strings.Contains(n.Message, "as a redirect") ||
		strings.Contains(n.Message, "are copied into the languages")
}

func TestRunEmitError(t *testing.T) {
	want := errors.New("emit failed")
	imp := sampleImport(t, true)
	calls := 0
	docs, err := imp.Run(context.Background(), RunOptions{Settings: runSampleSettings(t), Defs: sampleDefs(t),
		Media: MediaOptions{Files: filesDir(t), Uploads: uploads(runSampleUploads())}, By: mediaTestBy},
		func(*EntryDoc) error { calls++; return want })
	if !errors.Is(err, want) || err.Error() != want.Error() {
		t.Errorf("Run = %v, want the error of emit as it is", err)
	}
	if docs != nil {
		t.Errorf("Run gave %+v with the error, want nil", docs)
	}
	if calls != 1 {
		t.Errorf("emit was called %d times, want once: Run stops at its first error", calls)
	}
}

// runPolylangInput is a site of three languages, in which the old address of an entry is the path of a copy of a term, of an
// author and of a form in the new site, and in which the post 200 is by an author.
func runPolylangInput(t *testing.T) (imp *Import, opts RunOptions, formID string) {
	t.Helper()
	terms, items := plCopiesInput()
	items[0].creator = "alice"
	probe := plImport(t, "", terms)
	formID = probe.IDs.NewID(content.RefForm, Object{Kind: ObjectPost, ID: 7}.key())
	items = append(items,
		plItem(205, "post", "https://example.com/fr/genre/music/", "fr", ""),
		plItem(206, "post", "https://example.com/author/alice/", "en", ""),
		plItem(207, "post", "https://example.com/_forms/"+formID, "en", ""),
		formItem(7, "[text* your-name]\n[submit]", mailMeta("a@example.com")),
	)
	imp = plImport(t, "", terms, items...)
	opts = RunOptions{Settings: plSiteSettings(), Defs: plCopiesDefs(t),
		Media: MediaOptions{Files: filesDir(t), Uploads: uploads(nil)}, By: mediaTestBy}
	return imp, opts, formID
}

// The redirects are made from what the other steps made: the copies of the terms, the author profiles and the forms are
// paths of the new site, which an old address does not redirect from.
func TestRunRedirectsKnowTheDocuments(t *testing.T) {
	imp, opts, formID := runPolylangInput(t)
	docs, err := imp.Run(context.Background(), opts, func(*EntryDoc) error { return nil })
	if err != nil {
		t.Fatalf("Run = %v", err)
	}
	if len(docs.Authors) != 1 || len(docs.Forms) != 1 || docs.Forms[0].ID != formID {
		t.Fatalf("Run gave the authors %+v and the forms %+v, want one author and the form %s", docs.Authors, docs.Forms, formID)
	}
	frMusic := imp.IDs.NewID(content.RefTerm, TermObject(imp.WXR.TermBySlug("genre", "music")).key()+"\x00language\x00fr")
	if !slices.ContainsFunc(docs.Terms, func(term content.Term) bool { return term.ID == frMusic }) {
		t.Fatalf("Run gave no copy of the genre music in fr, %s", frMusic)
	}
	messages := make(map[string]bool)
	for _, n := range imp.Report.Notes() {
		messages[n.Message] = true
	}
	for _, c := range []struct{ from, doc string }{
		{"/fr/genre/music/", "terms/" + frMusic + ".json"},
		{"/author/alice/", "authors/" + docs.Authors[0].ID + ".json"},
		{"/_forms/" + formID, "forms/" + formID + ".json"},
	} {
		for _, r := range docs.Redirects {
			if r.From == c.from {
				t.Errorf("Run made the redirect from %s, the path of %s in the new site, to %s", c.from, c.doc, r.To)
			}
		}
		want := `the old address "` + c.from + `" is not imported as a redirect: the new site has ` + c.doc + ` at the same path`
		if !messages[want] {
			t.Errorf("the report has no note %q", want)
		}
	}
}

// The terms that Run gives are those of Terms, then the copies of TermCopies.
func TestRunTermsAndCopies(t *testing.T) {
	imp, opts, _ := runPolylangInput(t)
	docs, err := imp.Run(context.Background(), opts, func(*EntryDoc) error { return nil })
	if err != nil {
		t.Fatalf("Run = %v", err)
	}
	copies := make(map[string]bool)
	for _, id := range imp.copyIDs {
		copies[id] = true
	}
	if len(copies) != 6 {
		t.Fatalf("the import made %d copies, want 6", len(copies))
	}
	own := len(docs.Terms) - len(copies)
	if own < 1 {
		t.Fatalf("Run gave %d terms and %d copies", len(docs.Terms), len(copies))
	}
	for i, term := range docs.Terms {
		if copies[term.ID] != (i >= own) {
			t.Errorf("the term %d of %d is %s %s in %s, and is a copy: %v; the copies are the last %d", i, len(docs.Terms), term.Taxonomy, term.Slug,
				term.Language, copies[term.ID], len(copies))
		}
	}
	if !slices.IsSortedFunc(docs.Terms[own:], func(a, b content.Term) int { return strings.Compare(a.ID, b.ID) }) {
		t.Error("the copies are not in the order of their IDs")
	}
}

// Run stops at the error of emit, before the steps that come after the entries.
func TestRunEmitErrorStopsTheSteps(t *testing.T) {
	complete, opts, _ := runPolylangInput(t)
	if _, err := complete.Run(context.Background(), opts, func(*EntryDoc) error { return nil }); err != nil {
		t.Fatalf("Run = %v", err)
	}
	if !slices.ContainsFunc(complete.Report.Notes(), runLateNote) {
		t.Fatal("a Run that completes has no note of Menus, Redirects or TermCopies, which this test looks for")
	}

	imp, opts, _ := runPolylangInput(t)
	want := errors.New("emit failed")
	if _, err := imp.Run(context.Background(), opts, func(*EntryDoc) error { return want }); !errors.Is(err, want) {
		t.Fatalf("Run = %v, want the error of emit", err)
	}
	for _, n := range imp.Report.Notes() {
		if runLateNote(n) {
			t.Errorf("the report has the note %q of a step that comes after Entries, though emit failed at the first entry", n.Message)
		}
	}
}

// Menus runs after Entries, which can leave out the entry that an item links to.
func TestRunMenusAfterEntries(t *testing.T) {
	undated := wxrEntry{
		id: 30, typ: "page", title: "Undated", name: "undated", link: "https://example.com/undated/",
		date: zeroDate, dateGMT: zeroDate, modified: zeroDate, modifiedGMT: zeroDate,
	}
	items := append(menuPages(), undated,
		mi(31, 1, 0, "Undated", "post_type", "page", 30),
		link(32, 2, 0, "Address of the undated page", "https://example.com/undated/"),
		mi(33, 3, 0, "About", "post_type", "page", 5),
	)
	e, rep := readString(t, "site.xml", entriesWXR(menuChannel, items...))
	imp := New("site.xml", e, rep)
	docs, err := imp.Run(context.Background(), RunOptions{Settings: entrySettings(), Defs: entryDefs(),
		Media: MediaOptions{Files: filesDir(t), Uploads: uploads(nil)}, By: mediaTestBy},
		func(*EntryDoc) error { return nil })
	if err != nil {
		t.Fatalf("Run = %v", err)
	}
	if kind, id, ok := imp.IDs.Lookup(Object{Kind: ObjectPost, ID: 30}); ok {
		t.Fatalf("the item 30 is in the table as %s %s: Entries should have dropped it", kind, id)
	}
	var labels []string
	for _, m := range docs.Menus {
		if m.Title != "Main & Co" {
			continue
		}
		for _, it := range m.Items {
			labels = append(labels, it.Label)
		}
	}
	if want := []string{"Address of the undated page", "About"}; !slices.Equal(labels, want) {
		t.Errorf("the items of the menu are %q, want %q: the item of the dropped entry is left out", labels, want)
	}
	const dropped = "the menu item is not imported: it links to the item 30, which is not imported as an entry"
	if !slices.ContainsFunc(imp.Report.Notes(), func(n Note) bool { return n.Message == dropped }) {
		t.Errorf("the report has no note %q", dropped)
	}
}

// Media is called with RunOptions.By, whatever MediaOptions.By is.
func TestRunMediaByIsBy(t *testing.T) {
	other := content.FormatID(content.RefUser, [16]byte{15: 3})
	if other == mediaTestBy {
		t.Fatal("the two accounts are the same")
	}
	imp := sampleImport(t, true)
	docs, err := imp.Run(context.Background(), RunOptions{Settings: runSampleSettings(t), Defs: sampleDefs(t),
		Media: MediaOptions{Files: filesDir(t), Uploads: uploads(runSampleUploads()), By: other}, By: mediaTestBy},
		func(*EntryDoc) error { return nil })
	if err != nil {
		t.Fatalf("Run = %v", err)
	}
	if len(docs.Media) != len(sampleImages) {
		t.Fatalf("Run gave %d media, want %d", len(docs.Media), len(sampleImages))
	}
	for _, m := range docs.Media {
		if m.UploadedBy != mediaTestBy {
			t.Errorf("the medium %s is uploaded by %s, want RunOptions.By, %s", m.ID, m.UploadedBy, mediaTestBy)
		}
	}
}

// A wrong argument is an error before any step: nothing is changed or written.
func TestRunArguments(t *testing.T) {
	uploaded := uploads(runSampleUploads())
	good := func(t *testing.T) RunOptions {
		return RunOptions{Settings: runSampleSettings(t), Defs: sampleDefs(t),
			Media: MediaOptions{Files: filesDir(t), Uploads: uploaded}, By: mediaTestBy}
	}
	take := func(*EntryDoc) error { return nil }
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, c := range []struct {
		name string
		ctx  context.Context
		edit func(o *RunOptions)
		emit func(*EntryDoc) error
		want string
	}{
		{"no settings", context.Background(), func(o *RunOptions) { o.Settings = nil }, take, "the settings are needed"},
		{"no emit", context.Background(), func(*RunOptions) {}, nil, "a function to take the entries is needed"},
		{"a bad account", context.Background(), func(o *RunOptions) { o.By = "bad" }, take, "the account that creates the entries"},
		{"no directory of the originals", context.Background(), func(o *RunOptions) { o.Media.Files = "" }, take,
			"the directory of the originals is needed"},
		{"no uploads and no download", context.Background(), func(o *RunOptions) { o.Media.Uploads = nil }, take,
			"a copy of the uploads or a download is needed"},
		{"ctx is done", canceled, func(*RunOptions) {}, take, context.Canceled.Error()},
	} {
		t.Run(c.name, func(t *testing.T) {
			// What PlanEntries would plan, to be sure that the check of the table below can fail.
			planned := sampleImport(t, true)
			if err := planned.PlanEntries(runSampleSettings(t), sampleDefs(t)); err != nil {
				t.Fatal(err)
			}
			if _, _, ok := planned.IDs.Lookup(Object{Kind: ObjectPost, ID: 20}); !ok {
				t.Fatal("PlanEntries does not plan the post 20")
			}

			imp := sampleImport(t, true)
			opts := good(t)
			c.edit(&opts)
			before := len(imp.Report.Notes())
			docs, err := imp.Run(c.ctx, opts, c.emit)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("Run = %v, want an error with %q", err, c.want)
			}
			if docs != nil {
				t.Errorf("Run gave %+v with the error, want nil", docs)
			}
			if got := len(imp.Report.Notes()); got != before {
				t.Errorf("the report has %d notes after Run, want the %d from before", got, before)
			}
			if kind, id, ok := imp.IDs.Lookup(Object{Kind: ObjectPost, ID: 20}); ok {
				t.Errorf("the post 20 is in the table as %s %s, want the table as before Run", kind, id)
			}
			if opts.Media.Files != "" {
				if left, err := os.ReadDir(opts.Media.Files); err == nil && len(left) > 0 {
					t.Errorf("%d files are written to %s, want none", len(left), opts.Media.Files)
				}
			}
		})
	}
}
