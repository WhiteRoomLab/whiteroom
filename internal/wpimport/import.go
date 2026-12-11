package wpimport

import (
	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/siteplan"
	"github.com/WhiteRoomLab/whiteroom/internal/wprest"
	"github.com/WhiteRoomLab/whiteroom/internal/wxr"
)

// Import is the import of one WordPress site. A conversion records the documents that it makes with AddRef, and Ref
// gives them back to the validation of the other documents. The methods must not be called at the same time.
type Import struct {
	File string // the name of the WXR, as given to Read
	WXR  *wxr.Export
	// Report is where the conversions record what they did not import or changed.
	Report *Report
	// IDs gives each object of WordPress its ID.
	IDs *Table
	// REST is what the REST API of the site gave, or nil if it is not used.
	REST *wprest.Snapshot
	// RESTFile is the name of the REST API in the report: the name of the file of the snapshot, or Snapshot.API if the
	// snapshot was read from the site.
	RESTFile string

	refs map[string]importRef
	// paths are the slug and the parent of the terms and of the pages that were converted, by ID, for PathRef.
	paths map[string]content.PathRef
	idx   *wxrIndex
	// madeForms are the forms that Forms made, which Entries takes the policy that it does not import out of.
	madeForms []madeForm
	// entrySummaries are the entries that Entries gave to emit, by entry ID, as what siteplan needs of them: the redirects
	// read them after Entries to plan the outputs of the new site. They keep no body, field or SEO.
	entrySummaries map[string]*entrySummary
	// unplanned are the items that PlanEntries did not plan because the language of Polylang that they are in has no usable
	// language code in the settings, by the post ID, with the slug of that language.
	unplanned map[int64]string
	// entryLead gives the post ID of the item whose key makes the translation group of each planned item that has a translation
	// that is planned too (entryGroupKey). langCodes gives the language code of each language of Polylang that Site accepted, by
	// its slug.
	entryLead map[int64]int64
	langCodes map[string]string
	// shared are the terms of the taxonomies that Polylang does not translate, by ID, which Terms made. copies are the copies
	// of them in other languages, which an entry made where it uses a term (term_copies.go).
	shared    map[string]sharedTerm
	copies    []content.Term
	copyIDs   map[termCopyKey]string
	copyLangs map[string]map[string]int
}

// wxrIndex is what is read from the WXR alone, each part when it is first needed.
type wxrIndex struct {
	file string
	e    *wxr.Export
	urls *urlIndex // made when the links of a body, Media or MediaURLs first need it
	// patternBodies are the contents of the synced patterns, read when a body first copies the pattern, by its post ID.
	patternBodies map[int64]*patternBody
	// forms are the forms of Contact Form 7 in the WXR, collected when a body first looks for one; formsRead tells that.
	forms     []*wxr.Item
	formsRead bool
	// attachments are the attachments of the WXR by the post ID of their parent, collected when a gallery first needs them.
	attachments map[int64][]*wxr.Item
	// pll is what the WXR says of Polylang, read when it is first needed (polylang).
	pll *polylangModel
}

// index returns the index of the WXR; an Import made as a literal gets it here.
func (imp *Import) index() *wxrIndex {
	if imp.idx == nil {
		imp.idx = &wxrIndex{file: imp.File, e: imp.WXR}
	}
	return imp.idx
}

// postRef finds what the WordPress post with the ID id became, if it is imported and Ref knows it.
func (imp *Import) postRef(id int64) (kind content.RefKind, to string, ref content.Ref, ok bool) {
	kind, to, found := imp.IDs.Lookup(Object{Kind: ObjectPost, ID: id})
	if !found {
		return "", "", content.Ref{}, false
	}
	ref, ok = imp.Ref(kind, to)
	return kind, to, ref, ok
}

// bodyEnv returns what the body conversion takes from the import.
func (imp *Import) bodyEnv() bodyEnv {
	return bodyEnv{idx: imp.index(), postRef: imp.postRef, lookup: imp.Ref, report: imp.Report}
}

// entrySummary is an entry that Entries emitted, as siteplan sees it, with the post ID of its item.
type entrySummary struct {
	post int64
	e    siteplan.Entry
}

type importRef struct {
	kind content.RefKind
	ref  content.Ref
}

// New returns the import of the site of e, which Read read from the file called file, with the report rep. The caller
// sets REST and RESTFile if the REST API is used.
func New(file string, e *wxr.Export, rep *Report) *Import {
	return &Import{File: file, WXR: e, Report: rep, IDs: NewTable(Seed(e)), refs: make(map[string]importRef), paths: make(map[string]content.PathRef), idx: &wxrIndex{file: file, e: e}}
}

// AddRef records that the entity with the ID id of kind has been made, with r as Lookup tells of it. It replaces an
// earlier record of the same ID.
func (imp *Import) AddRef(kind content.RefKind, id string, r content.Ref) {
	if imp.refs == nil {
		imp.refs = make(map[string]importRef)
	}
	imp.refs[id] = importRef{kind: kind, ref: r}
}

// DropRef forgets the entity with the ID id.
func (imp *Import) DropRef(id string) {
	delete(imp.refs, id)
}

// Ref tells about the entity with the ID id, if it was recorded as one of kind. It is the Lookup of
// content.ValidateOptions.
func (imp *Import) Ref(kind content.RefKind, id string) (content.Ref, bool) {
	r, ok := imp.refs[id]
	if !ok || r.kind != kind {
		return content.Ref{}, false
	}
	return r.ref, true
}

// setPath records the slug and the parent of the term or the page with the ID id, which PathRef gives back.
func (imp *Import) setPath(id string, p content.PathRef) {
	if imp.paths == nil {
		imp.paths = make(map[string]content.PathRef)
	}
	imp.paths[id] = p
}

// PathRef tells the slug and the parent of a term (content.RefTerm) or of a page (content.RefEntry) that was converted,
// if it is one that Ref knows. It is the lookup that content.Site's EntryPath, EntryRulePath and TermPath take, to find the
// ancestors and the categories of a path. The terms can be looked up after Terms, and the pages after Entries.
func (imp *Import) PathRef(kind content.RefKind, id string) (content.PathRef, bool) {
	if kind != content.RefTerm && kind != content.RefEntry {
		return content.PathRef{}, false
	}
	p, ok := imp.paths[id]
	if !ok {
		return content.PathRef{}, false
	}
	if _, ok := imp.Ref(kind, id); !ok {
		return content.PathRef{}, false
	}
	return p, true
}
