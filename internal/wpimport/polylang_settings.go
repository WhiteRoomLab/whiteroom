package wpimport

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/phpserialize"
	"github.com/WhiteRoomLab/whiteroom/internal/wxr"
)

// primaryLanguage returns the language of a language code, such as "pt" for "pt-BR".
func primaryLanguage(code string) string {
	lang, _, _ := strings.Cut(code, "-")
	return lang
}

// proposeCode makes the language code (6.4.5) of the language l of Polylang: its slug, in the canonical form (en, pt-br to
// pt-BR), if the language of the slug is that of its locale, and else the code that the locale makes (jp with the locale
// ja_JP is ja-JP). It returns "" if neither is a language code. dropped tells that a variant, such as formal in de_DE_formal, was
// left out, as whiteroom has no variants of languages.
func proposeCode(l *plLang) (code string, fromLocale, dropped bool) {
	slugCode, slugDropped, slugOK := siteLanguage(l.Slug)
	if l.Locale != "" {
		if localeCode, localeDropped, ok := siteLanguage(l.Locale); ok {
			if slugOK && primaryLanguage(slugCode) == primaryLanguage(localeCode) {
				return slugCode, false, slugDropped
			}
			return localeCode, true, localeDropped
		}
	}
	if slugOK {
		return slugCode, false, slugDropped
	}
	return "", false, false
}

// languageSource returns the source of a note about the language l: its term, or the channel if only the items name it.
func (imp *Import) languageSource(l *plLang) Source {
	if l.Term != nil {
		return TermSource(imp.File, l.Term)
	}
	return ChannelSource(imp.File, imp.WXR)
}

// defaultLanguage guesses the default language of Polylang, which the WXR does not say: the only language whose links in the
// old site have no language code, which Polylang does for the default language unless it is told not to, and else the first.
// With plain permalinks, which give no path to tell by, it is the only language that has links in the home with a query and
// none with lang=, and only if no language has a path prefix. A language with no published link to tell by is not counted. told
// says that the links told it.
func (m *polylangModel) defaultLanguage() (def *plLang, told bool) {
	var plain []*plLang
	prefixed := false
	for _, l := range m.langs {
		if l.Known() && l.Prefix() == "" {
			plain = append(plain, l)
		} else if l.Known() {
			prefixed = true
		}
	}
	if len(plain) == 1 {
		return plain[0], true
	}
	if len(plain) == 0 && !prefixed {
		// The links of a site with plain permalinks have no path, and only those of the languages that are not the default one
		// have lang=.
		for _, l := range m.langs {
			if l.Plain > 0 && l.Query == 0 {
				plain = append(plain, l)
			}
		}
		if len(plain) == 1 {
			return plain[0], true
		}
	}
	return m.langs[0], false
}

// proposeLanguages fills s.Languages, site.language and site.prefixDefaultLanguage from the languages of Polylang, and records
// the grounds. The language of the channel is the language of the screen of the person who exported the WXR (6.10.5), so it
// does not tell the language of the site.
func (imp *Import) proposeLanguages(s *Settings) {
	m := imp.index().polylang()
	st := &s.Site
	slugs := make([]string, len(m.langs))
	for i, l := range m.langs {
		slugs[i] = quotedText(l.Slug)
	}
	imp.channelNote(Review, settingsTarget("/languages"), "the WXR has the languages of Polylang: %s; languages gives the language code of each, and "+
		"the name and the tagline of the site in each but the default language", shownList(slugs))

	for _, l := range m.langs {
		code, fromLocale, dropped := proposeCode(l)
		s.Languages[l.Slug] = LanguageSettings{Code: code}
		key := noAt(l.Slug)
		src := imp.languageSource(l)
		switch {
		case code == "":
			imp.addNote(Review, src, settingsTarget("/languages"), "the language %s of Polylang has no language code: its slug is not one, and "+
				"nor is its locale %s; enter languages.%s.code", quotedText(l.Slug), quotedText(l.Locale), key)
		case fromLocale:
			imp.addNote(Review, src, settingsTarget("/languages"), "the language %s of Polylang is %q here, made of its locale %s as its slug "+
				"is not the code of that language; check languages.%s.code", quotedText(l.Slug), code, quotedText(l.Locale), key)
		default:
			imp.addNote(Review, src, settingsTarget("/languages"), "the language %s of Polylang is %q here, made of its slug; check languages.%s.code",
				quotedText(l.Slug), code, key)
		}
		if dropped {
			imp.addNote(Review, src, settingsTarget("/languages"), "the locale or the slug of the language %s has a variant, which is left out of %q: "+
				"whiteroom has no variants of languages", quotedText(l.Slug), code)
		}
	}

	def, told := m.defaultLanguage()
	st.Language = s.Languages[def.Slug].Code
	target := settingsTarget("/defaultLanguage")
	src := imp.languageSource(def)
	how := "the first language of the WXR, as the links do not tell it"
	if told {
		how = "the only language whose links in the old site have no language code"
	}
	msg := fmt.Sprintf("the WXR does not say the default language of Polylang; it is the language %s here, %s, so site.language is %q",
		quotedText(def.Slug), how, st.Language)
	if written := strings.TrimSpace(imp.WXR.Channel.Language); written != "" {
		if code, _, ok := siteLanguage(written); !ok || primaryLanguage(code) != primaryLanguage(st.Language) {
			msg += fmt.Sprintf("; the language of the WXR is %s, which is that of the screen of the person who exported it", quotedText(written))
		}
	}
	imp.addNote(Review, src, target, "%s; check it", msg)
	if st.Language == "" {
		imp.addNote(Review, src, target, "the default language has no language code, so enter site.language")
	}
	if def.Prefix() != "" {
		st.PrefixDefaultLanguage = true
		imp.addNote(Review, src, settingsTarget("/prefixDefaultLanguage"), "the old site had the language code in the URLs of its default language, "+
			"%s; site.prefixDefaultLanguage is true", quotedText(def.Prefix()))
	}

	ch := &imp.WXR.Channel
	for _, l := range m.langs {
		if l == def {
			continue
		}
		ls := s.Languages[l.Slug]
		ls.Name, ls.Tagline = imp.translatedSiteTexts(l)
		s.Languages[l.Slug] = ls
		at := "/name"
		if ls.Code != "" {
			at += "/" + pointerEscaper.Replace(ls.Code)
		}
		src := imp.languageSource(l)
		if ls.Name == "" {
			imp.addNote(Review, src, settingsTarget(at), "the name of the site in the language %s of Polylang is not in the WXR; enter languages.%s.name",
				quotedText(l.Slug), noAt(l.Slug))
		}
		if ls.Tagline == "" && strings.TrimSpace(ch.Description) != "" {
			imp.addNote(Review, src, settingsTarget(strings.Replace(at, "/name", "/tagline", 1)),
				"the tagline of the site in the language %s of Polylang is not in the WXR; enter languages.%s.tagline if the site had one",
				quotedText(l.Slug), noAt(l.Slug))
		}
	}
}

// translatedSiteTexts finds the translations of the title and of the description of the site in the strings of Polylang that
// the term of the language l has (termmeta _pll_strings_translations, a list of pairs of an original and its translation). A
// language without a translation gets "", which Polylang takes for the text of the original.
func (imp *Import) translatedSiteTexts(l *plLang) (name, tagline string) {
	if l.Term == nil {
		return "", ""
	}
	var meta wxr.Meta
	found := false
	for _, mt := range l.Term.Meta {
		if mt.Key == plStringsMetaKey {
			meta, found = mt, true
			break
		}
	}
	if !found || strings.TrimSpace(meta.Value) == "" {
		return "", ""
	}
	src := MetaSource(TermSource(imp.File, l.Term), meta)
	v, err := Unserialize(nil, src, meta)
	if err != nil || v.Kind != phpserialize.Array {
		why := "it is not a serialized array"
		if err != nil {
			why = firstError(err).Msg
		}
		imp.Report.Add(Note{Kind: Review, Source: src, Message: "the translations of the strings of the language cannot be read, so they are left out: " + noAt(why)})
		return "", ""
	}
	title, description := strings.TrimSpace(imp.WXR.Channel.Title), strings.TrimSpace(imp.WXR.Channel.Description)
	for _, en := range v.Array {
		pair := en.Value
		if pair.Kind != phpserialize.Array || len(pair.Array) != 2 {
			continue
		}
		original, translation := pair.Array[0].Value, pair.Array[1].Value
		if original.Kind != phpserialize.String || translation.Kind != phpserialize.String {
			continue
		}
		text := languageName(translation.Str)
		o := decodeRefs(strings.TrimSpace(original.Str))
		switch {
		case text == "":
		case o == title && name == "" && title != "":
			name = text
		case o == description && tagline == "" && description != "":
			tagline = text
		}
	}
	return name, tagline
}

// languageSet is what Site takes of the languages in the settings.
type languageSet struct {
	on bool // the site had Polylang, or the settings give languages
	// codes are the language codes of the site, the default language first.
	codes []string
	// bySlug gives the code of each language of Polylang that has a good one, by its slug; slugOf gives the slug by the code.
	bySlug, slugOf map[string]string
	defaultSlug    string // "" if site.language is the code of none
	// said are the languages of the settings that were wrong, by the key as it is in a JSON Pointer, and Site has said so;
	// defaultSaid tells the same of site.language.
	said        map[string]struct{}
	defaultSaid bool
}

// saidAbout reports whether the validation error at path, a JSON Pointer of the settings, is about what languageSet has said.
// Without a default language, which of the languages need a name is not known: the names are not said.
func (ls *languageSet) saidAbout(path string) bool {
	if path == "/site/language" {
		return ls.defaultSaid
	}
	rest, ok := strings.CutPrefix(path, "/languages/")
	if !ok {
		return false
	}
	key, field, _ := strings.Cut(rest, "/")
	if _, said := ls.said[key]; said {
		return true
	}
	return ls.defaultSaid && field == "name"
}

// languageSet reads the languages of the settings, and calls fail for each that is wrong: the key of each language of the
// WXR, the code, and the default language (6.10.5). Without Polylang, the site has the language of site.language alone.
func (imp *Import) languageSet(s *Settings, fail func(pointer, format string, args ...any)) languageSet {
	st := &s.Site
	m := imp.index().polylang()
	if imp.WXR == nil || (len(m.langs) == 0 && len(s.Languages) == 0) {
		return languageSet{codes: []string{st.Language}}
	}
	ls := languageSet{on: true, bySlug: make(map[string]string), slugOf: make(map[string]string), said: make(map[string]struct{})}
	failed := func(slug, pointer, format string, args ...any) {
		ls.said[pointerEscaper.Replace(slug)] = struct{}{}
		fail(pointer, format, args...)
	}
	for _, slug := range slices.Sorted(maps.Keys(s.Languages)) {
		switch pointer := "/languages/" + pointerEscaper.Replace(slug); {
		case m.Lang(slug) != nil:
		case m.Dropped(slug):
			failed(slug, pointer, "the language %q of Polylang is over the limit of %d languages, so it is not imported", slug, maxPolylangLanguages)
		default:
			failed(slug, pointer, "%q is not the slug of a language of Polylang in the WXR", slug)
		}
	}
	var good []string // the slugs of the languages that have a code, in the order of the WXR
	for _, l := range m.langs {
		entry, ok := s.Languages[l.Slug]
		pointer := "/languages/" + pointerEscaper.Replace(l.Slug)
		if !ok {
			failed(l.Slug, "/languages", "the language %q of the WXR has no entry; add languages.%s with its language code", l.Slug, noAt(l.Slug))
			continue
		}
		if entry.Code == "" {
			failed(l.Slug, pointer+"/code", "the language code is missing: enter one such as \"ja\" or \"en-US\"")
			continue
		}
		if err := content.CheckLanguage(entry.Code); err != nil {
			failed(l.Slug, pointer+"/code", "%s", err.Error())
			continue
		}
		if other, dup := ls.slugOf[entry.Code]; dup {
			failed(l.Slug, pointer+"/code", "the language code %q is also that of the language %q: languages have different codes, "+
				"and variants such as de_DE_formal have the code of the language without them", entry.Code, other)
			continue
		}
		ls.bySlug[l.Slug], ls.slugOf[entry.Code] = entry.Code, l.Slug
		good = append(good, l.Slug)
	}
	if len(m.langs) > 0 {
		if slug, ok := ls.slugOf[st.Language]; ok {
			ls.defaultSlug = slug
			entry := s.Languages[slug]
			pointer := "/languages/" + pointerEscaper.Replace(slug)
			if entry.Name != "" {
				failed(slug, pointer+"/name", "the default language has the name of the site in site.name: leave this empty")
			}
			if entry.Tagline != "" {
				failed(slug, pointer+"/tagline", "the default language has the tagline of the site in site.tagline: leave this empty")
			}
		} else {
			ls.defaultSaid = true
			fail("/site/language", "site.language %q is not the language code of a language in languages: use the code of the default language", st.Language)
		}
	}
	if ls.defaultSlug != "" {
		ls.codes = append(ls.codes, st.Language)
	} else {
		ls.defaultSaid = true
	}
	for _, slug := range good {
		if slug != ls.defaultSlug {
			ls.codes = append(ls.codes, ls.bySlug[slug])
		}
	}
	return ls
}

// code returns the language code that the site has for the slug of a language of Polylang, "" if the language is not one that
// the site has, and the default language for "", the slug of an item with no language.
func (ls *languageSet) code(slug string, defaultCode string) string {
	if slug == "" {
		return defaultCode
	}
	return ls.bySlug[slug]
}

// pages makes the pages of a site setting (frontPage or postsPage) of the page n of WordPress, which the settings name
// (6.6.8, 6.10.5): the page is the page of its own language (the default language if it has none), and the pages of its
// translation group are those of the languages of their items. A page that is not imported, or is not a page of the language
// that the group gives it, is left out and recorded. own is the code of the language of n.
func (imp *Import) pages(ls *languageSet, defaultCode string, n int64, pointer, what string,
	found func(n int64, kind content.RefKind, pointer, what, noun string) string) (pages content.Localized, own string) {
	id := found(n, content.RefEntry, pointer, what, "page")
	if n < 1 {
		return nil, ""
	}
	it := imp.WXR.Post(n)
	if it == nil {
		return nil, ""
	}
	m := imp.index().polylang()
	own = ls.code(m.ItemLanguage(it), defaultCode)
	pages = content.Localized{}
	if id != "" && own != "" {
		pages[own] = id
	}
	g := m.PostGroup(n)
	if g == nil {
		return pages, own
	}
	for _, mem := range g.Members {
		code := ls.code(mem.Lang, defaultCode)
		if mem.Post == n || code == "" || pages[code] != "" {
			continue
		}
		why := ""
		other := ""
		if kind, mid, ok := imp.IDs.Lookup(Object{Kind: ObjectPost, ID: mem.Post}); ok && kind == content.RefEntry {
			other = mid
		}
		r, ok := imp.Ref(content.RefEntry, other)
		switch {
		case other == "" || !ok:
			why = "is not imported"
		case r.Type != content.TypePage:
			why = "is not a page"
		case r.Language != code:
			why = fmt.Sprintf("is not in the language %q", code)
		}
		if why != "" {
			imp.addNote(Skipped, imp.postSource(mem.Post), settingsTarget("/"+pointer+"/"+pointerEscaper.Replace(code)),
				"the %s in the language %q, page %d, %s", what, code, mem.Post, why)
			continue
		}
		pages[code] = other
	}
	return pages, own
}
