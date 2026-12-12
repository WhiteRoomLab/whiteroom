package wpimport

import (
	"errors"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
)

// PlanEntries is the part of the plan (6.10.5) that is for the entries: it gives the ID of an entry to each item of a type
// that is imported (post, page, and the custom types of defs, the schema file as UnmarshalSchema reads it, or nil) that is
// not in the trash nor an automatic draft, and records it with the type and the language, as AddRef does. The language is the
// language code of the language of Polylang that the item is in, which the settings s give (Languages), or the language of the
// settings if it is in none. An item of a language that has no good code in s, or that is over the limit of languages, is not
// planned: Import.unplanned has it, for Entries to record. It also finds the translation group of Polylang of each item
// (6.10.5): the items that are planned and are in one group are one translation group of the site. It adds nothing to the
// report. Call it before Site, which finds the front page among the records. Entries reads the type and the language of each
// entry from the records.
func (imp *Import) PlanEntries(s *Settings, defs *content.Site) error {
	if s == nil {
		return errors.New("the settings are needed to plan the entries")
	}
	imp.unplanned = make(map[int64]string)
	m := imp.index().polylang()
	planned := make(map[int64]struct{})
	for i := range imp.WXR.Items {
		it := &imp.WXR.Items[i]
		name := typeName(it.Type, defs)
		if name == "" || discardedStatus(it.Status) != "" {
			continue
		}
		language := s.Site.Language
		if slug := m.ItemLanguage(it); slug != "" {
			code := s.Languages[slug].Code
			if m.Dropped(slug) || code == "" || content.CheckLanguage(code) != nil {
				imp.unplanned[it.ID] = slug
				continue
			}
			language = code
		}
		id, err := imp.IDs.Assign(PostObject(it), content.RefEntry)
		if err != nil {
			return err
		}
		imp.AddRef(content.RefEntry, id, content.Ref{Type: name, Language: language})
		planned[it.ID] = struct{}{}
	}
	imp.planEntryGroups(planned)
	return nil
}

// PlanMedia is the part of the plan (6.10.5) that is for the media: it gives the ID of a medium to each attachment that
// is imported, and records it with the kind that the name of its file tells, as AddRef does. Call it before Site, which
// finds the logo and the icon among the records. The kind is a guess: the conversion of the media corrects it from the
// content of the file, and drops from the table what it cannot import.
func (imp *Import) PlanMedia() error {
	for i := range imp.WXR.Items {
		it := &imp.WXR.Items[i]
		if !importsAttachment(it) {
			continue
		}
		id, err := imp.IDs.Assign(PostObject(it), content.RefMedia)
		if err != nil {
			return err
		}
		imp.AddRef(content.RefMedia, id, content.Ref{Type: guessMediaKind(attachedName(it))})
	}
	return nil
}
