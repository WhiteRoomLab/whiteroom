package wpimport

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
)

const plUploads = "https://example.com/wp-content/uploads/"

// plAttachment is an attachment in the language and the translation group, whose file is called name in the uploads, with the
// alt and the caption.
func plAttachment(id int, lang, group, name, alt, caption string) wxrEntry {
	x := plItem(id, "attachment", "", lang, group)
	x.status = "inherit"
	x.attachmentURL = plUploads + "2026/10/" + name
	x.excerpt = caption
	x.meta = [][2]string{{"_wp_attached_file", "2026/10/" + name}}
	if alt != "" {
		x.meta = append(x.meta, [2]string{"_wp_attachment_image_alt", alt})
	}
	return x
}

func plMediaGroup(id int, slug string, langs ...string) string {
	return plTermXML(id, "post_translations", slug, slug, phpA(langs...))
}

// plMediaWXR is plSample with the attachments: the group pll_m1 of three translations of one file, the group pll_m2 of two
// attachments that are different files, and an attachment that has no language.
func plMediaWXR() (terms []string, items []wxrEntry, files map[string][]byte) {
	terms, items = plSample()
	terms = append(terms,
		plMediaGroup(901, "pll_m1", phpS("en"), phpI(500), phpS("fr"), phpI(501), phpS("de"), phpI(502)),
		plMediaGroup(902, "pll_m2", phpS("en"), phpI(510), phpS("fr"), phpI(511)),
	)
	office := testJPEG(32, 16)
	items = append(items,
		plAttachment(500, "en", "pll_m1", "office.jpg", "Office", "The office"),
		plAttachment(501, "fr", "pll_m1", "office-fr.jpg", "Bureau", "Le bureau"),
		plAttachment(502, "de", "pll_m1", "office-de.jpg", "Büro", ""),
		plAttachment(510, "en", "pll_m2", "map.jpg", "Map", ""),
		plAttachment(511, "fr", "pll_m2", "carte.jpg", "Carte", "La carte"),
		plAttachment(520, "", "", "plain.jpg", "Plain", ""),
	)
	files = map[string][]byte{
		"2026/10/office.jpg": office, "2026/10/office-fr.jpg": office, "2026/10/office-de.jpg": office,
		"2026/10/map.jpg": testJPEG(20, 10), "2026/10/carte.jpg": testJPEG(10, 20), "2026/10/plain.jpg": testJPEG(8, 8),
	}
	return terms, items, files
}

// plMedia plans and makes the media of the WXR, with the number of workers.
func plMedia(t *testing.T, s *Settings, workers int, files map[string][]byte, terms []string, items ...wxrEntry) (*Import, *content.Site, []content.Media) {
	t.Helper()
	imp, site := plPlan(t, s, nil, terms, items...)
	docs, err := imp.Media(context.Background(), site, MediaOptions{Files: filesDir(t), Uploads: uploads(files), By: mediaTestBy, Workers: workers})
	if err != nil {
		t.Fatalf("Media = %v", err)
	}
	return imp, site, docs
}

func mediaOf(docs []content.Media, id string) *content.Media {
	for i := range docs {
		if docs[i].ID == id {
			return &docs[i]
		}
	}
	return nil
}

func plMediaID(t *testing.T, imp *Import, post int64) string {
	t.Helper()
	kind, id, ok := imp.IDs.Lookup(Object{Kind: ObjectPost, ID: post})
	if !ok || kind != content.RefMedia {
		t.Fatalf("attachment %d is not a medium: %q %q %v", post, kind, id, ok)
	}
	return id
}

// plOwnMediaID is the ID that the attachment has of its own, which the plan gives before the media are merged.
func plOwnMediaID(t *testing.T, imp *Import, post int64) string {
	t.Helper()
	id, err := NewTable(Seed(imp.WXR)).Assign(Object{Kind: ObjectPost, ID: post}, content.RefMedia)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// plReportAbout returns the messages of the report that come from the item post and have the text.
func plReportAbout(imp *Import, post int64, text string) []string {
	var out []string
	for _, e := range imp.Report.Entries() {
		if e.Source.ID == post && strings.Contains(e.Message, text) {
			out = append(out, e.Message)
		}
	}
	return out
}

func localizedText(l content.Localized) string {
	var parts []string
	for k, v := range l {
		parts = append(parts, k+"="+v)
	}
	slices.Sort(parts)
	return strings.Join(parts, ",")
}

func TestPolylangMediaMerge(t *testing.T) {
	terms, items, files := plMediaWXR()
	s := plSiteSettings()
	s.Site.Logo = 501
	items = append(items, plMeta(plItem(210, "post", "https://example.com/fr/2026/01/d/", "fr", ""), "_thumbnail_id", "502"))
	imp, site, docs := plMedia(t, s, 4, files, terms, items...)

	lead := plMediaID(t, imp, 500)
	for _, post := range []int64{501, 502} {
		if got := plMediaID(t, imp, post); got != lead {
			t.Errorf("attachment %d is the medium %s, want %s of attachment 500", post, got, lead)
		}
		if _, ok := imp.Ref(content.RefMedia, plOwnMediaID(t, imp, post)); ok {
			t.Errorf("the reference of attachment %d on its own is still there", post)
		}
	}
	m := mediaOf(docs, lead)
	if m == nil {
		t.Fatalf("no medium %s in %d media", lead, len(docs))
	}
	if got, want := localizedText(m.Alt), "de=Büro,en=Office,fr=Bureau"; got != want {
		t.Errorf("alt = %s, want %s", got, want)
	}
	if got, want := localizedText(m.Caption), "en=The office,fr=Le bureau"; got != want {
		t.Errorf("caption = %s, want %s", got, want)
	}
	// One medium for the group of one file, one each for the files that differ, and one for the attachment with no language.
	if len(docs) != 4 {
		t.Errorf("%d media, want 4", len(docs))
	}
	for post, want := range map[int64]string{510: "en=Map", 511: "fr=Carte", 520: "en=Plain"} {
		id := plMediaID(t, imp, post)
		if id == lead {
			t.Errorf("attachment %d is merged", post)
		}
		if m := mediaOf(docs, id); m == nil || localizedText(m.Alt) != want {
			t.Errorf("attachment %d: medium = %+v, want the alt %s", post, m, want)
		}
	}
	if site.Logo != lead {
		t.Errorf("the logo is %s, want the medium %s", site.Logo, lead)
	}
	for post, want := range map[int64]int{500: 0, 501: 1, 502: 1, 510: 0, 511: 0} {
		if got := plReportAbout(imp, post, "is the same file as attachment 500"); len(got) != want {
			t.Errorf("attachment %d: merge records %q, want %d", post, got, want)
		}
	}

	var urls []string
	for _, u := range imp.MediaURLs() {
		urls = append(urls, fmt.Sprintf("%s %d %v", u.Path, u.Post, u.Media == lead))
	}
	for _, want := range []string{
		"/wp-content/uploads/2026/10/office.jpg 500 true",
		"/wp-content/uploads/2026/10/office-fr.jpg 501 true",
		"/wp-content/uploads/2026/10/office-de.jpg 502 true",
	} {
		if !slices.Contains(urls, want) {
			t.Errorf("MediaURLs lacks %q: %q", want, urls)
		}
	}

	if _, err := imp.Terms(site); err != nil {
		t.Fatal(err)
	}
	if _, err := imp.Authors(site); err != nil {
		t.Fatal(err)
	}
	entries, err := collectEntries(context.Background(), imp, s, site)
	if err != nil {
		t.Fatal(err)
	}
	if d := docOf(entries, 210); d == nil || d.Revision.FeaturedImage != lead {
		t.Errorf("the featured image of entry 210 is %+v, want %s", d, lead)
	}
}

func TestPolylangMediaLeadNotImported(t *testing.T) {
	terms, items, files := plMediaWXR()
	delete(files, "2026/10/office.jpg")
	imp, _, docs := plMedia(t, plSiteSettings(), 3, files, terms, items...)

	// The next lowest post of the group is the medium.
	lead := plMediaID(t, imp, 501)
	if got := plMediaID(t, imp, 502); got != lead {
		t.Errorf("attachment 502 is the medium %s, want %s of attachment 501", got, lead)
	}
	if _, _, ok := imp.IDs.Lookup(Object{Kind: ObjectPost, ID: 500}); ok {
		t.Error("attachment 500, whose file is not there, is imported")
	}
	m := mediaOf(docs, lead)
	if m == nil || localizedText(m.Alt) != "de=Büro,fr=Bureau" || localizedText(m.Caption) != "fr=Le bureau" {
		t.Errorf("medium = %+v", m)
	}
	if got := plReportAbout(imp, 500, "the attachment is not imported"); len(got) != 1 {
		t.Errorf("attachment 500: records %q, want one", got)
	}
	if got := plReportAbout(imp, 502, "is the same file as attachment 501"); len(got) != 1 {
		t.Errorf("attachment 502: records %q, want one", got)
	}
}

func TestPolylangMediaNoMemberImported(t *testing.T) {
	terms, items, files := plMediaWXR()
	for _, name := range []string{"office", "office-fr", "office-de"} {
		delete(files, "2026/10/"+name+".jpg")
	}
	imp, _, docs := plMedia(t, plSiteSettings(), 2, files, terms, items...)
	if len(docs) != 3 {
		t.Errorf("%d media, want 3", len(docs))
	}
	for _, post := range []int64{500, 501, 502} {
		if _, _, ok := imp.IDs.Lookup(Object{Kind: ObjectPost, ID: post}); ok {
			t.Errorf("attachment %d is imported", post)
		}
		if got := plReportAbout(imp, post, "the attachment is not imported"); len(got) != 1 {
			t.Errorf("attachment %d: records %q, want one", post, got)
		}
	}
}

func TestPolylangMediaDifferentFilesStay(t *testing.T) {
	terms, items, files := plMediaWXR()
	// The French attachment of the first group is another image.
	files["2026/10/office-fr.jpg"] = testJPEG(12, 6)
	imp, _, docs := plMedia(t, plSiteSettings(), 4, files, terms, items...)
	en, fr, de := plMediaID(t, imp, 500), plMediaID(t, imp, 501), plMediaID(t, imp, 502)
	if en != de || fr == en {
		t.Errorf("the media of 500, 501 and 502 are %s, %s and %s: want 500 and 502 one, and 501 its own", en, fr, de)
	}
	if m := mediaOf(docs, fr); m == nil || localizedText(m.Alt) != "fr=Bureau" || localizedText(m.Caption) != "fr=Le bureau" {
		t.Errorf("medium of 501 = %+v", m)
	}
	if m := mediaOf(docs, en); m == nil || localizedText(m.Alt) != "de=Büro,en=Office" {
		t.Errorf("medium of 500 = %+v", m)
	}
}

func TestPolylangMediaWorkersDoNotMatter(t *testing.T) {
	var first string
	for _, workers := range []int{1, 2, 3, 8} {
		terms, items, files := plMediaWXR()
		imp, _, docs := plMedia(t, plSiteSettings(), workers, files, terms, items...)
		got := mediaJSON(t, docs) + mediaState(imp) + strings.Join(entryLines(imp.Report.Entries()), "\n")
		if first == "" {
			first = got
		} else if got != first {
			t.Errorf("%d workers give\n%s\nwant\n%s", workers, got, first)
		}
	}
}

func TestPolylangMediaWithoutLanguage(t *testing.T) {
	// A site that does not translate its media: the attachments have no language, and each is a medium in the default language.
	terms, items, files := plMediaWXR()
	for i := range items {
		if items[i].typ == "attachment" {
			items[i].terms = nil
		}
	}
	imp, _, docs := plMedia(t, plSiteSettings(), 4, files, terms, items...)
	if len(docs) != 6 {
		t.Errorf("%d media, want 6", len(docs))
	}
	for post, want := range map[int64]string{500: "en=Office", 501: "en=Bureau", 502: "en=Büro"} {
		if m := mediaOf(docs, plMediaID(t, imp, post)); m == nil || localizedText(m.Alt) != want {
			t.Errorf("attachment %d: medium = %+v, want the alt %s", post, m, want)
		}
	}
}

func TestPolylangMediaLanguageNotImported(t *testing.T) {
	// An attachment in a language that is over the limit: its alt is in the default language, and the report says so.
	s, terms, items := plManyLanguages()
	items = append(items, plAttachment(4, "l64", "", "a.jpg", "Alt", ""), plAttachment(5, "l1", "", "b.jpg", "Alt b", ""))
	files := map[string][]byte{"2026/10/a.jpg": testJPEG(9, 9), "2026/10/b.jpg": testJPEG(8, 9)}
	imp, _, docs := plMedia(t, s, 2, files, terms, items...)
	if m := mediaOf(docs, plMediaID(t, imp, 4)); m == nil || localizedText(m.Alt) != "en=Alt" {
		t.Errorf("medium of 4 = %+v", m)
	}
	if m := mediaOf(docs, plMediaID(t, imp, 5)); m == nil || localizedText(m.Alt) != s.Languages["l1"].Code+"=Alt b" {
		t.Errorf("medium of 5 = %+v", m)
	}
	if got := plReportAbout(imp, 4, "of Polylang of the attachment is not imported"); len(got) != 1 {
		t.Errorf("attachment 4: records %q, want one", got)
	}
	if got := plReportAbout(imp, 5, "of Polylang of the attachment is not imported"); len(got) != 0 {
		t.Errorf("attachment 5: records %q, want none", got)
	}
}
