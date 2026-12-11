package wpimport

import (
	"cmp"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/phpserialize"
	"github.com/WhiteRoomLab/whiteroom/internal/wxr"
)

const (
	menuTaxonomy = "nav_menu"
	menuItemType = "nav_menu_item"
)

// menuKey is the key of the menu t in Settings.Menus: its slug, decoded.
func menuKey(t *wxr.Term) string {
	if s, err := wxr.DecodeSlug(t.Slug); err == nil {
		return s
	}
	return t.Slug
}

// menuTerms returns the menus of the WXR, the terms of the taxonomy nav_menu, in its order. Of two that have the same key,
// only the first is one.
func (imp *Import) menuTerms() []*wxr.Term {
	var terms []*wxr.Term
	seen := make(map[string]bool)
	for i := range imp.WXR.Terms {
		t := &imp.WXR.Terms[i]
		if t.Taxonomy != menuTaxonomy || seen[menuKey(t)] {
			continue
		}
		seen[menuKey(t)] = true
		terms = append(terms, t)
	}
	return terms
}

// menuMembers returns the items of the type nav_menu_item by the slug, as written, of each menu that they are in, in the
// order of the WXR.
func (imp *Import) menuMembers() map[string][]*wxr.Item {
	members := make(map[string][]*wxr.Item)
	for i := range imp.WXR.Items {
		it := &imp.WXR.Items[i]
		if it.Type != menuItemType {
			continue
		}
		slugs := make(map[string]bool)
		for _, ref := range it.Terms {
			if ref.Taxonomy == menuTaxonomy && !slugs[ref.Slug] {
				slugs[ref.Slug] = true
				members[ref.Slug] = append(members[ref.Slug], it)
			}
		}
	}
	return members
}

// Menus makes the menus (6.6.4) of the nav_menu terms of the WXR and of their items (the items of the type nav_menu_item),
// in the language that Settings.Menus gives each (the default language of site if it gives none, and for a site that had no
// Polylang), in the order of the terms (6.10.1): one menu for each of the locations that s gives the menu in Settings.Menus (s
// may be nil), copies of one another with the IDs of their own, or one with no location if it gives none. The copies are in the order of the names of the locations, and the first has the ID of the term, as Assign
// gives it, so the order that Settings gives the locations in changes no ID.
//
// The items are those that are published, in the order of wp:menu_order and then of the post ID, nested by their parents.
// An item that is not imported takes its child items with its place; the items that make a cycle, or nest deeper than a menu
// may, or are more than a menu may have, are left out. The items of Polylang's language switcher (a custom link to
// #pll_switcher) are left out too, and recorded once for each menu. What it leaves out or changes is recorded in the report. The
// entries and the terms that the items link to are those that were imported, so call Menus once, after Entries, which
// decides the entries that are imported, and after Terms. The error is for what should not happen, such as a default language
// that is not a language code.
func (imp *Import) Menus(site *content.Site, s *Settings) ([]content.Menu, error) {
	if site == nil {
		return nil, errors.New("the settings of the site are needed to make menus")
	}
	if err := content.CheckLanguage(site.DefaultLanguage); err != nil {
		return nil, fmt.Errorf("the default language of the site: %w", err)
	}
	if imp.WXR == nil {
		return nil, errors.New("the WXR is needed to make menus")
	}
	terms := imp.menuTerms()
	members := imp.menuMembers()
	imp.reportStrayMenuItems(terms, members)
	var menus []content.Menu
	for _, t := range terms {
		made, err := imp.menu(site, s, t, members[t.Slug])
		if err != nil {
			return nil, err
		}
		menus = append(menus, made...)
	}
	return menus, nil
}

// reportStrayMenuItems records the items of the type nav_menu_item that are in no menu of the WXR.
func (imp *Import) reportStrayMenuItems(terms []*wxr.Term, members map[string][]*wxr.Item) {
	inMenu := make(map[int64]bool)
	for _, t := range terms {
		for _, it := range members[t.Slug] {
			inMenu[it.ID] = true
		}
	}
	for i := range imp.WXR.Items {
		it := &imp.WXR.Items[i]
		if it.Type != menuItemType || inMenu[it.ID] {
			continue
		}
		why := discardedStatus(it.Status)
		if why == "" {
			why = "it is in no menu of the WXR"
		}
		imp.Report.Add(Note{Kind: Skipped, Source: ItemSource(imp.File, it), Message: "the menu item is not imported: " + why})
	}
}

// menu makes the menus of the term t, whose items are members, one for each location.
func (imp *Import) menu(site *content.Site, s *Settings, t *wxr.Term, members []*wxr.Item) ([]content.Menu, error) {
	key := menuKey(t)
	first, err := imp.IDs.Assign(TermObject(t), content.RefMenu)
	if err != nil {
		return nil, err
	}
	src := TermSource(imp.File, t)
	note := func(kind Kind, pointer, format string, args ...any) {
		imp.Report.Add(Note{Kind: kind, Source: src, Message: noAt(fmt.Sprintf(format, args...)), Target: documentTarget(content.RefMenu, first, pointer)})
	}
	drop := func(reason string) {
		imp.IDs.Drop(TermObject(t))
		imp.DropRef(first)
		imp.Report.Add(Note{Kind: Skipped, Source: src, Message: noAt("the menu is not imported: " + reason)})
	}

	title, replaced := oneLine(decodeRefs(t.Name))
	title = strings.TrimSpace(content.NormalizeLine(title))
	switch {
	case len(title) > content.MaxTextBytes:
		drop(fmt.Sprintf("its name is too long: %d bytes (max %d)", len(title), content.MaxTextBytes))
		return nil, nil
	case title == "":
		title = cmp.Or(key, "menu")
		note(Changed, "/title", "the name is empty; it is the slug %q here", title)
	case replaced:
		note(Changed, "/title", "line breaks and tabs in the name are spaces here")
	}

	lang := site.DefaultLanguage
	if s != nil {
		if slug := s.Menus[key].Language; slug != "" {
			code, ok := imp.langCodes[slug]
			if !ok {
				drop(fmt.Sprintf("its language %s of Polylang is not imported", quotedText(slug)))
				return nil, nil
			}
			lang = code
		}
	}
	c := &menuConv{imp: imp, site: site, lang: lang, id: first}
	items := c.items(members)
	if c.switchers > 0 {
		note(Skipped, "", "the language switcher of Polylang, a link to %s, is not imported (%s of the menu): the theme switches the "+
			"language with the translations of the page (5.4.4)", pllSwitcher, count(c.switchers, "item"))
	}

	locations := []string{""}
	if s != nil {
		if given := s.Menus[key].Locations; len(given) > 0 {
			locations = slices.Sorted(slices.Values(given))
		}
	}
	var menus []content.Menu
	for i, location := range locations {
		id := first
		if i > 0 {
			id = imp.IDs.NewID(content.RefMenu, TermObject(t).key()+"\x00location\x00"+location)
		}
		m := content.Menu{ID: id, Title: title, Location: location, Language: lang, Items: cloneMenuItems(items)}
		m.Normalize()
		if err := m.Validate(site, imp.Ref); err != nil {
			// Nothing that the conversion makes should fail: this only guards the documents.
			if i == 0 {
				drop(errorText(err))
			} else {
				imp.DropRef(id)
				imp.Report.Add(Note{Kind: Skipped, Source: src, Message: noAt("the menu of the location " + strconv.Quote(location) + " is not imported: " + errorText(err))})
			}
			continue
		}
		imp.AddRef(content.RefMenu, id, content.Ref{Language: lang})
		menus = append(menus, m)
	}
	return menus, nil
}

func cloneMenuItems(items []content.MenuItem) []content.MenuItem {
	if items == nil {
		return nil
	}
	out := slices.Clone(items)
	for i := range out {
		out[i].Children = cloneMenuItems(out[i].Children)
	}
	return out
}

// menuNote is a note of the report about a menu item, which has its place in the document of the menu if the item is made.
type menuNote struct {
	kind Kind
	src  Source
	msg  string
	sub  string // "/label" if it is about the label
}

// menuNode is an item of the WXR that is being made into an item of the menu.
type menuNode struct {
	it     *wxr.Item
	src    Source
	parent int // the index of the parent item in the menu, or -1

	ok      bool // the item has what an item of a menu needs
	heading bool // it has no link
	// urlWhy tells why the address of a custom link is not used, which made it a heading: it is "" if the address was
	// empty or # alone.
	urlWhy string
	item   content.MenuItem
	attrs  string // the attributes that are not imported
	notes  []menuNote
	cut    string // why the item is left out of the tree, if it is

	kept    bool
	pointer string // in the document of the menu, if the item is kept
}

func (n *menuNode) note(kind Kind, src Source, sub, format string, args ...any) {
	n.notes = append(n.notes, menuNote{kind: kind, src: src, msg: fmt.Sprintf(format, args...), sub: sub})
}

// drop leaves the item out, and says why.
func (n *menuNode) drop(src Source, format string, args ...any) {
	n.ok = false
	n.note(Skipped, src, "", "the menu item is not imported: "+format, args...)
}

// menuLink is where an item goes: at most one of its fields is not empty.
type menuLink struct{ entry, term, href string }

func (l menuLink) any() bool { return l.entry != "" || l.term != "" || l.href != "" }

// menuConv makes the items of one menu.
type menuConv struct {
	imp  *Import
	site *content.Site
	lang string // of the menu
	id   string // of the first menu made of the term, which the notes of the report name
	// switchers is the number of the published items that are the language switcher of Polylang, which are not made.
	switchers int
}

// pllSwitcher is the address of the custom link that Polylang has for its language switcher in a menu.
const pllSwitcher = "#pll_switcher"

func findMeta(it *wxr.Item, key string) (wxr.Meta, bool) {
	for _, m := range it.Meta {
		if m.Key == key {
			return m, true
		}
	}
	return wxr.Meta{}, false
}

// metaID reads the postmeta key as an ID of 1 or more, and returns 0 if it is not one.
func metaID(it *wxr.Item, key string) (int64, wxr.Meta) {
	m, ok := findMeta(it, key)
	if !ok {
		return 0, m
	}
	v := strings.TrimSpace(m.Value)
	if v == "" || !isDigits(v) {
		return 0, m
	}
	id, err := strconv.ParseInt(v, 10, 64)
	if err != nil || id < 1 {
		return 0, m
	}
	return id, m
}

// items makes the items of the menu of members, the nav_menu_item items of the menu, which are in the order of the WXR.
func (c *menuConv) items(members []*wxr.Item) []content.MenuItem {
	sorted := slices.Clone(members)
	slices.SortStableFunc(sorted, func(a, b *wxr.Item) int {
		if a.MenuOrder != b.MenuOrder {
			if a.MenuOrder < b.MenuOrder {
				return -1
			}
			return 1
		}
		if a.ID < b.ID {
			return -1
		} else if a.ID > b.ID {
			return 1
		}
		return 0
	})
	nodes := make([]*menuNode, len(sorted))
	index := make(map[int64]int, len(sorted))
	for i, it := range sorted {
		nodes[i] = &menuNode{it: it, src: ItemSource(c.imp.File, it), parent: -1}
		if _, dup := index[it.ID]; !dup {
			index[it.ID] = i
		}
	}
	for _, n := range nodes {
		const key = "_menu_item_menu_item_parent"
		pid, m := metaID(n.it, key)
		if pid == 0 {
			continue
		}
		if j, ok := index[pid]; ok {
			n.parent = j
		} else {
			n.note(Changed, MetaSource(n.src, m), "", "the parent item %d is not in the menu; the item is at the top", pid)
		}
	}
	c.breakCycles(nodes)
	for _, n := range nodes {
		c.convert(n)
	}
	return c.assemble(nodes)
}

// breakCycles takes the parent from the item of each cycle of parents that comes last in the menu.
func (c *menuConv) breakCycles(nodes []*menuNode) {
	const (
		onPath = 1
		done   = 2
	)
	state := make([]uint8, len(nodes))
	for start := range nodes {
		if state[start] != 0 {
			continue
		}
		var path []int
		cur := start
		for cur >= 0 && state[cur] == 0 {
			state[cur] = onPath
			path = append(path, cur)
			cur = nodes[cur].parent
		}
		if cur >= 0 && state[cur] == onPath {
			cycle := path[slices.Index(path, cur):]
			last := slices.Max(cycle)
			n := nodes[last]
			n.parent = -1
			n.note(Changed, n.src, "", "the parents make a cycle; the item is at the top")
		}
		for _, i := range path {
			state[i] = done
		}
	}
}

// assemble nests the items that are made, applies the limits of a menu, and returns the items of its top level. It records
// what the notes of the items and the structure say.
func (c *menuConv) assemble(nodes []*menuNode) []content.MenuItem {
	children := make([][]int, len(nodes))
	var roots []int
	for i, n := range nodes {
		if n.parent < 0 {
			roots = append(roots, i)
		} else {
			children[n.parent] = append(children[n.parent], i)
		}
	}
	// pre is the order of the items in the tree of the WXR, as a list of the menu is read from top to bottom. Not recursive:
	// the parents in the WXR can nest as deep as it is long.
	pre := make([]int, 0, len(nodes))
	stack := slices.Clone(roots)
	slices.Reverse(stack)
	for len(stack) > 0 {
		i := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		pre = append(pre, i)
		for j := len(children[i]) - 1; j >= 0; j-- {
			stack = append(stack, children[i][j])
		}
	}

	// A heading is made only if an item below it is.
	sub := make([]bool, len(nodes))
	imported := make([]bool, len(nodes))
	for k := len(pre) - 1; k >= 0; k-- {
		i := pre[k]
		n := nodes[i]
		imported[i] = n.ok && (!n.heading || sub[i])
		if (imported[i] || sub[i]) && n.parent >= 0 {
			sub[n.parent] = true
		}
	}

	// The parent of an item that is made is the nearest of its ancestors that is made: the items below one that is not made
	// take its place.
	eff := make([]int, len(nodes))
	depth := make([]int, len(nodes))
	root := make([]int, len(nodes))
	lost := make(map[int]int)
	total := 0
	for _, i := range pre {
		n := nodes[i]
		switch p := n.parent; {
		case p < 0:
			eff[i] = -1
		case imported[p]:
			eff[i] = p
		default:
			eff[i] = eff[p]
		}
		if !imported[i] {
			continue
		}
		e := eff[i]
		if e >= 0 && !nodes[e].kept {
			root[i] = root[e]
			lost[root[i]]++
			continue
		}
		d := 1
		if e >= 0 {
			d = depth[e] + 1
		}
		switch {
		case d > content.MaxMenuDepth:
			n.cut = fmt.Sprintf("menu items are nested too deeply (max %d)", content.MaxMenuDepth)
		case total >= content.MaxMenuItems:
			n.cut = fmt.Sprintf("a menu has too many items (max %d)", content.MaxMenuItems)
		}
		if n.cut != "" {
			root[i] = i
			continue
		}
		depth[i] = d
		total++
		n.kept = true
	}
	for _, i := range pre {
		if n := nodes[i]; n.cut != "" {
			msg := n.cut + ": the menu item is not imported"
			if k := lost[i]; k > 0 {
				msg += fmt.Sprintf(", nor %s below it", count(k, "item"))
			}
			n.note(Skipped, n.src, "", "%s", msg)
		}
	}

	// The cuts can take every item from a heading.
	kids := make([]int, len(nodes))
	for k := len(pre) - 1; k >= 0; k-- {
		i := pre[k]
		n := nodes[i]
		if !n.kept {
			continue
		}
		if n.heading && kids[i] == 0 {
			n.kept = false
			n.note(Skipped, n.src, "", "the menu item is not imported: the items below it are left out")
			continue
		}
		if eff[i] >= 0 {
			kids[eff[i]]++
		}
	}

	nested := make([][]int, len(nodes))
	var top []int
	for _, i := range pre {
		if !nodes[i].kept {
			continue
		}
		if e := eff[i]; e < 0 {
			top = append(top, i)
		} else {
			nested[e] = append(nested[e], i)
		}
	}
	// A kept item is at most MaxMenuDepth deep.
	var build func(i int, pointer string) content.MenuItem
	build = func(i int, pointer string) content.MenuItem {
		n := nodes[i]
		n.pointer = pointer
		item := n.item
		for j, k := range nested[i] {
			item.Children = append(item.Children, build(k, pointer+"/children/"+strconv.Itoa(j)))
		}
		return item
	}
	var items []content.MenuItem
	for j, i := range top {
		items = append(items, build(i, "/items/"+strconv.Itoa(j)))
	}

	for _, i := range pre {
		c.report(nodes[i], sub[i])
	}
	return items
}

// report adds the notes about the item n to the report. below tells whether an item below it was made.
func (c *menuConv) report(n *menuNode, below bool) {
	notes := n.notes
	if n.ok && n.heading && n.urlWhy != "" {
		switch {
		case n.kept:
			notes = append(notes, menuNote{kind: Changed, src: n.src, msg: n.urlWhy + "; the item is a heading for the items below it"})
		case !below:
			notes = append(notes, menuNote{kind: Skipped, src: n.src, msg: n.urlWhy + ", and the item has no items below it, so it is not imported"})
		default:
			notes = append(notes, menuNote{kind: Skipped, src: n.src, msg: n.urlWhy})
		}
	}
	if n.kept && n.attrs != "" {
		notes = append(notes, menuNote{kind: Skipped, src: n.src,
			msg: "the attributes of the menu item are not imported: " + n.attrs + "; whiteroom menu items have none"})
	}
	for _, nt := range notes {
		e := Note{Kind: nt.kind, Source: nt.src, Message: noAt(nt.msg)}
		if n.kept {
			pointer := n.pointer
			if nt.sub != "" && n.item.Label != "" {
				pointer += nt.sub
			}
			e.Target = documentTarget(content.RefMenu, c.id, pointer)
		}
		c.imp.Report.Add(e)
	}
}

// convert makes the item of n, or leaves it out.
func (c *menuConv) convert(n *menuNode) {
	it := n.it
	if it.Status != "publish" {
		why := discardedStatus(it.Status)
		if why == "" {
			why = "its status is " + typeText(it.Status)
		}
		n.drop(n.src, "%s", why)
		return
	}
	typ, typeMeta := "", n.src
	if m, ok := findMeta(it, "_menu_item_type"); ok {
		typ, typeMeta = strings.TrimSpace(m.Value), MetaSource(n.src, m)
	}
	object, objectMeta := "", n.src
	if m, ok := findMeta(it, "_menu_item_object"); ok {
		object, objectMeta = strings.TrimSpace(m.Value), MetaSource(n.src, m)
	}
	if typ == "custom" {
		if m, ok := findMeta(it, "_menu_item_url"); ok && strings.TrimSpace(m.Value) == pllSwitcher {
			n.ok = false
			c.switchers++
			return
		}
	}
	label := c.label(n)

	var link menuLink
	switch typ {
	case "post_type":
		id, src := c.objectID(n)
		if id == 0 {
			return
		}
		to, why := c.entryOf(id)
		if why != "" {
			n.drop(src, "it links to %s", why)
			return
		}
		link.entry = to
	case "taxonomy":
		id, src := c.objectID(n)
		if id == 0 {
			return
		}
		to, why := c.termOf(object, id)
		if why != "" {
			n.drop(src, "it links to %s", why)
			return
		}
		link.term = to
	case "post_type_archive":
		name := typeName(object, c.site)
		if name == "" {
			n.drop(objectMeta, "it links to the list of the post type %s, which the site does not define", typeText(object))
			return
		}
		path, _ := c.site.ArchivePath(name, c.lang)
		if path == "" {
			n.drop(objectMeta, "the post type %s has no list: its archive is not set in the schema file", typeText(object))
			return
		}
		link.href = path
		if label == "" {
			label = cmp.Or(c.site.Type(name).Label, name)
		}
	case "custom":
		link = c.custom(n)
		if label == "" {
			n.drop(n.src, "it has no label")
			return
		}
	default:
		n.drop(typeMeta, "its type %s is not one that whiteroom knows", strconv.Quote(typ))
		return
	}
	n.ok = true
	n.heading = !link.any()
	n.item = content.MenuItem{Label: label, Entry: link.entry, Term: link.term, Href: link.href}
	if m, ok := findMeta(it, "_menu_item_target"); ok && !n.heading && strings.EqualFold(strings.TrimSpace(m.Value), "_blank") {
		n.item.NewTab = true
	}
	n.attrs = c.attributes(n)
}

// objectID reads the ID of what the item n links to. It leaves the item out, and returns 0, if there is none.
func (c *menuConv) objectID(n *menuNode) (int64, Source) {
	id, m := metaID(n.it, "_menu_item_object_id")
	if id == 0 {
		src := n.src
		if m.Key != "" {
			src = MetaSource(src, m)
		}
		n.drop(src, "it has no valid ID of what it links to")
		return 0, src
	}
	return id, MetaSource(n.src, m)
}

// entryOf returns the ID of the entry that the post id of WordPress became, or else why there is none.
func (c *menuConv) entryOf(id int64) (to, why string) {
	if c.imp.WXR.Post(id) == nil {
		return "", fmt.Sprintf("the item %d, which the WXR does not have", id)
	}
	if kind, to, ok := c.imp.IDs.Lookup(Object{Kind: ObjectPost, ID: id}); ok && kind == content.RefEntry {
		if _, ok := c.imp.Ref(kind, to); ok {
			return to, ""
		}
	}
	return "", fmt.Sprintf("the item %d, which is not imported as an entry", id)
}

// termOf returns the ID of the term of the taxonomy of WordPress with the ID id, or else why there is none. If the term has a
// copy in the language of the menu (Entries made them), that is the one.
func (c *menuConv) termOf(taxonomy string, id int64) (to, why string) {
	t := c.imp.WXR.Term(taxonomy, id)
	if t == nil {
		return "", fmt.Sprintf("the term %d of the taxonomy %s, which the WXR does not have", id, typeText(taxonomy))
	}
	if kind, to, ok := c.imp.IDs.Lookup(TermObject(t)); ok && kind == content.RefTerm {
		if _, ok := c.imp.Ref(kind, to); ok {
			if cp, ok := c.imp.copyIDs[termCopyKey{to, c.lang}]; ok {
				return cp, ""
			}
			return to, ""
		}
	}
	return "", fmt.Sprintf("the term %d of the taxonomy %s, which is not imported", id, typeText(taxonomy))
}

// label makes the label of n from its title: the text of it, in one line. It is "" if there is none.
func (c *menuConv) label(n *menuNode) string {
	if strings.TrimSpace(n.it.Title) == "" {
		return ""
	}
	text, lost, err := htmlText(n.it.Title)
	if err != nil {
		n.note(Skipped, n.src, "", "the label is not imported: it is too complex to read as HTML")
		return ""
	}
	text, replaced := oneLine(text)
	text = strings.TrimSpace(content.NormalizeLine(text))
	if len(text) > content.MaxTextBytes {
		n.note(Skipped, n.src, "", "the label is not imported: it is too long: %d bytes (max %d)", len(text), content.MaxTextBytes)
		return ""
	}
	if len(lost) > 0 && text != "" {
		n.note(Changed, n.src, "/label", "%s", lostMessage(lost))
	}
	if replaced {
		n.note(Changed, n.src, "/label", "line breaks and tabs in the label are spaces here")
	}
	return text
}

// custom finds where the custom link n goes (6.10.1), by the rule of the links of the bodies: an address with the scheme
// http or https, or a path that starts with "/" (also "//host/...", which has the scheme of the home), is looked for in the old
// site, which a path is resolved against the home of; the address of a page that was imported is that of its entry, another
// address of the old site is its path, and the others stay as they are (a root-relative path outside the path of the home is
// the address of the old site). Without a home, a path stays as written. The other addresses stay as they are. An address
// that whiteroom does not accept (such as a path with no / at its start and #top), and # alone, make the item a heading,
// which has no link.
func (c *menuConv) custom(n *menuNode) menuLink {
	var link menuLink
	m, has := findMeta(n.it, "_menu_item_url")
	src := n.src
	if has {
		src = MetaSource(src, m)
	}
	raw := content.NormalizeHref(m.Value)
	if raw == "" || raw == "#" {
		return link
	}
	href := raw
	home := c.imp.index().urlIndex().home
	if ref, err := url.Parse(raw); err == nil && ((ref.Scheme == "http" || ref.Scheme == "https") && ref.Host != "" ||
		ref.Scheme == "" && strings.HasPrefix(raw, "/") && home != nil) {
		base := home
		if base == nil {
			base = &url.URL{}
		}
		d := c.imp.bodyEnv().linkDest(raw, ref, base.ResolveReference(ref))
		if d.kind == content.RefEntry {
			if d.fragment != "" {
				n.note(Changed, src, "", "the anchor %q of the address is not imported: menu items have no anchor", d.fragment)
			}
			link.entry = d.id
			return link
		}
		if d.kind == content.RefMedia {
			n.note(Changed, src, "", "the address %q is that of a file that is imported as a medium, which a menu item cannot link to; "+
				"it stays an address of the old site", raw)
		}
		href = d.href
	}
	if err := content.CheckHref(href); err != nil {
		n.urlWhy = fmt.Sprintf("the address %q is not imported: %s", raw, err.Error())
		return link
	}
	link.href = href
	return link
}

// attributes lists the attributes of the item n that whiteroom menu items do not have, and that it has.
func (c *menuConv) attributes(n *menuNode) string {
	var parts []string
	if m, ok := findMeta(n.it, "_menu_item_classes"); ok {
		if classes := menuClasses(n.src, m); classes != "" {
			parts = append(parts, "CSS classes "+strconv.Quote(classes))
		}
	}
	if m, ok := findMeta(n.it, "_menu_item_xfn"); ok {
		if xfn := strings.TrimSpace(m.Value); xfn != "" {
			parts = append(parts, "XFN "+strconv.Quote(xfn))
		}
	}
	if strings.TrimSpace(n.it.Content) != "" {
		parts = append(parts, "a description")
	}
	if strings.TrimSpace(n.it.Excerpt) != "" {
		parts = append(parts, "a title attribute")
	}
	return strings.Join(parts, ", ")
}

// menuClasses returns the classes of the postmeta _menu_item_classes, which WordPress serializes as an array of strings:
// the strings that are not empty, with a space between.
func menuClasses(src Source, m wxr.Meta) string {
	v, err := Unserialize(nil, src, m)
	if err != nil || v.Kind != phpserialize.Array {
		if err != nil {
			return strings.TrimSpace(m.Value)
		}
		return strings.TrimSpace(v.Str)
	}
	var classes []string
	for _, e := range v.Array {
		if e.Value.Kind == phpserialize.String {
			if s := strings.TrimSpace(e.Value.Str); s != "" {
				classes = append(classes, s)
			}
		}
	}
	return strings.Join(classes, " ")
}
