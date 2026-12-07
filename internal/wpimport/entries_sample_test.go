package wpimport

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/siteplan"
	"github.com/WhiteRoomLab/whiteroom/internal/wxr"
)

// entriesOut holds the golden files of TestEntriesSample, which go test -update writes: settings.json and propose.txt, the
// settings that the proposal gives for entries.xml and its report; and what the import makes of the corrected settings,
// which is site/settings.json, site/schema.yaml, terms/<ID>.json, authors/<ID>.json, forms/<ID>.json, media/<ID>.json,
// entries/<ID>.json, revisions/<ID>.json, menus/<ID>.json, redirects/<ID>.json and import.txt, the report of the import.
const entriesOut = "testdata/out-entries"

// What becomes of each item of entries.xml that is not an attachment, a form or an item of a menu, as the WXR and the rules say (the numbers are the
// wp:post_id). The test does not take them from what the import made: an item that became a draft by mistake would then
// be missing from both sides.
var (
	// The pages 10 to 16 and the posts 101 to 110 and 120 are the published posts and pages that are not drafts; 201 and 202
	// are of the type works, and 211 of the type staff.
	entriesPublished = []int64{10, 11, 12, 13, 14, 15, 16, 101, 102, 103, 104, 105, 106, 107, 108, 109, 110, 120, 201, 202, 211}
	entriesScheduled = []int64{118}
	// 17 is a draft; 18 is published under it; 19 is private with a password; 111 has no title; 112 and 113 are drafts; 114
	// is pending; 115 is private; 116 is published with a password and 117 scheduled with one; 212 lacks the required field.
	entriesDrafts = []int64{17, 18, 19, 111, 112, 113, 114, 115, 116, 117, 212}
	// 119 is in the trash and 301 is of a type that the schema file does not define.
	entriesNotImported = []int64{119, 301}
)

const (
	// entriesPaths is the number of the published posts and pages: 7 pages and 11 posts.
	entriesPaths = 18
	// entriesProtected is the number of the items that are private or have a password: 19, 115, 116 and 117.
	entriesProtected = 4
	// entriesPasswords is the number of the different passwords in the WXR.
	entriesPasswords = 3
)

// entriesExceptions are the published posts and pages whose paths are not those of their links, with their paths. The
// link of the post 102 has the category with the smaller term_id, and Yoast SEO has the other as its primary category.
var entriesExceptions = map[int64]string{102: "/columns/autumn-event/"}

func entriesSampleDefs(t *testing.T) *content.Site {
	t.Helper()
	defs := new(content.Site)
	if err := defs.UnmarshalSchema(readTestdata(t, "entries-schema.yaml")); err != nil {
		t.Fatal(err)
	}
	return defs
}

// entriesInput is a WXR of testdata that goes through the stages of an import, the files of its attachments in the copy of the
// uploads of the old site, and the number of media that they make.
type entriesInput struct {
	wxr   string
	files map[string][]byte
	media int
}

// entriesSampleInput is entries.xml, whose attachments are a medium each.
func entriesSampleInput() entriesInput {
	files := entriesSampleFiles()
	return entriesInput{wxr: "entries.xml", files: files, media: len(files)}
}

// entriesImport reads the WXR of testdata with the name into an import with a report of its own. There is no REST API for it.
func entriesImport(t *testing.T, name string) *Import {
	t.Helper()
	e, rep := readBodiesFile(t, name)
	return New(name, e, rep)
}

// entriesSampleFiles are the files of the attachments of entries.xml in the copy of the uploads of the old site.
func entriesSampleFiles() map[string][]byte {
	return map[string][]byte{
		"2026/10/photo.png": testPNG(64, 32, 1),
		"2026/10/share.png": testPNG(60, 30, 2),
		"2026/10/guide.pdf": testPDF(),
	}
}

// entriesSampleProposal proposes the settings of entries.xml, and returns them as the file that the person corrects,
// read back, with the report of the proposal.
func entriesSampleProposal(t *testing.T, defs *content.Site) (settings *Settings, file, report string) {
	t.Helper()
	return entriesProposal(t, "entries.xml", defs)
}

// entriesProposal is entriesSampleProposal for the WXR of testdata with the name.
func entriesProposal(t *testing.T, name string, defs *content.Site) (settings *Settings, file, report string) {
	t.Helper()
	imp := entriesImport(t, name)
	proposed, err := imp.ProposeSettings(defs)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := proposed.WriteJSON(&b); err != nil {
		t.Fatal(err)
	}
	settings, err = ReadSettings("settings.json", b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(settings, proposed) {
		t.Errorf("ReadSettings gave %+v, want %+v", settings, proposed)
	}
	return settings, b.String(), reportText(t, imp.Report)
}

// correctEntriesSettings makes the changes that the person who imports makes in the file that the proposal wrote, which
// the proposal could not know: the time zone, and the page of the posts, which is page 11 of the WXR; the names of the page
// templates in the theme of the site, of which the person leaves one out, for the import to name it as it does by default,
// and gives none to another; the field of the schema file that a custom field is the value of; the address of the special
// mail tag of the recipient of the form, which the WXR does not have; and the places of the two menus, which the WXR does not
// have either.
func correctEntriesSettings(t *testing.T, s *Settings) {
	t.Helper()
	fields := s.Fields["works"]
	for _, key := range []string{"templates/landing.php", "templates/retired.php", "templates/wide.php"} {
		if _, ok := s.PageTemplates[key]; !ok {
			t.Fatalf("the proposal has no page template %q: %v", key, s.PageTemplates)
		}
	}
	if _, ok := fields["work_year"]; !ok || s.Site.TimeZone != "" || s.Site.PostsPage != 0 || s.Site.FrontPage != 10 || s.SEO.Plugin != "yoast" {
		t.Fatalf("the proposal is not what the corrections are for: %+v, %+v, %v", s.Site, s.SEO, fields)
	}
	if addr, ok := s.MailTags["_site_admin_email"]; !ok || addr != "" || len(s.MailTags) != 1 {
		t.Fatalf("the proposal has the mail tags %v, want only _site_admin_email with no address", s.MailTags)
	}
	s.MailTags["_site_admin_email"] = "admin@example.jp"
	want := map[string]MenuSettings{"main-menu": {Locations: []string{}}, "footer-menu": {Locations: []string{}}}
	if !reflect.DeepEqual(s.Menus, want) {
		t.Fatalf("the proposal has the menus %v, want %v: both with no location", s.Menus, want)
	}
	s.Menus["main-menu"] = MenuSettings{Locations: []string{"header"}}
	s.Menus["footer-menu"] = MenuSettings{Locations: []string{"footer"}}
	s.Site.TimeZone = "Asia/Tokyo"
	s.Site.PostsPage = 11
	s.PageTemplates["templates/wide.php"] = "full-width"
	s.PageTemplates["templates/retired.php"] = ""
	delete(s.PageTemplates, "templates/landing.php")
	fields["work_year"] = "year"
}

// entriesRun is an import of entries.xml that went through every stage.
type entriesRun struct {
	imp   *Import
	docs  []*EntryDoc
	forms []content.Form
	menus []content.Menu
	// redirects, and the terms, the authors and the media that Redirects was given
	redirects []content.Redirect
	golden    map[string]string
	loaded    *content.Site // the site read back from its documents, as the build reads it
}

// document adds the file name, which marshal writes, to the golden files.
func (r *entriesRun) document(t *testing.T, name string, marshal func() ([]byte, error)) {
	t.Helper()
	b, err := marshal()
	if err != nil {
		t.Fatal(err)
	}
	r.golden[name] = string(b) + "\n"
}

// runEntriesSample imports entries.xml with settings, the corrected settings, and the schema file defs, as a new import
// with a new report: the plan, the site, the terms, the author profiles, the media, and the entries.
func runEntriesSample(t *testing.T, settings *Settings, defs *content.Site) *entriesRun {
	t.Helper()
	return runEntries(t, entriesSampleInput(), settings, defs)
}

// runEntries is runEntriesSample for the WXR of in.
func runEntries(t *testing.T, in entriesInput, settings *Settings, defs *content.Site) *entriesRun {
	t.Helper()
	imp := entriesImport(t, in.wxr)
	if err := imp.PlanEntries(settings, defs); err != nil {
		t.Fatal(err)
	}
	if err := imp.PlanMedia(); err != nil {
		t.Fatal(err)
	}
	site, err := imp.Site(settings, defs)
	if err != nil {
		t.Fatalf("Site = %v", err)
	}
	terms, err := imp.Terms(site)
	if err != nil {
		t.Fatal(err)
	}
	authors, err := imp.Authors(site)
	if err != nil {
		t.Fatal(err)
	}
	forms, err := imp.Forms(site, settings)
	if err != nil {
		t.Fatal(err)
	}
	media, err := imp.Media(context.Background(), site, MediaOptions{Files: filesDir(t), Uploads: uploads(in.files), By: mediaTestBy})
	if err != nil {
		t.Fatal(err)
	}
	if len(media) != in.media {
		t.Fatalf("Media gave %d documents, want %d", len(media), in.media)
	}
	docs, err := collectEntries(context.Background(), imp, settings, site)
	if err != nil {
		t.Fatalf("Entries = %v", err)
	}
	terms = append(terms, imp.TermCopies()...)
	r := &entriesRun{imp: imp, docs: docs, golden: make(map[string]string)}
	for _, term := range terms {
		r.document(t, "terms/"+term.ID+".json", term.MarshalJSON)
	}
	for _, a := range authors {
		r.document(t, "authors/"+a.ID+".json", a.MarshalJSON)
	}
	// The forms are written after the entries, which take out of them the links to entries that they do not import.
	for _, f := range forms {
		r.document(t, "forms/"+f.ID+".json", f.MarshalJSON)
		var back content.Form
		if err := back.UnmarshalJSON([]byte(r.golden["forms/"+f.ID+".json"])); err != nil || !reflect.DeepEqual(back, f) {
			t.Errorf("form %s reads back as %+v, %v, want %+v", f.ID, back, err, f)
		}
	}
	r.forms = forms
	for _, m := range media {
		r.document(t, "media/"+m.ID+".json", m.MarshalJSON)
	}
	for _, d := range docs {
		r.document(t, "entries/"+d.Entry.ID+".json", d.Entry.MarshalJSON)
		r.document(t, "revisions/"+d.RevisionID+".json", d.Revision.MarshalJSON)
	}
	// The menus link to the entries, which Entries has decided.
	menus, err := imp.Menus(site, settings)
	if err != nil {
		t.Fatalf("Menus = %v", err)
	}
	r.menus = menus
	for _, m := range menus {
		r.document(t, "menus/"+m.ID+".json", m.MarshalJSON)
		var back content.Menu
		if err := back.UnmarshalJSON([]byte(r.golden["menus/"+m.ID+".json"])); err != nil || !reflect.DeepEqual(back, m) {
			t.Errorf("menu %s reads back as %+v, %v, want %+v", m.ID, back, err, m)
		}
	}
	// The redirects go to what was imported, after the menus.
	redirects, err := imp.Redirects(site, RedirectOptions{Defs: defs, Terms: terms, Authors: authors, Media: media, Forms: forms})
	if err != nil {
		t.Fatalf("Redirects = %v", err)
	}
	r.redirects = redirects
	for _, rd := range redirects {
		r.document(t, "redirects/"+rd.ID+".json", rd.MarshalJSON)
		var back content.Redirect
		if err := back.UnmarshalJSON([]byte(r.golden["redirects/"+rd.ID+".json"])); err != nil || !reflect.DeepEqual(back, rd) {
			t.Errorf("redirect %s reads back as %+v, %v, want %+v", rd.ID, back, err, rd)
		}
	}
	r.golden["import.txt"] = reportText(t, imp.Report)

	// The site settings are written after the entries, which can leave the front page and the posts page out of them.
	settingsDoc, err := site.MarshalSettings()
	if err != nil {
		t.Fatal(err)
	}
	schemaDoc, err := site.MarshalSchema()
	if err != nil {
		t.Fatal(err)
	}
	r.golden["site/settings.json"] = string(settingsDoc) + "\n"
	r.golden["site/schema.yaml"] = string(schemaDoc)
	r.loaded, err = content.LoadSite(content.SiteFile{Name: "site/settings.json", Data: settingsDoc},
		content.SiteFile{Name: "site/schema.yaml", Data: schemaDoc}, imp.Ref)
	if err != nil {
		t.Fatalf("LoadSite = %v", err)
	}
	return r
}

// checkEntriesStatuses checks the status of every entry against the lists above, and that the lists have every item that
// is not an attachment.
func checkEntriesStatuses(t *testing.T, r *entriesRun) {
	t.Helper()
	want := make(map[int64]content.Status)
	for status, posts := range map[content.Status][]int64{
		content.StatusPublished: entriesPublished, content.StatusScheduled: entriesScheduled, content.StatusDraft: entriesDrafts,
	} {
		for _, post := range posts {
			if _, dup := want[post]; dup {
				t.Fatalf("the item %d is in two lists", post)
			}
			want[post] = status
		}
	}
	for i := range r.imp.WXR.Items {
		it := &r.imp.WXR.Items[i]
		_, imported := want[it.ID]
		gone := slices.Contains(entriesNotImported, it.ID)
		if it.Type != "attachment" && it.Type != formType && it.Type != menuItemType && imported == gone {
			t.Errorf("the item %d (%s) is in the lists of the imported items: %t, of the others: %t, want one of them", it.ID, it.Type, imported, gone)
		}
	}
	if len(r.docs) != len(want) {
		t.Errorf("%d entries were given, want %d", len(r.docs), len(want))
	}
	for _, d := range r.docs {
		if status, ok := want[d.Post]; !ok || d.Entry.Status != status {
			t.Errorf("the entry of the item %d is %q, want %q (given: %t)", d.Post, d.Entry.Status, status, ok)
		}
	}
	if d := docOf(r.docs, 118); d == nil || d.Entry.ScheduledAt != "2026-12-28T10:00:00+09:00" || d.Entry.ScheduledRevision != d.RevisionID {
		t.Errorf("the scheduled entry of the item 118 is %+v", d)
	}
	var paths int
	for _, post := range entriesPublished {
		if it := r.imp.WXR.Post(post); it.Type == "post" || it.Type == "page" {
			paths++
		}
	}
	if paths != entriesPaths {
		t.Errorf("the lists have %d published posts and pages, want %d", paths, entriesPaths)
	}
}

// checkCategoryRules checks the posts that have two categories, which tell the rules of the first category apart: the
// link names the one with the larger term_id (101); the link names the smaller and Yoast SEO names the other (102);
// neither (103); and the link names the larger and Yoast SEO the smaller, where the link comes first (120). In each, the
// WXR lists them in the order that none of the rules gives.
func checkCategoryRules(t *testing.T, r *entriesRun) {
	t.Helper()
	columns, events := termIDOf(t, r.imp, "category", "columns"), termIDOf(t, r.imp, "category", "events")
	if r.imp.WXR.Term("category", 4).Slug != "events" || r.imp.WXR.Term("category", 5).Slug != "columns" {
		t.Fatal("events must have the smaller term_id, and columns the larger")
	}
	for _, tt := range []struct {
		post int64
		want []string
		path string
	}{
		{101, []string{columns, events}, "/columns/spring-news/"},
		{102, []string{columns, events}, "/columns/autumn-event/"},
		{103, []string{events, columns}, "/events/winter-reading/"},
		{120, []string{columns, events}, "/columns/summer-event/"},
	} {
		d := docOf(r.docs, tt.post)
		if d == nil {
			t.Fatalf("no entry for the item %d", tt.post)
		}
		path, err := r.loaded.EntryPath(&d.Entry, &d.Revision, r.imp.PathRef)
		if got := d.Revision.Terms[content.TaxonomyCategory]; !slices.Equal(got, tt.want) || path != tt.path || err != nil {
			t.Errorf("the categories of the item %d are %v and its path is %q, %v, want %v and %q", tt.post, got, path, err, tt.want, tt.path)
		}
	}
}

// checkSampleForms checks the forms of entries.xml: the form 401 is made, with the addresses of its recipient and the one that
// the corrected settings give for its special mail tag, and a consent that links to the page 12, which the page 12 has the
// form of in its body; the form 402 has no field that can be imported, so it is not made.
func checkSampleForms(t *testing.T, r *entriesRun) {
	t.Helper()
	if len(r.forms) != 1 {
		t.Fatalf("Forms gave %d forms, want 1", len(r.forms))
	}
	f := r.forms[0]
	if kind, id, ok := r.imp.IDs.Lookup(Object{Kind: ObjectPost, ID: 401}); !ok || kind != content.RefForm || id != f.ID {
		t.Errorf("the item 401 is %v %q, %t, want the form %q", kind, id, ok, f.ID)
	}
	if _, _, ok := r.imp.IDs.Lookup(Object{Kind: ObjectPost, ID: 402}); ok {
		t.Error("the item 402, which has no field that can be imported, is in the table")
	}
	if want := []string{"info@example.jp", "admin@example.jp"}; !slices.Equal(f.Notify, want) {
		t.Errorf("the form notifies %q, want %q", f.Notify, want)
	}
	page := docOf(r.docs, 12)
	if page == nil {
		t.Fatal("no entry for the item 12")
	}
	var policies int
	for _, field := range f.Fields {
		if field.Type == content.FormConsent {
			policies++
			if field.Policy[r.loaded.DefaultLanguage] != page.Entry.ID {
				t.Errorf("the policy of the consent is %v, want the entry %s of the item 12", field.Policy, page.Entry.ID)
			}
		}
	}
	if policies != 1 {
		t.Errorf("the form has %d consent fields, want 1", policies)
	}
	if !strings.Contains(r.golden["revisions/"+page.RevisionID+".json"], f.ID) {
		t.Errorf("the revision of the item 12 does not refer to the form %s", f.ID)
	}
}

// checkSampleMenus checks the menus of entries.xml: the main menu, which has the place header, has the items that the WXR and
// the rules say, which link to the entries and the terms that were imported, and the footer menu has two. outline writes each
// item as in the tests of Menus.
func checkSampleMenus(t *testing.T, r *entriesRun) {
	t.Helper()
	if len(r.menus) != 2 {
		t.Fatalf("Menus gave %d menus, want 2", len(r.menus))
	}
	run := &menuRun{imp: r.imp, site: r.loaded, names: make(map[string]string)}
	for _, post := range []int64{10, 12, 13, 15, 17, 101} {
		if _, id, ok := r.imp.IDs.Lookup(Object{Kind: ObjectPost, ID: post}); ok {
			run.names[id] = fmt.Sprintf("entry %d", post)
		}
	}
	if _, id, ok := r.imp.IDs.Lookup(TermObject(r.imp.WXR.Term("category", 5))); ok {
		run.names[id] = "term 5"
	}
	main, footer := r.menus[0], r.menus[1]
	if main.Title != "メインメニュー" || main.Location != "header" || footer.Title != "フッターメニュー" || footer.Location != "footer" ||
		main.Language != "ja" || footer.Language != "ja" {
		t.Errorf("the menus are %q at %q and %q at %q", main.Title, main.Location, footer.Title, footer.Location)
	}
	sameStrings(t, "the items of the main menu", run.outline(main.Items), []string{
		`"会社案内" -> entry 12`,
		`  "" -> entry 13`,
		`"お知らせ&ニュース" -> entry 101`,
		`"コラム" -> term 5`,
		`"概要" -> entry 13`,
		`"外部サイト" -> https://www.example.org/ [new tab]`,
		`"電話" -> tel:+81-3-1234-5678`,
		`"サービス" (heading)`,
		`  "サービス一覧" -> entry 15`,
		`"準備中" -> entry 17`,
	})
	sameStrings(t, "the items of the footer menu", run.outline(footer.Items), []string{
		`"トップ" -> entry 10`,
		`"最新の記事" -> entry 101`,
	})
}

// checkEntriesOldURLs checks where the old addresses of entries.xml go: an old slug, the address of a link that the site does not
// follow, ?p= and ?page_id=, ?cat= and ?tag=, and the files of the media, to the entries, the pages, the terms and the media
// that were imported; and that what the old site would not have shown, a draft, or what the rules leave out (an address of
// another page of the new site, and one that two entries have), is served by no redirect.
func checkEntriesOldURLs(t *testing.T, r *entriesRun, resolved []siteplan.Redirect) {
	t.Helper()
	entry := func(post int64) (string, string) {
		d := docOf(r.docs, post)
		if d == nil {
			t.Fatalf("no entry for the item %d", post)
		}
		path, err := r.loaded.EntryPath(&d.Entry, &d.Revision, r.imp.PathRef)
		if err != nil {
			t.Fatal(err)
		}
		return d.Entry.ID, path
	}
	for _, tt := range []struct {
		target string
		post   int64
	}{
		// Two old slugs of one post, the old slug of a post without a category, which has the default one, and of a custom type.
		{"/columns/garden-tips/", 106}, {"/columns/gardening-guide/", 106},
		{"/uncategorized/legacy-no-category/", 105}, {"/works/old-station-project/", 201},
		// The link of the post 102, which has the category with the smaller term_id, and the new site the other.
		{"/events/autumn-event/", 102},
		{"/?p=106", 106}, {"/?p=10", 10}, {"/?p=201", 201}, {"/?page_id=13", 13}, {"/?page_id=10", 10}, {"/?p=13", 13},
	} {
		id, path := entry(tt.post)
		wantServed(t, r.redirects, resolved, tt.target, id, path)
	}
	for _, target := range []string{"/wp-content/uploads/2026/10/photo.png", "/wp-content/uploads/2026/10/guide.pdf"} {
		var id string
		for _, m := range r.imp.MediaURLs() {
			if m.Path == target {
				id = m.Media
			}
		}
		if id == "" {
			t.Fatalf("%s is not a file of a medium", target)
		}
		wantServed(t, r.redirects, resolved, target, id, "/files/"+id)
	}
	for _, tt := range []struct {
		target, taxonomy string
		id               int64
	}{{"/?cat=5", "category", 5}, {"/?tag=spring", "post_tag", 0}} {
		var term *wxr.Term
		if tt.id != 0 {
			term = r.imp.WXR.Term(tt.taxonomy, tt.id)
		} else {
			term = r.imp.WXR.TermBySlug(tt.taxonomy, "spring")
		}
		_, id, ok := r.imp.IDs.Lookup(TermObject(term))
		if !ok {
			t.Fatalf("the term %s was not imported", tt.target)
		}
		doc := sampleSite(t, r.loaded, r.golden).Terms[id]
		path, err := r.loaded.TermPath(&doc.V, r.imp.PathRef)
		if err != nil {
			t.Fatal(err)
		}
		wantServed(t, r.redirects, resolved, tt.target, id, path)
	}
	for _, target := range []string{
		"/?p=17", "/?page_id=17", "/?p=112", "/?p=118", "/?p=119", "/?p=301", // a draft, a scheduled entry, one in the trash, one not imported
		"/columns/faq/",           // the page of the post 110, and the old slug of the post 108
		"/columns/shared-old/",    // the old slug of two posts
		"/works/station-project/", // the page of the item 201, and the link of the item 202, whose slug was made another
		"/events/draft-old/",      // the old slug of a draft
	} {
		if rd, ok := resolveOld(r.redirects, target); ok {
			t.Errorf("a request for %s is served by %+v, want no redirect", target, rd)
		}
	}
}

// checkEntriesSecrets checks that none of the output has a password or an email address of the WXR, which the WXR has.
func checkEntriesSecrets(t *testing.T, imp *Import, golden map[string]string) {
	t.Helper()
	checkSecrets(t, imp, golden, entriesPasswords, 2)
}

// checkSecrets is checkEntriesSecrets for a WXR that has the number of passwords and of email addresses of authors.
func checkSecrets(t *testing.T, imp *Import, golden map[string]string, wantPasswords, wantEmails int) {
	t.Helper()
	passwords := make(map[string]bool)
	for i := range imp.WXR.Items {
		if pw := imp.WXR.Items[i].Password; pw != "" {
			passwords[pw] = true
		}
	}
	emails := 0
	secrets := slices.Collect(maps.Keys(passwords))
	for _, a := range imp.WXR.Authors {
		if a.Email != "" {
			emails++
			secrets = append(secrets, a.Email)
		}
	}
	if len(passwords) != wantPasswords || emails != wantEmails {
		t.Fatalf("the WXR has %d passwords and %d email addresses, want %d and %d", len(passwords), emails, wantPasswords, wantEmails)
	}
	// The forms have the addresses to notify, which are the recipients of the mails in the WXR and the corrected mailTags:
	// those of the authors must not be in them either.
	for name, text := range golden {
		if strings.Contains(text, "@") && !strings.HasPrefix(name, "forms/") {
			t.Errorf("%s has an @: an email address of the WXR got into the output", name)
		}
		for _, secret := range secrets {
			if strings.Contains(text, secret) {
				t.Errorf("%s has %q, which the WXR has as a password or an email address", name, secret)
			}
		}
	}
}

// checkSettingsPagesAreDrafts imports entries.xml with settings in which the front page, or the posts page, is page 17,
// which the import makes a draft. The site settings must leave it out, and the posts page too if the front page is: it
// cannot be without one.
func checkSettingsPagesAreDrafts(t *testing.T, settings *Settings, defs *content.Site) {
	t.Helper()
	const front, posts = "front page", "posts page"
	for _, tt := range []struct {
		name       string
		frontPage  int64
		postsPage  int64
		wantFront  bool
		lines      []string
		exceptions map[int64]string
	}{
		{
			name: front, frontPage: 17, postsPage: 11,
			lines: []string{
				"skipped: the front page, page 17, is not published here; it is left out of the site settings -> site/settings.json#/frontPage",
				"skipped: the posts page, page 11, is left out: the site has no front page -> site/settings.json#/postsPage",
			},
			// The page 10 is no longer the front page, so its path is that of the URL rule of the pages.
			exceptions: map[int64]string{10: "/home/"},
		},
		{
			name: posts, frontPage: 10, postsPage: 17, wantFront: true,
			lines: []string{"skipped: the posts page, page 17, is not published here; it is left out of the site settings -> site/settings.json#/postsPage"},
		},
	} {
		t.Run("the "+tt.name+" is a draft", func(t *testing.T) {
			s := *settings
			s.Site.FrontPage, s.Site.PostsPage = tt.frontPage, tt.postsPage
			r := runEntriesSample(t, &s, defs)
			if got := r.loaded.FrontPage != nil; got != tt.wantFront || r.loaded.PostsPage != nil {
				t.Errorf("the site has the front page %v and the posts page %v, want a front page: %t and no posts page", r.loaded.FrontPage, r.loaded.PostsPage, tt.wantFront)
			}
			except := maps.Clone(entriesExceptions)
			maps.Copy(except, tt.exceptions)
			if counts := checkSampleEntries(t, r.imp, r.loaded, r.docs, except); counts.paths != entriesPaths {
				t.Errorf("%d paths were compared, want %d", counts.paths, entriesPaths)
			}
			var lines []string
			for _, e := range r.imp.Report.Entries() {
				if e.Target.File == "site/settings.json" {
					lines = append(lines, fmt.Sprintf("%s: %s -> %s#%s", e.Kind, e.Message, e.Target.File, e.Target.Pointer))
				}
			}
			sameSet(t, "the entries of the report about the site settings", lines, tt.lines)
		})
	}
}

// TestEntriesSample proposes the settings of entries.xml, which has the posts, pages and items of custom types of a
// WordPress in every status, with the settings of Yoast SEO and custom fields, corrects the settings as a person does,
// imports it, and compares the files with the golden files in testdata/out-entries.
func TestEntriesSample(t *testing.T) {
	defs := entriesSampleDefs(t)
	settings, file, report := entriesSampleProposal(t, defs)
	if again, againFile, againReport := entriesSampleProposal(t, defs); !reflect.DeepEqual(again, settings) || againFile != file || againReport != report {
		t.Error("the proposals of two imports of entries.xml differ")
	}
	golden := map[string]string{"settings.json": file, "propose.txt": report}
	correctEntriesSettings(t, settings)
	r := runEntriesSample(t, settings, defs)
	maps.Copy(golden, r.golden)

	checkEntriesStatuses(t, r)
	checkCategoryRules(t, r)
	checkEntriesSecrets(t, r.imp, golden)
	checkSampleForms(t, r)
	checkSampleMenus(t, r)
	counts := checkSampleEntries(t, r.imp, r.loaded, r.docs, entriesExceptions)
	if counts.paths != entriesPaths || counts.protected != entriesProtected {
		t.Errorf("%d paths were compared and %d items are private or have a password, want %d and %d", counts.paths, counts.protected, entriesPaths, entriesProtected)
	}

	// The same input gives the same files and the same report, from another import.
	if again := runEntriesSample(t, settings, defs); !maps.Equal(again.golden, r.golden) || entriesText(t, again.imp, again.docs) != entriesText(t, r.imp, r.docs) {
		t.Error("two imports of entries.xml with the same settings differ")
	}
	resolved := checkSampleRedirects(t, r.loaded, golden)
	checkEntriesOldURLs(t, r, resolved)
	checkSettingsPagesAreDrafts(t, settings, defs)

	if *update {
		if err := os.RemoveAll(entriesOut); err != nil {
			t.Fatal(err)
		}
	}
	names := slices.Sorted(maps.Keys(golden))
	for _, name := range names {
		checkGolden(t, filepath.Join(entriesOut, filepath.FromSlash(name)), golden[name])
	}
	if got := goldenFiles(t, entriesOut); !slices.Equal(got, names) {
		t.Errorf("%s has %q, want %q", entriesOut, got, names)
	}
}
