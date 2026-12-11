package siteplan

import (
	"bytes"
	"errors"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
)

const (
	testSettings = `{"schemaVersion":1,"name":{"ja":"株式会社〇〇"},"url":"https://example.com","timeZone":"Asia/Tokyo",` +
		`"languages":["ja"],"defaultLanguage":"ja"}`
	testSchema = "schemaVersion: 1\n"
)

func testTheme() fstest.MapFS {
	return fstest.MapFS{
		"theme.yaml":           {Data: []byte("schemaVersion: 1\nlocations:\n  header: ヘッダー\n")},
		"templates/entry.html": {Data: []byte("<p>entry</p>\n")},
		"templates/list.html":  {Data: []byte("<p>list</p>\n")},
		"templates/404.html":   {Data: []byte("<p>not found</p>\n")},
	}
}

// fakeReader is a Reader of maps that records its calls.
type fakeReader struct {
	settings, schema content.SiteFile
	docs             map[content.RefKind]map[string]content.SiteFile
	theme            fs.FS
	errs             map[string]error // by "settings", "theme" or the kind
	calls            []string
}

func (r *fakeReader) call(name string) error {
	r.calls = append(r.calls, name)
	return r.errs[name]
}

func (r *fakeReader) Settings() (settings, schema content.SiteFile, err error) {
	if err := r.call("settings"); err != nil {
		return content.SiteFile{}, content.SiteFile{}, err
	}
	return r.settings, r.schema, nil
}

func (r *fakeReader) Documents(kind content.RefKind) (map[string]content.SiteFile, error) {
	if err := r.call(string(kind)); err != nil {
		return nil, err
	}
	return r.docs[kind], nil
}

func (r *fakeReader) Revision(string) (content.SiteFile, error) {
	return content.SiteFile{}, fs.ErrNotExist
}

func (r *fakeReader) OpenMedia(string) (fs.File, error) { return nil, fs.ErrNotExist }

func (r *fakeReader) Theme() (fs.FS, error) {
	if err := r.call("theme"); err != nil {
		return nil, err
	}
	return r.theme, nil
}

func TestReadOrder(t *testing.T) {
	r := &fakeReader{
		settings: content.SiteFile{Name: content.SettingsName, Data: []byte(testSettings)},
		schema:   content.SiteFile{Name: content.SchemaName, Data: []byte(testSchema)},
		docs: map[content.RefKind]map[string]content.SiteFile{
			content.RefTerm: {"trm_a": {Name: "terms/trm_a.json", Data: []byte(`{"schemaVersion":1}`)}},
		},
		theme: testTheme(),
	}
	f, err := Read(r)
	if err != nil {
		t.Fatalf("Read() = %v", err)
	}
	want := []string{"settings"}
	for _, kind := range content.DocumentKinds() {
		want = append(want, string(kind))
	}
	want = append(want, "theme")
	if !slices.Equal(r.calls, want) {
		t.Errorf("Read called %v, want %v", r.calls, want)
	}
	if f.Settings.Name != content.SettingsName || f.Schema.Name != content.SchemaName || f.Theme == nil {
		t.Errorf("Read() = %+v", f)
	}
	if len(f.Docs) != len(content.DocumentKinds()) || f.Docs[content.RefTerm]["trm_a"].Name != "terms/trm_a.json" {
		t.Errorf("Read().Docs = %+v", f.Docs)
	}
}

func TestReadErrors(t *testing.T) {
	boom := errors.New("boom")
	kinds := content.DocumentKinds()
	for _, failing := range []string{"settings", string(kinds[2]), "theme"} {
		t.Run(failing, func(t *testing.T) {
			r := &fakeReader{theme: testTheme(), errs: map[string]error{failing: boom}}
			f, err := Read(r)
			if f != nil || err != boom { //nolint:errorlint // as it is
				t.Errorf("Read() = %v, %v; want nil, the error as it is", f, err)
			}
			if got := r.calls[len(r.calls)-1]; got != failing {
				t.Errorf("Read went on after %q: %v", failing, r.calls)
			}
		})
	}
}

const (
	termA = "trm_01JF0000000000000000000001"
	termB = "trm_01JF0000000000000000000002"
	termC = "trm_01JF0000000000000000000003"
	termD = "trm_01JF0000000000000000000004"
)

func termFile(id, body string) content.SiteFile {
	return content.SiteFile{Name: "terms/" + id + ".json", Data: []byte(body)}
}

func TestDecode(t *testing.T) {
	padded := make([]byte, 0, 4096)
	padded = append(padded, `{"schemaVersion":1,"id":"`+termA+`"}`...)
	files := &Files{
		Settings: content.SiteFile{Name: content.SettingsName},
		Schema:   content.SiteFile{Name: content.SchemaName},
		Docs: map[content.RefKind]map[string]content.SiteFile{
			content.RefEntry: {
				"ent_01JF0000000000000000000001": {Name: "entries/ent_01JF0000000000000000000001.json",
					Data: []byte(`{"schemaVersion":1,"id":"ent_01JF0000000000000000000001","number":1}`)},
			},
			content.RefTerm: {
				termA: {Name: "terms/" + termA + ".json", Data: padded},
				termB: termFile(termB, `{"schemaVersion":1,`),
				termC: termFile(termC, `{"schemaVersion":1,"id":"`+termD+`"}`),
				termD: termFile(termD, `{"schemaVersion":1}`),
			},
			content.RefMedia:    {"med_01JF0000000000000000000001": {Name: "media/med_01JF0000000000000000000001.json", Data: []byte(`{"schemaVersion":1}`)}},
			content.RefAuthor:   {"aut_01JF0000000000000000000001": {Name: "authors/aut_01JF0000000000000000000001.json", Data: []byte(`{"schemaVersion":1}`)}},
			content.RefMenu:     {"mnu_01JF0000000000000000000001": {Name: "menus/mnu_01JF0000000000000000000001.json", Data: []byte(`{"schemaVersion":1}`)}},
			content.RefForm:     {"frm_01JF0000000000000000000001": {Name: "forms/frm_01JF0000000000000000000001.json", Data: []byte(`{"schemaVersion":1}`)}},
			content.RefRedirect: {"rdr_01JF0000000000000000000001": {Name: "redirects/rdr_01JF0000000000000000000001.json", Data: []byte(`{"schemaVersion":1}`)}},
		},
	}
	s, errs := Decode(files, content.DecodeFile)
	if s == nil || s.Settings.Name != content.SettingsName || s.Schema.Name != content.SchemaName || s.Site != nil || s.Theme != nil {
		t.Fatalf("Decode() = %+v", s)
	}
	if len(s.Entries) != 1 || s.Entries["ent_01JF0000000000000000000001"].File.Name !=
		"entries/ent_01JF0000000000000000000001.json" || s.Entries["ent_01JF0000000000000000000001"].E.Number != 1 {
		t.Errorf("Decode().Entries = %+v", s.Entries)
	}
	if len(s.Media) != 1 || len(s.Authors) != 1 || len(s.Menus) != 1 || len(s.Forms) != 1 || len(s.Redirects) != 1 {
		t.Errorf("Decode() documents: %d media, %d authors, %d menus, %d forms, %d redirects",
			len(s.Media), len(s.Authors), len(s.Menus), len(s.Forms), len(s.Redirects))
	}
	if len(s.Terms) != 2 || s.Terms[termA] == nil || s.Terms[termD] == nil {
		t.Fatalf("Decode().Terms has the IDs %v, want %s and %s", slices.Sorted(maps.Keys(s.Terms)), termA, termD)
	}
	got := s.Terms[termA].File
	clear(padded[:cap(padded)])
	if got.Name != "terms/"+termA+".json" || string(got.Data) != `{"schemaVersion":1,"id":"`+termA+`"}` ||
		cap(got.Data) >= len(got.Data)+1024 {
		t.Errorf("Decode().Terms[A].File = %q with %q in an array of %d; keep a copy", got.Name, got.Data, cap(got.Data))
	}
	if len(errs) != 2 || errs[0].File != "terms/"+termB+".json" || errs[0].Line != 1 || errs[0].Column == 0 ||
		errs[1].File != "terms/"+termC+".json" || errs[1].Path != "/id" || errs[1].Line != 1 {
		t.Errorf("Decode() problems:\n%v\nwant a syntax error of %s and a differing id of %s, sorted", errs, termB, termC)
	}
}

func TestDecodeEmpty(t *testing.T) {
	s, errs := Decode(&Files{}, content.DecodeFile)
	if errs != nil {
		t.Errorf("Decode() problems = %v, want nil", errs)
	}
	if s.Entries == nil || s.Terms == nil || s.Media == nil || s.Authors == nil || s.Menus == nil || s.Forms == nil ||
		s.Redirects == nil {
		t.Errorf("Decode() has a nil map: %+v", s)
	}
}

func TestDecodeDocumentTooLarge(t *testing.T) {
	big := append([]byte(`{"schemaVersion":1}`), bytes.Repeat([]byte(" "), content.MaxDocumentBytes)...)
	files := &Files{Docs: map[content.RefKind]map[string]content.SiteFile{
		content.RefTerm: {termA: termFile(termA, string(big))},
	}}
	s, errs := Decode(files, content.DecodeDocument)
	if len(errs) != 1 || errs[0].File != "terms/"+termA+".json" || errs[0].Line != 0 || errs[0].Column != 0 ||
		!strings.HasPrefix(errs[0].Msg, "too large: ") {
		t.Errorf("Decode() problems = %v, want one 'too large' without a line", errs)
	}
	if len(s.Terms) != 0 {
		t.Errorf("Decode().Terms = %v, want none", s.Terms)
	}
	// DecodeFile has no such limit.
	if _, errs := Decode(files, content.DecodeFile); errs != nil {
		t.Errorf("Decode() with DecodeFile problems = %v, want none", errs)
	}
}

func TestLoad(t *testing.T) {
	s := &Site{
		Settings: content.SiteFile{Name: content.SettingsName, Data: []byte(testSettings)},
		Schema:   content.SiteFile{Name: content.SchemaName, Data: []byte(testSchema)},
	}
	if errs := s.Load(testTheme(), ""); errs != nil || len(errs) != 0 {
		t.Fatalf("Load() = %#v, want nil", errs)
	}
	if s.Site == nil || s.Theme == nil || s.Site.URL != "https://example.com" {
		t.Fatalf("Load() left Site = %+v, Theme = %v", s.Site, s.Theme)
	}
	if errs := s.Load(testTheme(), "https://example.org/blog"); errs != nil || s.Site.URL != "https://example.org/blog" {
		t.Errorf("Load() with a URL = %v, URL %q", errs, s.Site.URL)
	}
}

func TestLoadProblems(t *testing.T) {
	noList := testTheme()
	delete(noList, "templates/list.html")
	s := &Site{
		Settings: content.SiteFile{Name: content.SettingsName, Data: []byte(`{"schemaVersion":1}`)},
		Schema:   content.SiteFile{Name: content.SchemaName, Data: []byte(testSchema)},
	}
	errs := s.Load(noList, "https://example.org")
	if s.Site != nil || s.Theme != nil {
		t.Errorf("Load() set Site = %v, Theme = %v with problems", s.Site, s.Theme)
	}
	var settings, theme int
	for _, e := range errs {
		switch {
		case strings.HasPrefix(e.File, content.ThemeDir+"/"):
			theme++
		case e.File == content.SettingsName:
			if theme > 0 {
				t.Errorf("a problem of the settings after those of the theme: %v", errs)
			}
			settings++
		default:
			t.Errorf("unexpected problem %v", e)
		}
	}
	if settings == 0 || theme == 0 {
		t.Errorf("Load() = %v, want problems of the settings and then of the theme", errs)
	}

	good := &Site{
		Settings: content.SiteFile{Name: content.SettingsName, Data: []byte(testSettings)},
		Schema:   content.SiteFile{Name: content.SchemaName, Data: []byte(testSchema)},
	}
	errs = good.Load(noList, "")
	if len(errs) == 0 {
		t.Fatal("Load() without templates/list.html has no problem")
	}
	for _, e := range errs {
		if !strings.HasPrefix(e.File, content.ThemeDir+"/") {
			t.Errorf("problem %v of the theme is not in theme/", e)
		}
	}
	if good.Site != nil || good.Theme != nil {
		t.Errorf("Load() set Site = %v, Theme = %v with problems", good.Site, good.Theme)
	}
}

func TestPublishOptions(t *testing.T) {
	site := &content.Site{}
	ent := &content.Entry{ID: "ent_01JF0000000000000000000001"}
	lookup := func(kind content.RefKind, id string) (content.Ref, bool) {
		return content.Ref{Type: id}, kind == content.RefForm
	}
	got := PublishOptions(site, ent, lookup)
	if got.Site != site || got.Entry != ent || !got.Publish || !got.Import || got.Theme != nil || got.Lookup == nil {
		t.Fatalf("PublishOptions() = %+v", got)
	}
	if ref, ok := got.Lookup(content.RefForm, "x"); !ok || ref.Type != "x" {
		t.Errorf("PublishOptions().Lookup is not the given one")
	}
}
