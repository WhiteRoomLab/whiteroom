package wpimport

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
)

// TestSiteBeforeThePlan checks what Site does when it is called before the plan has recorded the pages and the media: it
// leaves out the front page, the page of the posts, the logo and the icon, and says that it did.
func TestSiteBeforeThePlan(t *testing.T) {
	settings, err := ReadSettings("settings.json", readTestdata(t, "out/settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	imp := sampleImport(t, false)
	site, err := imp.Site(settings, sampleDefs(t))
	if err != nil {
		t.Fatalf("Site = %v", err)
	}
	if site.FrontPage != nil || site.PostsPage != nil || site.Logo != "" || site.Icon != "" {
		t.Errorf("the front page, the page of the posts, the logo and the icon are %v, %v, %q, %q, want none",
			site.FrontPage, site.PostsPage, site.Logo, site.Icon)
	}
	var got []string
	for _, e := range imp.Report.Notes() {
		if e.Target.File == "site/settings.json" {
			got = append(got, fmt.Sprintf("%s: %s -> %s", e.Kind, e.Message, e.Target.Pointer))
		}
	}
	sameSet(t, "the notes", got, []string{
		"skipped: the front page, page 30, is not imported -> /frontPage",
		"skipped: the posts page, page 31, is not imported -> /postsPage",
		"skipped: the logo, attachment 50, is not imported -> /logo",
		"skipped: the icon, attachment 51, is not imported -> /icon",
	})
}

func TestSiteMailTags(t *testing.T) {
	imp, defs := siteImport(t)
	s := sampleSettings()
	s.MailTags = map[string]string{"_site_admin_email": "Admin@Example.JP", "_post_author_email": ""}
	if _, err := imp.Site(s, defs); err != nil {
		t.Fatalf("Site with addresses that are right = %v", err)
	}

	// The keys are in order, the pointer has the key escaped, and the message does not have the address.
	s = sampleSettings()
	s.MailTags = map[string]string{"_b": "not an address", "_a~c": "a@b", "_ok": "ok@example.jp", "plain": "x@example.jp", "[_x]": "", "_c/d": "é@example.jp"}
	site, err := imp.Site(s, defs)
	if site != nil {
		t.Errorf("Site = %+v, want none", site)
	}
	got := errorLines(t, err)
	if len(got) != 5 {
		t.Fatalf("the errors are %q, want 5", got)
	}
	for _, want := range []string{"/mailTags/[_x]: ", "/mailTags/_a~0c: ", "/mailTags/_b: ", "/mailTags/_c~1d: ", "/mailTags/plain: "} {
		if !slices.ContainsFunc(got, func(line string) bool { return strings.HasPrefix(line, want) }) {
			t.Errorf("the errors %q have none at %s", got, want)
		}
	}
	for _, line := range got {
		for _, secret := range []string{"not an address", "a@b", "é@", "x@example.jp"} {
			if strings.Contains(line, secret) {
				t.Errorf("the error %q has %q, an address of the settings", line, secret)
			}
		}
	}
	if !slices.Contains(got, "/mailTags/plain: "+`"plain" is not the name of a special mail tag: write it without the brackets, such as _site_admin_email`) {
		t.Errorf("the errors are %q", got)
	}
}

func TestSitePageTemplates(t *testing.T) {
	imp, defs := siteImport(t)
	// Names that the theme can have, and the empty name, which leaves the template out, are all right, with any key.
	s := sampleSettings()
	s.PageTemplates = map[string]string{"templates/full-width.php": "full-width", "a b.php": "", "": "x_1", "Y-2": "Y-2"}
	if _, err := imp.Site(s, defs); err != nil {
		t.Fatalf("Site with names that are right = %v", err)
	}

	// The keys are in order, and the pointer has the key escaped.
	s = sampleSettings()
	s.PageTemplates = map[string]string{"templates/b.php": "a b", "a~c.php": "ü", "ok.php": "fine", "z.php": "1+1"}
	site, err := imp.Site(s, defs)
	if site != nil {
		t.Errorf("Site = %+v, want none", site)
	}
	const invalid = `invalid name %q: use ASCII letters, digits, "-" and "_"`
	sameStrings(t, "the errors", errorLines(t, err), []string{
		"/pageTemplates/a~0c.php: " + fmt.Sprintf(invalid, "ü"),
		"/pageTemplates/templates~1b.php: " + fmt.Sprintf(invalid, "a b"),
		"/pageTemplates/z.php: " + fmt.Sprintf(invalid, "1+1"),
	})
	var errs content.Errors
	_ = errors.As(err, &errs)
	for _, e := range errs {
		if e.File != "" || e.Line != 0 || e.Column != 0 {
			t.Errorf("the error %+v has a place", *e)
		}
	}

	// A name that is too long is an error too, and the others are not hidden by it.
	s = sampleSettings()
	s.Site.URL = ""
	s.PageTemplates = map[string]string{"long.php": strings.Repeat("a", content.MaxTextBytes+1)}
	_, err = imp.Site(s, defs)
	got := errorLines(t, err)
	if len(got) != 2 || got[0] != fmt.Sprintf("/pageTemplates/long.php: too long: %d bytes (max %d)", content.MaxTextBytes+1, content.MaxTextBytes) ||
		!strings.HasPrefix(got[1], "/site/url: ") {
		t.Errorf("the errors are %.300q, want one at /pageTemplates/long.php and one at /site/url", got)
	}

	// Settings without the table are all right.
	s = sampleSettings()
	if s.PageTemplates != nil {
		t.Fatal("the settings of the test have page templates")
	}
	if _, err := imp.Site(s, defs); err != nil {
		t.Errorf("Site without page templates = %v", err)
	}
}

func TestSiteFields(t *testing.T) {
	imp, _ := siteImport(t)
	defs := fieldsDefs(t)
	settings := func(table map[string]map[string]string) *Settings {
		s := sampleSettings()
		s.Fields = table
		return s
	}
	// Fields of the schema file, for any key, in the types of the schema file, and post and page, with or without a definition of them.
	site, err := imp.Site(settings(map[string]map[string]string{
		"works": {"client_name": "client", "a/b": "memo", "old": "", "again": ""}, "post": {"sub": "subtitle", "x": ""}, "gear": {}, "page": {"y": ""}, "plain": {"z": ""},
	}), defs)
	if err != nil || site == nil {
		t.Fatalf("Site with fields that are right = %v", err)
	}
	// The errors are in the order of the types and of the keys, and each has the pointer with the segments escaped.
	_, err = imp.Site(settings(map[string]map[string]string{
		"works":  {"a": "client", "b": "client", "c": "nosuch", "d": "memo", "e": "memo", "f": "client", "g~/": "nosuch"},
		"nosuch": {"x": "client"}, "a/b": {}, "post": {"s": "nothing", "t": "subtitle", "u": "subtitle"},
	}), defs)
	sameStrings(t, "the errors", errorLines(t, err), []string{
		`/fields/a~1b: type "a/b" is not in the schema file`,
		`/fields/nosuch: type "nosuch" is not in the schema file`,
		`/fields/post/s: the type post has no field "nothing"`,
		`/fields/post/u: the field "subtitle" is also that of "t"`,
		`/fields/works/b: the field "client" is also that of "a"`,
		`/fields/works/c: the type works has no field "nosuch"`,
		`/fields/works/e: the field "memo" is also that of "d"`,
		`/fields/works/f: the field "client" is also that of "a"`,
		`/fields/works/g~0~1: the type works has no field "nosuch"`,
	})
	var errs content.Errors
	_ = errors.As(err, &errs)
	for _, e := range errs {
		if e.File != "" || e.Line != 0 || e.Column != 0 {
			t.Errorf("the error %+v has a place", *e)
		}
	}

	// A type that the schema file does not define is one that post and page are not.
	_, err = imp.Site(settings(map[string]map[string]string{"works": {"a": "client"}, "post": {"a": "subtitle"}, "page": {"a": "subtitle"}}), nil)
	var ofFields []string
	for _, l := range errorLines(t, err) {
		if strings.HasPrefix(l, "/fields/") {
			ofFields = append(ofFields, l)
		}
	}
	sameStrings(t, "the errors without a schema file", ofFields, []string{
		`/fields/page/a: the type page has no field "subtitle"`,
		`/fields/post/a: the type post has no field "subtitle"`,
		`/fields/works: type "works" is not in the schema file`,
	})

	// The others are not hidden by these.
	s := settings(map[string]map[string]string{"works": {"a": "nosuch"}})
	s.Site.URL = ""
	_, err = imp.Site(s, defs)
	got := errorLines(t, err)
	if len(got) != 2 || got[0] != `/fields/works/a: the type works has no field "nosuch"` || !strings.HasPrefix(got[1], "/site/url: ") {
		t.Errorf("the errors are %q, want one at /fields/works/a and one at /site/url", got)
	}

	// Settings without the table are all right.
	if _, err := imp.Site(settings(nil), defs); err != nil {
		t.Errorf("Site without fields = %v", err)
	}
}

func TestSiteSEOPlugin(t *testing.T) {
	imp, defs := siteImport(t)
	for _, name := range []string{"", "yoast", "rankmath", "seopress", "tsf", "ssp", "aioseo"} {
		s := sampleSettings()
		s.SEO.Plugin = name
		if _, err := imp.Site(s, defs); err != nil {
			t.Errorf("Site with the plugin %q = %v", name, err)
		}
	}
	for _, name := range []string{"Yoast", "yoast ", "wordpress-seo", "all-in-one-seo", "x"} {
		s := sampleSettings()
		s.SEO.Plugin = name
		site, err := imp.Site(s, defs)
		if site != nil {
			t.Errorf("Site with the plugin %q = %+v, want none", name, site)
		}
		want := fmt.Sprintf(`/seo/plugin: unknown SEO plugin %q: use yoast, rankmath, seopress, tsf, ssp or aioseo, or leave it empty`, name)
		sameStrings(t, "the errors", errorLines(t, err), []string{want})
		var errs content.Errors
		_ = errors.As(err, &errs)
		for _, e := range errs {
			if e.File != "" || e.Line != 0 || e.Column != 0 {
				t.Errorf("the error %+v has a place", *e)
			}
		}
	}
	// The others are not hidden by it.
	s := sampleSettings()
	s.SEO.Plugin = "x"
	s.Site.URL = ""
	_, err := imp.Site(s, defs)
	got := errorLines(t, err)
	if len(got) != 2 || !strings.HasPrefix(got[0], "/seo/plugin: ") || !strings.HasPrefix(got[1], "/site/url: ") {
		t.Errorf("the errors are %q, want one at /seo/plugin and one at /site/url", got)
	}
}

// siteImport returns the import of the sample WXR after the plan of the entries and the media, which gives the front page,
// the page of the posts, the logo and the icon of the sample their IDs, and the schema file of the sample.
func siteImport(t *testing.T) (*Import, *content.Site) {
	t.Helper()
	imp, defs := sampleImport(t, false), sampleDefs(t)
	if err := imp.PlanEntries(sampleSettings(), defs); err != nil {
		t.Fatal(err)
	}
	if err := imp.PlanMedia(); err != nil {
		t.Fatal(err)
	}
	return imp, defs
}

// sampleSettings is a corrected set of the settings of the sample site.
func sampleSettings() *Settings {
	return &Settings{
		Site: SiteSettings{
			Name: "見本サイト", Tagline: "手で書いた", URL: "https://example.com", Language: "ja", TimeZone: "Asia/Tokyo",
			PostsPerPage: 20, NoIndex: true, FrontPage: 30, PostsPage: 31, Logo: 50, Icon: 51,
		},
		URLs: URLSettings{
			Post: "/{yyyy}/{mm}/{dd}/{slug}/", Page: "/{path}/", Author: "/author/{slug}/",
			Taxonomies: map[string]string{"category": "/category/{path}/", "tag": "/tag/{slug}/", "genre": "/genre/{slug}/"},
			Types:      map[string]TypeURLs{"works": {URL: "/works/{slug}/", Archive: "/works/"}},
		},
	}
}

func TestSite(t *testing.T) {
	imp, defs := siteImport(t)
	site, err := imp.Site(sampleSettings(), defs)
	if err != nil {
		t.Fatal(err)
	}
	want := &content.Site{
		Name: content.Localized{"ja": "見本サイト"}, Tagline: content.Localized{"ja": "手で書いた"},
		URL: "https://example.com", TimeZone: "Asia/Tokyo", Logo: lookupID(t, imp, 50), Icon: lookupID(t, imp, 51),
		Languages: []string{"ja"}, DefaultLanguage: "ja",
		FrontPage: content.Localized{"ja": lookupID(t, imp, 30)}, PostsPage: content.Localized{"ja": lookupID(t, imp, 31)},
		PostsPerPage: 20, AuthorURL: "/author/{slug}/", SEO: content.SiteSEO{NoIndex: true},
		Types: []content.TypeDef{
			{Name: "post", URL: "/{yyyy}/{mm}/{dd}/{slug}/"},
			{Name: "page", URL: "/{path}/"},
			{Name: "works", Label: "制作実績", URL: "/works/{slug}/", Archive: "/works/", Taxonomies: []string{"genre"}, Body: true},
		},
		Taxonomies: []content.TaxonomyDef{
			{Name: "category", URL: "/category/{path}/"},
			{Name: "tag", URL: "/tag/{slug}/"},
			{Name: "genre", Label: "ジャンル", URL: "/genre/{slug}/", Hierarchical: true},
		},
	}
	if !reflect.DeepEqual(site, want) {
		t.Errorf("Site = %+v\nwant %+v", site, want)
	}
	if err := site.Validate(imp.Ref); err != nil {
		t.Errorf("Validate = %v", err)
	}
	// Nothing is left out: the report has only what reading the WXR recorded, the comments.
	if got := reportLines(t, imp.Report); len(got) != 1 || !strings.Contains(got[0], "2 comments on 1 item") {
		t.Errorf("the report is %q, want only the line about the comments", got)
	}
	// What it makes can be written as the two files of the site, and they load as the same site.
	settings, err := site.MarshalSettings()
	if err != nil {
		t.Fatal(err)
	}
	schema, err := site.MarshalSchema()
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := content.LoadSite(content.SiteFile{Name: "site/settings.json", Data: settings},
		content.SiteFile{Name: "site/schema.yaml", Data: schema}, imp.Ref)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(loaded, site) {
		t.Errorf("the site loads as %+v, want %+v", loaded, site)
	}
}

func TestSiteDoesNotChangeTheSchemaFile(t *testing.T) {
	imp, defs := siteImport(t)
	before := sampleDefs(t)
	if _, err := imp.Site(sampleSettings(), defs); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(defs, before) {
		t.Errorf("Site changed the schema file: %+v, was %+v", defs, before)
	}
	s := sampleSettings()
	copied := sampleSettings()
	if _, err := imp.Site(s, defs); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(s, copied) {
		t.Errorf("Site changed the settings: %+v, was %+v", s, copied)
	}
}

func TestSiteWithoutTheSchemaFile(t *testing.T) {
	imp, _ := siteImport(t)
	s := sampleSettings()
	s.URLs.Taxonomies = map[string]string{"category": "/c/{path}/"}
	s.URLs.Types = nil
	site, err := imp.Site(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := []content.TypeDef{{Name: "post", URL: "/{yyyy}/{mm}/{dd}/{slug}/"}, {Name: "page", URL: "/{path}/"}}; !reflect.DeepEqual(site.Types, want) {
		t.Errorf("Types = %+v, want %+v", site.Types, want)
	}
	if want := []content.TaxonomyDef{{Name: "category", URL: "/c/{path}/"}}; !reflect.DeepEqual(site.Taxonomies, want) {
		t.Errorf("Taxonomies = %+v, want %+v", site.Taxonomies, want)
	}
	if _, err := site.MarshalSchema(); err != nil {
		t.Errorf("MarshalSchema = %v", err)
	}
}

func TestSiteDefaultRules(t *testing.T) {
	// A rule that is empty is the default one, so a definition that would have nothing but its name is left out.
	imp, _ := siteImport(t)
	s := sampleSettings()
	s.URLs = URLSettings{Taxonomies: map[string]string{"category": "", "tag": ""}}
	site, err := imp.Site(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	if site.Types != nil || site.Taxonomies != nil || site.AuthorURL != "" {
		t.Errorf("the definitions are %+v, %+v and %q, want none", site.Types, site.Taxonomies, site.AuthorURL)
	}

	// A definition that has more than the rule is kept without it, and one that has only the rule is left out.
	defs := new(content.Site)
	yaml := "schemaVersion: 1\ntaxonomies:\n  tag:\n    label: タグ\n    url: /t/{slug}/\n  category:\n    url: /c/{path}/\ntypes:\n  page:\n    url: /p/{path}/\n  post:\n    label: 記事\n    url: /{slug}/\n"
	if err := defs.UnmarshalSchema([]byte(yaml)); err != nil {
		t.Fatal(err)
	}
	site, err = imp.Site(s, defs)
	if err != nil {
		t.Fatal(err)
	}
	if want := []content.TypeDef{{Name: "post", Label: "記事"}}; !reflect.DeepEqual(site.Types, want) {
		t.Errorf("Types = %+v, want %+v", site.Types, want)
	}
	if want := []content.TaxonomyDef{{Name: "tag", Label: "タグ"}}; !reflect.DeepEqual(site.Taxonomies, want) {
		t.Errorf("Taxonomies = %+v, want %+v", site.Taxonomies, want)
	}
	if _, err := site.MarshalSchema(); err != nil {
		t.Errorf("MarshalSchema = %v", err)
	}
}

func TestSiteKeepsTheOrderOfTheDefinitions(t *testing.T) {
	imp, _ := siteImport(t)
	defs := new(content.Site)
	yaml := "schemaVersion: 1\ntaxonomies:\n  genre:\n    label: ジャンル\n  tag:\n    label: タグ\ntypes:\n  works:\n    label: 制作実績\n  page:\n    label: 固定\n"
	if err := defs.UnmarshalSchema([]byte(yaml)); err != nil {
		t.Fatal(err)
	}
	s := sampleSettings()
	s.URLs.Types = map[string]TypeURLs{"works": {URL: "/w/{slug}/"}}
	s.URLs.Taxonomies = map[string]string{"category": "/c/{path}/", "tag": "/t/{slug}/", "genre": "/g/{slug}/"}
	site, err := imp.Site(s, defs)
	if err != nil {
		t.Fatal(err)
	}
	var types, taxonomies []string
	for _, ty := range site.Types {
		types = append(types, ty.Name)
	}
	for _, tx := range site.Taxonomies {
		taxonomies = append(taxonomies, tx.Name)
	}
	sameStrings(t, "the types", types, []string{"post", "works", "page"})
	sameStrings(t, "the taxonomies", taxonomies, []string{"category", "genre", "tag"})
	if got := site.Types[2]; got.Label != "固定" || got.URL != "/{path}/" {
		t.Errorf("the type page is %+v, want the label of the schema file and the rule of the settings", got)
	}
	if got := site.Taxonomies[2]; got.Label != "タグ" || got.URL != "/t/{slug}/" {
		t.Errorf("the taxonomy tag is %+v, want the label of the schema file and the rule of the settings", got)
	}
}

func TestSiteLeavesOutWhatWasNotImported(t *testing.T) {
	imp, defs := siteImport(t)
	other, err := imp.IDs.Assign(Object{Kind: ObjectPost, ID: 32}, content.RefEntry)
	if err != nil {
		t.Fatal(err)
	}
	imp.AddRef(content.RefEntry, other, content.Ref{Type: content.TypePage, Language: "ja"})
	imp.IDs.Drop(Object{Kind: ObjectPost, ID: 51}) // the icon, which the conversion of the media could not import

	s := sampleSettings()
	s.Site.FrontPage = 99 // not in the WXR
	s.Site.PostsPage = 32 // converted
	s.Site.Logo = 31      // an entry, not a medium
	site, err := imp.Site(s, defs)
	// The page of the posts needs a front page.
	if got := errorLines(t, err); len(got) != 1 || !strings.HasPrefix(got[0], "/site/postsPage: ") || site != nil {
		t.Fatalf("Site = %v, %v, want an error at /site/postsPage", site, err)
	}
	var found []string
	for _, e := range imp.Report.Notes() {
		if e.Target.File == "site/settings.json" {
			found = append(found, fmt.Sprintf("%s: %s: %s -> %s", e.Kind, e.Source.what(), e.Message, e.Target.Pointer))
		}
	}
	sameSet(t, "the notes", found, []string{
		"skipped: channel: the front page, page 99, is not imported -> /frontPage",
		fmt.Sprintf("skipped: item 31 (page %q): the logo, attachment 31, is not imported -> /logo", "ニュース"),
		fmt.Sprintf("skipped: item 51 (attachment %q): the icon, attachment 51, is not imported -> /icon", "icon"),
	})

	// Without the page of the posts, the site is made without what was left out.
	s.Site.PostsPage = 0
	site, err = imp.Site(s, defs)
	if err != nil {
		t.Fatal(err)
	}
	if site.FrontPage != nil || site.PostsPage != nil || site.Logo != "" || site.Icon != "" {
		t.Errorf("the front page, the page of the posts, the logo and the icon are %v, %v, %q, %q, want none",
			site.FrontPage, site.PostsPage, site.Logo, site.Icon)
	}
	if err := site.Validate(imp.Ref); err != nil {
		t.Errorf("Validate = %v", err)
	}

	// An ID of the wrong kind of entity is not imported as the thing: a medium is not a page.
	s = sampleSettings()
	s.Site.FrontPage, s.Site.PostsPage = 50, 0
	site, err = imp.Site(s, defs)
	if err != nil || site.FrontPage != nil {
		t.Errorf("Site with a medium for the front page = %+v, %v, want a site without a front page", site, err)
	}
}

func TestSiteInvalidIDs(t *testing.T) {
	imp, defs := siteImport(t)
	s := sampleSettings()
	s.Site.FrontPage, s.Site.PostsPage, s.Site.Logo, s.Site.Icon = -1, -2, -3, -4
	_, err := imp.Site(s, defs)
	sameStrings(t, "the errors", errorLines(t, err), []string{
		"/site/frontPage: invalid ID -1: use 0 for none, or the ID of the page in WordPress",
		"/site/postsPage: invalid ID -2: use 0 for none, or the ID of the page in WordPress",
		"/site/logo: invalid ID -3: use 0 for none, or the ID of the attachment in WordPress",
		"/site/icon: invalid ID -4: use 0 for none, or the ID of the attachment in WordPress",
	})
}

func TestSiteErrors(t *testing.T) {
	type change func(s *Settings)
	for _, tt := range []struct {
		name   string
		change change
		path   string
		msg    string // a part of the message of the site settings
	}{
		{"no name", func(s *Settings) { s.Site.Name = "" }, "/site/name", "missing name"},
		{"a name with a line break", func(s *Settings) { s.Site.Name = "a\nb" }, "/site/name", ""},
		{"a tagline with a line break", func(s *Settings) { s.Site.Tagline = "a\nb" }, "/site/tagline", ""},
		{"no URL", func(s *Settings) { s.Site.URL = "" }, "/site/url", "missing url"},
		{"a URL with a slash at the end", func(s *Settings) { s.Site.URL = "https://example.com/" }, "/site/url", `must not end with "/"`},
		{"a URL with a host in upper case", func(s *Settings) { s.Site.URL = "https://Example.com" }, "", ""},
		{"a URL that is not http", func(s *Settings) { s.Site.URL = "ftp://example.com" }, "/site/url", ""},
		{"no time zone", func(s *Settings) { s.Site.TimeZone = "" }, "/site/timeZone", "missing timeZone"},
		{"an unknown time zone", func(s *Settings) { s.Site.TimeZone = "Mars/Base" }, "/site/timeZone", "unknown time zone"},
		{"a language that is not a code", func(s *Settings) { s.Site.Language = "x"; s.Site.FrontPage, s.Site.PostsPage = 0, 0 }, "/site/language", "invalid language code"},
		{"too many posts on a page", func(s *Settings) { s.Site.PostsPerPage = 101 }, "/site/postsPerPage", "out of range"},
		{"a negative number of posts on a page", func(s *Settings) { s.Site.PostsPerPage = -1 }, "/site/postsPerPage", "out of range"},
		{"a wrong rule of the posts", func(s *Settings) { s.URLs.Post = "/{slug}" }, "/urls/post", ""},
		{"a rule of the posts that needs a placeholder", func(s *Settings) { s.URLs.Post = "/posts/" }, "/urls/post", "{slug}"},
		{"a wrong rule of the pages", func(s *Settings) { s.URLs.Page = "/{yyyy}/{slug}/" }, "/urls/page", "{yyyy}"},
		{"a wrong rule of the authors", func(s *Settings) { s.URLs.Author = "/author/" }, "/urls/author", "{slug}"},
		{"a wrong rule of the category", func(s *Settings) { s.URLs.Taxonomies["category"] = "/c/" }, "/urls/taxonomies/category", ""},
		{"a wrong rule of the tag", func(s *Settings) { s.URLs.Taxonomies["tag"] = "/t/{path}/" }, "/urls/taxonomies/tag", "{path}"},
		{"a wrong rule of a taxonomy", func(s *Settings) { s.URLs.Taxonomies["genre"] = "/g/" }, "/urls/taxonomies/genre", ""},
		{"a wrong rule of a type", func(s *Settings) { s.URLs.Types["works"] = TypeURLs{URL: "/w/", Archive: "/w/"} }, "/urls/types/works/url", ""},
		{"a wrong archive", func(s *Settings) { s.URLs.Types["works"] = TypeURLs{URL: "/w/{slug}/", Archive: "/w"} }, "/urls/types/works/archive", ""},
		{"an archive with a placeholder", func(s *Settings) { s.URLs.Types["works"] = TypeURLs{URL: "/w/{slug}/", Archive: "/{slug}/"} }, "/urls/types/works/archive", ""},
	} {
		imp, defs := siteImport(t)
		s := sampleSettings()
		tt.change(s)
		site, err := imp.Site(s, defs)
		if tt.path == "" {
			// The ones that normalization repairs are not errors.
			if err != nil {
				t.Errorf("%s: Site = %v", tt.name, err)
			} else if tt.name == "a URL with a host in upper case" && site.URL != "https://example.com" {
				t.Errorf("%s: the URL is %q", tt.name, site.URL)
			}
			continue
		}
		if err == nil || site != nil {
			t.Errorf("%s: Site = %v, %v, want an error at %s", tt.name, site, err, tt.path)
			continue
		}
		lines := errorLines(t, err)
		if len(lines) != 1 || !strings.HasPrefix(lines[0], tt.path+": ") || !strings.Contains(lines[0], tt.msg) {
			t.Errorf("%s: the errors are %q, want one at %s with %q", tt.name, lines, tt.path, tt.msg)
		}
		var errs content.Errors
		_ = errors.As(err, &errs)
		if e := errs[0]; e.File != "" || e.Line != 0 || e.Column != 0 {
			t.Errorf("%s: the error has a place: %+v", tt.name, *e)
		}
	}
}

func TestSiteLanguageErrors(t *testing.T) {
	imp, defs := siteImport(t)
	s := sampleSettings()
	s.Site.Language, s.Site.FrontPage, s.Site.PostsPage = "", 0, 0
	_, err := imp.Site(s, defs)
	got := errorLines(t, err)
	if len(got) != 2 {
		t.Fatalf("Site without a language = %v", err)
	}
	for _, line := range got {
		if !strings.HasPrefix(line, "/site/language: ") {
			t.Errorf("the error %q is not at /site/language", line)
		}
	}
}

func TestSiteAllowHTML(t *testing.T) {
	imp, defs := siteImport(t)
	for _, allow := range []bool{false, true} {
		s := sampleSettings()
		s.Site.AllowHTML = allow
		site, err := imp.Site(s, defs)
		if err != nil {
			t.Fatal(err)
		}
		if site.AllowHTML != allow {
			t.Errorf("allowHtml %v in the settings, %v in the site", allow, site.AllowHTML)
		}
		settings, err := site.MarshalSettings()
		if err != nil {
			t.Fatal(err)
		}
		if has := strings.Contains(string(settings), `"allowHtml":true`); has != allow {
			t.Errorf("the settings document %s has allowHtml true: %v, want %v", settings, has, allow)
		}
	}
}

func TestSiteBlockNames(t *testing.T) {
	imp, defs := siteImport(t)
	s := sampleSettings()
	// Names that the theme can have, and the empty name, which leaves the thing out, are all right.
	s.Blocks = BlockSettings{
		Presets: PresetSettings{
			Color: map[string]string{"vivid-red": "accent_1", "pale-pink": ""}, Gradient: map[string]string{"x": "Y-2"},
			FontSize: map[string]string{"x-large": "huge"}, FontFamily: map[string]string{"serif": "serif"},
			Spacing: map[string]string{"50": "s"},
		},
		Variants: map[string]string{"rounded": "round"}, Marks: map[string]string{"marker": ""}, ImageSizes: map[string]string{"large": "wide"},
	}
	if _, err := imp.Site(s, defs); err != nil {
		t.Fatalf("Site with names that are right = %v", err)
	}

	// Each kind is checked, in the order of the file, and the keys of a kind in order; the pointer has the key escaped.
	bad := func(key string) map[string]string { return map[string]string{key: "a b", "ok": "fine"} }
	s = sampleSettings()
	s.Blocks = BlockSettings{
		Presets: PresetSettings{
			Color: bad("c2"), Gradient: bad("g"), FontSize: bad("f/s"), FontFamily: bad("ff"), Spacing: bad("sp~"),
		},
		Variants: map[string]string{"v2": "-x y", "v1": "ü", "v0": "ok"}, Marks: bad("m"), ImageSizes: bad("i"),
	}
	s.Blocks.Presets.Color["c1"] = "1+1"
	_, err := imp.Site(s, defs)
	const invalid = `invalid name %q: use ASCII letters, digits, "-" and "_"`
	sameStrings(t, "the errors", errorLines(t, err), []string{
		"/blocks/presets/color/c1: " + fmt.Sprintf(invalid, "1+1"),
		"/blocks/presets/color/c2: " + fmt.Sprintf(invalid, "a b"),
		"/blocks/presets/gradient/g: " + fmt.Sprintf(invalid, "a b"),
		"/blocks/presets/fontSize/f~1s: " + fmt.Sprintf(invalid, "a b"),
		"/blocks/presets/fontFamily/ff: " + fmt.Sprintf(invalid, "a b"),
		"/blocks/presets/spacing/sp~0: " + fmt.Sprintf(invalid, "a b"),
		"/blocks/variants/v1: " + fmt.Sprintf(invalid, "ü"),
		"/blocks/variants/v2: " + fmt.Sprintf(invalid, "-x y"),
		"/blocks/marks/m: " + fmt.Sprintf(invalid, "a b"),
		"/blocks/imageSizes/i: " + fmt.Sprintf(invalid, "a b"),
	})
	var errs content.Errors
	_ = errors.As(err, &errs)
	for _, e := range errs {
		if e.File != "" || e.Line != 0 || e.Column != 0 {
			t.Errorf("the error %+v has a place", *e)
		}
	}

	// A name that is too long is an error too, and the others are not hidden by it.
	s = sampleSettings()
	s.Site.URL = ""
	s.Blocks.Variants = map[string]string{"long": strings.Repeat("a", content.MaxTextBytes+1)}
	_, err = imp.Site(s, defs)
	got := errorLines(t, err)
	if len(got) != 2 || got[0] != fmt.Sprintf("/blocks/variants/long: too long: %d bytes (max %d)", content.MaxTextBytes+1, content.MaxTextBytes) ||
		!strings.HasPrefix(got[1], "/site/url: ") {
		t.Errorf("the errors are %.300q, want one at /blocks/variants/long and one at /site/url", got)
	}
}

func TestSiteUnknownDefinitions(t *testing.T) {
	imp, defs := siteImport(t)
	s := sampleSettings()
	s.URLs.Types = map[string]TypeURLs{"works": {URL: "/works/{slug}/"}, "product": {URL: "/p/{slug}/"}, "post": {}, "a/b": {}}
	s.URLs.Taxonomies = map[string]string{"category": "/c/{path}/", "series": "/s/{slug}/", "x~y": ""}
	site, err := imp.Site(s, defs)
	if site != nil {
		t.Errorf("Site = %+v, want none", site)
	}
	sameSet(t, "the errors", errorLines(t, err), []string{
		`/urls/types/a~1b: type "a/b" is not in the schema file`,
		`/urls/types/post: type "post" is not a custom type; use urls.post`,
		`/urls/types/product: type "product" is not in the schema file`,
		`/urls/taxonomies/series: taxonomy "series" is not in the schema file`,
		`/urls/taxonomies/x~0y: taxonomy "x~y" is not in the schema file`,
	})
}

func TestSiteErrorsOfTheSchemaFile(t *testing.T) {
	// What is wrong in what the developer wrote keeps the pointer in the schema file, also if the rule is the settings'.
	imp, _ := siteImport(t)
	defs := new(content.Site)
	yaml := "schemaVersion: 1\ntaxonomies:\n  genre:\n    label: ジャンル\n    url: /g/\ntypes:\n  works:\n    label: 制作実績\n    url: /w/\n    taxonomies: [nosuch]\n  other:\n    url: /o/{slug}\n"
	if err := defs.UnmarshalSchema([]byte(yaml)); err != nil {
		t.Fatal(err)
	}
	s := sampleSettings()
	s.URLs.Types = map[string]TypeURLs{"other": {URL: "/o/{slug}/"}}
	s.URLs.Taxonomies = map[string]string{}
	_, err := imp.Site(s, defs)
	got := errorLines(t, err)
	var paths []string
	for _, line := range got {
		path, _, _ := strings.Cut(line, ": ")
		paths = append(paths, path)
	}
	// works and genre are not in the settings, so their rules are the schema file's; other is, and its rule is right.
	sameStrings(t, "the paths", paths, []string{"/taxonomies/genre/url", "/types/works/url", "/types/works/taxonomies/0"})
}

func TestImportPointer(t *testing.T) {
	s := &Settings{URLs: URLSettings{
		Taxonomies: map[string]string{"category": "", "genre": "", "x~y": ""},
		Types:      map[string]TypeURLs{"works": {}, "a/b": {}},
	}}
	for in, want := range map[string]string{
		"":                         "",
		"/name":                    "/site/name",
		"/name/ja":                 "/site/name",
		"/tagline/ja":              "/site/tagline",
		"/url":                     "/site/url",
		"/timeZone":                "/site/timeZone",
		"/languages":               "/site/language",
		"/languages/0":             "/site/language",
		"/defaultLanguage":         "/site/language",
		"/postsPerPage":            "/site/postsPerPage",
		"/frontPage/ja":            "/site/frontPage",
		"/postsPage/ja":            "/site/postsPage",
		"/logo":                    "/site/logo",
		"/icon":                    "/site/icon",
		"/authorUrl":               "/urls/author",
		"/types/post/url":          "/urls/post",
		"/types/page/url":          "/urls/page",
		"/types/works/url":         "/urls/types/works/url",
		"/types/works/archive":     "/urls/types/works/archive",
		"/types/a~1b/url":          "/urls/types/a~1b/url",
		"/types/other/url":         "/types/other/url",
		"/types/works/label":       "/types/works/label",
		"/types/works/fields/x":    "/types/works/fields/x",
		"/types/works":             "/types/works",
		"/types/post/label":        "/types/post/label",
		"/taxonomies/category/url": "/urls/taxonomies/category",
		"/taxonomies/genre/url":    "/urls/taxonomies/genre",
		"/taxonomies/x~0y/url":     "/urls/taxonomies/x~0y",
		"/taxonomies/tag/url":      "/taxonomies/tag/url",
		"/taxonomies/genre/label":  "/taxonomies/genre/label",
		"/taxonomies/genre":        "/taxonomies/genre",
		"/seo/noindex":             "/seo/noindex",
		"/allowHtml":               "/allowHtml",
	} {
		if got := importPointer(in, s); got != want {
			t.Errorf("importPointer(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDedupe(t *testing.T) {
	errs := content.Errors{
		{Path: "/a", Msg: "x"}, {Path: "/a", Msg: "y"}, {Path: "/a", Msg: "x"}, {Path: "/b", Msg: "x"}, {Path: "/a", Msg: "y"},
	}
	var got []string
	for _, e := range dedupe(errs) {
		got = append(got, e.Path+e.Msg)
	}
	sameStrings(t, "dedupe", got, []string{"/ax", "/ay", "/bx"})
}
