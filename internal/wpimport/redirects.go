package wpimport

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/siteplan"
	"github.com/WhiteRoomLab/whiteroom/internal/wxr"
)

// RedirectOptions is what Redirects needs besides the WXR: the schema file, with which the old permalinks are guessed
// again, and the documents that the other conversions made, with which the outputs of the new site are planned.
type RedirectOptions struct {
	Defs    *content.Site  // as InferPermalinks takes it; nil defines no type or taxonomy
	Terms   []content.Term // those of Terms and of TermCopies
	Authors []content.AuthorProfile
	Media   []content.Media
	Forms   []content.Form
}

// oldURL is an address of the old site that is to go to an imported entity.
type oldURL struct {
	from   string // a path in the site with an optional query, not yet in the canonical form
	to     string // the ID of the entity
	src    Source // what the record is about, if it is left out
	origin string // what the address is, for the records of the other addresses that it collides with
}

// redirectStatus is the status of every redirect of an import (6.10.1).
const redirectStatus = 301

// Redirects makes the redirects (6.6.6) from the old addresses of the WordPress site to what was imported, in the order of
// their froms, with the IDs that follow from the froms, each in the canonical form (content.CanonicalFrom) with the status
// 301, and records them with AddRef. The addresses are, for the entries that are published, the terms, the authors and the
// media that were imported (6.10.1, 6.10.4):
//
//   - the paths of the links of the entries in the WXR, and of the terms and the users in the REST API, that are not those of
//     the new site;
//   - the paths of the archives of the terms in a language of Polylang whose path in the old site was not that of the new site,
//     for the terms whose links the REST API did not give: the old path of the language and the path of the new rule (what the
//     import takes the old path of a term to be where it has no link);
//   - the paths that the old slugs and the old dates of an entry (_wp_old_slug, _wp_old_date) make with the permalink
//     structure that the links tell, as the guess of the permalinks gives it again, quietly;
//   - the addresses of the settings Basic of WordPress (?p=, ?page_id=, ?cat=, ?tag=, ?author=), and with lang=<slug> as well
//     for what is in a language of Polylang whose links had it;
//   - the files of the media, as MediaURLs gives them;
//   - the addresses of the languages of Polylang: the path that the home of each language had in the old site (/fr/ or
//     /language/fr/), if it is not that of the language in the new site, and /?lang=fr, which Polylang shows as the home of the
//     language. A language that the old site had on another host has none, and is recorded.
//
// An address that cannot be the from of a redirect, that is a path that the new site outputs (siteplan.Site.Plan, without a
// theme: the 404 pages and the assets of a theme are for the build to check), other than the page of its own target, or that
// two addresses with different targets share, is left out and recorded in the report; the redirects that are made are not.
// An address that differs from the path of its target only by the "/" at its end is not made, as the server makes it
// (6.6.8).
//
// Call it once, after Menus and so after Entries, Terms, Authors, Forms and Media. site is the one that Site returned, and
// opts has the documents that the conversions returned. The error is for what should not happen, such as a REST API that is
// not that of the WXR.
func (imp *Import) Redirects(site *content.Site, opts RedirectOptions) ([]content.Redirect, error) {
	switch {
	case site == nil:
		return nil, errors.New("the settings of the site are needed to make redirects")
	case imp.WXR == nil:
		return nil, errors.New("the WXR is needed to make redirects")
	case imp.entrySummaries == nil:
		return nil, errors.New("the entries must be made before the redirects")
	}
	if opts.Defs == nil {
		opts.Defs = &content.Site{}
	}
	pl, err := imp.oldPermalinks(opts.Defs)
	if err != nil {
		return nil, err
	}
	rp := imp.planOutputs(site, opts)
	rc := &redirectSources{imp: imp, site: site, rp: rp, pl: pl, in: newPermInference(imp, opts.Defs)}
	rc.collect()
	cands := slices.Concat(rc.links(), rc.termArchives(), rc.oldSlugs(), rc.basics(), rc.files(), rc.languageURLs())
	return imp.settleRedirects(site, rp, cands), nil
}

// redirectPlan is the outputs of the new site, with what the addresses are compared with.
type redirectPlan struct {
	plan *siteplan.Plan
	// outputs are the outputs of the plan by siteplan.FromKey of their paths: the first of each, in the order of the plan.
	outputs map[string]siteplan.Output
	// own is siteplan.FromKey of the path of the page of each entry, term and author that has one, by its ID.
	own map[string]string
}

// planOutputs plans the outputs of the new site from the entries that Entries gave and the documents of opts, without a
// theme, and reports nothing: what is wrong with them is for the checks of the build.
func (imp *Import) planOutputs(site *content.Site, opts RedirectOptions) *redirectPlan {
	s := &siteplan.Site{
		Settings:  content.SiteFile{Name: "site/settings.json"},
		Schema:    content.SiteFile{Name: "site/schema.yaml"},
		Site:      site,
		Entries:   make(map[string]*siteplan.Entry, len(imp.entrySummaries)),
		Terms:     make(map[string]*siteplan.Doc[content.Term], len(opts.Terms)),
		Media:     make(map[string]*siteplan.Doc[content.Media], len(opts.Media)),
		Authors:   make(map[string]*siteplan.Doc[content.AuthorProfile], len(opts.Authors)),
		Forms:     make(map[string]*siteplan.Doc[content.Form], len(opts.Forms)),
		Menus:     map[string]*siteplan.Doc[content.Menu]{},
		Redirects: map[string]*siteplan.Doc[content.Redirect]{},
	}
	for id, sum := range imp.entrySummaries {
		e := sum.e
		s.Entries[id] = &e
	}
	file := func(kind content.RefKind, id string) content.SiteFile {
		return content.SiteFile{Name: documentTarget(kind, id, "").File}
	}
	for _, v := range opts.Terms {
		s.Terms[v.ID] = &siteplan.Doc[content.Term]{File: file(content.RefTerm, v.ID), V: v}
	}
	for _, v := range opts.Media {
		s.Media[v.ID] = &siteplan.Doc[content.Media]{File: file(content.RefMedia, v.ID), V: v}
	}
	for _, v := range opts.Authors {
		s.Authors[v.ID] = &siteplan.Doc[content.AuthorProfile]{File: file(content.RefAuthor, v.ID), V: v}
	}
	for _, v := range opts.Forms {
		s.Forms[v.ID] = &siteplan.Doc[content.Form]{File: file(content.RefForm, v.ID), V: v}
	}
	plan := s.Plan(func(content.SiteFile, string, string) {})
	rp := &redirectPlan{plan: plan, outputs: make(map[string]siteplan.Output), own: make(map[string]string)}
	for _, o := range plan.Outputs {
		key := siteplan.FromKey(o.Path)
		if _, ok := rp.outputs[key]; !ok {
			rp.outputs[key] = o
		}
	}
	for id, path := range plan.EntryPaths {
		rp.own[id] = siteplan.FromKey(path)
	}
	for id, path := range plan.TermPaths {
		rp.own[id] = siteplan.FromKey(path)
	}
	for id, paths := range plan.AuthorPaths {
		if path, ok := paths[site.DefaultLanguage]; ok {
			rp.own[id] = siteplan.FromKey(path)
		}
	}
	return rp
}

// publishedEntry is an entry that Entries made and published, with its item.
type publishedEntry struct {
	it  *wxr.Item
	id  string
	sum *entrySummary
}

// redirectSources finds the old addresses of an import.
type redirectSources struct {
	imp  *Import
	site *content.Site
	rp   *redirectPlan
	pl   *Permalinks
	in   *permInference

	published []publishedEntry
	// authors are the authors that were imported, found by the first call of users.
	authors     []importedAuthor
	authorsMade bool
	// categories are the categories of the WXR that were imported, by their IDs.
	categories map[string]*wxr.Term
}

// collect finds the published entries, in the order of the items of the WXR, and the categories that were imported.
func (rc *redirectSources) collect() {
	imp := rc.imp
	for i := range imp.WXR.Items {
		it := &imp.WXR.Items[i]
		kind, id, ok := imp.IDs.Lookup(PostObject(it))
		if !ok || kind != content.RefEntry {
			continue
		}
		if _, ok := imp.Ref(content.RefEntry, id); !ok {
			continue
		}
		if sum := imp.entrySummaries[id]; sum != nil && sum.e.Rev != nil {
			rc.published = append(rc.published, publishedEntry{it: it, id: id, sum: sum})
		}
	}
	rc.categories = make(map[string]*wxr.Term)
	for i := range imp.WXR.Terms {
		if t := &imp.WXR.Terms[i]; t.Taxonomy == "category" {
			if id, ok := rc.term(t); ok {
				rc.categories[id] = t
			}
		}
	}
}

// term returns the ID of the term t of the WXR if it was imported.
func (rc *redirectSources) term(t *wxr.Term) (id string, ok bool) {
	kind, id, ok := rc.imp.IDs.Lookup(TermObject(t))
	if !ok || kind != content.RefTerm {
		return "", false
	}
	_, ok = rc.imp.Ref(content.RefTerm, id)
	return id, ok
}

func (rc *redirectSources) itemSource(it *wxr.Item) Source {
	return ItemSource(rc.imp.File, it)
}

// users returns the authors that were imported, with the user of the REST API that each is, if the users were given.
func (rc *redirectSources) users() []importedAuthor {
	if rc.authorsMade {
		return rc.authors
	}
	rc.authorsMade = true
	imp := rc.imp
	cands := imp.authorCandidates()
	imp.matchUsers(cands)
	var out []importedAuthor
	for _, c := range cands {
		kind, id, ok := imp.IDs.Lookup(UserObject(c.login))
		if !ok || kind != content.RefAuthor {
			continue
		}
		if _, ok := imp.Ref(content.RefAuthor, id); ok {
			out = append(out, importedAuthor{item: c, id: id})
		}
	}
	rc.authors = out
	return out
}

type importedAuthor struct {
	item *authorItem
	id   string
}

// links returns the paths of the links of the old site that the new site does not have at the same place: those of the
// published entries in the WXR, and of the terms and the users that were imported in the REST API.
func (rc *redirectSources) links() []oldURL {
	imp := rc.imp
	var out []oldURL
	differs := func(old, now string) bool { return siteplan.FromKey(old) != siteplan.FromKey(now) }
	for _, p := range rc.published {
		old, ok := linkPath(rc.in.home, p.it.Link)
		now, made := rc.rp.plan.EntryPaths[p.id]
		if ok && made && differs(old, now) {
			out = append(out, oldURL{from: old, to: p.id, src: rc.itemSource(p.it), origin: fmt.Sprintf("the link of item %d", p.it.ID)})
		}
	}
	if r := imp.REST; r != nil {
		for i := range r.Terms {
			t := &r.Terms[i]
			kind, id, ok := imp.IDs.Lookup(Object{Kind: ObjectTerm, Taxonomy: t.Taxonomy, ID: t.ID})
			if !ok || kind != content.RefTerm {
				continue
			}
			old, ok := linkPath(rc.in.restHome, t.Link)
			now, made := rc.rp.plan.TermPaths[id]
			if ok && made && differs(old, now) {
				out = append(out, oldURL{from: old, to: id, src: RESTTermSource(imp.RESTFile, t),
					origin: fmt.Sprintf("the link of term %d of the REST API", t.ID)})
			}
		}
		for _, a := range rc.users() {
			if a.item.user == nil {
				continue
			}
			old, ok := linkPath(rc.in.restHome, a.item.user.Link)
			now, made := rc.rp.plan.AuthorPaths[a.id][rc.site.DefaultLanguage]
			if ok && made && differs(old, now) {
				out = append(out, oldURL{from: old, to: a.id, src: RESTUserSource(imp.RESTFile, a.item.user),
					origin: fmt.Sprintf("the link of user %d of the REST API", a.item.user.ID)})
			}
		}
	}
	return out
}

// termArchives returns the old paths of the archives of the terms that are in a language of Polylang whose path in the old site
// (/pt/ or /language/pt/) is not that of the language in the new site. Where the REST API gave no link of the term, the old
// path is taken to be the path of the new rule, as it is for a site of one language: the path of the old language and the rest
// of the path of the term in the new site. A language that the old site had on another host, or in the query (?lang=), and one
// that the links do not tell, has none. If the old site wrote no language in its URLs (force_lang 0), the path of every language
// there was empty: the old path is the path of the term in the new site without the path of its language, if that differs from
// it. There is one for each term.
func (rc *redirectSources) termArchives() []oldURL {
	imp := rc.imp
	if len(imp.polylang().Languages()) == 0 {
		return nil
	}
	given := make(map[string]bool)
	if r := imp.REST; r != nil {
		for i := range r.Terms {
			t := &r.Terms[i]
			if _, ok := linkPath(rc.in.restHome, t.Link); !ok {
				continue
			}
			if kind, id, ok := imp.IDs.Lookup(Object{Kind: ObjectTerm, Taxonomy: t.Taxonomy, ID: t.ID}); ok && kind == content.RefTerm {
				given[id] = true
			}
		}
	}
	noLanguage := imp.polylang().noLanguageURLs
	var out []oldURL
	for i := range imp.WXR.Terms {
		t := &imp.WXR.Terms[i]
		id, ok := rc.term(t)
		if !ok || given[id] {
			continue
		}
		code, slug, ok := imp.termLanguage(rc.site, t)
		if !ok {
			continue
		}
		if slug == "" {
			for s, c := range imp.langCodes {
				if c == code {
					slug = s
				}
			}
		}
		l := imp.polylang().Lang(slug)
		if l == nil {
			continue
		}
		now := rc.site.LanguagePath(code)
		if !noLanguage && (!l.Known() || l.OtherHost > l.Links || l.Prefix() == "" || siteplan.FromKey(l.Prefix()) == siteplan.FromKey(now)) {
			continue
		}
		path, made := rc.rp.plan.TermPaths[id]
		if !made {
			continue
		}
		rest, ok := dropLanguagePrefix(now, path)
		if !ok || noLanguage && rest == path {
			continue
		}
		out = append(out, oldURL{from: imp.withLanguagePrefix(slug, rest), to: id, src: TermSource(imp.File, t),
			origin: fmt.Sprintf("the archive of term %d in the old path of its language", t.ID)})
	}
	return out
}

// basics returns the addresses of the settings Basic of WordPress, which it still takes under any other permalinks: ?p= for
// every published entry, and also ?page_id= for a page (the shortlink of a page is ?p=, and ?page_id= is what WordPress
// itself made for it), ?cat= for each category, ?tag= for each tag, and ?author= for each author.
func (rc *redirectSources) basics() []oldURL {
	var out []oldURL
	for _, p := range rc.published {
		src := rc.itemSource(p.it)
		lang := rc.imp.polylang().ItemLanguage(p.it)
		out = append(out, oldURL{from: "/?p=" + strconv.FormatInt(p.it.ID, 10), to: p.id, src: src,
			origin: fmt.Sprintf("the address ?p= of item %d", p.it.ID)})
		if rc.queryLanguage(lang) {
			out = append(out, oldURL{from: "/?p=" + strconv.FormatInt(p.it.ID, 10) + "&lang=" + queryEscape(lang), to: p.id, src: src,
				origin: fmt.Sprintf("the address ?p= and ?lang= of item %d", p.it.ID)})
		}
		if p.sum.e.E.Type == content.TypePage {
			out = append(out, oldURL{from: "/?page_id=" + strconv.FormatInt(p.it.ID, 10), to: p.id, src: src,
				origin: fmt.Sprintf("the address ?page_id= of item %d", p.it.ID)})
			if rc.queryLanguage(lang) {
				out = append(out, oldURL{from: "/?page_id=" + strconv.FormatInt(p.it.ID, 10) + "&lang=" + queryEscape(lang), to: p.id, src: src,
					origin: fmt.Sprintf("the address ?page_id= and ?lang= of item %d", p.it.ID)})
			}
		}
	}
	for i := range rc.imp.WXR.Terms {
		t := &rc.imp.WXR.Terms[i]
		id, ok := rc.term(t)
		if !ok {
			continue
		}
		lang, _, _ := rc.imp.polylang().TermLanguage(t.Taxonomy, t.ID)
		switch {
		case t.Taxonomy == "category" && t.ID >= 1:
			out = append(out, oldURL{from: "/?cat=" + strconv.FormatInt(t.ID, 10), to: id, src: TermSource(rc.imp.File, t),
				origin: fmt.Sprintf("the address ?cat= of term %d", t.ID)})
			if rc.queryLanguage(lang) {
				out = append(out, oldURL{from: "/?cat=" + strconv.FormatInt(t.ID, 10) + "&lang=" + queryEscape(lang), to: id, src: TermSource(rc.imp.File, t),
					origin: fmt.Sprintf("the address ?cat= and ?lang= of term %d", t.ID)})
			}
		case t.Taxonomy == "post_tag" && t.Slug != "":
			out = append(out, oldURL{from: "/?tag=" + queryEscape(t.Slug), to: id, src: TermSource(rc.imp.File, t),
				origin: fmt.Sprintf("the address ?tag= of term %d", t.ID)})
			if rc.queryLanguage(lang) {
				out = append(out, oldURL{from: "/?tag=" + queryEscape(t.Slug) + "&lang=" + queryEscape(lang), to: id, src: TermSource(rc.imp.File, t),
					origin: fmt.Sprintf("the address ?tag= and ?lang= of term %d", t.ID)})
			}
		}
	}
	for _, a := range rc.users() {
		id := a.item.id
		if id < 1 && a.item.user != nil {
			id = a.item.user.ID
		}
		if id >= 1 {
			out = append(out, oldURL{from: "/?author=" + strconv.FormatInt(id, 10), to: a.id, src: a.item.source,
				origin: fmt.Sprintf("the address ?author= of user %d", id)})
		}
	}
	return out
}

// queryLanguage reports whether the old site wrote the language of Polylang with the slug in the query (lang=fr), as it does
// with plain permalinks: the links of the items of some language had it, and none had a path of its language. It is so for every
// language of the site, also one that has no item with a link. The old addresses of the settings Basic of what is in the language
// have lang too then, which makes them match more of the request than ?lang= does, so that they win over it.
func (rc *redirectSources) queryLanguage(slug string) bool {
	m := rc.imp.polylang()
	return m.Lang(slug) != nil && m.queryURLs
}

// queryEscape escapes the characters of a slug that would end its value or change it in a query. The rest is as written, for
// content.CanonicalFrom to decode.
func queryEscape(s string) string {
	return strings.NewReplacer("&", "%26", "=", "%3D", "+", "%2B", "#", "%23").Replace(s)
}

// files returns the paths of the files of the media that were imported.
func (rc *redirectSources) files() []oldURL {
	var out []oldURL
	for _, m := range rc.imp.MediaURLs() {
		src := Source{File: rc.imp.File, Record: recordItem, ID: m.Post, Type: "attachment"}
		if it := rc.imp.WXR.Post(m.Post); it != nil {
			src = rc.itemSource(it)
		}
		out = append(out, oldURL{from: m.Path, to: m.Media, src: src, origin: fmt.Sprintf("a file of item %d", m.Post)})
	}
	return out
}

// languageURLs returns the addresses of the homes of the languages of Polylang in the old site, which go to the home of the
// language in the new site: its front page, if the site has one in the language, and else its path. They are the path of the
// language in the old site, unless the new site has the language at the same path, and /?lang=<slug>, which Polylang serves as
// the home of the language. A language that the old site had on another host has none, as the new site has one host: it is
// recorded once. The number of the addresses is that of the languages.
func (rc *redirectSources) languageURLs() []oldURL {
	imp := rc.imp
	var out []oldURL
	for _, l := range imp.polylang().Languages() {
		code, ok := imp.langCodes[l.Slug]
		if !ok {
			continue
		}
		src := imp.languageSource(l)
		if l.OtherHost > l.Links {
			imp.Report.Add(Entry{Kind: Review, Source: src, Message: noAt(fmt.Sprintf(
				"the language %s of Polylang had another host than the home in the old site (published items with a link on it: %d), "+
					"and the new site has one host, so the old addresses of the language have no redirects; the language is at %q here",
				quotedText(l.Slug), l.OtherHost, rc.site.LanguagePath(code)))})
			continue
		}
		to := rc.site.FrontPage[code]
		now := rc.site.LanguagePath(code)
		if to == "" {
			to = now
		}
		if old := l.Prefix(); old != "" && siteplan.FromKey(old) != siteplan.FromKey(now) {
			out = append(out, oldURL{from: old, to: to, src: src, origin: fmt.Sprintf("the path %s of the language %s", strconv.Quote(old), quotedText(l.Slug))})
		}
		out = append(out, oldURL{from: "/?lang=" + queryEscape(l.Slug), to: to, src: src,
			origin: fmt.Sprintf("the address ?lang= of the language %s", quotedText(l.Slug))})
	}
	return out
}

// oldValue is a value of _wp_old_slug or _wp_old_date.
type oldValue struct {
	value string
	meta  wxr.Meta
}

// oldSkip is the entries of one post type whose old slugs and dates are not used, counted for one record.
type oldSkip struct {
	typ    string
	reason string
	src    Source
	items  int
}

// structure returns the structure of the permalinks of the old site that makes the paths of the entries of the type typ
// from their slugs and dates, or why there is none that can.
func (rc *redirectSources) structure(typ string) (tokens template, reason string) {
	var p Permalink
	switch typ {
	case content.TypePost:
		p = rc.pl.Post
	case content.TypePage:
		p = rc.pl.Page
	default:
		var ok bool
		if p, ok = rc.pl.Types[typ]; !ok {
			return nil, "its permalink structure is not known"
		}
	}
	switch {
	case typ == content.TypePage || slices.ContainsFunc(p.tokens, func(tk token) bool { return tk.tag == tagPath }):
		return nil, "only types without parents have old slugs and dates in WordPress"
	case len(p.tokens) == 0:
		return nil, "its permalink structure is not known"
	case !slices.ContainsFunc(p.tokens, func(tk token) bool { return tk.tag == tagSlug || tk.tag >= tagYear && tk.tag <= tagDay }):
		return nil, fmt.Sprintf("its permalink structure %q has neither the slug nor the date", p.Structure)
	}
	return p.tokens, ""
}

// oldSlugs returns the old addresses that the old slugs and the old dates of the published entries make: the entry has the
// slug and the date that it has now, and the old ones, and each pair of them makes the path of the structure, except the pair
// that it has now. They are in the order that WordPress tries them in: the old slugs with the current date, the current slug
// with the old dates, and the old slugs with the old dates. An entry of a type whose structure cannot make them is counted in
// a record of its type.
func (rc *redirectSources) oldSlugs() []oldURL {
	var out []oldURL
	var skipped []*oldSkip
	for _, p := range rc.published {
		var slugs, dates []oldValue
		for _, m := range p.it.Meta {
			switch m.Key {
			case "_wp_old_slug":
				slugs = append(slugs, oldValue{m.Value, m})
			case "_wp_old_date":
				dates = append(dates, oldValue{strings.TrimSpace(m.Value), m})
			}
		}
		if len(slugs) == 0 && len(dates) == 0 {
			continue
		}
		tokens, reason := rc.structure(p.it.Type)
		if reason != "" {
			i := slices.IndexFunc(skipped, func(n *oldSkip) bool { return n.typ == p.it.Type })
			if i < 0 {
				first := slices.Concat(slugs, dates)[0]
				skipped = append(skipped, &oldSkip{typ: p.it.Type, reason: reason, src: MetaSource(rc.itemSource(p.it), first.meta)})
				i = len(skipped) - 1
			}
			skipped[i].items++
			continue
		}
		out = append(out, rc.entryOldURLs(p, tokens, slugs, dates)...)
	}
	for _, n := range skipped {
		rc.imp.Report.Add(Entry{Kind: Skipped, Source: n.src, Message: noAt(fmt.Sprintf("the old slugs and dates of %s of the post type %s are not used: %s",
			count(n.items, "item"), typeText(n.typ), n.reason))})
	}
	return out
}

func oldAddresses(n int) string {
	if n == 1 {
		return "1 old address"
	}
	return fmt.Sprintf("%d old addresses", n)
}

// maxOldURLs is the number of old addresses that are made from the old slugs and the old dates of one entry.
const maxOldURLs = 100

// entryOldURLs returns the old addresses of the entry p whose structure is tokens, from its old slugs and dates.
func (rc *redirectSources) entryOldURLs(p publishedEntry, tokens template, slugs, dates []oldValue) []oldURL {
	imp := rc.imp
	it := p.it
	itemSrc := rc.itemSource(it)
	hasSlug := slices.ContainsFunc(tokens, func(tk token) bool { return tk.tag == tagSlug })
	hasDate := slices.ContainsFunc(tokens, func(tk token) bool { return tk.tag >= tagYear && tk.tag <= tagDay })
	skip := func(m wxr.Meta, format string, args ...any) {
		imp.Report.Add(Entry{Kind: Skipped, Source: MetaSource(itemSrc, m), Message: noAt(fmt.Sprintf(format, args...))})
	}

	var base *sample
	if it.Type == content.TypePost {
		base = rc.in.postSample(it, "")
	} else {
		base = &sample{id: it.ID}
		base.vals[tagSlug] = slugValue(it.Name)
	}
	cur := slugValue(it.Name)
	type choice struct {
		slug, date string
		meta       *wxr.Meta // of the old value; nil for the current one
	}
	slugChoices := []choice{{slug: cur}}
	if hasSlug {
		seen := map[string]bool{cur: true}
		for _, s := range slugs {
			v := slugValue(s.value)
			switch {
			case v == "":
				skip(s.meta, "the old slug %q is not used: it cannot be in a path", s.value)
			case !seen[v]:
				seen[v] = true
				slugChoices = append(slugChoices, choice{slug: v, meta: &s.meta})
			}
		}
	}
	dateChoices := []choice{{}}
	if hasDate {
		seen := map[string]bool{}
		if len(it.Date) >= len("2006-01-02") {
			seen[it.Date[:len("2006-01-02")]] = true
		}
		for _, d := range dates {
			// WordPress writes it as Y-m-d.
			if _, err := time.Parse("2006-01-02", d.value); err != nil {
				skip(d.meta, "the old date %q is not used: it is not a date like 2006-01-02", d.value)
				continue
			}
			if !seen[d.value] {
				seen[d.value] = true
				dateChoices = append(dateChoices, choice{date: d.value, meta: &d.meta})
			}
		}
	}

	hasCategory := slices.ContainsFunc(tokens, func(tk token) bool { return tk.tag == tagCategory })
	category := ""
	if hasCategory {
		category = rc.category(p, tokens, base)
	}
	// WordPress finds a post by an old slug with the current date, by the current slug with an old date, and else by any
	// old slug with any old date, in this order. Only the first maxOldURLs pairs are tried, so that an entry with many
	// old values cannot make a quadratic number of them.
	oldSlugs, oldDates := slugChoices[1:], dateChoices[1:]
	total := len(oldSlugs) + len(oldDates) + len(oldSlugs)*len(oldDates)
	var out []oldURL
	cannot := 0
	var cannotMeta *wxr.Meta
	tried := 0
	try := func(sc, dc choice) bool {
		if tried == maxOldURLs {
			return false
		}
		tried++
		c := *base
		c.vals[tagSlug] = sc.slug
		s := &c
		if dc.meta != nil {
			s, _ = c.withDate(dc.date)
		}
		m, what := sc.meta, fmt.Sprintf("the old slug %q", sc.slug)
		switch {
		case sc.meta != nil && dc.meta != nil:
			what += fmt.Sprintf(" and the old date %q", dc.date)
		case sc.meta == nil:
			m, what = dc.meta, fmt.Sprintf("the old date %q", dc.date)
		}
		path, ok := tokens.fill(s, category)
		if !ok {
			cannot++
			if cannotMeta == nil {
				cannotMeta = m
			}
			return true
		}
		path = imp.withLanguagePrefix(imp.polylang().ItemLanguage(it), path)
		out = append(out, oldURL{from: path, to: p.id, src: MetaSource(itemSrc, *m), origin: fmt.Sprintf("%s of item %d", what, it.ID)})
		return true
	}
	cur0, curDate := slugChoices[0], dateChoices[0]
	for _, sc := range oldSlugs {
		try(sc, curDate)
	}
	for _, dc := range oldDates {
		try(cur0, dc)
	}
	for _, sc := range oldSlugs {
		for _, dc := range oldDates {
			if !try(sc, dc) {
				break
			}
		}
	}
	first := slices.Concat(slugs, dates)
	if cannot > 0 {
		skip(*cannotMeta, "%s of the old slugs and dates are not used: the old addresses cannot be made, because the item has no value for the structure of its permalinks",
			oldAddresses(cannot))
	}
	if left := total - tried; left > 0 && len(first) > 0 {
		skip(first[0].meta, "%s of the old slugs and dates are not used: only the first %d are made for an item", oldAddresses(left), maxOldURLs)
	}
	return out
}

// category returns the value of the tag %category% in the old address of the post p: that of its link, if the link follows
// the structure tokens, and else the path of the first category of its revision as the WXR writes it, or of the default
// category if it has none.
func (rc *redirectSources) category(p publishedEntry, tokens template, base *sample) string {
	if path, ok := rc.in.itemPath(p.it); ok {
		s := *base
		s.path = path
		if c, ok := tokens.category(&s); ok {
			return c
		}
	}
	written := ""
	if cats := p.sum.e.Rev.Terms[content.TaxonomyCategory]; len(cats) > 0 {
		if t := rc.categories[cats[0]]; t != nil {
			written = t.Slug
		}
	}
	if written == "" {
		written = rc.pl.DefaultCategory
	}
	if written == "" {
		return ""
	}
	if c := rc.in.known.path(written); c != "" {
		return c
	}
	return slugValue(written)
}

// settleRedirects makes the redirects of the addresses cands, leaving out and recording those that cannot be: a from that
// content.Redirect.Validate rejects; one that is a path that the new site outputs; and those that share a from (as
// siteplan.FromKey compares them) with another target. The page of the target itself is left out without a record: an old
// address that is its path, or differs only by the "/" at its end, needs no redirect. Addresses with the same from and the
// same target make one redirect, with the smallest from.
func (imp *Import) settleRedirects(site *content.Site, rp *redirectPlan, cands []oldURL) []content.Redirect {
	type found struct {
		oldURL
		canon string
		id    string
	}
	recorded := make(map[Entry]bool)
	record := func(src Source, format string, args ...any) {
		e := Entry{Kind: Skipped, Source: src, Message: noAt(fmt.Sprintf(format, args...))}
		if !recorded[e] {
			recorded[e] = true
			imp.Report.Add(e)
		}
	}
	groups := make(map[string][]found)
	for _, c := range cands {
		canon := content.CanonicalFrom(c.from)
		id := imp.IDs.NewID(content.RefRedirect, "redirect\x00"+canon)
		r := content.Redirect{ID: id, From: canon, To: c.to, Status: redirectStatus}
		r.Normalize()
		if err := r.Validate(site, imp.Ref); err != nil {
			record(c.src, "the old address %s is not imported as a redirect: %s", strconv.Quote(canon), errorText(err))
			continue
		}
		key := siteplan.FromKey(canon)
		if own, ok := rp.own[c.to]; ok && own == key {
			continue
		}
		if o, ok := rp.outputs[key]; ok {
			record(c.src, "the old address %s is not imported as a redirect: the new site has %s at the same path", strconv.Quote(canon), o.Src.What)
			continue
		}
		groups[key] = append(groups[key], found{c, canon, id})
	}

	var out []content.Redirect
	for _, key := range slices.Sorted(maps.Keys(groups)) {
		g := groups[key]
		targets := make(map[string]bool)
		for _, f := range g {
			targets[f.to] = true
		}
		if len(targets) > 1 {
			// The others of an address are the origins of the addresses of the other targets, which are the same for
			// the addresses of one target.
			byOrigin := make(map[string]string)
			for _, f := range g {
				if to, seen := byOrigin[f.origin]; seen && to != f.to {
					byOrigin[f.origin] = ""
				} else if !seen {
					byOrigin[f.origin] = f.to
				}
			}
			origins := slices.Sorted(maps.Keys(byOrigin))
			own := make(map[string]int)
			for _, to := range byOrigin {
				own[to]++
			}
			others := make(map[string]string)
			for _, f := range g {
				text, ok := others[f.to]
				if !ok {
					var shown []string
					for _, o := range origins {
						if len(shown) == maxLostShown {
							break
						}
						if byOrigin[o] != f.to {
							shown = append(shown, o)
						}
					}
					text = shownList(shown)
					if n := len(origins) - own[f.to] - len(shown); n > 0 {
						text += fmt.Sprintf(", and %d more", n)
					}
					others[f.to] = text
				}
				record(f.src, "the old address %s is not imported as a redirect: it is also %s, and a redirect has one target",
					strconv.Quote(f.canon), text)
			}
			continue
		}
		from := slices.MinFunc(g, func(a, b found) int { return strings.Compare(a.canon, b.canon) })
		r := content.Redirect{ID: from.id, From: from.canon, To: from.to, Status: redirectStatus}
		imp.AddRef(content.RefRedirect, r.ID, content.Ref{})
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b content.Redirect) int { return strings.Compare(a.From, b.From) })
	return out
}
