package wpimport

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/wprest"
	"github.com/WhiteRoomLab/whiteroom/internal/wxr"
)

// plLanguaged makes the site w a site of Polylang: the items and the terms of the languages have the paths of them in their
// links, as Polylang writes them, and the export has the languages, and the languages of the items and of the terms.
// prefixes gives the path before the links of each language, with no "/" at its end.
func plLanguaged(w *wpSite, itemLang, termLang map[int64]string, prefixes map[string]string) (*wxr.Export, *wprest.Snapshot) {
	e := w.export()
	snap := w.snapshot()
	id := int64(900)
	for _, slug := range slices.Sorted(maps.Keys(prefixes)) {
		id++
		e.Terms = append(e.Terms, wxr.Term{ID: id, Taxonomy: "language", Slug: slug, Name: slug,
			Description: phpA(phpS("locale"), phpS(slug+"_"+strings.ToUpper(slug)))})
	}
	for i := range e.Items {
		it := &e.Items[i]
		lang, ok := itemLang[it.ID]
		if !ok {
			continue
		}
		it.Terms = append(it.Terms, wxr.TermRef{Taxonomy: "language", Slug: lang, Name: lang})
		it.Link = w.home + prefixes[lang] + strings.TrimPrefix(it.Link, w.home)
	}
	for i := range snap.Terms {
		t := &snap.Terms[i]
		if lang, ok := termLang[t.ID]; ok {
			t.Link = w.home + prefixes[lang] + strings.TrimPrefix(t.Link, w.home)
		}
	}
	for _, t := range slices.Clone(e.Terms) {
		if lang, ok := termLang[t.ID]; ok && t.Taxonomy != "language" {
			id++
			e.Terms = append(e.Terms, wxr.Term{ID: id, Taxonomy: "term_translations", Slug: "pll_t" + t.Slug, Name: "pll_t" + t.Slug,
				Description: phpA(phpS(lang), phpI(int(t.ID)))})
		}
	}
	return e, snap
}

// plGuess runs InferPermalinks on e and snap.
func plGuess(t *testing.T, e *wxr.Export, snap *wprest.Snapshot) (*Permalinks, *Report) {
	t.Helper()
	rep := NewReport(Info{File: "site.xml"})
	imp := New("site.xml", e, rep)
	imp.REST, imp.RESTFile = snap, "rest.json"
	pl, err := imp.InferPermalinks(permDefs())
	if err != nil {
		t.Fatalf("InferPermalinks = %v", err)
	}
	return pl, rep
}

func TestPolylangPermalinks(t *testing.T) {
	itemLang := map[int64]string{11: "en", 12: "en", 13: "fr", 14: "fr", 15: "de", 16: "fr", 21: "en", 22: "en", 23: "fr", 24: "en", 31: "fr", 32: "en"}
	termLang := map[int64]string{2: "fr", 3: "fr", 4: "de"}
	for _, tt := range []struct {
		name     string
		prefixes map[string]string
	}{
		{"the language in the directory", map[string]string{"en": "", "fr": "/fr", "de": "/de"}},
		{"the language base", map[string]string{"en": "", "fr": "/language/fr", "de": "/language/de"}},
		{"the default language has it too", map[string]string{"en": "/en", "fr": "/fr", "de": "/de"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := baseSite()
			w.structure = "/%year%/%monthnum%/%day%/%postname%/"
			plain, _ := w.guess(t, permDefs(), true)
			e, snap := plLanguaged(w, itemLang, termLang, tt.prefixes)
			got, _ := plGuess(t, e, snap)

			// What the structures are is what the site has without the languages: the links fit as many.
			if got.Post.Structure != w.structure || got.Post.Matched != got.Post.Links {
				t.Errorf("the structure of the posts is %q, %d of %d links", got.Post.Structure, got.Post.Matched, got.Post.Links)
			}
			for _, c := range []struct {
				name      string
				got, want Permalink
			}{
				{"post", got.Post, plain.Post}, {"page", got.Page, plain.Page}, {"works", got.Types["works"], plain.Types["works"]},
				{"category", got.Taxonomies["category"], plain.Taxonomies["category"]}, {"tag", got.Taxonomies["post_tag"], plain.Taxonomies["post_tag"]},
			} {
				if !samePermalink(c.got, c.want) {
					t.Errorf("%s: %+v, want that of the site without languages, %+v", c.name, publicPermalink(c.got), publicPermalink(c.want))
				}
			}
			if got.Post.Links == 0 || got.Page.Links == 0 || got.Taxonomies["category"].Links == 0 {
				t.Errorf("the links that were looked at: %d posts, %d pages, %d categories", got.Post.Links, got.Page.Links, got.Taxonomies["category"].Links)
			}
		})
	}
}

func TestPolylangPermalinksOtherHost(t *testing.T) {
	// The links of a language on another host have no path in the site: they are not looked at, as before.
	w := baseSite()
	w.structure = "/%year%/%monthnum%/%day%/%postname%/"
	itemLang := map[int64]string{11: "en", 12: "en", 13: "fr", 14: "fr"}
	e, snap := plLanguaged(w, itemLang, nil, map[string]string{"en": "", "fr": ""})
	for i := range e.Items {
		if it := &e.Items[i]; it.ID == 13 || it.ID == 14 {
			it.Link = strings.Replace(it.Link, "https://example.com", "https://fr.example.com", 1)
		}
	}
	got, _ := plGuess(t, e, snap)
	base, _ := w.guess(t, permDefs(), true)
	if got.Post.Structure != w.structure || got.Post.Links != base.Post.Links-2 || got.Post.Matched != got.Post.Links {
		t.Errorf("the structure of the posts is %q, %d of %d links, want the links of the other host left out of %d", got.Post.Structure,
			got.Post.Matched, got.Post.Links, base.Post.Links)
	}
}

func TestPolylangFrontPageByLink(t *testing.T) {
	terms := []string{plLanguageXML(1, "en", "English", "en_US"), plLanguageXML(2, "fr", "Français", "fr_FR")}
	for _, tt := range []struct {
		name  string
		items []wxrEntry
		want  int64
	}{
		{"the home of another language is not the front page", []wxrEntry{
			plItem(100, "page", "https://example.com/", "en", ""),
			plItem(101, "page", "https://example.com/fr/", "fr", ""),
			plItem(102, "page", "https://example.com/fr/accueil/", "fr", ""),
		}, 100},
		{"the front page of the default language that has its path", []wxrEntry{
			plItem(100, "page", "https://example.com/en/", "en", ""),
			plItem(101, "page", "https://example.com/fr/", "fr", ""),
		}, 100},
		{"the front page has the path of the language base", []wxrEntry{
			plItem(100, "page", "https://example.com/language/en/", "en", ""),
			plItem(101, "page", "https://example.com/language/fr/", "fr", ""),
			plItem(102, "page", "https://example.com/language/fr/about/", "fr", ""),
		}, 100},
		{"a page with no language is of the default one", []wxrEntry{
			plItem(100, "page", "https://example.com/", "", ""),
			plItem(101, "page", "https://example.com/fr/", "fr", ""),
			plItem(102, "page", "https://example.com/fr/accueil/", "fr", ""),
			plItem(103, "page", "https://example.com/a/", "en", ""),
		}, 100},
		{"only the home of another language", []wxrEntry{
			plItem(101, "page", "https://example.com/fr/", "fr", ""),
			plItem(103, "page", "https://example.com/a/", "en", ""),
		}, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			imp := plImport(t, "", terms, tt.items...)
			if got := imp.frontPageByLink(); got != tt.want {
				t.Errorf("frontPageByLink = %d, want %d", got, tt.want)
			}
			for _, l := range plLines(imp, "pages have the home page as their link") {
				t.Errorf("the record %q", l)
			}
		})
	}
}
