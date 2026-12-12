package wpimport

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/wprest"
)

// proposeFrom reads the WXR in and proposes the settings with the REST API that has the index ix, if it is not nil. An
// index with no home is given the link of the channel, as the REST API of the site has.
func proposeFrom(t *testing.T, in string, ix *wprest.Index, defs *content.Site) (*Settings, *Import) {
	t.Helper()
	e, rep := readString(t, "site.xml", in)
	imp := New("site.xml", e, rep)
	if ix != nil {
		snap := &wprest.Snapshot{Index: *ix}
		if snap.Index.Home == "" {
			snap.Index.Home = e.Channel.Link
		}
		imp.REST, imp.RESTFile = snap, "rest.json"
	}
	s, err := imp.ProposeSettings(defs)
	if err != nil {
		t.Fatalf("ProposeSettings = %v", err)
	}
	return s, imp
}

const postsPerPageReview = "WordPress keeps the number of posts on a page and whether search engines may index the site where the " +
	"import cannot read them; check site.postsPerPage (10 by default) and site.noindex"

// settingsNotes lists the notes of the report that go to the settings document, as "kind: source: message ->
// pointer", in the order of the report. The review of the number of posts on a page, which every proposal has, is left
// out.
func settingsNotes(rep *Report) []string {
	var out []string
	for _, e := range rep.Notes() {
		if e.Target.File == "site/settings.json" && e.Message != postsPerPageReview {
			out = append(out, fmt.Sprintf("%s: %s: %s -> %s", e.Kind, e.Source.what(), e.Message, e.Target.Pointer))
		}
	}
	return out
}

func sameStrings(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s is\n%s\nwant\n%s", what, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// sameSet compares the lines in any order.
func sameSet(t *testing.T, what string, got, want []string) {
	t.Helper()
	sameStrings(t, what, slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(want)))
}

// errorLines lists the errors in err, which is content.Errors, as "path: message".
func errorLines(t *testing.T, err error) []string {
	t.Helper()
	var errs content.Errors
	if !errors.As(err, &errs) {
		t.Fatalf("the error is %v, not content.Errors", err)
	}
	var out []string
	for _, e := range errs {
		out = append(out, e.Path+": "+e.Msg)
	}
	return out
}

func TestSettingsWriteJSON(t *testing.T) {
	var b bytes.Buffer
	if err := new(Settings).WriteJSON(&b); err != nil {
		t.Fatal(err)
	}
	const empty = `{
  "site": {
    "name": "",
    "tagline": "",
    "url": "",
    "language": "",
    "timeZone": "",
    "postsPerPage": 0,
    "noindex": false,
    "frontPage": 0,
    "postsPage": 0,
    "logo": 0,
    "icon": 0,
    "allowHtml": false,
    "prefixDefaultLanguage": false
  },
  "languages": {},
  "urls": {
    "post": "",
    "page": "",
    "author": "",
    "taxonomies": {},
    "types": {}
  },
  "defaultCategory": "",
  "pageTemplates": {},
  "seo": {
    "plugin": ""
  },
  "fields": {},
  "blocks": {
    "presets": {
      "color": {},
      "gradient": {},
      "fontSize": {},
      "fontFamily": {},
      "spacing": {}
    },
    "variants": {},
    "marks": {},
    "imageSizes": {}
  },
  "mailTags": {},
  "menus": {}
}
`
	if b.String() != empty {
		t.Errorf("the empty settings are written as\n%s\nwant\n%s", b.String(), empty)
	}

	full := &Settings{
		Site: SiteSettings{
			Name: "A <b> & \"C\"", Tagline: "手で書いた", URL: "https://example.com/blog", Language: "ja", TimeZone: "Asia/Tokyo",
			PostsPerPage: 12, NoIndex: true, FrontPage: 30, PostsPage: 31, Logo: 50, Icon: 51, AllowHTML: true,
			PrefixDefaultLanguage: true,
		},
		Languages: map[string]LanguageSettings{
			"pt/br": {Code: "pt-BR", Name: "Um site", Tagline: "Um \"lema\""}, "en": {Code: "en"},
		},
		URLs: URLSettings{
			Post: "/{slug}/", Page: "/{path}/", Author: "/a/{slug}/",
			Taxonomies: map[string]string{"tag": "/t/{slug}/", "category": "/c/{path}/", "a/b~c": "/x/{slug}/"},
			Types:      map[string]TypeURLs{"works": {URL: "/w/{slug}/", Archive: "/w/"}, "book": {}},
		},
		DefaultCategory: "お知らせ",
		PageTemplates:   map[string]string{"templates/full-width.php": "full-width", "a~b/c.php": "", "page-lp.php": "lp"},
		SEO:             SEOSettings{Plugin: "yoast"},
		Fields: map[string]map[string]string{
			"works": {"client": "client", "old~key": "", "a/b": "memo"}, "post": {"subtitle": "subtitle"}, "a~b": {},
		},
		Blocks: BlockSettings{
			Presets: PresetSettings{
				Color:      map[string]string{"vivid-red": "accent", "pale-pink": ""},
				Gradient:   map[string]string{"blush-bordeaux": "warm"},
				FontSize:   map[string]string{"x-large": "huge", "a/b": "ab"},
				FontFamily: map[string]string{"system-font": "sans"},
				Spacing:    map[string]string{"50": "small"},
			},
			Variants:   map[string]string{"rounded": "round", "fill": ""},
			Marks:      map[string]string{"marker": "marker", "note~1": "note"},
			ImageSizes: map[string]string{"large": "wide", "medium_large": ""},
		},
		MailTags: map[string]string{"_site_admin_email": "admin@example.jp", "_post_author_email": ""},
		Menus: map[string]MenuSettings{
			"main-menu": {Locations: []string{"header", "footer"}}, "a~b/c": {Locations: []string{}}, "メニュー": {Locations: []string{"side"}},
		},
	}
	b.Reset()
	if err := full.WriteJSON(&b); err != nil {
		t.Fatal(err)
	}
	const want = `{
  "site": {
    "name": "A <b> & \"C\"",
    "tagline": "手で書いた",
    "url": "https://example.com/blog",
    "language": "ja",
    "timeZone": "Asia/Tokyo",
    "postsPerPage": 12,
    "noindex": true,
    "frontPage": 30,
    "postsPage": 31,
    "logo": 50,
    "icon": 51,
    "allowHtml": true,
    "prefixDefaultLanguage": true
  },
  "languages": {
    "en": {
      "code": "en",
      "name": "",
      "tagline": ""
    },
    "pt/br": {
      "code": "pt-BR",
      "name": "Um site",
      "tagline": "Um \"lema\""
    }
  },
  "urls": {
    "post": "/{slug}/",
    "page": "/{path}/",
    "author": "/a/{slug}/",
    "taxonomies": {
      "a/b~c": "/x/{slug}/",
      "category": "/c/{path}/",
      "tag": "/t/{slug}/"
    },
    "types": {
      "book": {
        "url": "",
        "archive": ""
      },
      "works": {
        "url": "/w/{slug}/",
        "archive": "/w/"
      }
    }
  },
  "defaultCategory": "お知らせ",
  "pageTemplates": {
    "a~b/c.php": "",
    "page-lp.php": "lp",
    "templates/full-width.php": "full-width"
  },
  "seo": {
    "plugin": "yoast"
  },
  "fields": {
    "a~b": {},
    "post": {
      "subtitle": "subtitle"
    },
    "works": {
      "a/b": "memo",
      "client": "client",
      "old~key": ""
    }
  },
  "blocks": {
    "presets": {
      "color": {
        "pale-pink": "",
        "vivid-red": "accent"
      },
      "gradient": {
        "blush-bordeaux": "warm"
      },
      "fontSize": {
        "a/b": "ab",
        "x-large": "huge"
      },
      "fontFamily": {
        "system-font": "sans"
      },
      "spacing": {
        "50": "small"
      }
    },
    "variants": {
      "fill": "",
      "rounded": "round"
    },
    "marks": {
      "marker": "marker",
      "note~1": "note"
    },
    "imageSizes": {
      "large": "wide",
      "medium_large": ""
    }
  },
  "mailTags": {
    "_post_author_email": "",
    "_site_admin_email": "admin@example.jp"
  },
  "menus": {
    "a~b/c": {
      "locations": []
    },
    "main-menu": {
      "locations": [
        "header",
        "footer"
      ]
    },
    "メニュー": {
      "locations": [
        "side"
      ]
    }
  }
}
`
	if b.String() != want {
		t.Errorf("the settings are written as\n%s\nwant\n%s", b.String(), want)
	}
	got, err := ReadSettings("settings.json", b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, full) {
		t.Errorf("the settings read back as %+v, want %+v", got, full)
	}

	// The same settings make the same file.
	var again bytes.Buffer
	for range 10 {
		again.Reset()
		if err := full.WriteJSON(&again); err != nil || again.String() != want {
			t.Fatalf("WriteJSON again = %v, %q", err, again.String())
		}
	}

	// Text that is not UTF-8 is not written.
	bad := &Settings{Site: SiteSettings{Name: "\xff"}}
	b.Reset()
	if err := bad.WriteJSON(&b); err == nil || b.Len() != 0 {
		t.Errorf("WriteJSON of a name that is not UTF-8 = %v, with %q written", err, b.String())
	}
	// A writer that fails fails the writing.
	werr := errors.New("disk full")
	if err := full.WriteJSON(failingWriter{werr}); !errors.Is(err, werr) {
		t.Errorf("WriteJSON to a writer that fails = %v, want %v", err, werr)
	}
}

func TestSettingsKeys(t *testing.T) {
	var b bytes.Buffer
	if err := new(Settings).WriteJSON(&b); err != nil {
		t.Fatal(err)
	}
	var file map[string]any
	if err := json.Unmarshal(b.Bytes(), &file); err != nil {
		t.Fatal(err)
	}
	keys := SettingsKeys()
	if len(keys) != len(file) {
		t.Errorf("SettingsKeys = %q, want the %d keys of the file", keys, len(file))
	}
	for _, k := range keys {
		if _, ok := file[k]; !ok {
			t.Errorf("SettingsKeys has %q, which the file does not", k)
		}
	}
	if !slices.Contains(keys, "site") || !slices.Contains(keys, "fields") {
		t.Errorf("SettingsKeys = %q", keys)
	}
}

func TestReadSettings(t *testing.T) {
	// A file with some of the keys is read, and the others have no value.
	s, err := ReadSettings("settings.json", []byte(`{"site": {"name": "A", "frontPage": 30}, "urls": {"types": {"works": {"url": "/w/{slug}/"}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	want := &Settings{
		Site: SiteSettings{Name: "A", FrontPage: 30},
		URLs: URLSettings{Types: map[string]TypeURLs{"works": {URL: "/w/{slug}/"}}},
	}
	if !reflect.DeepEqual(s, want) {
		t.Errorf("ReadSettings = %+v, want %+v", s, want)
	}
	for _, in := range []string{"{}", " {} \n", `{"site": {}}`, `{"urls": {"taxonomies": {}, "types": {}}}`} {
		if s, err := ReadSettings("settings.json", []byte(in)); err != nil {
			t.Errorf("ReadSettings(%q) = %v", in, err)
		} else if s.Site != (SiteSettings{}) {
			t.Errorf("ReadSettings(%q) has the site settings %+v", in, s.Site)
		}
	}
}

func TestReadSettingsBlocks(t *testing.T) {
	// A file with some of the names has only those.
	s, err := ReadSettings("settings.json", []byte(`{"site": {"allowHtml": true}, "blocks": {"presets": {"color": {"red": "accent", "pink": ""}}, "marks": {}}}`))
	if err != nil {
		t.Fatal(err)
	}
	want := BlockSettings{
		Presets: PresetSettings{Color: map[string]string{"red": "accent", "pink": ""}},
		Marks:   map[string]string{},
	}
	if !reflect.DeepEqual(s.Blocks, want) || !s.Site.AllowHTML {
		t.Errorf("ReadSettings has the blocks %+v and allowHtml %v, want %+v and true", s.Blocks, s.Site.AllowHTML, want)
	}
}

func TestReadSettingsPageTemplates(t *testing.T) {
	s, err := ReadSettings("settings.json", []byte(`{"pageTemplates": {"templates/full-width.php": "full-width", "page-lp.php": ""}}`))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"templates/full-width.php": "full-width", "page-lp.php": ""}
	if !reflect.DeepEqual(s.PageTemplates, want) {
		t.Errorf("ReadSettings has the page templates %#v, want %#v", s.PageTemplates, want)
	}
	// A file without the key has none, and one with no names has an empty map.
	for in, wantNil := range map[string]bool{`{}`: true, `{"site": {}}`: true, `{"pageTemplates": {}}`: false} {
		s, err := ReadSettings("settings.json", []byte(in))
		if err != nil {
			t.Fatal(err)
		}
		if (s.PageTemplates == nil) != wantNil || len(s.PageTemplates) != 0 {
			t.Errorf("ReadSettings(%s) has the page templates %#v, want nil: %v", in, s.PageTemplates, wantNil)
		}
	}
}

func TestReadSettingsMailTags(t *testing.T) {
	s, err := ReadSettings("settings.json", []byte(`{"mailTags": {"_site_admin_email": "admin@example.jp", "_post_author_email": ""}}`))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"_site_admin_email": "admin@example.jp", "_post_author_email": ""}
	if !reflect.DeepEqual(s.MailTags, want) {
		t.Errorf("ReadSettings has the mail tags %#v, want %#v", s.MailTags, want)
	}
	// A file without the key has none, and one with no tags has an empty map, which is what the proposal writes.
	for in, wantNil := range map[string]bool{`{}`: true, `{"site": {}}`: true, `{"mailTags": {}}`: false} {
		s, err := ReadSettings("settings.json", []byte(in))
		if err != nil {
			t.Fatal(err)
		}
		if (s.MailTags == nil) != wantNil || len(s.MailTags) != 0 {
			t.Errorf("ReadSettings(%s) has the mail tags %#v, want nil: %v", in, s.MailTags, wantNil)
		}
	}
	for in, path := range map[string]string{
		`{"mailTags": null}`:                  "/mailTags",
		`{"mailTags": []}`:                    "/mailTags",
		`{"mailTags": {"_a": 1}}`:             "/mailTags/_a",
		`{"mailTags": {"_a": null}}`:          "/mailTags/_a",
		`{"mailTags": {"_a": "", "_a": "x"}}`: "/mailTags/_a",
	} {
		_, err := ReadSettings("settings.json", []byte(in))
		var errs content.Errors
		if !errors.As(err, &errs) || len(errs) == 0 || errs[0].Path != path {
			t.Errorf("ReadSettings(%s) = %v, want an error at %s", in, err, path)
		}
	}
}

func TestReadSettingsFields(t *testing.T) {
	s, err := ReadSettings("settings.json", []byte(`{"fields": {"works": {"client_name": "client", "old": ""}, "post": {}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]map[string]string{"works": {"client_name": "client", "old": ""}, "post": {}}; !reflect.DeepEqual(s.Fields, want) {
		t.Errorf("ReadSettings has the fields %#v, want %#v", s.Fields, want)
	}
	for in, wantNil := range map[string]bool{`{}`: true, `{"site": {}}`: true, `{"fields": {}}`: false} {
		s, err := ReadSettings("settings.json", []byte(in))
		if err != nil {
			t.Fatal(err)
		}
		if (s.Fields == nil) != wantNil || len(s.Fields) != 0 {
			t.Errorf("ReadSettings(%s) has the fields %#v, want nil: %v", in, s.Fields, wantNil)
		}
	}
	for _, tt := range []struct{ in, want string }{
		{`{"fields": {"works": {"a": 5}}}`, "/fields/works/a: expected string, got number"},
		{`{"fields": {"works": {"a": null}}}`, "/fields/works/a: null is not allowed; omit the key"},
		{`{"fields": {"works": null}}`, "/fields/works: null is not allowed; omit the key"},
		{`{"fields": {"works": []}}`, "/fields/works: expected object, got array"},
		{`{"fields": []}`, "/fields: expected object, got array"},
		{`{"fields": {"works": {"a": "b", "a": "c"}}}`, "/fields/works/a: duplicate key"},
	} {
		_, err := ReadSettings("settings.json", []byte(tt.in))
		if got := errorLines(t, err); len(got) != 1 || got[0] != tt.want {
			t.Errorf("ReadSettings(%s) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestReadSettingsSEO(t *testing.T) {
	s, err := ReadSettings("settings.json", []byte(`{"seo": {"plugin": "tsf"}}`))
	if err != nil || s.SEO.Plugin != "tsf" {
		t.Errorf("ReadSettings = %+v, %v, want the plugin tsf", s, err)
	}
	// A file without the key, and one with no plugin, have none.
	for _, in := range []string{`{}`, `{"seo": {}}`, `{"seo": {"plugin": ""}}`} {
		if s, err := ReadSettings("settings.json", []byte(in)); err != nil || s.SEO.Plugin != "" {
			t.Errorf("ReadSettings(%s) = %+v, %v, want no plugin", in, s, err)
		}
	}
	// The name is not checked when the file is read: Site checks it.
	if s, err := ReadSettings("settings.json", []byte(`{"seo": {"plugin": "nosuch"}}`)); err != nil || s.SEO.Plugin != "nosuch" {
		t.Errorf("ReadSettings of an unknown plugin = %+v, %v", s, err)
	}
	for _, tt := range []struct{ in, want string }{
		{`{"seo": {"plugin": 5}}`, "/seo/plugin: expected string, got number"},
		{`{"seo": {"plugin": null}}`, "/seo/plugin: null is not allowed; omit the key"},
		{`{"seo": {"plugin": "a", "other": 1}}`, "/seo/other: unknown key"},
		{`{"seo": "yoast"}`, "/seo: expected object, got string"},
	} {
		_, err := ReadSettings("settings.json", []byte(tt.in))
		if err == nil {
			t.Errorf("ReadSettings(%s) = nil", tt.in)
			continue
		}
		if got := errorLines(t, err); len(got) != 1 || got[0] != tt.want {
			t.Errorf("ReadSettings(%s) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// settingsProblem is an error that ReadSettings is to give: at the nth appearance of a text in the file (the end if at is
// "<end>"), for the pointer, with the message.
type settingsProblem struct {
	at, pointer, msg string
	nth              int // 0 for the first
}

func TestReadSettingsErrors(t *testing.T) {
	const file = "settings.json"
	for _, tt := range []struct {
		name, in string
		want     []settingsProblem
	}{
		{"unknown key", "{\n  \"site\": {\n    \"name\": \"x\",\n    \"foo\": 1\n  }\n}\n",
			[]settingsProblem{{at: `"foo"`, pointer: "/site/foo", msg: "unknown key"}}},
		{"unknown key in a type", "{\n  \"urls\": {\n    \"types\": {\n      \"works\": {\n        \"url\": \"/w/{slug}/\",\n        \"bar\": 1\n      }\n    }\n  }\n}\n",
			[]settingsProblem{{at: `"bar"`, pointer: "/urls/types/works/bar", msg: "unknown key"}}},
		{"unknown key at the top", `{"site": {}, "schemaVersion": 1}`,
			[]settingsProblem{{at: `"schemaVersion"`, pointer: "/schemaVersion", msg: "unknown key"}}},
		{"a key in the wrong case", `{"Site": {}}`, []settingsProblem{{at: `"Site"`, pointer: "/Site", msg: "unknown key"}}},
		{"duplicate key", "{\n  \"site\": {\n    \"name\": \"x\",\n    \"name\": \"y\"\n  }\n}\n",
			[]settingsProblem{{at: `"name"`, nth: 2, pointer: "/site/name", msg: "duplicate key"}}},
		{"duplicate type", `{"urls": {"types": {"works": {}, "works": {}}}}`,
			[]settingsProblem{{at: `"works"`, nth: 2, pointer: "/urls/types/works", msg: "duplicate key"}}},
		{"null", "{\n  \"site\": {\n    \"tagline\": null\n  }\n}\n",
			[]settingsProblem{{at: `"tagline"`, pointer: "/site/tagline", msg: "null is not allowed; omit the key"}}},
		{"null object", `{"site": null}`, []settingsProblem{{at: `"site"`, pointer: "/site", msg: "null is not allowed; omit the key"}}},
		{"null in a map", `{"urls": {"taxonomies": {"a/b": null}, "types": null}}`,
			[]settingsProblem{
				{at: `"a/b"`, pointer: "/urls/taxonomies/a~1b", msg: "null is not allowed; omit the key"},
				{at: `"types"`, pointer: "/urls/types", msg: "null is not allowed; omit the key"},
			}},
		{"null document", `null`, []settingsProblem{{at: "null", msg: "null is not allowed; omit the key"}}},
		{"a string where a number is", `{"site": {"postsPerPage": "ten"}}`,
			[]settingsProblem{{at: `"postsPerPage"`, pointer: "/site/postsPerPage", msg: "expected number, got string"}}},
		{"a number where a string is", `{"site": {"name": 5}}`,
			[]settingsProblem{{at: `"name"`, pointer: "/site/name", msg: "expected string, got number"}}},
		{"a string where a boolean is", `{"site": {"noindex": "true"}}`,
			[]settingsProblem{{at: `"noindex"`, pointer: "/site/noindex", msg: "expected boolean, got string"}}},
		{"a number where a boolean is", `{"site": {"noindex": 1}}`,
			[]settingsProblem{{at: `"noindex"`, pointer: "/site/noindex", msg: "expected boolean, got number"}}},
		{"an array where an object is", `{"urls": []}`, []settingsProblem{{at: `"urls"`, pointer: "/urls", msg: "expected object, got array"}}},
		{"an array where a map is", `{"urls": {"taxonomies": []}}`,
			[]settingsProblem{{at: `"taxonomies"`, pointer: "/urls/taxonomies", msg: "expected object, got array"}}},
		{"an object where a string is", `{"urls": {"post": {}}}`,
			[]settingsProblem{{at: `"post"`, pointer: "/urls/post", msg: "expected string, got object"}}},
		{"a boolean where a string is", `{"urls": {"types": {"works": {"url": true}}}}`,
			[]settingsProblem{{at: `"url"`, pointer: "/urls/types/works/url", msg: "expected string, got boolean"}}},
		{"a fraction", `{"site": {"postsPerPage": 1.5}}`,
			[]settingsProblem{{at: `"postsPerPage"`, pointer: "/site/postsPerPage", msg: "must be an integer"}}},
		{"a number that is too large", `{"site": {"frontPage": 99999999999999999999}}`,
			[]settingsProblem{{at: `"frontPage"`, pointer: "/site/frontPage", msg: "out of range"}}},
		{"the root is an array", `[]`, []settingsProblem{{at: "[", msg: "expected object, got array"}}},
		{"the root is a string", `"x"`, []settingsProblem{{at: `"x"`, msg: "expected object, got string"}}},
		{"in order of place", "{\n  \"site\": {\n    \"name\": 5,\n    \"tagline\": null,\n    \"url\": null\n  }\n}\n",
			[]settingsProblem{
				{at: `"name"`, pointer: "/site/name", msg: "expected string, got number"},
				{at: `"tagline"`, pointer: "/site/tagline", msg: "null is not allowed; omit the key"},
				{at: `"url"`, pointer: "/site/url", msg: "null is not allowed; omit the key"},
			}},
		{"a null and an unknown key", "{\n  \"site\": {\n    \"foo\": 1,\n    \"tagline\": null\n  }\n}\n",
			[]settingsProblem{
				{at: `"foo"`, pointer: "/site/foo", msg: "unknown key"},
				{at: `"tagline"`, pointer: "/site/tagline", msg: "null is not allowed; omit the key"},
			}},
		{"characters are counted", `{"site": {"name": "見本", "foo": 1}}`,
			[]settingsProblem{{at: `"foo"`, pointer: "/site/foo", msg: "unknown key"}}},
		{"empty", ``, []settingsProblem{{at: "<end>", msg: "unexpected end of JSON input"}}},
		{"white space", " \n ", []settingsProblem{{at: "<end>", msg: "unexpected end of JSON input"}}},
		{"a second value", `{"site": {}} {}`, []settingsProblem{{at: "{}", nth: 2, msg: "unexpected data after value"}}},
		{"a second value after white space", "{}\n\n  []", []settingsProblem{{at: "[]", msg: "unexpected data after value"}}},
		{"truncated", `{"site":`, []settingsProblem{{at: "<end>", pointer: "/site", msg: "unexpected end of JSON input"}}},
		{"unknown key in the blocks", `{"blocks": {"foo": {}}}`, []settingsProblem{{at: `"foo"`, pointer: "/blocks/foo", msg: "unknown key"}}},
		{"unknown kind of preset", `{"blocks": {"presets": {"shadow": {}}}}`,
			[]settingsProblem{{at: `"shadow"`, pointer: "/blocks/presets/shadow", msg: "unknown key"}}},
		{"a preset in the blocks", `{"blocks": {"color": {}}}`, []settingsProblem{{at: `"color"`, pointer: "/blocks/color", msg: "unknown key"}}},
		{"a number as a name", `{"blocks": {"variants": {"rounded": 5}}}`,
			[]settingsProblem{{at: `"rounded"`, pointer: "/blocks/variants/rounded", msg: "expected string, got number"}}},
		{"a boolean as a name", `{"blocks": {"presets": {"spacing": {"50": true}}}}`,
			[]settingsProblem{{at: `"50"`, pointer: "/blocks/presets/spacing/50", msg: "expected string, got boolean"}}},
		{"null as a name", `{"blocks": {"marks": {"marker": null}}}`,
			[]settingsProblem{{at: `"marker"`, pointer: "/blocks/marks/marker", msg: "null is not allowed; omit the key"}}},
		{"null as the names of a kind", `{"blocks": {"presets": {"color": null}}}`,
			[]settingsProblem{{at: `"color"`, pointer: "/blocks/presets/color", msg: "null is not allowed; omit the key"}}},
		{"an array where the names are", `{"blocks": {"imageSizes": []}}`,
			[]settingsProblem{{at: `"imageSizes"`, pointer: "/blocks/imageSizes", msg: "expected object, got array"}}},
		{"a string where the presets are", `{"blocks": {"presets": "red"}}`,
			[]settingsProblem{{at: `"presets"`, pointer: "/blocks/presets", msg: "expected object, got string"}}},
		{"a key that has a slash", `{"blocks": {"variants": {"a/b": 1}}}`,
			[]settingsProblem{{at: `"a/b"`, pointer: "/blocks/variants/a~1b", msg: "expected string, got number"}}},
		{"the same name twice", `{"blocks": {"variants": {"a": "b", "a": "c"}}}`,
			[]settingsProblem{{at: `"a"`, nth: 2, pointer: "/blocks/variants/a", msg: "duplicate key"}}},
		{"allowHtml as a string", `{"site": {"allowHtml": "yes"}}`,
			[]settingsProblem{{at: `"allowHtml"`, pointer: "/site/allowHtml", msg: "expected boolean, got string"}}},
		{"allowHtml as null", `{"site": {"allowHtml": null}}`,
			[]settingsProblem{{at: `"allowHtml"`, pointer: "/site/allowHtml", msg: "null is not allowed; omit the key"}}},
		{"a number as a page template", `{"pageTemplates": {"a.php": 5}}`,
			[]settingsProblem{{at: `"a.php"`, pointer: "/pageTemplates/a.php", msg: "expected string, got number"}}},
		{"null as a page template", `{"pageTemplates": {"templates/a.php": null}}`,
			[]settingsProblem{{at: `"templates/a.php"`, pointer: "/pageTemplates/templates~1a.php", msg: "null is not allowed; omit the key"}}},
		{"null as the page templates", `{"pageTemplates": null}`,
			[]settingsProblem{{at: `"pageTemplates"`, pointer: "/pageTemplates", msg: "null is not allowed; omit the key"}}},
		{"an array where the page templates are", `{"pageTemplates": []}`,
			[]settingsProblem{{at: `"pageTemplates"`, pointer: "/pageTemplates", msg: "expected object, got array"}}},
		{"the same page template twice", `{"pageTemplates": {"a.php": "a", "a.php": "b"}}`,
			[]settingsProblem{{at: `"a.php"`, nth: 2, pointer: "/pageTemplates/a.php", msg: "duplicate key"}}},
	} {
		s, err := ReadSettings(file, []byte(tt.in))
		if err == nil || s != nil {
			t.Errorf("%s: ReadSettings = %v, %v, want errors", tt.name, s, err)
			continue
		}
		var errs content.Errors
		if !errors.As(err, &errs) {
			t.Errorf("%s: the error is %T, not content.Errors", tt.name, err)
			continue
		}
		var got, want []string
		for _, e := range errs {
			if e.File != file {
				t.Errorf("%s: the file of %v is %q", tt.name, e, e.File)
			}
			got = append(got, fmt.Sprintf("%d:%d: %s: %s", e.Line, e.Column, e.Path, e.Msg))
		}
		for _, p := range tt.want {
			in, at, nth := tt.in, p.at, max(p.nth, 1)
			if at == "<end>" {
				in, at = tt.in+"\x00", "\x00"
			}
			line, column := place(t, in, at, nth)
			want = append(want, fmt.Sprintf("%d:%d: %s: %s", line, column, p.pointer, p.msg))
		}
		sameStrings(t, tt.name+": the errors", got, want)
		if len(errs) == 1 && tt.want[0].pointer != "" {
			if text := file + ":" + want[0]; errs[0].Error() != text {
				t.Errorf("%s: the error reads %q, want %q", tt.name, errs[0].Error(), text)
			}
		}
	}

	// A file that is not JSON gives only the syntax error, also if it has a null before it.
	_, err := ReadSettings(file, []byte("{\"site\": {\"tagline\": null}, \"x\""))
	if got := errorLines(t, err); len(got) != 1 || !strings.HasSuffix(got[0], ": unexpected end of JSON input") {
		t.Errorf("the errors of a file with a null and a syntax error are %q, want the syntax error alone", got)
	}

	// The messages of the syntax errors are those of the library, so only their places are fixed.
	for _, tt := range []struct {
		name, in, at string
		pointer      string
	}{
		{"text after the value", `{} x`, "x", ""},
		{"a missing comma", `{"site": {"name": "x" "url": "y"}}`, `"url"`, "/site"},
		{"invalid UTF-8", "{\"site\": {\"name\": \"a\xffb\"}}", "\xff", "/site/name"},
		{"a missing value", `{"site": }`, "}", "/site"},
	} {
		_, err := ReadSettings(file, []byte(tt.in))
		var errs content.Errors
		if !errors.As(err, &errs) || len(errs) != 1 {
			t.Errorf("%s: ReadSettings = %v, want one error", tt.name, err)
			continue
		}
		line, column := place(t, tt.in, tt.at, 1)
		e := errs[0]
		if e.Path != tt.pointer || e.Line != line || e.Column != column || e.Msg == "" || e.File != file {
			t.Errorf("%s: the error is %+v, want the pointer %q at %d:%d", tt.name, *e, tt.pointer, line, column)
		}
	}
}

func TestOffsetPlace(t *testing.T) {
	data := []byte("ab\n見本\nc")
	for off, want := range map[int64][2]int{-1: {1, 1}, 0: {1, 1}, 2: {1, 3}, 3: {2, 1}, 4: {2, 2}, 6: {2, 2}, 9: {2, 3}, 10: {3, 1}, 11: {3, 2}, 99: {3, 2}} {
		if line, column := offsetPlace(data, off); line != want[0] || column != want[1] {
			t.Errorf("offsetPlace(%d) = %d:%d, want %d:%d", off, line, column, want[0], want[1])
		}
	}
}

func lookupID(t *testing.T, imp *Import, post int64) string {
	t.Helper()
	_, id, ok := imp.IDs.Lookup(Object{Kind: ObjectPost, ID: post})
	if !ok {
		t.Fatalf("post %d has no ID", post)
	}
	return id
}

func FuzzReadSettings(f *testing.F) {
	golden, err := os.ReadFile(filepath.Join("testdata", "out", "settings.json"))
	if err != nil {
		f.Fatal(err)
	}
	f.Add(golden)
	f.Add([]byte(`{}`))
	f.Add([]byte(`{"site":{"name":"A","language":"ja","url":"https://example.com","timeZone":"UTC","frontPage":30,"logo":-1}}`))
	f.Add([]byte(`{"urls":{"post":"/{slug}/","types":{"works":{"url":"/w/{slug}/","archive":"/w/"},"post":{}},"taxonomies":{"genre":"/g/{slug}/","x":""}}}`))
	f.Add([]byte("{\"site\":{\"name\":null,\"name\":\"\xff\"},\"foo\":[1,2]}"))
	f.Add([]byte(`{"site":{"allowHtml":true},"blocks":{"presets":{"color":{"red":"accent","pink":""},"gradient":{"a b":"c d"},"fontSize":{},"fontFamily":{"x":"y"},"spacing":{"50":"s"}},"variants":{"rounded":"round"},"marks":{"a/b":"m"},"imageSizes":{"large":"wide"}}}`))
	f.Add([]byte(`{"blocks":{"presets":{"shadow":{}},"variants":{"a":1,"a":null},"marks":[],"imageSizes":null}}`))
	f.Add([]byte(`{"mailTags":{"_site_admin_email":"admin@example.jp","_post_author_email":"","plain":"x","_a~b/c":"é@example.jp"}}`))
	f.Add([]byte(`{"mailTags":{"_a":1,"_a":null,"_b":"x"}}`))
	f.Add([]byte(`{"mailTags":[]}`))
	f.Add([]byte(`{"mailTags":null}`))
	f.Add([]byte(`{"menus":{"main-menu":{"locations":["header","footer"]},"a~b/c":{"locations":[]},"x":{}}}`))
	f.Add([]byte(`{"menus":{"main-menu":{"locations":["a b",1,null,"header","header"]},"m":null,"m":{"locations":{}}}}`))
	f.Add([]byte(`{"menus":[]}`))

	// Each input gets an import of the sample site, in which the front page, the page of the posts, the logo and the icon
	// are converted.
	base, err := os.ReadFile(filepath.Join("testdata", "site.xml"))
	if err != nil {
		f.Fatal(err)
	}
	defs := new(content.Site)
	schema, err := os.ReadFile(filepath.Join("testdata", "schema.yaml"))
	if err != nil {
		f.Fatal(err)
	}
	if err := defs.UnmarshalSchema(schema); err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		s, err := ReadSettings("f.json", data)
		if err != nil {
			var errs content.Errors
			if !errors.As(err, &errs) || len(errs) == 0 {
				t.Fatalf("ReadSettings = %v, want content.Errors", err)
			}
			lines := bytes.Count(data, []byte("\n")) + 1
			for _, e := range errs {
				if e.File != "f.json" || e.Msg == "" || e.Line < 1 || e.Line > lines || e.Column < 1 {
					t.Errorf("the error %+v is not in the file f.json at a place in it", *e)
				}
			}
			return
		}

		// What is read is written and read again to the same file.
		var first, second bytes.Buffer
		if err := s.WriteJSON(&first); err != nil {
			t.Fatalf("WriteJSON = %v", err)
		}
		again, err := ReadSettings("f.json", first.Bytes())
		if err != nil {
			t.Fatalf("ReadSettings of what WriteJSON wrote = %v", err)
		}
		if err := again.WriteJSON(&second); err != nil || second.String() != first.String() {
			t.Fatalf("the settings are written as\n%s\nand after reading them as\n%s (%v)", first.String(), second.String(), err)
		}

		// The site settings are made, or else the errors are about the settings.
		e, rep, err := Read(context.Background(), "site.xml", bytes.NewReader(base))
		if err != nil {
			t.Fatal(err)
		}
		imp := New("site.xml", e, rep)
		for _, n := range []int64{30, 31} {
			id, err := imp.IDs.Assign(Object{Kind: ObjectPost, ID: n}, content.RefEntry)
			if err != nil {
				t.Fatal(err)
			}
			imp.AddRef(content.RefEntry, id, content.Ref{Type: content.TypePage, Language: s.Site.Language})
		}
		for _, n := range []int64{50, 51} {
			id, err := imp.IDs.Assign(Object{Kind: ObjectPost, ID: n}, content.RefMedia)
			if err != nil {
				t.Fatal(err)
			}
			imp.AddRef(content.RefMedia, id, content.Ref{Type: content.MediaImage})
		}
		site, err := imp.Site(s, defs)
		if err != nil {
			var errs content.Errors
			if !errors.As(err, &errs) || len(errs) == 0 || site != nil {
				t.Fatalf("Site = %v, %v, want content.Errors", site, err)
			}
			for _, e := range errs {
				if e.Path == "" || e.Msg == "" || e.File != "" || e.Line != 0 {
					t.Errorf("the error %+v is not about a place in the settings or in the schema file", *e)
				}
			}
			return
		}
		if err := site.Validate(imp.Ref); err != nil {
			t.Errorf("the site that Site made does not pass Validate: %v", err)
		}
		if _, err := site.MarshalSettings(); err != nil {
			t.Errorf("MarshalSettings = %v", err)
		}
		if schema, err := site.MarshalSchema(); err != nil {
			t.Errorf("MarshalSchema = %v", err)
		} else if read := new(content.Site); read.UnmarshalSchema(schema) != nil {
			t.Errorf("the schema file %q is not read", schema)
		}
	})
}
