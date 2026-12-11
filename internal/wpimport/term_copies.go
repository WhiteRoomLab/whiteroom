package wpimport

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/wxr"
)

// sharedTerm is a term of a taxonomy that Polylang does not translate, as Terms made it.
type sharedTerm struct {
	t    *wxr.Term
	term content.Term
}

// termCopyKey is a copy of a term, by the ID of the term and the language code of the copy.
type termCopyKey struct{ id, language string }

// sharedTaxonomy reports whether the taxonomy wp of WordPress is one that Polylang does not translate on this site (6.10.5): it
// is imported, is not category or post_tag, and none of its terms is in a translation group of terms. The terms of such a
// taxonomy belong to every language there, and whiteroom has one language for each term.
func (imp *Import) sharedTaxonomy(wp string) bool {
	m := imp.index().polylang()
	return len(m.langs) > 0 && wp != "category" && wp != "post_tag" && !m.translatedTax[wp]
}

// addShared records the term of it, which Terms made, if its taxonomy is one that Polylang does not translate.
func (imp *Import) addShared(it *termItem) {
	if !imp.sharedTaxonomy(it.t.Taxonomy) {
		return
	}
	if imp.shared == nil {
		imp.shared = make(map[string]sharedTerm)
	}
	imp.shared[it.id] = sharedTerm{t: it.t, term: it.term}
}

// termCopy returns the ID of the copy in the language of the term id of a taxonomy that Polylang does not translate, and makes
// it, with the copies of its ancestors, if it is not there. The copy has the name, the slug and the description of the term, the
// copy of its parent in the language for the parent, and the translation group of the term; its ID is made of the key of the
// term and the language. ok is false if the term is not one of such a taxonomy.
func (imp *Import) termCopy(id, language string) (string, bool) {
	orig, ok := imp.shared[id]
	if !ok || orig.term.Language == language {
		return "", false
	}
	// The chain of the terms that have no copy yet, from the term up; the copies are made from the top, so that each has the copy
	// of its parent.
	var chain []string
	for cur := id; cur != ""; {
		if _, done := imp.copyIDs[termCopyKey{cur, language}]; done {
			break
		}
		o, ok := imp.shared[cur]
		if !ok {
			break
		}
		chain = append(chain, cur)
		cur = o.term.Parent
	}
	for i := len(chain) - 1; i >= 0; i-- {
		o := imp.shared[chain[i]]
		cp := o.term
		cp.ID = imp.IDs.NewID(content.RefTerm, TermObject(o.t).key()+"\x00language\x00"+language)
		cp.Language = language
		cp.Parent = imp.copyIDs[termCopyKey{o.term.Parent, language}]
		if imp.copyIDs == nil {
			imp.copyIDs = make(map[termCopyKey]string)
			imp.copyLangs = make(map[string]map[string]int)
		}
		imp.copyIDs[termCopyKey{chain[i], language}] = cp.ID
		if imp.copyLangs[o.t.Taxonomy] == nil {
			imp.copyLangs[o.t.Taxonomy] = make(map[string]int)
		}
		imp.copyLangs[o.t.Taxonomy][language]++
		imp.copies = append(imp.copies, cp)
		imp.AddRef(content.RefTerm, cp.ID, content.Ref{Type: cp.Taxonomy, Language: language})
		imp.setPath(cp.ID, content.PathRef{Slug: cp.Slug, Parent: cp.Parent})
	}
	return imp.copyIDs[termCopyKey{id, language}], true
}

// TermCopies returns the terms that Entries made as copies, in the order of their IDs, and records, once for each taxonomy, how
// many terms were copied into which languages. Polylang translates only category, post_tag and the taxonomies that its settings
// name (6.10.5), so the terms of another taxonomy have no language and are shared by every language, while an entry of whiteroom
// has only terms of its own language (6.6.1): the terms in the default language stay as Terms made them, and each language in
// which an entry uses one has a copy of it, with copies of its ancestors as the parents. Nothing else is copied.
//
// Call it once, after Entries and before Menus and Redirects, and write what it returns with what Terms returned (Redirects takes
// them all in opts.Terms).
func (imp *Import) TermCopies() []content.Term {
	if len(imp.copies) == 0 {
		return nil
	}
	taxonomies := make([]string, 0, len(imp.copyLangs))
	for tax := range imp.copyLangs {
		taxonomies = append(taxonomies, tax)
	}
	slices.Sort(taxonomies)
	for _, tax := range taxonomies {
		var first *wxr.Term
		for i := range imp.WXR.Terms {
			if t := &imp.WXR.Terms[i]; t.Taxonomy == tax {
				first = t
				break
			}
		}
		per := imp.copyLangs[tax]
		var parts []string
		for _, lang := range slices.Sorted(maps.Keys(per)) {
			parts = append(parts, fmt.Sprintf("%s into %q", plural(per[lang], "term", "terms"), lang))
		}
		imp.Report.Add(Note{
			Kind: Review, Source: TermSource(imp.File, first),
			Message: noAt(fmt.Sprintf("the terms of the taxonomy %s are in no language of Polylang; those that entries use are copied into the languages of the entries: %s",
				typeText(tax), strings.Join(parts, ", "))),
		})
	}
	out := slices.Clone(imp.copies)
	slices.SortFunc(out, func(a, b content.Term) int { return strings.Compare(a.ID, b.ID) })
	return out
}
