package wpimport

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/WhiteRoomLab/whiteroom/internal/phpserialize"
	"github.com/WhiteRoomLab/whiteroom/internal/wxr"
)

// phpS, phpI and phpA write PHP serialized values, with the lengths counted in bytes.
func phpS(s string) string { return "s:" + strconv.Itoa(len(s)) + ":\"" + s + "\";" }

func phpI(n int) string { return "i:" + strconv.Itoa(n) + ";" }

// phpA writes an array of the keys and the values, already serialized, given in turn.
func phpA(kv ...string) string { return fmt.Sprintf("a:%d:{%s}", len(kv)/2, strings.Join(kv, "")) }

// plTermXML writes a wp:term of Polylang, whose description is written as it is, with the termmeta keys and values.
func plTermXML(id int, taxonomy, slug, name, desc string, meta ...[2]string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<wp:term><wp:term_id>%d</wp:term_id><wp:term_taxonomy><![CDATA[%s]]></wp:term_taxonomy><wp:term_slug><![CDATA[%s]]></wp:term_slug>"+
		"<wp:term_name><![CDATA[%s]]></wp:term_name>", id, taxonomy, slug, name)
	if desc != "" {
		fmt.Fprintf(&b, "<wp:term_description><![CDATA[%s]]></wp:term_description>", desc)
	}
	for _, m := range meta {
		fmt.Fprintf(&b, "<wp:termmeta><wp:meta_key><![CDATA[%s]]></wp:meta_key><wp:meta_value><![CDATA[%s]]></wp:meta_value></wp:termmeta>", m[0], m[1])
	}
	b.WriteString("</wp:term>\n")
	return b.String()
}

// plLanguageXML writes the term of a language, with the description that Polylang writes.
func plLanguageXML(id int, slug, name, locale string, meta ...[2]string) string {
	desc := phpA(phpS("locale"), phpS(locale), phpS("rtl"), phpI(0), phpS("flag_code"), phpS(slug))
	return plTermXML(id, "language", slug, name, desc, meta...)
}

// plGroupXML writes the term of a translation group of the taxonomy, which names the objects by the slug of their languages.
func plGroupXML(taxonomy, slug string, langs ...string) string {
	id := 1000
	for _, c := range taxonomy + slug {
		id = id*31 + int(c)%1000000
	}
	return plTermXML(id%10000000+1000, taxonomy, slug, slug, phpA(langs...))
}

// plItem writes an item that is in the language, and in the translation group if it has one.
func plItem(id int, typ, link, lang, group string) wxrEntry {
	x := wxrEntry{id: id, typ: typ, title: fmt.Sprintf("Item %d", id), name: fmt.Sprintf("item-%d", id), link: link}
	if lang != "" {
		x.terms = append(x.terms, wxrTermRef{"language", lang, lang})
	}
	if group != "" {
		x.terms = append(x.terms, wxrTermRef{"post_translations", group, group})
	}
	return x
}

// plWXR writes a WXR of the site https://example.com, called Site Title, with the terms and the items.
func plWXR(channel string, terms []string, items ...wxrEntry) string {
	var b strings.Builder
	b.WriteString(head + "<title>Site Title</title>\n<link>https://example.com</link>\n<description>The tagline</description>\n" + channel)
	for _, x := range terms {
		b.WriteString(x)
	}
	for _, x := range items {
		b.WriteString(x.xml())
	}
	b.WriteString(tail)
	return b.String()
}

// plSample is a site of three languages, English the default one with no language code in its URLs, with a translation group
// of pages and one of terms with three members.
func plSample() (terms []string, items []wxrEntry) {
	terms = []string{
		plLanguageXML(3, "en", "English", "en_US"),
		plLanguageXML(4, "fr", "Français", "fr_FR"),
		plLanguageXML(5, "de", "Deutsch", "de_DE"),
		wxrTerm{id: 20, taxonomy: "category", slug: "news", name: "News"}.xml(),
		wxrTerm{id: 21, taxonomy: "category", slug: "actualites", name: "Actualités"}.xml(),
		wxrTerm{id: 22, taxonomy: "category", slug: "nachrichten", name: "Nachrichten"}.xml(),
		wxrTerm{id: 23, taxonomy: "category", slug: "solo", name: "Solo"}.xml(),
		plGroupXML("term_translations", "pll_t1", phpS("en"), phpS("20"), phpS("fr"), phpI(21), phpS("de"), phpS("22")),
		plGroupXML("term_translations", "pll_t2", phpS("en"), phpI(23)),
		plGroupXML("post_translations", "pll_p1", phpS("en"), phpI(100), phpS("fr"), phpI(101), phpS("de"), phpI(102), phpS("sync"), phpA()),
		plGroupXML("post_translations", "pll_p2", phpS("en"), phpI(110), phpS("fr"), phpI(111)),
	}
	items = []wxrEntry{
		plItem(100, "page", "https://example.com/home/", "en", "pll_p1"),
		plItem(101, "page", "https://example.com/fr/accueil/", "fr", "pll_p1"),
		plItem(102, "page", "https://example.com/de/start/", "de", "pll_p1"),
		plItem(110, "page", "https://example.com/blog/", "en", "pll_p2"),
		plItem(111, "page", "https://example.com/fr/blog/", "fr", "pll_p2"),
		plItem(200, "post", "https://example.com/2026/01/a/", "en", ""),
		plItem(201, "post", "https://example.com/fr/2026/01/b/", "fr", ""),
		plItem(202, "post", "https://example.com/de/2026/01/c/", "de", ""),
		plItem(300, "post", "https://example.com/2026/01/no-language/", "", ""),
	}
	return terms, items
}

func plImport(t *testing.T, channel string, terms []string, items ...wxrEntry) *Import {
	t.Helper()
	e, rep := readString(t, "site.xml", plWXR(channel, terms, items...))
	return New("site.xml", e, rep)
}

func noteTexts(m *polylangModel) []string {
	var out []string
	for _, n := range m.notes {
		out = append(out, string(n.kind)+": "+n.msg)
	}
	return out
}

func languageSlugs(m *polylangModel) []string {
	var out []string
	for _, l := range m.Languages() {
		out = append(out, l.Slug)
	}
	return out
}

func TestPolylangModel(t *testing.T) {
	terms, items := plSample()
	imp := plImport(t, "", terms, items...)
	m := imp.index().polylang()
	if got := noteTexts(m); len(got) != 0 {
		t.Errorf("the notes are %q, want none", got)
	}
	sameStrings(t, "the languages", languageSlugs(m), []string{"en", "fr", "de"})
	fr := m.Lang("fr")
	if fr == nil || fr.Name != "Français" || fr.Locale != "fr_FR" || fr.Term == nil || fr.Term.ID != 4 {
		t.Errorf("the language fr is %+v", fr)
	}
	for _, tt := range []struct {
		post int64
		lang string
	}{{100, "en"}, {101, "fr"}, {102, "de"}, {200, "en"}, {201, "fr"}, {300, ""}} {
		if got := m.ItemLanguage(imp.WXR.Post(tt.post)); got != tt.lang {
			t.Errorf("the language of the item %d is %q, want %q", tt.post, got, tt.lang)
		}
	}
	g := m.PostGroup(101)
	if g == nil || g.Name != "pll_p1" || len(g.Members) != 3 || g.Members[0] != (plMember{100, "en"}) || g.Members[2] != (plMember{102, "de"}) {
		t.Errorf("the group of the post 101 is %+v", g)
	}
	if m.PostGroup(200) != nil || m.PostGroup(111) == nil || m.PostGroup(111) != m.PostGroup(110) {
		t.Errorf("the groups of the posts 200, 110 and 111 are %v, %v, %v", m.PostGroup(200), m.PostGroup(110), m.PostGroup(111))
	}

	lang, group, ok := m.TermLanguage("category", 21)
	if !ok || lang != "fr" || group.Name != "pll_t1" || group.Taxonomy != "category" || len(group.Members) != 3 {
		t.Errorf("the language of the category 21 is %q in %+v, %v", lang, group, ok)
	}
	// A term in a group of its own has a language too.
	if lang, group, ok := m.TermLanguage("category", 23); !ok || lang != "en" || len(group.Members) != 1 {
		t.Errorf("the language of the category 23 is %q in %+v, %v", lang, group, ok)
	}
	if _, _, ok := m.TermLanguage("category", 99); ok {
		t.Error("the category 99 has a language")
	}

	// English has no language code in its links, and the others have.
	for slug, want := range map[string]string{"en": "", "fr": "/fr/", "de": "/de/"} {
		l := m.Lang(slug)
		if got := l.Prefix(); got != want || !l.Known() {
			t.Errorf("the prefix of %s is %q (%d of %d links), known %v, want %q", slug, got, l.Dir, l.Links, l.Known(), want)
		}
	}
	if def, told := m.defaultLanguage(); def.Slug != "en" || !told {
		t.Errorf("the default language is %s, told %v, want en, true", def.Slug, told)
	}
}

func TestPolylangPrefixes(t *testing.T) {
	// The directory with the language base, the majority of the links, other hosts, and a language with no link.
	terms := []string{
		plLanguageXML(1, "en", "English", "en_US"), plLanguageXML(2, "fr", "Français", "fr_FR"), plLanguageXML(3, "de", "Deutsch", "de_DE"),
		plLanguageXML(4, "it", "Italiano", "it_IT"), plLanguageXML(5, "es", "Español", "es_ES"),
	}
	items := []wxrEntry{
		plItem(1, "post", "https://example.com/language/fr/a/", "fr", ""),
		plItem(2, "post", "https://example.com/language/fr/b/", "fr", ""),
		plItem(3, "post", "https://example.com/c/", "fr", ""), // two of three
		plItem(4, "post", "https://de.example.com/a/", "de", ""),
		plItem(5, "post", "https://de.example.com/b/", "de", ""),
		plItem(6, "post", "https://example.com/?p=6", "it", ""), // no path
		plItem(7, "post", "https://example.com/a/", "en", ""),
	}
	draft := plItem(8, "post", "https://example.com/it/draft/", "it", "")
	draft.status = "draft"
	items = append(items, draft)
	m := plImport(t, "", terms, items...).index().polylang()
	type want struct {
		prefix                 string
		links, dir, lang, host int
	}
	for slug, w := range map[string]want{
		"fr": {"/language/fr/", 3, 0, 2, 0},
		"de": {"", 0, 0, 0, 2},
		"it": {"", 0, 0, 0, 0},
		"es": {"", 0, 0, 0, 0},
		"en": {"", 1, 0, 0, 0},
	} {
		l := m.Lang(slug)
		got := want{l.Prefix(), l.Links, l.Dir, l.Lang, l.OtherHost}
		if got != w {
			t.Errorf("the prefix evidence of %s is %+v, want %+v", slug, got, w)
		}
	}
	// Only English has a link to tell by, and none that has a prefix: it is the default language.
	if def, told := m.defaultLanguage(); def.Slug != "en" || !told {
		t.Errorf("the default language is %s, told %v", def.Slug, told)
	}
}

// With plain permalinks the links have no path: the default language is the only one whose links have no lang=, whatever the
// order of the languages in the WXR (WordPress orders the terms by name).
func TestPolylangDefaultLanguageWithPlainPermalinks(t *testing.T) {
	terms := []string{plLanguageXML(5, "de", "Deutsch", "de_DE"), plLanguageXML(3, "en", "English", "en_US"), plLanguageXML(4, "fr", "Français", "fr_FR")}
	for _, tt := range []struct {
		name  string
		items []wxrEntry
		want  string
		told  bool
	}{
		{"one language has bare links", []wxrEntry{
			plItem(100, "post", "https://example.com/?p=100", "en", ""), plItem(101, "post", "https://example.com/?p=101&lang=fr", "fr", ""),
			plItem(102, "post", "https://example.com/?p=102&lang=de", "de", ""), plItem(103, "post", "https://example.com/?p=103", "en", "")}, "en", true},
		{"two languages have bare links", []wxrEntry{
			plItem(100, "post", "https://example.com/?p=100", "en", ""), plItem(101, "post", "https://example.com/?p=101", "fr", ""),
			plItem(102, "post", "https://example.com/?p=102&lang=de", "de", "")}, "de", false},
		{"the language that has bare links has some with lang=", []wxrEntry{
			plItem(100, "post", "https://example.com/?p=100", "en", ""), plItem(101, "post", "https://example.com/?p=101&lang=en", "en", ""),
			plItem(102, "post", "https://example.com/?p=102&lang=de", "de", "")}, "de", false},
		{"a language has links with a path", []wxrEntry{
			plItem(100, "post", "https://example.com/?p=100", "fr", ""), plItem(101, "post", "https://example.com/a/", "en", ""),
			plItem(102, "post", "https://example.com/de/b/", "de", "")}, "en", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			def, told := plImport(t, "", terms, tt.items...).index().polylang().defaultLanguage()
			if def.Slug != tt.want || told != tt.told {
				t.Errorf("the default language is %s, told %v, want %s, %v", def.Slug, told, tt.want, tt.told)
			}
		})
	}
	items := []wxrEntry{
		plItem(100, "post", "https://example.com/?p=100", "en", ""), plItem(101, "post", "https://example.com/?p=101&lang=fr", "fr", ""),
		plItem(102, "post", "https://example.com/?p=102&lang=de", "de", "")}
	s, _ := proposeFrom(t, plWXR("", terms, items...), nil, nil)
	if s.Site.Language != "en" || s.Site.PrefixDefaultLanguage {
		t.Errorf("site.language is %q, prefixed %v", s.Site.Language, s.Site.PrefixDefaultLanguage)
	}
}

func TestPolylangWithoutLanguageTerms(t *testing.T) {
	// A WXR of one post type has the languages of the items only, with no locale.
	items := []wxrEntry{
		plItem(1, "page", "https://example.com/fr/a/", "fr", "pll_x"),
		plItem(2, "page", "https://example.com/a/", "en", "pll_x"),
		plItem(3, "page", "https://example.com/b/", "en", ""),
	}
	items[0].terms[0].name = "Fran&amp;ais"
	m := plImport(t, "", nil, items...).index().polylang()
	sameStrings(t, "the languages", languageSlugs(m), []string{"fr", "en"})
	if l := m.Lang("fr"); l.Name != "Fran&ais" || l.Locale != "" || l.Term != nil {
		t.Errorf("the language fr is %+v", l)
	}
	if g := m.PostGroup(2); g == nil || len(g.Members) != 2 || g.Members[0].Lang != "fr" {
		t.Errorf("the group of the post 2 is %+v", g)
	}
	if got := noteTexts(m); len(got) != 0 {
		t.Errorf("the notes are %q", got)
	}
	if _, _, ok := m.TermLanguage("category", 1); ok {
		t.Error("a term has a language without a group of terms")
	}
}

func TestPolylangNone(t *testing.T) {
	imp := plImport(t, "", nil, plItem(1, "post", "https://example.com/a/", "", ""))
	m := imp.index().polylang()
	if len(m.Languages()) != 0 || len(m.notes) != 0 || m.ItemLanguage(imp.WXR.Post(1)) != "" {
		t.Errorf("a site without Polylang has %v, %v", languageSlugs(m), noteTexts(m))
	}
}

func TestPolylangBrokenInput(t *testing.T) {
	terms := []string{
		plLanguageXML(3, "en", "English", "en_US"),
		plTermXML(4, "language", "fr", "Français", "a:1:{s:6:\"locale\";s:99:\"x\";}"), // the length is wrong
		plTermXML(5, "language", "de", "Deutsch", "de_DE"),                             // not serialized
		wxrTerm{id: 20, taxonomy: "category", slug: "a", name: "A"}.xml(),
		wxrTerm{id: 21, taxonomy: "category", slug: "b", name: "B"}.xml(),
		wxrTerm{id: 22, taxonomy: "post_tag", slug: "c", name: "C"}.xml(),
		wxrTerm{id: 21, taxonomy: "genre", slug: "g", name: "G", parent: ""}.xml(),
		// 99 is not in the WXR, "x" is not a number, 21 is in the categories and in the genres, and 22 is in the group before.
		plGroupXML("term_translations", "pll_t1", phpS("en"), phpI(20), phpS("fr"), phpS("x"), phpS("de"), phpI(99)),
		plGroupXML("term_translations", "pll_t2", phpS("en"), phpI(21), phpS("fr"), phpI(20), phpS("sync"), phpA()),
		// The group of a term is a group of the other term before: 22 has fr.
		plGroupXML("term_translations", "pll_t3", phpS("en"), phpI(22), phpS("fr"), phpI(22)),
		plGroupXML("post_translations", "pll_p1", phpS("en"), phpI(1), phpS("fr"), phpI(2), phpS("de"), phpI(77), phpS("sync"), phpA(), phpS("en2"), phpI(5)),
		plGroupXML("post_translations", "pll_p2", phpS("en"), phpS("y")),
	}
	items := []wxrEntry{
		plItem(1, "post", "https://example.com/a/", "en", "pll_p1"),
		plItem(2, "post", "https://example.com/fr/b/", "en", "pll_p1"), // listed as fr in the group, and in en twice
		plItem(3, "post", "https://example.com/c/", "fr", "pll_p2"),
		plItem(4, "post", "https://example.com/d/", "", "pll_p2"),
		plItem(5, "post", "https://example.com/e/", "en", ""),
	}
	items[4].terms = append(items[4].terms, wxrTermRef{"language", "fr", "fr"}, wxrTermRef{"post_translations", "pll_a", "pll_a"},
		wxrTermRef{"post_translations", "pll_b", "pll_b"})
	imp := plImport(t, "", terms, items...)
	m := imp.index().polylang()

	got := strings.Join(noteTexts(m), "\n")
	for _, want := range []string{
		"the description of the term cannot be read, so it is left out: the value of \"description\": byte",
		"the description of the term is not a serialized array, so it is left out",
		"the translation group of terms names 1 term that the WXR does not have: 99; they are left out",
		"the translation group of terms names 1 language with an ID that is not a number; they are left out",
		"the translation group of terms names 1 term that already have a language; the first is used",
		"the translation group of terms has terms of 2 taxonomies; it is one group for each taxonomy here",
		"the translation group of posts names 1 post that the WXR does not have: 77",
		"the translation group of posts names 1 post in a language that is not the language of their items: 2",
		"the translation group of posts names 1 language with an ID that is not a number; they are left out",
		"the item is in the translation group \"pll_p1\" of Polylang with the item 1, which has the same language \"en\"; it is in no group",
		"the item is in the translation group \"pll_p2\" of Polylang, but has no language; it is in no group",
		"the item has the languages \"en\" and \"fr\" of Polylang; the first is used",
		"the item is in the translation groups \"pll_a\" and \"pll_b\" of Polylang; the first is used",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the notes do not have %q:\n%s", want, got)
		}
	}
	if l := m.Lang("fr"); l == nil || l.Locale != "" {
		t.Errorf("the language fr is %+v", l)
	}
	if m.PostGroup(2) != nil || m.PostGroup(1) == nil || len(m.PostGroup(1).Members) != 1 {
		t.Errorf("the groups are %+v and %+v", m.PostGroup(1), m.PostGroup(2))
	}
	if m.ItemLanguage(imp.WXR.Post(5)) != "en" || m.PostGroup(5) == nil || m.PostGroup(5).Name != "pll_a" {
		t.Errorf("the item 5 is in %q, group %+v", m.ItemLanguage(imp.WXR.Post(5)), m.PostGroup(5))
	}
	// The first group that names a term gives it its language; the category and the genre of ID 21 both get it.
	for _, tt := range []struct {
		taxonomy string
		id       int64
		lang     string
		group    string
	}{{"category", 20, "en", "pll_t1"}, {"category", 21, "en", "pll_t2"}, {"genre", 21, "en", "pll_t2"}, {"post_tag", 22, "en", "pll_t3"}} {
		lang, group, ok := m.TermLanguage(tt.taxonomy, tt.id)
		if !ok || lang != tt.lang || group.Name != tt.group || group.Taxonomy != tt.taxonomy {
			t.Errorf("the language of the term %d of %s is %q in %+v, %v", tt.id, tt.taxonomy, lang, group, ok)
		}
	}
	if len(m.termGroups) != 4 {
		t.Errorf("the groups of terms are %+v, want 4: the two of pll_t2 are one for each taxonomy", m.termGroups)
	}
}

func TestPolylangLanguageLimit(t *testing.T) {
	var terms []string
	for i := range maxPolylangLanguages + 6 {
		terms = append(terms, plLanguageXML(i+1, fmt.Sprintf("l%d", i), fmt.Sprintf("L%d", i), "en_US"))
	}
	items := []wxrEntry{plItem(1, "post", "https://example.com/a/", "l0", ""), plItem(2, "post", "https://example.com/b/", "l70", ""),
		plItem(3, "post", "https://example.com/c/", "extra", "")}
	m := plImport(t, "", terms, items...).index().polylang()
	if len(m.Languages()) != maxPolylangLanguages || m.Lang("l63") == nil || m.Lang("l64") != nil {
		t.Errorf("there are %d languages", len(m.Languages()))
	}
	if !m.Dropped("l64") || !m.Dropped("l69") || !m.Dropped("extra") || m.Dropped("l0") {
		t.Error("the languages over the limit are not told")
	}
	sameStrings(t, "the notes", noteTexts(m), []string{
		"skipped: the WXR has 72 languages of Polylang over the limit of 64; the others are not imported, and nor are their items and terms",
	})
	if lang, ok := m.postLang[2]; !ok || lang != "l70" {
		t.Errorf("the language of the item 2 is %q, %v: it is told, though the language is not imported", lang, ok)
	}
}

// A group has one member in each language that is imported, so the work over the members of a group is bounded by the limit;
// the items and the terms of the languages over the limit keep their language, and are left out.
func TestPolylangGroupsLeaveOutLanguagesOverTheLimit(t *testing.T) {
	var terms []string
	for i := range maxPolylangLanguages + 6 {
		terms = append(terms, plLanguageXML(i+1, fmt.Sprintf("l%d", i), fmt.Sprintf("L%d", i), "en_US"))
	}
	for i := range 6 {
		terms = append(terms, wxrTerm{id: 500 + i, taxonomy: "category", slug: fmt.Sprintf("c%d", i), name: "C"}.xml())
	}
	terms = append(terms, plTermXML(900, "term_translations", "pll_t", "pll_t", phpA(
		phpS("l0"), phpI(500), phpS("l1"), phpI(501), phpS("l64"), phpI(502), phpS("l65"), phpI(503), phpS("l70"), phpI(504))))
	items := []wxrEntry{
		plItem(1, "page", "https://example.com/a/", "l0", "pll_g"), plItem(2, "page", "https://example.com/b/", "l1", "pll_g"),
		plItem(3, "page", "https://example.com/c/", "l64", "pll_g"), plItem(4, "page", "https://example.com/d/", "l70", "pll_g"),
		plItem(5, "page", "https://example.com/e/", "extra", "pll_g"),
	}
	m := plImport(t, "", terms, items...).index().polylang()
	if g := m.PostGroup(1); g == nil || len(g.Members) != 2 || m.PostGroup(3) != nil || m.PostGroup(5) != nil {
		t.Errorf("the group of the post 1 is %+v, the groups of 3 and 5 are %v and %v", g, m.PostGroup(3), m.PostGroup(5))
	}
	for post, lang := range map[int64]string{3: "l64", 4: "l70", 5: "extra"} {
		if m.postLang[post] != lang || !m.Dropped(lang) {
			t.Errorf("the language of the post %d is %q", post, m.postLang[post])
		}
	}
	lang, g, ok := m.TermLanguage("category", 502)
	if !ok || lang != "l64" || len(g.Members) != 2 {
		t.Errorf("the language of the category 502 is %q in %+v, %v: it has the language, and the group has no member over the limit", lang, g, ok)
	}
}

func TestPolylangDescriptionOverTheLimit(t *testing.T) {
	// A description of more than phpserialize.MaxBytes is not read, and the rest is.
	keys := make([]string, 0, 100000)
	for i := range 100000 {
		keys = append(keys, phpS(fmt.Sprintf("junk-key-%d", i)), phpI(i))
	}
	big := phpA(keys...)
	if len(big) <= phpserialize.MaxBytes {
		t.Fatalf("the description is %d bytes", len(big))
	}
	terms := []string{plLanguageXML(1, "en", "English", "en_US"), plTermXML(2, "post_translations", "pll_p1", "pll_p1", big)}
	m := plImport(t, "", terms, plItem(1, "post", "https://example.com/a/", "en", "pll_p1")).index().polylang()
	if len(m.Languages()) != 1 || len(m.notes) != 1 || !strings.Contains(m.notes[0].msg, "cannot be read") {
		t.Errorf("the notes are %q", noteTexts(m))
	}
}

// plBig writes a WXR of n posts in n/2 translation groups, n/2 categories in groups of terms that all name one more category,
// and the items of a language each.
func plBig(n int) string {
	var b strings.Builder
	b.WriteString(head + "<title>Site</title>\n<link>https://example.com</link>\n")
	b.WriteString(plLanguageXML(1, "en", "English", "en_US") + plLanguageXML(2, "fr", "Français", "fr_FR"))
	hot := n + 1000000
	for i := range n / 2 {
		b.WriteString(wxrTerm{id: i + 1, taxonomy: "category", slug: fmt.Sprintf("c%d", i), name: "C"}.xml())
	}
	for j := range 50 {
		b.WriteString(plTermXML(hot, "tax"+strconv.Itoa(j), "same", "same", ""))
	}
	for i := range n / 2 {
		b.WriteString(plTermXML(2000000+i, "term_translations", fmt.Sprintf("pll_t%d", i), "g",
			phpA(phpS("en"), phpI(i+1), phpS("fr"), phpI(hot))))
		b.WriteString(plTermXML(3000000+i, "post_translations", fmt.Sprintf("pll_p%d", i), "g",
			phpA(phpS("en"), phpI(2*i+1), phpS("fr"), phpI(2*i+2))))
	}
	for i := range n {
		lang := []string{"en", "fr"}[i%2]
		b.WriteString(plItem(i+1, "post", fmt.Sprintf("https://example.com/%s/p%d/", lang, i), lang, fmt.Sprintf("pll_p%d", i/2)).xml())
	}
	b.WriteString(tail)
	return b.String()
}

// TestPolylangLinear reads the WXR of twice the size as long as one: the time of the second is not much more than twice the time of
// the first.
func TestPolylangLinear(t *testing.T) {
	n := 20000
	if raceEnabled {
		n = 4000
	}
	smallWXR, smallRep := readString(t, "big.xml", plBig(n))
	largeWXR, largeRep := readString(t, "big.xml", plBig(2*n))
	read := func(e *wxr.Export, rep *Report, n int) time.Duration {
		start := time.Now()
		m := readPolylang(New("big.xml", e, rep).index())
		d := time.Since(start)
		if len(m.Languages()) != 2 || len(m.groups) != n/2 {
			t.Fatalf("the model has %d languages and %d groups", len(m.Languages()), len(m.groups))
		}
		return d
	}
	// The sizes take turns, so that a load on the machine slows both; a reading that is quadratic is about 4 times as long
	// at every attempt.
	var small, large time.Duration
	for range 3 {
		small, large = time.Hour, time.Hour
		for range 3 {
			small = min(small, read(smallWXR, smallRep, n))
			large = min(large, read(largeWXR, largeRep, 2*n))
		}
		t.Logf("%d items took %v, and %d took %v", n, small, 2*n, large)
		if float64(large)/float64(small) <= 3.2 || large <= 20*time.Millisecond {
			return
		}
	}
	t.Errorf("reading %d items took %v and reading %d took %v: %.1f times as long, want about 2", n, small, 2*n, large,
		float64(large)/float64(small))
}

func TestPolylangRecordsAreOneLine(t *testing.T) {
	terms := []string{plLanguageXML(1, "en", "English", "en_US")}
	items := []wxrEntry{plItem(1, "post", "https://example.com/a/", "en", ""), plItem(2, "post", "https://example.com/b/", "x@y.example", "")}
	items[1].terms = append(items[1].terms, wxrTermRef{"language", "b@c.example", "b"})
	m := plImport(t, "", terms, items...).index().polylang()
	for _, n := range m.notes {
		if strings.Contains(n.msg, "@") || strings.Contains(n.msg, "\n") {
			t.Errorf("the note %q has an @ or a line break", n.msg)
		}
	}
	if len(m.notes) == 0 {
		t.Error("the item of two languages is not recorded")
	}
}

func TestProposeRecordsThePolylangNotes(t *testing.T) {
	terms := []string{
		plLanguageXML(1, "en", "English", "en_US"), plTermXML(2, "post_translations", "pll_p1", "pll_p1", "a:1:{s:3:\"abc\";s:9:\"x\";}"),
		plGroupXML("post_translations", "pll_p2", phpS("en"), phpI(77)),
	}
	_, imp := proposeFrom(t, plWXR("", terms, plItem(1, "post", "https://example.com/a/", "en", "pll_p2")), nil, nil)
	var got []string
	for _, e := range imp.Report.Notes() {
		if strings.Contains(e.Message, "translation group") || strings.Contains(e.Message, "description of the term") {
			got = append(got, fmt.Sprintf("%s %s: %s", e.Kind, e.Source.what(), e.Message))
		}
	}
	if len(got) != 2 || !strings.Contains(got[0]+got[1], "names 1 post that the WXR does not have: 77") ||
		!strings.Contains(got[0]+got[1], "the description of the term cannot be read, so it is left out") {
		t.Errorf("the report has %q", got)
	}
}
