package wpimport

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// plPlainLinks gives the items of plSample the links that Polylang writes with plain permalinks: ?p= or ?page_id= and lang=,
// which is left out of the links of the default language if hideDefault.
func plPlainLinks(items []wxrEntry, hideDefault bool) []wxrEntry {
	out := slices.Clone(items)
	for i := range out {
		lang := ""
		for _, r := range out[i].terms {
			if r.domain == "language" {
				lang = r.nicename
			}
		}
		key := "p"
		if out[i].typ == "page" {
			key = "page_id"
		}
		out[i].link = fmt.Sprintf("https://example.com/?%s=%d", key, out[i].id)
		if lang != "" && (lang != "en" || !hideDefault) {
			out[i].link += "&lang=" + lang
		}
	}
	return out
}

// withParams reports whether the from has a query with lang and another parameter, which is in the canonical order.
func withParams(from string) bool {
	return strings.HasPrefix(from, "/?") && strings.Contains(from, "&") && strings.Contains(from, "lang=")
}

func TestPolylangRedirectsPlainPermalinks(t *testing.T) {
	terms, items := plSample()
	terms = append(terms, wxrTerm{id: 30, taxonomy: "post_tag", slug: "etiquette", name: "Etiquette"}.xml(),
		plGroupXML("term_translations", "pll_t3", phpS("fr"), phpI(30)))
	// The addresses with lang=: a post has one, a page has two (?p= and ?page_id=), and so has each category and tag.
	// French has the pages 101 and 111, the post 201, the category 21 and the tag; German the page 102, the post 202 and the
	// category 22; English the pages 100 and 110, the post 200 and the categories 20 and 23 (not the post 300, which has no
	// language). The site writes the language in the query as a whole, so the default language has them too if it hides it.
	for _, tt := range []struct {
		hideDefault bool
		want        int
	}{{true, 4 + 1 + 1 + 1 + 2 + 1 + 1 + 4 + 1 + 2}, {false, 4 + 1 + 1 + 1 + 2 + 1 + 1 + 4 + 1 + 2}} {
		t.Run(fmt.Sprintf("the default language is hidden: %v", tt.hideDefault), func(t *testing.T) {
			imp, _, redirects, _ := plRedirects(t, plRedirectSettings(), terms, plPlainLinks(items, tt.hideDefault)...)
			for target, want := range map[string]string{
				"/?p=201&lang=fr":         lookupID(t, imp, 201),
				"/?p=202&lang=de":         lookupID(t, imp, 202),
				"/?page_id=101&lang=fr":   lookupID(t, imp, 101),
				"/?page_id=111&lang=fr":   lookupID(t, imp, 111),
				"/?p=101&lang=fr":         lookupID(t, imp, 101),
				"/?cat=21&lang=fr":        termIDOf(t, imp, "category", "actualites"),
				"/?tag=etiquette&lang=fr": termIDOf(t, imp, "post_tag", "etiquette"),
				"/?p=200":                 lookupID(t, imp, 200),
				"/?p=300":                 lookupID(t, imp, 300),
				"/?page_id=100":           lookupID(t, imp, 100),
				"/?lang=fr":               "/fr/",
				"/?lang=en":               "/",
				"/?lang=de":               "/de/",
			} {
				if r, ok := resolveOld(redirects, target); !ok || r.To != want {
					t.Errorf("%s goes to %q (%s), %v, want %q", target, r.To, r.From, ok, want)
				}
			}
			if r, ok := resolveOld(redirects, "/?p=200&lang=en"); !ok || r.To != lookupID(t, imp, 200) && !tt.hideDefault {
				t.Errorf("/?p=200&lang=en goes to %q, %v", r.To, ok)
			}
			withLang := 0
			for _, f := range froms(redirects) {
				if withParams(f) {
					withLang++
				}
			}
			if withLang != tt.want {
				t.Errorf("%d addresses with lang= and others, want %d", withLang, tt.want)
			}
		})
	}
}

func TestPolylangRedirectsPlainPermalinksOfALanguageWithoutLinks(t *testing.T) {
	// German has a category and no item with a link, so the links do not say that it had lang= too: the site as a whole did.
	terms, items := plSample()
	var kept []wxrEntry
	for _, it := range items {
		if len(it.terms) == 0 || it.terms[0].nicename != "de" {
			kept = append(kept, it)
		}
	}
	imp, _, redirects, _ := plRedirects(t, plRedirectSettings(), terms, plPlainLinks(kept, true)...)
	if r, ok := resolveOld(redirects, "/?cat=22&lang=de"); !ok || r.To != termIDOf(t, imp, "category", "nachrichten") {
		t.Errorf("/?cat=22&lang=de goes to %q (%s), %v, want the category nachrichten", r.To, r.From, ok)
	}
	if r, ok := resolveOld(redirects, "/?cat=20&lang=en"); !ok || r.To != termIDOf(t, imp, "category", "news") {
		t.Errorf("/?cat=20&lang=en goes to %q (%s), %v, want the category news", r.To, r.From, ok)
	}
}

func TestPolylangRedirectsPrettyPermalinksHaveNoQueryAddresses(t *testing.T) {
	terms, items := plSample()
	bases := map[string]string{"": "https://example.com", "en": "https://example.com", "fr": "https://example.com/fr", "de": "https://example.com/de"}
	_, _, redirects, _ := plRedirects(t, plRedirectSettings(), terms, plRelink(items, bases)...)
	for _, f := range froms(redirects) {
		if withParams(f) {
			t.Errorf("the address %q has lang= with a pretty permalink", f)
		}
	}
}
