package wpimport

import (
	"fmt"
	"strings"
	"testing"
)

// A taxonomy named language is one that a site without Polylang may have: the WXR is of Polylang only if it shows signs of it.
func TestPolylangSigns(t *testing.T) {
	book := func(id int, slug, name string) string {
		return wxrTerm{id: id, taxonomy: "language", slug: slug, name: name}.xml()
	}
	bookItem := func(id int, slug, name string) wxrEntry {
		return wxrEntry{id: id, typ: "post", title: "T", name: fmt.Sprintf("t-%d", id), link: fmt.Sprintf("https://example.com/%d/", id),
			terms: []wxrTermRef{{"language", slug, name}}}
	}
	strs := plStrings([2]string{"Site Title", "Titre"})
	for _, tt := range []struct {
		name  string
		terms []string
		items []wxrEntry
		want  []string
	}{
		{"terms of a taxonomy of books", []string{book(7, "english", "English"), book(8, "japanese", "Japanese")},
			[]wxrEntry{bookItem(10, "english", "English"), bookItem(11, "japanese", "Japanese")}, nil},
		{"terms with language codes as their slugs", []string{book(7, "en", "English books"), book(8, "ja", "Japanese books")},
			[]wxrEntry{bookItem(10, "en", "English books"), bookItem(11, "ja", "Japanese books")}, nil},
		{"a description with a locale", []string{plLanguageXML(7, "en", "English", ""), plLanguageXML(8, "ja", "Japanese", "")}, nil, []string{"en", "ja"}},
		{"a description that is not a Polylang one", []string{plTermXML(7, "language", "en", "English", phpA(phpS("rtl"), phpI(0)))}, nil, nil},
		{"a description that is not serialized", []string{plTermXML(7, "language", "en", "English", "Books in English")}, nil, nil},
		{"a group of terms", []string{book(7, "english", "English"), plTermXML(9, "term_translations", "pll_t", "pll_t", phpA(phpS("english"), phpI(7)))}, nil, []string{"english"}},
		{"a translation of strings", []string{plTermXML(7, "language", "english", "English", "", [2]string{plStringsMetaKey, strs[1]})}, nil, []string{"english"}},
		{"a group of posts of an item", []string{book(7, "english", "English")},
			[]wxrEntry{plItem(1, "post", "https://example.com/a/", "english", "pll_p")}, []string{"english"}},
		{"items of language codes, with no language terms", nil,
			[]wxrEntry{plItem(1, "post", "https://example.com/a/", "en", ""), plItem(2, "post", "https://example.com/fr/b/", "fr", "")}, []string{"en", "fr"}},
		{"items of language codes with a region in lower case, with no language terms", nil,
			[]wxrEntry{plItem(1, "post", "https://example.com/a/", "en", ""), plItem(2, "post", "https://example.com/pt-br/b/", "pt-br", ""),
				plItem(3, "post", "https://example.com/zh-hant-tw/c/", "zh-hant-tw", "")}, []string{"en", "pt-br", "zh-hant-tw"}},
		{"items of languages that are not codes with a dash, with no language terms", nil,
			[]wxrEntry{plItem(1, "post", "https://example.com/a/", "en", ""), plItem(2, "post", "https://example.com/b/", "english-books", "")}, nil},
		{"items of languages that are not codes, with no language terms", nil,
			[]wxrEntry{plItem(1, "post", "https://example.com/a/", "en", ""), plItem(2, "post", "https://example.com/b/", "english", "")}, nil},
		{"items of languages that are not codes, in a group", nil,
			[]wxrEntry{plItem(1, "post", "https://example.com/a/", "english", "pll_p"), plItem(2, "post", "https://example.com/b/", "french", "pll_p")},
			[]string{"english", "french"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := plImport(t, "", tt.terms, tt.items...).index().polylang()
			sameStrings(t, "the languages", languageSlugs(m), tt.want)
			if tt.want == nil && (len(m.notes) != 0 || len(m.groups) != 0 || len(m.postLang) != 0) {
				t.Errorf("a WXR without Polylang has %v, %v, %v", noteTexts(m), m.groups, m.postLang)
			}
		})
	}
}

// The import of a site that has a taxonomy named language is the import of a site of one language.
func TestPolylangSignsAbsentSingleLanguage(t *testing.T) {
	terms := []string{
		wxrTerm{id: 7, taxonomy: "language", slug: "english", name: "English"}.xml(),
		wxrTerm{id: 8, taxonomy: "language", slug: "japanese", name: "Japanese"}.xml(),
	}
	items := []wxrEntry{
		{id: 10, typ: "post", title: "A", name: "a", link: "https://example.com/a/", terms: []wxrTermRef{{"language", "english", "English"}}},
		{id: 11, typ: "post", title: "B", name: "b", link: "https://example.com/b/", terms: []wxrTermRef{{"language", "japanese", "Japanese"}}},
		{id: 12, typ: "post", title: "C", name: "c", link: "https://example.com/c/"},
	}
	s, imp := proposeFrom(t, plWXR("<language>en-US</language>\n", terms, items...), nil, nil)
	if len(s.Languages) != 0 || s.Site.Language != "en-US" {
		t.Errorf("languages %+v, site.language %q", s.Languages, s.Site.Language)
	}
	for _, e := range settingsNotes(imp.Report) {
		if strings.Contains(e, "Polylang") {
			t.Errorf("the report says %s", e)
		}
	}
	s.Site.TimeZone = "UTC"
	if err := imp.PlanEntries(s, nil); err != nil {
		t.Fatal(err)
	}
	if err := imp.PlanMedia(); err != nil {
		t.Fatal(err)
	}
	site, err := imp.Site(s, nil)
	if err != nil {
		t.Fatalf("Site = %v", err)
	}
	if len(imp.unplanned) != 0 || len(site.Languages) != 1 || site.DefaultLanguage != "en-US" {
		t.Errorf("unplanned %v, languages %v, default %q", imp.unplanned, site.Languages, site.DefaultLanguage)
	}
}
