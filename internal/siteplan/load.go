package siteplan

import (
	"bytes"
	"errors"
	"io/fs"
	"maps"
	"slices"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/theme"
)

// Reader is what the build and the import of a site directory (edit.Import) read a site from, so that they read it in
// the same way. It returns the documents as files, which they decode, so that the problems in them have their lines and
// columns. Its methods may be called concurrently.
type Reader interface {
	// Settings returns the settings document and the schema file.
	Settings() (settings, schema content.SiteFile, err error)
	// Documents returns the documents of kind (entries, terms, media, authors, menus, forms or redirects) by ID.
	Documents(kind content.RefKind) (map[string]content.SiteFile, error)
	// Revision returns the revision whose ID is id; if there is none, the error wraps fs.ErrNotExist. The build reads a
	// revision that it publishes more than once, also at the same time: to validate it, to render its pages and to
	// locate its problems. A revision does not change, so Revision returns the same file for an id; the build fails if
	// a revision has changed since it validated it, unless it reads it only to locate its problems, which are then shown
	// without a position.
	Revision(id string) (content.SiteFile, error)
	// OpenMedia opens the original of the medium whose Hash is hash; if there is none, the error wraps fs.ErrNotExist.
	OpenMedia(hash string) (fs.File, error)
	// Theme returns the files of the theme.
	Theme() (fs.FS, error)
}

// Files are what Read reads of a site.
type Files struct {
	Settings, Schema content.SiteFile
	Docs             map[content.RefKind]map[string]content.SiteFile // by kind (content.DocumentKinds) and ID
	Theme            fs.FS
}

// Read is stage 2: it reads the settings, the documents of every kind in the order of content.DocumentKinds, and the
// theme. The error is the first of r, as it is.
func Read(r Reader) (*Files, error) {
	var f Files
	var err error
	if f.Settings, f.Schema, err = r.Settings(); err != nil {
		return nil, err
	}
	kinds := content.DocumentKinds()
	f.Docs = make(map[content.RefKind]map[string]content.SiteFile, len(kinds))
	for _, kind := range kinds {
		if f.Docs[kind], err = r.Documents(kind); err != nil {
			return nil, err
		}
	}
	if f.Theme, err = r.Theme(); err != nil {
		return nil, err
	}
	return &f, nil
}

// Decode is stage 3: it decodes the documents in f, by kind and ID, in that order, with decode, which is
// content.DecodeFile or content.DecodeDocument, and puts into the Site that it returns those that decode. The id in a
// document, if any, must be its ID. The problems are sorted; those that decode has located are not located again.
// Site and Theme of the Site are nil until Load.
func Decode(f *Files, decode func(f content.SiteFile, into func([]byte) error) error) (*Site, content.Errors) {
	var errs content.Errors
	entries := decodeDocs(&errs, decode, f.Docs[content.RefEntry], func(e *content.Entry) string { return e.ID })
	s := &Site{Settings: f.Settings, Schema: f.Schema, Entries: make(map[string]*Entry, len(entries))}
	for id, d := range entries {
		s.Entries[id] = &Entry{File: d.File, E: d.V}
	}
	s.Terms = decodeDocs(&errs, decode, f.Docs[content.RefTerm], func(t *content.Term) string { return t.ID })
	s.Media = decodeDocs(&errs, decode, f.Docs[content.RefMedia], func(m *content.Media) string { return m.ID })
	s.Authors = decodeDocs(&errs, decode, f.Docs[content.RefAuthor], func(a *content.AuthorProfile) string { return a.ID })
	s.Menus = decodeDocs(&errs, decode, f.Docs[content.RefMenu], func(m *content.Menu) string { return m.ID })
	s.Forms = decodeDocs(&errs, decode, f.Docs[content.RefForm], func(f *content.Form) string { return f.ID })
	s.Redirects = decodeDocs(&errs, decode, f.Docs[content.RefRedirect], func(r *content.Redirect) string { return r.ID })
	if len(errs) == 0 {
		return s, nil
	}
	return s, errs.Sorted()
}

// decodeDocs decodes files, the documents of one kind by ID, in ID order; id returns the id in a document.
func decodeDocs[T any, P interface {
	*T
	UnmarshalJSON(data []byte) error
}](errs *content.Errors, decode func(content.SiteFile, func([]byte) error) error,
	files map[string]content.SiteFile, id func(*T) string) map[string]*Doc[T] {
	docs := make(map[string]*Doc[T], len(files))
	for _, key := range slices.Sorted(maps.Keys(files)) {
		d := &Doc[T]{File: files[key]}
		// A Reader may return an array larger than the file (sitedir reads with bytes.MinRead more); keep a copy.
		d.File.Data = bytes.Clone(d.File.Data)
		if err := decode(d.File, P(&d.V).UnmarshalJSON); err != nil {
			var es content.Errors
			if errors.As(err, &es) {
				*errs = append(*errs, es...)
			} else {
				*errs = append(*errs, content.LocateErrors(err, d.File)...)
			}
			continue
		}
		if err := content.CheckDocumentID(id(&d.V), key); err != nil {
			*errs = append(*errs, content.LocateErrors(err, d.File)...)
			continue
		}
		docs[key] = d
	}
	return docs
}

// Load is stage 4: it reads the site settings with s.Ref, which finds drafts too, and the theme in fsys. The problems
// are those of content.LoadSite and then those of theme.Load, each in its own order, with the files of the theme in
// theme/, not sorted. It replaces the URL of the site with url, if it is not "", after the settings have been validated
// as they are written.
func (s *Site) Load(fsys fs.FS, url string) content.Errors {
	site, siteErr := content.LoadSite(s.Settings, s.Schema, s.Ref)
	th, themeErr := theme.Load(fsys)
	if siteErr == nil && themeErr == nil {
		if url != "" {
			site.URL = url
		}
		s.Site, s.Theme = site, th
		return nil
	}
	var errs content.Errors
	errs = append(errs, content.ErrorsOf(siteErr)...)
	errs = append(errs, content.ErrorsOf(themeErr).InDir(content.ThemeDir)...)
	return errs
}

// PublishOptions returns the options with which the build validates the published revision of ent, and the import
// those that it publishes or schedules: for publishing, as an import, which accepts what saving accepted (legacy blocks
// and missing alts), and without the theme, whose mismatches only warn when rendering.
func PublishOptions(site *content.Site, ent *content.Entry,
	lookup func(kind content.RefKind, id string) (content.Ref, bool)) content.RevisionOptions {
	return content.RevisionOptions{Site: site, Entry: ent, Publish: true, Import: true, Lookup: lookup}
}
