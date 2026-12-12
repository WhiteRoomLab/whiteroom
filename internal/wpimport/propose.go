package wpimport

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/phpserialize"
	"github.com/WhiteRoomLab/whiteroom/internal/wprest"
	"github.com/WhiteRoomLab/whiteroom/internal/wxr"
)

// ProposeSettings guesses the settings of the site (6.10.1, 6.10.4) from the channel of the WXR, from the REST API in
// imp.REST if there is one, and from the links of the old site, and records the grounds of the guess and the values to
// check or to enter in the report. The names that the bodies use (presets, block styles, image sizes, and the classes of
// inline elements) are listed in Blocks, and the page templates that the pages use in PageTemplates, for the person who
// imports to map them (6.10.5). The SEO plugin that most items have postmeta of is SEO.Plugin, and the custom fields that the
// items of each post type have are in Fields, for the person to map to the fields of the schema file, and the menus in Menus, for the person to give the places that show them. defs is the schema file of
// the developer, as UnmarshalSchema reads it, or nil. The URL rules in it are kept; the others are guessed. For a site that
// had Polylang, Languages, site.language (the default language of Polylang, which the WXR does not say) and
// site.prefixDefaultLanguage are guessed from its languages and the links, not from the language of the channel (6.10.5). It is an error,
// and nothing is recorded, if the REST API is not that of the site of the WXR, or does not say whose it is.
func (imp *Import) ProposeSettings(defs *content.Site) (*Settings, error) {
	if imp.WXR == nil {
		return nil, errors.New("the WXR is needed to propose the settings")
	}
	if err := imp.checkREST(); err != nil {
		return nil, err
	}
	if defs == nil {
		defs = &content.Site{}
	}
	ch := &imp.WXR.Channel
	s := &Settings{
		Languages:     map[string]LanguageSettings{},
		URLs:          URLSettings{Taxonomies: map[string]string{}, Types: map[string]TypeURLs{}},
		PageTemplates: map[string]string{},
		Fields:        map[string]map[string]string{},
		Blocks:        emptyBlockSettings(),
		MailTags:      map[string]string{},
		Menus:         map[string]MenuSettings{},
	}
	st := &s.Site
	st.Name, st.Tagline = ch.Title, ch.Description
	if st.Name == "" {
		imp.channelNote(Review, settingsTarget("/name"), "the site has no title; enter site.name")
	}
	st.URL = imp.proposeURL()
	for _, n := range imp.index().polylang().notes {
		imp.Report.Add(Note{Kind: n.kind, Source: n.src, Message: n.msg})
	}
	if len(imp.index().polylang().langs) > 0 {
		imp.proposeLanguages(s)
	} else {
		st.Language = imp.proposeLanguage()
	}
	st.TimeZone = imp.proposeTimeZone()
	st.PostsPerPage = content.DefaultPostsPerPage
	imp.channelNote(Review, settingsTarget("/postsPerPage"),
		"WordPress keeps the number of posts on a page and whether search engines may index the site where the import cannot "+
			"read them; check site.postsPerPage (%d by default) and site.noindex", content.DefaultPostsPerPage)
	st.FrontPage, st.PostsPage = imp.proposeFrontPage()
	st.Logo, st.Icon = imp.proposeMedia()
	if err := imp.proposeURLs(s, defs); err != nil {
		return nil, err
	}
	imp.reportSkippedTypes(defs)
	imp.proposeBlocks(s, defs)
	imp.proposePageTemplates(s)
	imp.proposeSEO(s, defs)
	imp.proposeFields(s, defs)
	imp.proposeMailTags(s)
	imp.proposeMenus(s)
	imp.reportSkippedTaxonomies(defs)
	return s, nil
}

// proposePageTemplates counts the page templates that the pages use, and puts them in s.PageTemplates for the person who
// imports to map them to those of the theme of the site (6.10.5): each maps to the name that templateName makes of it, or
// to nothing. They are recorded once for review. It reads the pages that are imported: those that are not in the trash nor
// an automatic draft.
func (imp *Import) proposePageTemplates(s *Settings) {
	counts := make(map[string]int)
	for i := range imp.WXR.Items {
		it := &imp.WXR.Items[i]
		if it.Type != "page" || discardedStatus(it.Status) != "" {
			continue
		}
		if file := pageTemplateOf(it); file != "" {
			counts[file]++
		}
	}
	for file := range counts {
		s.PageTemplates[file] = templateName(file)
	}
	if n := len(counts); n > 0 {
		imp.channelNote(Review, Target{}, "the pages use %s of WordPress: %s; pageTemplates maps them to the page templates of the theme of the site",
			plural(n, "page template", "page templates"), usedNames(counts))
	}
}

// proposeSEO finds the SEO plugin that the items that are imported have the settings of in their postmeta, and puts the one
// that most of them have in s.SEO.Plugin, for the person who imports to check (6.10.5). Of two that as many have, it takes the
// first of seoPlugins. There is nothing to put, and nothing to record, if no item has any. The items that are imported are
// those of a type that the site has that are not in the trash nor an automatic draft.
func (imp *Import) proposeSEO(s *Settings, defs *content.Site) {
	counts := make([]int, len(seoPlugins))
	for i := range imp.WXR.Items {
		it := &imp.WXR.Items[i]
		if typeName(it.Type, defs) == "" || discardedStatus(it.Status) != "" {
			continue
		}
		for j := range seoPlugins {
			if seoPlugins[j].hasSettings(it) {
				counts[j]++
			}
		}
	}
	var found []int
	for j, n := range counts {
		if n > 0 {
			found = append(found, j)
		}
	}
	if len(found) == 0 {
		return
	}
	slices.SortStableFunc(found, func(a, b int) int { return cmp.Compare(counts[b], counts[a]) })
	chosen := &seoPlugins[found[0]]
	s.SEO.Plugin = chosen.name
	parts := make([]string, len(found))
	for i, j := range found {
		parts[i] = fmt.Sprintf("%s (%s)", seoPlugins[j].label, plural(counts[j], "item", "items"))
	}
	list := strings.Join(parts, ", ")
	if n := len(parts); n > 1 {
		list = strings.Join(parts[:n-1], ", ") + " and " + parts[n-1]
	}
	imp.channelNote(Review, Target{}, "the items have the SEO settings of %s; seo.plugin is %q: its titles, descriptions, canonical URLs, "+
		"noindex and images for sharing are imported; the defaults of the plugin for the site and for each post type are options of "+
		"WordPress, which the WXR does not have", list, chosen.name)
	if chosen.name == seoAIOSEO {
		imp.channelNote(Review, Target{}, "All in One SEO keeps the canonical URL, noindex and the image for sharing in its own table, "+
			"which the WXR does not have; only its titles and descriptions are imported")
	}
}

// proposeFields counts the custom fields of WordPress that the items of each post type have, and puts them in s.Fields for
// the person who imports to map them to the fields of the schema file (6.10.5): each key maps to the field of the type that is
// called the same, and to nothing if there is none. The post types that no item has a custom field of have no entry. The keys
// are counted by the items that have a value for them. Not counted are the keys that WordPress and the plugins keep for
// themselves, those of the SEO plugin of s.SEO (proposeSEO has put it there), the keys of the rows of a list, and the keys
// that the groups and the lists of the type are read from, which the table does not map. It reads the items that are
// imported: those of a type that the site has that are not in the trash nor an automatic draft.
func (imp *Import) proposeFields(s *Settings, defs *content.Site) {
	rules := keyRules{plugin: pluginKeys(s.SEO.Plugin)}
	counts := make(map[string]map[string]int)
	nested := make(map[string]*nestedKeys)
	var order []string // the post types, by their first item
	for i := range imp.WXR.Items {
		it := &imp.WXR.Items[i]
		typ := typeName(it.Type, defs)
		if typ == "" || discardedStatus(it.Status) != "" {
			continue
		}
		if nested[typ] == nil {
			nested[typ] = nestedKeysOf(defs.Type(typ))
		}
		keys := slices.DeleteFunc(rules.candidates(it, nil, &metaIndex{metas: it.Meta}), nested[typ].has)
		if len(keys) == 0 {
			continue
		}
		if counts[typ] == nil {
			counts[typ] = make(map[string]int)
			order = append(order, typ)
		}
		for _, key := range keys {
			counts[typ][key]++
		}
	}
	for _, typ := range order {
		def := defs.Type(typ)
		table := make(map[string]string, len(counts[typ]))
		for key := range counts[typ] {
			table[key] = ""
			if def != nil && slices.ContainsFunc(def.Fields, func(f content.FieldDef) bool { return f.Name == key }) {
				table[key] = key
			}
		}
		s.Fields[typ] = table
		format := "the items of the post type %s have %s: %s; fields.%s maps them to the fields of %s in the schema file"
		if len(table) == 1 {
			format = "the items of the post type %s have %s: %s; fields.%s maps it to a field of %s in the schema file"
		}
		imp.channelNote(Review, Target{}, format,
			typeText(typ), plural(len(table), "custom field", "custom fields"), usedNamesOf(counts[typ], "item", "items"), typeText(typ), typeText(typ))
	}
}

// pageTemplateOf returns the page template of the item it in WordPress: the first _wp_page_template without the white space
// around it, or "" if there is none, as WordPress takes an empty value and "default" for no template.
func pageTemplateOf(it *wxr.Item) string {
	file, _ := it.Meta.Get("_wp_page_template")
	if file = strings.TrimSpace(file); file == "default" {
		return ""
	}
	return file
}

// templateName returns the name that the theme of the site gives the page template file of WordPress, if it is the name
// of the file: what follows the last "/", without ".php". It returns "" if that is not a name that whiteroom accepts.
func templateName(file string) string {
	name := strings.TrimSuffix(file[strings.LastIndexByte(file, '/')+1:], ".php")
	if content.CheckName(name) != nil {
		return ""
	}
	return name
}

// checkREST checks that imp.REST, if there is one, is the REST API of the site of the WXR: its home has the same host
// name and path as the link of the channel (sameAddress). A snapshot that gives no home cannot be checked. The methods
// that read imp.REST call it first, as the snapshot of another site would give the wrong people their bios and websites.
func (imp *Import) checkREST() error {
	if imp.REST == nil {
		return nil
	}
	home, link := imp.REST.Index.Home, imp.WXR.Channel.Link
	switch {
	case strings.TrimSpace(home) == "":
		return errors.New("the REST API does not give its home, so it cannot be checked to be that of the WXR")
	case !sameAddress(home, link):
		return fmt.Errorf("the REST API is that of %q, but the WXR is of %q", home, link)
	}
	return nil
}

// sameAddress reports whether the addresses a and b of a site have the same host name, without regard to case, and the
// same path in the canonical form without a trailing "/". The scheme and the port do not count: a site may have moved
// to https.
func sameAddress(a, b string) bool {
	key := func(s string) (string, bool) {
		u, err := url.Parse(strings.TrimSpace(s))
		if err != nil || u.Hostname() == "" {
			return "", false
		}
		path := strings.TrimRight(content.CanonicalFrom(cmp.Or(u.RawPath, u.EscapedPath())), "/")
		return strings.ToLower(u.Hostname()) + "\x00" + path, true
	}
	ka, oka := key(a)
	kb, okb := key(b)
	if oka && okb {
		return ka == kb
	}
	return strings.EqualFold(strings.TrimRight(strings.TrimSpace(a), "/"), strings.TrimRight(strings.TrimSpace(b), "/"))
}

// settingProblem returns the message of the error of Validate at path in site, or "" if there is none.
func settingProblem(site *content.Site, path string) string {
	var errs content.Errors
	if errors.As(site.Validate(nil), &errs) {
		for _, e := range errs {
			if e.Path == path {
				return e.Msg
			}
		}
	}
	return ""
}

// proposeURL returns the address of the home page of the WXR as the URL of the site (6.6.8): cleaned up, with the scheme
// and the host in lower case, and without a trailing "/" and the default port. One that the rules refuse is kept, with
// the reason in the report.
func (imp *Import) proposeURL() string {
	site := &content.Site{URL: imp.WXR.Channel.Link}
	site.NormalizeSettings()
	u := tidySiteURL(site.URL)
	target := settingsTarget("/url")
	if u == "" {
		imp.channelNote(Review, target, "the WXR has no site address; enter site.url")
	} else if reason := settingProblem(&content.Site{URL: u}, "/url"); reason != "" {
		imp.channelNote(Review, target, "the URL %q cannot be that of the site: %s; correct site.url", u, reason)
	}
	return u
}

// tidySiteURL removes the "/" at the end of u, and ":80" from the authority of an http URL and ":443" from that of an
// https URL, as the site settings require.
func tidySiteURL(u string) string {
	scheme, rest, ok := strings.Cut(u, "://")
	if !ok {
		return strings.TrimRight(u, "/")
	}
	rest = strings.TrimRight(rest, "/")
	end := strings.IndexAny(rest, "/?#")
	if end < 0 {
		end = len(rest)
	}
	authority := rest[:end]
	switch scheme {
	case "http":
		authority = strings.TrimSuffix(authority, ":80")
	case "https":
		authority = strings.TrimSuffix(authority, ":443")
	}
	return scheme + "://" + authority + rest[end:]
}

// proposeLanguage returns the language of the WXR as a language code (6.4.5), or "" if it is not one.
func (imp *Import) proposeLanguage() string {
	written := strings.TrimSpace(imp.WXR.Channel.Language)
	target := settingsTarget("/defaultLanguage")
	if written == "" {
		imp.channelNote(Review, target, "the WXR does not give the language; enter site.language")
		return ""
	}
	code, dropped, ok := siteLanguage(written)
	switch {
	case !ok:
		imp.channelNote(Review, target, "the language %q is not a language code; enter site.language", written)
	case dropped:
		imp.channelNote(Review, target, "the language %q is %q here; whiteroom has no variants of languages", written, code)
	}
	return code
}

// siteLanguage turns s, the language of WordPress such as "ja", "en_US" or "de_DE_formal", into a language code (6.4.5):
// the language, the script if there is one, and the region if there is one. What follows them is dropped, as the
// variants of WordPress have no counterpart; dropped tells whether there was any. ok is false if s is not a language code.
func siteLanguage(s string) (code string, dropped, ok bool) {
	parts := strings.Split(strings.ReplaceAll(s, "_", "-"), "-")
	for _, p := range parts {
		if !isAlnum(p) {
			return "", false, false
		}
	}
	if lang := parts[0]; len(lang) < 2 || len(lang) > 3 || !isLetters(lang) {
		return "", false, false
	}
	code = strings.ToLower(parts[0])
	rest := parts[1:]
	if len(rest) > 0 && len(rest[0]) == 4 && isLetters(rest[0]) {
		code += "-" + strings.ToUpper(rest[0][:1]) + strings.ToLower(rest[0][1:])
		rest = rest[1:]
	}
	if len(rest) > 0 {
		switch p := rest[0]; {
		case len(p) == 2 && isLetters(p):
			code += "-" + strings.ToUpper(p)
			rest = rest[1:]
		case len(p) == 3 && isDigits(p):
			code += "-" + p
			rest = rest[1:]
		}
	}
	if content.CheckLanguage(code) != nil {
		return "", false, false
	}
	return code, len(rest) > 0, true
}

// proposeTimeZone returns the time zone of the REST API (6.10.1): its name, or if the site gave an offset in hours, the
// Etc/GMT name of it (the sign is reversed). It returns "" if there is none, and records why.
func (imp *Import) proposeTimeZone() string {
	target := settingsTarget("/timeZone")
	var ix wprest.Index
	if imp.REST != nil {
		ix = imp.REST.Index
	}
	name, offset := strings.TrimSpace(ix.TimezoneString), strings.TrimSpace(ix.GMTOffset)
	switch {
	case name != "":
	case offset != "":
		hours, err := strconv.ParseFloat(offset, 64)
		switch {
		case err != nil || math.IsNaN(hours) || math.IsInf(hours, 0) || hours != math.Trunc(hours):
			imp.channelNote(Review, target, "the time zone of WordPress is the offset %q, which is not a whole number of hours; "+
				"enter site.timeZone", offset)
			return ""
		case hours < -12 || hours > 14:
			imp.channelNote(Review, target, "the time zone of WordPress is the offset %q, which is out of range (-12 to 14); "+
				"enter site.timeZone", offset)
			return ""
		case hours == 0:
			name = "UTC"
		case hours > 0:
			name = "Etc/GMT-" + strconv.Itoa(int(hours))
		default:
			name = "Etc/GMT+" + strconv.Itoa(int(-hours))
		}
	default:
		imp.channelNote(Review, target, "the REST API did not give the time zone; enter site.timeZone")
		return ""
	}
	if reason := settingProblem(&content.Site{TimeZone: name}, "/timeZone"); reason != "" {
		imp.channelNote(Review, target, "the time zone of WordPress cannot be that of the site: %s; enter site.timeZone", reason)
		return ""
	}
	return name
}

// proposeFrontPage returns the IDs in WordPress of the front page and of the page of the posts, as the REST API says;
// before WordPress 6.8, or without the REST API, the front page is the page whose link is the home page. 0 is none.
func (imp *Import) proposeFrontPage() (front, posts int64) {
	var ix wprest.Index
	if imp.REST != nil {
		ix = imp.REST.Index
	}
	switch ix.ShowOnFront {
	case "posts":
		return 0, 0
	case "page":
	default:
		return imp.frontPageByLink(), 0
	}

	front, posts = ix.PageOnFront, ix.PageForPosts
	isPage := func(id int64) bool {
		it := imp.WXR.Post(id)
		return it != nil && it.Type == "page"
	}
	if front != 0 && !isPage(front) {
		imp.addNote(Skipped, imp.postSource(front), settingsTarget("/frontPage"), "the front page, page %d, is not in the WXR", front)
		front = 0
	}
	if posts != 0 && !isPage(posts) {
		imp.addNote(Skipped, imp.postSource(posts), settingsTarget("/postsPage"), "the posts page, page %d, is not in the WXR", posts)
		posts = 0
	}
	switch {
	case front == 0 && posts != 0:
		imp.channelNote(Review, settingsTarget("/postsPage"),
			"page %d was the page of the latest posts without a front page; it is imported as an ordinary page", posts)
		posts = 0
	case front != 0 && front == posts:
		imp.channelNote(Review, settingsTarget("/frontPage"),
			"page %d is both the front page and the page of the latest posts; it is the front page here", front)
		posts = 0
	}
	return front, posts
}

// frontPageByLink finds the front page among the published pages of the WXR: WordPress gives it the home page for its
// link. It returns 0 if there is not exactly one, and records it.
func (imp *Import) frontPageByLink() int64 {
	home := oldHome(imp.WXR)
	// With Polylang, every language has a front page, whose link is the home page without the path of its language, so only
	// those of the default language are counted.
	m := imp.index().polylang()
	defSlug := ""
	if len(m.Languages()) > 0 {
		def, _ := m.defaultLanguage()
		defSlug = def.Slug
	}
	var found []int64
	for i := range imp.WXR.Items {
		it := &imp.WXR.Items[i]
		if it.Type != "page" || it.Status != "publish" {
			continue
		}
		slug := m.ItemLanguage(it)
		if defSlug != "" && slug != "" && slug != defSlug {
			continue
		}
		if path, ok := linkPath(home, it.Link); ok && imp.withoutLanguagePrefix(slug, path) == "/" {
			found = append(found, it.ID)
		}
	}
	target := settingsTarget("/frontPage")
	switch len(found) {
	case 1:
		imp.channelNote(Review, target,
			"the front page is page %d, whose link is the home page; set site.postsPage if the site had a page of posts", found[0])
		return found[0]
	case 0:
		imp.channelNote(Review, target, "no page has the home page as its link, so the front page cannot be told; "+
			"set site.frontPage and site.postsPage if the site had pages for them")
	default:
		imp.channelNote(Review, target, "%d pages have the home page as their link (%s), so the front page cannot be told; "+
			"set site.frontPage and site.postsPage if the site had pages for them", len(found), idsText(found))
	}
	return 0
}

// proposeMedia returns the IDs in WordPress of the attachments of the logo and the icon of the site, which the REST API
// gives. Those that the WXR does not have are left out, and recorded.
func (imp *Import) proposeMedia() (logo, icon int64) {
	var ix wprest.Index
	if imp.REST != nil {
		ix = imp.REST.Index
	}
	// The index has 0 for a site without the setting, and for one that does not tell: only both being 0 is in doubt.
	if ix.SiteLogo == 0 && ix.SiteIcon == 0 {
		imp.channelNote(Review, settingsTarget("/logo"), "set site.logo and site.icon to attachments of the WXR, if the site had them")
		return 0, 0
	}
	attachment := func(id int64, what, pointer string) int64 {
		if id < 1 {
			return 0
		}
		if it := imp.WXR.Post(id); it == nil || it.Type != "attachment" {
			imp.addNote(Skipped, imp.postSource(id), settingsTarget(pointer), "the %s, attachment %d, is not in the WXR", what, id)
			return 0
		}
		return id
	}
	return attachment(ix.SiteLogo, "logo", "/logo"), attachment(ix.SiteIcon, "icon", "/icon")
}

// proposeURLs guesses the URL rules (6.10.4). The rules that the schema file has are kept; if they differ from the
// guess, that is recorded.
func (imp *Import) proposeURLs(s *Settings, defs *content.Site) error {
	perm, err := imp.InferPermalinks(defs)
	if err != nil {
		return err
	}
	rule := func(written, guessed, pointer, what string) string {
		if written == "" {
			return guessed
		}
		if written != guessed {
			imp.channelNote(Review, schemaTarget(pointer), "the schema file has the URL rule %q for %s, which differs from %q "+
				"inferred from the old site; old URLs will need redirects", written, what, guessed)
		}
		return written
	}
	typeRule := func(name, what string, p Permalink) string {
		var written string
		if t := defs.Type(name); t != nil {
			written = t.URL
		}
		return rule(written, p.Rule, "/types/"+pointerEscaper.Replace(name)+"/url", what)
	}

	s.URLs.Post = typeRule(content.TypePost, "posts", perm.Post)
	s.URLs.Page = typeRule(content.TypePage, "pages", perm.Page)
	s.URLs.Author = rule(defs.AuthorURL, perm.Author.Rule, "/authorUrl", "author pages")
	for _, name := range slices.Sorted(maps.Keys(perm.Types)) {
		p := perm.Types[name]
		what := "the post type " + typeText(name)
		urls := TypeURLs{URL: typeRule(name, what, p), Archive: p.Archive}
		if t := defs.Type(name); t != nil && t.Archive != "" {
			if p.Archive != "" && t.Archive != p.Archive {
				imp.channelNote(Review, schemaTarget("/types/"+pointerEscaper.Replace(name)+"/archive"),
					"the schema file has the archive %q for %s, which differs from %q inferred from the old site; "+
						"old URLs will need redirects", t.Archive, what, p.Archive)
			}
			urls.Archive = t.Archive
		}
		s.URLs.Types[name] = urls
	}
	for _, name := range slices.Sorted(maps.Keys(perm.Taxonomies)) {
		var written string
		if t := defs.Taxonomy(name); t != nil {
			written = t.URL
		}
		s.URLs.Taxonomies[name] = rule(written, perm.Taxonomies[name].Rule, "/taxonomies/"+pointerEscaper.Replace(name)+"/url",
			"the taxonomy "+typeText(name))
	}
	if perm.DefaultCategory != "" {
		s.DefaultCategory = perm.DefaultCategory
		if slug, err := wxr.DecodeSlug(perm.DefaultCategory); err == nil {
			s.DefaultCategory = slug
		}
	}
	return nil
}

// reportSkippedTypes records, for each post type of the WXR whose items are not imported because the schema file does not
// define it, that they are not, once at the first item. The types that other conversions handle are left out.
func (imp *Import) reportSkippedTypes(defs *content.Site) {
	type skipped struct {
		first *wxr.Item
		n     int
	}
	var order []string
	skips := make(map[string]*skipped)
	for i := range imp.WXR.Items {
		it := &imp.WXR.Items[i]
		if ownedTypes[it.Type] || typeName(it.Type, defs) != "" {
			continue
		}
		sk := skips[it.Type]
		if sk == nil {
			sk = &skipped{first: it}
			skips[it.Type] = sk
			order = append(order, it.Type)
		}
		sk.n++
	}
	for _, wp := range order {
		sk := skips[wp]
		verb, pronoun := "are", "them"
		if sk.n == 1 {
			verb, pronoun = "is", "it"
		}
		imp.Report.Add(Note{
			Kind:   Skipped,
			Source: Source{File: imp.File, Line: sk.first.Line, Column: sk.first.Column, Record: recordItem, Type: wp},
			Message: fmt.Sprintf("%s of the post type %s %s not imported; define %s in the schema file to import %s",
				plural(sk.n, "item", "items"), typeText(wp), verb, typeText(wp), pronoun),
		})
	}
}

// proposeMailTags puts the special mail tags that the recipients of the forms have in s.MailTags, each with no address, for
// the person who imports to give them (6.10.1), and records them once for review. It reads the forms that Forms may
// import: those that are not in the trash nor an automatic draft, and whose additional settings do not stop the mail.
func (imp *Import) proposeMailTags(s *Settings) {
	for _, it := range imp.index().contactForms() {
		if discardedStatus(it.Status) != "" {
			continue
		}
		extra, _ := it.Meta.Get("_additional_settings")
		if _, values := additionalSettings(extra); mailSkipped(values) != "" {
			continue
		}
		m, _ := firstMeta(it.Meta, "_mail")
		if m.Value == "" {
			continue
		}
		v, err := Unserialize(nil, ItemSource(imp.File, it), m)
		if err != nil || v.Kind != phpserialize.Array {
			continue
		}
		for _, r := range splitRecipients(phpField(v, "recipient")) {
			if r.tag && strings.HasPrefix(r.text, "_") {
				s.MailTags[r.text] = ""
			}
		}
	}
	if len(s.MailTags) == 0 {
		return
	}
	names := slices.Sorted(maps.Keys(s.MailTags))
	for i, name := range names {
		names[i] = "[" + name + "]"
	}
	imp.channelNote(Review, Target{}, "the recipients of the forms of Contact Form 7 have the special mail tags %s, whose addresses the WXR does not have; "+
		"mailTags gives them, and a tag with no address is left out of the addresses to notify", noAt(shownList(names)))
}

// proposeMenus puts every menu of the WXR in s.Menus, each with no place, for the person who imports to give them (6.10.1),
// and records the menus, with the number of their published items, once for review. A site that had Polylang has the language
// of each menu too: the language that most of the entries and the terms that its published items link to are in.
func (imp *Import) proposeMenus(s *Settings) {
	terms := imp.menuTerms()
	if len(terms) == 0 {
		return
	}
	members := imp.menuMembers()
	counts := make(map[string]int, len(terms))
	var languages []string
	for _, t := range terms {
		key := menuKey(t)
		s.Menus[key] = MenuSettings{Locations: []string{}}
		counts[key] = 0
		for _, it := range members[t.Slug] {
			if it.Status == "publish" {
				counts[key]++
			}
		}
		if len(imp.index().polylang().langs) > 0 {
			slug := imp.menuLanguage(members[t.Slug])
			s.Menus[key] = MenuSettings{Locations: []string{}, Language: slug}
			languages = append(languages, quotedText(key)+" is "+quotedText(slug))
		}
	}
	guess := ""
	if languages != nil {
		guess = "; the language of each menu, which Polylang keeps where the WXR does not have it, is guessed from the pages and the terms " +
			"that its items link to (language gives the slug of the language of Polylang): " + shownList(languages)
	}
	imp.channelNote(Review, Target{}, "the WXR has %s: %s; the theme of WordPress keeps the places where they are shown, which the WXR does not have; "+
		"menus gives each the names of the places of the theme of the site (locations), and a menu with none is shown nowhere%s",
		plural(len(terms), "menu", "menus"), noAt(usedNamesOf(counts, "item", "items")), guess)
}

// menuLanguage guesses the slug of the language of Polylang of a menu whose items are members: the language that most of the
// entries and the terms that its published items link to are in, the first in the order of the languages of the WXR if
// two have as many, and the default language if there are none. What has no language of Polylang is in the default language.
func (imp *Import) menuLanguage(members []*wxr.Item) string {
	m := imp.index().polylang()
	def, _ := m.defaultLanguage()
	votes := make(map[string]int)
	for _, it := range members {
		if it.Status != "publish" {
			continue
		}
		var typ, object string
		var id int64
		if v, ok := firstMeta(it.Meta, "_menu_item_type"); ok {
			typ = strings.TrimSpace(v.Value)
		}
		if v, ok := firstMeta(it.Meta, "_menu_item_object"); ok {
			object = strings.TrimSpace(v.Value)
		}
		id, _ = metaID(it, "_menu_item_object_id")
		if id == 0 {
			continue
		}
		slug := ""
		switch typ {
		case "post_type":
			if post := imp.WXR.Post(id); post != nil {
				slug = m.ItemLanguage(post)
			} else {
				continue
			}
		case "taxonomy":
			if imp.WXR.Term(object, id) == nil {
				continue
			}
			slug, _, _ = m.TermLanguage(object, id)
		default:
			continue
		}
		if slug == "" {
			slug = def.Slug
		}
		if m.Lang(slug) != nil {
			votes[slug]++
		}
	}
	best := def.Slug
	most := 0
	for _, l := range m.langs {
		if votes[l.Slug] > most {
			best, most = l.Slug, votes[l.Slug]
		}
	}
	return best
}
