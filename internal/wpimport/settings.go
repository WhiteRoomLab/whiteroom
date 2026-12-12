package wpimport

import (
	"bytes"
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
)

// Settings is what the person who imports checks and corrects before the import (6.10.1, 6.10.4): ProposeSettings
// guesses it from the WXR and the REST API, WriteJSON writes the guess as a file, ReadSettings reads the corrected file,
// and Site makes the site settings of it. An empty text and 0 stand for no value.
type Settings struct {
	Site SiteSettings `json:"site"`
	// Languages gives the language code, and the name and the tagline of the site, of each language of Polylang (6.10.5): the
	// keys are its slugs, as written in the WXR. It is empty for a site that did not have Polylang. The default language has no
	// name and no tagline here: it has those of Site.
	Languages map[string]LanguageSettings `json:"languages"`
	URLs      URLSettings                 `json:"urls"`
	// DefaultCategory is the slug, decoded, of the category that %category% takes for a post without one: "" if the
	// permalink structure of the posts has no such tag.
	DefaultCategory string `json:"defaultCategory"`
	// PageTemplates tells how the page templates of the old site are named in the theme of the site (5.4.2): the keys are
	// the page templates of WordPress (the values of _wp_page_template, such as "templates/full-width.php") and the values
	// the names in the theme. A page whose template is not a key gets the name that templateName makes of it, and a value of
	// "" leaves the template out.
	PageTemplates map[string]string `json:"pageTemplates"`
	// SEO tells which SEO plugin's postmeta the SEO settings of the entries are read from (6.10.5).
	SEO SEOSettings `json:"seo"`
	// Fields tells which field of the schema file each custom field of WordPress (a key of the postmeta) is imported as: by
	// the name of the post type in whiteroom, and then the key. A key that is not here is imported as the field of the same
	// name, if the type has one; a value of "" leaves the key out (6.10.5). The keys are those of the fields of the type: a
	// field in a group, or in a row of a list, is read from the key of the group or the list with _<name>, or
	// _<number>_<name>, after it, and the table is not asked about that key.
	Fields map[string]map[string]string `json:"fields"`
	Blocks BlockSettings                `json:"blocks"`
	// MailTags gives the addresses of the special mail tags that the recipients of the forms of Contact Form 7 have (6.10.1):
	// the keys are the names of the tags without the brackets, such as _site_admin_email, and the values the addresses. A
	// value of "" leaves the tag out of the addresses to notify.
	MailTags map[string]string `json:"mailTags"`
	// Menus gives the places where each menu of the old site is shown (6.10.1): the keys are the slugs, decoded, of the
	// nav_menu terms of the WXR. The theme of WordPress keeps the places, so the WXR does not have them.
	Menus map[string]MenuSettings `json:"menus"`
}

// LanguageSettings is a language of Polylang in the settings.
type LanguageSettings struct {
	// Code is the language code (6.4.5) that the language has in whiteroom.
	Code    string `json:"code"`
	Name    string `json:"name"`
	Tagline string `json:"tagline"`
}

// MenuSettings tells where a menu is shown, and in which language.
type MenuSettings struct {
	// Language is the slug of the language of Polylang that the menu is in, which is a key of Settings.Languages. It is "" for a
	// site that had no Polylang, and for a menu of the default language.
	Language string `json:"language,omitempty"`
	// Locations are the names of the places that the theme of the site defines (5.4.2), such as "header". The menu is
	// made once for each, and it is shown nowhere if there is none.
	Locations []string `json:"locations"`
}

// SEOSettings tells which SEO plugin the old site used.
type SEOSettings struct {
	// Plugin is yoast, rankmath, seopress, tsf, ssp or aioseo, or "" if the SEO settings of the entries are not imported.
	// Only the postmeta of this plugin are read: a site that changed its plugin keeps those of the old one, which are stale.
	Plugin string `json:"plugin"`
}

// SiteSettings are the general settings of the site, in its language.
type SiteSettings struct {
	Name         string `json:"name"`
	Tagline      string `json:"tagline"`
	URL          string `json:"url"`
	Language     string `json:"language"` // the default language of Polylang, for a site that had it
	TimeZone     string `json:"timeZone"`
	PostsPerPage int    `json:"postsPerPage"`
	NoIndex      bool   `json:"noindex"`
	// The pages and the attachments are given by their IDs in WordPress.
	FrontPage int64 `json:"frontPage"`
	PostsPage int64 `json:"postsPage"`
	Logo      int64 `json:"logo"`
	Icon      int64 `json:"icon"`
	// AllowHTML is the site setting allowHtml (6.6.8): if it is false, custom HTML becomes a legacy block.
	AllowHTML bool `json:"allowHtml"`
	// PrefixDefaultLanguage is the site setting prefixDefaultLanguage (6.6.8): true if the old site had the language code in the
	// URLs of its default language too.
	PrefixDefaultLanguage bool `json:"prefixDefaultLanguage"`
}

// URLSettings are the URL rules of the schema file (6.6.8) by the names in whiteroom. An empty rule is the default one.
type URLSettings struct {
	Post       string              `json:"post"`
	Page       string              `json:"page"`
	Author     string              `json:"author"`
	Taxonomies map[string]string   `json:"taxonomies"`
	Types      map[string]TypeURLs `json:"types"` // the custom types
}

type TypeURLs struct {
	URL     string `json:"url"`
	Archive string `json:"archive"`
}

// BlockSettings tells how the blocks of the old site are named in the theme of the site (6.10.5): the keys are the names
// in WordPress and the values the names in the theme. A name that is not a key is kept as it is, and a value of "" leaves
// it out: a preset or a block style is not imported, and an inline element keeps only its text.
type BlockSettings struct {
	Presets PresetSettings `json:"presets"`
	// Variants maps the block styles (the name after is-style-).
	Variants map[string]string `json:"variants"`
	// Marks maps the classes of the inline elements (mark and span) to the highlight variants.
	Marks map[string]string `json:"marks"`
	// ImageSizes maps the sizes of images.
	ImageSizes map[string]string `json:"imageSizes"`
}

// PresetSettings maps the slugs of the presets of the theme of WordPress, by kind.
type PresetSettings struct {
	Color      map[string]string `json:"color"`
	Gradient   map[string]string `json:"gradient"`
	FontSize   map[string]string `json:"fontSize"`
	FontFamily map[string]string `json:"fontFamily"`
	Spacing    map[string]string `json:"spacing"`
}

// emptyBlockSettings returns BlockSettings with empty maps, as ProposeSettings writes them and ReadSettings reads them.
func emptyBlockSettings() BlockSettings {
	return BlockSettings{
		Presets: PresetSettings{
			Color: map[string]string{}, Gradient: map[string]string{}, FontSize: map[string]string{},
			FontFamily: map[string]string{}, Spacing: map[string]string{},
		},
		Variants: map[string]string{}, Marks: map[string]string{}, ImageSizes: map[string]string{},
	}
}

// WriteJSON writes the settings as JSON with every key, also those with no value, so that the file shows what can be
// corrected. The keys of the maps are in order, and a line break ends the file.
func (s *Settings) WriteJSON(w io.Writer) error {
	b, err := json.Marshal(s, jsontext.WithIndent("  "), json.Deterministic(true))
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}

// SettingsKeys returns the keys of the settings file, in the order that WriteJSON writes them.
func SettingsKeys() []string {
	t := reflect.TypeFor[Settings]()
	keys := make([]string, 0, t.NumField())
	for f := range t.Fields() {
		if name, _, _ := strings.Cut(f.Tag.Get("json"), ","); name != "" {
			keys = append(keys, name)
		}
	}
	return keys
}

// ReadSettings reads data, a file of settings that is called name in the errors. The keys that are not there have no
// value. The error is content.Errors, each at the file, the line and the column of the problem, with its JSON Pointer.
func ReadSettings(name string, data []byte) (*Settings, error) {
	nulls, syn := scanJSON(data)
	var s Settings
	var sem *json.SemanticError
	if syn == nil {
		err := json.Unmarshal(data, &s, json.RejectUnknownMembers(true))
		if err != nil && !errors.As(err, &sem) && !errors.As(err, &syn) {
			return nil, content.Errors{{Msg: err.Error(), File: name}}
		}
	}
	if syn != nil {
		// A file that is not JSON has nothing else to report yet.
		line, column := offsetPlace(data, syn.ByteOffset)
		return nil, content.Errors{{Path: string(syn.JSONPointer), Msg: syntaxText(syn.Err), File: name, Line: line, Column: column}}
	}
	var errs content.Errors
	for _, p := range nulls {
		errs = append(errs, &content.Error{Path: p, Msg: "null is not allowed; omit the key"})
	}
	if sem != nil {
		errs = append(errs, &content.Error{Path: string(sem.JSONPointer), Msg: semanticText(sem)})
	}
	if len(errs) == 0 {
		return &s, nil
	}
	located := content.LocateErrors(errs, content.SiteFile{Name: name, Data: data})
	slices.SortStableFunc(located, func(a, b *content.Error) int {
		return cmp.Or(cmp.Compare(a.Line, b.Line), cmp.Compare(a.Column, b.Column))
	})
	return nil, located
}

// scanJSON reads all of data as JSON. It returns the JSON Pointers of the nulls in it, or the first syntax error.
func scanJSON(data []byte) (nulls []string, syn *jsontext.SyntacticError) {
	// Not bytes.NewReader: jsontext then garbles member names in the pointers.
	dec := jsontext.NewDecoder(bytes.NewBuffer(data))
	syntax := func(err error) *jsontext.SyntacticError {
		var syn *jsontext.SyntacticError
		if errors.As(err, &syn) {
			return syn
		}
		return &jsontext.SyntacticError{ByteOffset: int64(len(data)), Err: err}
	}
	for {
		tok, err := dec.ReadToken()
		if err != nil {
			return nil, syntax(err)
		}
		if tok.Kind() == jsontext.KindNull {
			nulls = append(nulls, string(dec.StackPointer()))
		}
		if dec.StackDepth() == 0 {
			break
		}
	}
	// The decoder accepts a stream of values, so reject anything after the first.
	end := int(dec.InputOffset())
	if _, err := dec.ReadToken(); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, syntax(err)
		}
		next := len(data) - len(bytes.TrimLeft(data[end:], " \t\n\r"))
		return nil, &jsontext.SyntacticError{ByteOffset: int64(next), Err: errors.New("unexpected data after value")}
	}
	return nulls, nil
}

func syntaxText(err error) string {
	switch {
	case errors.Is(err, jsontext.ErrDuplicateName):
		return "duplicate key"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "unexpected end of JSON input"
	}
	return err.Error()
}

func semanticText(err *json.SemanticError) string {
	switch {
	case errors.Is(err.Err, json.ErrUnknownName):
		return "unknown key"
	case errors.Is(err.Err, strconv.ErrSyntax):
		return "must be an integer"
	case errors.Is(err.Err, strconv.ErrRange):
		return "out of range"
	}
	return fmt.Sprintf("expected %s, got %s", goKindName(err.GoType), jsonKindName(err.JSONKind))
}

// offsetPlace returns the line and the column, which count from 1 and in characters, of the byte at off in data.
func offsetPlace(data []byte, off int64) (line, column int) {
	off = min(max(off, 0), int64(len(data)))
	line, column = 1, 1
	for _, r := range string(data[:off]) {
		if r == '\n' {
			line, column = line+1, 1
		} else {
			column++
		}
	}
	return line, column
}

func goKindName(t reflect.Type) string {
	if t == nil {
		return "a value"
	}
	switch k := t.Kind(); {
	case k == reflect.String:
		return "string"
	case k == reflect.Bool:
		return "boolean"
	case k >= reflect.Int && k <= reflect.Int64:
		return "number"
	case k == reflect.Struct || k == reflect.Map:
		return "object"
	}
	return "a value"
}

func jsonKindName(k jsontext.Kind) string {
	switch k {
	case jsontext.KindNull:
		return "null"
	case jsontext.KindFalse, jsontext.KindTrue:
		return "boolean"
	case jsontext.KindString:
		return "string"
	case jsontext.KindNumber:
		return "number"
	case jsontext.KindBeginObject:
		return "object"
	case jsontext.KindBeginArray:
		return "array"
	case jsontext.KindInvalid, jsontext.KindEndObject, jsontext.KindEndArray:
	}
	return "a value"
}
