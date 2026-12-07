package wpimport

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
)

const plCopiesSchema = `schemaVersion: 1
taxonomies:
  genre:
    label: Genre
    hierarchical: true
  mood:
    label: Mood
  region:
    label: Region
types:
  post:
    taxonomies: [genre, mood, region]
    fields:
      style: {type: term, taxonomy: genre}
`

func plCopiesDefs(t *testing.T) *content.Site {
	t.Helper()
	defs := new(content.Site)
	if err := defs.UnmarshalSchema([]byte(plCopiesSchema)); err != nil {
		t.Fatal(err)
	}
	return defs
}

// plCopiesInput is a site in three languages with the taxonomy genre, which Polylang does not translate (it has a chain of
// parents), the taxonomy mood, which it does not either, and the taxonomy region, which it does.
func plCopiesInput() (terms []string, items []wxrEntry) {
	terms, _ = plSample()
	terms = append(terms,
		wxrTerm{id: 50, taxonomy: "genre", slug: "music", name: "Music", description: "All music"}.xml(),
		wxrTerm{id: 51, taxonomy: "genre", slug: "jazz", parent: "music", name: "Jazz"}.xml(),
		wxrTerm{id: 52, taxonomy: "genre", slug: "bebop", parent: "jazz", name: "Bebop"}.xml(),
		wxrTerm{id: 53, taxonomy: "genre", slug: "rock", parent: "music", name: "Rock"}.xml(),
		wxrTerm{id: 60, taxonomy: "mood", slug: "calm", name: "Calm"}.xml(),
		wxrTerm{id: 70, taxonomy: "region", slug: "tokyo", name: "Tokyo"}.xml(),
		plGroupXML("term_translations", "pll_t7", phpS("en"), phpI(70)),
	)
	items = []wxrEntry{
		withTerms(plItem(200, "post", "https://example.com/2026/01/a/", "en", ""), termRefs("genre", "bebop")...),
		withTerms(plItem(201, "post", "https://example.com/fr/2026/01/b/", "fr", ""), joinRefs(termRefs("genre", "bebop"), termRefs("mood", "calm"))...),
		plMeta(plItem(202, "post", "https://example.com/de/2026/01/c/", "de", ""), "style", "53"),
		plMeta(withTerms(plItem(203, "post", "https://example.com/fr/2026/01/d/", "fr", ""), termRefs("genre", "jazz")...), "style", "51"),
		withTerms(plItem(204, "post", "https://example.com/fr/2026/01/e/", "fr", ""), termRefs("region", "tokyo")...),
	}
	return terms, items
}

func plCopyOf(t *testing.T, imp *Import, made []content.Term, slug, language string) content.Term {
	t.Helper()
	id := imp.IDs.NewID(content.RefTerm, TermObject(imp.WXR.TermBySlug("genre", slug)).key()+"\x00language\x00"+language)
	for _, term := range made {
		if term.ID == id {
			return term
		}
	}
	t.Fatalf("no copy of the genre %q in %s", slug, language)
	return content.Term{}
}

func TestPolylangUntranslatedTaxonomy(t *testing.T) {
	terms, items := plCopiesInput()
	imp, site, made, docs := plMake(t, plSiteSettings(), plCopiesDefs(t), terms, items...)
	checkAcrossEntries(t, imp, site, docs)

	orig := func(slug string) content.Term { return plTermOf(t, imp, made, "genre", slug) }
	for _, slug := range []string{"music", "jazz", "bebop", "rock"} {
		if o := orig(slug); o.Language != "en" || o.ID != termIDOf(t, imp, "genre", slug) {
			t.Errorf("the genre %q is %+v, want the term of its own ID in en", slug, o)
		}
	}
	if got := docOf(docs, 200).Revision.Terms["genre"]; !slices.Equal(got, []string{orig("bebop").ID}) {
		t.Errorf("the genre of the item 200, in the default language, is %v, want the term itself", got)
	}

	// The French entry has the copy of the genre, whose parents are the copies of its ancestors.
	bebop, jazz, music := plCopyOf(t, imp, made, "bebop", "fr"), plCopyOf(t, imp, made, "jazz", "fr"), plCopyOf(t, imp, made, "music", "fr")
	if got := docOf(docs, 201).Revision.Terms["genre"]; !slices.Equal(got, []string{bebop.ID}) {
		t.Errorf("the genre of the item 201 is %v, want the copy %s", got, bebop.ID)
	}
	if bebop.Parent != jazz.ID || jazz.Parent != music.ID || music.Parent != "" {
		t.Errorf("the parents of the copies are %q, %q, %q", bebop.Parent, jazz.Parent, music.Parent)
	}
	for _, c := range []struct {
		copy content.Term
		slug string
	}{{bebop, "bebop"}, {jazz, "jazz"}, {music, "music"}} {
		o := orig(c.slug)
		if c.copy.Language != "fr" || c.copy.Taxonomy != o.Taxonomy || c.copy.Slug != o.Slug || c.copy.Name != o.Name ||
			c.copy.Description != o.Description || c.copy.TranslationGroup != o.TranslationGroup || c.copy.ID == o.ID {
			t.Errorf("the copy %+v of %+v differs in more than the ID, the language and the parent", c.copy, o)
		}
	}
	// The copy that the genre of one entry made is that of the other, and the term field has it too.
	if got := docOf(docs, 203).Revision.Terms["genre"]; !slices.Equal(got, []string{jazz.ID}) {
		t.Errorf("the genre of the item 203 is %v, want the copy %s", got, jazz.ID)
	}
	if got := string(docOf(docs, 203).Revision.Fields["style"]); got != `"`+jazz.ID+`"` {
		t.Errorf("the style of the item 203 is %s, want the copy of the genre jazz", got)
	}

	// The German entry uses the genre only in a field of a term: the copy, with the copy of its parent, and none of the others.
	rock, musicDE := plCopyOf(t, imp, made, "rock", "de"), plCopyOf(t, imp, made, "music", "de")
	if got := string(docOf(docs, 202).Revision.Fields["style"]); got != `"`+rock.ID+`"` || rock.Parent != musicDE.ID || musicDE.ID == music.ID {
		t.Errorf("the style of the item 202 is %s, with the copy %+v and the parent %+v", got, rock, musicDE)
	}

	// The genres that no entry of the language uses have no copy there.
	var copies []content.Term
	for _, term := range made {
		if term.Language != "en" && term.Taxonomy != "category" {
			copies = append(copies, term)
		}
	}
	if len(copies) != 6 {
		t.Errorf("%d terms are in the languages other than en, want 6 (3 genres and a mood in fr, 2 genres in de): %+v", len(copies), copies)
	}
	if !slices.IsSortedFunc(made[len(made)-len(imp.copies):], func(a, b content.Term) int { return strings.Compare(a.ID, b.ID) }) {
		t.Error("the copies are not in the order of their IDs")
	}
	groups := make(map[[2]string]string)
	for _, term := range made {
		k := [2]string{term.TranslationGroup, term.Language}
		if other, ok := groups[k]; ok {
			t.Errorf("the terms %s and %s are in the group %s in the language %s", other, term.ID, k[0], k[1])
		}
		groups[k] = term.ID
		if err := term.Validate(site, imp.Ref); err != nil {
			t.Errorf("the term %+v: %v", term, err)
		}
	}

	// A taxonomy that Polylang translates is not copied: the entry in French has no term of the English one.
	if got := docOf(docs, 204).Revision.Terms["region"]; len(got) != 0 {
		t.Errorf("the region of the item 204 is %v, want none", got)
	}
	sameStrings(t, "the copies in the report", plLines(imp, "are copied into"), []string{
		`review: the terms of the taxonomy genre are in no language of Polylang; those that entries use are copied into the languages of the entries: 2 terms into "de", 3 terms into "fr"`,
		`review: the terms of the taxonomy mood are in no language of Polylang; those that entries use are copied into the languages of the entries: 1 term into "fr"`,
	})
}

func TestPolylangUntranslatedTaxonomyRepeatable(t *testing.T) {
	var first []content.Term
	for range 3 {
		terms, items := plCopiesInput()
		_, _, made, _ := plMake(t, plSiteSettings(), plCopiesDefs(t), terms, items...)
		if first == nil {
			first = made
		} else if !reflect.DeepEqual(first, made) {
			t.Fatal("two imports of the same WXR give different terms")
		}
	}
}

func TestPolylangUntranslatedTaxonomyDefaultLanguageOnly(t *testing.T) {
	// No entry of another language uses the terms: nothing is copied, and the report says nothing.
	terms, items := plCopiesInput()
	items = items[:1]
	imp, _, made, _ := plMake(t, plSiteSettings(), plCopiesDefs(t), terms, items...)
	for _, term := range made {
		if term.Taxonomy == "genre" && term.Language != "en" {
			t.Errorf("the term %+v is a copy that nothing uses", term)
		}
	}
	if lines := plLines(imp, "are copied into"); len(lines) != 0 {
		t.Errorf("the report has %q", lines)
	}
}

func TestPolylangUntranslatedTaxonomyWithoutPolylang(t *testing.T) {
	// Without the languages of Polylang a term is in the language of the site, and no entry has another.
	terms := []string{
		wxrTerm{id: 50, taxonomy: "genre", slug: "music", name: "Music"}.xml(),
		wxrTerm{id: 51, taxonomy: "genre", slug: "jazz", parent: "music", name: "Jazz"}.xml(),
	}
	item := withTerms(wxrEntry{id: 200, typ: "post", title: "A", name: "a", link: "https://example.com/a/"}, termRefs("genre", "jazz")...)
	s := entrySettings()
	s.URLs = URLSettings{}
	imp, _, made, docs := plMake(t, s, plCopiesDefs(t), terms, item)
	if len(made) != 2 || len(imp.copies) != 0 || len(docOf(docs, 200).Revision.Terms["genre"]) != 1 {
		t.Errorf("%d terms and %d copies were made, and the entry has %v", len(made), len(imp.copies), docOf(docs, 200).Revision.Terms)
	}
}

// A menu in a language links the copy in that language of a term that Polylang does not translate, if the entries made one; it
// makes none itself.
func TestPolylangUntranslatedTaxonomyInMenus(t *testing.T) {
	terms, _ := plSample()
	terms = append(terms,
		wxrTerm{id: 51, taxonomy: "genre", slug: "jazz", name: "Jazz"}.xml(),
		wxrTerm{id: 52, taxonomy: "genre", slug: "rock", name: "Rock"}.xml(),
		wxrTerm{id: 60, taxonomy: "nav_menu", slug: "frmenu", name: "FRMENU"}.xml(),
		wxrTerm{id: 61, taxonomy: "nav_menu", slug: "enmenu", name: "ENMENU"}.xml(),
		wxrTerm{id: 62, taxonomy: "nav_menu", slug: "demenu", name: "DEMENU"}.xml(),
	)
	items := []wxrEntry{
		// Only a French entry uses jazz, so French has a copy of it, and German and English have none.
		withTerms(plItem(201, "post", "https://example.com/fr/2026/01/b/", "fr", ""), termRefs("genre", "jazz")...),
		mi(911, 1, 0, "Jazz", "taxonomy", "genre", 51).inMenu("frmenu"),
		mi(912, 2, 0, "Rock", "taxonomy", "genre", 52).inMenu("frmenu"),
		mi(913, 1, 0, "Jazz", "taxonomy", "genre", 51).inMenu("enmenu"),
		mi(914, 1, 0, "Jazz", "taxonomy", "genre", 51).inMenu("demenu"),
	}
	s := plSiteSettings()
	s.Menus = map[string]MenuSettings{
		"frmenu": {Locations: []string{"header"}, Language: "fr"},
		"enmenu": {Locations: []string{"footer"}, Language: "en"},
		"demenu": {Locations: []string{"social"}, Language: "de"},
	}
	imp, site, _, _ := plMake(t, s, plCopiesDefs(t), terms, items...)
	menus, err := imp.Menus(site, s)
	if err != nil {
		t.Fatal(err)
	}
	jazz, rock := termIDOf(t, imp, "genre", "jazz"), termIDOf(t, imp, "genre", "rock")
	frCopy := imp.copyIDs[termCopyKey{jazz, "fr"}]
	if frCopy == "" || len(imp.copies) != 1 {
		t.Fatalf("the French copy of jazz is %q, and %d copies were made", frCopy, len(imp.copies))
	}
	want := map[string]string{"FRMENU/Jazz": frCopy, "FRMENU/Rock": rock, "ENMENU/Jazz": jazz, "DEMENU/Jazz": jazz}
	got := make(map[string]string)
	for _, m := range menus {
		for _, it := range m.Items {
			got[m.Title+"/"+it.Label] = it.Term
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the menus link %v, want %v", got, want)
	}
}
