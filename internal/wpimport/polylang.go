package wpimport

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/phpserialize"
	"github.com/WhiteRoomLab/whiteroom/internal/wxr"
)

// maxPolylangLanguages is the most languages of Polylang that are read: the output of the build (a list, the pages of the
// authors, the feeds and the texts of the forms of each language, 6.6.8) grows with the number of languages.
const maxPolylangLanguages = 64

// Polylang keeps the languages and their translations in four taxonomies (6.10.5).
const (
	plLanguageTax    = "language"
	plPostGroupTax   = "post_translations"
	plTermGroupTax   = "term_translations"
	plStringsMetaKey = "_pll_strings_translations"
)

// plLang is a language of Polylang.
type plLang struct {
	Slug   string // the code of Polylang, as written
	Name   string // as one line, without character references
	Locale string // "" if the description of its term has none, or none could be read
	Term   *wxr.Term

	// What the links of its published items tell of the URLs of the old site: Links is the number of the items whose link has a
	// path in the site, Dir those whose path begins with /<slug>/, Lang those whose path begins with /language/<slug>/, and
	// OtherHost those whose link has another host or port than the home, and Query those whose link is in the home and has the
	// query lang=<slug>, as Polylang writes the links of a site with plain permalinks.
	Links, Dir, Lang, OtherHost, Query int
	// Plain is the number of the items whose link is in the home and has a query without lang, as the link of the default
	// language of a site with plain permalinks has.
	Plain int
}

// Prefix returns the path at the beginning of the paths of the language in the old site: "/<slug>/", "/language/<slug>/",
// or "" if most of its links have none. It is "" also if there is no link to tell by: Known tells that.
func (l *plLang) Prefix() string {
	switch {
	case l.Dir*2 > l.Links:
		return "/" + l.Slug + "/"
	case l.Lang*2 > l.Links:
		return "/language/" + l.Slug + "/"
	}
	return ""
}

// Known reports whether some published link of the language has a path in the site, which Prefix is told from.
func (l *plLang) Known() bool { return l.Links > 0 }

// plMember is a post of a translation group, with the slug of its language.
type plMember struct {
	Post int64
	Lang string
}

// plGroup is a translation group of posts: the items that have the same post_translations term, in the order of the WXR, one
// for each language.
type plGroup struct {
	Name    string // the slug of the term, as written
	Members []plMember
}

// plTermKey is a term of the WXR, by the taxonomy and the ID.
type plTermKey struct {
	Taxonomy string
	ID       int64
}

// plTermMember is a term of a translation group of terms.
type plTermMember struct {
	Lang string
	Term plTermKey
}

// plTermGroup is a translation group of terms: the terms of one taxonomy that a term_translations term names.
type plTermGroup struct {
	Name     string // the slug of the term, as written
	Taxonomy string
	Members  []plTermMember
}

type plTermInfo struct {
	lang  string
	group int // in polylangModel.termGroups
}

// plNote is something that reading Polylang found wrong, which ProposeSettings records.
type plNote struct {
	kind Kind
	src  Source
	msg  string
}

// polylangModel is what the WXR says of the languages of Polylang and of the translations (6.10.5): the languages in the
// order of the WXR, the language of each post, the translation groups of posts and of terms, and what the links of each
// language tell of the old URLs. It has no languages if the site did not have Polylang. Reading it never fails: what cannot be
// read is left out, and notes tells what.
type polylangModel struct {
	langs  []*plLang
	bySlug map[string]*plLang
	// over are the slugs of the languages after the first maxPolylangLanguages, whose items and terms are not imported.
	over map[string]struct{}
	// postLang has each post of the WXR, by its wp:post_id, and the slug of its language, which is "" if it has none.
	postLang   map[int64]string
	postGroup  map[int64]int // the post IDs that are in a group, and the index of the group
	groups     []plGroup
	termInfo   map[plTermKey]plTermInfo
	termGroups []plTermGroup
	// translatedTax has the taxonomies that have a term in a translation group of terms.
	translatedTax map[string]bool
	notes         []plNote
	// queryURLs tells that the old site wrote the language in the query (?lang=): some language had links so, and none had the
	// language in its path. noLanguageURLs tells that it wrote none: at least two languages had links with a path, and none had
	// its language in the path or the query, or was on another host.
	queryURLs, noLanguageURLs bool
}

// polylang returns what the WXR says of Polylang, reading it when it is first needed.
func (imp *Import) polylang() *polylangModel {
	if imp.pll == nil {
		imp.pll = readPolylang(imp)
	}
	return imp.pll
}

// Languages returns the languages in the order that the WXR gives them: those of the language terms, and then those that only
// the items name.
func (m *polylangModel) Languages() []*plLang { return m.langs }

// Lang returns the language with the slug, or nil.
func (m *polylangModel) Lang(slug string) *plLang { return m.bySlug[slug] }

// Dropped reports whether slug is the slug of a language that was left out for being over the limit.
func (m *polylangModel) Dropped(slug string) bool {
	_, ok := m.over[slug]
	return ok
}

func (m *polylangModel) isLanguage(slug string) bool { return m.bySlug[slug] != nil || m.Dropped(slug) }

// ItemLanguage returns the slug of the language of the item, or "" if it has none.
func (m *polylangModel) ItemLanguage(it *wxr.Item) string { return m.postLang[it.ID] }

// PostGroup returns the translation group of the post, or nil if it is in none.
func (m *polylangModel) PostGroup(post int64) *plGroup {
	if i, ok := m.postGroup[post]; ok {
		return &m.groups[i]
	}
	return nil
}

// TermLanguage returns the slug of the language of the term, and its translation group, or false if it has none.
func (m *polylangModel) TermLanguage(taxonomy string, id int64) (lang string, group *plTermGroup, ok bool) {
	info, ok := m.termInfo[plTermKey{taxonomy, id}]
	if !ok {
		return "", nil, false
	}
	return info.lang, &m.termGroups[info.group], true
}

func (m *polylangModel) note(kind Kind, src Source, format string, args ...any) {
	m.notes = append(m.notes, plNote{kind: kind, src: src, msg: fmt.Sprintf(format, args...)})
}

// languageName makes the name of a language of the text that the WXR has.
func languageName(s string) string {
	name, _ := oneLine(decodeRefs(strings.TrimSpace(s)))
	return name
}

// quotedText shows a text of the WXR in a record: quoted, and without the @ of an address.
func quotedText(s string) string { return noAt(strconv.Quote(s)) }

// readPolylang reads the WXR once. Every loop goes through the items or the terms once, and what it looks up it looks up in a
// map, so the time is in proportion to the size of the WXR.
func readPolylang(imp *Import) *polylangModel {
	m := &polylangModel{
		bySlug:    make(map[string]*plLang),
		over:      make(map[string]struct{}),
		postLang:  make(map[int64]string),
		postGroup: make(map[int64]int),
		termInfo:  make(map[plTermKey]plTermInfo),

		translatedTax: make(map[string]bool),
	}
	e := imp.WXR
	if e == nil || !seesPolylang(e) {
		return m
	}
	for i := range e.Terms {
		if t := &e.Terms[i]; t.Taxonomy == plLanguageTax && t.Slug != "" && m.bySlug[t.Slug] == nil {
			if l := m.addLanguage(t.Slug, t.Name); l != nil {
				l.Term = t
				l.Locale = m.readLocale(imp, t)
			}
		}
	}
	m.readItems(imp)
	m.checkPostGroups(imp)
	m.readTermGroups(imp)
	m.readPrefixes(imp)
	if n := len(m.over); n > 0 {
		m.note(Skipped, ChannelSource(imp.File, e),
			"the WXR has %s of Polylang over the limit of %d; the others are not imported, and nor are their items and terms",
			plural(n+len(m.langs), "language", "languages"), maxPolylangLanguages)
	}
	return m
}

// seesPolylang reports whether the WXR is of a site that had Polylang (6.10.5): a taxonomy named language is also one that a
// site without Polylang may have. Polylang shows itself in a language term whose description is a serialized array with a
// locale, in the terms and the item references of its translation groups, and in the translated strings of a language. A WXR
// with no language term, which a partial export is, has the languages of its items if some item is in a translation group of
// posts, or if each language that the items name is a language code (Polylang writes the slugs in lower case, so a region
// may be in lower case).
func seesPolylang(e *wxr.Export) bool {
	var signs, postGroup, languageTerms bool
	for i := range e.Terms {
		t := &e.Terms[i]
		switch t.Taxonomy {
		case plPostGroupTax, plTermGroupTax:
			signs = true
		case plLanguageTax:
			languageTerms = true
			for _, mt := range t.Meta {
				if mt.Key == plStringsMetaKey {
					signs = true
				}
			}
			if v, err := Unserialize(nil, Source{}, wxr.Meta{Pos: t.Pos, Key: "description", Value: t.Description}); err == nil && v.Kind == phpserialize.Array {
				if _, ok := v.Lookup("locale"); ok {
					signs = true
				}
			}
		}
	}
	codes := make(map[string]struct{})
	for i := range e.Items {
		for _, r := range e.Items[i].Terms {
			switch {
			case r.Slug == "":
			case r.Taxonomy == plPostGroupTax:
				signs, postGroup = true, true
			case r.Taxonomy == plTermGroupTax:
				signs = true
			case r.Taxonomy == plLanguageTax:
				codes[r.Slug] = struct{}{}
			}
		}
	}
	if languageTerms || len(codes) == 0 && !postGroup {
		return signs
	}
	if postGroup {
		return true
	}
	for slug := range codes {
		if _, dropped, ok := siteLanguage(slug); !ok || dropped {
			return false
		}
	}
	return true
}

// addLanguage adds the language, if it is not there, and returns it. It returns nil if there are too many.
func (m *polylangModel) addLanguage(slug, name string) *plLang {
	if l := m.bySlug[slug]; l != nil {
		return l
	}
	if m.Dropped(slug) {
		return nil
	}
	if len(m.langs) >= maxPolylangLanguages {
		m.over[slug] = struct{}{}
		return nil
	}
	l := &plLang{Slug: slug, Name: languageName(name)}
	m.langs = append(m.langs, l)
	m.bySlug[slug] = l
	return l
}

// readDescription reads the description of the term t, a serialized array of Polylang, or reports false, with a note if the
// description is there and cannot be read.
func (m *polylangModel) readDescription(imp *Import, t *wxr.Term) (phpserialize.Value, bool) {
	if strings.TrimSpace(t.Description) == "" {
		return phpserialize.Value{}, false
	}
	src := TermSource(imp.File, t)
	v, err := Unserialize(nil, src, wxr.Meta{Pos: t.Pos, Key: "description", Value: t.Description})
	if err != nil {
		var ce *content.Error
		msg := err.Error()
		if errors.As(err, &ce) {
			msg = ce.Msg
		}
		m.note(Review, src, "the description of the term cannot be read, so it is left out: %s", noAt(msg))
		return phpserialize.Value{}, false
	}
	if v.Kind != phpserialize.Array {
		m.note(Review, src, "the description of the term is not a serialized array, so it is left out")
		return phpserialize.Value{}, false
	}
	return v, true
}

// readLocale reads the locale of the language that the term t is, from its description.
func (m *polylangModel) readLocale(imp *Import, t *wxr.Term) string {
	v, ok := m.readDescription(imp, t)
	if !ok {
		return ""
	}
	if l, ok := v.Lookup("locale"); ok && l.Kind == phpserialize.String {
		return strings.TrimSpace(l.Str)
	}
	return ""
}

// readItems reads the language of each item, and the groups of the items.
func (m *polylangModel) readItems(imp *Import) {
	groupOf := make(map[string]int)
	type slot struct {
		group int
		lang  string
	}
	taken := make(map[slot]int64)
	for i := range imp.WXR.Items {
		it := &imp.WXR.Items[i]
		if it.ID < 1 {
			continue
		}
		var lang, group *wxr.TermRef
		for j := range it.Terms {
			r := &it.Terms[j]
			if r.Slug == "" {
				continue
			}
			switch r.Taxonomy {
			case plLanguageTax:
				if lang == nil {
					lang = r
				} else if r.Slug != lang.Slug {
					m.note(Review, ItemSource(imp.File, it), "the item has the languages %s and %s of Polylang; the first is used",
						quotedText(lang.Slug), quotedText(r.Slug))
				}
			case plPostGroupTax:
				if group == nil {
					group = r
				} else if r.Slug != group.Slug {
					m.note(Review, ItemSource(imp.File, it), "the item is in the translation groups %s and %s of Polylang; the first is used",
						quotedText(group.Slug), quotedText(r.Slug))
				}
			}
		}
		m.postLang[it.ID] = ""
		if lang == nil {
			if group != nil {
				m.note(Review, ItemSource(imp.File, it), "the item is in the translation group %s of Polylang, but has no language; it is in no group",
					quotedText(group.Slug))
			}
			continue
		}
		m.postLang[it.ID] = lang.Slug
		if m.addLanguage(lang.Slug, lang.Name) == nil || group == nil {
			continue
		}
		g, ok := groupOf[group.Slug]
		if !ok {
			g = len(m.groups)
			groupOf[group.Slug] = g
			m.groups = append(m.groups, plGroup{Name: group.Slug})
		}
		if first, dup := taken[slot{g, lang.Slug}]; dup {
			m.note(Review, ItemSource(imp.File, it), "the item is in the translation group %s of Polylang with the item %d, which has the same language %s; it is in no group",
				quotedText(group.Slug), first, quotedText(lang.Slug))
			continue
		}
		taken[slot{g, lang.Slug}] = it.ID
		m.groups[g].Members = append(m.groups[g].Members, plMember{Post: it.ID, Lang: lang.Slug})
		m.postGroup[it.ID] = g
	}
}

// plID reads the ID that a translation group of Polylang gives a post or a term: an integer, or a string of one.
func plID(v phpserialize.Value) (int64, bool) {
	var n int64
	switch v.Kind {
	case phpserialize.Int:
		n = v.Int
	case phpserialize.String:
		var err error
		if n, err = strconv.ParseInt(strings.TrimSpace(v.Str), 10, 64); err != nil {
			return 0, false
		}
	case phpserialize.Null, phpserialize.Bool, phpserialize.Float, phpserialize.Array:
		return 0, false
	}
	return n, n >= 1
}

// checkPostGroups compares the descriptions of the terms of the groups of posts, which name the posts by language, with
// the items: the items are what the groups are made of, and a description is only checked against them.
func (m *polylangModel) checkPostGroups(imp *Import) {
	for i := range imp.WXR.Terms {
		t := &imp.WXR.Terms[i]
		if t.Taxonomy != plPostGroupTax {
			continue
		}
		v, ok := m.readDescription(imp, t)
		if !ok {
			continue
		}
		var missing, differs []int64
		bad := 0
		for _, en := range v.Array {
			if en.Key.Kind != phpserialize.String || !m.isLanguage(en.Key.Str) {
				continue // the settings of the synchronization are kept here too
			}
			id, ok := plID(en.Value)
			if !ok {
				bad++
				continue
			}
			lang, there := m.postLang[id]
			switch {
			case !there:
				missing = append(missing, id)
			case lang != en.Key.Str:
				differs = append(differs, id)
			}
		}
		src := TermSource(imp.File, t)
		if bad > 0 {
			m.note(Review, src, "the translation group of posts names %s with an ID that is not a number; they are left out", plural(bad, "language", "languages"))
		}
		if len(missing) > 0 {
			m.note(Review, src, "the translation group of posts names %s that the WXR does not have: %s", plural(len(missing), "post", "posts"), idsText(missing))
		}
		if len(differs) > 0 {
			m.note(Review, src, "the translation group of posts names %s in a language that is not the language of their items: %s; the items are used",
				plural(len(differs), "post", "posts"), idsText(differs))
		}
	}
}

// readTermGroups finds the language of each term, from the descriptions of the terms of the groups of terms, which name the
// terms by language: the items of a WXR do not say which term is in which language (6.10.5).
func (m *polylangModel) readTermGroups(imp *Import) {
	e := imp.WXR
	var byID map[int64][]*wxr.Term
	claimed := make(map[int64]struct{})
	for i := range e.Terms {
		t := &e.Terms[i]
		if t.Taxonomy != plTermGroupTax {
			continue
		}
		v, ok := m.readDescription(imp, t)
		if !ok {
			continue
		}
		if byID == nil {
			byID = make(map[int64][]*wxr.Term)
			for j := range e.Terms {
				if o := &e.Terms[j]; o.ID >= 1 && !ownedTaxonomies[o.Taxonomy] {
					byID[o.ID] = append(byID[o.ID], o)
				}
			}
		}
		var missing []int64
		bad, again := 0, 0
		var taxonomies []string
		members := make(map[string][]plTermMember)
		for _, en := range v.Array {
			if en.Key.Kind != phpserialize.String || !m.isLanguage(en.Key.Str) {
				continue
			}
			id, ok := plID(en.Value)
			if !ok {
				bad++
				continue
			}
			terms := byID[id]
			if len(terms) == 0 {
				missing = append(missing, id)
				continue
			}
			// A term that has a language already, in this group or another, keeps it. The ID is the unit, as a WordPress before
			// 4.2 could give the same ID to the terms of two taxonomies.
			if _, ok := claimed[id]; ok {
				again++
				continue
			}
			claimed[id] = struct{}{}
			for _, o := range terms {
				if _, ok := members[o.Taxonomy]; !ok {
					taxonomies = append(taxonomies, o.Taxonomy)
				}
				members[o.Taxonomy] = append(members[o.Taxonomy], plTermMember{Lang: en.Key.Str, Term: plTermKey{o.Taxonomy, id}})
			}
		}
		src := TermSource(imp.File, t)
		if bad > 0 {
			m.note(Review, src, "the translation group of terms names %s with an ID that is not a number; they are left out", plural(bad, "language", "languages"))
		}
		if len(missing) > 0 {
			m.note(Review, src, "the translation group of terms names %s that the WXR does not have: %s; they are left out",
				plural(len(missing), "term", "terms"), idsText(missing))
		}
		if again > 0 {
			m.note(Review, src, "the translation group of terms names %s that already have a language; the first is used",
				plural(again, "term", "terms"))
		}
		if len(taxonomies) > 1 {
			m.note(Review, src, "the translation group of terms has terms of %d taxonomies; it is one group for each taxonomy here", len(taxonomies))
		}
		for _, tax := range taxonomies {
			m.translatedTax[tax] = true
			g := len(m.termGroups)
			var kept []plTermMember
			for _, mem := range members[tax] {
				m.termInfo[mem.Term] = plTermInfo{lang: mem.Lang, group: g}
				if !m.Dropped(mem.Lang) {
					kept = append(kept, mem)
				}
			}
			m.termGroups = append(m.termGroups, plTermGroup{Name: t.Slug, Taxonomy: tax, Members: kept})
		}
	}
}

// readPrefixes counts, for each language, the links of its published items by what the path of the old site begins with
// (6.10.5): the language of Polylang, when the code is in the URL, comes first in the path of the posts and the pages.
func (m *polylangModel) readPrefixes(imp *Import) {
	e := imp.WXR
	home := parseHome(e.Channel.Link)
	if home == nil {
		home = parseHome(e.Channel.BaseBlogURL)
	}
	if home == nil {
		return
	}
	defer m.readURLForms()
	for i := range e.Items {
		it := &e.Items[i]
		l := m.bySlug[m.postLang[it.ID]]
		if l == nil || it.Status != "publish" {
			continue
		}
		path, ok := linkPath(home, it.Link)
		if !ok {
			if otherHost(home, it.Link) {
				l.OtherHost++
			} else if lang, in := queryLanguage(home, it.Link); in && lang == l.Slug {
				l.Query++
			} else if in && lang == "" && strings.Contains(it.Link, "?") {
				l.Plain++
			}
			continue
		}
		l.Links++
		switch {
		case strings.HasPrefix(path, "/"+l.Slug+"/"):
			l.Dir++
		case strings.HasPrefix(path, "/language/"+l.Slug+"/"):
			l.Lang++
		}
	}
}

// readURLForms tells, from the counts of the links, how the old site wrote the language in its URLs.
func (m *polylangModel) readURLForms() {
	known, query, prefixed, other := 0, false, false, false
	for _, l := range m.langs {
		if l.Known() {
			known++
		}
		query = query || l.Query > 0
		prefixed = prefixed || l.Prefix() != ""
		other = other || l.OtherHost > 0
	}
	m.queryURLs = query && !prefixed
	m.noLanguageURLs = known >= 2 && !query && !prefixed && !other
}

// queryLanguage returns the value of the query parameter lang of link, or "" if it has none, and whether link is in the site at
// home.
func queryLanguage(home *url.URL, link string) (lang string, in bool) {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil {
		return "", false
	}
	if _, ok := sitePathOf(home, homeBase(home), u); !ok {
		return "", false
	}
	return u.Query().Get("lang"), true
}

// otherHost reports whether link is of a host or a port other than the home's.
func otherHost(home *url.URL, link string) bool {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	return !strings.EqualFold(u.Hostname(), home.Hostname()) || !samePort(u, home)
}

// termLanguage returns the language code that the term t has in the site: that of the language of Polylang that it is in, and
// the default language of site if it is in none. slug is the slug of its language of Polylang, "" if it has none. ok is false
// if the language of the term is not imported: it has no good code in the settings, or is over the limit. Site must be called
// first, which tells the codes.
func (imp *Import) termLanguage(site *content.Site, t *wxr.Term) (code, slug string, ok bool) {
	m := imp.polylang()
	if t.ID < 1 || len(m.langs) == 0 {
		return site.DefaultLanguage, "", true
	}
	slug, _, has := m.TermLanguage(t.Taxonomy, t.ID)
	if !has {
		return site.DefaultLanguage, "", true
	}
	code, ok = imp.langCodes[slug]
	return code, slug, ok
}

// planEntryGroups finds, for each translation group of Polylang that has two items or more in planned (by the post ID), the
// item whose key makes the translation group of the site: the one with the lowest wp:post_id of the planned ones, so that
// the entries that have no translation keep the ID that they would have without Polylang. A language has one item in a
// group (the model leaves the others out of it), so the group has at most one entry in a language.
func (imp *Import) planEntryGroups(planned map[int64]struct{}) {
	imp.entryLead = make(map[int64]int64)
	groups := imp.polylang().groups
	for i := range groups {
		var members []int64
		lead := int64(0)
		for _, mem := range groups[i].Members {
			if _, ok := planned[mem.Post]; !ok {
				continue
			}
			members = append(members, mem.Post)
			if lead == 0 || mem.Post < lead {
				lead = mem.Post
			}
		}
		if len(members) < 2 {
			continue
		}
		for _, post := range members {
			imp.entryLead[post] = lead
		}
	}
}

// entryGroupKey returns what the translation group of the entry of the item it is made of: the key of the item of the lowest
// wp:post_id of its translation group that is planned, or its own key.
func (imp *Import) entryGroupKey(it *wxr.Item) string {
	if lead, ok := imp.entryLead[it.ID]; ok {
		return Object{Kind: ObjectPost, ID: lead}.key()
	}
	return PostObject(it).key()
}

// newLinkPath turns path, which is the path of the link of the item it in the old site (as linkPath gives it), into the path
// that the entry of it, which is in the language language of site, has in the new site: the path of its language in the old
// site (Polylang's /<slug>/ or /language/<slug>/) is replaced by that of its language in the new one (6.6.8). It is path
// itself if the item has no language of Polylang, or its path does not begin with the path of the language in the old site.
func (imp *Import) newLinkPath(site *content.Site, it *wxr.Item, language, path string) string {
	m := imp.polylang()
	l := m.Lang(m.ItemLanguage(it))
	if l == nil {
		return path
	}
	rest := path
	if old := l.Prefix(); old != "" {
		var ok bool
		if rest, ok = dropLanguagePrefix(old, path); !ok {
			return path
		}
	}
	return strings.TrimSuffix(site.LanguagePath(language), "/") + rest
}

// dropLanguagePrefix returns path without prefix, the path of a language in the old site such as "/fr/", and "/" if path is
// the prefix without the "/" at its end. ok is false, and rest is path, if path does not begin with prefix.
func dropLanguagePrefix(prefix, path string) (rest string, ok bool) {
	switch {
	case path == strings.TrimSuffix(prefix, "/"):
		return "/", true
	case strings.HasPrefix(path, prefix):
		return "/" + path[len(prefix):], true
	}
	return path, false
}

// withoutLanguagePrefix returns path, the path of a link in the old site of something in the language of Polylang slug (""
// if it has none), as the permalink structure of WordPress makes it: without the path of the language, if it has one and path
// begins with it.
func (imp *Import) withoutLanguagePrefix(slug, path string) string {
	l := imp.polylang().Lang(slug)
	if l == nil || l.Prefix() == "" {
		return path
	}
	rest, _ := dropLanguagePrefix(l.Prefix(), path)
	return rest
}

// withLanguagePrefix returns path, a path that the permalink structure of WordPress makes, with the path of the language of
// Polylang slug in the old site before it, as its address was there.
func (imp *Import) withLanguagePrefix(slug, path string) string {
	l := imp.polylang().Lang(slug)
	if l == nil || l.Prefix() == "" {
		return path
	}
	return strings.TrimSuffix(l.Prefix(), "/") + path
}
