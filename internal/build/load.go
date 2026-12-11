package build

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/siteplan"
	"github.com/WhiteRoomLab/whiteroom/internal/theme"
)

// doc is a document of a site and its file.
type doc[T any] = siteplan.Doc[T]

// entryDoc is an entry and, if it is published, its published revision. Once the revision is valid, RevFile has its
// Name alone (revisionFile reads the file again) and Rev has no Body (revisionBody).
type entryDoc struct {
	*siteplan.Entry
	revSum  [sha256.Size]byte // the SHA-256 of the file that was valid
	excerpt string            // the excerpt of Rev (excerpt)
}

// builder holds what the build has read of a site and found out about it. The documents are by ID.
type builder struct {
	src              Source
	settings, schema content.SiteFile
	site             *content.Site
	theme            *theme.Theme

	entries   map[string]*entryDoc
	revisions map[string]*entryDoc // the published entries with a valid revision, by the names of their revision files
	terms     map[string]*doc[content.Term]
	media     map[string]*doc[content.Media]
	authors   map[string]*doc[content.AuthorProfile]
	menus     map[string]*doc[content.Menu]
	forms     map[string]*doc[content.Form]
	redirects map[string]*doc[content.Redirect]
	// The documents as siteplan checks and plans them: the maps above, and the entries of entries (Entries).
	sp *siteplan.Site

	base  string         // the path of the site URL as written, such as "/blog"; "" at the root of its host
	loc   *time.Location // the time zone of the site
	pages []*siteplan.Page
	// The paths of the published entries, the front pages at their language paths and the posts pages at those of
	// their lists; of the lists of the terms; and of the author pages by language. All by ID.
	entryPaths  map[string]string
	termPaths   map[string]string
	authorPaths map[string]map[string]string
	outputs     []siteplan.Output
	// The IDs of the published entries and of the terms by their translation groups and languages (groupTranslations).
	entryGroups, termGroups map[groupKey]string
	// The redirects that the servers serve, sorted by from (runStages).
	serverRedirects []siteplan.Redirect
	// The resolver of the media and the other entities that content refers to, which records the media to publish.
	res *resolver
	// The HTML of the posts pages, which pageData makes once for all the pages of their lists.
	postsBodies onceMap[renderKey, renderedEntry]

	warnings problems
}

// load reads the site in src and checks what is published and the plan of the outputs, in stages that each stop at
// their errors: reading, decoding the documents of every kind, reading the site settings and the theme, validating what
// is published, checking across the documents, planning the pages and the other outputs, and resolving the redirects
// and checking the paths of the outputs for duplicates, with the directories of the media as their paths (runStages).
// The error is content.Errors, or an error of src as it is.
// url, which the caller has checked (checkURL), replaces the URL of the site once the settings have loaded; "" keeps it.
func load(src Source, url string) (*builder, error) {
	b, err := readSite(src, url)
	if err != nil {
		return nil, err
	}
	if err := b.runStages(nil); err != nil {
		return nil, err
	}
	return b, nil
}

// readSite does the stages of load up to the validation of what is published (stages 2 to 5).
func readSite(src Source, url string) (*builder, error) {
	b := &builder{src: src}
	b.warnings.read = b.revisionData
	files, err := siteplan.Read(src)
	if err != nil {
		return nil, err
	}
	b.settings, b.schema = files.Settings, files.Schema
	sp, errs := siteplan.Decode(files, content.DecodeFile)
	if len(errs) > 0 {
		return nil, errs
	}
	b.sp = sp
	b.entries = make(map[string]*entryDoc, len(sp.Entries))
	b.revisions = make(map[string]*entryDoc, len(sp.Entries))
	for id, e := range sp.Entries {
		b.entries[id] = &entryDoc{Entry: e}
	}
	b.terms, b.media, b.authors, b.menus = sp.Terms, sp.Media, sp.Authors, sp.Menus
	b.forms, b.redirects = sp.Forms, sp.Redirects
	if errs := sp.Load(files.Theme, url); len(errs) > 0 {
		return nil, errs
	}
	b.site, b.theme = sp.Site, sp.Theme

	p := problems{read: b.revisionData}
	if err := b.validate(&p); err != nil {
		return nil, err
	}
	if p.len() > 0 {
		return nil, p.sorted()
	}
	stageEnded("validated")
	return b, nil
}

// mediaPaths gives the redirects of stage 8 the paths of the files of the media; *resolver is one.
type mediaPaths interface {
	mediaPath(id string) (string, error)
	failure() error
}

// runStages does stages 6 to 8: checking across the documents, planning the pages and the other outputs, and resolving
// the redirects and checking the outputs and the redirects for duplicates (siteplan.Site.RunStages). A nil paths gives
// the directory of a medium as its path, as Check, which does not read the originals, has it. If paths cannot inspect
// an original, the error is that, before the problems of stage 8.
func (b *builder) runStages(paths mediaPaths) error {
	p := problems{read: b.revisionData}
	st := siteplan.Stages{
		Problems: func(siteplan.Stage) siteplan.Report { return p.report() },
		Warnings: b.warnings.report(),
		Done: func(stage siteplan.Stage, pl *siteplan.Plan) bool {
			if stage == siteplan.StagePlan {
				b.setPlan(pl)
			}
			if p.len() > 0 {
				return false
			}
			if stage == siteplan.StagePlan {
				stageEnded("planned")
			}
			return true
		},
	}
	if paths != nil {
		st.MediaPath = paths.mediaPath
	}
	b.serverRedirects = b.sp.RunStages(st)
	if paths != nil {
		if err := paths.failure(); err != nil {
			return fmt.Errorf("inspecting the originals of the redirects: %w", err)
		}
	}
	if p.len() > 0 {
		return p.sorted()
	}
	return nil
}

// decodeFile decodes f with decode as content.DecodeFile does, adding the errors to p, and reports whether it has
// decoded f.
func decodeFile(p *problems, f content.SiteFile, decode func([]byte) error) bool {
	err := content.DecodeFile(f, decode)
	var es content.Errors
	if errors.As(err, &es) {
		p.addLocated(es)
	} else {
		p.addErr(f, err)
	}
	return err == nil
}

// checkURL checks url, which Options.URL and Check give, as the settings check theirs; "" is fine. The error does not
// have url in it.
func checkURL(url string) error {
	if url == "" {
		return nil
	}
	if err := content.CheckSiteURL(url); err != nil {
		return fmt.Errorf("invalid site URL: %w", err)
	}
	return nil
}
