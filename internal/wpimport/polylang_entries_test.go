package wpimport

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/wprest"
)

// plPlan reads the Polylang WXR of the terms and the items, and does what comes before the conversion of the entries and the
// terms: the plan and the site. defs is nil for no schema file.
func plPlan(t *testing.T, s *Settings, defs *content.Site, terms []string, items ...wxrEntry) (*Import, *content.Site) {
	t.Helper()
	return plPlanREST(t, nil, s, defs, terms, items...)
}

// plPlanREST is plPlan for an import that has the REST API rest, if it is not nil.
func plPlanREST(t *testing.T, rest *wprest.Snapshot, s *Settings, defs *content.Site, terms []string, items ...wxrEntry) (*Import, *content.Site) {
	t.Helper()
	imp := plImport(t, "", terms, items...)
	if rest != nil {
		imp.REST, imp.RESTFile = rest, "rest.json"
	}
	if err := imp.PlanEntries(s, defs); err != nil {
		t.Fatalf("PlanEntries = %v", err)
	}
	if err := imp.PlanMedia(); err != nil {
		t.Fatalf("PlanMedia = %v", err)
	}
	site, err := imp.Site(s, defs)
	if err != nil {
		t.Fatalf("Site = %v", err)
	}
	return imp, site
}

// plMake makes the terms and the entries of plPlan.
func plMake(t *testing.T, s *Settings, defs *content.Site, terms []string, items ...wxrEntry) (*Import, *content.Site, []content.Term, []*EntryDoc) {
	t.Helper()
	imp, site := plPlan(t, s, defs, terms, items...)
	made, err := imp.Terms(site)
	if err != nil {
		t.Fatalf("Terms = %v", err)
	}
	if _, err := imp.Authors(site); err != nil {
		t.Fatalf("Authors = %v", err)
	}
	docs, err := collectEntries(context.Background(), imp, s, site)
	if err != nil {
		t.Fatalf("Entries = %v", err)
	}
	made = append(made, imp.TermCopies()...)
	return imp, site, made, docs
}

// plGroupKey is the translation group that the item post gives when its key makes it.
func plGroupKey(imp *Import, post int64) string {
	return imp.IDs.NewID(content.RefTranslationGroup, Object{Kind: ObjectPost, ID: post}.key())
}

// plLines returns the lines of the report whose message has the text.
func plLines(imp *Import, text string) []string {
	var out []string
	for _, e := range imp.Report.Notes() {
		if strings.Contains(e.Message, text) {
			out = append(out, string(e.Kind)+": "+e.Message)
		}
	}
	return out
}

func TestPolylangEntries(t *testing.T) {
	s := plSiteSettings()
	terms, items := plSample()
	items = append(items, plItem(301, "post", "https://example.com/2026/01/no-language-2/", "", ""), plItem(302, "page", "https://example.com/plain/", "", ""))
	imp, site, _, docs := plMake(t, s, nil, terms, items...)
	checkAcrossEntries(t, imp, site, docs)

	for post, want := range map[int64]string{100: "en", 101: "fr", 102: "de", 110: "en", 111: "fr", 200: "en", 201: "fr", 202: "de", 300: "en", 301: "en", 302: "en"} {
		if d := docOf(docs, post); d == nil || d.Entry.Language != want {
			t.Errorf("the language of the entry of item %d is %+v, want %q", post, d, want)
		}
	}
	// The key of a translation group is that of the lowest post of the group, and the entries of no group have their own.
	for post, key := range map[int64]int64{100: 100, 101: 100, 102: 100, 110: 110, 111: 110, 200: 200, 201: 201, 300: 300, 302: 302} {
		if d := docOf(docs, post); d == nil || d.Entry.TranslationGroup != plGroupKey(imp, key) {
			t.Errorf("the translation group of item %d is not that of the key of item %d", post, key)
		}
	}
	if a, b := docOf(docs, 100).Entry.TranslationGroup, docOf(docs, 110).Entry.TranslationGroup; a == b {
		t.Error("two groups have one translation group")
	}
	// The items without a language are counted once for each type.
	sameStrings(t, "the items without a language", plLines(imp, "no language of Polylang"), []string{
		`review: 2 items of the post type post have no language of Polylang; they are in the default language "en" here`,
		`review: 1 item of the post type page have no language of Polylang; they are in the default language "en" here`,
	})
}

func TestPolylangEntryGroupKeys(t *testing.T) {
	terms, items := plSample()
	// The lowest post of the group is last in the WXR, and the first of its items, the post 100, is in the trash.
	slices.Reverse(items)
	for i := range items {
		if items[i].id == 100 {
			items[i].status = "trash"
		}
	}
	imp, _, _, docs := plMake(t, plSiteSettings(), nil, terms, items...)
	if docOf(docs, 100) != nil {
		t.Fatal("the item in the trash is imported")
	}
	for _, post := range []int64{101, 102} {
		if got, want := docOf(docs, post).Entry.TranslationGroup, plGroupKey(imp, 101); got != want {
			t.Errorf("the translation group of item %d is %s, want that of item 101, %s", post, got, want)
		}
	}
	if len(plLines(imp, "its language")) != 0 {
		t.Errorf("the report says %q", plLines(imp, "its language"))
	}
}

func TestPolylangEntryGroupAlone(t *testing.T) {
	// An entry whose translations are not imported has the ID of an entry that has none, as it had before Polylang was read.
	terms, items := plSample()
	for i := range items {
		if items[i].id == 111 {
			items[i].status = "auto-draft"
		}
	}
	items = append(items, plItem(123, "post", "https://example.com/2026/01/x/", "en", ""))
	_, _, _, docs := plMake(t, plSiteSettings(), nil, terms, items...)
	if got := docOf(docs, 123).Entry.TranslationGroup; got != "tg_0000000000QWNKG5SH4RTBEB54" {
		t.Errorf("the translation group of item 123 is %s", got)
	}
	imp, _ := plPlan(t, plSiteSettings(), nil, terms, items...)
	if _, ok := imp.entryLead[110]; ok {
		t.Error("the item 110, whose translation is not planned, is in a group")
	}
}

func TestPolylangEntrySameLanguage(t *testing.T) {
	// A draft counts as a post of its language, so the second post of English in a group is in a group of its own (6.7).
	terms, items := plSample()
	extra := plItem(103, "page", "https://example.com/home-2/", "en", "pll_p1")
	extra.status = "draft"
	items = append(items, extra)
	imp, site, _, docs := plMake(t, plSiteSettings(), nil, terms, items...)
	checkAcrossEntries(t, imp, site, docs)
	if a, b := docOf(docs, 103).Entry.TranslationGroup, docOf(docs, 100).Entry.TranslationGroup; a == b || a != plGroupKey(imp, 103) {
		t.Errorf("the translation group of item 103 is %s, that of 100 %s", a, b)
	}
	seen := make(map[[2]string]bool)
	for _, d := range docs {
		k := [2]string{d.Entry.TranslationGroup, d.Entry.Language}
		if seen[k] {
			t.Errorf("the group %s has two entries in %s", k[0], k[1])
		}
		seen[k] = true
	}
	if got := noteTexts(imp.index().polylang()); len(got) != 1 || !strings.Contains(got[0], "has the same language") {
		t.Errorf("the notes are %q", got)
	}
}

// plManyLanguages is a site of the languages of Polylang that are over the limit, with the English one as the default.
func plManyLanguages() (s *Settings, terms []string, items []wxrEntry) {
	s = plSiteSettings()
	s.Languages = map[string]LanguageSettings{"en": {Code: "en"}}
	terms = []string{plLanguageXML(1, "en", "English", "en_US")}
	for i := 1; i < maxPolylangLanguages+2; i++ {
		slug := fmt.Sprintf("l%d", i)
		terms = append(terms, plLanguageXML(i+1, slug, slug, "en_US"))
		if i < maxPolylangLanguages {
			s.Languages[slug] = LanguageSettings{Code: fmt.Sprintf("%c%c", 'a'+i/26, 'a'+i%26), Name: "Name " + slug}
		}
	}
	items = []wxrEntry{
		plItem(1, "post", "https://example.com/a/", "en", "pll_p"),
		plItem(2, "post", "https://example.com/l64/b/", "l64", "pll_p"),
		plItem(3, "post", "https://example.com/l1/c/", "l1", ""),
	}
	terms = append(terms, plGroupXML("post_translations", "pll_p", phpS("en"), phpI(1), phpS("l64"), phpI(2)))
	return s, terms, items
}

func TestPolylangEntriesLanguageNotImported(t *testing.T) {
	s, terms, items := plManyLanguages()
	imp, _, _, docs := plMake(t, s, nil, terms, items...)
	if len(docs) != 2 || docOf(docs, 2) != nil {
		t.Fatalf("the entries are %d, with the item 2: %v", len(docs), docOf(docs, 2))
	}
	wantItem(t, imp, docs, 2, `skipped: the entry is not imported: its language "l64" of Polylang is not imported`)
	if got := docOf(docs, 1).Entry.TranslationGroup; got != plGroupKey(imp, 1) {
		t.Errorf("the translation group of the item 1 is %s", got)
	}
}

func TestPolylangEntryTerms(t *testing.T) {
	s := plSiteSettings()
	s.URLs.Post = "/{category}/{slug}/"
	s.DefaultCategory = "news"
	terms, _ := plSample()
	cat := func(slugs ...string) []wxrTermRef { return termRefs("category", slugs...) }
	items := []wxrEntry{
		// The French post has its own category, and an English one, which is left out.
		withTerms(plItem(201, "post", "https://example.com/fr/actualites/b/", "fr", ""), cat("actualites", "news")...),
		// The German post has none: the default category in German is the translation of it.
		plItem(202, "post", "https://example.com/de/nachrichten/c/", "de", ""),
		// A category of another language only, and the default category of the English one is itself.
		withTerms(plItem(200, "post", "https://example.com/news/a/", "en", ""), cat("actualites")...),
		plItem(203, "post", "https://example.com/news/d/", "en", ""),
	}
	terms = append(terms, wxrTerm{id: 24, taxonomy: "category", slug: "bonus", name: "Bonus"}.xml())
	imp, site, _, docs := plMake(t, s, nil, terms, items...)
	id := func(slug string) string { return termIDOf(t, imp, "category", slug) }
	for post, want := range map[int64][]string{201: {id("actualites")}, 202: {id("nachrichten")}, 200: {id("news")}, 203: {id("news")}} {
		if got := docOf(docs, post).Revision.Terms["category"]; !slices.Equal(got, want) {
			t.Errorf("the categories of item %d are %v, want %v", post, got, want)
		}
	}
	wantItem(t, imp, docs, 201, `skipped: the term "news" of category is in the language "en", not "fr"; it is left out -> {R}#/terms/category`)
	wantItem(t, imp, docs, 200, `skipped: the term "actualites" of category is in the language "fr", not "en"; it is left out -> {R}#/terms/category`,
		`changed: the entry has no category; it has the default category "news" here, which {category} needs -> {R}#/terms/category`)
	wantItem(t, imp, docs, 202, `changed: the entry has no category; it has the default category "nachrichten" here, which {category} needs -> {R}#/terms/category`)
	wantItem(t, imp, docs, 203, `changed: the entry has no category; it has the default category "news" here, which {category} needs -> {R}#/terms/category`)
	checkAcrossEntries(t, imp, site, docs)
}

// withTerms adds the category elements to an item.
func withTerms(x wxrEntry, refs ...wxrTermRef) wxrEntry {
	x.terms = append(x.terms, refs...)
	return x
}

// The record names the slug that the category has here, not the one that WordPress wrote.
func TestPolylangDefaultCategoryNamesTheImportedSlug(t *testing.T) {
	s := plSiteSettings()
	s.URLs.Post = "/{category}/{slug}/"
	s.DefaultCategory = "news"
	terms, _ := plSample()
	for i := range terms {
		terms[i] = strings.Replace(terms[i], "<wp:category_nicename><![CDATA[nachrichten]]>", "<wp:category_nicename><![CDATA[info%40example.com]]>", 1)
	}
	imp, _, made, docs := plMake(t, s, nil, terms, plItem(202, "post", "https://example.com/de/x/c/", "de", ""))
	if got := docOf(docs, 202).Revision.Terms["category"]; len(got) != 1 {
		t.Fatalf("the categories of item 202 are %v", got)
	}
	var slug string
	for _, m := range made {
		if m.Language == "de" && m.ID == docOf(docs, 202).Revision.Terms["category"][0] {
			slug = m.Slug
		}
	}
	if slug != "info-example-com" {
		t.Fatalf("the German category has the slug %q", slug)
	}
	wantItem(t, imp, docs, 202, `changed: the entry has no category; it has the default category "info-example-com" here, which {category} needs -> {R}#/terms/category`)
}

func TestPolylangDefaultCategoryWithoutTranslation(t *testing.T) {
	s := plSiteSettings()
	s.URLs.Post = "/{category}/{slug}/"
	s.DefaultCategory = "solo"
	terms, _ := plSample()
	items := []wxrEntry{
		plItem(200, "post", "https://example.com/solo/a/", "en", ""),
		plItem(201, "post", "https://example.com/fr/b/", "fr", ""),
	}
	imp, _, _, docs := plMake(t, s, nil, terms, items...)
	if got := docOf(docs, 200).Revision.Terms["category"]; len(got) != 1 || got[0] != termIDOf(t, imp, "category", "solo") {
		t.Errorf("the categories of item 200 are %v", got)
	}
	if got := docOf(docs, 201).Revision.Terms; got != nil {
		t.Errorf("the terms of item 201 are %v, want none", got)
	}
	wantItem(t, imp, docs, 201,
		`review: the entry has no category, and the default category "solo" has no translation in the language "fr"; it has none here -> {R}#/terms/category`,
		`review: the entry cannot be published: /terms/category: missing category; the URL rule "/{category}/{slug}/" of post needs one; it is a draft here -> {E}#/status`)
}

func TestPolylangPrimaryCategoryByLink(t *testing.T) {
	// The link of a French post has /fr/ in the old site, which the path of the new site has too, and the other way round.
	for _, tt := range []struct {
		name, link string
		pref       bool
	}{
		{"the same path", "https://example.com/fr/b-cat/item-201/", false},
		{"the path of the old site is /language/fr/", "https://example.com/language/fr/b-cat/item-201/", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := plSiteSettings()
			s.URLs.Post = "/{category}/{slug}/"
			terms := []string{
				plLanguageXML(3, "en", "English", "en_US"), plLanguageXML(4, "fr", "Français", "fr_FR"),
				wxrTerm{id: 20, taxonomy: "category", slug: "a-cat", name: "A"}.xml(),
				wxrTerm{id: 21, taxonomy: "category", slug: "b-cat", name: "B"}.xml(),
				plTermXML(900, "term_translations", "pll_a", "pll_a", phpA(phpS("fr"), phpI(20))),
				plTermXML(901, "term_translations", "pll_b", "pll_b", phpA(phpS("fr"), phpI(21))),
			}
			item := withTerms(plItem(201, "post", tt.link, "fr", ""), termRefs("category", "a-cat", "b-cat")...)
			// The link of an item in English, which the other language has no prefix before.
			other := withTerms(plItem(200, "post", "https://example.com/b-cat/q/", "en", ""), termRefs("category", "b-cat")...)
			s.Languages = map[string]LanguageSettings{"en": {Code: "en"}, "fr": {Code: "fr", Name: "FR"}}
			imp, _, _, docs := plMake(t, s, nil, terms, item, other)
			got := docOf(docs, 201).Revision.Terms["category"]
			want := []string{termIDOf(t, imp, "category", "b-cat"), termIDOf(t, imp, "category", "a-cat")}
			if !slices.Equal(got, want) {
				t.Errorf("the categories are %v, want %v: the one of the link comes first", got, want)
			}
		})
	}
}

func TestPolylangNewLinkPath(t *testing.T) {
	terms, items := plSample()
	imp, site := plPlan(t, plSiteSettings(), nil, terms, items...)
	for _, tt := range []struct {
		name             string
		it               int64
		language, in, to string
	}{
		{"a language of its prefix", 201, "fr", "/fr/2026/01/b/", "/fr/2026/01/b/"},
		{"the default language has none", 200, "en", "/2026/01/a/", "/2026/01/a/"},
		{"no language", 300, "en", "/2026/01/no-language/", "/2026/01/no-language/"},
		{"a path of another prefix", 201, "fr", "/other/", "/other/"},
		{"the language home", 201, "fr", "/fr", "/fr/"},
	} {
		it := imp.WXR.Post(tt.it)
		if got := imp.newLinkPath(site, it, tt.language, tt.in); got != tt.to {
			t.Errorf("%s: newLinkPath(%q) = %q, want %q", tt.name, tt.in, got, tt.to)
		}
	}
	// The prefix of a language is that of its links, so the site that had /language/fr/ is told.
	if p := imp.index().polylang().Lang("fr").Prefix(); p != "/fr/" {
		t.Errorf("the prefix of fr is %q", p)
	}
}

func TestPolylangParentInAnotherLanguage(t *testing.T) {
	terms, items := plSample()
	items = []wxrEntry{items[0], items[1]}
	items[1].parent = 100
	imp, site, _, docs := plMake(t, plSiteSettings(), nil, terms, items...)
	checkAcrossEntries(t, imp, site, docs)
	if got := docOf(docs, 101).Revision.Parent; got != "" {
		t.Errorf("the page 101 has the parent %q", got)
	}
	wantItem(t, imp, docs, 101, `changed: the parent, page 100, is in another language; the page is at the top -> {R}#/parent`)
}

const plSyncSchema = `schemaVersion: 1
types:
  post:
    fields:
      year: {type: number, translatable: false}
      code: {type: text, translatable: false}
      title2: {type: text}
      topic: {type: term, taxonomy: category}
  page:
    fields:
      year: {type: number, translatable: false}
`

func plSyncDefs(t *testing.T) *content.Site {
	t.Helper()
	defs := new(content.Site)
	if err := defs.UnmarshalSchema([]byte(plSyncSchema)); err != nil {
		t.Fatalf("UnmarshalSchema = %v", err)
	}
	return defs
}

func plMeta(x wxrEntry, kv ...string) wxrEntry {
	for i := 0; i < len(kv); i += 2 {
		x.meta = append(x.meta, [2]string{kv[i], kv[i+1]})
	}
	return x
}

func TestPolylangSyncedFields(t *testing.T) {
	terms, _ := plSample()
	terms = append(terms, plGroupXML("post_translations", "pll_x", phpS("en"), phpI(500), phpS("fr"), phpI(501), phpS("de"), phpI(502)),
		plGroupXML("post_translations", "pll_y", phpS("en"), phpI(510), phpS("fr"), phpI(511)),
		plGroupXML("post_translations", "pll_z", phpS("en"), phpI(520), phpS("fr"), phpI(521)))
	items := []wxrEntry{
		// year differs in the second, and the third has none; code is the same, written as JSON that differs only in the number.
		plMeta(plItem(500, "post", "https://example.com/p500/", "en", "pll_x"), "year", "2026", "code", "A", "title2", "one"),
		plMeta(plItem(501, "post", "https://example.com/fr/p501/", "fr", "pll_x"), "year", "2027", "code", "A", "title2", "deux"),
		plMeta(plItem(502, "post", "https://example.com/de/p502/", "de", "pll_x"), "code", "A"),
		// A number written another way is the same value; a field that has a value in one only differs.
		plMeta(plItem(510, "post", "https://example.com/p510/", "en", "pll_y"), "year", "2026"),
		plMeta(plItem(511, "post", "https://example.com/fr/p511/", "fr", "pll_y"), "year", "2026.0", "code", "B"),
		// Another type has its own comparison, and a group of one has none.
		plMeta(plItem(520, "page", "https://example.com/p520/", "en", "pll_z"), "year", "1"),
		plMeta(plItem(521, "post", "https://example.com/fr/p521/", "fr", "pll_z"), "year", "2"),
		plMeta(plItem(530, "post", "https://example.com/p530/", "en", ""), "year", "5"),
	}
	imp, _, _, docs := plMake(t, plSiteSettings(), plSyncDefs(t), terms, items...)
	differs := func(first int64, language, field string) string {
		d := docOf(docs, first)
		return fmt.Sprintf("review: the value differs from that of the translation in %s, revisions/%s.json; a field with translatable: false has one value in every translation -> {R}#/fields/%s",
			language, d.RevisionID, field)
	}
	wantItem(t, imp, docs, 500)
	wantItem(t, imp, docs, 501, differs(500, "en", "year"))
	wantItem(t, imp, docs, 502, differs(500, "en", "year"))
	wantItem(t, imp, docs, 510)
	wantItem(t, imp, docs, 511, differs(510, "en", "code"))
	wantItem(t, imp, docs, 520)
	wantItem(t, imp, docs, 521)
	wantItem(t, imp, docs, 530)
}

func TestPolylangSyncedFieldsKeepOnlyHashes(t *testing.T) {
	// The comparison keeps a fixed number of values, not the entries or their fields.
	terms, _ := plSample()
	var items []wxrEntry
	for i := range 40 {
		group := fmt.Sprintf("pll_g%d", i)
		terms = append(terms, plTermXML(5000+i, "post_translations", group, group, phpA(phpS("en"), phpI(1000+2*i), phpS("fr"), phpI(1001+2*i))))
		items = append(items,
			plMeta(plItem(1000+2*i, "post", fmt.Sprintf("https://example.com/p%d/", i), "en", group), "year", "1"),
			plMeta(plItem(1001+2*i, "post", fmt.Sprintf("https://example.com/fr/p%d/", i), "fr", group), "year", "1"))
	}
	imp, _, _, _ := plMake(t, plSiteSettings(), plSyncDefs(t), terms, items...)
	if n := len(plLines(imp, "translatable: false")); n != 0 {
		t.Errorf("%d differences are recorded", n)
	}
}

func TestPolylangTermFieldsInAnotherLanguage(t *testing.T) {
	terms, _ := plSample()
	items := []wxrEntry{
		plMeta(plItem(200, "post", "https://example.com/a/", "en", ""), "topic", "20"),
		plMeta(plItem(201, "post", "https://example.com/fr/b/", "fr", ""), "topic", "20"),
		plMeta(plItem(202, "post", "https://example.com/de/c/", "de", ""), "topic", "22"),
	}
	imp, _, _, docs := plMake(t, plSiteSettings(), plSyncDefs(t), terms, items...)
	if got := string(docOf(docs, 200).Revision.Fields["topic"]); got != `"`+termIDOf(t, imp, "category", "news")+`"` {
		t.Errorf("the topic of item 200 is %s", got)
	}
	if v, ok := docOf(docs, 201).Revision.Fields["topic"]; ok {
		t.Errorf("the topic of item 201 is %s", v)
	}
	if got := string(docOf(docs, 202).Revision.Fields["topic"]); got == "" {
		t.Error("the topic of item 202 is not kept")
	}
	lines := itemLines(imp.Report, 201)
	found := false
	for _, l := range lines {
		if strings.Contains(l, "term 20 is in the language") && strings.Contains(l, `"en", not "fr"`) {
			found = true
		}
	}
	if !found {
		t.Errorf("the report about item 201 is %q", lines)
	}
}

// plTermOf returns the term that the category with the slug was made into.
func plTermOf(t *testing.T, imp *Import, made []content.Term, taxonomy, slug string) content.Term {
	t.Helper()
	id := termIDOf(t, imp, taxonomy, slug)
	for _, term := range made {
		if term.ID == id {
			return term
		}
	}
	t.Fatalf("the term %q of %s is not made", slug, taxonomy)
	return content.Term{}
}

func TestPolylangTerms(t *testing.T) {
	terms, _ := plSample()
	terms = append(terms,
		// The slug of a category in French is the slug of one in English, written another way: not a clash in another language.
		wxrTerm{id: 40, taxonomy: "category", slug: "News", name: "Nouvelles"}.xml(),
		plTermXML(7001, "term_translations", "pll_t3", "pll_t3", phpA(phpS("fr"), phpI(40))),
		// But it is one in the same language.
		wxrTerm{id: 41, taxonomy: "category", slug: "NEWS", name: "More news"}.xml(),
		plTermXML(7002, "term_translations", "pll_t4", "pll_t4", phpA(phpS("en"), phpI(41))),
		// A term whose parent is in another language is at the top, and one whose parent is in its own keeps it.
		wxrTerm{id: 50, taxonomy: "category", slug: "enfant", parent: "news", name: "Enfant"}.xml(),
		plTermXML(7003, "term_translations", "pll_t5", "pll_t5", phpA(phpS("fr"), phpI(50))),
		wxrTerm{id: 51, taxonomy: "category", slug: "child", parent: "news", name: "Child"}.xml(),
		plTermXML(7004, "term_translations", "pll_t6", "pll_t6", phpA(phpS("en"), phpI(51))),
		// Two tags that have no language.
		wxrTerm{id: 60, taxonomy: "post_tag", slug: "go", name: "Go"}.xml(),
		wxrTerm{id: 61, taxonomy: "post_tag", slug: "rust", name: "Rust"}.xml(),
	)
	imp, site, made, docs := plMake(t, plSiteSettings(), nil, terms, plItem(200, "post", "https://example.com/a/", "en", ""))
	checkAcrossEntries(t, imp, site, docs)
	one := func(slug string) content.Term { return plTermOf(t, imp, made, "category", slug) }
	for slug, lang := range map[string]string{"news": "en", "actualites": "fr", "nachrichten": "de", "solo": "en", "child": "en", "enfant": "fr"} {
		term := one(slug)
		if term.Language != lang {
			t.Errorf("the language of the category %q is %q, want %q", slug, term.Language, lang)
		}
		if r, ok := imp.Ref(content.RefTerm, term.ID); !ok || r.Language != lang {
			t.Errorf("Ref of the category %q = %+v, %v", slug, r, ok)
		}
	}
	for _, slug := range []string{"go", "rust"} {
		if term := plTermOf(t, imp, made, "post_tag", slug); term.Language != "en" {
			t.Errorf("the language of the tag %q is %q", slug, term.Language)
		}
	}
	key := func(wp int64) string {
		return imp.IDs.NewID(content.RefTranslationGroup, TermObject(imp.WXR.Term("category", wp)).key())
	}
	for slug, from := range map[string]int64{"news": 20, "actualites": 20, "nachrichten": 20, "solo": 23, "enfant": 50, "child": 51} {
		if got := one(slug).TranslationGroup; got != key(from) {
			t.Errorf("the translation group of the category %q is not that of the key of the term %d", slug, from)
		}
	}
	// The slugs are decided in each language.
	if got := []string{one("news").Slug, plTermOf(t, imp, made, "category", "News").Slug, plTermOf(t, imp, made, "category", "NEWS").Slug}; !slices.Equal(got, []string{"news", "news", "news-2"}) {
		t.Errorf("the slugs are %v", got)
	}
	if got := one("enfant").Parent; got != "" {
		t.Errorf("the parent of the term in French is %q", got)
	}
	if got := one("child").Parent; got != one("news").ID {
		t.Errorf("the parent of the term in English is %q", got)
	}
	sameStrings(t, "the records about the terms", plLines(imp, "Polylang"), []string{
		`review: 2 terms of the taxonomy post_tag have no language of Polylang; in the default language "en" here`,
	})
	sameStrings(t, "the records about the parents", plLines(imp, "is in the language"), []string{
		`changed: the parent "news" is in the language "en", not "fr"; the term is at the top`,
	})
}

func TestPolylangTermIDs(t *testing.T) {
	// A term that has no translation has the translation group that it has without Polylang (6.10.5).
	terms := []string{
		plLanguageXML(1, "en", "English", "en_US"), wxrTerm{id: 3, taxonomy: "category", slug: "news", name: "News"}.xml(),
		plTermXML(7000, "term_translations", "pll_a", "pll_a", phpA(phpS("en"), phpI(3))),
	}
	s := plSiteSettings()
	s.Languages = map[string]LanguageSettings{"en": {Code: "en"}}
	imp, _, made, _ := plMake(t, s, nil, terms)
	if got := plTermOf(t, imp, made, "category", "news").TranslationGroup; got != "tg_000000000096ZK7YGJ9FBDKA0C" {
		t.Errorf("the translation group of the term is %s", got)
	}
}

func TestPolylangTermLanguageNotImported(t *testing.T) {
	s, terms, items := plManyLanguages()
	terms = append(terms,
		wxrTerm{id: 90, taxonomy: "category", slug: "x64", name: "X64"}.xml(),
		wxrTerm{id: 91, taxonomy: "category", slug: "x0", name: "X0"}.xml(),
		plTermXML(7010, "term_translations", "pll_c", "pll_c", phpA(phpS("l64"), phpI(90), phpS("en"), phpI(91))),
	)
	imp, _, made, _ := plMake(t, s, nil, terms, items...)
	if _, _, ok := imp.IDs.Lookup(TermObject(imp.WXR.Term("category", 90))); ok {
		t.Error("the category in the language that is not imported has an ID")
	}
	kept := plTermOf(t, imp, made, "category", "x0")
	key := imp.IDs.NewID(content.RefTranslationGroup, TermObject(imp.WXR.Term("category", 91)).key())
	if kept.TranslationGroup != key {
		t.Errorf("the translation group of the category that is kept is %s, want %s", kept.TranslationGroup, key)
	}
	sameStrings(t, "the records", plLines(imp, "the term is not imported: its language"), []string{
		`skipped: the term is not imported: its language "l64" of Polylang is not imported`,
	})
}
