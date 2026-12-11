package wpimport

import (
	"context"
	"errors"
	"fmt"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
)

// RunOptions is what Run takes besides the emit function.
type RunOptions struct {
	// Settings is the settings that the person who imports corrected, as ReadSettings reads them. It is needed.
	Settings *Settings
	// Defs is the schema file as UnmarshalSchema reads it, or nil: then no type or taxonomy is defined.
	Defs *content.Site
	// Media is what Media takes. Run sets its By to RunOptions.By.
	Media MediaOptions
	// By is the ID of the account that creates the entries and the media.
	By string
}

// Documents is what Run returns: the documents of the import other than the entries, which Run gives to emit.
type Documents struct {
	Site      *content.Site
	Terms     []content.Term // those of Terms, then the copies of TermCopies
	Authors   []content.AuthorProfile
	Forms     []content.Form
	Media     []content.Media
	Menus     []content.Menu
	Redirects []content.Redirect
}

// Run calls the steps of an import in the order that they need: PlanEntries, PlanMedia, Site, Terms, Authors, Forms,
// Media, Entries, TermCopies, Menus and Redirects, each once. It gives the entries to emit one at a time, in the order of
// the WXR, as Entries does, without holding them (what it gives is the caller's), and returns the other documents.
//
// What it returns is not changed again by this import, so the forms and the site settings can be written after the
// entries as they are. Call it once, on an Import that New has just made (not the one that ProposeSettings was called on),
// and do not call the steps with it. An error of a step, and of emit, is returned as it is, with no Documents. No
// settings, no emit, a wrong By, no Files, neither Uploads nor Download, and a ctx that is done are errors before any step
// is called: the report, the table and the references are not changed, and nothing is written to opts.Media.Files. What
// else is wrong, such as a value of the settings, is an error of the step that reads it, after the steps before it.
func (imp *Import) Run(ctx context.Context, opts RunOptions, emit func(*EntryDoc) error) (*Documents, error) {
	switch {
	case opts.Settings == nil:
		return nil, errors.New("the settings are needed to import")
	case emit == nil:
		return nil, errors.New("a function to take the entries is needed to make entries")
	}
	if err := content.CheckID(content.RefUser, opts.By); err != nil {
		return nil, fmt.Errorf("the account that creates the entries and the media: %w", err)
	}
	switch {
	case opts.Media.Files == "":
		return nil, errors.New("the directory of the originals is needed to make media")
	case opts.Media.Uploads == nil && opts.Media.Download == nil:
		return nil, errors.New("a copy of the uploads or a download is needed to make media")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := imp.PlanEntries(opts.Settings, opts.Defs); err != nil {
		return nil, err
	}
	if err := imp.PlanMedia(); err != nil {
		return nil, err
	}
	site, err := imp.Site(opts.Settings, opts.Defs)
	if err != nil {
		return nil, err
	}
	terms, err := imp.Terms(site)
	if err != nil {
		return nil, err
	}
	authors, err := imp.Authors(site)
	if err != nil {
		return nil, err
	}
	forms, err := imp.Forms(site, opts.Settings)
	if err != nil {
		return nil, err
	}
	mediaOpts := opts.Media
	mediaOpts.By = opts.By
	media, err := imp.Media(ctx, site, mediaOpts)
	if err != nil {
		return nil, err
	}
	if err := imp.Entries(ctx, EntryOptions{Site: site, Settings: opts.Settings, By: opts.By}, emit); err != nil {
		return nil, err
	}
	terms = append(terms, imp.TermCopies()...)
	menus, err := imp.Menus(site, opts.Settings)
	if err != nil {
		return nil, err
	}
	redirects, err := imp.Redirects(site, RedirectOptions{Defs: opts.Defs, Terms: terms, Authors: authors, Media: media, Forms: forms})
	if err != nil {
		return nil, err
	}
	return &Documents{Site: site, Terms: terms, Authors: authors, Forms: forms, Media: media, Menus: menus, Redirects: redirects}, nil
}
