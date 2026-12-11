package content

import (
	"slices"
	"strings"
)

// SiteFile is a file of a site, such as a file of the site settings or a JSON document ("entries/<ID>.json"). Name is
// its name in errors, such as "site/schema.yaml".
type SiteFile struct {
	Name string
	Data []byte
}

var documentDirs = map[RefKind]string{
	RefEntry:    "entries",
	RefTerm:     "terms",
	RefMedia:    "media",
	RefAuthor:   "authors",
	RefMenu:     "menus",
	RefForm:     "forms",
	RefRedirect: "redirects",
}

// DocumentDir returns the directory of the documents of kind in a site directory (4.3), such as "entries", which also
// names them in errors, as in "entries/<ID>.json". Only the kinds of the entries, the terms, the media, the authors,
// the menus, the forms and the redirects have one: for the others, such as RefRevision, it returns "".
func DocumentDir(kind RefKind) string {
	return documentDirs[kind]
}

var documentKinds = []RefKind{RefEntry, RefTerm, RefMedia, RefAuthor, RefMenu, RefForm, RefRedirect}

// DocumentKinds returns the kinds of the documents of a site directory (4.3), each with its DocumentDir, in the order in
// which the build reads them and the import stores them.
func DocumentKinds() []RefKind {
	return slices.Clone(documentKinds)
}

// SettingsName and SchemaName are the names of the files of the site settings in a site directory, which also name them
// in errors. ThemeDir is the directory of the theme in a site directory, in which the problems of the theme are named,
// as in "theme/templates/list.html".
const (
	SettingsName = "site/settings.json"
	SchemaName   = "site/schema.yaml"
	ThemeDir     = "theme"
)

// DocumentName returns the name of the document of kind with id in a site directory, such as "entries/<ID>.json", which
// also names it in errors.
func DocumentName(kind RefKind, id string) string {
	return DocumentDir(kind) + "/" + id + ".json"
}

// RevisionName returns the name of the revision with id in a site directory, such as "revisions/<ID>.json".
func RevisionName(id string) string {
	return "revisions/" + id + ".json"
}

// ParseDocumentName is the inverse of DocumentName and RevisionName: it returns the kind (RefRevision for a revision)
// and the ID of the document that name names, and ok is false if name is not such a name.
func ParseDocumentName(name string) (kind RefKind, id string, ok bool) {
	dir, file, found := strings.Cut(name, "/")
	if !found {
		return "", "", false
	}
	id, found = strings.CutSuffix(file, ".json")
	if !found {
		return "", "", false
	}
	if dir == "revisions" {
		kind = RefRevision
	} else {
		for _, k := range documentKinds {
			if documentDirs[k] == dir {
				kind = k
				break
			}
		}
	}
	if kind == "" || CheckID(kind, id) != nil {
		return "", "", false
	}
	return kind, id, true
}

// LoadSite reads the site settings from settings, the settings document in JSON that the admin screen writes, and
// schema, the schema file in YAML that developers write, and validates them with lookup as Validate does. The error is
// Errors, each with the Name of its file and the line and the column of the problem; for a missing item, those of the
// item that would have it. If either file does not read, the errors are those of reading the two, settings first,
// without validation; otherwise, those of Validate, in its order. The site is nil with an error.
func LoadSite(settings, schema SiteFile, lookup func(kind RefKind, id string) (Ref, bool)) (*Site, error) {
	s := new(Site)
	settingsPositions, err := jsonPositions(settings.Data)
	if err == nil {
		err = s.UnmarshalSettings(settings.Data)
	}
	errs := locate(err, settings.Name, settingsPositions)
	schemaPositions, err := s.unmarshalSchema(schema.Data)
	errs = append(errs, locate(err, schema.Name, schemaPositions)...)
	if len(errs) > 0 {
		return nil, errs
	}
	for _, e := range locate(s.Validate(lookup), "", nil) {
		file, positions := settings.Name, settingsPositions
		if inSchemaFile(e.Path) {
			file, positions = schema.Name, schemaPositions
		}
		errs = append(errs, locate(e, file, positions)...)
	}
	if len(errs) > 0 {
		return nil, errs
	}
	return s, nil
}

// inSchemaFile reports whether path, the JSON Pointer of an error of Validate, is in the schema file: whether its first
// key is one that decodeSchema reads, apart from schemaVersion.
func inSchemaFile(path string) bool {
	key, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	return key == "authorUrl" || key == "taxonomies" || key == "types"
}
