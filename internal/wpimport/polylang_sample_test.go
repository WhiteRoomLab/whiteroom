package wpimport

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/siteplan"
)

// polylangOut holds the golden files of TestPolylangSample, which go test -update writes, as entriesOut does for entries.xml.
const polylangOut = "testdata/out-polylang"

func polylangSampleDefs(t *testing.T) *content.Site {
	t.Helper()
	defs := new(content.Site)
	if err := defs.UnmarshalSchema(readTestdata(t, "polylang-schema.yaml")); err != nil {
		t.Fatal(err)
	}
	return defs
}

// polylangSampleInput is polylang.xml and the file of its three attachments, which are one file that the languages share.
func polylangSampleInput() entriesInput {
	return entriesInput{wxr: "polylang.xml", files: map[string][]byte{"2026/10/office.png": testPNG(64, 32, 1)}, media: 1}
}

// correctPolylangSettings makes the changes that the person who imports makes in the file that the proposal wrote: the time
// zone, the page of the posts, the code of Portuguese, which the proposal made of its slug, and its name and tagline, which the
// strings of Polylang have only as an empty translation; the address of the special mail tag of the form; and the place of
// each menu, which the WXR does not have.
func correctPolylangSettings(t *testing.T, s *Settings) {
	t.Helper()
	wantLanguages := map[string]LanguageSettings{
		"ja": {Code: "ja"}, "en": {Code: "en", Name: "Sample Site", Tagline: "A multilingual sample"}, "pt": {Code: "pt"},
	}
	if !reflect.DeepEqual(s.Languages, wantLanguages) || s.Site.Language != "ja" || s.Site.PrefixDefaultLanguage || s.Site.TimeZone != "" ||
		s.Site.FrontPage != 10 || s.Site.PostsPage != 0 {
		t.Fatalf("the proposal is not what the corrections are for: %+v, %+v", s.Site, s.Languages)
	}
	if addr, ok := s.MailTags["_site_admin_email"]; !ok || addr != "" || len(s.MailTags) != 1 {
		t.Fatalf("the proposal has the mail tags %v, want only _site_admin_email with no address", s.MailTags)
	}
	wantMenus := map[string]MenuSettings{"menu-ja": {Language: "ja", Locations: []string{}}, "menu-en": {Language: "en", Locations: []string{}}}
	if !reflect.DeepEqual(s.Menus, wantMenus) {
		t.Fatalf("the proposal has the menus %v, want %v: the language of each, and no location", s.Menus, wantMenus)
	}
	if got := s.Fields["post"]["edition"]; got != "edition" {
		t.Fatalf("the proposal has the custom fields %v, want edition to be the field edition", s.Fields)
	}
	s.Site.TimeZone = "Asia/Tokyo"
	s.Site.PostsPage = 13
	s.Languages["pt"] = LanguageSettings{Code: "pt-BR", Name: "Site de exemplo", Tagline: "Um site de exemplo em vários idiomas"}
	s.MailTags["_site_admin_email"] = "admin@example.jp"
	s.Menus["menu-ja"] = MenuSettings{Language: "ja", Locations: []string{"header"}}
	s.Menus["menu-en"] = MenuSettings{Language: "en", Locations: []string{"header"}}
}

// polylangEntry is what an entry of polylang.xml is, as the WXR and the rules say: the language, the translation group, which
// is that of the lowest item that is imported in it, and the path that the site gives the entry. old is the path of its link
// if the entry is not at it.
type polylangEntry struct {
	post int64
	lang string
	lead int64
	path string
	old  string
}

// polylangEntries are the 22 items of polylang.xml that become entries: all are published. The pages 10 to 20 and the posts 101 to 151.
var polylangEntries = []polylangEntry{
	// Home, in the three languages: the language home is the path of the language, which for Portuguese is not its old /pt/.
	{10, "ja", 10, "/", ""}, {11, "en", 10, "/en/", ""}, {12, "pt-BR", 10, "/pt-br/", "/pt/"},
	// The posts page, and the page of the company in two languages, and a page that is in none.
	{13, "ja", 13, "/blog/", ""}, {14, "en", 13, "/en/blog-2/", ""},
	{15, "ja", 15, "/about/", ""}, {16, "en", 15, "/en/about-2/", ""},
	// The English page has a parent in Japanese, so it is at the top.
	{18, "ja", 18, "/about/company/", ""}, {19, "en", 18, "/en/company-2/", "/en/about/company-2/"},
	{20, "ja", 20, "/privacy/", ""},
	// Three translations, two, and none; one in Portuguese only.
	{101, "ja", 101, "/2026/10/welcome/", ""}, {102, "en", 101, "/en/2026/10/welcome-2/", ""},
	{103, "pt-BR", 101, "/pt-br/2026/10/welcome-3/", "/pt/2026/10/welcome-3/"},
	{111, "ja", 111, "/2026/10/guide/", ""}, {112, "en", 111, "/en/2026/10/guide-2/", ""},
	{121, "ja", 121, "/2026/10/solo-post/", ""},
	{122, "pt-BR", 122, "/pt-br/2026/10/so-em-pt/", "/pt/2026/10/so-em-pt/"},
	// The group of two Japanese items: the second is in a group of its own, and the English item is with the first.
	{131, "ja", 131, "/2026/10/dup-a/", ""}, {132, "ja", 132, "/2026/10/dup-b/", ""}, {133, "en", 131, "/en/2026/10/dup-a-2/", ""},
	// The group that names an item that the WXR does not have, and an item with no language at all.
	{141, "ja", 141, "/2026/10/pending-translation/", ""}, {151, "ja", 151, "/2026/10/no-language/", ""},
}

// polylangTerm is a term of polylang.xml: its language and the translation group, as the lowest term of the group that is
// imported; the slug of that term is lead.
type polylangTerm struct {
	taxonomy, slug, lang, lead string
}

var polylangTerms = []polylangTerm{
	{"category", "news", "ja", "news"}, {"category", "news-en", "en", "news"}, {"category", "noticias", "pt-BR", "news"},
	{"category", "columns", "ja", "columns"}, {"category", "columns-en", "en", "columns"},
	{"category", "memo", "ja", "memo"}, {"category", "sub-news-en", "en", "sub-news-en"},
	{"post_tag", "diary", "ja", "diary"}, {"post_tag", "diary-en", "en", "diary"},
	{"post_tag", "solo", "ja", "solo"}, {"post_tag", "note", "ja", "note"}, {"post_tag", "plain", "ja", "plain"},
	// The taxonomy that Polylang does not translate: its terms are in the default language.
	{"series", "series", "ja", "series"}, {"series", "part-1", "ja", "part-1"},
}

// polylangCopies are the copies that the entries made of the terms of that taxonomy: the English post uses the child and the
// Portuguese one the parent, so English has both, with the parent of the copy of the child that of the copy of the parent, and
// Portuguese has one.
var polylangCopies = []struct{ slug, lang, parent string }{{"series", "en", ""}, {"part-1", "en", "series"}, {"series", "pt-BR", ""}}

// checkPolylangEntries checks the language, the translation group and the path of every entry against polylangEntries, and that
// the table has every item that is not an attachment, a form or an item of a menu.
func checkPolylangEntries(t *testing.T, r *entriesRun) {
	t.Helper()
	inTable := make(map[int64]bool)
	for _, e := range polylangEntries {
		inTable[e.post] = true
		d := docOf(r.docs, e.post)
		if d == nil {
			t.Errorf("no entry for the item %d", e.post)
			continue
		}
		path, err := r.loaded.EntryPath(&d.Entry, &d.Revision, r.imp.PathRef)
		if want := plGroupKey(r.imp, e.lead); d.Entry.Language != e.lang || d.Entry.TranslationGroup != want || d.Entry.Status != content.StatusPublished ||
			err != nil || path != e.path {
			t.Errorf("the entry of the item %d is %q, in the group of %s, %q, with the path %q, %v; want %q, the group %s, published, and %q",
				e.post, d.Entry.Language, d.Entry.TranslationGroup, d.Entry.Status, path, err, e.lang, want, e.path)
		}
	}
	for i := range r.imp.WXR.Items {
		it := &r.imp.WXR.Items[i]
		if it.Type != "attachment" && it.Type != formType && it.Type != menuItemType && !inTable[it.ID] {
			t.Errorf("the item %d (%s) is not in the table", it.ID, it.Type)
		}
	}
	if len(r.docs) != len(polylangEntries) {
		t.Errorf("%d entries were given, want %d", len(r.docs), len(polylangEntries))
	}
	// A translation group has no two entries of a language, whichever the lead.
	seen := make(map[[2]string]int64)
	for _, d := range r.docs {
		k := [2]string{d.Entry.TranslationGroup, d.Entry.Language}
		if other, ok := seen[k]; ok {
			t.Errorf("the items %d and %d are in the group %s in the language %s", other, d.Post, k[0], k[1])
		}
		seen[k] = d.Post
	}
}

// checkPolylangLinks checks that the link in the body of a post goes to the page that the language of the post has: the post in
// Japanese to the page in Japanese, and the post in English to the page that links to in English.
func checkPolylangLinks(t *testing.T, r *entriesRun) {
	t.Helper()
	for _, tt := range []struct{ post, page int64 }{{101, 15}, {102, 16}} {
		_, page, _ := r.imp.IDs.Lookup(Object{Kind: ObjectPost, ID: tt.page})
		d := docOf(r.docs, tt.post)
		if body := r.golden["revisions/"+d.RevisionID+".json"]; !strings.Contains(body, `"entry":"`+page+`"`) {
			t.Errorf("the body of the post %d does not link to the page %d, %s: %s", tt.post, tt.page, page, body)
		}
	}
}

// checkPolylangSynced checks that the field that has one value in every translation is recorded where it differs, once: in the
// English post, which has another year than the Japanese one that comes first, and not in the Portuguese one, which has the same.
func checkPolylangSynced(t *testing.T, r *entriesRun) {
	t.Helper()
	const text = "a field with translatable: false has one value in every translation"
	first := docOf(r.docs, 101)
	for post, want := range map[int64]int{101: 0, 102: 1, 103: 0} {
		d := docOf(r.docs, post)
		var got []string
		for _, line := range itemLines(r.imp.Report, post) {
			if strings.Contains(line, text) {
				got = append(got, line)
			}
		}
		wantLine := fmt.Sprintf("review: the value differs from that of the translation in ja, revisions/%s.json; %s -> revisions/%s.json#/fields/edition", first.RevisionID, text, d.RevisionID)
		if len(got) != want || (want == 1 && got[0] != wantLine) {
			t.Errorf("the report about the item %d has %q, want %d line like %q", post, got, want, wantLine)
		}
	}
}

// checkPolylangTerms checks the language and the translation group of each term of the documents that were read back.
func checkPolylangTerms(t *testing.T, r *entriesRun, site *siteplan.Site) {
	t.Helper()
	if len(site.Terms) != len(polylangTerms)+len(polylangCopies) {
		t.Errorf("%d terms were made, want %d and the %d copies", len(site.Terms), len(polylangTerms), len(polylangCopies))
	}
	termOf := func(taxonomy, slug string) *content.Term {
		_, id, ok := r.imp.IDs.Lookup(TermObject(r.imp.WXR.TermBySlug(taxonomy, slug)))
		if !ok || site.Terms[id] == nil {
			t.Fatalf("the term %s %q was not made", taxonomy, slug)
		}
		return &site.Terms[id].V
	}
	groups := make(map[string]string)
	for _, w := range polylangTerms {
		term := termOf(w.taxonomy, w.slug)
		if term.Language != w.lang || term.TranslationGroup != termOf(w.taxonomy, w.lead).TranslationGroup {
			t.Errorf("the term %s %q is in %q and the group %s, want %q and the group of %q", w.taxonomy, w.slug, term.Language, term.TranslationGroup, w.lang, w.lead)
		}
		if other, ok := groups[term.TranslationGroup]; ok && other != w.taxonomy+" "+w.lead {
			t.Errorf("the groups of %s and of %s %q are one", other, w.taxonomy, w.lead)
		}
		groups[term.TranslationGroup] = w.taxonomy + " " + w.lead
	}
	copyOf := func(slug, lang string) *content.Term {
		id := r.imp.IDs.NewID(content.RefTerm, TermObject(r.imp.WXR.TermBySlug("series", slug)).key()+"\x00language\x00"+lang)
		if site.Terms[id] == nil {
			t.Fatalf("the copy of the term series %q in %s was not made", slug, lang)
		}
		return &site.Terms[id].V
	}
	for _, w := range polylangCopies {
		c, o := copyOf(w.slug, w.lang), termOf("series", w.slug)
		wantParent := ""
		if w.parent != "" {
			wantParent = copyOf(w.parent, w.lang).ID
		}
		if c.Language != w.lang || c.TranslationGroup != o.TranslationGroup || c.Slug != o.Slug || c.Name != o.Name || c.Parent != wantParent || c.ID == o.ID {
			t.Errorf("the copy of the term series %q in %s is %+v, want the group and the name of %+v and the parent %q", w.slug, w.lang, c, o, wantParent)
		}
	}
	for post, want := range map[int64]string{101: termOf("series", "part-1").ID, 102: copyOf("part-1", "en").ID, 103: copyOf("series", "pt-BR").ID} {
		if got := docOf(r.docs, post).Revision.Terms["series"]; !slices.Equal(got, []string{want}) {
			t.Errorf("the series of the item %d is %v, want %s", post, got, want)
		}
	}
	if p := termOf("category", "sub-news-en").Parent; p != "" {
		t.Errorf("the parent of the category in English is %q, which is a category in Japanese: it is at the top", p)
	}
}

// checkPolylangMedia checks that the three attachments, one of each language, are one medium, which has each of their texts.
func checkPolylangMedia(t *testing.T, r *entriesRun, site *siteplan.Site, resolved []siteplan.Redirect) {
	t.Helper()
	if len(site.Media) != 1 {
		t.Fatalf("%d media were made, want 1", len(site.Media))
	}
	id := ""
	for _, post := range []int64{301, 302, 303} {
		kind, got, ok := r.imp.IDs.Lookup(Object{Kind: ObjectPost, ID: post})
		if !ok || kind != content.RefMedia || (id != "" && got != id) {
			t.Errorf("the attachment %d is %v %q, %v, want the medium %q", post, kind, got, ok, id)
		}
		id = got
	}
	m := site.Media[id].V
	if m.Alt["ja"] != "オフィスの外観" || m.Alt["en"] != "The office building" || m.Alt["pt-BR"] != "O prédio do escritório" ||
		m.Caption["ja"] != "本社のオフィスです。" || m.Caption["en"] != "The head office." || len(m.Caption) != 2 {
		t.Errorf("the medium has the alt text %v and the caption %v", m.Alt, m.Caption)
	}
	wantServed(t, r.redirects, resolved, "/wp-content/uploads/2026/10/office.png", id, "/files/"+id)
}

// checkPolylangMenus checks the two menus, one of each language, whose items are those of the language and without the
// switcher of languages.
func checkPolylangMenus(t *testing.T, r *entriesRun) {
	t.Helper()
	if len(r.menus) != 2 {
		t.Fatalf("Menus gave %d menus, want 2", len(r.menus))
	}
	run := &menuRun{imp: r.imp, site: r.loaded, names: make(map[string]string)}
	for _, post := range []int64{10, 11, 15, 16} {
		_, id, _ := r.imp.IDs.Lookup(Object{Kind: ObjectPost, ID: post})
		run.names[id] = fmt.Sprintf("entry %d", post)
	}
	for taxonomy, slug := range map[string]string{"10": "news", "11": "news-en"} {
		_, id, _ := r.imp.IDs.Lookup(TermObject(r.imp.WXR.TermBySlug("category", slug)))
		run.names[id] = "term " + taxonomy
	}
	byLanguage := make(map[string]content.Menu)
	for _, m := range r.menus {
		if m.Location != "header" {
			t.Errorf("the menu %q is at %q, want header", m.Title, m.Location)
		}
		byLanguage[m.Language] = m
	}
	sameStrings(t, "the items of the menu in Japanese", run.outline(byLanguage["ja"].Items), []string{`"ホーム" -> entry 10`, `"会社案内" -> entry 15`, `"お知らせ" -> term 10`})
	sameStrings(t, "the items of the menu in English", run.outline(byLanguage["en"].Items), []string{`"Home" -> entry 11`, `"About us" -> entry 16`, `"News" -> term 11`})
}

// checkPolylangForm checks the form: its texts are in the three languages, and the consent has the policy that the page of the link
// has in each language that it is translated into.
func checkPolylangForm(t *testing.T, r *entriesRun) {
	t.Helper()
	if len(r.forms) != 1 {
		t.Fatalf("Forms gave %d forms, want 1", len(r.forms))
	}
	f := r.forms[0]
	if want := []string{"info@example.jp", "admin@example.jp"}; !slices.Equal(f.Notify, want) {
		t.Errorf("the form notifies %q, want %q", f.Notify, want)
	}
	for _, code := range r.loaded.Languages {
		if f.SubmitLabel[code] != "送信する" || f.Message[code] != "送信しました。" {
			t.Errorf("the form has the button %q and the message %q in %s", f.SubmitLabel[code], f.Message[code], code)
		}
	}
	var policy content.Localized
	for _, field := range f.Fields {
		if field.Type == content.FormConsent {
			policy = field.Policy
		}
	}
	ids := make(map[string]string)
	for _, post := range []int64{15, 16} {
		_, ids[fmt.Sprint(post)], _ = r.imp.IDs.Lookup(Object{Kind: ObjectPost, ID: post})
	}
	if want := (content.Localized{"ja": ids["15"], "en": ids["16"]}); !reflect.DeepEqual(policy, want) {
		t.Errorf("the policy of the consent is %v, want %v: the page and its translation in English, and none in Portuguese", policy, want)
	}
}

// checkPolylangRedirects checks where the old addresses of the languages go: the links that the new site does not have, the
// home pages and ?lang= of each language, and ?p= of the entries of every language, to the entry that the old address was.
func checkPolylangRedirects(t *testing.T, r *entriesRun, resolved []siteplan.Redirect) {
	t.Helper()
	for _, e := range polylangEntries {
		d := docOf(r.docs, e.post)
		path, err := r.loaded.EntryPath(&d.Entry, &d.Revision, r.imp.PathRef)
		if err != nil {
			t.Fatal(err)
		}
		wantServed(t, r.redirects, resolved, fmt.Sprintf("/?p=%d", e.post), d.Entry.ID, path)
		if e.old != "" {
			wantServed(t, r.redirects, resolved, e.old, d.Entry.ID, path)
		}
	}
	// The WXR has no link of a term: the old archive of the category in Portuguese is at its new path after the old /pt/.
	_, noticias, _ := r.imp.IDs.Lookup(TermObject(r.imp.WXR.TermBySlug("category", "noticias")))
	wantServed(t, r.redirects, resolved, "/pt/category/noticias/", noticias, "/pt-br/category/noticias/")
	for _, target := range []string{"/pt/category/news/", "/en/category/news-en/", "/category/news/"} {
		if rd, ok := resolveOld(r.redirects, target); ok {
			t.Errorf("a request for %s is served by %+v, want no redirect", target, rd)
		}
	}
	for _, tt := range []struct {
		target string
		post   int64
		path   string
	}{{"/?lang=ja", 10, "/"}, {"/?lang=en", 11, "/en/"}, {"/?lang=pt", 12, "/pt-br/"}} {
		_, id, _ := r.imp.IDs.Lookup(Object{Kind: ObjectPost, ID: tt.post})
		wantServed(t, r.redirects, resolved, tt.target, id, tt.path)
	}
	// The paths of Japanese and English, whose languages have the code of their old paths, are those of the links: no redirect.
	for _, e := range polylangEntries {
		if e.old != "" {
			continue
		}
		d := docOf(r.docs, e.post)
		path, _ := r.loaded.EntryPath(&d.Entry, &d.Revision, r.imp.PathRef)
		if rd, ok := resolveOld(r.redirects, path); ok {
			t.Errorf("a request for %s, the path of the entry of the item %d, is served by %+v, want no redirect", path, e.post, rd)
		}
	}
}

// checkPolylangNotes checks the report of the import: each thing that is wrong in polylang.xml is recorded once, and nothing is
// said of what is right.
func checkPolylangNotes(t *testing.T, propose, imported string) {
	t.Helper()
	count := func(text, want string) int { return strings.Count(text, want) }
	for _, tt := range []struct {
		name, text, want string
		n                int
	}{
		{"the item in a group with another of its language", propose, `item 132 (post "重複の記事 B"): the item is in the translation group "pll_6b1e3c9a6fc1a" of Polylang with the item 131, which has the same language "ja"; it is in no group`, 1},
		{"the group of posts that names an item that is not in the WXR", propose, "names 1 post that the WXR does not have: 999", 1},
		{"the group of terms that names a term that is not in the WXR", propose, "names 1 term that the WXR does not have: 99; they are left out", 1},
		{"the name of the site in Portuguese", propose, `enter languages.pt.name`, 1},
		{"the language of the WXR", propose, `the language of the WXR is "en-US", which is that of the screen of the person who exported it`, 1},
		{"the language switchers", imported, "the language switcher of Polylang", 2},
		{"the field that differs between translations", imported, "a field with translatable: false has one value in every translation", 1},
		{"the item with no language", imported, `1 item of the post type post have no language of Polylang`, 1},
	} {
		if got := count(tt.text, tt.want); got != tt.n {
			t.Errorf("%s: the report has %d lines with %q, want %d", tt.name, got, tt.want, tt.n)
		}
	}
}

// TestPolylangSample proposes the settings of polylang.xml, a WXR of a site with three languages in Polylang, corrects them as a
// person does, imports it, and compares the files with the golden files in testdata/out-polylang. It checks that the entries
// and the terms have their languages and translation groups, and that what was imported passes the checks that the build runs
// across the documents, among them that a translation group has one entry or term of a language.
func TestPolylangSample(t *testing.T) {
	defs := polylangSampleDefs(t)
	settings, file, report := entriesProposal(t, "polylang.xml", defs)
	if again, againFile, againReport := entriesProposal(t, "polylang.xml", defs); !reflect.DeepEqual(again, settings) || againFile != file || againReport != report {
		t.Error("the proposals of two imports of polylang.xml differ")
	}
	golden := map[string]string{"settings.json": file, "propose.txt": report}
	correctPolylangSettings(t, settings)
	in := polylangSampleInput()
	r := runEntries(t, in, settings, defs)
	maps.Copy(golden, r.golden)

	checkPolylangEntries(t, r)
	checkPolylangLinks(t, r)
	checkPolylangSynced(t, r)
	checkSecrets(t, r.imp, golden, 0, 2)
	checkPolylangForm(t, r)
	checkPolylangMenus(t, r)
	// Every published entry is at the path of its link, but the entries whose language has another path, and the page whose parent is
	// in another language: those are in the table, and they are the exceptions here.
	except := make(map[int64]string)
	for _, e := range polylangEntries {
		if e.old != "" {
			except[e.post] = e.path
		}
	}
	if counts := checkSampleEntries(t, r.imp, r.loaded, r.docs, except); counts.paths != len(polylangEntries) || counts.protected != 0 {
		t.Errorf("%d paths were compared and %d items are private or have a password, want %d and 0", counts.paths, counts.protected, len(polylangEntries))
	}

	// The same input gives the same files and the same report, from another import.
	if again := runEntries(t, in, settings, defs); !maps.Equal(again.golden, r.golden) || entriesText(t, again.imp, again.docs) != entriesText(t, r.imp, r.docs) {
		t.Error("two imports of polylang.xml with the same settings differ")
	}

	// What was imported is what the build accepts: no problem across the entities, no warning, no loop of redirects.
	resolved := checkSampleRedirects(t, r.loaded, golden)
	site := sampleSite(t, r.loaded, golden)
	checkPolylangTerms(t, r, site)
	checkPolylangMedia(t, r, site, resolved)
	checkPolylangRedirects(t, r, resolved)
	checkPolylangNotes(t, golden["propose.txt"], golden["import.txt"])
	checkPolylangGroupCheckFires(t, r, golden)

	if *update {
		if err := os.RemoveAll(polylangOut); err != nil {
			t.Fatal(err)
		}
	}
	names := slices.Sorted(maps.Keys(golden))
	for _, name := range names {
		checkGolden(t, filepath.Join(polylangOut, filepath.FromSlash(name)), golden[name])
	}
	if got := goldenFiles(t, polylangOut); !slices.Equal(got, names) {
		t.Errorf("%s has %q, want %q", polylangOut, got, names)
	}
}

// checkPolylangGroupCheckFires shows that the check across the entities of the build sees what it is for: with a second entry of
// a language put into a translation group, and a second term, it has a problem for each.
func checkPolylangGroupCheckFires(t *testing.T, r *entriesRun, golden map[string]string) {
	t.Helper()
	site := sampleSite(t, r.loaded, golden)
	entry := func(post int64) *siteplan.Entry {
		_, id, _ := r.imp.IDs.Lookup(Object{Kind: ObjectPost, ID: post})
		return site.Entries[id]
	}
	entry(111).E.TranslationGroup = entry(101).E.TranslationGroup
	_, id, _ := r.imp.IDs.Lookup(TermObject(r.imp.WXR.TermBySlug("category", "columns")))
	_, other, _ := r.imp.IDs.Lookup(TermObject(r.imp.WXR.TermBySlug("category", "news")))
	site.Terms[id].V.TranslationGroup = site.Terms[other].V.TranslationGroup
	problems, _, _ := sampleProblems(t, site)
	var entries, terms int
	for _, p := range problems {
		switch {
		case strings.Contains(p, "already has an entry in the language"):
			entries++
		case strings.Contains(p, "already has a term in the language"):
			terms++
		}
	}
	if entries != 1 || terms != 1 {
		t.Errorf("the check across the entities has %d problems of entries and %d of terms, want 1 and 1: %q", entries, terms, problems)
	}
}
