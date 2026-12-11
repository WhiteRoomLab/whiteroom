package build

import (
	"html/template"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/render"
	"github.com/WhiteRoomLab/whiteroom/internal/siteplan"
	"github.com/WhiteRoomLab/whiteroom/internal/theme"
)

// renderKey is an entry and a renderer, by which postsBodies keeps what it makes once.
type renderKey struct {
	id string
	r  *render.Renderer
}

// renderedEntry is what renderEntry returns.
type renderedEntry struct {
	html map[string]template.HTML
	css  render.CSS
	err  error
}

// pageData returns the data of the page template of p, which r renders in the language of p, with menus, the menus of
// the language (menusOf), and the CSS that the page needs: that of the body and the fields of its entry. It leaves
// SiteCSS and PageCSS, which depend on the files of the CSS, to the caller. The error is that of rendering the entry
// (renderEntry).
func (b *builder) pageData(p *siteplan.Page, r *render.Renderer, menus map[string][]MenuItem) (*Page, render.CSS, error) {
	url := r.URL(p.Path)
	data := &Page{
		Kind:         kindName(p.Kind),
		Language:     p.Language,
		Front:        p.Front,
		PageTitle:    b.pageTitle(p),
		Title:        b.heading(p),
		URL:          url,
		Site:         b.siteData(p.Language, r),
		Menus:        currentMenus(menus, url),
		Translations: b.translations(p, r),
	}
	var css render.CSS
	if p.Entry != nil {
		html, entryCSS, err := b.entryHTML(p, r)
		if err != nil {
			return nil, render.CSS{}, err
		}
		css.Add(entryCSS)
		data.Entry = b.entryData(b.docOf(p.Entry), r, html)
	}
	for _, d := range p.Entries {
		data.Entries = append(data.Entries, b.summary(b.docOf(d), r))
	}
	if p.Total > 1 {
		data.Pagination = &Pagination{Page: p.Number, Total: p.Total}
		if p.Number > 1 {
			data.Pagination.Previous = r.URL(content.PagedPath(p.First, p.Number-1))
		}
		if p.Number < p.Total {
			data.Pagination.Next = r.URL(content.PagedPath(p.First, p.Number+1))
		}
	}
	switch p.Kind {
	case theme.KindTerm:
		data.Term = b.termData(p.Term.V.ID, r)
	case theme.KindArchive:
		data.Type = &Type{Name: p.Type, Label: b.typeLabel(p.Type)}
	case theme.KindAuthor:
		data.Author = b.authorData(p.Author.V.ID, p.Language, r)
	case theme.KindEntry, theme.KindPosts, theme.KindNotFound:
	}
	data.Head = b.head(p)
	return data, css, nil
}

// siteData returns the site in language, on a page that r renders.
func (b *builder) siteData(language string, r *render.Renderer) *Site {
	s := &Site{
		Name:    b.site.Name[language],
		Tagline: b.site.Tagline[language],
		Home:    r.URL(b.site.LanguagePath(language)),
	}
	if b.site.Logo != "" {
		s.Logo = r.PageImage(b.site.Logo)
	}
	return s
}

// entryHTML returns what renderEntry returns for the entry of p, an entry page or a page of the list of a posts page,
// with r, rendering the posts page once for all the pages of its list.
func (b *builder) entryHTML(p *siteplan.Page, r *render.Renderer) (map[string]template.HTML, render.CSS, error) {
	if p.Kind != theme.KindPosts {
		return b.renderEntry(b.docOf(p.Entry), r)
	}
	x := b.postsBodies.get(renderKey{p.Entry.E.ID, r}, func() renderedEntry {
		html, css, err := b.renderEntry(b.docOf(p.Entry), r)
		return renderedEntry{html, css, err}
	})
	return x.html, x.css, x.err
}

// summary returns the data of d, a published entry, in the lists of the pages that r renders (entryData without its
// HTML). Every page that lists d makes it again, so that the build does not keep one for every entry.
func (b *builder) summary(d *entryDoc, r *render.Renderer) *Entry {
	return b.entryData(d, r, nil)
}
