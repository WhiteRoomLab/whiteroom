package wpimport

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
)

// Site makes the site settings (6.6.8) of s, the settings that the person corrected, and defs, the schema file of the
// developer as UnmarshalSchema reads it, or nil: the settings document and the items of the schema file that the URL
// rules of s fill. The front page, the page of the posts, the logo and the icon are given as IDs in WordPress, which Site
// finds in imp.IDs and checks with imp.Ref, so it is called after the plan has given the entries and the media their IDs
// and recorded them with AddRef (6.10.5), and before Terms, Authors and the conversion of the entries, which need the
// site. Called before the plan, it leaves out all of them that s names, as not imported. Those that were not imported
// are left out, and recorded each time Site is called. The error is content.Errors that name the places in s by their
// JSON Pointers, and in the schema file by theirs if the problem is in what the developer wrote.
func (imp *Import) Site(s *Settings, defs *content.Site) (*content.Site, error) {
	if s == nil {
		return nil, errors.New("the settings are needed to make the site settings")
	}
	var errs content.Errors
	fail := func(pointer, format string, args ...any) {
		errs = append(errs, &content.Error{Path: pointer, Msg: fmt.Sprintf(format, args...)})
	}

	st := &s.Site
	ls := imp.languageSet(s, fail)
	imp.langCodes = ls.bySlug
	site := &content.Site{
		URL:                   st.URL,
		TimeZone:              st.TimeZone,
		Languages:             ls.codes,
		DefaultLanguage:       st.Language,
		PrefixDefaultLanguage: st.PrefixDefaultLanguage,
		PostsPerPage:          st.PostsPerPage,
		SEO:                   content.SiteSEO{NoIndex: st.NoIndex},
		AllowHTML:             st.AllowHTML,
	}
	// The default language has the name and the tagline of the site; the others have those of languages.
	names, taglines := content.Localized{}, content.Localized{}
	text := func(code, name, tagline string) {
		if name != "" {
			names[code] = name
		}
		if tagline != "" {
			taglines[code] = tagline
		}
	}
	if !ls.on || ls.defaultSlug != "" {
		text(st.Language, st.Name, st.Tagline)
	}
	for _, slug := range slices.Sorted(maps.Keys(ls.bySlug)) {
		if slug != ls.defaultSlug {
			text(ls.bySlug[slug], s.Languages[slug].Name, s.Languages[slug].Tagline)
		}
	}
	if len(names) > 0 {
		site.Name = names
	}
	if len(taglines) > 0 {
		site.Tagline = taglines
	}
	// found returns the ID of the entity of kind that the post n of WordPress became. If there is none, it records that
	// n was not imported, as the thing that what names at pointer in the settings and in the settings document.
	found := func(n int64, kind content.RefKind, pointer, what, noun string) string {
		switch {
		case n == 0:
			return ""
		case n < 0:
			fail("/site/"+pointer, "invalid ID %d: use 0 for none, or the ID of the %s in WordPress", n, noun)
			return ""
		}
		if k, id, ok := imp.IDs.Lookup(Object{Kind: ObjectPost, ID: n}); ok && k == kind {
			return id
		}
		imp.addNote(Skipped, imp.postSource(n), settingsTarget("/"+pointer), "the %s, %s %d, is not imported", what, noun, n)
		return ""
	}
	if ls.on {
		var postsOwn string
		site.FrontPage, _ = imp.pages(&ls, st.Language, st.FrontPage, "frontPage", "front page", found)
		site.PostsPage, postsOwn = imp.pages(&ls, st.Language, st.PostsPage, "postsPage", "posts page", found)
		// A posts page that the translation group of the named page gives needs a front page in its language, which the settings
		// cannot give: it is left out. The one that the settings name is checked, so that the error is at the setting.
		for _, code := range slices.Sorted(maps.Keys(site.PostsPage)) {
			if code != postsOwn && site.FrontPage[code] == "" {
				imp.addNote(Skipped, imp.postSource(st.PostsPage), settingsTarget("/postsPage/"+pointerEscaper.Replace(code)),
					"the posts page in the language %q is left out: the site has no front page in that language", code)
				delete(site.PostsPage, code)
			}
		}
		if len(site.FrontPage) == 0 {
			site.FrontPage = nil
		}
		if len(site.PostsPage) == 0 {
			site.PostsPage = nil
		}
	} else {
		if id := found(st.FrontPage, content.RefEntry, "frontPage", "front page", "page"); id != "" {
			site.FrontPage = content.Localized{st.Language: id}
		}
		if id := found(st.PostsPage, content.RefEntry, "postsPage", "posts page", "page"); id != "" {
			site.PostsPage = content.Localized{st.Language: id}
		}
	}
	site.Logo = found(st.Logo, content.RefMedia, "logo", "logo", "attachment")
	site.Icon = found(st.Icon, content.RefMedia, "icon", "icon", "attachment")

	if defs != nil {
		site.Types = slices.Clone(defs.Types)
		site.Taxonomies = slices.Clone(defs.Taxonomies)
	}
	site.AuthorURL = s.URLs.Author
	setSchemaURLs(site, s, fail)
	checkBlockNames(&s.Blocks, fail)
	checkPageTemplates(s.PageTemplates, fail)
	checkSEOPlugin(s.SEO.Plugin, fail)
	checkFieldTable(site, s.Fields, fail)
	checkMailTags(s.MailTags, fail)
	imp.checkMenus(s.Menus, s.Languages, ls.defaultSlug, fail)

	site.NormalizeSettings()
	if err := site.Validate(imp.Ref); err != nil {
		var invalid content.Errors
		if !errors.As(err, &invalid) {
			invalid = content.Errors{{Msg: err.Error()}}
		}
		for _, e := range invalid {
			path := importPointer(e.Path, s)
			// The errors of the languages that Site has said are not said again.
			if ls.saidAbout(path) {
				continue
			}
			errs = append(errs, &content.Error{Path: path, Msg: e.Msg})
		}
	}
	if len(errs) > 0 {
		return nil, dedupe(errs)
	}
	return site, nil
}

// checkSEOPlugin fails if name is neither empty nor the name of an SEO plugin.
func checkSEOPlugin(name string, fail func(pointer, format string, args ...any)) {
	if name == "" || seoPluginNamed(name) != nil {
		return
	}
	names := make([]string, len(seoPlugins))
	for i := range seoPlugins {
		names[i] = seoPlugins[i].name
	}
	fail("/seo/plugin", "unknown SEO plugin %q: use %s or %s, or leave it empty", name, strings.Join(names[:len(names)-1], ", "), names[len(names)-1])
}

// checkFieldTable fails for each post type of table that site does not have, each key whose field its type does not have,
// and each key after the first that names a field that another key names.
func checkFieldTable(site *content.Site, table map[string]map[string]string, fail func(pointer, format string, args ...any)) {
	for _, typ := range slices.Sorted(maps.Keys(table)) {
		pointer := "/fields/" + pointerEscaper.Replace(typ)
		def := site.Type(typ)
		if def == nil {
			fail(pointer, "type %q is not in the schema file", typ)
			continue
		}
		keyOf := make(map[string]string)
		for _, key := range slices.Sorted(maps.Keys(table[typ])) {
			name := table[typ][key]
			prev, taken := keyOf[name]
			switch {
			case name == "":
			case !slices.ContainsFunc(def.Fields, func(f content.FieldDef) bool { return f.Name == name }):
				fail(pointer+"/"+pointerEscaper.Replace(key), "the type %s has no field %q", typeText(typ), name)
			case taken:
				fail(pointer+"/"+pointerEscaper.Replace(key), "the field %q is also that of %q", name, prev)
			default:
				keyOf[name] = key
			}
		}
	}
}

// setSchemaURLs puts the URL rules of s into the types and the taxonomies of site, which have the definitions of the
// schema file. post, page, category and tag are added to the front if they are not defined, and left out if they would
// have nothing but the name.
func setSchemaURLs(site *content.Site, s *Settings, fail func(pointer, format string, args ...any)) {
	var addedTypes []content.TypeDef
	for _, b := range []struct{ name, rule string }{{content.TypePost, s.URLs.Post}, {content.TypePage, s.URLs.Page}} {
		if i := slices.IndexFunc(site.Types, func(t content.TypeDef) bool { return t.Name == b.name }); i >= 0 {
			site.Types[i].URL = b.rule
		} else if b.rule != "" {
			addedTypes = append(addedTypes, content.TypeDef{Name: b.name, URL: b.rule})
		}
	}
	site.Types = slices.DeleteFunc(append(addedTypes, site.Types...), func(t content.TypeDef) bool {
		return (t.Name == content.TypePost || t.Name == content.TypePage) &&
			t.Label == "" && t.URL == "" && len(t.Taxonomies) == 0 && len(t.Fields) == 0
	})
	for _, name := range slices.Sorted(maps.Keys(s.URLs.Types)) {
		pointer := "/urls/types/" + pointerEscaper.Replace(name)
		i := slices.IndexFunc(site.Types, func(t content.TypeDef) bool { return t.Name == name })
		switch {
		case name == content.TypePost || name == content.TypePage:
			fail(pointer, "type %q is not a custom type; use urls.%s", name, name)
		case i < 0:
			fail(pointer, "type %q is not in the schema file", name)
		default:
			site.Types[i].URL, site.Types[i].Archive = s.URLs.Types[name].URL, s.URLs.Types[name].Archive
		}
	}

	var addedTaxonomies []content.TaxonomyDef
	for _, name := range []string{content.TaxonomyCategory, content.TaxonomyTag} {
		rule, ok := s.URLs.Taxonomies[name]
		if !ok {
			continue
		}
		if i := slices.IndexFunc(site.Taxonomies, func(t content.TaxonomyDef) bool { return t.Name == name }); i >= 0 {
			site.Taxonomies[i].URL = rule
		} else if rule != "" {
			addedTaxonomies = append(addedTaxonomies, content.TaxonomyDef{Name: name, URL: rule})
		}
	}
	site.Taxonomies = slices.DeleteFunc(append(addedTaxonomies, site.Taxonomies...), func(t content.TaxonomyDef) bool {
		return (t.Name == content.TaxonomyCategory || t.Name == content.TaxonomyTag) && t.Label == "" && t.URL == ""
	})
	for _, name := range slices.Sorted(maps.Keys(s.URLs.Taxonomies)) {
		if name == content.TaxonomyCategory || name == content.TaxonomyTag {
			continue
		}
		if i := slices.IndexFunc(site.Taxonomies, func(t content.TaxonomyDef) bool { return t.Name == name }); i < 0 {
			fail("/urls/taxonomies/"+pointerEscaper.Replace(name), "taxonomy %q is not in the schema file", name)
		} else {
			site.Taxonomies[i].URL = s.URLs.Taxonomies[name]
		}
	}
}

// checkBlockNames fails for each value of the maps that is neither empty nor a name that whiteroom accepts.
func checkBlockNames(b *BlockSettings, fail func(pointer, format string, args ...any)) {
	for _, m := range []struct {
		pointer string
		names   map[string]string
	}{
		{"/blocks/presets/color/", b.Presets.Color},
		{"/blocks/presets/gradient/", b.Presets.Gradient},
		{"/blocks/presets/fontSize/", b.Presets.FontSize},
		{"/blocks/presets/fontFamily/", b.Presets.FontFamily},
		{"/blocks/presets/spacing/", b.Presets.Spacing},
		{"/blocks/variants/", b.Variants},
		{"/blocks/marks/", b.Marks},
		{"/blocks/imageSizes/", b.ImageSizes},
	} {
		for _, key := range slices.Sorted(maps.Keys(m.names)) {
			if name := m.names[key]; name != "" {
				if err := content.CheckName(name); err != nil {
					fail(m.pointer+pointerEscaper.Replace(key), "%s", err.Error())
				}
			}
		}
	}
}

// checkPageTemplates fails for each value of names that is neither empty nor a name that whiteroom accepts.
func checkPageTemplates(names map[string]string, fail func(pointer, format string, args ...any)) {
	for _, key := range slices.Sorted(maps.Keys(names)) {
		if name := names[key]; name != "" {
			if err := content.CheckName(name); err != nil {
				fail("/pageTemplates/"+pointerEscaper.Replace(key), "%s", err.Error())
			}
		}
	}
}

// checkMailTags fails for each name that is not that of a special mail tag, and each address that whiteroom does not accept.
func checkMailTags(tags map[string]string, fail func(pointer, format string, args ...any)) {
	for _, name := range slices.Sorted(maps.Keys(tags)) {
		pointer := "/mailTags/" + pointerEscaper.Replace(name)
		if !strings.HasPrefix(name, "_") || !fieldNameRE.MatchString(strings.TrimPrefix(name, "_")) {
			fail(pointer, "%q is not the name of a special mail tag: write it without the brackets, such as _site_admin_email", name)
			continue
		}
		if addr := tags[name]; addr != "" && content.CheckEmail(content.NormalizeEmail(addr)) != nil {
			fail(pointer, "the address of the mail tag %s is not an email address that whiteroom accepts: use a plain address with a domain in ASCII", name)
		}
	}
}

// checkMenus fails for each key of menus that is not the slug of a menu of the WXR, each language that is not a key of languages
// (and any, if there are no languages), each location that whiteroom does not accept or that the menu already has, and each
// location that another menu in the same language has. defaultSlug is the slug of the default language, which a menu with no
// language is in.
func (imp *Import) checkMenus(menus map[string]MenuSettings, languages map[string]LanguageSettings, defaultSlug string, fail func(pointer, format string, args ...any)) {
	known := make(map[string]bool)
	if imp.WXR != nil {
		for _, t := range imp.menuTerms() {
			known[menuKey(t)] = true
		}
	}
	type place struct{ language, location string }
	owner := make(map[place]string)
	for _, key := range slices.Sorted(maps.Keys(menus)) {
		pointer := "/menus/" + pointerEscaper.Replace(key)
		if !known[key] {
			fail(pointer, "%q is not the slug of a menu in the WXR", key)
			continue
		}
		language := menus[key].Language
		if language != "" {
			if _, ok := languages[language]; !ok {
				fail(pointer+"/language", "%q is not the slug of a language in languages", language)
			}
		} else {
			language = defaultSlug
		}
		seen := make(map[string]bool)
		for i, location := range menus[key].Locations {
			at := pointer + "/locations/" + strconv.Itoa(i)
			p := place{language, location}
			switch err := content.CheckName(location); {
			case err != nil:
				fail(at, "%s", err.Error())
			case seen[location]:
				fail(at, "the menu has the location %q twice", location)
			case owner[p] != "" && len(languages) > 0:
				fail(at, "the location %q is also that of the menu %q in the same language: a place shows one menu in a language", location, owner[p])
			case owner[p] != "":
				fail(at, "the location %q is also that of the menu %q: a place shows one menu", location, owner[p])
			}
			seen[location] = true
			if owner[p] == "" {
				owner[p] = key
			}
		}
	}
}

// importPointer returns the JSON Pointer in s for p, the pointer of an error of the site settings. What is in the schema
// file and not in s keeps its pointer.
func importPointer(p string, s *Settings) string {
	key, rest, _ := strings.Cut(strings.TrimPrefix(p, "/"), "/")
	switch key {
	case "name", "tagline":
		// The default language has the name and the tagline of the site, and the others those of their languages in the settings.
		if lang := pointerUnescaper.Replace(rest); lang != "" && lang != s.Site.Language {
			if slug := languageSlug(s, lang); slug != "" {
				return "/languages/" + pointerEscaper.Replace(slug) + "/" + key
			}
		}
		return "/site/" + key
	case "url", "timeZone", "postsPerPage", "frontPage", "postsPage", "logo", "icon":
		return "/site/" + key
	case "languages", "defaultLanguage":
		return "/site/language"
	case "authorUrl":
		return "/urls/author"
	case "types":
		name, field, _ := strings.Cut(rest, "/")
		_, custom := s.URLs.Types[pointerUnescaper.Replace(name)]
		switch {
		case field == "url" && name == content.TypePost:
			return "/urls/post"
		case field == "url" && name == content.TypePage:
			return "/urls/page"
		case (field == "url" || field == "archive") && custom:
			return "/urls/types/" + name + "/" + field
		}
	case "taxonomies":
		name, field, _ := strings.Cut(rest, "/")
		if _, ok := s.URLs.Taxonomies[pointerUnescaper.Replace(name)]; ok && field == "url" {
			return "/urls/taxonomies/" + name
		}
	}
	return p
}

// languageSlug returns the slug of the language of Polylang that has the code in the settings, or "" if none has it. Of
// several, it is the first by the slug.
func languageSlug(s *Settings, code string) string {
	for _, slug := range slices.Sorted(maps.Keys(s.Languages)) {
		if s.Languages[slug].Code == code {
			return slug
		}
	}
	return ""
}

// dedupe removes the errors that repeat the path and the message of an earlier one.
func dedupe(errs content.Errors) content.Errors {
	type key struct{ path, msg string }
	seen := make(map[key]bool, len(errs))
	out := errs[:0]
	for _, e := range errs {
		if k := (key{e.Path, e.Msg}); !seen[k] {
			seen[k] = true
			out = append(out, e)
		}
	}
	return out
}
