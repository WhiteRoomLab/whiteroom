package wpimport

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/imaging"
	"github.com/WhiteRoomLab/whiteroom/internal/wxr"
)

// MediaOptions is what the conversion of the media (6.10.5) needs besides the WXR.
type MediaOptions struct {
	// Files is the directory that the originals are written to: files/ of the site directory.
	Files string
	// Uploads is a copy of wp-content/uploads of the old site, or nil. Pass os.OpenRoot(dir).FS(), not os.DirFS(dir): only
	// that stops a symbolic link in a directory of a path from leading out of the copy.
	Uploads fs.FS
	// Download reads from the old site the files that Uploads does not have, or is nil.
	Download *Downloader
	// By is the ID of the account that the media are uploaded by.
	By string
	// Workers is the number of attachments that are read at once.
	Workers int
}

// DefaultMediaWorkers is the number of attachments that Media reads at once if MediaOptions.Workers is not set.
const DefaultMediaWorkers = 4

// mediaJob is an attachment of the WXR that Media goes through.
type mediaJob struct {
	it         *wxr.Item
	id         string // of the medium; empty if the attachment is not one that is imported
	files      []mediaFile
	editedFrom string
	note       *Entry
	lang       string // the language code of its alt and caption
	langNote   *Entry
	into       *mediaJob // the job whose medium this attachment is merged into (mergeTranslations), or nil
	merged     []Entry   // about the alt and the caption that the medium did not take from this attachment
	res        mediaResult
}

// Media makes the media (6.6.2) of the attachments of the WXR, and returns them in the order of their IDs. The alt and the
// caption of an attachment are in its language of Polylang, or else in the default language of site. The attachments of one
// translation group of Polylang (a site that translates its media) that are the same file are one medium: it is the one of the
// attachment with the lowest wp:post_id that is imported, it has the alt and the caption of each of them, and the others
// are aliases of it in the table (Table.Alias), so what refers to them finds it. The files of the others in the group are
// media of their own. The file of each is read from the copy of the uploads if it has it, and otherwise from the old site;
// the original image of a scaled or rotated image is the one that is read (attachmentFiles), and the original is written
// to opts.Files under the name of its hash. Up to opts.Workers attachments are converted at once, and the table, the
// references and the report are changed in the order of the WXR, so the result does not depend on that number.
//
// An attachment that cannot be imported (its file is not found or not in a format of media, or it is in the trash) is
// taken out of the table and the references, so what refers to it later finds nothing, and is recorded in the report. The
// kind that the reference of an imported one has is the one that its contents tell. site is the one that Site returned,
// and its Logo and Icon are emptied, and recorded, if the medium that they name was not imported or is not an image.
//
// Call it once, after PlanMedia and Site, and before the conversion of the entries, which looks the media up: it adds
// to the report each time. The error is for an argument that is wrong, and for what stops the import:
// ctx is done, opts.Files cannot be written, or the old site does not answer (Downloader). The references and the report
// are not changed then, and the table only has the IDs that PlanMedia gives, but the originals that were written stay, so
// run the import again.
func (imp *Import) Media(ctx context.Context, site *content.Site, opts MediaOptions) ([]content.Media, error) {
	if site == nil {
		return nil, errors.New("the settings of the site are needed to make media")
	}
	if err := content.CheckLanguage(site.DefaultLanguage); err != nil {
		return nil, fmt.Errorf("the default language of the site: %w", err)
	}
	// LoadLocation gives UTC for "".
	if site.TimeZone == "" {
		return nil, errors.New("the time zone of the site: it is empty")
	}
	zone, err := time.LoadLocation(site.TimeZone)
	if err != nil {
		return nil, fmt.Errorf("the time zone of the site: %w", err)
	}
	if err := content.CheckID(content.RefUser, opts.By); err != nil {
		return nil, fmt.Errorf("the account that uploads the media: %w", err)
	}
	switch {
	case opts.Files == "":
		return nil, errors.New("the directory of the originals is needed to make media")
	case opts.Uploads == nil && opts.Download == nil:
		return nil, errors.New("a copy of the uploads or a download is needed to make media")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var attachments, todo []*mediaJob
	langs := make(map[*wxr.Item]string)
	for i := range imp.WXR.Items {
		it := &imp.WXR.Items[i]
		if it.Type != "attachment" {
			continue
		}
		j := &mediaJob{it: it}
		attachments = append(attachments, j)
		if !importsAttachment(it) {
			continue
		}
		id, err := imp.IDs.Assign(PostObject(it), content.RefMedia)
		if err != nil {
			return nil, err
		}
		j.id = id
		j.files, j.editedFrom, j.note = imp.attachmentFiles(it)
		j.lang, j.langNote = imp.attachmentLanguage(site, it)
		langs[it] = j.lang
		todo = append(todo, j)
	}
	if len(todo) > 0 {
		files, err := newOriginals(opts.Files)
		if err != nil {
			return nil, err
		}
		if opts.Download != nil {
			defer opts.Download.close()
		}
		conv := &mediaConv{imp: imp, site: site, opts: opts, files: files, home: imp.urlIndex().home, zone: zone, langs: langs}
		if err := conv.convertAll(ctx, todo); err != nil {
			return nil, err
		}
		imp.mergeTranslations(todo)
	}

	var media []content.Media
	planned := make(map[string]*mediaJob, len(todo))
	titles := 0
	for _, j := range attachments {
		it := j.it
		if j.id == "" {
			imp.dropAttachment(it)
			continue
		}
		planned[j.id] = j
		if j.note != nil {
			imp.Report.Add(*j.note)
		}
		for _, e := range j.res.entries {
			imp.Report.Add(e)
		}
		m := j.res.media
		if m == nil {
			imp.IDs.Drop(PostObject(it))
			imp.DropRef(j.id)
			continue
		}
		if j.langNote != nil {
			imp.Report.Add(*j.langNote)
		}
		if strings.TrimSpace(it.Title) != "" {
			titles++
		}
		if j.into != nil {
			if err := imp.IDs.Alias(PostObject(it), PostObject(j.into.it)); err != nil {
				return nil, err
			}
			imp.DropRef(j.id)
			planned[j.id] = j.into
			imp.Report.Add(Entry{
				Kind:   Changed,
				Source: ItemSource(imp.File, it),
				Message: fmt.Sprintf("the attachment is the same file as attachment %d, its translation in Polylang: they are one medium, which has the alt and the caption of each language",
					j.into.it.ID),
				Target: documentTarget(content.RefMedia, j.into.id, ""),
			})
			for _, e := range j.merged {
				imp.Report.Add(e)
			}
			continue
		}
		imp.AddRef(content.RefMedia, j.id, content.Ref{Type: m.Kind()})
		media = append(media, *m)
	}

	for _, s := range []struct {
		id            *string
		what, pointer string
	}{{&site.Logo, "logo", "/logo"}, {&site.Icon, "icon", "/icon"}} {
		j := planned[*s.id]
		if j == nil {
			continue
		}
		var why string
		switch {
		case j.res.media == nil:
			why = "is not imported"
		case j.res.media.Kind() != content.MediaImage:
			why = "is not an image"
		default:
			*s.id = j.id
			continue
		}
		*s.id = ""
		imp.entryAt(Skipped, ItemSource(imp.File, j.it), settingsTarget(s.pointer), "the %s, attachment %d, %s", s.what, j.it.ID, why)
	}
	switch titles {
	case 0:
	case 1:
		imp.channelEntry(Skipped, Target{}, "the title of 1 attachment is not imported; whiteroom media have no titles")
	default:
		imp.channelEntry(Skipped, Target{}, "the titles of %d attachments are not imported; whiteroom media have no titles", titles)
	}

	slices.SortFunc(media, func(a, b content.Media) int { return strings.Compare(a.ID, b.ID) })
	return media, nil
}

// attachmentLanguage returns the language code that the alt and the caption of the attachment are in: its language of
// Polylang, or the default language of site if it has none or the site has not got it. note is for the report if the
// attachment has one that the site has not got; the caller adds it.
func (imp *Import) attachmentLanguage(site *content.Site, it *wxr.Item) (code string, note *Entry) {
	slug := imp.polylang().ItemLanguage(it)
	if slug == "" {
		return site.DefaultLanguage, nil
	}
	if code, ok := imp.langCodes[slug]; ok && slices.Contains(site.Languages, code) {
		return code, nil
	}
	return site.DefaultLanguage, &Entry{
		Kind:   Review,
		Source: ItemSource(imp.File, it),
		Message: fmt.Sprintf("the language %s of Polylang of the attachment is not imported; its alt and caption are in the default language %q",
			quotedText(slug), site.DefaultLanguage),
	}
}

// mergeTranslations merges the media that were made of the attachments of a translation group of Polylang that are the same
// file (the hash of the original), in the order of the post IDs: the first of them is the medium, and the others get its job in
// into, after the alt and the caption of each of their languages are added to it. A language that the medium has an alt or a
// caption in already keeps it. Only the jobs that made a medium count, so an attachment that is not imported is not the one
// that the others are merged into. The result does not depend on the order in which the jobs were converted.
func (imp *Import) mergeTranslations(jobs []*mediaJob) {
	pll := imp.polylang()
	byGroup := make(map[*plGroup][]*mediaJob)
	var groups []*plGroup
	for _, j := range jobs {
		g := pll.PostGroup(j.it.ID)
		if g == nil || j.res.media == nil {
			continue
		}
		if _, ok := byGroup[g]; !ok {
			groups = append(groups, g)
		}
		byGroup[g] = append(byGroup[g], j)
	}
	for _, g := range groups {
		members := byGroup[g]
		slices.SortFunc(members, func(a, b *mediaJob) int { return cmp.Compare(a.it.ID, b.it.ID) })
		leads := make(map[string]*mediaJob)
		for _, j := range members {
			lead, ok := leads[j.res.media.Hash]
			if !ok {
				leads[j.res.media.Hash] = j
				continue
			}
			j.into = lead
			j.merged = imp.mergeTexts(lead, j)
			// What the entries say of the file of the attachment is about a medium that is not made.
			var kept []Entry
			for _, e := range j.res.entries {
				if e.Target.File != "" {
					if e.Target.Pointer == "/fileName" {
						continue
					}
					e.Target = documentTarget(content.RefMedia, lead.id, e.Target.Pointer)
				}
				kept = append(kept, e)
			}
			j.res.entries = kept
		}
	}
}

// mergeTexts adds the alt and the caption of the medium of j to that of lead, and returns what is left out.
func (imp *Import) mergeTexts(lead, j *mediaJob) []Entry {
	var out []Entry
	for _, t := range []struct {
		what    string
		to, add *content.Localized
	}{{"alt", &lead.res.media.Alt, &j.res.media.Alt}, {"caption", &lead.res.media.Caption, &j.res.media.Caption}} {
		for _, lang := range slices.Sorted(maps.Keys(*t.add)) {
			text := (*t.add)[lang]
			have, ok := (*t.to)[lang]
			switch {
			case !ok:
				if *t.to == nil {
					*t.to = make(content.Localized)
				}
				(*t.to)[lang] = text
			case have != text:
				out = append(out, Entry{
					Kind:   Skipped,
					Source: ItemSource(imp.File, j.it),
					Message: fmt.Sprintf("the %s in the language %q is not imported: the medium has the one of attachment %d in that language",
						t.what, lang, lead.it.ID),
					Target: documentTarget(content.RefMedia, lead.id, "/"+t.what),
				})
			}
		}
	}
	return out
}

// dropAttachment takes an attachment that is not imported, because it is in the trash or an automatic draft, out of the
// table and the references, and records it.
func (imp *Import) dropAttachment(it *wxr.Item) {
	if kind, id, ok := imp.IDs.Lookup(PostObject(it)); ok && kind == content.RefMedia {
		imp.IDs.Drop(PostObject(it))
		imp.DropRef(id)
	}
	why := "it is in the trash"
	if it.Status == "auto-draft" {
		why = "it is an auto-draft"
	}
	imp.Report.Add(Entry{Kind: Skipped, Source: ItemSource(imp.File, it), Message: "the attachment is not imported: " + why})
}

// convertAll converts the jobs, up to opts.Workers at once, and leaves the results in them. If one of them has an error
// that stops the import, the others are not started, and the error is the first that was found.
func (c *mediaConv) convertAll(ctx context.Context, jobs []*mediaJob) error {
	workers := c.opts.Workers
	if workers <= 0 {
		workers = DefaultMediaWorkers
	}
	workers = min(workers, len(jobs))

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var mu sync.Mutex
	var stop error
	queue := make(chan *mediaJob)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range queue {
				res, err := c.convert(ctx, j.it, j.id, j.files, j.editedFrom)
				if err != nil {
					// The others fail with the error of ctx once this has canceled it, which is not the cause.
					mu.Lock()
					if stop == nil {
						stop = err
						cancel()
					}
					mu.Unlock()
					return
				}
				j.res = res
			}
		}()
	}
feed:
	for _, j := range jobs {
		select {
		case queue <- j:
		case <-ctx.Done():
			break feed
		}
	}
	close(queue)
	wg.Wait()
	if stop != nil {
		return stop
	}
	return ctx.Err()
}

// mediaConv makes the media of the attachments of the WXR. Its methods may be called concurrently: it changes nothing of
// imp, which it only reads.
type mediaConv struct {
	imp   *Import
	site  *content.Site
	opts  MediaOptions
	files *originals
	home  *url.URL             // the home page of the old site, or nil
	zone  *time.Location       // the time zone of the site
	langs map[*wxr.Item]string // the language code of the alt and the caption of an attachment; the default language if it is not here
}

func (c *mediaConv) language(it *wxr.Item) string {
	if l, ok := c.langs[it]; ok {
		return l
	}
	return c.site.DefaultLanguage
}

// mediaResult is what convert makes of an attachment: the medium, which is nil if the attachment is not imported, and what
// the report says about it.
type mediaResult struct {
	media   *content.Media
	entries []Entry
}

// candidate is a file that a medium is made from, or the reason why the file is not used.
type candidate struct {
	media   *content.Media
	orig    *original // the temporary file, until convert keeps it
	file    mediaFile
	entries []Entry // about the medium, which are the report's only if the candidate is the one that is imported
	why     string  // if the file is not used, and then nothing else is set
}

// notUsed is a file of an attachment that was not used, with the reason.
type notUsed struct{ name, why string }

// convert makes the medium of the attachment it, which has the ID id, from the first of files that can be read and that
// makes a valid medium, and writes the original to the directory of the originals. editedFrom is what attachmentFiles
// returns. The error is only for what stops the import: ctx is done, a file cannot be written, the old site does not
// answer. Anything wrong with an attachment is in the entries, which have the kind skipped if it is not imported.
func (c *mediaConv) convert(ctx context.Context, it *wxr.Item, id string, files []mediaFile, editedFrom string) (mediaResult, error) {
	if err := ctx.Err(); err != nil {
		return mediaResult{}, err
	}
	uploadedAt, ok := postTime(it.Date, it.DateGMT, c.zone)
	if !ok {
		return c.notImported(it, fmt.Sprintf("its post_date %q cannot be read", it.Date)), nil
	}
	if len(files) == 0 {
		return c.notImported(it, "the WXR tells no file of it"), nil
	}
	var failed []notUsed
	var won *candidate
	for _, f := range files {
		cand, err := c.try(ctx, it, id, uploadedAt, f)
		if err != nil {
			return mediaResult{}, err
		}
		if cand.why != "" {
			failed = append(failed, notUsed{name: f.name, why: cand.why})
			continue
		}
		won = &cand
		break
	}
	if won == nil {
		reasons := make([]string, len(failed))
		for i, f := range failed {
			reasons[i] = fmt.Sprintf("%q: %s", f.name, f.why)
		}
		return c.notImported(it, strings.Join(reasons, "; ")), nil
	}
	defer won.orig.discard()

	entries := won.entries
	// Only the original image can be tried before another file, so it is the one that was not used.
	if len(failed) > 0 {
		entries = append(entries, c.entry(it, id, Review, "",
			"the original image %q is not imported (%s); the file %q that WordPress made of it is imported",
			failed[0].name, failed[0].why, won.file.name))
	}
	if editedFrom != "" {
		entries = append(entries, c.entry(it, id, Review, "",
			"the image was edited in WordPress: the edited file %q is imported, not the original image %q",
			won.file.name, editedFrom))
	}
	if won.media.Kind() == content.MediaImage {
		data, err := won.orig.read()
		if err != nil {
			return mediaResult{}, fmt.Errorf("saving an original in %s: %w", won.orig.dir, err)
		}
		if _, err := imaging.Inspect(data); err != nil {
			entries = append(entries, c.entry(it, id, Review, "",
				"the build cannot make the published files of the image: %v; it fails if something published uses the image", err))
		}
	}
	if err := won.orig.keep(); err != nil {
		return mediaResult{}, err
	}
	return mediaResult{media: won.media, entries: entries}, nil
}

// notImported is the result for an attachment that is not imported, for the reason why.
func (c *mediaConv) notImported(it *wxr.Item, why string) mediaResult {
	e := Entry{Kind: Skipped, Source: ItemSource(c.imp.File, it), Message: "the attachment is not imported: " + why}
	return mediaResult{entries: []Entry{e}}
}

// entry makes an entry about the attachment it at pointer in its medium, which has the ID id.
func (c *mediaConv) entry(it *wxr.Item, id string, kind Kind, pointer, format string, args ...any) Entry {
	return Entry{
		Kind:    kind,
		Source:  ItemSource(c.imp.File, it),
		Message: fmt.Sprintf(format, args...),
		Target:  documentTarget(content.RefMedia, id, pointer),
	}
}

// try reads f and makes a medium of it. If it cannot, the candidate has the reason, and no file is left.
func (c *mediaConv) try(ctx context.Context, it *wxr.Item, id, uploadedAt string, f mediaFile) (candidate, error) {
	orig, err := c.readFile(ctx, f)
	if err != nil {
		var skip *skipError
		if errors.As(err, &skip) {
			return candidate{why: skip.reason}, nil
		}
		return candidate{}, err
	}
	m, entries := c.document(it, id, uploadedAt, f, orig)
	if err := m.Validate(c.site); err != nil {
		orig.discard()
		return candidate{why: errorText(err)}, nil
	}
	return candidate{media: &m, orig: orig, file: f, entries: entries}, nil
}

// readFile saves f from the copy of the uploads, or if it is not there, from the old site. The error is a *skipError if f
// cannot be read from either, and otherwise one that stops the import.
func (c *mediaConv) readFile(ctx context.Context, f mediaFile) (*original, error) {
	var reasons []string
	if c.opts.Uploads != nil {
		if f.rel == "" {
			reasons = append(reasons, "the WXR does not tell where it is in the uploads directory")
		} else {
			orig, err := c.readCopy(ctx, f.rel)
			if !errors.Is(err, errNotInCopy) {
				return orig, err
			}
			reasons = append(reasons, errNotInCopy.reason)
		}
	}
	if c.opts.Download != nil {
		if f.url == nil {
			reasons = append(reasons, "the WXR gives no address to download it from")
		} else {
			return c.opts.Download.fetch(ctx, c.home, f.url, func(r io.Reader) (*original, error) { return c.files.save(ctx, r) })
		}
	}
	if len(reasons) == 0 {
		reasons = append(reasons, "there is neither a copy of the uploads nor a download to read it from")
	}
	return nil, &skipError{reason: strings.Join(reasons, "; ")}
}

// readCopy saves the file rel of the copy of the uploads.
func (c *mediaConv) readCopy(ctx context.Context, rel string) (*original, error) {
	f, err := openUpload(c.opts.Uploads, rel)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	orig, err := c.files.save(ctx, f)
	var re *readError
	if errors.As(err, &re) {
		return nil, fmt.Errorf("reading the copy of the uploads: %w", re.err)
	}
	return orig, err
}

// document makes the medium of the attachment it from orig, the file f of it, and the entries about what it left out or
// changed. The medium may not be valid.
func (c *mediaConv) document(it *wxr.Item, id, uploadedAt string, f mediaFile, orig *original) (content.Media, []Entry) {
	var entries []Entry
	note := func(kind Kind, pointer, format string, args ...any) {
		entries = append(entries, c.entry(it, id, kind, pointer, format, args...))
	}
	language := c.language(it)
	m := content.Media{
		ID:         id,
		Hash:       orig.hash,
		MIMEType:   orig.info.MIMEType,
		Size:       int(orig.size),
		UploadedAt: uploadedAt,
		UploadedBy: c.opts.By,
	}
	image := content.MediaKind(m.MIMEType) == content.MediaImage

	var altReplaced bool
	var captionLost []string
	var captionErr error
	if image {
		m.Width, m.Height = orig.info.Width, orig.info.Height
		alt, _ := it.Meta.Get("_wp_attachment_image_alt")
		alt, altReplaced = oneLine(alt)
		if alt != "" {
			m.Alt = content.Localized{language: alt}
		}
		if strings.TrimSpace(it.Excerpt) != "" {
			var caption string
			caption, captionLost, captionErr = htmlText(it.Excerpt)
			if captionErr == nil && caption != "" {
				m.Caption = content.Localized{language: caption}
			}
		}
	}
	name, why := fixFileName(f.name)
	m.FileName = name
	// After the others, which may be longer when they are in NFC.
	m.Normalize()

	if image {
		if text := m.Alt[language]; len(text) > content.MaxTextBytes {
			delete(m.Alt, language)
			note(Skipped, "/alt", "the alt is not imported: it is too long: %d bytes (max %d)", len(text), content.MaxTextBytes)
		} else if altReplaced && text != "" {
			note(Changed, "/alt", "line breaks and tabs in the alt are spaces here")
		}
		switch text := m.Caption[language]; {
		case captionErr != nil:
			note(Skipped, "/caption", "the caption is not imported: it is too complex to read as HTML")
		case len(text) > content.MaxTextBytes:
			delete(m.Caption, language)
			note(Skipped, "/caption", "the caption is not imported: it is too long: %d bytes (max %d)", len(text), content.MaxTextBytes)
		case len(captionLost) > 0:
			note(Changed, "/caption", "%s", lostMessage(captionLost))
		}
		if len(m.Alt) == 0 {
			m.Alt = nil
		}
		if len(m.Caption) == 0 {
			m.Caption = nil
		}
	} else if strings.TrimSpace(it.Excerpt) != "" {
		note(Skipped, "", "the caption is not imported; a PDF has no caption in whiteroom")
	}
	if strings.TrimSpace(it.Content) != "" {
		note(Skipped, "", "the description is not imported; whiteroom media have no descriptions")
	}
	if len(why) > 0 {
		note(Changed, "/fileName", "the file name %q is %q here: %s", f.name, name, strings.Join(why, "; "))
	}
	return m, entries
}
