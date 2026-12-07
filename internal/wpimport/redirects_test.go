package wpimport

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/siteplan"
	"github.com/WhiteRoomLab/whiteroom/internal/wprest"
	"github.com/WhiteRoomLab/whiteroom/internal/wxr"
)

// decodeSampleDocs decodes the documents of one directory of golden, such as "terms/", by ID, into docs of siteplan.
func decodeSampleDocs[T any, P interface {
	*T
	UnmarshalJSON(data []byte) error
}](t *testing.T, golden map[string]string, dir string) map[string]*siteplan.Doc[T] {
	t.Helper()
	docs := make(map[string]*siteplan.Doc[T])
	for name, text := range golden {
		id, ok := strings.CutPrefix(name, dir+"/")
		if !ok {
			continue
		}
		id = strings.TrimSuffix(id, ".json")
		d := &siteplan.Doc[T]{File: content.SiteFile{Name: name}}
		if err := P(&d.V).UnmarshalJSON([]byte(text)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		docs[id] = d
	}
	return docs
}

// sampleSite is the siteplan.Site of the documents that an import of a sample wrote, read back from their JSON as the build
// reads them, without a theme.
func sampleSite(t *testing.T, loaded *content.Site, golden map[string]string) *siteplan.Site {
	t.Helper()
	s := &siteplan.Site{
		Settings: content.SiteFile{Name: "site/settings.json"}, Schema: content.SiteFile{Name: "site/schema.yaml"},
		Site:      loaded,
		Terms:     decodeSampleDocs[content.Term](t, golden, "terms"),
		Media:     decodeSampleDocs[content.Media](t, golden, "media"),
		Authors:   decodeSampleDocs[content.AuthorProfile](t, golden, "authors"),
		Menus:     decodeSampleDocs[content.Menu](t, golden, "menus"),
		Forms:     decodeSampleDocs[content.Form](t, golden, "forms"),
		Redirects: decodeSampleDocs[content.Redirect](t, golden, "redirects"),
		Entries:   make(map[string]*siteplan.Entry),
	}
	revisions := decodeSampleDocs[content.Revision](t, golden, "revisions")
	for id, d := range decodeSampleDocs[content.Entry](t, golden, "entries") {
		e := &siteplan.Entry{File: d.File, E: d.V}
		if d.V.Status == content.StatusPublished {
			rev := revisions[d.V.PublishedRevision]
			if rev == nil {
				t.Fatalf("%s: the published revision %s is not a document", d.File.Name, d.V.PublishedRevision)
			}
			e.RevFile, e.Rev = rev.File, &rev.V
		}
		s.Entries[id] = e
	}
	return s
}

// sampleProblems runs what the build runs on the documents of a site that has no theme: the checks across the entities, the
// plan of the pages and the other outputs, the redirects that the servers serve, and the checks of the duplicates of the
// outputs. It returns the problems as "file#pointer: message", sorted, the redirects with their targets resolved, and the
// warnings.
func sampleProblems(t *testing.T, s *siteplan.Site) (problems []string, resolved []siteplan.Redirect, warnings []string) {
	t.Helper()
	add := func(into *[]string) siteplan.Report {
		return func(f content.SiteFile, pointer, msg string) {
			*into = append(*into, f.Name+"#"+pointer+": "+msg)
		}
	}
	s.CheckAcross(add(&problems))
	plan := s.Plan(add(&problems))
	resolved = s.ResolveRedirects(plan, func(id string) (string, error) { return "/files/" + id, nil }, add(&warnings), add(&problems))
	siteplan.CheckOutputs(plan.Outputs, resolved, add(&problems))
	slices.Sort(problems)
	return problems, resolved, warnings
}

// checkSampleRedirects checks the menus, the forms and the redirects of a sample against the rest of its documents: none of
// them has a problem of the checks that the build runs, and no redirect is in a loop. No other document has one either.
func checkSampleRedirects(t *testing.T, loaded *content.Site, golden map[string]string) []siteplan.Redirect {
	t.Helper()
	site := sampleSite(t, loaded, golden)
	// The check is of the documents that the import wrote, all of them.
	for dir, n := range map[string]int{
		"entries": len(site.Entries), "terms": len(site.Terms), "media": len(site.Media), "authors": len(site.Authors),
		"menus": len(site.Menus), "forms": len(site.Forms), "redirects": len(site.Redirects),
	} {
		want := 0
		for name := range golden {
			if strings.HasPrefix(name, dir+"/") {
				want++
			}
		}
		if n != want || (n == 0 && dir != "forms") {
			t.Errorf("the site to check has %d of %s, want the %d of the documents", n, dir, want)
		}
	}
	// Each menu, form and redirect passes the validation of its document, as the build validates it, against the documents
	// that were read back.
	for id, d := range site.Menus {
		if err := d.V.Validate(loaded, site.Ref); err != nil {
			t.Errorf("menu %s: Validate: %v", id, err)
		}
	}
	for id, d := range site.Forms {
		if err := d.V.Validate(loaded, site.Ref); err != nil {
			t.Errorf("form %s: Validate: %v", id, err)
		}
	}
	for id, d := range site.Redirects {
		if err := d.V.Validate(loaded, site.Ref); err != nil {
			t.Errorf("redirect %s: Validate: %v", id, err)
		}
	}
	problems, resolved, warnings := sampleProblems(t, site)
	if len(warnings) > 0 {
		t.Errorf("the redirects have warnings: %q", warnings)
	}
	for _, p := range problems {
		t.Errorf("the documents have a problem: %s", p)
	}
	return resolved
}

// resolveOld returns the redirect that serves the request target, a path with its query as a browser sends it, of the
// redirects as the build resolves them, as the servers choose it: the one with more query parameters first, and then the
// smaller from.
func resolveOld(redirects []content.Redirect, target string) (content.Redirect, bool) {
	var best content.Redirect
	found := false
	for _, r := range redirects {
		if r.Matches(target) && (!found || siteplan.ComparePrecedence(r.From, best.From) < 0) {
			best, found = r, true
		}
	}
	return best, found
}

// wantServed checks that a request for target is served by a redirect to the entity id, which the build resolves to the path
// path with the status 301.
func wantServed(t *testing.T, redirects []content.Redirect, resolved []siteplan.Redirect, target, id, path string) {
	t.Helper()
	r, ok := resolveOld(redirects, target)
	if !ok || r.To != id || r.Status != 301 {
		t.Errorf("a request for %s is served by %+v, %t, want a redirect to %s", target, r, ok, id)
		return
	}
	for _, got := range resolved {
		if got.From == r.From {
			if got.To != path || got.Status != 301 || got.Generated {
				t.Errorf("the redirect for %s goes to %q with %d, want %q with 301", target, got.To, got.Status, path)
			}
			return
		}
	}
	t.Errorf("the redirect for %s is not among the redirects that the build resolves", target)
}

// redirectOpts are what a test of Redirects changes in the import of a wpSite.
type redirectOpts struct {
	rest     bool
	edit     func(e *wxr.Export)      // the WXR, before the dates are given
	restEdit func(s *wprest.Snapshot) // the REST API
	tune     func(s *Settings)        // the settings that the proposal gave
	forms    []content.Form           // given to Redirects, which has the paths of their actions
	defs     func() *content.Site     // the schema file; permDefs if nil
}

// redirectRun is Redirects run for a wpSite.
type redirectRun struct {
	imp       *Import
	site      *content.Site
	docs      []*EntryDoc
	redirects []content.Redirect
	lines     []string // what Redirects added to the report, as "kind post [meta]: message"
}

// withDates gives the items of e that have none the dates of the other items, and the GMT dates of Japan.
func withDates(e *wxr.Export) {
	for i := range e.Items {
		it := &e.Items[i]
		if it.Date == "" {
			it.Date = "2026-10-01 09:00:00"
		}
		d, err := time.Parse("2006-01-02 15:04:05", it.Date)
		if err != nil {
			panic(err)
		}
		it.DateGMT = d.Add(-9 * time.Hour).Format("2006-01-02 15:04:05")
		it.Modified, it.ModifiedGMT = it.Date, it.DateGMT
	}
}

// runRedirectSite imports the site w, as the commands do after the proposal of its settings, and makes its redirects.
func runRedirectSite(t *testing.T, w *wpSite, o redirectOpts) *redirectRun {
	t.Helper()
	defs := permDefs
	if o.defs != nil {
		defs = o.defs
	}
	fresh := func() *Import {
		e := w.export()
		if o.edit != nil {
			o.edit(e)
		}
		withDates(e)
		imp := New("site.xml", e, NewReport(Info{File: "site.xml"}))
		if o.rest {
			imp.REST, imp.RESTFile = w.snapshot(), "rest.json"
			if o.restEdit != nil {
				o.restEdit(imp.REST)
			}
		}
		return imp
	}
	s, err := fresh().ProposeSettings(defs())
	if err != nil {
		t.Fatal(err)
	}
	s.Site.TimeZone, s.Site.Language = "Asia/Tokyo", "ja"
	if o.tune != nil {
		o.tune(s)
	}
	imp := fresh()
	if err := imp.PlanEntries(s, defs()); err != nil {
		t.Fatal(err)
	}
	if err := imp.PlanMedia(); err != nil {
		t.Fatal(err)
	}
	site, err := imp.Site(s, defs())
	if err != nil {
		t.Fatal(err)
	}
	terms, err := imp.Terms(site)
	if err != nil {
		t.Fatal(err)
	}
	authors, err := imp.Authors(site)
	if err != nil {
		t.Fatal(err)
	}
	docs, err := collectEntries(context.Background(), imp, s, site)
	if err != nil {
		t.Fatal(err)
	}
	// The attachments are media, as Media makes them.
	for i := range imp.WXR.Items {
		if it := &imp.WXR.Items[i]; it.Type == "attachment" {
			if _, id, ok := imp.IDs.Lookup(PostObject(it)); ok {
				imp.AddRef(content.RefMedia, id, content.Ref{Type: content.MediaImage})
			}
		}
	}
	before := make(map[Entry]bool)
	for _, e := range imp.Report.Entries() {
		before[e] = true
	}
	redirects, err := imp.Redirects(site, RedirectOptions{Defs: defs(), Terms: terms, Authors: authors, Forms: o.forms})
	if err != nil {
		t.Fatalf("Redirects = %v", err)
	}
	r := &redirectRun{imp: imp, site: site, docs: docs, redirects: redirects}
	for _, e := range imp.Report.Entries() {
		if before[e] {
			continue
		}
		line := fmt.Sprintf("%d", e.Source.ID)
		if e.Source.Record == recordREST {
			line = fmt.Sprintf("rest %s %d", e.Source.Type, e.Source.ID)
		}
		if e.Source.Meta != "" {
			line += " [" + e.Source.Meta + "]"
		}
		line = fmt.Sprintf("%s %s: %s", e.Kind, line, e.Message)
		r.lines = append(r.lines, line)
		if strings.Contains(line, "@") {
			t.Errorf("the record has an @: %s", line)
		}
	}
	// Every redirect is valid, in the canonical form, sorted by from, and known to the import.
	for i, rd := range redirects {
		again := rd
		again.Normalize()
		if again != rd {
			t.Errorf("redirect %+v changes by Normalize to %+v", rd, again)
		}
		if err := rd.Validate(site, imp.Ref); err != nil {
			t.Errorf("redirect %+v: Validate: %v", rd, err)
		}
		if _, ok := imp.Ref(content.RefRedirect, rd.ID); !ok || rd.Status != 301 {
			t.Errorf("redirect %+v is not recorded with AddRef, or its status is not 301", rd)
		}
		if i > 0 && redirects[i-1].From >= rd.From {
			t.Errorf("the redirects are not in the order of their froms: %q, %q", redirects[i-1].From, rd.From)
		}
		if want := imp.IDs.NewID(content.RefRedirect, "redirect\x00"+rd.From); rd.ID != want {
			t.Errorf("the ID of the redirect from %q is %s, want %s", rd.From, rd.ID, want)
		}
	}
	return r
}

// entryOf returns the ID of the entry of the item post.
func (r *redirectRun) entryOf(t *testing.T, post int64) string {
	t.Helper()
	d := docOf(r.docs, post)
	if d == nil {
		t.Fatalf("no entry for the item %d", post)
	}
	return d.Entry.ID
}

// toEntry returns the froms of the redirects to the entry of the item post.
func (r *redirectRun) toEntry(t *testing.T, post int64) []string {
	t.Helper()
	id := r.entryOf(t, post)
	var out []string
	for _, rd := range r.redirects {
		if rd.To == id {
			out = append(out, rd.From)
		}
	}
	return out
}

// froms returns the froms of the redirects.
func froms(redirects []content.Redirect) []string {
	var out []string
	for _, r := range redirects {
		out = append(out, r.From)
	}
	return out
}

// plain returns the froms that are neither an address of the settings Basic nor a file of a medium, in order.
func plain(froms []string) []string {
	var out []string
	for _, f := range froms {
		if !strings.HasPrefix(f, "/?") && !strings.HasPrefix(f, "/wp-content/") {
			out = append(out, f)
		}
	}
	return out
}

// oldMeta adds postmeta, given as keys and values, to the item with the ID post of e.
func oldMeta(e *wxr.Export, post int64, kv ...string) {
	for i := range e.Items {
		if e.Items[i].ID == post {
			for j := 0; j < len(kv); j += 2 {
				e.Items[i].Meta = append(e.Items[i].Meta, wxr.Meta{Key: kv[j], Value: kv[j+1]})
			}
			return
		}
	}
	panic("no item " + strconv.FormatInt(post, 10))
}

// setLink gives the item with the ID post of e the link.
func setLink(e *wxr.Export, post int64, link string) {
	for i := range e.Items {
		if e.Items[i].ID == post {
			e.Items[i].Link = link
			return
		}
	}
	panic("no item " + strconv.FormatInt(post, 10))
}

func TestRedirectsBasics(t *testing.T) {
	w := baseSite()
	w.structure = "/%year%/%monthnum%/%day%/%postname%/"
	r := runRedirectSite(t, w, redirectOpts{rest: true})
	want := []string{
		"/?author=1", "/?author=2", "/?cat=1", "/?cat=2", "/?cat=3",
		"/?p=11", "/?p=12", "/?p=13", "/?p=14", "/?p=15", "/?p=16", "/?p=21", "/?p=22", "/?p=23", "/?p=24", "/?p=31", "/?p=32",
		"/?page_id=21", "/?page_id=22", "/?page_id=23", "/?page_id=24", "/?tag=go", "/?tag=wp",
	}
	var got []string
	for _, rd := range r.redirects {
		got = append(got, rd.From)
	}
	if !slices.Equal(got, want) {
		t.Errorf("the froms are %q, want %q", got, want)
	}
	if len(r.lines) != 0 {
		t.Errorf("Redirects recorded %q, want nothing: the links of the site follow its rules, and registered redirects are not recorded", r.lines)
	}
	// The front page has both, a page has both, and a post has the first.
	if got, want := r.toEntry(t, 24), []string{"/?p=24", "/?page_id=24"}; !slices.Equal(got, want) {
		t.Errorf("the redirects to the front page are %q, want %q", got, want)
	}
	if got, want := r.toEntry(t, 11), []string{"/?p=11"}; !slices.Equal(got, want) {
		t.Errorf("the redirects to the post 11 are %q, want %q", got, want)
	}
	// The draft has none, and the targets are what each address of the settings Basic says.
	if got := r.toEntry(t, 17); got != nil {
		t.Errorf("the draft has the redirects %q", got)
	}
	for _, tt := range []struct {
		from     string
		taxonomy string
		id       int64
	}{{"/?cat=3", "category", 3}, {"/?tag=go", "post_tag", 5}} {
		_, id, _ := r.imp.IDs.Lookup(TermObject(r.imp.WXR.Term(tt.taxonomy, tt.id)))
		if rd, ok := resolveOld(r.redirects, tt.from); !ok || rd.To != id {
			t.Errorf("%s goes to %+v, %t, want the term %s", tt.from, rd, ok, id)
		}
	}
	_, admin, _ := r.imp.IDs.Lookup(UserObject("admin"))
	if rd, ok := resolveOld(r.redirects, "/?author=1"); !ok || rd.To != admin {
		t.Errorf("/?author=1 goes to %+v, %t, want the author %s", rd, ok, admin)
	}
}

func TestRedirectsLinks(t *testing.T) {
	w := baseSite()
	w.structure = "/%year%/%monthnum%/%day%/%postname%/"
	r := runRedirectSite(t, w, redirectOpts{
		rest: true,
		edit: func(e *wxr.Export) {
			// Links that the rules of the new site do not make: of a post, a page, a draft and a link that has a query.
			setLink(e, 12, "https://example.com/old/second/")
			setLink(e, 21, "https://example.com/aboutus")
			setLink(e, 17, "https://example.com/old-draft/")
			setLink(e, 13, "https://example.com/?p=13")
		},
		restEdit: func(s *wprest.Snapshot) {
			// The links of the REST API that the rules do not make: of a category and of a user, and one of a term that the
			// site does not import.
			for i := range s.Terms {
				switch s.Terms[i].ID {
				case 2:
					s.Terms[i].Link = "https://example.com/topics/news/"
				case 4:
					s.Terms[i].Link = "https://example.com/wp-tag/wp"
				}
			}
			s.Terms = append(s.Terms, wprest.Term{ID: 50, Taxonomy: "series", Slug: "x", Name: "x", Link: "https://example.com/series/x/"})
			s.Users[1].Link = "https://example.com/writers/editor/"
		},
	})
	_, news, _ := r.imp.IDs.Lookup(TermObject(r.imp.WXR.Term("category", 2)))
	_, wp, _ := r.imp.IDs.Lookup(TermObject(r.imp.WXR.Term("post_tag", 4)))
	_, editor, _ := r.imp.IDs.Lookup(UserObject("editor"))
	for _, tt := range []struct {
		target, to string
	}{
		{"/old/second/", r.entryOf(t, 12)}, {"/aboutus/", r.entryOf(t, 21)}, {"/topics/news/", news}, {"/wp-tag/wp/", wp},
		{"/writers/editor/", editor},
	} {
		if rd, ok := resolveOld(r.redirects, tt.target); !ok || rd.To != tt.to {
			t.Errorf("%s goes to %+v, %t, want %s", tt.target, rd, ok, tt.to)
		}
	}
	got := plain(froms(r.redirects))
	want := []string{"/aboutus", "/old/second/", "/topics/news/", "/wp-tag/wp", "/writers/editor/"}
	if !slices.Equal(got, want) {
		t.Errorf("the froms that are not of the settings Basic are %q, want %q", got, want)
	}
	if len(r.lines) != 0 {
		t.Errorf("Redirects recorded %q, want nothing", r.lines)
	}

	// Without the REST API, no link of a term or a user is known.
	r = runRedirectSite(t, w, redirectOpts{edit: func(e *wxr.Export) { setLink(e, 12, "https://example.com/old/second/") }})
	if got, want := plain(froms(r.redirects)), []string{"/old/second/"}; !slices.Equal(got, want) {
		t.Errorf("without the REST API the froms are %q, want %q", got, want)
	}

	// Plain permalinks: the links have queries, so the addresses are those of the settings Basic alone.
	w.structure = ""
	r = runRedirectSite(t, w, redirectOpts{rest: true})
	if got := plain(froms(r.redirects)); len(got) != 0 {
		t.Errorf("under Plain permalinks the froms are %q, want only those of the settings Basic", got)
	}
}

func TestRedirectsOldSlugsAndDates(t *testing.T) {
	w := baseSite()
	w.structure = "/%year%/%monthnum%/%day%/%postname%/"
	r := runRedirectSite(t, w, redirectOpts{
		edit: func(e *wxr.Export) {
			// The post 11, of 2026-10-26: each old slug and each old date, with the pairs of them.
			oldMeta(e, 11, "_wp_old_slug", "hi", "_wp_old_slug", "hey", "_wp_old_slug", "hi", "_wp_old_slug", "hello-world",
				"_wp_old_date", "2026-10-20", "_wp_old_date", "2026-10-26", "_wp_old_date", "2026-09-01")
			// What cannot be used: a slug with a "#", an empty one, a date that is none, a date of another form.
			oldMeta(e, 12, "_wp_old_slug", "a#b", "_wp_old_slug", "", "_wp_old_date", "yesterday", "_wp_old_date", "2026-10-02 08:00:00", "_wp_old_date", "2026-13-45")
			// What the old site did not have: of a draft, of an attachment, and of a post that is in the trash.
			oldMeta(e, 17, "_wp_old_slug", "draft-old")
			e.Items = append(e.Items,
				wxr.Item{ID: 90, Type: "attachment", Status: "inherit", Title: "a", Name: "a", Link: "https://example.com/a/",
					AttachmentURL: "https://example.com/wp-content/uploads/a.png",
					Meta:          wxr.MetaList{{Key: "_wp_old_slug", Value: "a-old"}, {Key: "_wp_old_date", Value: "2026-01-01"}}},
				wxr.Item{ID: 91, Type: "post", Status: "trash", Title: "t", Name: "t", Link: "https://example.com/2026/10/01/t/",
					Meta: wxr.MetaList{{Key: "_wp_old_slug", Value: "t-old"}}})
		},
	})
	wantTo11 := []string{
		"/2026/09/01/hello-world/", "/2026/09/01/hey/", "/2026/09/01/hi/",
		"/2026/10/20/hello-world/", "/2026/10/20/hey/", "/2026/10/20/hi/", "/2026/10/26/hey/", "/2026/10/26/hi/",
	}
	if got := plain(r.toEntry(t, 11)); !slices.Equal(got, wantTo11) {
		t.Errorf("the old addresses of the post 11 are %q, want %q", got, wantTo11)
	}
	if got := plain(r.toEntry(t, 12)); len(got) != 0 {
		t.Errorf("the post 12 has the old addresses %q, want none: none of its values can be used", got)
	}
	if got := froms(r.redirects); slices.Contains(got, "/2026/10/01/t/") || slices.Contains(got, "/2026/10/01/t-old/") {
		t.Errorf("the post in the trash has redirects: %q", got)
	}
	if got := plain(froms(r.redirects)); len(got) != len(wantTo11) {
		t.Errorf("the redirects that are not of the settings Basic are %q, want only those of the post 11", got)
	}
	want := []string{
		`skipped 12 [_wp_old_date]: the old date "2026-10-02 08:00:00" is not used: it is not a date like 2006-01-02`,
		`skipped 12 [_wp_old_date]: the old date "2026-13-45" is not used: it is not a date like 2006-01-02`,
		`skipped 12 [_wp_old_date]: the old date "yesterday" is not used: it is not a date like 2006-01-02`,
		`skipped 12 [_wp_old_slug]: the old slug "" is not used: it cannot be in a path`,
		`skipped 12 [_wp_old_slug]: the old slug "a#b" is not used: it cannot be in a path`,
	}
	sameSet(t, "the records", r.lines, want)
}

func TestRedirectsOldOrderAndLimit(t *testing.T) {
	w := baseSite()
	w.structure = "/%year%/%monthnum%/%day%/%postname%/"
	const n = 15
	date := func(i int) string {
		return time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, i).Format("2006-01-02")
	}
	var kv []string
	for i := range n {
		kv = append(kv, "_wp_old_slug", "s"+strconv.Itoa(i), "_wp_old_date", date(i))
	}
	r := runRedirectSite(t, w, redirectOpts{edit: func(e *wxr.Export) { oldMeta(e, 11, kv...) }})
	rp := r.imp.planOutputs(r.site, RedirectOptions{})
	pl, err := r.imp.oldPermalinks(permDefs())
	if err != nil {
		t.Fatal(err)
	}
	rc := &redirectSources{imp: r.imp, site: r.site, rp: rp, pl: pl, in: newPermInference(r.imp, permDefs())}
	rc.collect()
	cands := rc.oldSlugs()
	if len(cands) != maxOldURLs {
		t.Fatalf("%d old addresses of the post 11, want %d", len(cands), maxOldURLs)
	}
	// An old slug with the current date, then the current slug with an old date, then an old slug with an old date.
	for i, c := range cands[:n] {
		if want := "/2026/10/26/s" + strconv.Itoa(i) + "/"; c.from != want {
			t.Errorf("address %d is %q, want %q", i, c.from, want)
		}
	}
	for i, c := range cands[n : 2*n] {
		d := strings.ReplaceAll(date(i), "-", "/")
		if want := "/" + d + "/hello-world/"; c.from != want {
			t.Errorf("address %d is %q, want %q", n+i, c.from, want)
		}
	}
	if want := "/2000/01/01/s0/"; cands[2*n].from != want {
		t.Errorf("address %d is %q, want %q", 2*n, cands[2*n].from, want)
	}
	var lines []string
	for _, l := range r.lines {
		if strings.HasPrefix(l, "skipped 11 [_wp_old_slug]") {
			lines = append(lines, strings.TrimPrefix(l, "skipped 11 [_wp_old_slug]: "))
		}
	}
	total := n + n + n*n
	sameSet(t, "the records", lines, []string{
		fmt.Sprintf("%d old addresses of the old slugs and dates are not used: only the first %d are made for an item", total-maxOldURLs, maxOldURLs),
	})
}

func TestRedirectsOldManyValues(t *testing.T) {
	w := baseSite()
	w.structure = "/%year%/%monthnum%/%day%/%postname%/"
	const n = 400
	start := time.Now()
	r := runRedirectSite(t, w, redirectOpts{edit: func(e *wxr.Export) {
		var kv []string
		for i := range n {
			kv = append(kv, "_wp_old_slug", "s"+strconv.Itoa(i), "_wp_old_date", time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, i).Format("2006-01-02"))
		}
		oldMeta(e, 11, kv...)
	}})
	d := time.Since(start)
	t.Logf("%d old slugs and %d old dates: %d redirects, %v", n, n, len(r.redirects), d)
	if got := plain(r.toEntry(t, 11)); len(got) != maxOldURLs {
		t.Errorf("%d old addresses of the post 11, want %d", len(got), maxOldURLs)
	}
	if d > 5*time.Second {
		t.Errorf("the import took %v", d)
	}
}

func TestRedirectsOldCannotBeMade(t *testing.T) {
	w := baseSite()
	w.structure = "/%author%/%postname%/"
	r := runRedirectSite(t, w, redirectOpts{edit: func(e *wxr.Export) {
		oldMeta(e, 11, "_wp_old_slug", "a", "_wp_old_slug", "b", "_wp_old_slug", "c")
		for i := range e.Items {
			if e.Items[i].ID == 11 {
				e.Items[i].Creator = ""
			}
		}
	}})
	if got := plain(r.toEntry(t, 11)); len(got) != 0 {
		t.Errorf("the post 11 has the old addresses %q, want none", got)
	}
	var lines []string
	for _, l := range r.lines {
		if strings.HasPrefix(l, "skipped 11 [_wp_old_slug]") {
			lines = append(lines, l)
		}
	}
	want := []string{"skipped 11 [_wp_old_slug]: 3 old addresses of the old slugs and dates are not used: the old addresses cannot be made, " +
		"because the item has no value for the structure of its permalinks"}
	if !slices.Equal(lines, want) {
		t.Errorf("the records are %q, want one: %q", lines, want)
	}
}

func TestRedirectsSettleSharedAddress(t *testing.T) {
	w := baseSite()
	w.structure = "/%year%/%monthnum%/%postname%/"
	r := runRedirectSite(t, w, redirectOpts{})
	imp := r.imp
	rp := imp.planOutputs(r.site, RedirectOptions{})
	newTargets := func(prefix string, base, n int) []oldURL {
		var cands []oldURL
		for i := range n {
			id := imp.IDs.NewID(content.RefEntry, prefix+strconv.Itoa(i))
			imp.AddRef(content.RefEntry, id, content.Ref{Type: "post", Language: "ja"})
			src := Source{File: "site.xml", Record: recordItem, ID: int64(base + i), Type: "post"}
			cands = append(cands, oldURL{from: "/shared/", to: id, src: src, origin: fmt.Sprintf("origin %03d", i)})
		}
		return cands
	}
	for _, n := range []int{2, 3, 14, 2000} {
		base := n * 10000
		cands := newTargets("t"+strconv.Itoa(n)+"-", base, n)
		start := time.Now()
		got := imp.settleRedirects(r.site, rp, cands)
		d := time.Since(start)
		t.Logf("%d targets: %v", n, d)
		if len(got) != 0 || d > 5*time.Second {
			t.Errorf("%d targets: %d redirects in %v, want none and quickly", n, len(got), d)
		}
		var entries []Entry
		for _, e := range imp.Report.Entries() {
			if e.Source.ID >= int64(base) && e.Source.ID < int64(base+n) {
				entries = append(entries, e)
			}
		}
		if len(entries) != n {
			t.Errorf("%d targets: %d records, want one for each", n, len(entries))
			continue
		}
		size := 0
		for _, e := range entries {
			size += len(e.Message)
		}
		if size > n*400 {
			t.Errorf("%d targets: the records have %d bytes, want at most 400 for each", n, size)
		}
		msg := ""
		for _, e := range entries {
			if e.Source.ID == int64(base) {
				msg = e.Message
			}
		}
		switch n {
		case 2:
			if want := `the old address "/shared/" is not imported as a redirect: it is also origin 001, and a redirect has one target`; msg != want {
				t.Errorf("record = %q, want %q", msg, want)
			}
		case 14:
			if !strings.Contains(msg, "origin 010, and 3 more, and a redirect") || !strings.Contains(msg, "origin 001, origin 002") {
				t.Errorf("record = %q, want ten of the others and 3 more", msg)
			}
		}
	}
}

func TestRedirectsStructures(t *testing.T) {
	old := func(e *wxr.Export) {
		oldMeta(e, 11, "_wp_old_slug", "hi", "_wp_old_date", "2026-10-20")
		oldMeta(e, 12, "_wp_old_slug", "second-old")
		// A custom type of the schema file has the slug alone, and a page has no old slug in WordPress.
		oldMeta(e, 31, "_wp_old_slug", "foo-old")
		oldMeta(e, 21, "_wp_old_slug", "about-old")
	}
	pageRecord := `skipped 21 [_wp_old_slug]: the old slugs and dates of 1 item of the post type page are not used: ` +
		`only types without parents have old slugs and dates in WordPress`
	t.Run("author and hour", func(t *testing.T) {
		w := baseSite()
		w.structure = "/%author%/%hour%/%postname%/"
		r := runRedirectSite(t, w, redirectOpts{edit: old})
		// The post 11 was written by admin at 9. The rules of the new site cannot have the author and the hour, so the links
		// are redirected too; the date is not in the structure, so the old date is not used.
		if got, want := plain(r.toEntry(t, 11)), []string{"/admin/09/hello-world/", "/admin/09/hi/"}; !slices.Equal(got, want) {
			t.Errorf("the old addresses of the post 11 are %q, want %q", got, want)
		}
		if got, want := plain(r.toEntry(t, 12)), []string{"/admin/10/second-old/", "/admin/10/second-post/"}; !slices.Equal(got, want) {
			t.Errorf("the old addresses of the post 12 are %q, want %q", got, want)
		}
		if got, want := plain(r.toEntry(t, 31)), []string{"/works/foo-old/"}; !slices.Equal(got, want) {
			t.Errorf("the old addresses of the item 31 are %q, want %q", got, want)
		}
		sameSet(t, "the records", r.lines, []string{pageRecord})
	})
	t.Run("the date alone", func(t *testing.T) {
		w := baseSite()
		w.structure = "/%year%/%monthnum%/%day%/%post_id%/"
		r := runRedirectSite(t, w, redirectOpts{edit: old})
		// The slug is not in the structure; only the date makes another address.
		if got, want := plain(r.toEntry(t, 11)), []string{"/2026/10/20/11/"}; !slices.Equal(got, want) {
			t.Errorf("the old addresses of the post 11 are %q, want %q", got, want)
		}
		if got := plain(r.toEntry(t, 12)); len(got) != 0 {
			t.Errorf("the post 12, which has an old slug alone, has the old addresses %q", got)
		}
	})
	t.Run("neither the slug nor the date", func(t *testing.T) {
		w := baseSite()
		w.structure = "/archives/%post_id%/"
		r := runRedirectSite(t, w, redirectOpts{edit: old})
		// Only the item of the custom type, whose structure has the slug, has an old address.
		if got, want := plain(froms(r.redirects)), []string{"/archives/works/foo-old/"}; !slices.Equal(got, want) {
			t.Errorf("the froms are %q, want %q", got, want)
		}
		sameSet(t, "the records", r.lines, []string{
			`skipped 11 [_wp_old_slug]: the old slugs and dates of 2 items of the post type post are not used: ` +
				`its permalink structure "/archives/%post_id%/" has neither the slug nor the date`,
			pageRecord,
		})
	})
	t.Run("unknown", func(t *testing.T) {
		w := baseSite()
		w.structure = ""
		r := runRedirectSite(t, w, redirectOpts{edit: old})
		if got := plain(froms(r.redirects)); len(got) != 0 {
			t.Errorf("under Plain permalinks the froms are %q, want only those of the settings Basic", got)
		}
		sameSet(t, "the records", r.lines, []string{
			`skipped 11 [_wp_old_slug]: the old slugs and dates of 2 items of the post type post are not used: its permalink structure is not known`,
			pageRecord,
			`skipped 31 [_wp_old_slug]: the old slugs and dates of 1 item of the post type works are not used: its permalink structure is not known`,
		})
	})
}

func TestRedirectsCategory(t *testing.T) {
	w := baseSite()
	w.structure = "/%category%/%postname%/"
	r := runRedirectSite(t, w, redirectOpts{
		edit: func(e *wxr.Export) {
			// The post 14 has two categories, and its link has the one with the lower ID. The post 13 has a link that the
			// structure does not make, so its category is that of its revision, with the slugs of its ancestors as the WXR
			// has them. The post 16 has none, so it has the default category.
			oldMeta(e, 14, "_wp_old_slug", "fourth-old")
			oldMeta(e, 13, "_wp_old_slug", "third-old")
			oldMeta(e, 16, "_wp_old_slug", "sixth-old")
			setLink(e, 13, "https://example.com/?p=13")
			setLink(e, 16, "https://example.com/?p=16")
		},
	})
	for post, want := range map[int64][]string{
		14: {"/news/fourth-old/"},
		13: {"/news/press-release/third-old/"},
		16: {"/uncategorized/sixth-old/"},
	} {
		if got := plain(r.toEntry(t, post)); !slices.Equal(got, want) {
			t.Errorf("the old addresses of the post %d are %q, want %q", post, got, want)
		}
	}
}

var entryIDs = regexp.MustCompile(`\b[a-z]{3}_[0-9A-Z]{26}\b`)

func TestRedirectsLeftOut(t *testing.T) {
	w := baseSite()
	w.structure = "/%year%/%monthnum%/%postname%/"
	const form = "frm_00000000000000000000000001"
	r := runRedirectSite(t, w, redirectOpts{
		rest:  true,
		forms: []content.Form{{ID: form}},
		tune: func(s *Settings) {
			// The posts page is the page 23, with 3 pages of 2 posts at /contact/, /contact/page/2/ and /contact/page/3/.
			s.Site.PostsPage, s.Site.PostsPerPage = 23, 2
		},
		restEdit: func(s *wprest.Snapshot) {
			// The links of a tag and of a user that are paths of the new site: the sitemap and the .htaccess file.
			for i := range s.Terms {
				if s.Terms[i].ID == 5 {
					s.Terms[i].Link = "https://example.com/sitemap.xml"
				}
			}
			s.Users[1].Link = "https://example.com/.htaccess"
		},
		edit: func(e *wxr.Export) {
			// The file of a medium that is the site CSS of the new site.
			e.Items = append(e.Items, wxr.Item{ID: 90, Type: "attachment", Status: "inherit", Title: "c", Name: "c", Link: "https://example.com/c/",
				AttachmentURL: "https://example.com/css/site.css"})
			// Invalid: a bad escape, and a segment that is two dots. And the page of another entry, as an old slug.
			oldMeta(e, 11, "_wp_old_slug", "bad%zz", "_wp_old_slug", "%2e%2e", "_wp_old_slug", "second-post")
			// Paths of the new site: the feed, the list of a category, the action of a form, and the second page of a list.
			setLink(e, 12, "https://example.com/feed/")
			setLink(e, 13, "https://example.com/category/news/")
			setLink(e, 14, "https://example.com/_forms/"+form)
			setLink(e, 15, "https://example.com/contact/page/2/")
			// The same address for two targets.
			oldMeta(e, 14, "_wp_old_slug", "same")
			oldMeta(e, 15, "_wp_old_slug", "same")
			// The same address in two ways, for one target: the link, and an old slug twice.
			setLink(e, 16, "https://example.com/2026/12/dup16/")
			oldMeta(e, 16, "_wp_old_slug", "dup16", "_wp_old_slug", "dup16")
		},
	})
	fromTo := make(map[string]string)
	for _, rd := range r.redirects {
		fromTo[rd.From] = rd.To
	}
	for _, from := range []string{
		"/2026/10/bad%zz/", "/2026/10/../", "/feed/", "/category/news/", "/_forms/" + form, "/contact/page/2/",
		"/2026/10/second-post/", "/2026/11/same/",
	} {
		if to, ok := fromTo[from]; ok {
			t.Errorf("the address %q goes to %s, want none", from, to)
		}
	}
	if to, all := fromTo["/2026/12/dup16/"], r.toEntry(t, 16); to != r.entryOf(t, 16) || !slices.Equal(all, []string{"/2026/12/dup16/", "/?p=16"}) {
		t.Errorf("the address of the link and the old slug of the post 16 goes to %s, and the post has %q, want one redirect from it to %s and the one of ?p=",
			to, all, r.entryOf(t, 16))
	}
	var lines []string
	for _, line := range r.lines {
		lines = append(lines, entryIDs.ReplaceAllString(line, "<ID>"))
	}
	const left = " is not imported as a redirect: "
	want := []string{
		`skipped 11 [_wp_old_slug]: the old address "/2026/10/bad%zz/"` + left + `/from: invalid percent-encoding`,
		`skipped 11 [_wp_old_slug]: the old address "/2026/10/../"` + left + `/from: dot segments ("." and "..") are not allowed`,
		`skipped 11 [_wp_old_slug]: the old address "/2026/10/second-post/"` + left + `the new site has revisions/<ID>.json at the same path`,
		`skipped 12: the old address "/feed/"` + left + `the new site has the feed in ja at the same path`,
		`skipped 13: the old address "/category/news/"` + left + `the new site has terms/<ID>.json at the same path`,
		`skipped 14: the old address "/_forms/` + form + `"` + left + `the new site has forms/` + form + `.json at the same path`,
		`skipped 14 [_wp_old_slug]: the old address "/2026/11/same/"` + left + `it is also the old slug "same" of item 15, and a redirect has one target`,
		`skipped 15 [_wp_old_slug]: the old address "/2026/11/same/"` + left + `it is also the old slug "same" of item 14, and a redirect has one target`,
		`skipped 15: the old address "/contact/page/2/"` + left + `the new site has revisions/<ID>.json at the same path`,
		// The old address of a term and of a user of the REST API, and of a file of a medium.
		`skipped rest post_tag 5: the old address "/sitemap.xml"` + left + `the new site has the sitemap at the same path`,
		`skipped rest user 2: the old address "/.htaccess"` + left + `the new site has the .htaccess file for Apache at the same path`,
		`skipped 90: the old address "/css/site.css"` + left + `the new site has the site CSS at the same path`,
	}
	for i := range want {
		want[i] = entryIDs.ReplaceAllString(want[i], "<ID>")
	}
	sameSet(t, "the records", lines, want)
}

func TestRedirectsOwnPage(t *testing.T) {
	w := baseSite()
	w.structure = "/%year%/%monthnum%/%postname%/"
	r := runRedirectSite(t, w, redirectOpts{
		edit: func(e *wxr.Export) {
			// The link of the post 16 differs from its path only by the "/" at its end, which the server adds (6.6.8). The old
			// slug and the old date of the post 11 make its own path again: a date of the same month.
			setLink(e, 16, "https://example.com/2026/12/sixth-post")
			oldMeta(e, 11, "_wp_old_slug", "hello-world", "_wp_old_date", "2026-10-20")
		},
	})
	if got := plain(froms(r.redirects)); len(got) != 0 {
		t.Errorf("the froms are %q, want only those of the settings Basic", got)
	}
	if len(r.lines) != 0 {
		t.Errorf("Redirects recorded %q, want nothing: the page of its own target is not an overlap to tell", r.lines)
	}
}

func TestRedirectsNotImported(t *testing.T) {
	w := baseSite()
	w.structure = "/%year%/%monthnum%/%postname%/"
	w.users = append(w.users, wpUser{3, "guest", "guest"})
	w.terms = append(w.terms, wpTerm{id: 9, tax: "series", slug: "s"})
	w.items = append(w.items,
		wpItem{id: 18, typ: "post", status: "future", slug: "later", date: "2026-12-20 10:00:00", author: "admin"},
		wpItem{id: 19, typ: "post", status: "private", slug: "secret", date: "2026-12-21 10:00:00", author: "admin", link: "https://example.com/2026/12/secret/"},
		wpItem{id: 20, typ: "post", status: "trash", slug: "gone", date: "2026-12-22 10:00:00", author: "admin"},
		wpItem{id: 41, typ: "product", slug: "shoe", date: "2026-12-23 10:00:00"},
	)
	r := runRedirectSite(t, w, redirectOpts{
		rest: true,
		edit: func(e *wxr.Export) {
			for _, post := range []int64{17, 18, 19, 20, 41} {
				oldMeta(e, post, "_wp_old_slug", "old-"+strconv.FormatInt(post, 10))
			}
			e.Items = append(e.Items,
				wxr.Item{ID: 90, Type: "attachment", Status: "inherit", Title: "a", Name: "a", Link: "https://example.com/a/",
					AttachmentURL: "https://example.com/wp-content/uploads/2026/10/a@2x.png"},
				wxr.Item{ID: 91, Type: "attachment", Status: "trash", Title: "b", Name: "b", Link: "https://example.com/b/",
					AttachmentURL: "https://example.com/wp-content/uploads/2026/10/b.png"},
			)
		},
	})
	var got []string
	for _, rd := range r.redirects {
		got = append(got, rd.From)
	}
	for _, from := range got {
		for _, bad := range []string{"old-", "/?p=17", "/?p=18", "/?p=19", "/?p=20", "/?p=41", "/?author=3", "/?cat=9", "/?tag=s", "b.png", "later", "secret", "gone"} {
			if strings.Contains(from, bad) {
				t.Errorf("the redirect from %q is to something that was not imported", from)
			}
		}
	}
	// The file whose name has an @ is the one that is imported; its record, if it had one, would not have the @.
	if !slices.Contains(got, "/wp-content/uploads/2026/10/a@2x.png") {
		t.Errorf("the froms are %q, want the file a@2x.png of the medium", got)
	}
	if len(r.lines) != 0 {
		t.Errorf("Redirects recorded %q, want nothing", r.lines)
	}
}

func TestRedirectsSettle(t *testing.T) {
	w := baseSite()
	w.structure = "/%year%/%monthnum%/%postname%/"
	r := runRedirectSite(t, w, redirectOpts{})
	imp := r.imp
	to := r.entryOf(t, 11)
	rp := imp.planOutputs(r.site, RedirectOptions{})
	item := imp.WXR.Post(11)
	src := ItemSource("site.xml", item)
	cands := []oldURL{
		{from: "/a/#top", to: to, src: src, origin: "x"},
		{from: "/?x=1&x=2", to: to, src: src, origin: "x"},
		{from: "/a/%2E%2E/b/", to: to, src: src, origin: "x"},
		{from: "/a\\b/", to: to, src: src, origin: "x"},
		{from: "//host/", to: to, src: src, origin: "x"},
		{from: "no-slash", to: to, src: src, origin: "x"},
		{from: "/user@example.com/../", to: to, src: src, origin: "x"},
		// Valid: an @ in a file name is kept in the from, and the same address in two forms is one redirect.
		{from: "/uploads/a@2x.png", to: to, src: src, origin: "x"},
		{from: "/old/a%C3%A9/", to: to, src: src, origin: "x"},
		{from: "/old/aé", to: to, src: src, origin: "x"},
		{from: "/old/a%c3%a9/", to: to, src: src, origin: "x"},
	}
	before := len(imp.Report.Entries())
	got := imp.settleRedirects(r.site, rp, cands)
	if want := []string{"/old/aé", "/uploads/a@2x.png"}; !slices.Equal(froms(got), want) {
		t.Errorf("the froms are %q, want %q", froms(got), want)
	}
	var lines []string
	for _, e := range imp.Report.Entries()[before:] {
		lines = append(lines, e.Message)
	}
	sameSet(t, "the records", lines, []string{
		`the old address "/a/#top" is not imported as a redirect: /from: fragments are not allowed; browsers never send them`,
		`the old address "/?x=1&x=2" is not imported as a redirect: /from: duplicate query parameter "x"`,
		`the old address "/a/../b/" is not imported as a redirect: /from: dot segments ("." and "..") are not allowed`,
		`the old address "/a\\b/" is not imported as a redirect: /from: backslashes are not allowed`,
		`the old address "//host/" is not imported as a redirect: /from: protocol-relative URLs are not allowed`,
		`the old address "no-slash" is not imported as a redirect: /from: must be a path starting with "/"`,
		`the old address "/user%40example.com/../" is not imported as a redirect: /from: dot segments ("." and "..") are not allowed`,
	})
	for _, line := range lines {
		if strings.Contains(line, "@") {
			t.Errorf("the record has an @: %s", line)
		}
	}
}

func TestRedirectsAreMadeAgain(t *testing.T) {
	w := baseSite()
	w.structure = "/%year%/%monthnum%/%day%/%postname%/"
	opts := redirectOpts{
		rest: true,
		edit: func(e *wxr.Export) {
			oldMeta(e, 11, "_wp_old_slug", "hi", "_wp_old_slug", "hey", "_wp_old_date", "2026-10-20")
			oldMeta(e, 14, "_wp_old_slug", "x", "_wp_old_date", "bad")
			oldMeta(e, 15, "_wp_old_slug", "x")
			setLink(e, 12, "https://example.com/feed/")
		},
	}
	a, b := runRedirectSite(t, w, opts), runRedirectSite(t, w, opts)
	if !slices.Equal(a.redirects, b.redirects) || !slices.Equal(a.lines, b.lines) || len(a.lines) == 0 {
		t.Errorf("two imports differ: %d and %d redirects, and the records\n%q\n%q", len(a.redirects), len(b.redirects), a.lines, b.lines)
	}
	// Calling it on an import that has the entries gives the same again, and records the same again.
	again, err := a.imp.Redirects(a.site, RedirectOptions{Defs: permDefs()})
	if err != nil || !slices.Equal(again, a.redirects) {
		t.Errorf("a second call gave %d redirects, %v, want the %d of the first", len(again), err, len(a.redirects))
	}
}

func TestRedirectsErrors(t *testing.T) {
	w := baseSite()
	e := w.export()
	withDates(e)
	imp := New("site.xml", e, NewReport(Info{File: "site.xml"}))
	site := &content.Site{}
	if _, err := imp.Redirects(site, RedirectOptions{}); err == nil || !strings.Contains(err.Error(), "entries") {
		t.Errorf("Redirects before Entries = %v, want an error about the entries", err)
	}
	if _, err := imp.Redirects(nil, RedirectOptions{}); err == nil {
		t.Error("Redirects without a site succeeded")
	}
	imp.WXR = nil
	if _, err := imp.Redirects(site, RedirectOptions{}); err == nil {
		t.Error("Redirects without a WXR succeeded")
	}
	if n := len(imp.Report.Entries()); n != 0 {
		t.Errorf("the failures recorded %d entries", n)
	}
}

func TestRedirectsQueryEscape(t *testing.T) {
	for _, tt := range []struct{ slug, want string }{
		{"news", "news"}, {"%e6%97%a5%e8%a8%98", "%e6%97%a5%e8%a8%98"}, {"a&b=c+d#e", "a%26b%3Dc%2Bd%23e"},
	} {
		if got := queryEscape(tt.slug); got != tt.want {
			t.Errorf("queryEscape(%q) = %q, want %q", tt.slug, got, tt.want)
		}
	}
}
