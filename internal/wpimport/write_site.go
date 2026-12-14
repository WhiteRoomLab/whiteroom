package wpimport

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/fspath"
)

type jsonDoc interface{ MarshalJSON() ([]byte, error) }

// WriteSite runs the import (Run, once, on an Import that New has just made) and writes the documents it makes into
// dir as a site directory (4.3): the entries and their revisions, drafts included, the terms, authors, forms, media,
// menus and redirects, site/settings.json and site/schema.yaml. dir must be an existing empty directory; nothing in it
// is ever overwritten. It sets opts.Media.Files to the files directory of dir. On an error after it began to write, it
// removes what it created in dir (the files, the directories of the documents, files/ and the originals in it), and
// nothing else: a name that something else created in dir or in those directories meanwhile stays, and so does dir. An
// error before that, such as a dir that is not empty, removes nothing.
//
// The content of a draft is only in its revision, which no entry points to, so whiteroom init imports the draft without
// it: WriteSite adds a Review note for each draft that names its revision file.
func (imp *Import) WriteSite(ctx context.Context, dir string, opts RunOptions) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	names, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	if len(names) > 0 {
		return fmt.Errorf("%s is not empty", dir)
	}
	opts.Media.Files = fspath.Join(dir, "files")

	w := &siteWriter{dir: dir}
	switch err := os.Mkdir(opts.Media.Files, 0o755); {
	case err == nil:
		w.created = append(w.created, "files")
		w.files = true
	case !errors.Is(err, fs.ErrExist):
		return err
	}
	if err := imp.writeSite(ctx, w, opts); err != nil {
		w.remove()
		return err
	}
	return nil
}

func (imp *Import) writeSite(ctx context.Context, w *siteWriter, opts RunOptions) error {
	type draft struct {
		post     int64
		revision string
	}
	var drafts []draft
	docs, err := imp.Run(ctx, opts, func(d *EntryDoc) error {
		if err := w.writeDoc(content.DocumentName(content.RefEntry, d.Entry.ID), d.Entry); err != nil {
			return err
		}
		if err := w.writeDoc(content.RevisionName(d.RevisionID), d.Revision); err != nil {
			return err
		}
		if d.Entry.Status == content.StatusDraft {
			drafts = append(drafts, draft{d.Post, d.RevisionID})
		}
		return nil
	})
	if err != nil {
		return err
	}

	for _, d := range docs.Terms {
		if err := w.writeDoc(content.DocumentName(content.RefTerm, d.ID), d); err != nil {
			return err
		}
	}
	for _, d := range docs.Authors {
		if err := w.writeDoc(content.DocumentName(content.RefAuthor, d.ID), d); err != nil {
			return err
		}
	}
	for _, d := range docs.Forms {
		if err := w.writeDoc(content.DocumentName(content.RefForm, d.ID), d); err != nil {
			return err
		}
	}
	for _, d := range docs.Media {
		if err := w.writeDoc(content.DocumentName(content.RefMedia, d.ID), d); err != nil {
			return err
		}
	}
	for _, d := range docs.Menus {
		if err := w.writeDoc(content.DocumentName(content.RefMenu, d.ID), d); err != nil {
			return err
		}
	}
	for _, d := range docs.Redirects {
		if err := w.writeDoc(content.DocumentName(content.RefRedirect, d.ID), d); err != nil {
			return err
		}
	}
	settings, err := docs.Site.MarshalSettings()
	if err != nil {
		return err
	}
	if err := w.writeNew(content.SettingsName, append(settings, '\n')); err != nil {
		return err
	}
	schema, err := docs.Site.MarshalSchema()
	if err != nil {
		return err
	}
	if err := w.writeNew(content.SchemaName, schema); err != nil {
		return err
	}

	for _, d := range drafts {
		it := imp.WXR.Post(d.post)
		if it == nil {
			return fmt.Errorf("the draft of the item %d is not in the WXR", d.post)
		}
		imp.Report.Add(Note{Kind: Review, Source: ItemSource(imp.File, it),
			Message: "the draft keeps its title, slug, body, terms, fields and SEO only in its revision, which no entry points to; whiteroom init imports the draft without it",
			Target:  Target{File: content.RevisionName(d.revision)}})
	}
	return nil
}

// AccountID is the ID that the command gives as RunOptions.By: it belongs to no account, and is the same for the same
// site, so that the same input makes the same site directory.
func (imp *Import) AccountID() string {
	return imp.IDs.NewID(content.RefUser, "account\x00import")
}

// siteWriter writes the new files of a site directory, and remembers what it created.
type siteWriter struct {
	dir     string
	created []string // slash paths in dir, in the order of their creation: files and the directories of the documents
	files   bool     // whether w made files/
}

// isOriginalName reports whether name is that of an original in files/: the 64 lower case hex digits of its SHA-256.
func isOriginalName(name string) bool {
	return len(name) == 64 && strings.Trim(name, "0123456789abcdef") == ""
}

func (w *siteWriter) writeDoc(name string, doc jsonDoc) error {
	b, err := doc.MarshalJSON()
	if err != nil {
		return err
	}
	return w.writeNew(name, append(b, '\n'))
}

func (w *siteWriter) writeNew(name string, data []byte) error {
	if top, _, nested := strings.Cut(name, "/"); nested {
		switch err := os.Mkdir(fspath.Join(w.dir, top), 0o755); {
		case err == nil:
			w.created = append(w.created, top)
		case !errors.Is(err, fs.ErrExist):
			return err
		}
	}
	path := fspath.Join(w.dir, filepath.FromSlash(name))
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	w.created = append(w.created, name)
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// remove removes what w created, and in files/, if w made it, the originals and the temporary files that Media writes.
func (w *siteWriter) remove() {
	if w.files {
		files := fspath.Join(w.dir, "files")
		names, _ := os.ReadDir(files)
		for _, n := range names {
			if isOriginalName(n.Name()) || strings.HasPrefix(n.Name(), tempPrefix) {
				_ = os.Remove(fspath.Join(files, n.Name()))
			}
		}
	}
	for _, name := range slices.Backward(w.created) {
		_ = os.Remove(fspath.Join(w.dir, filepath.FromSlash(name)))
	}
}
