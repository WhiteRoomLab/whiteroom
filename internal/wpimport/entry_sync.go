package wpimport

import (
	"crypto/sha256"
	"encoding/json/jsontext"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
)

// syncKey is a field that has one value in every translation, of the entries of one type in one translation group.
type syncKey struct {
	group, typ, field string
}

// syncValue is the value that the first entry of a syncKey has: a hash of its JSON, and where it is.
type syncValue struct {
	sum      [sha256.Size]byte
	present  bool
	language string
	revID    string
}

// checkSynced compares the fields of entry, which is to be given, that have one value in every translation (translatable:
// false, 6.4.5) with those of the first entry of its translation group of the same type, and records those that differ.
// It keeps a hash of the first value of each field, not the values. The settings of the synchronization of Polylang are not in
// the WXR, so only these fields are compared.
func (c *entryConv) checkSynced(ei *entryItem, entry *content.Entry) {
	if _, ok := c.imp.entryLead[ei.it.ID]; !ok || ei.emptied {
		return
	}
	typ := c.site.Type(entry.Type)
	if typ == nil {
		return
	}
	for i := range typ.Fields {
		fd := &typ.Fields[i]
		if !fd.Synced {
			continue
		}
		value, present := ei.rev.Fields[fd.Name]
		now := syncValue{present: present, language: entry.Language, revID: ei.revID}
		if present {
			now.sum = sha256.Sum256(canonicalJSON(value))
		}
		key := syncKey{group: entry.TranslationGroup, typ: entry.Type, field: fd.Name}
		first, seen := c.synced[key]
		if !seen {
			if c.synced == nil {
				c.synced = make(map[syncKey]syncValue)
			}
			c.synced[key] = now
			continue
		}
		if first.present != now.present || first.sum != now.sum {
			c.revisionNote(Review, ei, fieldUnit+pointerEscaper.Replace(fd.Name),
				"the value differs from that of the translation in %s, revisions/%s.json; a field with translatable: false has one value in every translation",
				first.language, first.revID)
		}
	}
}

// canonicalJSON returns v as JSON in which the order of the keys of objects and the way that numbers are written do not matter.
func canonicalJSON(v jsontext.Value) []byte {
	c := v.Clone()
	if c.Canonicalize() != nil {
		return v
	}
	return c
}
