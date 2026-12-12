package wpimport

import (
	"bytes"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/wprest"
)

// siteItem is an item to write into a WXR, with the link that the settings are guessed from.
type siteItem struct {
	id          int
	typ, status string // "" for page and publish
	link        string
}

func (x siteItem) xml() string {
	typ, status := x.typ, x.status
	if typ == "" {
		typ = "page"
	}
	if status == "" {
		status = "publish"
	}
	return fmt.Sprintf("<item>\n<title><![CDATA[Item %d]]></title>\n<link>%s</link>\n<wp:post_id>%d</wp:post_id>\n"+
		"<wp:status><![CDATA[%s]]></wp:status>\n<wp:post_type><![CDATA[%s]]></wp:post_type>\n</item>\n", x.id, x.link, x.id, status, typ)
}

// siteWXR writes a WXR 1.2 of the site at link, with the language, which is left out if it is "", and the items.
func siteWXR(link, language string, items ...siteItem) string {
	var b strings.Builder
	b.WriteString(head)
	b.WriteString("<title>Site &amp; Co</title>\n<link>" + link + "</link>\n<description>A tagline</description>\n")
	if language != "" {
		b.WriteString("<language>" + language + "</language>\n")
	}
	for _, it := range items {
		b.WriteString(it.xml())
	}
	b.WriteString(tail)
	return b.String()
}

func TestSiteLanguage(t *testing.T) {
	for _, tt := range []struct {
		in, code    string
		dropped, ok bool
	}{
		{"ja", "ja", false, true},
		{"en-US", "en-US", false, true},
		{"en_US", "en-US", false, true},
		{"zh-Hant-TW", "zh-Hant-TW", false, true},
		{"zh_hant_tw", "zh-Hant-TW", false, true},
		{"es-419", "es-419", false, true},
		{"sr-Latn", "sr-Latn", false, true},
		{"fil", "fil", false, true},
		{"EN-us", "en-US", false, true},
		{"de-DE-formal", "de-DE", true, true},
		{"de_DE_formal", "de-DE", true, true},
		{"pt-PT-ao90", "pt-PT", true, true},
		{"art-xemoji", "art", true, true},
		{"de-1996", "de", true, true},
		{"ja-J", "ja", true, true},
		{"", "", false, false},
		{"x", "", false, false},
		{"j1", "", false, false},
		{"japanese", "", false, false},
		{"ja-", "", false, false},
		{"-ja", "", false, false},
		{"ja--JP", "", false, false},
		{"ja@x", "", false, false},
		{"ja JP", "", false, false},
		{"日本語", "", false, false},
	} {
		code, dropped, ok := siteLanguage(tt.in)
		if code != tt.code || dropped != tt.dropped || ok != tt.ok {
			t.Errorf("siteLanguage(%q) = %q, %v, %v, want %q, %v, %v", tt.in, code, dropped, ok, tt.code, tt.dropped, tt.ok)
		}
		if ok {
			if err := content.CheckLanguage(code); err != nil {
				t.Errorf("siteLanguage(%q) = %q, which is not a language code: %v", tt.in, code, err)
			}
		}
	}
}

func TestProposeName(t *testing.T) {
	s, imp := proposeFrom(t, siteWXR("https://example.com", "ja"), nil, nil)
	if s.Site.Name != "Site & Co" || s.Site.Tagline != "A tagline" {
		t.Errorf("the name and the tagline are %q and %q, as the channel has them", s.Site.Name, s.Site.Tagline)
	}
	for _, e := range settingsNotes(imp.Report) {
		if strings.Contains(e, "/name") {
			t.Errorf("the title gives the note %q", e)
		}
	}

	in := strings.Replace(siteWXR("https://example.com", "ja"), "<title>Site &amp; Co</title>", "<title></title>", 1)
	in = strings.Replace(in, "<description>A tagline</description>", "<description></description>", 1)
	s, imp = proposeFrom(t, in, nil, nil)
	if s.Site.Name != "" || s.Site.Tagline != "" {
		t.Errorf("the name and the tagline are %q and %q, want none", s.Site.Name, s.Site.Tagline)
	}
	want := "review: channel: the site has no title; enter site.name -> /name"
	if got := settingsNotes(imp.Report); !slices.Contains(got, want) {
		t.Errorf("the notes are\n%s\nwant %q among them", strings.Join(got, "\n"), want)
	}
}

func TestProposePostsPerPage(t *testing.T) {
	s, imp := proposeFrom(t, siteWXR("https://example.com", "ja"), nil, nil)
	if s.Site.PostsPerPage != 10 || s.Site.NoIndex {
		t.Errorf("postsPerPage and noindex are %d and %v, want 10 and false", s.Site.PostsPerPage, s.Site.NoIndex)
	}
	var got []string
	for _, e := range imp.Report.Notes() {
		if e.Message == postsPerPageReview {
			got = append(got, fmt.Sprintf("%s: %s -> %s#%s", e.Kind, e.Source.what(), e.Target.File, e.Target.Pointer))
		}
	}
	sameStrings(t, "the notes about the number of posts", got, []string{"review: channel -> site/settings.json#/postsPerPage"})
}

func TestProposeURL(t *testing.T) {
	const unicodeHost = "https://" + "例え" + ".jp"
	for _, tt := range []struct {
		link, url string
		note      string // the note about the URL, or ""
	}{
		{"https://example.com", "https://example.com", ""},
		{"https://example.com/", "https://example.com", ""},
		{"https://example.com//", "https://example.com", ""},
		{"https://example.com:443", "https://example.com", ""},
		{"https://example.com:443/", "https://example.com", ""},
		{"http://example.com:80/", "http://example.com", ""},
		{"https://example.com:8443/blog/", "https://example.com:8443/blog", ""},
		{"http://example.com:443", "http://example.com:443", ""},
		{"HTTPS://Example.COM/Blog/", "https://example.com/Blog", ""},
		{"  https://example.com/blog \n", "https://example.com/blog", ""},
		{"https://example.com/%e3%81%82/", "https://example.com/%e3%81%82", ""},
		{
			unicodeHost, unicodeHost,
			"review: channel: the URL " + `"` + unicodeHost + `"` + " cannot be that of the site: the host must be ASCII; write a domain name in the xn-- form; " +
				"correct site.url -> /url",
		},
		{
			"https://example.com/?a=1", "https://example.com/?a=1",
			`review: channel: the URL "https://example.com/?a=1" cannot be that of the site: queries and fragments are not allowed; correct site.url -> /url`,
		},
		{
			"example.com", "example.com",
			`review: channel: the URL "example.com" cannot be that of the site: must be an absolute URL or a path starting with "/"; correct site.url -> /url`,
		},
		{
			"ftp://example.com", "ftp://example.com",
			`review: channel: the URL "ftp://example.com" cannot be that of the site: scheme "ftp" is not allowed; correct site.url -> /url`,
		},
		{
			"https://", "https://",
			`review: channel: the URL "https://" cannot be that of the site: missing host; correct site.url -> /url`,
		},
		{"", "", "review: channel: the WXR has no site address; enter site.url -> /url"},
	} {
		s, imp := proposeFrom(t, siteWXR(tt.link, "ja"), nil, nil)
		if s.Site.URL != tt.url {
			t.Errorf("link %q gives the URL %q, want %q", tt.link, s.Site.URL, tt.url)
		}
		var got string
		for _, e := range settingsNotes(imp.Report) {
			if strings.HasSuffix(e, " -> /url") {
				got = e
			}
		}
		if got != tt.note {
			t.Errorf("link %q gives the note %q, want %q", tt.link, got, tt.note)
		}
		// What is proposed is what the site settings accept, or else it has a note.
		if reason := settingProblem(&content.Site{URL: s.Site.URL}, "/url"); tt.note == "" && reason != "" {
			t.Errorf("link %q gives the URL %q, which the site settings refuse: %s", tt.link, s.Site.URL, reason)
		}
	}
}

func TestTidySiteURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://example.com":             "https://example.com",
		"https://example.com/":            "https://example.com",
		"https://example.com//":           "https://example.com",
		"https://example.com/blog/":       "https://example.com/blog",
		"https://example.com:443":         "https://example.com",
		"https://example.com:443/blog":    "https://example.com/blog",
		"http://example.com:80":           "http://example.com",
		"http://example.com:80/a:80":      "http://example.com/a:80",
		"https://example.com:80":          "https://example.com:80",
		"http://example.com:443":          "http://example.com:443",
		"https://example.com:8443":        "https://example.com:8443",
		"https://example.com:1443":        "https://example.com:1443",
		"https://[::1]:443/":              "https://[::1]",
		"https://user@example.com:443":    "https://user@example.com",
		"https://example.com/path?x=:443": "https://example.com/path?x=:443",
		"https://":                        "https://",
		"https:///":                       "https://",
		"no scheme:443":                   "no scheme:443",
		"no scheme/":                      "no scheme",
		"":                                "",
	} {
		if got := tidySiteURL(in); got != want {
			t.Errorf("tidySiteURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestProposeLanguage(t *testing.T) {
	for _, tt := range []struct {
		language, code string
		note           string
	}{
		{"ja", "ja", ""},
		{"en_US", "en-US", ""},
		{" EN-us ", "en-US", ""},
		{"zh-Hant-TW", "zh-Hant-TW", ""},
		{"de-DE-formal", "de-DE", `review: channel: the language "de-DE-formal" is "de-DE" here; whiteroom has no variants of languages -> /defaultLanguage`},
		{"pt_PT_ao90", "pt-PT", `review: channel: the language "pt_PT_ao90" is "pt-PT" here; whiteroom has no variants of languages -> /defaultLanguage`},
		{"x", "", `review: channel: the language "x" is not a language code; enter site.language -> /defaultLanguage`},
		{"", "", "review: channel: the WXR does not give the language; enter site.language -> /defaultLanguage"},
	} {
		s, imp := proposeFrom(t, siteWXR("https://example.com", tt.language), nil, nil)
		if s.Site.Language != tt.code {
			t.Errorf("language %q gives %q, want %q", tt.language, s.Site.Language, tt.code)
		}
		var want []string
		if tt.note != "" {
			want = append(want, tt.note)
		}
		var got []string
		for _, e := range settingsNotes(imp.Report) {
			if strings.HasSuffix(e, " -> /defaultLanguage") {
				got = append(got, e)
			}
		}
		sameStrings(t, fmt.Sprintf("the notes for the language %q", tt.language), got, want)
	}
}

func TestProposeTimeZone(t *testing.T) {
	const notWhole = "review: channel: the time zone of WordPress is the offset %q, which is not a whole number of hours; enter site.timeZone -> /timeZone"
	const outOfRange = "review: channel: the time zone of WordPress is the offset %q, which is out of range (-12 to 14); enter site.timeZone -> /timeZone"
	const forged = "9\nsite.xml:1:1: review: channel: FORGED LINE"
	const rejected = "review: channel: the time zone of WordPress cannot be that of the site: unknown time zone %q: " +
		`use an IANA name such as "Asia/Tokyo" or "UTC"; enter site.timeZone -> /timeZone`
	const none = "review: channel: the REST API did not give the time zone; enter site.timeZone -> /timeZone"
	for _, tt := range []struct {
		ix       *wprest.Index
		zone     string
		note     string
		testName string
	}{
		{&wprest.Index{TimezoneString: "Asia/Tokyo", GMTOffset: "9"}, "Asia/Tokyo", "", "name"},
		{&wprest.Index{TimezoneString: " America/New_York "}, "America/New_York", "", "name with spaces"},
		{&wprest.Index{GMTOffset: "9"}, "Etc/GMT-9", "", "offset 9"},
		{&wprest.Index{GMTOffset: "9.0"}, "Etc/GMT-9", "", "offset 9.0"},
		{&wprest.Index{GMTOffset: "+9"}, "Etc/GMT-9", "", "offset +9"},
		{&wprest.Index{GMTOffset: "0"}, "UTC", "", "offset 0"},
		{&wprest.Index{GMTOffset: "-0"}, "UTC", "", "offset -0"},
		{&wprest.Index{GMTOffset: "-5"}, "Etc/GMT+5", "", "offset -5"},
		{&wprest.Index{GMTOffset: "14"}, "Etc/GMT-14", "", "offset 14"},
		{&wprest.Index{GMTOffset: "-12"}, "Etc/GMT+12", "", "offset -12"},
		{&wprest.Index{GMTOffset: "5.5"}, "", fmt.Sprintf(notWhole, "5.5"), "offset 5.5"},
		{&wprest.Index{GMTOffset: "-3.5"}, "", fmt.Sprintf(notWhole, "-3.5"), "offset -3.5"},
		{&wprest.Index{GMTOffset: "abc"}, "", fmt.Sprintf(notWhole, "abc"), "offset abc"},
		{&wprest.Index{GMTOffset: "NaN"}, "", fmt.Sprintf(notWhole, "NaN"), "offset NaN"},
		{&wprest.Index{GMTOffset: forged}, "", fmt.Sprintf(notWhole, forged), "offset with a line break"},
		{&wprest.Index{GMTOffset: "15\x1b[31m"}, "", fmt.Sprintf(notWhole, "15\x1b[31m"), "offset with an escape"},
		{&wprest.Index{GMTOffset: "15"}, "", fmt.Sprintf(outOfRange, "15"), "offset 15"},
		{&wprest.Index{GMTOffset: "-13"}, "", fmt.Sprintf(outOfRange, "-13"), "offset -13"},
		{&wprest.Index{TimezoneString: "Local"}, "", fmt.Sprintf(rejected, "Local"), "Local"},
		{&wprest.Index{TimezoneString: "Not/AZone", GMTOffset: "9"}, "", fmt.Sprintf(rejected, "Not/AZone"), "unknown name with an offset"},
		{&wprest.Index{}, "", none, "nothing"},
		{nil, "", none, "no REST API"},
	} {
		s, imp := proposeFrom(t, siteWXR("https://example.com", "ja"), tt.ix, nil)
		if s.Site.TimeZone != tt.zone {
			t.Errorf("%s: the time zone is %q, want %q", tt.testName, s.Site.TimeZone, tt.zone)
		}
		if lines, notes := strings.Count(reportText(t, imp.Report), "\n"), len(imp.Report.Notes()); lines != notes {
			t.Errorf("%s: %d lines for %d notes", tt.testName, lines, notes)
		}
		var got []string
		for _, e := range settingsNotes(imp.Report) {
			if strings.HasSuffix(e, " -> /timeZone") {
				got = append(got, e)
			}
		}
		var want []string
		if tt.note != "" {
			want = append(want, tt.note)
		}
		sameStrings(t, tt.testName+": the notes about the time zone", got, want)
		if reason := settingProblem(&content.Site{TimeZone: tt.zone}, "/timeZone"); tt.zone != "" && reason != "" {
			t.Errorf("%s: the time zone %q is refused: %s", tt.testName, tt.zone, reason)
		}
	}
}

func TestProposeFrontPage(t *testing.T) {
	pages := func(extra ...siteItem) []siteItem {
		return append([]siteItem{
			{id: 30, link: "https://example.com/"},
			{id: 31, link: "https://example.com/news/"},
			{id: 40, typ: "post", link: "https://example.com/2026/10/05/a/"},
		}, extra...)
	}
	const (
		skippedFront = "skipped: channel: the front page, page %d, is not in the WXR -> /frontPage"
		skippedPosts = "skipped: channel: the posts page, page %d, is not in the WXR -> /postsPage"
		noFront      = "review: channel: page %d was the page of the latest posts without a front page; it is imported as an ordinary page -> /postsPage"
		same         = "review: channel: page %d is both the front page and the page of the latest posts; it is the front page here -> /frontPage"
		byLink       = "review: channel: the front page is page %d, whose link is the home page; set site.postsPage if the site had a page of posts -> /frontPage"
		cannotTell   = "so the front page cannot be told; set site.frontPage and site.postsPage if the site had pages for them -> /frontPage"
	)
	frontPage := func(notes []string) []string {
		return slices.DeleteFunc(slices.Clone(notes), func(e string) bool { return !strings.Contains(e, "/frontPage") && !strings.Contains(e, "/postsPage") })
	}
	for _, tt := range []struct {
		name         string
		items        []siteItem
		ix           *wprest.Index
		front, posts int64
		notes        []string
	}{
		{"both", pages(), &wprest.Index{ShowOnFront: "page", PageOnFront: 30, PageForPosts: 31}, 30, 31, nil},
		{"only the front page", pages(), &wprest.Index{ShowOnFront: "page", PageOnFront: 30}, 30, 0, nil},
		{"none", pages(), &wprest.Index{ShowOnFront: "page"}, 0, 0, nil},
		{"posts page without a front page", pages(), &wprest.Index{ShowOnFront: "page", PageForPosts: 31}, 0, 0,
			[]string{fmt.Sprintf(noFront, 31)}},
		{"the same page", pages(), &wprest.Index{ShowOnFront: "page", PageOnFront: 30, PageForPosts: 30}, 30, 0,
			[]string{fmt.Sprintf(same, 30)}},
		{"the front page is not in the WXR", pages(), &wprest.Index{ShowOnFront: "page", PageOnFront: 99, PageForPosts: 31}, 0, 0,
			[]string{fmt.Sprintf(skippedFront, 99), fmt.Sprintf(noFront, 31)}},
		{"the posts page is not in the WXR", pages(), &wprest.Index{ShowOnFront: "page", PageOnFront: 30, PageForPosts: 98}, 30, 0,
			[]string{fmt.Sprintf(skippedPosts, 98)}},
		{"the front page is a post", pages(), &wprest.Index{ShowOnFront: "page", PageOnFront: 40, PageForPosts: 31}, 0, 0,
			[]string{fmt.Sprintf("skipped: item 40 (post %q): the front page, page 40, is not in the WXR -> /frontPage", "Item 40"), fmt.Sprintf(noFront, 31)}},
		{"latest posts", pages(), &wprest.Index{ShowOnFront: "posts", PageOnFront: 30, PageForPosts: 31}, 0, 0, nil},
		{"older WordPress", pages(), &wprest.Index{}, 30, 0, []string{fmt.Sprintf(byLink, 30)}},
		{"no REST API", pages(), nil, 30, 0, []string{fmt.Sprintf(byLink, 30)}},
		{"another show_on_front", pages(), &wprest.Index{ShowOnFront: "other", PageOnFront: 31}, 30, 0, []string{fmt.Sprintf(byLink, 30)}},
		{"no page with the home page as its link", []siteItem{{id: 31, link: "https://example.com/news/"}}, nil, 0, 0,
			[]string{"review: channel: no page has the home page as its link, " + cannotTell}},
		{"a draft is not the front page", []siteItem{{id: 30, status: "draft", link: "https://example.com/?page_id=30"}}, nil, 0, 0,
			[]string{"review: channel: no page has the home page as its link, " + cannotTell}},
		{"a post with the home page as its link", []siteItem{{id: 30, typ: "post", link: "https://example.com/"}}, nil, 0, 0,
			[]string{"review: channel: no page has the home page as its link, " + cannotTell}},
		{"a draft with the home page as its link", []siteItem{{id: 30, status: "draft", link: "https://example.com/"}}, nil, 0, 0,
			[]string{"review: channel: no page has the home page as its link, " + cannotTell}},
		{"another host", []siteItem{{id: 30, link: "https://example.net/"}}, nil, 0, 0,
			[]string{"review: channel: no page has the home page as its link, " + cannotTell}},
		{"two pages", pages(siteItem{id: 35, link: "https://example.com"}), nil, 0, 0,
			[]string{"review: channel: 2 pages have the home page as their link (30, 35), " + cannotTell}},
		{"many pages", []siteItem{
			{id: 1, link: "https://example.com/"}, {id: 2, link: "https://example.com/"}, {id: 3, link: "https://example.com/"},
			{id: 4, link: "https://example.com/"}, {id: 5, link: "https://example.com/"}, {id: 6, link: "https://example.com/"},
			{id: 7, link: "https://example.com/"},
		}, nil, 0, 0,
			[]string{"review: channel: 7 pages have the home page as their link (1, 2, 3, 4, 5, and 2 more), " + cannotTell}},
	} {
		s, imp := proposeFrom(t, siteWXR("https://example.com", "ja", tt.items...), tt.ix, nil)
		if s.Site.FrontPage != tt.front || s.Site.PostsPage != tt.posts {
			t.Errorf("%s: the front page and the page of the posts are %d and %d, want %d and %d",
				tt.name, s.Site.FrontPage, s.Site.PostsPage, tt.front, tt.posts)
		}
		sameSet(t, tt.name+": the notes", frontPage(settingsNotes(imp.Report)), tt.notes)
	}
}

func TestProposeMedia(t *testing.T) {
	items := []siteItem{
		{id: 50, typ: "attachment", status: "inherit", link: "https://example.com/logo/"},
		{id: 51, typ: "attachment", status: "inherit", link: "https://example.com/icon/"},
		{id: 30, link: "https://example.com/"},
	}
	const unknown = "review: channel: set site.logo and site.icon to attachments of the WXR, if the site had them -> /logo"
	for _, tt := range []struct {
		name       string
		ix         *wprest.Index
		logo, icon int64
		notes      []string
	}{
		{"both", &wprest.Index{SiteLogo: 50, SiteIcon: 51}, 50, 51, nil},
		{"only the logo", &wprest.Index{SiteLogo: 50}, 50, 0, nil},
		{"only the icon", &wprest.Index{SiteIcon: 51}, 0, 51, nil},
		{"the icon is not in the WXR", &wprest.Index{SiteLogo: 50, SiteIcon: 99}, 50, 0,
			[]string{"skipped: channel: the icon, attachment 99, is not in the WXR -> /icon"}},
		{"neither is in the WXR", &wprest.Index{SiteLogo: 98, SiteIcon: 99}, 0, 0,
			[]string{"skipped: channel: the logo, attachment 98, is not in the WXR -> /logo", "skipped: channel: the icon, attachment 99, is not in the WXR -> /icon"}},
		{"the logo is a page", &wprest.Index{SiteLogo: 30, SiteIcon: 51}, 0, 51,
			[]string{fmt.Sprintf("skipped: item 30 (page %q): the logo, attachment 30, is not in the WXR -> /logo", "Item 30")}},
		{"the REST API gives neither", &wprest.Index{Home: "https://example.com"}, 0, 0, []string{unknown}},
		{"no REST API", nil, 0, 0, []string{unknown}},
	} {
		s, imp := proposeFrom(t, siteWXR("https://example.com", "ja", items...), tt.ix, nil)
		if s.Site.Logo != tt.logo || s.Site.Icon != tt.icon {
			t.Errorf("%s: the logo and the icon are %d and %d, want %d and %d", tt.name, s.Site.Logo, s.Site.Icon, tt.logo, tt.icon)
		}
		var got []string
		for _, e := range settingsNotes(imp.Report) {
			if strings.HasSuffix(e, " -> /logo") || strings.HasSuffix(e, " -> /icon") {
				got = append(got, e)
			}
		}
		sameSet(t, tt.name+": the notes", got, tt.notes)
	}
}

func TestProposeRESTOfAnotherSite(t *testing.T) {
	const noHome = "the REST API does not give its home, so it cannot be checked to be that of the WXR"
	other := func(home, link string) string {
		return fmt.Sprintf("the REST API is that of %q, but the WXR is of %q", home, link)
	}
	// The methods that read the REST API check first that it is that of the site of the WXR.
	methods := []struct {
		name string
		call func(imp *Import) error
	}{
		{"ProposeSettings", func(imp *Import) error { _, err := imp.ProposeSettings(nil); return err }},
		{"InferPermalinks", func(imp *Import) error { _, err := imp.InferPermalinks(nil); return err }},
		{"Authors", func(imp *Import) error { _, err := imp.Authors(authorSite()); return err }},
	}
	for _, tt := range []struct {
		wxr, home string
		err       string // "" if the REST API is that of the site
	}{
		{"https://example.com", "https://example.com", ""},
		{"https://example.com", "https://example.com/", ""},
		{"https://example.com/", "https://example.com", ""},
		{"https://example.com", "http://example.com", ""},
		{"http://example.com", "https://example.com", ""},
		{"https://example.com", "https://EXAMPLE.com", ""},
		{"https://example.com", "https://example.com:8080", ""},
		{"https://example.com/blog", "https://example.com/blog/", ""},
		{"https://example.com/%e3%81%82", "https://example.com/" + "あ", ""},
		{"https://example.com", "", noHome},
		{"https://example.com", " \t ", noHome},
		{"https://example.com", "https://www.example.com", other("https://www.example.com", "https://example.com")},
		{"https://example.com", "https://other.example.net", other("https://other.example.net", "https://example.com")},
		{"https://example.com", "https://example.com/blog", other("https://example.com/blog", "https://example.com")},
		{"https://example.com/blog", "https://example.com", other("https://example.com", "https://example.com/blog")},
		{"https://example.com/blog", "https://example.com/news", other("https://example.com/news", "https://example.com/blog")},
		{"https://example.com/blog", "https://example.com/blog2", other("https://example.com/blog2", "https://example.com/blog")},
		{"", "https://example.com", other("https://example.com", "")},
		// The addresses are quoted, so that a line break in one is not one in the message.
		{"https://example.com", "https://example.net\nsite.xml:1:1: review: channel: FORGED", other("https://example.net\nsite.xml:1:1: review: channel: FORGED", "https://example.com")},
		{"https://example.com", "https://example.net\x1b[31m", other("https://example.net\x1b[31m", "https://example.com")},
	} {
		for _, m := range methods {
			e, rep := readString(t, "site.xml", siteWXR(tt.wxr, "ja"))
			imp := New("site.xml", e, rep)
			imp.REST = &wprest.Snapshot{Index: wprest.Index{Home: tt.home}}
			before := len(reportLines(t, imp.Report))
			err := m.call(imp)
			switch {
			case tt.err == "" && err != nil:
				t.Errorf("%s: REST API of %q for the WXR of %q: %v", m.name, tt.home, tt.wxr, err)
			case tt.err != "" && (err == nil || err.Error() != tt.err):
				t.Errorf("%s: REST API of %q for the WXR of %q: error %v, want %q", m.name, tt.home, tt.wxr, err, tt.err)
			case tt.err != "":
				if strings.ContainsAny(err.Error(), "\n\r") {
					t.Errorf("%s: the error for the home %q has a line break: %q", m.name, tt.home, err)
				}
				if got := len(reportLines(t, imp.Report)); got != before {
					t.Errorf("%s: REST API of %q for the WXR of %q: the report grew from %d to %d lines", m.name, tt.home, tt.wxr, before, got)
				}
			}
		}
	}

	// Nothing is proposed without the WXR.
	if _, err := (&Import{}).ProposeSettings(nil); err == nil {
		t.Error("ProposeSettings of an import without the WXR gave no error")
	}
}

// TestProposeOneLinePerNote checks that whatever a text of the REST API holds, line breaks and the escape that sets a
// colour on a terminal among them, the report has a line for each note.
func TestProposeOneLinePerNote(t *testing.T) {
	odd := "a\nb\rc\x1b[31md" + string(rune(0x2028)) + "e"
	mutations := []struct {
		name string
		set  func(s *wprest.Snapshot)
	}{
		{"name of the site", func(s *wprest.Snapshot) { s.Index.Name = odd }},
		{"description", func(s *wprest.Snapshot) { s.Index.Description = odd }},
		{"url", func(s *wprest.Snapshot) { s.Index.URL = odd }},
		{"gmt_offset", func(s *wprest.Snapshot) { s.Index.GMTOffset, s.Index.TimezoneString = odd, "" }},
		{"timezone_string", func(s *wprest.Snapshot) { s.Index.TimezoneString = odd }},
		{"show_on_front", func(s *wprest.Snapshot) { s.Index.ShowOnFront = odd }},
		{"slug of a taxonomy", func(s *wprest.Snapshot) { s.Taxonomies[1].Slug = odd }},
		{"name of a taxonomy", func(s *wprest.Snapshot) { s.Taxonomies[1].Name = odd }},
		{"rest_base of a taxonomy", func(s *wprest.Snapshot) { s.Taxonomies[1].RestBase = odd }},
		{"slug of a type", func(s *wprest.Snapshot) { s.Types[2].Slug = odd }},
		{"name of a type", func(s *wprest.Snapshot) { s.Types[2].Name = odd }},
		{"has_archive", func(s *wprest.Snapshot) { s.Types[2].HasArchive = wprest.Archive{Set: true, On: true, Slug: odd} }},
		{"slug of a term", func(s *wprest.Snapshot) { s.Terms[1].Slug = odd }},
		{"name of a term", func(s *wprest.Snapshot) { s.Terms[1].Name = odd }},
		{"link of a term", func(s *wprest.Snapshot) { s.Terms[1].Link = odd }},
		{"name of a user", func(s *wprest.Snapshot) {
			for i := range s.Users {
				s.Users[i].Name = odd
			}
		}},
		{"slug of a user", func(s *wprest.Snapshot) {
			for i := range s.Users {
				s.Users[i].Slug = odd
			}
		}},
		{"link of a user", func(s *wprest.Snapshot) {
			for i := range s.Users {
				s.Users[i].Link, s.Users[i].URL, s.Users[i].Description = odd, odd, odd
			}
		}},
		{"a route that is not given", func(s *wprest.Snapshot) {
			s.Unavailable = append(s.Unavailable, wprest.Unavailable{Route: odd, Taxonomy: odd, Status: 401, Code: odd})
		}},
		{"the users that are not given", func(s *wprest.Snapshot) {
			s.Unavailable = append(s.Unavailable, wprest.Unavailable{Route: "/wp/v2/users", Status: 401, Code: odd})
		}},
		{"the terms that are not given", func(s *wprest.Snapshot) {
			s.Unavailable = append(s.Unavailable, wprest.Unavailable{Route: "/wp/v2/categories", Taxonomy: "category", Status: 401, Code: odd})
		}},
	}
	base := slices.Clone(mutations)
	mutations = append(mutations, struct {
		name string
		set  func(s *wprest.Snapshot)
	}{"all of them", func(s *wprest.Snapshot) {
		for _, m := range base {
			m.set(s)
		}
	}})

	for _, m := range mutations {
		t.Run(m.name, func(t *testing.T) {
			check := func(what string, imp *Import) {
				t.Helper()
				text := reportText(t, imp.Report)
				if lines, notes := strings.Count(text, "\n"), len(imp.Report.Notes()); lines != notes {
					t.Errorf("%s: %d lines for %d notes:\n%s", what, lines, notes, text)
				}
			}
			imp := sampleImport(t, false)
			imp.REST, imp.RESTFile = sampleREST(t), "site-rest.json"
			m.set(imp.REST)
			if _, err := imp.ProposeSettings(sampleDefs(t)); err != nil {
				t.Fatalf("ProposeSettings = %v", err)
			}
			check("ProposeSettings", imp)

			imp = sampleImport(t, false)
			imp.REST, imp.RESTFile = sampleREST(t), "site-rest.json"
			m.set(imp.REST)
			if _, err := imp.Authors(authorSite()); err != nil {
				t.Fatalf("Authors = %v", err)
			}
			check("Authors", imp)
		})
	}
}

// proposeSchema is the schema file of a developer who keeps some of the rules of the sample site, and writes others.
const proposeSchema = `schemaVersion: 1
authorUrl: /writers/{slug}/
taxonomies:
  category:
    url: /topics/{path}/
  genre:
    label: ジャンル
    hierarchical: true
    url: /genre/{slug}/
types:
  post:
    url: /{yyyy}/{mm}/{dd}/{slug}/
  works:
    label: 制作実績
    url: /portfolio/{slug}/
    archive: /works/
    taxonomies: [genre]
    body: true
`

func TestProposeKeepsTheRulesOfTheSchemaFile(t *testing.T) {
	defs := new(content.Site)
	if err := defs.UnmarshalSchema([]byte(proposeSchema)); err != nil {
		t.Fatal(err)
	}
	imp := sampleImport(t, true)
	s, err := imp.ProposeSettings(defs)
	if err != nil {
		t.Fatal(err)
	}
	want := URLSettings{
		Post: "/{yyyy}/{mm}/{dd}/{slug}/", Page: "/{path}/", Author: "/writers/{slug}/",
		Taxonomies: map[string]string{"category": "/topics/{path}/", "genre": "/genre/{slug}/", "tag": "/tag/{slug}/"},
		Types:      map[string]TypeURLs{"works": {URL: "/portfolio/{slug}/", Archive: "/works/"}},
	}
	if !reflect.DeepEqual(s.URLs, want) {
		t.Errorf("the URL rules are %+v, want %+v", s.URLs, want)
	}
	var got []string
	for _, e := range imp.Report.Notes() {
		if e.Target.File == "site/schema.yaml" && strings.HasPrefix(e.Message, "the schema file has") {
			got = append(got, fmt.Sprintf("%s: %s -> %s", e.Kind, e.Message, e.Target.Pointer))
		}
	}
	sameSet(t, "the notes about the rules of the schema file", got, []string{
		`review: the schema file has the URL rule "/writers/{slug}/" for author pages, which differs from "/author/{slug}/" inferred from the old site; old URLs will need redirects -> /authorUrl`,
		`review: the schema file has the URL rule "/topics/{path}/" for the taxonomy category, which differs from "/category/{path}/" inferred from the old site; old URLs will need redirects -> /taxonomies/category/url`,
		`review: the schema file has the URL rule "/portfolio/{slug}/" for the post type works, which differs from "/works/{slug}/" inferred from the old site; old URLs will need redirects -> /types/works/url`,
	})
	// The rules that it has and that agree with the guess give no note, and neither does the archive that agrees.
	for _, e := range imp.Report.Notes() {
		if strings.Contains(e.Message, "/{yyyy}/{mm}/{dd}/{slug}/") && strings.HasPrefix(e.Message, "the schema file has") {
			t.Errorf("the rule of the posts, which agrees, gives the note %q", e.Message)
		}
	}

	// An archive that differs has a note.
	defs.Types[1].Archive = "/portfolio/"
	imp = sampleImport(t, true)
	if _, err := imp.ProposeSettings(defs); err != nil {
		t.Fatal(err)
	}
	want1 := `the schema file has the archive "/portfolio/" for the post type works, which differs from "/works/" inferred from the old site; old URLs will need redirects`
	found := false
	for _, e := range imp.Report.Notes() {
		if e.Message == want1 && e.Target == schemaTarget("/types/works/archive") && e.Kind == Review {
			found = true
		}
	}
	if !found {
		t.Errorf("no note %q; the report is\n%s", want1, reportText(t, imp.Report))
	}

	// An archive that the guess cannot tell is kept without a note.
	defs.Types[1].Archive = "/anywhere/"
	imp = sampleImport(t, false)
	s, err = imp.ProposeSettings(defs)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.URLs.Types["works"].Archive; got != "/anywhere/" {
		t.Errorf("the archive is %q, want the one of the schema file", got)
	}
	for _, e := range imp.Report.Notes() {
		if strings.Contains(e.Message, "the schema file has the archive") {
			t.Errorf("an archive that the guess did not tell gives the note %q", e.Message)
		}
	}
}

func TestProposeSkippedTypes(t *testing.T) {
	items := []siteItem{
		{id: 1, typ: "post", link: "https://example.com/a/"},
		{id: 2, typ: "product", link: "https://example.com/product/a/"},
		{id: 3, typ: "attachment", status: "inherit", link: "https://example.com/a/"},
		{id: 4, typ: "event", link: "https://example.com/event/a/"},
		{id: 5, typ: "product", link: "https://example.com/product/b/"},
		{id: 6, typ: "nav_menu_item", link: "https://example.com/?p=6"},
		{id: 7, typ: "wpcf7_contact_form", link: "https://example.com/?p=7"},
		{id: 8, typ: "My Type", link: "https://example.com/?p=8"},
		{id: 9, typ: "revision", status: "inherit", link: "https://example.com/?p=9"},
		{id: 10, typ: "page", link: "https://example.com/b/"},
		{id: 11, typ: "product", status: "trash", link: "https://example.com/?p=11"},
		{id: 12, typ: "book", link: "https://example.com/book/a/"},
		// ACF keeps its definitions in these, which are no content and are not reported.
		{id: 13, typ: "acf-field-group", link: "https://example.com/?p=13"},
		{id: 14, typ: "acf-field", link: "https://example.com/?p=14"},
		{id: 15, typ: "acf-post-type", link: "https://example.com/?p=15"},
		{id: 16, typ: "acf-taxonomy", link: "https://example.com/?p=16"},
	}
	in := siteWXR("https://example.com", "ja", items...)
	defs := new(content.Site)
	if err := defs.UnmarshalSchema([]byte("schemaVersion: 1\ntypes:\n  event:\n    label: Event\n")); err != nil {
		t.Fatal(err)
	}
	_, imp := proposeFrom(t, in, nil, defs)
	e := imp.WXR
	line := func(id int64, rest string) string {
		it := e.Post(id)
		return fmt.Sprintf("site.xml:%d:%d: skipped: item (%s): %s", it.Line, it.Column, it.Type, rest)
	}
	var got []string
	for _, l := range reportLines(t, imp.Report) {
		if strings.Contains(l, ": skipped: item (") {
			got = append(got, l)
		}
	}
	sameSet(t, "the notes about the types", got, []string{
		line(2, "3 items of the post type product are not imported; define product in the schema file to import them"),
		fmt.Sprintf("site.xml:%d:%d: skipped: item (%q): 1 item of the post type %q is not imported; define %q in the schema file to import it",
			e.Post(8).Line, e.Post(8).Column, "My Type", "My Type", "My Type"),
		line(12, "1 item of the post type book is not imported; define book in the schema file to import it"),
	})

	// Without a definition of the type, the events are not imported either.
	_, imp = proposeFrom(t, in, nil, nil)
	got = got[:0]
	for _, l := range reportLines(t, imp.Report) {
		if strings.Contains(l, ": skipped: item (") {
			got = append(got, l)
		}
	}
	if len(got) != 4 || !strings.Contains(strings.Join(got, "\n"), "1 item of the post type event is not imported") {
		t.Errorf("the notes about the types without a definition are\n%s\nwant 4, with the event among them", strings.Join(got, "\n"))
	}
}

func TestProposeMailTags(t *testing.T) {
	form := func(id int, status, recipient string, extra ...[2]string) bodyXML {
		x := bodyXML{id: id, typ: formType, status: status}
		x.meta = append(x.meta, [2]string{"_mail", phpArray(phpString("recipient"), phpString(recipient), phpString("active"), "b:1;")})
		x.meta = append(x.meta, extra...)
		return x
	}
	notes := func(rep *Report) []string {
		var out []string
		for _, e := range rep.Notes() {
			if strings.Contains(e.Message, "mail tags") {
				out = append(out, fmt.Sprintf("%s: %s (%s)", e.Kind, e.Message, e.Source.Record))
			}
		}
		return out
	}
	in := bodiesWXR(
		form(1, "publish", "[_site_admin_email], me@example.jp, [your-email]"),
		form(2, "draft", "Name <[_post_author_email]>"),
		form(3, "trash", "[_trashed_tag]"),
		form(4, "auto-draft", "[_auto_tag]"),
		form(5, "publish", "[_skipped_tag]", [2]string{"_additional_settings", "skip_mail: on"}),
		form(6, "publish", "[_site_admin_email]"),
		bodyXML{id: 7, typ: formType, meta: [][2]string{{"_mail", "a:1:{s:9:\"recipient\";"}}},
		bodyXML{id: 8, typ: formType},
	)
	s, imp := proposeFrom(t, in, nil, nil)
	want := map[string]string{"_site_admin_email": "", "_post_author_email": ""}
	if !reflect.DeepEqual(s.MailTags, want) {
		t.Errorf("MailTags = %#v, want %#v", s.MailTags, want)
	}
	sameStrings(t, "the notes", notes(imp.Report), []string{
		"review: the recipients of the forms of Contact Form 7 have the special mail tags [_post_author_email], [_site_admin_email], " +
			"whose addresses the WXR does not have; mailTags gives them, and a tag with no address is left out of the addresses to notify (channel)",
	})

	s, imp = proposeFrom(t, bodiesWXR(form(1, "publish", "me@example.jp"), bodyXML{id: 2}), nil, nil)
	if s.MailTags == nil || len(s.MailTags) != 0 || len(notes(imp.Report)) != 0 {
		t.Errorf("a WXR without special mail tags has the mail tags %#v and the notes %q", s.MailTags, notes(imp.Report))
	}

	var many []bodyXML
	for i := range 12 {
		many = append(many, form(i+1, "publish", fmt.Sprintf("[_tag%02d]", i)))
	}
	_, imp = proposeFrom(t, bodiesWXR(many...), nil, nil)
	if got := notes(imp.Report); len(got) != 1 || !strings.Contains(got[0], "[_tag09], and 2 more, whose addresses") {
		t.Errorf("the notes are %q, want one that names 10 tags and 2 more", got)
	}
}

func TestTemplateName(t *testing.T) {
	long := strings.Repeat("a", content.MaxTextBytes+1)
	for _, tt := range []struct{ file, want string }{
		{"templates/full-width.php", "full-width"},
		{"page-lp.php", "page-lp"},
		{"a/b/c/Landing_2.php", "Landing_2"},
		{"full-width", "full-width"},
		{"template.PHP", ""},
		{"x.php.php", ""},
		{".php", ""},
		{"", ""},
		{"templates/", ""},
		{"templates/.php", ""},
		{"my page.php", ""},
		{"page-ünï.php", ""},
		{"templates/full width.php", ""},
		{"a.b.php", ""},
		{"1.php", "1"},
		{"-.php", "-"},
		{"templates/" + long + ".php", ""},
		{`dir\file.php`, ""},
	} {
		if got := templateName(tt.file); got != tt.want {
			t.Errorf("templateName(%.40q) = %.40q, want %.40q", tt.file, got, tt.want)
		}
	}
}

// pageTemplateNotes lists the notes of the report about the page templates, as "kind: message", with " -> pointer" if
// there is a place in the settings.
func pageTemplateNotes(rep *Report) []string {
	var out []string
	for _, e := range rep.Notes() {
		if strings.HasPrefix(e.Message, "the pages use") {
			line := string(e.Kind) + ": " + e.Message
			if e.Target != (Target{}) {
				line += " -> " + e.Target.File + "#" + e.Target.Pointer
			}
			out = append(out, line)
		}
	}
	return out
}

func TestProposePageTemplates(t *testing.T) {
	const tail = "; pageTemplates maps them to the page templates of the theme of the site"
	page := func(id int, status, typ string, templates ...string) bodyXML {
		x := bodyXML{id: id, typ: typ, status: status}
		for _, v := range templates {
			x.meta = append(x.meta, [2]string{"_wp_page_template", v})
		}
		return x
	}
	t.Run("the templates of the pages that are imported", func(t *testing.T) {
		in := bodiesWXR(
			page(1, "publish", "page", "templates/full-width.php"),
			page(2, "draft", "page", "templates/full-width.php"),
			page(3, "private", "page", " \ttemplates/full-width.php\n"),
			page(4, "publish", "page", "page-lp.php"),
			page(5, "publish", "page", "default"),
			page(6, "publish", "page", ""),
			page(7, "publish", "page", "  \n"),
			page(8, "trash", "page", "templates/trashed.php"),
			page(9, "auto-draft", "page", "templates/auto.php"),
			page(10, "publish", "post", "templates/post.php"),
			page(11, "publish", "page", "Landing Page.php"),
			page(12, "pending", "page", "page-lp.php", "templates/second.php"),
			page(13, "publish", "page", " default "),
			page(14, "publish", "page", "Default"),
			page(15, "publish", "page"),
			page(16, "publish", "works", "templates/works.php"),
			page(17, "future", "page", "templates/ü.php"),
		)
		s, imp := proposeFrom(t, in, nil, nil)
		want := map[string]string{
			"templates/full-width.php": "full-width", "page-lp.php": "page-lp", "Landing Page.php": "", "Default": "Default",
			"templates/ü.php": "",
		}
		if !reflect.DeepEqual(s.PageTemplates, want) {
			t.Errorf("PageTemplates = %#v, want %#v", s.PageTemplates, want)
		}
		sameStrings(t, "the notes", pageTemplateNotes(imp.Report), []string{
			`review: the pages use 5 page templates of WordPress: "templates/full-width.php" (3 times), "page-lp.php" (2 times), "Default" (1 time), ` +
				`"Landing Page.php" (1 time), "templates/ü.php" (1 time)` + tail,
		})
		for _, e := range imp.Report.Notes() {
			if strings.HasPrefix(e.Message, "the pages use") && (e.Source.Record != recordChannel || e.Target != (Target{})) {
				t.Errorf("the note %+v is not about the channel, with no place in the settings", e)
			}
		}
	})
	t.Run("one template", func(t *testing.T) {
		s, imp := proposeFrom(t, bodiesWXR(page(1, "publish", "page", "tpl-a.php")), nil, nil)
		if want := map[string]string{"tpl-a.php": "tpl-a"}; !reflect.DeepEqual(s.PageTemplates, want) {
			t.Errorf("PageTemplates = %#v, want %#v", s.PageTemplates, want)
		}
		sameStrings(t, "the notes", pageTemplateNotes(imp.Report), []string{
			`review: the pages use 1 page template of WordPress: "tpl-a.php" (1 time)` + tail,
		})
	})
	t.Run("the names that are counted most are first, and then by name", func(t *testing.T) {
		in := bodiesWXR(
			page(1, "publish", "page", "b.php"), page(2, "publish", "page", "a.php"),
			page(3, "publish", "page", "c.php"), page(4, "publish", "page", "c.php"),
		)
		_, imp := proposeFrom(t, in, nil, nil)
		sameStrings(t, "the notes", pageTemplateNotes(imp.Report), []string{
			`review: the pages use 3 page templates of WordPress: "c.php" (2 times), "a.php" (1 time), "b.php" (1 time)` + tail,
		})
	})
	t.Run("no template", func(t *testing.T) {
		in := bodiesWXR(page(1, "publish", "page"), page(2, "publish", "page", "default"), page(3, "trash", "page", "x.php"),
			page(4, "publish", "post", "y.php"))
		s, imp := proposeFrom(t, in, nil, nil)
		if s.PageTemplates == nil || len(s.PageTemplates) != 0 {
			t.Errorf("PageTemplates = %#v, want an empty map that is not nil", s.PageTemplates)
		}
		if got := pageTemplateNotes(imp.Report); len(got) != 0 {
			t.Errorf("the notes are %q, want none", got)
		}
		_, imp = proposeFrom(t, siteWXR("https://example.com", "ja"), nil, nil)
		if got := pageTemplateNotes(imp.Report); len(got) != 0 {
			t.Errorf("the notes of a site without pages are %q, want none", got)
		}
	})
	t.Run("the proposal is written and read back", func(t *testing.T) {
		s, _ := proposeFrom(t, bodiesWXR(page(1, "publish", "page", "templates/full-width.php"), page(2, "publish", "page", "A B.php")), nil, nil)
		var b bytes.Buffer
		if err := s.WriteJSON(&b); err != nil {
			t.Fatal(err)
		}
		if want := `  "pageTemplates": {
    "A B.php": "",
    "templates/full-width.php": "full-width"
  },
`; !strings.Contains(b.String(), want) {
			t.Errorf("the file is\n%s\nwant the page templates\n%s", b.String(), want)
		}
		back, err := ReadSettings("settings.json", b.Bytes())
		if err != nil || !reflect.DeepEqual(back, s) {
			t.Errorf("ReadSettings = %+v, %v, want %+v", back, err, s)
		}
	})
}

// fieldProposals lists the notes of the report about the custom fields of the items, as "kind: message", which are at the
// channel and have no place in the settings.
func fieldProposals(t *testing.T, rep *Report) []string {
	t.Helper()
	var out []string
	for _, e := range rep.Notes() {
		if strings.HasPrefix(e.Message, "the items of the post type") {
			if e.Source.Record != recordChannel || e.Target != (Target{}) {
				t.Errorf("the note %+v is not about the channel, with no place in the settings", e)
			}
			out = append(out, string(e.Kind)+": "+e.Message)
		}
	}
	return out
}

func TestProposeFields(t *testing.T) {
	defs := fieldsDefs(t)
	item := func(id int, typ, status string, kv ...string) bodyXML {
		return bodyXML{id: id, typ: typ, status: status, meta: metas(kv...)}
	}
	proposal := func(typ string, n int, list string) string {
		if n == 1 {
			return fmt.Sprintf("review: the items of the post type %[1]s have 1 custom field: %[2]s; fields.%[1]s maps it to a field of %[1]s in the schema file", typ, list)
		}
		return fmt.Sprintf("review: the items of the post type %[1]s have %[2]d custom fields: %[3]s; fields.%[1]s maps them to the fields of %[1]s in the schema file",
			typ, n, list)
	}
	t.Run("the keys of the items of each type", func(t *testing.T) {
		in := bodiesWXR(
			item(1, "works", "", "client", "A", "memo", "B", "year", "1", "note", "n"),
			item(2, "works", "draft", "client", "A2", "note", " \n", "extra", "e"),
			item(3, "works", "private", "client", "A3", "_edit_lock", "x", "rank_math_title", "x", "ssp_meta_x", "x", "blank", "", "rank_mathx", "x", "ssp_metax", "x"),
			item(4, "post", "", "subtitle", "s", "extra2", "x"),
			item(5, "page", "", "pg", "x"),
			item(6, "product", "", "prod", "x"),
			item(7, "works", "trash", "trashed", "x"),
			item(8, "works", "auto-draft", "auto", "x"),
			item(9, "post", "", "extra2", "y", "extra2", "z"),
		)
		s, imp := proposeFrom(t, in, nil, defs)
		want := map[string]map[string]string{
			"works": {"client": "client", "memo": "memo", "year": "year", "note": "", "extra": "", "rank_mathx": "", "ssp_metax": ""},
			"post":  {"subtitle": "subtitle", "extra2": ""},
			"page":  {"pg": ""},
		}
		if !reflect.DeepEqual(s.Fields, want) {
			t.Errorf("Fields = %v, want %v", s.Fields, want)
		}
		sameSet(t, "the notes", fieldProposals(t, imp.Report), []string{
			proposal("works", 7, `"client" (3 items), "extra" (1 item), "memo" (1 item), "note" (1 item), "rank_mathx" (1 item), "ssp_metax" (1 item), "year" (1 item)`),
			proposal("post", 2, `"extra2" (2 items), "subtitle" (1 item)`),
			proposal("page", 1, `"pg" (1 item)`),
		})
	})
	t.Run("the keys of the rows of a list are not counted", func(t *testing.T) {
		in := bodiesWXR(item(1, "works", "",
			"items", "2", "items_0_title", "A", "items_1_title", "B", "items_00_x", "c", "orphan_0_x", "d", "a_0_b", "e", "a_0_b_1_c", "f",
			"blankp", " ", "blankp_0_x", "v", "x_0", "y", "items_0", "z", "n_1_", "w"))
		s, _ := proposeFrom(t, in, nil, defs)
		want := map[string]string{"items": "items", "items_00_x": "", "orphan_0_x": "", "a_0_b": "", "x_0": "", "items_0": "", "n_1_": ""}
		if !reflect.DeepEqual(s.Fields["works"], want) {
			t.Errorf("Fields = %v, want %v", s.Fields["works"], want)
		}
	})
	t.Run("the keys that a group or a list of the type is read from are not counted", func(t *testing.T) {
		in := bodiesWXR(
			item(1, "works", "",
				"address", " ", "address_city", "Tokyo", "address_geo_lat", "35.6", "address_country", "JP", "address_geo", "g", "addressx_city", "x",
				"items_0_title", "A", "items_0_parts", "1", "items_0_parts_0_name", "x", "items_0_unknown", "u", "itemsx_0_title", "B", "items_00_title", "C"),
			// The type post has no such group and no such list.
			item(2, "post", "", "address_city", "Osaka", "items_0_title", "D"),
		)
		s, imp := proposeFrom(t, in, nil, defs)
		want := map[string]map[string]string{
			"works": {"address_country": "", "address_geo": "", "addressx_city": "", "itemsx_0_title": "", "items_00_title": ""},
			"post":  {"address_city": "", "items_0_title": ""},
		}
		if !reflect.DeepEqual(s.Fields, want) {
			t.Errorf("Fields = %v, want %v", s.Fields, want)
		}
		sameSet(t, "the notes", fieldProposals(t, imp.Report), []string{
			proposal("works", 5, `"address_country" (1 item), "address_geo" (1 item), "addressx_city" (1 item), "items_00_title" (1 item), "itemsx_0_title" (1 item)`),
			proposal("post", 2, `"address_city" (1 item), "items_0_title" (1 item)`),
		})
		// An item that has only such keys has no custom field to map.
		s, imp = proposeFrom(t, bodiesWXR(item(1, "works", "", "address_city", "Tokyo", "items_0_title", "A")), nil, defs)
		if len(s.Fields) != 0 || len(fieldProposals(t, imp.Report)) != 0 {
			t.Errorf("Fields = %v with the notes %q, want none", s.Fields, fieldProposals(t, imp.Report))
		}
	})
	t.Run("the keys of the SEO plugin are not counted", func(t *testing.T) {
		// Yoast SEO is the plugin of most items, so redirect, which The SEO Framework keeps, is a custom field.
		in := bodiesWXR(
			item(1, "works", "", "_yoast_wpseo_title", "a"), item(2, "works", "", "_yoast_wpseo_title", "b"), item(3, "works", "", "_yoast_wpseo_title", "c"),
			item(4, "works", "", "redirect", "x", "exclude_local_search", "1"),
		)
		s, _ := proposeFrom(t, in, nil, defs)
		if want := map[string]string{"redirect": "redirect", "exclude_local_search": ""}; s.SEO.Plugin != "yoast" || !reflect.DeepEqual(s.Fields["works"], want) {
			t.Errorf("the plugin is %q and Fields %v, want yoast and %v", s.SEO.Plugin, s.Fields["works"], want)
		}
		// The SEO Framework is the plugin of the items, so its keys are not.
		in = bodiesWXR(
			item(1, "works", "", "_genesis_title", "a", "redirect", "x", "exclude_local_search", "1", "exclude_from_archive", "1", "foo", "y"),
			item(2, "works", "", "_genesis_title", "b", "_open_graph_title", "c"),
		)
		s, imp := proposeFrom(t, in, nil, defs)
		if want := map[string]string{"foo": ""}; s.SEO.Plugin != "tsf" || !reflect.DeepEqual(s.Fields["works"], want) {
			t.Errorf("the plugin is %q and Fields %v, want tsf and %v", s.SEO.Plugin, s.Fields["works"], want)
		}
		sameStrings(t, "the notes", fieldProposals(t, imp.Report), []string{
			`review: the items of the post type works have 1 custom field: "foo" (1 item); fields.works maps it to a field of works in the schema file`,
		})
	})
	t.Run("no custom fields", func(t *testing.T) {
		in := bodiesWXR(item(1, "works", "", "_edit_lock", "x", "blank", " "), item(2, "post", ""), item(3, "works", "trash", "k", "v"))
		s, imp := proposeFrom(t, in, nil, defs)
		if s.Fields == nil || len(s.Fields) != 0 {
			t.Errorf("Fields = %#v, want an empty map that is not nil", s.Fields)
		}
		if got := fieldProposals(t, imp.Report); len(got) != 0 {
			t.Errorf("the notes are %q, want none", got)
		}
		_, imp = proposeFrom(t, siteWXR("https://example.com", "ja"), nil, defs)
		if got := fieldProposals(t, imp.Report); len(got) != 0 {
			t.Errorf("the notes of a site without items are %q, want none", got)
		}
	})
	t.Run("more than ten keys", func(t *testing.T) {
		var kv []string
		for i := 1; i <= 13; i++ {
			kv = append(kv, fmt.Sprintf("k%02d", i), "x")
		}
		in := bodiesWXR(item(1, "works", "", kv...), item(2, "works", "", "k13", "x", "k12", "x", "k12", "y"))
		_, imp := proposeFrom(t, in, nil, defs)
		sameStrings(t, "the notes", fieldProposals(t, imp.Report), []string{proposal("works", 13,
			`"k12" (2 items), "k13" (2 items), "k01" (1 item), "k02" (1 item), "k03" (1 item), "k04" (1 item), "k05" (1 item), "k06" (1 item), "k07" (1 item), "k08" (1 item), and 3 more`)})
	})
	t.Run("a type that the schema file does not define", func(t *testing.T) {
		// The fields of post and page are those of the schema file if it has them, and none otherwise.
		in := bodiesWXR(item(1, "post", "", "subtitle", "s", "other", "o"), item(2, "works", "", "client", "c"))
		s, _ := proposeFrom(t, in, nil, nil)
		if want := map[string]map[string]string{"post": {"subtitle": "", "other": ""}}; !reflect.DeepEqual(s.Fields, want) {
			t.Errorf("Fields = %v, want %v", s.Fields, want)
		}
	})
	t.Run("the proposal is written and read back", func(t *testing.T) {
		s, _ := proposeFrom(t, bodiesWXR(item(1, "works", "", "client", "A", "a/b", "x", "a~b", "y")), nil, defs)
		var b bytes.Buffer
		if err := s.WriteJSON(&b); err != nil {
			t.Fatal(err)
		}
		if want := "  \"fields\": {\n    \"works\": {\n      \"a/b\": \"\",\n      \"a~b\": \"\",\n      \"client\": \"client\"\n    }\n  },\n"; !strings.Contains(b.String(), want) {
			t.Errorf("the file is\n%s\nwant the fields\n%s", b.String(), want)
		}
		back, err := ReadSettings("settings.json", b.Bytes())
		if err != nil || !reflect.DeepEqual(back, s) {
			t.Errorf("ReadSettings = %+v, %v, want %+v", back, err, s)
		}
	})
}

// seoNotes lists the notes of the report about the SEO plugin, as "kind: message", with " -> file#pointer" if there is a
// place.
func seoNotes(rep *Report) []string {
	var out []string
	for _, e := range rep.Notes() {
		if strings.HasPrefix(e.Message, "the items have the SEO settings") || strings.HasPrefix(e.Message, "All in One SEO keeps") {
			line := string(e.Kind) + ": " + e.Message
			if e.Target != (Target{}) {
				line += " -> " + e.Target.File + "#" + e.Target.Pointer
			}
			if e.Source.Record != recordChannel {
				line += " (not at the channel)"
			}
			out = append(out, line)
		}
	}
	return out
}

func TestProposeSEO(t *testing.T) {
	const tail = ": its titles, descriptions, canonical URLs, noindex and images for sharing are imported; the defaults of the plugin " +
		"for the site and for each post type are options of WordPress, which the WXR does not have"
	const aioseoTable = "review: All in One SEO keeps the canonical URL, noindex and the image for sharing in its own table, " +
		"which the WXR does not have; only its titles and descriptions are imported"
	item := func(id int, status, typ string, meta ...string) bodyXML {
		x := bodyXML{id: id, typ: typ, status: status}
		for i := 0; i+1 < len(meta); i += 2 {
			x.meta = append(x.meta, [2]string{meta[i], meta[i+1]})
		}
		return x
	}
	yoast := func(id int) bodyXML { return item(id, "publish", "post", "_yoast_wpseo_title", "A title") }
	rankmath := func(id int) bodyXML { return item(id, "publish", "post", "rank_math_description", "A description") }
	seopress := func(id int) bodyXML { return item(id, "publish", "page", "_seopress_titles_title", "A title") }
	tsf := func(id int) bodyXML { return item(id, "draft", "post", "_genesis_description", "A description") }
	ssp := func(id int) bodyXML { return item(id, "publish", "post", "ssp_meta_title", "A title") }
	aioseo := func(id int) bodyXML { return item(id, "publish", "post", "_aioseo_title", "A title") }
	build := func(groups ...[]bodyXML) string {
		var all []bodyXML
		for _, g := range groups {
			all = append(all, g...)
		}
		return bodiesWXR(all...)
	}
	many := func(n, first int, f func(int) bodyXML) []bodyXML {
		var out []bodyXML
		for i := range n {
			out = append(out, f(first+i))
		}
		return out
	}

	for _, tt := range []struct {
		name   string
		in     string
		plugin string
		want   []string
	}{
		{
			name: "the plugin that most items have, and the others that are there", in: build(many(3, 1, yoast), many(1, 10, rankmath)), plugin: "yoast",
			want: []string{`review: the items have the SEO settings of Yoast SEO (3 items) and Rank Math (1 item); seo.plugin is "yoast"` + tail},
		},
		{
			name: "the plugin with more items is taken, wherever it is in the WXR", in: build(many(1, 1, yoast), many(2, 10, rankmath)), plugin: "rankmath",
			want: []string{`review: the items have the SEO settings of Rank Math (2 items) and Yoast SEO (1 item); seo.plugin is "rankmath"` + tail},
		},
		{
			name: "one plugin", in: build(many(1, 1, seopress)), plugin: "seopress",
			want: []string{`review: the items have the SEO settings of SEOPress (1 item); seo.plugin is "seopress"` + tail},
		},
		{
			name: "as many items: the first in the table, which lists them in its order", in: build(many(2, 1, tsf), many(2, 10, seopress), many(2, 20, yoast)),
			plugin: "yoast",
			want:   []string{`review: the items have the SEO settings of Yoast SEO (2 items), SEOPress (2 items) and The SEO Framework (2 items); seo.plugin is "yoast"` + tail},
		},
		{
			name: "three plugins by their numbers", in: build(many(2, 1, ssp), many(3, 10, rankmath), many(2, 20, tsf), many(1, 30, aioseo)), plugin: "rankmath",
			want: []string{`review: the items have the SEO settings of Rank Math (3 items), The SEO Framework (2 items), SEO SIMPLE PACK (2 items) and All in One SEO (1 item); seo.plugin is "rankmath"` + tail},
		},
		{
			name: "four plugins at last", in: build(many(1, 1, yoast), many(1, 10, rankmath), many(1, 20, seopress), many(1, 30, tsf), many(1, 40, ssp), many(1, 50, aioseo)),
			plugin: "yoast",
			want: []string{`review: the items have the SEO settings of Yoast SEO (1 item), Rank Math (1 item), SEOPress (1 item), The SEO Framework (1 item), ` +
				`SEO SIMPLE PACK (1 item) and All in One SEO (1 item); seo.plugin is "yoast"` + tail},
		},
		{
			name: "All in One SEO has a second note", in: build(many(2, 1, aioseo), many(1, 10, yoast)), plugin: "aioseo",
			want: []string{
				`review: the items have the SEO settings of All in One SEO (2 items) and Yoast SEO (1 item); seo.plugin is "aioseo"` + tail,
				aioseoTable,
			},
		},
		{
			name: "All in One SEO that is not the one taken has none", in: build(many(1, 1, aioseo), many(2, 10, yoast)), plugin: "yoast",
			want: []string{`review: the items have the SEO settings of Yoast SEO (2 items) and All in One SEO (1 item); seo.plugin is "yoast"` + tail},
		},
		{
			name: "the items that are not imported are not counted",
			in: build(
				[]bodyXML{
					item(1, "publish", "post", "_yoast_wpseo_title", "A title"),
					item(2, "trash", "post", "rank_math_title", "In the trash"),
					item(3, "trash", "page", "rank_math_title", "In the trash"),
					item(4, "auto-draft", "post", "rank_math_title", "Automatic"),
					item(5, "publish", "product", "rank_math_title", "A type that the site does not have"),
					item(6, "inherit", "attachment", "rank_math_title", "An attachment"),
					item(7, "publish", "wp_block", "rank_math_title", "A reusable block"),
				}),
			plugin: "yoast",
			want:   []string{`review: the items have the SEO settings of Yoast SEO (1 item); seo.plugin is "yoast"` + tail},
		},
		{
			name: "an item that has the settings of two plugins counts for both",
			in: build([]bodyXML{
				item(1, "publish", "post", "_yoast_wpseo_title", "A", "rank_math_title", "B"),
				item(2, "publish", "post", "_yoast_wpseo_title", "A", "rank_math_title", "B", "ssp_meta_title", "C"),
				item(3, "publish", "post", "rank_math_title", "B"),
			}),
			plugin: "rankmath",
			want:   []string{`review: the items have the SEO settings of Rank Math (3 items), Yoast SEO (2 items) and SEO SIMPLE PACK (1 item); seo.plugin is "rankmath"` + tail},
		},
		{
			name: "a draft, a private and a scheduled item are counted",
			in: build([]bodyXML{
				item(1, "draft", "post", "ssp_meta_title", "A"), item(2, "private", "post", "ssp_meta_title", "B"),
				item(3, "future", "page", "ssp_meta_title", "C"), item(4, "pending", "post", "ssp_meta_title", "D"),
				item(5, "publish", "post", "_yoast_wpseo_title", "A title"),
			}),
			plugin: "ssp",
			want:   []string{`review: the items have the SEO settings of SEO SIMPLE PACK (4 items) and Yoast SEO (1 item); seo.plugin is "ssp"` + tail},
		},
		{
			name: "a custom type that the schema file has",
			in: build([]bodyXML{item(1, "publish", "works", "_aioseo_description", "A description"), item(2, "publish", "post", "rank_math_title", "A title")},
				[]bodyXML{item(3, "publish", "works", "rank_math_title", "Another")}),
			plugin: "rankmath",
			want:   []string{`review: the items have the SEO settings of Rank Math (2 items) and All in One SEO (1 item); seo.plugin is "rankmath"` + tail},
		},
		{
			name: "a postmeta that is only recorded counts, and one that is read counts for each of its keys once",
			in: build([]bodyXML{
				item(1, "publish", "post", "_yoast_wpseo_opengraph-title", "Shared"),
				item(2, "publish", "post", "_yoast_wpseo_title", "A", "_yoast_wpseo_metadesc", "B", "_yoast_wpseo_canonical", "https://example.org/"),
				item(3, "publish", "post", "rank_math_breadcrumb_title", "Crumb"),
			}),
			plugin: "yoast",
			want:   []string{`review: the items have the SEO settings of Yoast SEO (2 items) and Rank Math (1 item); seo.plugin is "yoast"` + tail},
		},
		{
			// redirect and the like are custom fields on a site without The SEO Framework: they do not tell that it was there.
			name: "the keys of The SEO Framework that are plain words tell nothing",
			in: build([]bodyXML{
				item(1, "publish", "post", "redirect", "https://example.org/"), item(2, "publish", "post", "exclude_local_search", "1"),
				item(3, "publish", "post", "exclude_from_archive", "1"),
			}),
		},
		{
			name: "the keys of The SEO Framework that are plain words are not counted with its others",
			in: build([]bodyXML{
				item(1, "publish", "post", "redirect", "https://example.org/"), item(2, "publish", "post", "redirect", "https://example.org/"),
				item(3, "publish", "post", "_genesis_title", "A title", "redirect", "https://example.org/"),
				item(4, "publish", "post", "_yoast_wpseo_title", "A"), item(5, "publish", "post", "_yoast_wpseo_title", "B"),
			}),
			plugin: "yoast",
			want:   []string{`review: the items have the SEO settings of Yoast SEO (2 items) and The SEO Framework (1 item); seo.plugin is "yoast"` + tail},
		},
		{
			// Without it, a site that wrote no SEO settings by hand would lose the primary categories from its addresses.
			name: "the primary category of Yoast SEO alone tells that the site had it",
			in: build([]bodyXML{
				item(1, "publish", "post", "_yoast_wpseo_primary_category", "4"), item(2, "publish", "post"),
				item(3, "publish", "post", "_yoast_wpseo_primary_category", ""),
			}),
			plugin: "yoast",
			want:   []string{`review: the items have the SEO settings of Yoast SEO (1 item); seo.plugin is "yoast"` + tail},
		},
		{
			name: "values that are empty, white space or only in a later postmeta do not count",
			in: build([]bodyXML{
				item(1, "publish", "post", "_yoast_wpseo_title", ""),
				item(2, "publish", "post", "_yoast_wpseo_title", " \t\n "),
				item(3, "publish", "post", "_yoast_wpseo_title", "", "_yoast_wpseo_title", "A later one"),
				item(4, "publish", "post", "_yoast_wpseo_focuskw", "keyword", "_yoast_wpseo_linkdex", "30"),
				item(5, "publish", "post", "rank_math_advanced_robots", "a:1:{s:6:\"max-snippet\";i:-1;}", "rank_math_focus_keyword", "x"),
				item(6, "publish", "post", "Yoast_wpseo_title", "wrong case"),
			}),
			plugin: "", want: nil,
		},
		{name: "no postmeta of a plugin", in: build([]bodyXML{item(1, "publish", "post")}), plugin: "", want: nil},
		{name: "no items", in: siteWXR("https://example.com", "ja"), plugin: "", want: nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			defs := &content.Site{Types: []content.TypeDef{{Name: "works", Label: "Works", Body: true}}}
			s, imp := proposeFrom(t, tt.in, nil, defs)
			if s.SEO.Plugin != tt.plugin {
				t.Errorf("SEO.Plugin = %q, want %q", s.SEO.Plugin, tt.plugin)
			}
			sameSet(t, "the notes", seoNotes(imp.Report), tt.want)
		})
	}

	t.Run("every key of a plugin that is not a plain word counts, one item for each", func(t *testing.T) {
		var plain []string
		for _, p := range seoPlugins {
			var items []bodyXML
			n := 0
			for i, k := range p.keys() {
				items = append(items, item(i+1, "publish", "post", k, "x"))
				if (keyRules{}).custom(k) {
					plain = append(plain, p.name+" "+k)
				} else {
					n++
				}
			}
			s, imp := proposeFrom(t, bodiesWXR(items...), nil, nil)
			if s.SEO.Plugin != p.name {
				t.Errorf("the plugin of the items with the keys of %s is %q", p.name, s.SEO.Plugin)
			}
			want := fmt.Sprintf(`review: the items have the SEO settings of %s (%d items); seo.plugin is %q`, p.label, n, p.name)
			if got := seoNotes(imp.Report); !slices.ContainsFunc(got, func(l string) bool { return strings.HasPrefix(l, want) }) {
				t.Errorf("the notes about %s are %q, want one that starts with %q", p.name, got, want)
			}
		}
		if want := []string{"tsf redirect", "tsf exclude_local_search", "tsf exclude_from_archive"}; !slices.Equal(plain, want) {
			t.Errorf("the keys that are plain words are %q, want %q", plain, want)
		}
	})
	t.Run("the proposal is written and read back", func(t *testing.T) {
		s, _ := proposeFrom(t, build(many(1, 1, rankmath)), nil, nil)
		var b bytes.Buffer
		if err := s.WriteJSON(&b); err != nil {
			t.Fatal(err)
		}
		if want := "  \"seo\": {\n    \"plugin\": \"rankmath\"\n  },\n"; !strings.Contains(b.String(), want) {
			t.Errorf("the file is\n%s\nwant the SEO settings\n%s", b.String(), want)
		}
		back, err := ReadSettings("settings.json", b.Bytes())
		if err != nil || !reflect.DeepEqual(back, s) {
			t.Errorf("ReadSettings = %+v, %v, want %+v", back, err, s)
		}
	})
	t.Run("the proposal is the same each time", func(t *testing.T) {
		in := build(many(2, 1, ssp), many(2, 10, yoast))
		first, imp := proposeFrom(t, in, nil, nil)
		want := seoNotes(imp.Report)
		for range 20 {
			again, imp := proposeFrom(t, in, nil, nil)
			if again.SEO != first.SEO {
				t.Fatalf("SEO = %+v, want %+v", again.SEO, first.SEO)
			}
			sameStrings(t, "the notes", seoNotes(imp.Report), want)
		}
	})
}

func TestProposeEmptyBlockNames(t *testing.T) {
	// The proposal has every map of the names, empty, and allowHtml false, so that the file shows what can be corrected.
	s, _ := proposeFrom(t, siteWXR("https://example.com", "ja"), nil, nil)
	if !reflect.DeepEqual(s.Blocks, emptyBlockSettings()) {
		t.Errorf("the proposal has the blocks %+v, want empty maps", s.Blocks)
	}
	for name, m := range map[string]map[string]string{
		"color": s.Blocks.Presets.Color, "gradient": s.Blocks.Presets.Gradient, "fontSize": s.Blocks.Presets.FontSize,
		"fontFamily": s.Blocks.Presets.FontFamily, "spacing": s.Blocks.Presets.Spacing, "variants": s.Blocks.Variants,
		"marks": s.Blocks.Marks, "imageSizes": s.Blocks.ImageSizes,
	} {
		if m == nil || len(m) != 0 {
			t.Errorf("the names of %s are %#v, want an empty map that is not nil", name, m)
		}
	}
	if s.Site.AllowHTML {
		t.Error("the proposal has allowHtml true")
	}
}

func TestSameAddress(t *testing.T) {
	for _, tt := range []struct {
		a, b string
		want bool
	}{
		{"https://example.com", "https://example.com", true},
		{"https://example.com", "https://example.com/", true},
		{"https://Example.com", "http://example.COM", true},
		{" https://example.com ", "https://example.com", true},
		{"https://example.com/blog", "https://example.com/blog/", true},
		{"https://example.com/a%20b", "https://example.com/a b", true},
		{"https://example.com/blog", "https://example.com", false},
		{"https://example.com/blog", "https://example.com/Blog", false},
		{"https://example.com", "https://example.net", false},
		{"https://example.com", "https://www.example.com", false},
		{"https://user@example.com", "https://example.com", true},
		{"example.com", "example.com/", true},
		{"example.com", "https://example.com", false},
		{"", "", true},
		{"", "https://example.com", false},
		{"%zz", "%zz", true},
	} {
		if got := sameAddress(tt.a, tt.b); got != tt.want {
			t.Errorf("sameAddress(%q, %q) = %v, want %v", tt.a, tt.b, got, tt.want)
		}
		if got := sameAddress(tt.b, tt.a); got != tt.want {
			t.Errorf("sameAddress(%q, %q) = %v, want %v", tt.b, tt.a, got, tt.want)
		}
	}
}

// proposeSite proposes the settings of the site w, with its REST API, for the schema file defs.
func proposeSite(t *testing.T, w *wpSite, defs *content.Site) (*Settings, *Import) {
	t.Helper()
	imp := New("site.xml", w.export(), NewReport(Info{File: "site.xml"}))
	imp.REST, imp.RESTFile = w.snapshot(), "rest.json"
	s, err := imp.ProposeSettings(defs)
	if err != nil {
		t.Fatalf("ProposeSettings = %v", err)
	}
	return s, imp
}

func TestProposeDefaultCategory(t *testing.T) {
	site := func(structure string) *wpSite {
		w := baseSite()
		w.structure = structure
		return w
	}
	japanese := func() *wpSite {
		w := site("/%category%/%postname%/")
		w.terms[0].slug = "%e6%97%a5%e6%9c%ac" // the default category, which has the post without a category
		return w
	}
	invalid := func() *wpSite {
		w := site("/%category%/%postname%/")
		w.terms[0].slug = "%c3%28"
		return w
	}
	for _, tt := range []struct {
		name string
		w    *wpSite
		want string
	}{
		{"the slug in the links", site("/%category%/%postname%/"), "uncategorized"},
		{"decoded", japanese(), "日本"},
		{"as written if it cannot be decoded", invalid(), "%c3%28"},
		{"no category in the structure", site("/%year%/%postname%/"), ""},
		{"plain permalinks", site(""), ""},
	} {
		s, _ := proposeSite(t, tt.w, permDefs())
		if s.DefaultCategory != tt.want {
			t.Errorf("%s: DefaultCategory = %q, want %q", tt.name, s.DefaultCategory, tt.want)
		}
	}
}

// TestProposedRulesMakeASite checks that the rules that a site of each kind of permalinks gives are those that the
// guess of the permalinks found, and that the site settings accept them together, with the definitions of the developer.
func TestProposedRulesMakeASite(t *testing.T) {
	for _, structure := range []string{
		"", "/%year%/%monthnum%/%day%/%postname%/", "/%year%/%monthnum%/%postname%/", "/archives/%post_id%", "/%postname%/",
		"/%category%/%postname%.html", "/index.php/%year%/%postname%/", "/blog/%year%/%post_id%/",
	} {
		w := baseSite()
		w.structure = structure
		w.catBase, w.tagBase = "topics", "labels"
		defs := permDefs()
		s, imp := proposeSite(t, w, defs)

		pl, _ := w.guess(t, defs, true)
		want := URLSettings{
			Post: pl.Post.Rule, Page: pl.Page.Rule, Author: pl.Author.Rule,
			Taxonomies: map[string]string{"category": pl.Taxonomies["category"].Rule, "tag": pl.Taxonomies["tag"].Rule},
			Types:      map[string]TypeURLs{"works": {URL: pl.Types["works"].Rule, Archive: pl.Types["works"].Archive}},
		}
		if !reflect.DeepEqual(s.URLs, want) {
			t.Errorf("structure %q: the URL rules are %+v, want %+v", structure, s.URLs, want)
		}

		// The settings that the person enters complete them, and the site settings accept everything.
		s.Site.Language, s.Site.FrontPage = "en", 0
		s.Site.TimeZone, s.Site.URL = "UTC", "https://example.com"
		site, err := imp.Site(s, defs)
		if err != nil {
			t.Errorf("structure %q: Site = %v", structure, err)
			continue
		}
		schema, err := site.MarshalSchema()
		if err != nil {
			t.Errorf("structure %q: MarshalSchema = %v", structure, err)
			continue
		}
		read := new(content.Site)
		if err := read.UnmarshalSchema(schema); err != nil {
			t.Errorf("structure %q: the schema file %q is not read: %v", structure, schema, err)
			continue
		}
		if !reflect.DeepEqual(read.Types, site.Types) {
			t.Errorf("structure %q: the schema file reads as the types %+v, want %+v", structure, read.Types, site.Types)
		}
	}
}
