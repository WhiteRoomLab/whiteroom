package wpimport

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
)

// plRedirects imports the items of the Polylang WXR as the commands do, and makes the redirects. It returns the lines that
// Redirects added to the report.
func plRedirects(t *testing.T, s *Settings, terms []string, items ...wxrEntry) (*Import, *content.Site, []content.Redirect, []string) {
	t.Helper()
	imp, site := plPlan(t, s, nil, terms, items...)
	made, err := imp.Terms(site)
	if err != nil {
		t.Fatalf("Terms = %v", err)
	}
	authors, err := imp.Authors(site)
	if err != nil {
		t.Fatalf("Authors = %v", err)
	}
	if _, err := collectEntries(context.Background(), imp, s, site); err != nil {
		t.Fatalf("Entries = %v", err)
	}
	before := make(map[Entry]bool)
	for _, e := range imp.Report.Entries() {
		before[e] = true
	}
	redirects, err := imp.Redirects(site, RedirectOptions{Terms: made, Authors: authors})
	if err != nil {
		t.Fatalf("Redirects = %v", err)
	}
	var lines []string
	for _, e := range imp.Report.Entries() {
		if before[e] {
			continue
		}
		line := string(e.Kind) + ": " + e.Message
		lines = append(lines, line)
		if strings.Contains(line, "@") {
			t.Errorf("the record has an @: %s", line)
		}
	}
	for _, rd := range redirects {
		if err := rd.Validate(site, imp.Ref); err != nil {
			t.Errorf("redirect %+v: Validate: %v", rd, err)
		}
	}
	return imp, site, redirects, lines
}

// plRelink gives the items the links of the permalink structure /{slug}/ after the base of their languages, which are full
// URLs without a "/" at their end; an item with no language has the base of "".
func plRelink(items []wxrEntry, bases map[string]string) []wxrEntry {
	out := slices.Clone(items)
	for i := range out {
		lang := ""
		for _, r := range out[i].terms {
			if r.domain == "language" {
				lang = r.nicename
			}
		}
		out[i].link = bases[lang] + "/" + out[i].name + "/"
	}
	return out
}

// plRedirectSettings are the settings of plSample for the redirects: its posts and pages are at /{slug}/ in the languages.
func plRedirectSettings() *Settings {
	s := plSiteSettings()
	s.URLs.Post = "/{slug}/"
	return s
}

// redirectsByFrom returns the targets of the redirects by their froms.
func redirectsByFrom(redirects []content.Redirect) map[string]string {
	out := make(map[string]string)
	for _, r := range redirects {
		out[r.From] = r.To
	}
	return out
}

// plPlain returns the froms of the redirects other than the addresses of the settings Basic and of the languages.
func plPlain(redirects []content.Redirect) []string {
	var out []string
	for _, f := range froms(redirects) {
		if !strings.HasPrefix(f, "/?") {
			out = append(out, f)
		}
	}
	return out
}

func TestPolylangRedirectsSamePath(t *testing.T) {
	// The links of the old site are the paths of the new site: the languages have the same paths, so nothing is redirected but the
	// addresses of the settings Basic and the home of each language in the query.
	terms, items := plSample()
	bases := map[string]string{"": "https://example.com", "en": "https://example.com", "fr": "https://example.com/fr", "de": "https://example.com/de"}
	_, _, redirects, lines := plRedirects(t, plRedirectSettings(), terms, plRelink(items, bases)...)
	if got := plPlain(redirects); got != nil {
		t.Errorf("the redirects from %q, want none", got)
	}
	by := redirectsByFrom(redirects)
	for from, to := range map[string]string{"/?lang=en": "/", "/?lang=fr": "/fr/", "/?lang=de": "/de/"} {
		if by[from] != to {
			t.Errorf("%s goes to %q, want %q", from, by[from], to)
		}
	}
	if len(lines) != 0 {
		t.Errorf("Redirects recorded %q, want nothing", lines)
	}
}

func TestPolylangRedirectsOtherPrefix(t *testing.T) {
	// French had /language/fr/ in the old site and has /fr/ now; the front page of each language is where its home goes.
	terms, items := plSample()
	bases := map[string]string{"": "https://example.com", "en": "https://example.com", "fr": "https://example.com/language/fr", "de": "https://example.com/de"}
	s := plRedirectSettings()
	s.Site.FrontPage = 100
	imp, site, redirects, lines := plRedirects(t, s, terms, plRelink(items, bases)...)
	id := func(post int64) string { return lookupID(t, imp, post) }
	if want := (content.Localized{"en": id(100), "fr": id(101), "de": id(102)}); fmt.Sprint(site.FrontPage) != fmt.Sprint(want) {
		t.Fatalf("the front page is %v, want %v", site.FrontPage, want)
	}
	want := map[string]string{
		"/language/fr/":          id(101), // the language home goes to the front page
		"/language/fr/item-101/": id(101), // the front page of French was at its own link
		"/language/fr/item-111/": id(111),
		"/language/fr/item-201/": id(201),
		"/de/item-102/":          id(102),
		"/item-100/":             id(100), // the front page of English is at /
		"/?lang=en":              id(100),
		"/?lang=fr":              id(101),
		"/?lang=de":              id(102),
	}
	by := redirectsByFrom(redirects)
	for from, to := range want {
		if by[from] != to {
			t.Errorf("%s goes to %q, want %q", from, by[from], to)
		}
	}
	for _, from := range plPlain(redirects) {
		if _, ok := want[from]; !ok {
			t.Errorf("the redirect from %s is not wanted: the paths of the other entries are those of the new site", from)
		}
	}
	// The old home of German and of English is the path of the language now.
	if _, ok := by["/de/"]; ok {
		t.Errorf("/de/ is redirected")
	}
	if len(lines) != 0 {
		t.Errorf("Redirects recorded %q, want nothing", lines)
	}
}

func TestPolylangRedirectsHomeWithoutFrontPage(t *testing.T) {
	// A language with no front page goes to its path.
	terms, items := plSample()
	bases := map[string]string{"": "https://example.com", "en": "https://example.com", "fr": "https://example.com/language/fr", "de": "https://example.com/de"}
	_, _, redirects, _ := plRedirects(t, plRedirectSettings(), terms, plRelink(items, bases)...)
	by := redirectsByFrom(redirects)
	if by["/language/fr/"] != "/fr/" || by["/?lang=fr"] != "/fr/" {
		t.Errorf("the home of French goes to %q and %q, want /fr/", by["/language/fr/"], by["/?lang=fr"])
	}
}

func TestPolylangRedirectsOtherCode(t *testing.T) {
	// The slug pt is the language pt-BR, whose path is /pt-br/.
	terms := []string{plLanguageXML(1, "en", "English", "en_US"), plLanguageXML(2, "pt", "Português", "pt_BR")}
	items := plRelink([]wxrEntry{
		plItem(200, "post", "", "en", ""),
		plItem(201, "post", "", "pt", ""),
	}, map[string]string{"en": "https://example.com", "pt": "https://example.com/pt"})
	s := plRedirectSettings()
	s.Languages = map[string]LanguageSettings{"en": {Code: "en"}, "pt": {Code: "pt-BR", Name: "Título"}}
	imp, site, redirects, lines := plRedirects(t, s, terms, items...)
	if site.LanguagePath("pt-BR") != "/pt-br/" {
		t.Fatalf("the path of pt-BR is %q", site.LanguagePath("pt-BR"))
	}
	by := redirectsByFrom(redirects)
	for from, to := range map[string]string{"/pt/": "/pt-br/", "/?lang=pt": "/pt-br/", "/pt/item-201/": lookupID(t, imp, 201)} {
		if by[from] != to {
			t.Errorf("%s goes to %q, want %q", from, by[from], to)
		}
	}
	if got := plPlain(redirects); !slices.Equal(got, []string{"/pt/", "/pt/item-201/"}) {
		t.Errorf("the redirects from %q", got)
	}
	if len(lines) != 0 {
		t.Errorf("Redirects recorded %q, want nothing", lines)
	}
}

func TestPolylangRedirectsPrefixedDefault(t *testing.T) {
	terms, items := plSample()
	bases := map[string]string{"": "https://example.com", "en": "https://example.com/en", "fr": "https://example.com/fr", "de": "https://example.com/de"}
	t.Run("the new site has the prefix too", func(t *testing.T) {
		s := plRedirectSettings()
		s.Site.PrefixDefaultLanguage = true
		_, _, redirects, lines := plRedirects(t, s, terms, plRelink(items, bases)...)
		// The item of no language is the default one, which has no /en/ in the old site.
		if got := plPlain(redirects); !slices.Equal(got, []string{"/item-300/"}) {
			t.Errorf("the redirects from %q, want the one of the item with no language", got)
		}
		if by := redirectsByFrom(redirects); by["/?lang=en"] != "/en/" {
			t.Errorf("/?lang=en goes to %q, want /en/", by["/?lang=en"])
		}
		if len(lines) != 0 {
			t.Errorf("Redirects recorded %q, want nothing", lines)
		}
	})
	t.Run("the new site has not", func(t *testing.T) {
		imp, _, redirects, _ := plRedirects(t, plRedirectSettings(), terms, plRelink(items, bases)...)
		by := redirectsByFrom(redirects)
		for from, to := range map[string]string{"/en/": "/", "/?lang=en": "/", "/en/item-200/": lookupID(t, imp, 200)} {
			if by[from] != to {
				t.Errorf("%s goes to %q, want %q", from, by[from], to)
			}
		}
		if _, ok := by["/fr/"]; ok {
			t.Errorf("/fr/ is redirected")
		}
	})
}

func TestPolylangRedirectsOtherHost(t *testing.T) {
	// German was at a host of its own: no redirect of its addresses can be made, and it is recorded once.
	terms, items := plSample()
	bases := map[string]string{"": "https://example.com", "en": "https://example.com", "fr": "https://example.com/fr", "de": "https://de.example.com"}
	_, _, redirects, lines := plRedirects(t, plRedirectSettings(), terms, plRelink(items, bases)...)
	by := redirectsByFrom(redirects)
	for from := range by {
		if strings.HasPrefix(from, "/de/") || from == "/?lang=de" {
			t.Errorf("a redirect from %q for the language on its own host", from)
		}
	}
	if by["/?lang=fr"] != "/fr/" || by["/?lang=en"] != "/" {
		t.Errorf("the other languages go to %q and %q", by["/?lang=fr"], by["/?lang=en"])
	}
	if len(lines) != 1 || !strings.HasPrefix(lines[0], `review: the language "de" of Polylang had another host than the home`) ||
		!strings.Contains(lines[0], `link on it: 2)`) || !strings.Contains(lines[0], `"/de/"`) {
		t.Errorf("Redirects recorded %q, want one line about German", lines)
	}
}

func TestPolylangRedirectsOldSlugsHaveThePrefix(t *testing.T) {
	// The old slug of a French post was at the path of French, and not at that of English, which would be another page.
	terms := []string{plLanguageXML(1, "en", "English", "en_US"), plLanguageXML(2, "fr", "Français", "fr_FR")}
	items := plRelink([]wxrEntry{
		plItem(200, "post", "", "en", ""),
		plMeta(plItem(201, "post", "", "fr", ""), "_wp_old_slug", "ancien"),
		plMeta(plItem(202, "post", "", "en", ""), "_wp_old_slug", "old"),
	}, map[string]string{"en": "https://example.com", "fr": "https://example.com/language/fr"})
	s := plRedirectSettings()
	s.Languages = map[string]LanguageSettings{"en": {Code: "en"}, "fr": {Code: "fr", Name: "Titre"}}
	imp, _, redirects, _ := plRedirects(t, s, terms, items...)
	by := redirectsByFrom(redirects)
	if by["/language/fr/ancien/"] != lookupID(t, imp, 201) || by["/old/"] != lookupID(t, imp, 202) {
		t.Errorf("the old slugs go to %q and %q", by["/language/fr/ancien/"], by["/old/"])
	}
	if _, ok := by["/ancien/"]; ok {
		t.Errorf("/ancien/ is redirected")
	}
}

func TestPolylangRedirectsOldSlugsAreBounded(t *testing.T) {
	// An item with many old slugs makes the same number of addresses with the path of its language as without it.
	terms := []string{plLanguageXML(1, "en", "English", "en_US"), plLanguageXML(2, "fr", "Français", "fr_FR")}
	item := plItem(201, "post", "", "fr", "")
	for i := range 5 * maxOldURLs {
		item = plMeta(item, "_wp_old_slug", fmt.Sprintf("old-%d", i))
	}
	items := plRelink([]wxrEntry{plItem(200, "post", "", "en", ""), item},
		map[string]string{"en": "https://example.com", "fr": "https://example.com/language/fr"})
	s := plRedirectSettings()
	s.Languages = map[string]LanguageSettings{"en": {Code: "en"}, "fr": {Code: "fr", Name: "Titre"}}
	_, _, redirects, lines := plRedirects(t, s, terms, items...)
	n := 0
	for _, f := range froms(redirects) {
		if strings.HasPrefix(f, "/language/fr/old-") {
			n++
		}
	}
	if n != maxOldURLs {
		t.Errorf("%d old addresses, want %d", n, maxOldURLs)
	}
	if len(lines) != 1 || !strings.Contains(lines[0], "only the first 100 are made") {
		t.Errorf("Redirects recorded %q", lines)
	}
}

func TestPolylangRedirectsLanguageSwap(t *testing.T) {
	// The home of a language at the path of another one in the old site is not made, as the new site has that path.
	terms := []string{plLanguageXML(1, "en", "English", "en_US"), plLanguageXML(2, "fr", "Français", "fr_FR"), plLanguageXML(3, "de", "Deutsch", "de_DE")}
	items := plRelink([]wxrEntry{
		plItem(200, "post", "", "en", ""),
		plItem(201, "post", "", "fr", ""),
		plItem(202, "post", "", "de", ""),
	}, map[string]string{"en": "https://example.com", "fr": "https://example.com/fr", "de": "https://example.com/de"})
	s := plRedirectSettings()
	// The slug fr is the code de here, and the slug de is the code fr.
	s.Languages = map[string]LanguageSettings{"en": {Code: "en"}, "fr": {Code: "de", Name: "A"}, "de": {Code: "fr", Name: "B"}}
	imp, _, redirects, lines := plRedirects(t, s, terms, items...)
	by := redirectsByFrom(redirects)
	for _, from := range []string{"/fr/", "/de/"} {
		if _, ok := by[from]; ok {
			t.Errorf("%s is redirected", from)
		}
	}
	// The addresses of the entries are made, and the query goes to the language of the slug.
	for from, to := range map[string]string{"/fr/item-201/": lookupID(t, imp, 201), "/de/item-202/": lookupID(t, imp, 202), "/?lang=fr": "/de/", "/?lang=de": "/fr/"} {
		if by[from] != to {
			t.Errorf("%s goes to %q, want %q", from, by[from], to)
		}
	}
	want := []string{
		`skipped: the old address "/de/" is not imported as a redirect: the new site has `,
		`skipped: the old address "/fr/" is not imported as a redirect: the new site has `,
	}
	got := slices.Clone(lines)
	slices.Sort(got)
	if len(got) != 2 || !strings.HasPrefix(got[0], want[0]) || !strings.HasPrefix(got[1], want[1]) {
		t.Errorf("Redirects recorded %q, want %q", lines, want)
	}
}

func TestPolylangRedirectsLinear(t *testing.T) {
	// The redirects of the languages are two for each, whatever the items are.
	terms := []string{plLanguageXML(1, "en", "English", "en_US")}
	s := plRedirectSettings()
	s.Languages = map[string]LanguageSettings{"en": {Code: "en"}}
	var items []wxrEntry
	const n = 60
	bases := map[string]string{"en": "https://example.com"}
	for i := 1; i <= n; i++ {
		slug := fmt.Sprintf("l%d", i)
		terms = append(terms, plLanguageXML(i+1, slug, slug, "en_US"))
		s.Languages[slug] = LanguageSettings{Code: fmt.Sprintf("%c%c", 'a'+i/26, 'a'+i%26), Name: "Name " + slug}
		bases[slug] = "https://example.com/language/" + slug
		items = append(items, plItem(1000+i, "post", "", slug, ""))
	}
	items = append(items, plItem(200, "post", "", "en", ""))
	_, _, redirects, _ := plRedirects(t, s, terms, plRelink(items, bases)...)
	homes := 0
	for _, f := range froms(redirects) {
		if strings.HasPrefix(f, "/language/l") && strings.Count(f, "/") == 3 || strings.HasPrefix(f, "/?lang=") {
			homes++
		}
	}
	if want := 2*n + 1; homes != want {
		t.Errorf("%d addresses of the languages, want %d", homes, want)
	}
}
