package wpimport

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/wprest"
	"github.com/WhiteRoomLab/whiteroom/internal/wxr"
)

// Kind is what happened to what a Note is about.
type Kind string

const (
	Skipped Kind = "skipped" // not imported
	Changed Kind = "changed" // imported, but changed
	Review  Kind = "review"  // imported, but to be checked
)

// rank puts the kinds in the order of the report: what was lost first.
func (k Kind) rank() int {
	switch k {
	case Skipped:
		return 0
	case Changed:
		return 1
	case Review:
		return 2
	}
	return 3
}

// The records of a WXR, and rest for a value of the REST API.
const (
	recordChannel = "channel"
	recordAuthor  = "author"
	recordTerm    = "term"
	recordItem    = "item"
	recordREST    = "rest"
)

// Source is what in the WXR a Note is about: a record, and the place in the file of the record or of a value of it.
type Source struct {
	File   string `json:"file,omitzero"`
	Line   int    `json:"line,omitzero"`
	Column int    `json:"column,omitzero"`
	Record string `json:"record,omitzero"` // channel, author, term or item, or rest for the REST API
	ID     int64  `json:"id,omitzero"`     // in WordPress, if the record has one
	Type   string `json:"type,omitzero"`   // the post type of an item, or the taxonomy of a term
	// Name is the login of an author, the name of a term, or the title of an item. An author whose login is an email
	// address, or is the email address of the author in the WXR, has no login here: the ID tells the author, or, if there
	// is none, the slug that the login makes. A user of the REST API whose name is an email address has no name either.
	Name string `json:"name,omitzero"`
	Meta string `json:"meta,omitzero"` // the key of the postmeta or termmeta that the Note is about
}

// Target is where in the site directory the Note's thing went.
type Target struct {
	File    string `json:"file,omitzero"`    // the path from the site directory, such as entries/<ID>.json
	Pointer string `json:"pointer,omitzero"` // the JSON Pointer in the document at File
}

// Note is one record of the report.
type Note struct {
	Kind    Kind   `json:"kind"`
	Source  Source `json:"source,omitzero"`
	Message string `json:"message"`
	Target  Target `json:"target,omitzero"`
}

// Info is what the report tells about the WXR as a whole.
type Info struct {
	File      string `json:"file,omitzero"`
	Version   string `json:"version,omitzero"` // of the WXR
	WordPress string `json:"wordpress,omitzero"`
	Site      string `json:"site,omitzero"` // the address of the home page
}

// Report is the import report: what was not imported or changed, and what needs a look. Add may be called by several
// goroutines at once.
type Report struct {
	info Info

	mu    sync.Mutex
	notes []Note
}

func NewReport(info Info) *Report {
	return &Report{info: info}
}

func (r *Report) Add(e Note) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.notes = append(r.notes, e)
}

// Notes returns a copy of the notes in the order of the report: by the place in the WXR, then the record, the kind
// (skipped, changed, review), the message, and the target. The same notes make the same list.
func (r *Report) Notes() []Note {
	r.mu.Lock()
	notes := slices.Clone(r.notes)
	r.mu.Unlock()
	slices.SortStableFunc(notes, func(a, b Note) int {
		return cmp.Or(
			cmp.Compare(a.Source.File, b.Source.File),
			cmp.Compare(a.Source.Line, b.Source.Line),
			cmp.Compare(a.Source.Column, b.Source.Column),
			cmp.Compare(a.Source.Record, b.Source.Record),
			cmp.Compare(a.Source.ID, b.Source.ID),
			cmp.Compare(a.Kind.rank(), b.Kind.rank()),
			cmp.Compare(a.Message, b.Message),
			cmp.Compare(a.Target.File, b.Target.File),
			cmp.Compare(a.Target.Pointer, b.Target.Pointer),
			cmp.Compare(a.Source.Meta, b.Source.Meta),
			cmp.Compare(a.Source.Type, b.Source.Type),
			cmp.Compare(a.Source.Name, b.Source.Name),
			cmp.Compare(a.Kind, b.Kind),
		)
	})
	return notes
}

// WriteJSON writes the report as JSON, with the notes in the order of Notes.
func (r *Report) WriteJSON(w io.Writer) error {
	// The strings of a report come from a file that is UTF-8, but it should not fail for one that is not.
	b, err := json.Marshal(struct {
		WXR Info `json:"wxr"`
		// The key stays "entries", as in the reports written before.
		Notes []Note `json:"entries"`
	}{r.info, r.Notes()}, jsontext.WithIndent("  "), jsontext.AllowInvalidUTF8(true))
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}

// WriteText writes a line for each note, in the order of Notes, with the place first as the errors of the build
// have it, and the target, if there is one, at the end after " -> ":
//
//	wordpress-6.xml:120:3: changed: item 17 (wpcf7_contact_form "Contact") postmeta "_mail": the message
func (r *Report) WriteText(w io.Writer) error {
	var b strings.Builder
	for _, e := range r.Notes() {
		b.WriteString(e.line())
		b.WriteByte('\n')
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func (e Note) line() string {
	var parts []string
	if loc := e.Source.location(); loc != "" {
		parts = append(parts, loc)
	}
	parts = append(parts, string(e.Kind))
	if what := e.Source.what(); what != "" {
		parts = append(parts, what)
	}
	if e.Message != "" {
		parts = append(parts, e.Message)
	}
	s := strings.Join(parts, ": ")
	if e.Target.File != "" || e.Target.Pointer != "" {
		s += " -> " + e.Target.File
		if e.Target.Pointer != "" {
			s += "#" + e.Target.Pointer
		}
	}
	return s
}

// location is the file and the place in it, as in the errors of the build: file:line:column.
func (s Source) location() string {
	var parts []string
	if s.File != "" {
		parts = append(parts, s.File)
	}
	if s.Line > 0 {
		parts = append(parts, strconv.Itoa(s.Line))
		if s.Column > 0 {
			parts = append(parts, strconv.Itoa(s.Column))
		}
	}
	return strings.Join(parts, ":")
}

// typeText is a post type or a taxonomy as it is, if it is made of the characters that WordPress allows in one (lower
// case letters, digits, _ and -), and quoted otherwise, so that the line stays one line.
func typeText(s string) string {
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '_', c == '-':
		default:
			return strconv.Quote(s)
		}
	}
	return s
}

// what is the record, with what tells it apart, and the meta if the Source has one.
func (s Source) what() string {
	var b strings.Builder
	b.WriteString(s.Record)
	// An author is told by the login, or by the ID if the login is not named (see Name), and a route of the REST API, which
	// has no ID or type, by its name alone.
	nameOnly := s.Record == recordAuthor || (s.Record == recordREST && s.ID == 0 && s.Type == "")
	if nameOnly {
		switch {
		case s.Name != "":
			fmt.Fprintf(&b, " %q", s.Name)
		case s.Record == recordAuthor && s.ID != 0:
			fmt.Fprintf(&b, " %d", s.ID)
		}
	} else {
		if s.ID != 0 {
			fmt.Fprintf(&b, " %d", s.ID)
		}
		switch {
		case s.Type != "" && s.Name != "":
			fmt.Fprintf(&b, " (%s %q)", typeText(s.Type), s.Name)
		case s.Type != "":
			fmt.Fprintf(&b, " (%s)", typeText(s.Type))
		case s.Name != "":
			fmt.Fprintf(&b, " (%q)", s.Name)
		}
	}
	if s.Meta != "" {
		meta := "postmeta"
		if s.Record == recordTerm {
			meta = "termmeta"
		}
		fmt.Fprintf(&b, " %s %q", meta, s.Meta)
	}
	return strings.TrimPrefix(b.String(), " ")
}

// RESTSource returns the source of a note about the route of the REST API, such as /wp/v2/users, of the API that is
// called file in the report.
func RESTSource(file, route string) Source {
	return Source{File: file, Record: recordREST, Name: route}
}

// RESTUserSource returns the source of a note about the user u of the REST API. It does not name a user whose name is an
// email address.
func RESTUserSource(file string, u *wprest.User) Source {
	name := u.Name
	if hasEmailAddress(decodeRefs(name)) {
		name = ""
	}
	return Source{File: file, Record: recordREST, ID: u.ID, Type: "user", Name: name}
}

// RESTTermSource returns the source of a note about the term t of the REST API.
func RESTTermSource(file string, t *wprest.Term) Source {
	return Source{File: file, Record: recordREST, ID: t.ID, Type: t.Taxonomy, Name: t.Name}
}

// taxonomySource returns the source of a note about the taxonomy of the term t as a whole, at the place of t.
func taxonomySource(file string, t *wxr.Term) Source {
	return Source{File: file, Line: t.Line, Column: t.Column, Record: recordTerm, Type: t.Taxonomy}
}

// documentTarget returns the place in the document of the entity with the ID id of kind, such as terms/<ID>.json.
func documentTarget(kind content.RefKind, id, pointer string) Target {
	return Target{File: content.DocumentName(kind, id), Pointer: pointer}
}

func settingsTarget(pointer string) Target {
	return Target{File: content.SettingsName, Pointer: pointer}
}

func schemaTarget(pointer string) Target {
	return Target{File: content.SchemaName, Pointer: pointer}
}

// noteSource returns the source of the record that the note is about.
func noteSource(file string, e *wxr.Export, n wxr.Note) Source {
	switch n.Record {
	case wxr.RecordChannel:
		return ChannelSource(file, e)
	case wxr.RecordAuthor:
		return AuthorSource(file, &e.Authors[n.Index])
	case wxr.RecordTerm:
		return TermSource(file, &e.Terms[n.Index])
	case wxr.RecordItem:
		return ItemSource(file, &e.Items[n.Index])
	}
	return Source{File: file}
}

func ChannelSource(file string, e *wxr.Export) Source {
	return Source{File: file, Line: e.Channel.Line, Column: e.Channel.Column, Record: recordChannel}
}

func AuthorSource(file string, a *wxr.Author) Source {
	return authorSource(file, a.Pos, a.ID, a.Login, a.Email)
}

// authorSource returns the source of the author with the login, at pos. A login that is an email address, or is the email
// address of the author, is not named: the ID tells the author, or, if there is none, the slug that the login makes.
func authorSource(file string, pos wxr.Pos, id int64, login, email string) Source {
	s := Source{File: file, Line: pos.Line, Column: pos.Column, Record: recordAuthor}
	switch {
	case !hidesLogin(login, email):
		s.ID, s.Name = id, login
	case id >= 1:
		s.ID = id
	default:
		s.Name = nicename(login)
	}
	return s
}

func TermSource(file string, t *wxr.Term) Source {
	return Source{File: file, Line: t.Line, Column: t.Column, Record: recordTerm, ID: t.ID, Type: t.Taxonomy, Name: t.Name}
}

func ItemSource(file string, it *wxr.Item) Source {
	return Source{File: file, Line: it.Line, Column: it.Column, Record: recordItem, ID: it.ID, Type: it.Type, Name: it.Title}
}

// MetaSource returns the source of the postmeta or termmeta m of the record s, at the place of m.
func MetaSource(s Source, m wxr.Meta) Source {
	s.Meta = m.Key
	s.Line, s.Column = m.Line, m.Column
	return s
}

// addNote adds a note about src that goes to target.
func (imp *Import) addNote(kind Kind, src Source, target Target, format string, args ...any) {
	imp.Report.Add(Note{Kind: kind, Source: src, Message: fmt.Sprintf(format, args...), Target: target})
}

// channelNote adds a note about the whole site, at the channel of the WXR.
func (imp *Import) channelNote(kind Kind, target Target, format string, args ...any) {
	imp.addNote(kind, ChannelSource(imp.File, imp.WXR), target, format, args...)
}

// postSource returns the source of a note about the post with the ID id in WordPress: the item of the WXR, or the
// channel if there is none.
func (imp *Import) postSource(id int64) Source {
	if it := imp.WXR.Post(id); it != nil {
		return ItemSource(imp.File, it)
	}
	return ChannelSource(imp.File, imp.WXR)
}

// idsText lists the first IDs of ids.
func idsText(ids []int64) string {
	const shown = 5
	parts := make([]string, 0, shown)
	for _, id := range ids[:min(len(ids), shown)] {
		parts = append(parts, strconv.FormatInt(id, 10))
	}
	list := strings.Join(parts, ", ")
	if len(ids) > shown {
		list += fmt.Sprintf(", and %d more", len(ids)-shown)
	}
	return list
}

// noAt writes the @ in a text of the WXR that a report quotes as %40: an address may have one, as a file name does, but a
// record must not have an @ that can be taken for an email address (6.10.1).
func noAt(s string) string {
	return strings.ReplaceAll(s, "@", "%40")
}

// addNoAt adds n with the @ of its message written as %40: the notes of menus, forms and redirects go through it.
func (r *Report) addNoAt(n Note) {
	n.Message = noAt(n.Message)
	r.Add(n)
}

// plural writes n and the noun in the singular or the plural.
func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
