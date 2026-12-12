package wpimport

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
)

type jsonDoc interface{ MarshalJSON() ([]byte, error) }

// WriteSite runs the import (Run, once, on an Import that New has just made) and writes the documents it makes into
// dir as a site directory (4.3): the entries and their revisions, drafts included, the terms, authors, forms, media,
// menus and redirects, site/settings.json and site/schema.yaml. dir must be an existing empty directory; nothing in it
// is ever overwritten. It sets opts.Media.Files to the files directory of dir. On an error it returns with what it
// wrote left in dir, for the caller to remove.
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
	opts.Media.Files = filepath.Join(dir, "files")

	type draft struct {
		post     int64
		revision string
	}
	var drafts []draft
	docs, err := imp.Run(ctx, opts, func(d *EntryDoc) error {
		if err := writeDoc(dir, content.DocumentName(content.RefEntry, d.Entry.ID), d.Entry); err != nil {
			return err
		}
		if err := writeDoc(dir, content.RevisionName(d.RevisionID), d.Revision); err != nil {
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
		if err := writeDoc(dir, content.DocumentName(content.RefTerm, d.ID), d); err != nil {
			return err
		}
	}
	for _, d := range docs.Authors {
		if err := writeDoc(dir, content.DocumentName(content.RefAuthor, d.ID), d); err != nil {
			return err
		}
	}
	for _, d := range docs.Forms {
		if err := writeDoc(dir, content.DocumentName(content.RefForm, d.ID), d); err != nil {
			return err
		}
	}
	for _, d := range docs.Media {
		if err := writeDoc(dir, content.DocumentName(content.RefMedia, d.ID), d); err != nil {
			return err
		}
	}
	for _, d := range docs.Menus {
		if err := writeDoc(dir, content.DocumentName(content.RefMenu, d.ID), d); err != nil {
			return err
		}
	}
	for _, d := range docs.Redirects {
		if err := writeDoc(dir, content.DocumentName(content.RefRedirect, d.ID), d); err != nil {
			return err
		}
	}
	settings, err := docs.Site.MarshalSettings()
	if err != nil {
		return err
	}
	if err := writeNew(dir, content.SettingsName, append(settings, '\n')); err != nil {
		return err
	}
	schema, err := docs.Site.MarshalSchema()
	if err != nil {
		return err
	}
	if err := writeNew(dir, content.SchemaName, schema); err != nil {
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

func writeDoc(dir, name string, doc jsonDoc) error {
	b, err := doc.MarshalJSON()
	if err != nil {
		return err
	}
	return writeNew(dir, name, append(b, '\n'))
}

func writeNew(dir, name string, data []byte) error {
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
