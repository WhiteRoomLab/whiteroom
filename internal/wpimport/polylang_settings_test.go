package wpimport

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
)

// plStrings writes the translations of the strings of a language (the termmeta of Polylang 3.4 and later): a list of pairs.
func plStrings(pairs ...[2]string) [2]string {
	var kv []string
	for i, p := range pairs {
		kv = append(kv, phpI(i), phpA(phpI(0), phpS(p[0]), phpI(1), phpS(p[1])))
	}
	return [2]string{plStringsMetaKey, phpA(kv...)}
}

// plProposed reads the WXR of plSample with the channel, and with fr and de given the termmeta, and proposes the settings.
func plProposed(t *testing.T, channel string, edit func(terms []string, items []wxrEntry) ([]string, []wxrEntry)) (*Settings, *Import) {
	t.Helper()
	terms, items := plSample()
	terms[1] = plLanguageXML(4, "fr", "Français", "fr_FR", plStrings(
		[2]string{"Other", "Autre"}, [2]string{"Site Title", "Titre du site"}, [2]string{"The tagline", "Le slogan"}))
	if edit != nil {
		terms, items = edit(terms, items)
	}
	return proposeFrom(t, plWXR(channel, terms, items...), nil, nil)
}

func TestProposeLanguages(t *testing.T) {
	s, imp := plProposed(t, "<language>ja</language>\n", nil)
	want := map[string]LanguageSettings{
		"en": {Code: "en"},
		"fr": {Code: "fr", Name: "Titre du site", Tagline: "Le slogan"},
		"de": {Code: "de"},
	}
	if !reflect.DeepEqual(s.Languages, want) {
		t.Errorf("languages = %+v, want %+v", s.Languages, want)
	}
	if st := s.Site; st.Language != "en" || st.PrefixDefaultLanguage || st.Name != "Site Title" || st.Tagline != "The tagline" {
		t.Errorf("the site is %+v", st)
	}
	got := strings.Join(settingsEntries(imp.Report), "\n")
	for _, w := range []string{
		`review: channel: the WXR has the languages of Polylang: "en", "fr", "de"; languages gives the language code of each, and the name and the tagline of the site in each but the default language -> /languages`,
		`review: term 3 (language "English"): the language "en" of Polylang is "en" here, made of its slug; check languages.en.code -> /languages`,
		`review: term 4 (language "Français"): the language "fr" of Polylang is "fr" here, made of its slug; check languages.fr.code -> /languages`,
		`review: term 3 (language "English"): the WXR does not say the default language of Polylang; it is the language "en" here, the only language whose links in the old site have no language code, so site.language is "en"; the language of the WXR is "ja", which is that of the screen of the person who exported it; check it -> /defaultLanguage`,
		`review: term 5 (language "Deutsch"): the name of the site in the language "de" of Polylang is not in the WXR; enter languages.de.name -> /name/de`,
		`review: term 5 (language "Deutsch"): the tagline of the site in the language "de" of Polylang is not in the WXR; enter languages.de.tagline if the site had one -> /tagline/de`,
	} {
		if !strings.Contains(got, w) {
			t.Errorf("the entries do not have\n%s\nbut they are\n%s", w, got)
		}
	}
	if strings.Contains(got, "languages.fr.name") {
		t.Errorf("the entries ask for a name that the strings have:\n%s", got)
	}
	// The written settings read back as they are.
	var b strings.Builder
	if err := s.WriteJSON(&b); err != nil {
		t.Fatal(err)
	}
	back, err := ReadSettings("settings.json", []byte(b.String()))
	if err != nil || !reflect.DeepEqual(back, s) {
		t.Errorf("the settings read back as %+v, %v", back, err)
	}
}

func TestProposeLanguagesWithPrefixedDefault(t *testing.T) {
	// The default language has its code in the links too, so no language is told to be the default: the first is.
	s, imp := plProposed(t, "", func(terms []string, items []wxrEntry) ([]string, []wxrEntry) {
		for i := range items {
			if items[i].terms != nil && items[i].terms[0].nicename == "en" {
				items[i].link = strings.Replace(items[i].link, "example.com/", "example.com/en/", 1)
			}
		}
		return terms, items
	})
	if st := s.Site; st.Language != "en" || !st.PrefixDefaultLanguage {
		t.Errorf("site.language is %q and prefixDefaultLanguage %v, want en and true", st.Language, st.PrefixDefaultLanguage)
	}
	got := strings.Join(settingsEntries(imp.Report), "\n")
	for _, w := range []string{
		`the language "en" here, the first language of the WXR, as the links do not tell it, so site.language is "en"; check it -> /defaultLanguage`,
		`the old site had the language code in the URLs of its default language, "/en/"; site.prefixDefaultLanguage is true -> /prefixDefaultLanguage`,
	} {
		if !strings.Contains(got, w) {
			t.Errorf("the entries do not have\n%s\nbut they are\n%s", w, got)
		}
	}
}

func TestProposeLanguagesByTheLinks(t *testing.T) {
	// The default language is the one language whose links have no code, whichever it is; a language with no link to tell by is
	// not counted as one that has no code.
	prefixed := func(nicename string) func(terms []string, items []wxrEntry) ([]string, []wxrEntry) {
		return func(terms []string, items []wxrEntry) ([]string, []wxrEntry) {
			for i := range items {
				if items[i].terms != nil && items[i].terms[0].nicename == nicename {
					items[i].link = strings.Replace(items[i].link, "example.com/", "example.com/"+nicename+"/", 1)
				}
				if items[i].terms != nil && items[i].terms[0].nicename == "fr" {
					items[i].link = "https://example.com/?p=1"
				}
			}
			return terms, items
		}
	}
	// fr has no link with a path, and en has its code in its links: de is the default language.
	s, _ := plProposed(t, "", func(terms []string, items []wxrEntry) ([]string, []wxrEntry) {
		terms, items = prefixed("en")(terms, items)
		for i := range items {
			if items[i].terms != nil && items[i].terms[0].nicename == "de" {
				items[i].link = strings.Replace(items[i].link, "/de/", "/", 1)
			}
		}
		return terms, items
	})
	if s.Site.Language != "de" || s.Site.PrefixDefaultLanguage {
		t.Errorf("site.language is %q, prefixDefaultLanguage %v, want de, false", s.Site.Language, s.Site.PrefixDefaultLanguage)
	}
	if s.Languages["de"].Name != "" || s.Languages["en"].Name != "" || s.Languages["fr"].Name != "Titre du site" {
		t.Errorf("the names are %+v", s.Languages)
	}
}

func TestProposeCode(t *testing.T) {
	for _, tt := range []struct {
		slug, locale, code string
		fromLocale, drops  bool
	}{
		{"en", "en_US", "en", false, false},
		{"pt-br", "pt_BR", "pt-BR", false, false},
		{"jp", "ja_JP", "ja-JP", true, false},
		{"de", "de_DE_formal", "de", false, false},
		{"de-formal", "de_DE_formal", "de", false, true},
		{"fr", "de_DE_formal", "de-DE", true, true},
		{"zh-hant", "zh_TW", "zh-Hant", false, false},
		{"ja", "garbage!", "ja", false, false},
		{"ja", "", "ja", false, false},
		{"x", "", "", false, false},
		{"xx1", "", "", false, false},
		{"x", "ja_JP", "ja-JP", true, false},
	} {
		code, fromLocale, drops := proposeCode(&plLang{Slug: tt.slug, Locale: tt.locale})
		if code != tt.code || fromLocale != tt.fromLocale || drops != tt.drops {
			t.Errorf("proposeCode(%q, %q) = %q, %v, %v, want %q, %v, %v", tt.slug, tt.locale, code, fromLocale, drops, tt.code, tt.fromLocale, tt.drops)
		}
	}
}

func TestProposeLanguagesNeedsInput(t *testing.T) {
	// A language whose code cannot be made is empty and recorded; the strings that cannot be read are recorded too.
	s, imp := plProposed(t, "", func(terms []string, items []wxrEntry) ([]string, []wxrEntry) {
		terms[2] = plLanguageXML(5, "d1", "Deutsch", "x", [2]string{plStringsMetaKey, "a:1:{i:0;i:1;}x"})
		for i := range items {
			if items[i].terms != nil && items[i].terms[0].nicename == "de" {
				items[i].terms[0] = wxrTermRef{"language", "d1", "d1"}
			}
		}
		return terms, items
	})
	if got := s.Languages["d1"]; got != (LanguageSettings{}) {
		t.Errorf("the language d1 is %+v", got)
	}
	got := strings.Join(settingsEntries(imp.Report), "\n")
	for _, w := range []string{
		`the language "d1" of Polylang has no language code: its slug is not one, and nor is its locale "x"; enter languages.d1.code -> /languages`,
		`the name of the site in the language "d1" of Polylang is not in the WXR; enter languages.d1.name -> /name`,
	} {
		if !strings.Contains(got, w) {
			t.Errorf("the entries do not have\n%s\nbut they are\n%s", w, got)
		}
	}
	var unreadable bool
	for _, e := range imp.Report.Entries() {
		if e.Source.Meta == plStringsMetaKey {
			unreadable = strings.Contains(e.Message, "the translations of the strings of the language cannot be read")
		}
	}
	if !unreadable {
		t.Error("the strings that cannot be read are not recorded")
	}
}

func TestReadSettingsLanguages(t *testing.T) {
	s, err := ReadSettings("settings.json", []byte(`{"site": {"language": "en", "prefixDefaultLanguage": true},
		"languages": {"en": {"code": "en"}, "pt/br": {"code": "pt-BR", "name": "N", "tagline": "T"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]LanguageSettings{"en": {Code: "en"}, "pt/br": {Code: "pt-BR", Name: "N", Tagline: "T"}}
	if !reflect.DeepEqual(s.Languages, want) || !s.Site.PrefixDefaultLanguage {
		t.Errorf("settings = %+v", s)
	}
	for in, want := range map[string]string{
		`{"languages": {"en": {"code": "en", "colour": "x"}}}`: "/languages/en/colour: unknown key",
		`{"languages": {"en": {"code": 1}}}`:                   "/languages/en/code: expected string, got number",
		`{"languages": []}`:                                    "/languages: expected object, got array",
		`{"site": {"prefixDefaultLanguage": "yes"}}`:           "/site/prefixDefaultLanguage: expected boolean, got string",
	} {
		_, err := ReadSettings("settings.json", []byte(in))
		if got := errorLines(t, err); len(got) != 1 || got[0] != want {
			t.Errorf("ReadSettings(%s) = %q, want %q", in, got, want)
		}
	}
	// A file from before the languages has none.
	old, err := ReadSettings("settings.json", []byte(`{"site": {"language": "ja"}}`))
	if err != nil || len(old.Languages) != 0 {
		t.Errorf("an old file reads as %+v, %v", old, err)
	}
}

// plSiteSettings are the corrected settings of plSample.
func plSiteSettings() *Settings {
	s := entrySettings()
	s.Site.Name, s.Site.Language = "Site Title", "en"
	s.Site.Tagline = "The tagline"
	s.URLs = URLSettings{}
	s.Languages = map[string]LanguageSettings{
		"en": {Code: "en"},
		"fr": {Code: "fr", Name: "Titre du site", Tagline: "Le slogan"},
		"de": {Code: "de", Name: "Seitentitel"},
	}
	return s
}

// plPlanned reads plSample, edited, and plans it: the entries and the media.
func plPlanned(t *testing.T, s *Settings, edit func(items []wxrEntry)) *Import {
	t.Helper()
	terms, items := plSample()
	if edit != nil {
		edit(items)
	}
	imp := plImport(t, "", terms, items...)
	if err := imp.PlanEntries(s, nil); err != nil {
		t.Fatal(err)
	}
	if err := imp.PlanMedia(); err != nil {
		t.Fatal(err)
	}
	return imp
}

func TestSiteLanguages(t *testing.T) {
	s := plSiteSettings()
	s.Site.FrontPage, s.Site.PostsPage = 100, 110
	imp := plPlanned(t, s, nil)
	site, err := imp.Site(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := func(post int64) string { return lookupID(t, imp, post) }
	if want := []string{"en", "fr", "de"}; !slices.Equal(site.Languages, want) || site.DefaultLanguage != "en" || site.PrefixDefaultLanguage {
		t.Errorf("the languages are %v, the default %q, prefixed %v", site.Languages, site.DefaultLanguage, site.PrefixDefaultLanguage)
	}
	wantNames := content.Localized{"en": "Site Title", "fr": "Titre du site", "de": "Seitentitel"}
	if !reflect.DeepEqual(site.Name, wantNames) || !reflect.DeepEqual(site.Tagline, content.Localized{"en": "The tagline", "fr": "Le slogan"}) {
		t.Errorf("the name is %v, the tagline %v", site.Name, site.Tagline)
	}
	// The pages of the translation group of the page that the settings name are those of the other languages.
	if want := (content.Localized{"en": id(100), "fr": id(101), "de": id(102)}); !reflect.DeepEqual(site.FrontPage, want) {
		t.Errorf("the front page is %v, want %v", site.FrontPage, want)
	}
	if want := (content.Localized{"en": id(110), "fr": id(111)}); !reflect.DeepEqual(site.PostsPage, want) {
		t.Errorf("the posts page is %v, want %v", site.PostsPage, want)
	}
	if err := site.Validate(imp.Ref); err != nil {
		t.Errorf("Validate = %v", err)
	}
	for post, want := range map[int64]string{100: "en", 101: "fr", 102: "de", 201: "fr", 300: "en"} {
		if r, ok := imp.Ref(content.RefEntry, id(post)); !ok || r.Language != want {
			t.Errorf("the language of the entry of item %d is %q, %v, want %q", post, r.Language, ok, want)
		}
	}
	if len(imp.unplanned) != 0 {
		t.Errorf("the items that are not planned are %v", imp.unplanned)
	}
	// What it makes can be written and read as the site.
	doc, err := site.MarshalSettings()
	if err != nil {
		t.Fatal(err)
	}
	schema, err := site.MarshalSchema()
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := content.LoadSite(content.SiteFile{Name: "site/settings.json", Data: doc}, content.SiteFile{Name: "site/schema.yaml", Data: schema}, imp.Ref)
	if err != nil || !reflect.DeepEqual(loaded, site) {
		t.Errorf("the site loads as %+v, %v", loaded, err)
	}
}

func TestSiteLanguagesDefaultSecond(t *testing.T) {
	// The default language comes first, and the others in the order of the WXR.
	s := plSiteSettings()
	s.Site.Language, s.Site.Name, s.Site.Tagline = "fr", "Titre du site", "Le slogan"
	s.Languages["fr"] = LanguageSettings{Code: "fr"}
	s.Languages["en"] = LanguageSettings{Code: "en", Name: "Site Title", Tagline: "The tagline"}
	s.Site.FrontPage = 101
	imp := plPlanned(t, s, nil)
	site, err := imp.Site(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"fr", "en", "de"}; !slices.Equal(site.Languages, want) || site.DefaultLanguage != "fr" {
		t.Errorf("the languages are %v, the default %q", site.Languages, site.DefaultLanguage)
	}
	if site.Name["fr"] != "Titre du site" || site.Name["en"] != "Site Title" || len(site.FrontPage) != 3 {
		t.Errorf("the name is %v, the front page %v", site.Name, site.FrontPage)
	}
	// An item with no language is in the default language.
	if r, _ := imp.Ref(content.RefEntry, lookupID(t, imp, 300)); r.Language != "fr" {
		t.Errorf("the language of the item with none is %q, want fr", r.Language)
	}
}

func TestSiteLanguageErrorsOfPolylang(t *testing.T) {
	for _, tt := range []struct {
		name string
		edit func(s *Settings)
		want string
	}{
		{"a code that is not one", func(s *Settings) { s.Languages["fr"] = LanguageSettings{Code: "xx_YY", Name: "N"} },
			`/languages/fr/code: invalid language code "xx_YY": use a language tag such as "ja", "en-US" or "zh-Hant"`},
		{"no code", func(s *Settings) { s.Languages["fr"] = LanguageSettings{Name: "N"} },
			`/languages/fr/code: the language code is missing: enter one such as "ja" or "en-US"`},
		{"two languages of one code", func(s *Settings) { s.Languages["de"] = LanguageSettings{Code: "fr", Name: "N"} },
			`/languages/de/code: the language code "fr" is also that of the language "fr": languages have different codes, and variants such as de_DE_formal have the code of the language without them`},
		{"a default that is none", func(s *Settings) { s.Site.Language = "ja" },
			`/site/language: site.language "ja" is not the language code of a language in languages: use the code of the default language`},
		{"no name", func(s *Settings) { s.Languages["fr"] = LanguageSettings{Code: "fr"} },
			`/languages/fr/name: missing value; every language of the site needs one`},
		{"a name of the default", func(s *Settings) { s.Languages["en"] = LanguageSettings{Code: "en", Name: "X"} },
			`/languages/en/name: the default language has the name of the site in site.name: leave this empty`},
		{"a tagline of the default", func(s *Settings) { s.Languages["en"] = LanguageSettings{Code: "en", Tagline: "X"} },
			`/languages/en/tagline: the default language has the tagline of the site in site.tagline: leave this empty`},
		{"a language that is not in the WXR", func(s *Settings) { s.Languages["xx"] = LanguageSettings{Code: "it", Name: "N"} },
			`/languages/xx: "xx" is not the slug of a language of Polylang in the WXR`},
		{"a language with no entry", func(s *Settings) { delete(s.Languages, "de") },
			`/languages: the language "de" of the WXR has no entry; add languages.de with its language code`},
		{"no languages at all", func(s *Settings) { s.Languages = nil },
			`/languages: the language "en" of the WXR has no entry; add languages.en with its language code`},
		{"a bad tagline", func(s *Settings) { s.Languages["fr"] = LanguageSettings{Code: "fr", Name: "N", Tagline: "a\nb"} },
			`/languages/fr/tagline: `},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := plSiteSettings()
			tt.edit(s)
			imp := plPlanned(t, s, nil)
			site, err := imp.Site(s, nil)
			if site != nil || err == nil {
				t.Fatalf("Site = %v, %v, want an error", site, err)
			}
			got := errorLines(t, err)
			// The first error, or the only one: each is said once, at the place in the settings.
			var found []string
			for _, line := range got {
				if strings.HasPrefix(line, tt.want) {
					found = append(found, line)
				}
			}
			if len(found) != 1 {
				t.Errorf("the errors are %q, want one that begins %q", got, tt.want)
			}
			if tt.name != "no languages at all" && tt.name != "a language with no entry" && len(got) != 1 {
				t.Errorf("the errors are %q, want only one", got)
			}
		})
	}
}

// The errors of the other languages are said with the one of a language that is wrong.
func TestSiteLanguageErrorsOfPolylangAreAllSaid(t *testing.T) {
	for _, tt := range []struct {
		name string
		edit func(s *Settings)
		want []string
	}{
		{"a code that is not one, and a missing name", func(s *Settings) {
			s.Languages["fr"] = LanguageSettings{Code: "xx_YY", Name: "N"}
			s.Languages["de"] = LanguageSettings{Code: "de"}
		}, []string{
			`/languages/de/name: missing value; every language of the site needs one`,
			`/languages/fr/code: invalid language code "xx_YY": use a language tag such as "ja", "en-US" or "zh-Hant"`,
		}},
		{"a default that is none, and a code that is not one", func(s *Settings) {
			s.Site.Language = "ja"
			s.Languages["fr"] = LanguageSettings{Code: "xx_YY", Name: "N"}
		}, []string{
			`/languages/fr/code: invalid language code "xx_YY": use a language tag such as "ja", "en-US" or "zh-Hant"`,
			`/site/language: site.language "ja" is not the language code of a language in languages: use the code of the default language`,
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := plSiteSettings()
			tt.edit(s)
			_, err := plPlanned(t, s, nil).Site(s, nil)
			got := errorLines(t, err)
			slices.Sort(got)
			if len(got) != len(tt.want) {
				t.Fatalf("the errors are %q, want ones that begin %q", got, tt.want)
			}
			for i := range tt.want {
				if !strings.HasPrefix(got[i], tt.want[i]) {
					t.Errorf("the errors are %q, want ones that begin %q", got, tt.want)
					break
				}
			}
		})
	}
}

func TestSiteLanguagesLeaveOutPages(t *testing.T) {
	// The French front page is in the trash, so the French posts page of the translation group has no front page to go with.
	s := plSiteSettings()
	s.Site.FrontPage, s.Site.PostsPage = 100, 110
	imp := plPlanned(t, s, func(items []wxrEntry) {
		items[1].status = "trash"
		items[2].status = "trash"
	})
	site, err := imp.Site(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(site.FrontPage) != 1 || len(site.PostsPage) != 1 || site.FrontPage["en"] == "" || site.PostsPage["en"] == "" {
		t.Errorf("the front page is %v, the posts page %v, want those of en only", site.FrontPage, site.PostsPage)
	}
	var found []string
	for _, e := range imp.Report.Entries() {
		if e.Target.File == "site/settings.json" {
			found = append(found, fmt.Sprintf("%s: %s -> %s", e.Kind, e.Message, e.Target.Pointer))
		}
	}
	sameSet(t, "the entries", found, []string{
		`skipped: the front page in the language "fr", page 101, is not imported -> /frontPage/fr`,
		`skipped: the front page in the language "de", page 102, is not imported -> /frontPage/de`,
		`skipped: the posts page in the language "fr" is left out: the site has no front page in that language -> /postsPage/fr`,
	})
	if err := site.Validate(imp.Ref); err != nil {
		t.Errorf("Validate = %v", err)
	}

	// A posts page that the settings name keeps the error, which is at the setting that the person can change.
	s.Site.PostsPage = 111
	_, err = imp.Site(s, nil)
	if got := errorLines(t, err); len(got) != 1 || !strings.HasPrefix(got[0], "/site/postsPage: not allowed while the front page of fr shows the latest posts") {
		t.Errorf("Site with the posts page of a language with no front page = %q", got)
	}
}

func TestSiteLanguagesOfTheNamedPage(t *testing.T) {
	// The page that the settings name is the page of its own language, and one in no group is alone.
	s := plSiteSettings()
	s.Site.FrontPage = 111 // fr; its group has en 110 and no de
	imp := plPlanned(t, s, nil)
	site, err := imp.Site(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := func(post int64) string { return lookupID(t, imp, post) }
	if want := (content.Localized{"fr": id(111), "en": id(110)}); !reflect.DeepEqual(site.FrontPage, want) {
		t.Errorf("the front page is %v, want %v", site.FrontPage, want)
	}
}

func TestPlanEntriesLanguages(t *testing.T) {
	s := plSiteSettings()
	delete(s.Languages, "fr")
	s.Languages["de"] = LanguageSettings{Code: "not a code"}
	imp := plPlanned(t, s, nil)
	if want := map[int64]string{101: "fr", 111: "fr", 201: "fr", 102: "de", 202: "de"}; !reflect.DeepEqual(imp.unplanned, want) {
		t.Errorf("the items that are not planned are %v, want %v", imp.unplanned, want)
	}
	for _, post := range []int64{101, 111, 201, 102, 202} {
		if _, _, ok := imp.IDs.Lookup(Object{Kind: ObjectPost, ID: post}); ok {
			t.Errorf("the item %d has an ID", post)
		}
	}
	for _, post := range []int64{100, 110, 200, 300} {
		if _, _, ok := imp.IDs.Lookup(Object{Kind: ObjectPost, ID: post}); !ok {
			t.Errorf("the item %d has no ID", post)
		}
	}
	if n := imp.Report.count(); n != 0 {
		t.Errorf("planning added %d entries to the report", n)
	}
	// A second plan starts again.
	s = plSiteSettings()
	if err := imp.PlanEntries(s, nil); err != nil || len(imp.unplanned) != 0 {
		t.Errorf("PlanEntries again = %v, with %v not planned", err, imp.unplanned)
	}
}

func TestImportPointerOfLanguages(t *testing.T) {
	s := &Settings{Site: SiteSettings{Language: "en"}, Languages: map[string]LanguageSettings{
		"en": {Code: "en"}, "fr": {Code: "fr"}, "pt/br": {Code: "pt-BR"}, "pt": {Code: "pt-BR"},
	}}
	for in, want := range map[string]string{
		"/name/en":      "/site/name",
		"/name/fr":      "/languages/fr/name",
		"/tagline/fr":   "/languages/fr/tagline",
		"/name/pt-BR":   "/languages/pt/name",
		"/name/xx":      "/site/name",
		"/name":         "/site/name",
		"/frontPage/fr": "/site/frontPage",
	} {
		if got := importPointer(in, s); got != want {
			t.Errorf("importPointer(%q) = %q, want %q", in, got, want)
		}
	}
}

// WordPress keeps the title and the tagline escaped, and Polylang keeps the original and the translation of them so: the
// channel has them once decoded by XML.
func TestProposeLanguagesEscapedTexts(t *testing.T) {
	terms, items := plSample()
	terms[1] = plLanguageXML(4, "fr", "Français", "fr_FR", plStrings(
		[2]string{"Bob&#039;s &amp; Co", "Chez Bob &amp; L&#039;&#233;quipe"}, [2]string{"Tea &amp; cake", "C&#039;est &quot;&#231;a&quot;"}))
	in := plWXR("", terms, items...)
	in = strings.Replace(in, "<title>Site Title</title>", "<title>Bob&#039;s &amp; Co</title>", 1)
	in = strings.Replace(in, "<description>The tagline</description>", "<description>Tea &amp; cake</description>", 1)
	s, _ := proposeFrom(t, in, nil, nil)
	if st := s.Site; st.Name != "Bob's & Co" || st.Tagline != "Tea & cake" {
		t.Errorf("the site is %+v", st)
	}
	if fr := s.Languages["fr"]; fr.Name != "Chez Bob & L'équipe" || fr.Tagline != `C'est "ça"` {
		t.Errorf("languages.fr = %+v", fr)
	}
}

// The default language of a site that has every language in its paths is not told by the one link with a query: the rule of the
// plain permalinks is for a site whose links have no path.
func TestProposeLanguagesPrefixedLinkWithQuery(t *testing.T) {
	terms, _ := plSample()
	items := []wxrEntry{
		plItem(100, "post", "https://example.com/en/a/", "en", ""),
		plItem(101, "post", "https://example.com/fr/b/", "fr", ""),
		plItem(102, "post", "https://example.com/de/c/", "de", ""),
		plItem(103, "book", "https://example.com/de/?book=d", "de", ""),
	}
	s, imp := proposeFrom(t, plWXR("", terms, items...), nil, nil)
	if s.Site.Language != "en" || !s.Site.PrefixDefaultLanguage {
		t.Errorf("site.language is %q and prefixDefaultLanguage %v, want en and true", s.Site.Language, s.Site.PrefixDefaultLanguage)
	}
	got := strings.Join(settingsEntries(imp.Report), "\n")
	for _, w := range []string{
		`the language "en" here, the first language of the WXR, as the links do not tell it, so site.language is "en"; check it -> /defaultLanguage`,
		`the old site had the language code in the URLs of its default language, "/en/"; site.prefixDefaultLanguage is true -> /prefixDefaultLanguage`,
	} {
		if !strings.Contains(got, w) {
			t.Errorf("the entries do not have\n%s\nbut they are\n%s", w, got)
		}
	}
}

// Languages in the settings of a WXR that has no sign of Polylang are all said to be wrong, and nothing else is said about the
// languages.
func TestSiteLanguagesOfAWXRWithoutPolylang(t *testing.T) {
	s := entrySettings()
	s.URLs = URLSettings{}
	s.Languages = map[string]LanguageSettings{"en": {Code: "en"}, "fr": {Code: "fr", Name: "N"}}
	items := []wxrEntry{{id: 10, typ: "post", title: "A", name: "a", link: "https://example.com/a/"}}
	imp := plImport(t, "", nil, items...)
	if err := imp.PlanEntries(s, nil); err != nil {
		t.Fatal(err)
	}
	if err := imp.PlanMedia(); err != nil {
		t.Fatal(err)
	}
	site, err := imp.Site(s, nil)
	if site != nil || err == nil {
		t.Fatalf("Site = %v, %v, want an error", site, err)
	}
	var got []string
	for _, line := range errorLines(t, err) {
		if strings.HasPrefix(line, "/languages") || strings.HasPrefix(line, "/site/language") {
			got = append(got, line)
		}
	}
	slices.Sort(got)
	want := []string{
		`/languages/en: "en" is not the slug of a language of Polylang in the WXR`,
		`/languages/fr: "fr" is not the slug of a language of Polylang in the WXR`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("the errors are %q, want %q", got, want)
	}
}
