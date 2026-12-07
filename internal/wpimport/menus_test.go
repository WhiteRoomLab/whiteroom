package wpimport

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/wxr"
)

// menuChannel has the menus main and footer, the category news (3), the tag blog (4), and a term of a taxonomy that the
// schema file does not define (5).
const menuChannel = `<wp:category><wp:term_id>3</wp:term_id><wp:category_nicename><![CDATA[news]]></wp:category_nicename>` +
	`<wp:category_parent><![CDATA[]]></wp:category_parent><wp:cat_name><![CDATA[News]]></wp:cat_name></wp:category>
<wp:tag><wp:term_id>4</wp:term_id><wp:tag_slug><![CDATA[blog]]></wp:tag_slug><wp:tag_name><![CDATA[Blog]]></wp:tag_name></wp:tag>
<wp:term><wp:term_id>5</wp:term_id><wp:term_taxonomy><![CDATA[product_cat]]></wp:term_taxonomy><wp:term_slug><![CDATA[shoes]]></wp:term_slug>` +
	`<wp:term_parent><![CDATA[]]></wp:term_parent><wp:term_name><![CDATA[Shoes]]></wp:term_name></wp:term>
<wp:term><wp:term_id>12</wp:term_id><wp:term_taxonomy><![CDATA[nav_menu]]></wp:term_taxonomy><wp:term_slug><![CDATA[main]]></wp:term_slug>` +
	`<wp:term_parent><![CDATA[]]></wp:term_parent><wp:term_name><![CDATA[Main &amp; Co]]></wp:term_name></wp:term>
<wp:term><wp:term_id>13</wp:term_id><wp:term_taxonomy><![CDATA[nav_menu]]></wp:term_taxonomy><wp:term_slug><![CDATA[footer]]></wp:term_slug>` +
	`<wp:term_parent><![CDATA[]]></wp:term_parent><wp:term_name><![CDATA[Footer]]></wp:term_name></wp:term>
`

// menuPages are the entries that the items of the menus link to: the pages 5 (published) and 7 (a draft), the post 6, the
// page 8, which is in the trash, the item 9 of the type works, the item 10 of a type that the site does not define, and
// the attachment 20.
func menuPages() []wxrEntry {
	return []wxrEntry{
		{id: 5, typ: "page", title: "About", name: "about", link: "https://example.com/about/"},
		{id: 6, title: "Post", name: "post-6", link: "https://example.com/2026/10/post-6/"},
		{id: 7, typ: "page", status: "draft", title: "Draft", name: "draft"},
		{id: 8, typ: "page", status: "trash", title: "Gone", name: "gone"},
		{id: 9, typ: "works", title: "Work", name: "work", link: "https://example.com/works/work/"},
		{id: 10, typ: "product", title: "Shoe", name: "shoe"},
		{id: 20, typ: "attachment", status: "inherit", title: "Photo", name: "photo", attachmentURL: "https://example.com/wp-content/uploads/2026/10/a.png"},
	}
}

// mi is the menu item id of the menu main, in the place order, with the parent parent if it is not 0. typ is the type of its
// target, object what _menu_item_object says, and target the ID of the post or the term in WordPress, if it is not 0.
func mi(id, order, parent int, title, typ, object string, target int, extra ...[2]string) wxrEntry {
	meta := [][2]string{{"_menu_item_type", typ}, {"_menu_item_object", object}}
	if target != 0 {
		meta = append(meta, [2]string{"_menu_item_object_id", strconv.Itoa(target)})
	}
	if parent != 0 {
		meta = append(meta, [2]string{"_menu_item_menu_item_parent", strconv.Itoa(parent)})
	}
	return wxrEntry{
		id: id, typ: menuItemType, title: title, name: strconv.Itoa(id), menuOrder: order,
		terms: []wxrTermRef{{domain: "nav_menu", nicename: "main", name: "Main"}},
		meta:  append(meta, extra...),
	}
}

// link is a custom link of the menu main to the address url.
func link(id, order, parent int, title, url string, extra ...[2]string) wxrEntry {
	return mi(id, order, parent, title, "custom", "custom", 0, append([][2]string{{"_menu_item_url", url}}, extra...)...)
}

func (x wxrEntry) inMenu(slug string) wxrEntry {
	x.terms = []wxrTermRef{{domain: "nav_menu", nicename: slug, name: slug}}
	return x
}

// menuRun is Menus run for the WXR of the items, in a site in Japanese in which the pages are entries.
type menuRun struct {
	imp   *Import
	site  *content.Site
	menus []content.Menu
	names map[string]string // the ID of an entry, a term and a medium -> what it is in WordPress, such as "entry 5"
	lines []string          // the entries of the report about the menus
}

func runMenus(t *testing.T, channel string, locations map[string][]string, items ...wxrEntry) *menuRun {
	t.Helper()
	return runMenusAt(t, "https://example.com", channel, locations, items...)
}

// runMenusAt is runMenus for a WXR whose channel has the link home, which is "" for none.
func runMenusAt(t *testing.T, home, channel string, locations map[string][]string, items ...wxrEntry) *menuRun {
	t.Helper()
	s := entrySettings()
	s.Menus = make(map[string]MenuSettings)
	for key, locs := range locations {
		s.Menus[key] = MenuSettings{Locations: locs}
	}
	in := strings.Replace(entriesWXR(menuChannel+channel, append(menuPages(), items...)...),
		"<link>https://example.com</link>", "<link>"+home+"</link>", 1)
	imp, site := planEntries(t, s, nil, in)
	if _, err := collectEntries(context.Background(), imp, s, site); err != nil {
		t.Fatalf("Entries = %v", err)
	}
	// The attachment is a medium, as Media makes it.
	if _, id, ok := imp.IDs.Lookup(Object{Kind: ObjectPost, ID: 20}); ok {
		imp.AddRef(content.RefMedia, id, content.Ref{Type: content.MediaImage})
	}
	menus, err := imp.Menus(site, s)
	if err != nil {
		t.Fatalf("Menus = %v", err)
	}
	r := &menuRun{imp: imp, site: site, menus: menus, names: make(map[string]string)}
	for i := range imp.WXR.Items {
		if _, id, ok := imp.IDs.Lookup(PostObject(&imp.WXR.Items[i])); ok {
			r.names[id] = fmt.Sprintf("%s %d", map[bool]string{true: "medium", false: "entry"}[imp.WXR.Items[i].Type == "attachment"], imp.WXR.Items[i].ID)
		}
	}
	for i := range imp.WXR.Terms {
		if _, id, ok := imp.IDs.Lookup(TermObject(&imp.WXR.Terms[i])); ok {
			r.names[id] = fmt.Sprintf("term %d", imp.WXR.Terms[i].ID)
		}
	}
	for _, m := range menus {
		if err := m.Validate(site, imp.Ref); err != nil {
			t.Errorf("the menu %s does not pass Validate: %v", m.ID, err)
		}
		b, err := m.MarshalJSON()
		if err != nil {
			t.Fatal(err)
		}
		var back content.Menu
		if err := back.UnmarshalJSON(b); err != nil || !reflect.DeepEqual(back, m) {
			t.Errorf("the menu %s reads back as %+v, %v; want %+v", m.ID, back, err, m)
		}
		if ref, ok := imp.Ref(content.RefMenu, m.ID); !ok || ref.Language != site.DefaultLanguage {
			t.Errorf("the reference of the menu %s is %+v, %v", m.ID, ref, ok)
		}
	}
	for _, e := range imp.Report.Entries() {
		isItem := e.Source.Record == recordItem && e.Source.Type == menuItemType
		isMenu := e.Source.Record == recordTerm && e.Source.Type == menuTaxonomy
		if !isItem && !isMenu {
			continue
		}
		line := fmt.Sprintf("%s: %d", e.Kind, e.Source.ID)
		if e.Source.Meta != "" {
			line += " [" + e.Source.Meta + "]"
		}
		line += ": " + e.Message
		if e.Target.Pointer != "" {
			line += " -> " + e.Target.Pointer
		}
		r.lines = append(r.lines, line)
		if strings.Contains(line, "@") {
			t.Errorf("the report has an email address: %s", line)
		}
		if e.Target.File != "" && !strings.HasPrefix(e.Target.File, "menus/mnu_") {
			t.Errorf("the entry %q is about %s, want a menu", e.Message, e.Target.File)
		}
	}
	return r
}

// menu returns the menu of the term with the ID in WordPress id that has the location.
func (r *menuRun) menu(t *testing.T, title, location string) content.Menu {
	t.Helper()
	for _, m := range r.menus {
		if m.Title == title && m.Location == location {
			return m
		}
	}
	t.Fatalf("no menu %q with the location %q in %d menus", title, location, len(r.menus))
	return content.Menu{}
}

// outline writes the items of the menu, one on a line, with two spaces for each level.
func (r *menuRun) outline(items []content.MenuItem) []string {
	var out []string
	var walk func(items []content.MenuItem, depth int)
	walk = func(items []content.MenuItem, depth int) {
		for _, it := range items {
			line := strings.Repeat("  ", depth) + strconv.Quote(it.Label)
			switch {
			case it.Entry != "":
				line += " -> " + r.names[it.Entry]
			case it.Term != "":
				line += " -> " + r.names[it.Term]
			case it.Href != "":
				line += " -> " + it.Href
			default:
				line += " (heading)"
			}
			if it.NewTab {
				line += " [new tab]"
			}
			out = append(out, line)
			walk(it.Children, depth+1)
		}
	}
	walk(items, 0)
	return out
}

func TestMenusOrderAndNesting(t *testing.T) {
	r := runMenus(t, "", nil,
		link(11, 2, 0, "B", "https://other.example/b/"),
		link(12, 1, 0, "A", "https://other.example/a/"),
		link(13, 1, 12, "A2", "https://other.example/a2/"),
		link(14, 5, 11, "Child of B", "https://other.example/cb/"),
		link(15, 4, 999, "Parent not in the WXR", "https://other.example/p/"),
		link(16, 6, 21, "Parent in another menu", "https://other.example/q/"),
		link(21, 1, 0, "Footer link", "https://other.example/f/").inMenu("footer"),
		link(17, 3, 11, "Second child of B", "https://other.example/cb2/"),
		link(18, 0, 17, "Grandchild, first by order", "https://other.example/gc/"),
	)
	if len(r.menus) != 2 {
		t.Fatalf("%d menus, want 2", len(r.menus))
	}
	main, footer := r.menu(t, "Main & Co", ""), r.menu(t, "Footer", "")
	sameStrings(t, "the items of main", r.outline(main.Items), []string{
		`"A" -> ` + "https://other.example/a/",
		`  "A2" -> https://other.example/a2/`,
		`"B" -> https://other.example/b/`,
		`  "Second child of B" -> https://other.example/cb2/`,
		`    "Grandchild, first by order" -> https://other.example/gc/`,
		`  "Child of B" -> https://other.example/cb/`,
		`"Parent not in the WXR" -> https://other.example/p/`,
		`"Parent in another menu" -> https://other.example/q/`,
	})
	sameStrings(t, "the items of footer", r.outline(footer.Items), []string{`"Footer link" -> https://other.example/f/`})
	sameSet(t, "the entries of the report", r.lines, []string{
		"changed: 15 [_menu_item_menu_item_parent]: the parent item 999 is not in the menu; the item is at the top -> /items/2",
		"changed: 16 [_menu_item_menu_item_parent]: the parent item 21 is not in the menu; the item is at the top -> /items/3",
	})
	if main.Language != "ja" || main.ID == footer.ID {
		t.Errorf("the menus are %+v and %+v", main, footer)
	}
}

func TestMenusCycles(t *testing.T) {
	r := runMenus(t, "", map[string][]string{"footer": nil},
		link(31, 1, 32, "One", "https://other.example/1/"),
		link(32, 2, 33, "Two", "https://other.example/2/"),
		link(33, 3, 31, "Three", "https://other.example/3/"),
		link(34, 4, 34, "Itself", "https://other.example/4/"),
		link(35, 5, 0, "Plain", "https://other.example/5/"),
	)
	sameStrings(t, "the items", r.outline(r.menu(t, "Main & Co", "").Items), []string{
		`"Three" -> https://other.example/3/`,
		`  "Two" -> https://other.example/2/`,
		`    "One" -> https://other.example/1/`,
		`"Itself" -> https://other.example/4/`,
		`"Plain" -> https://other.example/5/`,
	})
	sameSet(t, "the entries of the report", r.lines, []string{
		"changed: 33: the parents make a cycle; the item is at the top -> /items/0",
		"changed: 34: the parents make a cycle; the item is at the top -> /items/1",
	})
}

func TestMenusItemsThatAreNotImported(t *testing.T) {
	r := runMenus(t, "", nil,
		link(40, 1, 0, "Before", "https://other.example/before/"),
		mi(41, 2, 0, "Gone", "post_type", "page", 8),
		link(42, 3, 41, "Child 1", "https://other.example/c1/"),
		link(43, 4, 41, "Child 2", "https://other.example/c2/"),
		link(44, 5, 0, "After", "https://other.example/after/"),
		link(45, 6, 0, "Draft item", "https://other.example/d/").withStatus("draft"),
		link(46, 7, 45, "Child of a draft item", "https://other.example/dc/"),
		link(47, 8, 0, "Trashed item", "https://other.example/t/").withStatus("trash"),
		link(48, 9, 0, "Private item", "https://other.example/p/").withStatus("private"),
		wxrEntry{id: 49, typ: menuItemType, title: "Stray", meta: [][2]string{{"_menu_item_type", "custom"}}},
		wxrEntry{id: 50, typ: menuItemType, title: "Stray and trashed", status: "trash"},
		wxrEntry{id: 51, typ: menuItemType, title: "Of a menu that the WXR does not have", terms: []wxrTermRef{{domain: "nav_menu", nicename: "lost", name: "Lost"}}},
	)
	sameStrings(t, "the items", r.outline(r.menu(t, "Main & Co", "").Items), []string{
		`"Before" -> https://other.example/before/`,
		`"Child 1" -> https://other.example/c1/`,
		`"Child 2" -> https://other.example/c2/`,
		`"After" -> https://other.example/after/`,
		`"Child of a draft item" -> https://other.example/dc/`,
	})
	sameSet(t, "the entries of the report", r.lines, []string{
		"skipped: 41 [_menu_item_object_id]: the menu item is not imported: it links to the item 8, which is not imported as an entry",
		"skipped: 45: the menu item is not imported: its status is draft",
		"skipped: 47: the menu item is not imported: it is in the trash",
		"skipped: 48: the menu item is not imported: its status is private",
		"skipped: 49: the menu item is not imported: it is in no menu of the WXR",
		"skipped: 50: the menu item is not imported: it is in the trash",
		"skipped: 51: the menu item is not imported: it is in no menu of the WXR",
	})
}

func TestMenusTargets(t *testing.T) {
	r := runMenus(t, "", nil,
		mi(101, 1, 0, "About us", "post_type", "page", 5),
		mi(102, 2, 0, "", "post_type", "post", 6),
		mi(103, 3, 0, "Draft", "post_type", "page", 7),
		mi(104, 4, 0, "Gone", "post_type", "page", 8),
		mi(105, 5, 0, "Work", "post_type", "works", 9),
		mi(106, 6, 0, "Shoe", "post_type", "product", 10),
		mi(107, 7, 0, "Not in the WXR", "post_type", "page", 99),
		mi(108, 8, 0, "A file", "post_type", "attachment", 20),
		mi(109, 9, 0, "", "post_type", "page", 0),
		mi(110, 10, 0, "News", "taxonomy", "category", 3),
		mi(111, 11, 0, "", "taxonomy", "post_tag", 4),
		mi(112, 12, 0, "Shoes", "taxonomy", "product_cat", 5),
		mi(113, 13, 0, "No such term", "taxonomy", "category", 77),
		mi(114, 14, 0, "", "post_type_archive", "works", 0),
		mi(115, 15, 0, "All works", "post_type_archive", "works", 0),
		mi(116, 16, 0, "Posts", "post_type_archive", "post", 0),
		mi(117, 17, 0, "Shoes", "post_type_archive", "product", 0),
		mi(118, 18, 0, "Strange", "mystery", "x", 0),
		mi(119, 19, 0, "No type", "", "", 0),
	)
	sameStrings(t, "the items", r.outline(r.menu(t, "Main & Co", "").Items), []string{
		`"About us" -> entry 5`,
		`"" -> entry 6`,
		`"Draft" -> entry 7`,
		`"Work" -> entry 9`,
		`"News" -> term 3`,
		`"" -> term 4`,
		`"Works" -> /works/`,
		`"All works" -> /works/`,
	})
	sameSet(t, "the entries of the report", r.lines, []string{
		"skipped: 104 [_menu_item_object_id]: the menu item is not imported: it links to the item 8, which is not imported as an entry",
		"skipped: 106 [_menu_item_object_id]: the menu item is not imported: it links to the item 10, which is not imported as an entry",
		"skipped: 107 [_menu_item_object_id]: the menu item is not imported: it links to the item 99, which the WXR does not have",
		"skipped: 108 [_menu_item_object_id]: the menu item is not imported: it links to the item 20, which is not imported as an entry",
		"skipped: 109: the menu item is not imported: it has no valid ID of what it links to",
		"skipped: 112 [_menu_item_object_id]: the menu item is not imported: it links to the term 5 of the taxonomy product_cat, which is not imported",
		"skipped: 113 [_menu_item_object_id]: the menu item is not imported: it links to the term 77 of the taxonomy category, which the WXR does not have",
		"skipped: 116 [_menu_item_object]: the menu item is not imported: the post type post has no list: its archive is not set in the schema file",
		"skipped: 117 [_menu_item_object]: the menu item is not imported: it links to the list of the post type product, which the site does not define",
		`skipped: 118 [_menu_item_type]: the menu item is not imported: its type "mystery" is not one that whiteroom knows`,
		`skipped: 119 [_menu_item_type]: the menu item is not imported: its type "" is not one that whiteroom knows`,
	})
}

// TestMenusEntryDroppedByEntries checks an item that PlanEntries plans and Entries drops, as it does for an item whose dates
// cannot be read: it is no entry, so the menu items to it are not imported, and the address of its page is a path.
func TestMenusEntryDroppedByEntries(t *testing.T) {
	undated := wxrEntry{
		id: 30, typ: "page", title: "Undated", name: "undated", link: "https://example.com/undated/",
		date: zeroDate, dateGMT: zeroDate, modified: zeroDate, modifiedGMT: zeroDate,
	}
	r := runMenus(t, "", nil,
		undated,
		mi(31, 1, 0, "Undated", "post_type", "page", 30),
		link(32, 2, 0, "Address of the undated page", "https://example.com/undated/"),
		mi(33, 3, 0, "About", "post_type", "page", 5),
	)
	if kind, id, ok := r.imp.IDs.Lookup(Object{Kind: ObjectPost, ID: 30}); ok {
		t.Fatalf("the item 30 is in the table as %s %s: Entries should have dropped it", kind, id)
	}
	sameStrings(t, "the items", r.outline(r.menu(t, "Main & Co", "").Items), []string{
		`"Address of the undated page" -> /undated/`,
		`"About" -> entry 5`,
	})
	sameSet(t, "the entries of the report", r.lines, []string{
		"skipped: 31 [_menu_item_object_id]: the menu item is not imported: it links to the item 30, which is not imported as an entry",
	})
}

func TestMenusCustomLinks(t *testing.T) {
	r := runMenus(t, "", nil,
		link(201, 1, 0, "Old address of a page", "https://example.com/about/"),
		link(202, 2, 0, "With an anchor", "https://example.com/about/#team"),
		link(203, 3, 0, "Plain address", "https://example.com/?p=6"),
		link(204, 4, 0, "A list", "https://example.com/products/?cat=3#x"),
		link(205, 5, 0, "Not imported", "https://example.com/not-there/"),
		link(206, 6, 0, "Another site", "https://other.example/x?y=1#z"),
		link(207, 7, 0, "Mail", "mailto:info@example.jp"),
		link(208, 8, 0, "Phone", "tel:+81-3-0000-0000"),
		link(209, 9, 0, "A file", "https://example.com/wp-content/uploads/2026/10/a.png"),
		link(210, 10, 0, "A path", "/about/"),
		link(214, 14, 0, "A path of no page", "/no-such/?a=1#b"),
		link(215, 15, 0, "Same scheme", "//evil.example/x"),
		link(211, 11, 0, "Spaces", "  https://other.example/s \t"),
		link(212, 12, 0, "Draft page", "https://example.com/draft"),
		link(213, 13, 0, "Trashed page", "https://example.com/gone/"),
	)
	sameStrings(t, "the items", r.outline(r.menu(t, "Main & Co", "").Items), []string{
		`"Old address of a page" -> entry 5`,
		`"With an anchor" -> entry 5`,
		`"Plain address" -> entry 6`,
		`"A list" -> /products/?cat=3#x`,
		`"Not imported" -> /not-there/`,
		`"Another site" -> https://other.example/x?y=1#z`,
		`"Mail" -> mailto:info@example.jp`,
		`"Phone" -> tel:+81-3-0000-0000`,
		`"A file" -> /wp-content/uploads/2026/10/a.png`,
		`"A path" -> entry 5`,
		`"Spaces" -> https://other.example/s`,
		`"Draft page" -> /draft`,
		`"Trashed page" -> /gone/`,
		`"A path of no page" -> /no-such/?a=1#b`,
		`"Same scheme" -> https://evil.example/x`,
	})
	sameSet(t, "the entries of the report", r.lines, []string{
		`changed: 202 [_menu_item_url]: the anchor "team" of the address is not imported: menu items have no anchor -> /items/1`,
		`changed: 209 [_menu_item_url]: the address "https://example.com/wp-content/uploads/2026/10/a.png" is that of a file that is imported as a medium, ` +
			`which a menu item cannot link to; it stays an address of the old site -> /items/8`,
	})
}

// TestMenusRootRelativeLinks checks the paths that start with /, which are resolved against the home of the old site as in the
// bodies: a home in a directory, and no home.
func TestMenusRootRelativeLinks(t *testing.T) {
	pages := func(home string) []wxrEntry {
		return []wxrEntry{
			link(41, 1, 0, "Under the home", "/blog/about/"),
			link(42, 2, 0, "Outside the home", "/other/"),
			link(43, 3, 0, "Home itself", "/blog/"),
			link(44, 4, 0, "Relative", "about/"),
			link(45, 5, 0, "Scheme only", "//cdn.example/x"),
		}
	}
	t.Run("home in a directory", func(t *testing.T) {
		about := wxrEntry{id: 40, typ: "page", title: "About", name: "about", link: "https://example.com/blog/about/"}
		r := runMenusAt(t, "https://example.com/blog", "", nil, append([]wxrEntry{about}, pages("")...)...)
		sameStrings(t, "the items", r.outline(r.menu(t, "Main & Co", "").Items), []string{
			`"Under the home" -> entry 40`,
			`"Outside the home" -> https://example.com/other/`,
			`"Home itself" -> /`,
			`"Scheme only" -> https://cdn.example/x`,
		})
	})
	t.Run("no home", func(t *testing.T) {
		r := runMenusAt(t, "", "", nil, pages("")...)
		sameStrings(t, "the items", r.outline(r.menu(t, "Main & Co", "").Items), []string{
			`"Under the home" -> /blog/about/`,
			`"Outside the home" -> /other/`,
			`"Home itself" -> /blog/`,
		})
	})
}

func TestMenusHeadings(t *testing.T) {
	r := runMenus(t, "", nil,
		link(301, 1, 0, "Hash", "#"),
		link(302, 2, 301, "Child of hash", "https://other.example/1/"),
		link(303, 3, 0, "Hash without children", "#"),
		link(304, 4, 0, "Empty address", ""),
		link(305, 5, 0, "Anchor on the page", "#top"),
		link(306, 6, 305, "Child of anchor", "https://other.example/2/"),
		link(307, 7, 0, "Anchor without children", "#top"),
		link(308, 8, 0, "Relative", "about/"),
		link(309, 9, 0, "Script", "javascript:alert(1)"),
		link(310, 10, 0, "Scheme only", "javascript:void(0)"),
		link(311, 11, 0, "", "https://other.example/nolabel/"),
		link(312, 12, 311, "Child of a link without label", "https://other.example/3/"),
		link(313, 13, 0, "", "#"),
		link(314, 14, 0, "<b></b>", "https://other.example/tags/"),
		link(315, 15, 0, "Heading with a deep child", "#"),
		link(316, 16, 315, "Heading below", "#"),
		link(317, 17, 316, "Leaf", "https://other.example/4/"),
	)
	sameStrings(t, "the items", r.outline(r.menu(t, "Main & Co", "").Items), []string{
		`"Hash" (heading)`,
		`  "Child of hash" -> https://other.example/1/`,
		`"Anchor on the page" (heading)`,
		`  "Child of anchor" -> https://other.example/2/`,
		`"Child of a link without label" -> https://other.example/3/`,
		`"Heading with a deep child" (heading)`,
		`  "Heading below" (heading)`,
		`    "Leaf" -> https://other.example/4/`,
	})
	sameSet(t, "the entries of the report", r.lines, []string{
		`changed: 305: the address "#top" is not imported: must be an absolute URL or a path starting with "/"; the item is a heading for the items below it -> /items/1`,
		`skipped: 307: the address "#top" is not imported: must be an absolute URL or a path starting with "/", and the item has no items below it, so it is not imported`,
		`skipped: 308: the address "about/" is not imported: must be an absolute URL or a path starting with "/", and the item has no items below it, so it is not imported`,
		`skipped: 309: the address "javascript:alert(1)" is not imported: scheme "javascript" is not allowed, and the item has no items below it, so it is not imported`,
		`skipped: 310: the address "javascript:void(0)" is not imported: scheme "javascript" is not allowed, and the item has no items below it, so it is not imported`,
		`skipped: 311: the menu item is not imported: it has no label`,
		`skipped: 313: the menu item is not imported: it has no label`,
		`skipped: 314: the menu item is not imported: it has no label`,
	})
}

func TestMenusLabels(t *testing.T) {
	long := strings.Repeat("x", content.MaxTextBytes+1)
	r := runMenus(t, "", nil,
		link(401, 1, 0, "<b>Bold</b> &amp; <i>plain</i>", "https://other.example/1/"),
		link(402, 2, 0, "Two\nlines\tand tab", "https://other.example/2/"),
		link(403, 3, 0, "<script>x()</script>", "https://other.example/3/"),
		link(404, 4, 0, long, "https://other.example/4/"),
		mi(405, 5, 0, "<em>Page</em>", "post_type", "page", 5),
		mi(406, 6, 0, "<script>x()</script>", "post_type", "page", 5),
		mi(407, 7, 0, long, "post_type", "page", 5),
		mi(408, 8, 0, "", "post_type_archive", "works", 0),
		mi(409, 9, 0, long, "post_type_archive", "works", 0),
	)
	sameStrings(t, "the items", r.outline(r.menu(t, "Main & Co", "").Items), []string{
		`"Bold & plain" -> https://other.example/1/`,
		`"Two lines and tab" -> https://other.example/2/`,
		`"Page" -> entry 5`,
		`"" -> entry 5`,
		`"" -> entry 5`,
		`"Works" -> /works/`,
		`"Works" -> /works/`,
	})
	for _, want := range []string{
		"changed: 401: kept only the text of the HTML; lost <b>, <i> -> /items/0/label",
		"changed: 402: line breaks and tabs in the label are spaces here -> /items/1/label",
		"changed: 405: kept only the text of the HTML; lost <em> -> /items/2/label",
		"skipped: 403: the menu item is not imported: it has no label",
		"skipped: 404: the label is not imported: it is too long",
		"skipped: 407: the label is not imported: it is too long",
		"skipped: 409: the label is not imported: it is too long",
	} {
		if !slices.ContainsFunc(r.lines, func(l string) bool { return strings.HasPrefix(l, want) }) {
			t.Errorf("no entry of the report starts with %q in\n%s", want, strings.Join(r.lines, "\n"))
		}
	}
}

func TestMenusNewTabAndAttributes(t *testing.T) {
	r := runMenus(t, "", nil,
		mi(501, 1, 0, "Blank", "post_type", "page", 5, [2]string{"_menu_item_target", "_blank"}),
		mi(502, 2, 0, "Same", "post_type", "page", 5, [2]string{"_menu_item_target", ""}),
		link(503, 3, 0, "Upper", "https://other.example/1/", [2]string{"_menu_item_target", " _BLANK "}),
		link(504, 4, 0, "Heading", "#", [2]string{"_menu_item_target", "_blank"}),
		link(505, 5, 504, "Child", "https://other.example/2/"),
		mi(506, 6, 0, "Classes", "post_type", "page", 5, [2]string{"_menu_item_classes", phpStrings("menu-a", "", "menu-b")},
			[2]string{"_menu_item_xfn", "me"}),
		mi(507, 7, 0, "No classes", "post_type", "page", 5, [2]string{"_menu_item_classes", phpStrings("")}, [2]string{"_menu_item_xfn", " "}),
		link(508, 8, 0, "Text classes", "https://other.example/3/", [2]string{"_menu_item_classes", "plain"}),
		func() wxrEntry {
			x := link(509, 9, 0, "Texts", "https://other.example/4/")
			x.content, x.excerpt = "a description", "a title attribute"
			return x
		}(),
		func() wxrEntry {
			x := link(510, 10, 0, "", "https://other.example/5/", [2]string{"_menu_item_xfn", "friend"})
			x.content = "lost with the item"
			return x
		}(),
	)
	sameStrings(t, "the items", r.outline(r.menu(t, "Main & Co", "").Items), []string{
		`"Blank" -> entry 5 [new tab]`,
		`"Same" -> entry 5`,
		`"Upper" -> https://other.example/1/ [new tab]`,
		`"Heading" (heading)`,
		`  "Child" -> https://other.example/2/`,
		`"Classes" -> entry 5`,
		`"No classes" -> entry 5`,
		`"Text classes" -> https://other.example/3/`,
		`"Texts" -> https://other.example/4/`,
	})
	const prefix = "the attributes of the menu item are not imported: "
	const suffix = "; whiteroom menu items have none"
	sameSet(t, "the entries of the report", r.lines, []string{
		`skipped: 506: ` + prefix + `CSS classes "menu-a menu-b", XFN "me"` + suffix + ` -> /items/4`,
		`skipped: 508: ` + prefix + `CSS classes "plain"` + suffix + ` -> /items/6`,
		`skipped: 509: ` + prefix + `a description, a title attribute` + suffix + ` -> /items/7`,
		`skipped: 510: the menu item is not imported: it has no label`,
	})
}

func TestMenusLimits(t *testing.T) {
	t.Run("depth", func(t *testing.T) {
		var items []wxrEntry
		for i := 1; i <= 7; i++ {
			parent := 0
			if i > 1 {
				parent = 600 + i - 1
			}
			items = append(items, link(600+i, i, parent, fmt.Sprintf("Level %d", i), fmt.Sprintf("https://other.example/%d/", i)))
		}
		items = append(items,
			link(608, 8, 607, "Level 8 heading", "#"),
			link(609, 9, 608, "Level 9", "https://other.example/9/"),
			link(610, 10, 609, "Level 10", "https://other.example/10/"),
			link(611, 11, 0, "Top again", "https://other.example/t/"),
		)
		r := runMenus(t, "", nil, items...)
		got := r.outline(r.menu(t, "Main & Co", "").Items)
		if len(got) != 8 || !strings.HasPrefix(got[6], strings.Repeat("  ", 6)+`"Level 7"`) || got[7] != `"Top again" -> https://other.example/t/` {
			t.Errorf("the items are\n%s", strings.Join(got, "\n"))
		}
		sameSet(t, "the entries of the report", r.lines, []string{
			"skipped: 609: menu items are nested too deeply (max 8): the menu item is not imported, nor 1 item below it",
			"skipped: 608: the menu item is not imported: the items below it are left out",
		})
	})
	t.Run("count", func(t *testing.T) {
		var items []wxrEntry
		for i := 1; i <= content.MaxMenuItems+2; i++ {
			items = append(items, link(1000+i, i, 0, "Item "+strconv.Itoa(i), "https://other.example/"+strconv.Itoa(i)+"/"))
		}
		// The children of the 1001st item are left out with it.
		items = append(items, link(3000, 5000, 1000+content.MaxMenuItems+1, "Child", "https://other.example/c/"))
		r := runMenus(t, "", nil, items...)
		m := r.menu(t, "Main & Co", "")
		if len(m.Items) != content.MaxMenuItems {
			t.Errorf("%d items, want %d", len(m.Items), content.MaxMenuItems)
		}
		sameSet(t, "the entries of the report", r.lines, []string{
			"skipped: 2001: a menu has too many items (max 1000): the menu item is not imported, nor 1 item below it",
			"skipped: 2002: a menu has too many items (max 1000): the menu item is not imported",
		})
	})
}

func TestMenusLocations(t *testing.T) {
	r := runMenus(t, "", map[string][]string{"main": {"header", "side"}, "footer": {"footer"}},
		link(701, 1, 0, "One", "https://other.example/1/"),
		mi(702, 2, 0, "", "post_type", "page", 5),
		link(703, 1, 0, "Foot", "https://other.example/f/").inMenu("footer"),
	)
	if len(r.menus) != 3 {
		t.Fatalf("%d menus, want 3", len(r.menus))
	}
	header, side, footer := r.menu(t, "Main & Co", "header"), r.menu(t, "Main & Co", "side"), r.menu(t, "Footer", "footer")
	var term *Object
	for i := range r.imp.WXR.Terms {
		if tm := &r.imp.WXR.Terms[i]; tm.Taxonomy == menuTaxonomy && tm.Slug == "main" {
			o := TermObject(tm)
			term = &o
		}
	}
	if _, id, ok := r.imp.IDs.Lookup(*term); !ok || id != header.ID {
		t.Errorf("the first menu is %s, want %s that the table has for the term", header.ID, id)
	}
	if want := r.imp.IDs.NewID(content.RefMenu, term.key()+"\x00location\x00side"); side.ID != want || side.ID == header.ID || side.ID == footer.ID {
		t.Errorf("the copy for side is %s, want %s", side.ID, want)
	}
	if !reflect.DeepEqual(header.Items, side.Items) || len(header.Items) != 2 {
		t.Errorf("the copies differ: %+v and %+v", header.Items, side.Items)
	}
	side.Items[0].Label = "changed"
	if header.Items[0].Label != "One" {
		t.Error("the copies share their items")
	}
	// What the items tell the report is said once, about the first copy.
	if again := runMenus(t, "", map[string][]string{"main": {"header", "side"}}, link(701, 1, 0, "One", "#top")); len(again.lines) != 1 || !strings.Contains(again.lines[0], "no items below it") {
		t.Errorf("the entries of the report are %q, want one", again.lines)
	}
	// The ID of the first copy does not depend on the locations.
	other := runMenus(t, "", map[string][]string{"main": {"other"}}, link(701, 1, 0, "One", "https://other.example/1/"))
	if m := other.menu(t, "Main & Co", "other"); m.ID != header.ID {
		t.Errorf("the ID of the first copy is %s, want %s", m.ID, header.ID)
	}
}

func TestMenuMembersManyTerms(t *testing.T) {
	const k = 40000
	it := wxr.Item{ID: 1, Type: menuItemType}
	for i := range k {
		it.Terms = append(it.Terms, wxr.TermRef{Taxonomy: menuTaxonomy, Slug: "m" + strconv.Itoa(i%(k/2))})
	}
	imp := &Import{WXR: &wxr.Export{Items: []wxr.Item{it}}}
	start := time.Now()
	members := imp.menuMembers()
	d := time.Since(start)
	t.Logf("%d refs: %v", k, d)
	if len(members) != k/2 || len(members["m0"]) != 1 {
		t.Errorf("%d menus with members, %d members in m0, want %d and 1", len(members), len(members["m0"]), k/2)
	}
	if d > 2*time.Second {
		t.Errorf("menuMembers took %v", d)
	}
}

func TestMenusLocationsOrder(t *testing.T) {
	item := link(701, 1, 0, "One", "https://other.example/1/")
	a := runMenus(t, "", map[string][]string{"main": {"side", "header", "footer"}}, item)
	b := runMenus(t, "", map[string][]string{"main": {"footer", "side", "header"}}, item)
	ids := func(r *menuRun) map[string]string {
		out := make(map[string]string)
		for _, m := range r.menus {
			if m.Title == "Main & Co" {
				out[m.Location] = m.ID
			}
		}
		return out
	}
	if !reflect.DeepEqual(ids(a), ids(b)) || len(ids(a)) != 3 {
		t.Errorf("the IDs by location are %v and %v, want the same for any order of the locations", ids(a), ids(b))
	}
	var order []string
	for _, m := range a.menus {
		if m.Title == "Main & Co" {
			order = append(order, m.Location)
		}
	}
	if !slices.Equal(order, []string{"footer", "header", "side"}) {
		t.Errorf("the copies are in the order %q, want that of the names", order)
	}
	var term *Object
	for i := range a.imp.WXR.Terms {
		if tm := &a.imp.WXR.Terms[i]; tm.Taxonomy == menuTaxonomy && tm.Slug == "main" {
			o := TermObject(tm)
			term = &o
		}
	}
	if _, id, ok := a.imp.IDs.Lookup(*term); !ok || id != ids(a)["footer"] {
		t.Errorf("the copy for footer is %s, want %s that the table has for the term", ids(a)["footer"], id)
	}
}

func TestMenusReportHasNoAt(t *testing.T) {
	const extra = `<wp:term><wp:term_id>14</wp:term_id><wp:term_taxonomy><![CDATA[nav_menu]]></wp:term_taxonomy><wp:term_slug><![CDATA[a@b]]></wp:term_slug>` +
		`<wp:term_parent><![CDATA[]]></wp:term_parent><wp:term_name><![CDATA[]]></wp:term_name></wp:term>
`
	// runMenus fails the test if a line of the report has an @.
	r := runMenus(t, extra, nil,
		link(701, 1, 0, `<a href="mailto:boss@example.com">Mail</a> us`, "https://other.example/1/"),
		link(702, 2, 0, "Odd", "https://other.example/x@y/ z", [2]string{"_menu_item_xfn", "a@b"}, [2]string{"_menu_item_classes", phpArray(phpString("c@d"))}),
		link(703, 3, 0, "Anchor", "https://example.com/about/#a@b"),
		mi(704, 4, 0, "", "post_type", "page", 999),
	)
	got := strings.Join(r.lines, "\n")
	for _, want := range []string{"mailto:boss%40example.com", "a%40b", "c%40d"} {
		if !strings.Contains(got, want) {
			t.Errorf("the report has no %q:\n%s", want, got)
		}
	}
}

func TestMenusNoItemsAndNames(t *testing.T) {
	const extra = `<wp:term><wp:term_id>14</wp:term_id><wp:term_taxonomy><![CDATA[nav_menu]]></wp:term_taxonomy><wp:term_slug><![CDATA[%e3%83%a1%e3%83%8b%e3%83%a5%e3%83%bc]]></wp:term_slug>` +
		`<wp:term_parent><![CDATA[]]></wp:term_parent><wp:term_name><![CDATA[]]></wp:term_name></wp:term>
<wp:term><wp:term_id>15</wp:term_id><wp:term_taxonomy><![CDATA[nav_menu]]></wp:term_taxonomy><wp:term_slug><![CDATA[two-lines]]></wp:term_slug>` +
		`<wp:term_parent><![CDATA[]]></wp:term_parent><wp:term_name><![CDATA[Two
lines]]></wp:term_name></wp:term>
`
	r := runMenus(t, extra, map[string][]string{"メニュー": {"menu"}})
	if len(r.menus) != 4 {
		t.Fatalf("%d menus, want 4", len(r.menus))
	}
	for _, m := range r.menus {
		if len(m.Items) != 0 {
			t.Errorf("the menu %q has the items %+v, want none", m.Title, m.Items)
		}
	}
	r.menu(t, "メニュー", "menu")
	r.menu(t, "Two lines", "")
	sameSet(t, "the entries of the report", r.lines, []string{
		`changed: 14: the name is empty; it is the slug "メニュー" here -> /title`,
		`changed: 15: line breaks and tabs in the name are spaces here -> /title`,
	})
}

func TestMenusErrors(t *testing.T) {
	e, rep := readString(t, "site.xml", entriesWXR(menuChannel))
	imp := New("site.xml", e, rep)
	if _, err := imp.Menus(nil, nil); err == nil {
		t.Error("Menus without a site gave no error")
	}
	if _, err := imp.Menus(&content.Site{DefaultLanguage: "not a language"}, nil); err == nil {
		t.Error("Menus with a language that is not one gave no error")
	}
	// Without settings, the menus are made with no location.
	site := &content.Site{Languages: []string{"ja"}, DefaultLanguage: "ja"}
	menus, err := imp.Menus(site, nil)
	if err != nil || len(menus) != 2 || menus[0].Location != "" || menus[1].Location != "" {
		t.Errorf("Menus = %+v, %v, want two menus with no location", menus, err)
	}
}

func TestMenusAreMadeAgain(t *testing.T) {
	r := runMenus(t, "", map[string][]string{"main": {"a", "b"}}, link(801, 1, 0, "One", "https://other.example/1/"))
	s := entrySettings()
	s.Menus = map[string]MenuSettings{"main": {Locations: []string{"a", "b"}}}
	again, err := r.imp.Menus(r.site, s)
	if err != nil || !reflect.DeepEqual(again, r.menus) {
		t.Errorf("a second call gave %+v, %v, want %+v", again, err, r.menus)
	}
}

func TestProposeMenus(t *testing.T) {
	in := entriesWXR(menuChannel,
		link(901, 1, 0, "One", "https://other.example/1/"),
		link(902, 2, 0, "Two", "https://other.example/2/"),
		link(903, 3, 0, "Draft", "https://other.example/3/").withStatus("draft"),
		link(904, 4, 0, "Foot", "https://other.example/f/").inMenu("footer").withStatus("trash"),
		link(905, 5, 0, "Also", "https://other.example/a/").inMenu("main").inMenu("main"),
	)
	s, imp := proposeFrom(t, in, nil, nil)
	want := map[string]MenuSettings{"main": {Locations: []string{}}, "footer": {Locations: []string{}}}
	if !reflect.DeepEqual(s.Menus, want) {
		t.Errorf("Menus = %#v, want %#v", s.Menus, want)
	}
	var lines []string
	for _, e := range imp.Report.Entries() {
		if strings.Contains(e.Message, "menu") && e.Source.Record == recordChannel {
			lines = append(lines, fmt.Sprintf("%s: %s", e.Kind, e.Message))
		}
	}
	sameStrings(t, "the entries about the menus", lines, []string{
		`review: the WXR has 2 menus: "main" (3 items), "footer" (0 items); the theme of WordPress keeps the places where they are shown, ` +
			`which the WXR does not have; menus gives each the names of the places of the theme of the site (locations), and a menu with none is shown nowhere`,
	})

	s, imp = proposeFrom(t, entriesWXR(""), nil, nil)
	if s.Menus == nil || len(s.Menus) != 0 {
		t.Errorf("a WXR without menus has the menus %#v", s.Menus)
	}
	for _, e := range imp.Report.Entries() {
		if strings.Contains(e.Message, "menus") {
			t.Errorf("a WXR without menus has the entry %q", e.Message)
		}
	}
}

func TestProposeMenusSlugWithAt(t *testing.T) {
	const extra = `<wp:term><wp:term_id>14</wp:term_id><wp:term_taxonomy><![CDATA[nav_menu]]></wp:term_taxonomy><wp:term_slug><![CDATA[boss%40example.com]]></wp:term_slug>` +
		`<wp:term_parent><![CDATA[]]></wp:term_parent><wp:term_name><![CDATA[Boss]]></wp:term_name></wp:term>
`
	_, imp := proposeFrom(t, entriesWXR(menuChannel+extra), nil, nil)
	found := false
	for _, e := range imp.Report.Entries() {
		if strings.Contains(e.Message, "@") {
			t.Errorf("the entry %q has an @", e.Message)
		}
		if strings.Contains(e.Message, "boss%40example.com") {
			found = true
		}
	}
	if !found {
		t.Error("no entry names the menu boss%40example.com")
	}
}

func TestReadSettingsMenus(t *testing.T) {
	s, err := ReadSettings("settings.json", []byte(`{"menus": {"main": {"locations": ["header", "footer"]}, "x": {"locations": []}, "y": {}}}`))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]MenuSettings{"main": {Locations: []string{"header", "footer"}}, "x": {Locations: []string{}}, "y": {}}
	if !reflect.DeepEqual(s.Menus, want) {
		t.Errorf("ReadSettings has the menus %#v, want %#v", s.Menus, want)
	}
	// A file without the key has none, and one with no menus has an empty map, which is what the proposal writes.
	for in, wantNil := range map[string]bool{`{}`: true, `{"menus": {}}`: false} {
		s, err := ReadSettings("settings.json", []byte(in))
		if err != nil {
			t.Fatal(err)
		}
		if (s.Menus == nil) != wantNil || len(s.Menus) != 0 {
			t.Errorf("ReadSettings(%s) has the menus %#v, want nil: %v", in, s.Menus, wantNil)
		}
	}
	for in, path := range map[string]string{
		`{"menus": null}`:                                        "/menus",
		`{"menus": []}`:                                          "/menus",
		`{"menus": {"a": null}}`:                                 "/menus/a",
		`{"menus": {"a": {"locations": "x"}}}`:                   "/menus/a/locations",
		`{"menus": {"a": {"locations": [1]}}}`:                   "/menus/a/locations/0",
		`{"menus": {"a": {"locations": ["x", null]}}}`:           "/menus/a/locations/1",
		`{"menus": {"a": {"places": []}}}`:                       "/menus/a/places",
		`{"menus": {"a": {"locations": []}, "a": {}}}`:           "/menus/a",
		`{"menus": {"a/b": {"locations": [], "locations": []}}}`: "/menus/a~1b/locations",
	} {
		_, err := ReadSettings("settings.json", []byte(in))
		var errs content.Errors
		if !errors.As(err, &errs) || len(errs) == 0 || errs[0].Path != path {
			t.Errorf("ReadSettings(%s) = %v, want an error at %s", in, err, path)
		}
	}
}

func TestSiteMenus(t *testing.T) {
	in := entriesWXR(menuChannel+`<wp:term><wp:term_id>14</wp:term_id><wp:term_taxonomy><![CDATA[nav_menu]]></wp:term_taxonomy>`+
		`<wp:term_slug><![CDATA[%e3%83%a1%e3%83%8b%e3%83%a5%e3%83%bc]]></wp:term_slug><wp:term_parent><![CDATA[]]></wp:term_parent>`+
		`<wp:term_name><![CDATA[Menu]]></wp:term_name></wp:term>
`, menuPages()...)
	imp, defs := func() (*Import, *content.Site) {
		e, rep := readString(t, "site.xml", in)
		imp := New("site.xml", e, rep)
		d := entryDefs()
		if err := imp.PlanEntries(entrySettings(), d); err != nil {
			t.Fatal(err)
		}
		if err := imp.PlanMedia(); err != nil {
			t.Fatal(err)
		}
		return imp, d
	}()
	check := func(menus map[string]MenuSettings, want ...string) {
		t.Helper()
		s := entrySettings()
		s.Menus = menus
		site, err := imp.Site(s, defs)
		if len(want) == 0 {
			if err != nil || site == nil {
				t.Errorf("Site(%v) = %v, %v, want no error", menus, site, err)
			}
			return
		}
		if site != nil {
			t.Errorf("Site(%v) = %+v, want none", menus, site)
		}
		got := errorLines(t, err)
		if !slices.Equal(got, want) {
			t.Errorf("Site(%v) has the errors\n%s\nwant\n%s", menus, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
	check(nil)
	check(map[string]MenuSettings{})
	check(map[string]MenuSettings{"main": {Locations: []string{"header", "side"}}, "footer": {}, "メニュー": {Locations: []string{"top"}}})
	check(map[string]MenuSettings{"nope": {}, "a~b/c": {Locations: []string{"x"}}},
		`/menus/a~0b~1c: "a~b/c" is not the slug of a menu in the WXR`,
		`/menus/nope: "nope" is not the slug of a menu in the WXR`)
	// The decoded slug is the key: the one that the WXR writes is not.
	check(map[string]MenuSettings{"%e3%83%a1%e3%83%8b%e3%83%a5%e3%83%bc": {}},
		`/menus/%e3%83%a1%e3%83%8b%e3%83%a5%e3%83%bc: "%e3%83%a1%e3%83%8b%e3%83%a5%e3%83%bc" is not the slug of a menu in the WXR`)
	check(map[string]MenuSettings{"main": {Locations: []string{"ok", "not ok", "", "header", "header", "ok"}}},
		`/menus/main/locations/1: invalid name "not ok": use ASCII letters, digits, "-" and "_"`,
		`/menus/main/locations/2: empty name`,
		`/menus/main/locations/4: the menu has the location "header" twice`,
		`/menus/main/locations/5: the menu has the location "ok" twice`)
	check(map[string]MenuSettings{"main": {Locations: []string{"header", "side"}}, "footer": {Locations: []string{"side", "footer"}}, "メニュー": {Locations: []string{"footer"}}},
		`/menus/main/locations/1: the location "side" is also that of the menu "footer": a place shows one menu`,
		`/menus/メニュー/locations/0: the location "footer" is also that of the menu "footer": a place shows one menu`)
	// A WXR without menus has no key that is right.
	e, rep := readString(t, "site.xml", entriesWXR(""))
	none := New("site.xml", e, rep)
	s := entrySettings()
	s.Menus = map[string]MenuSettings{"main": {}}
	if _, err := none.Site(s, entryDefs()); err == nil || !strings.Contains(err.Error(), "/menus/main") {
		t.Errorf("Site with a menu that the WXR does not have = %v", err)
	}
}

func TestMenusLanguageSwitcher(t *testing.T) {
	r := runMenus(t, "", nil,
		link(901, 1, 0, "Home", "/"),
		link(902, 2, 0, "Languages", "#pll_switcher", [2]string{"_pll_menu_item", phpA()}),
		link(903, 3, 902, "Child", "https://other.example/c/"),
		link(904, 4, 0, " Other ", " #pll_switcher "),
		link(905, 5, 0, "Draft switcher", "#pll_switcher").withStatus("draft"),
		link(906, 6, 0, "Anchor", "#pll_switcher-2"),
	)
	m := r.menus[0]
	sameStrings(t, "the items", r.outline(m.Items), []string{`"Home" -> /`, `"Child" -> https://other.example/c/`})
	var got []string
	for _, l := range r.lines {
		if strings.Contains(l, "language switcher") {
			got = append(got, l)
		}
	}
	sameStrings(t, "the entries about the switcher", got, []string{
		"skipped: 12: the language switcher of Polylang, a link to #pll_switcher, is not imported (2 items of the menu): " +
			"the theme switches the language with the translations of the page (5.4.4)",
	})
}

// plMenuTerms and plMenuItems are the menus of plSample: main (English), fr (French), tie, none, nolang and deonly.
func plMenus() (terms []string, items []wxrEntry) {
	terms, items = plSample()
	for i, slug := range []string{"main", "fr", "tie", "none", "nolang", "deonly"} {
		terms = append(terms, wxrTerm{id: 50 + i, taxonomy: "nav_menu", slug: slug, name: strings.ToUpper(slug)}.xml())
	}
	item := func(id, order, parent int, menu, title, typ, object string, target int) wxrEntry {
		return mi(id, order, parent, title, typ, object, target).inMenu(menu)
	}
	items = append(items,
		item(901, 1, 0, "main", "A", "post_type", "page", 100),
		item(902, 2, 0, "main", "B", "post_type", "page", 110),
		item(903, 3, 0, "main", "C", "post_type", "page", 101),
		item(911, 1, 0, "fr", "D", "post_type", "page", 101),
		item(912, 2, 0, "fr", "E", "post_type", "page", 111),
		item(913, 3, 0, "fr", "F", "taxonomy", "category", 21),
		item(914, 4, 0, "fr", "G", "post_type", "page", 100).withStatus("draft"),
		link(915, 5, 0, "Languages", "#pll_switcher", [2]string{"_pll_menu_item", phpA()}).inMenu("fr"),
		link(916, 6, 915, "Child", "https://example.com/fr/child/").inMenu("fr"),
		item(921, 1, 0, "tie", "H", "post_type", "page", 101),
		item(922, 2, 0, "tie", "I", "post_type", "page", 102),
		link(931, 1, 0, "Out", "https://other.example/").inMenu("none"),
		item(941, 1, 0, "nolang", "J", "post_type", "post", 300),
		item(942, 2, 0, "nolang", "K", "post_type", "page", 102),
		item(951, 1, 0, "deonly", "L", "post_type", "page", 102),
	)
	return terms, items
}

func TestProposeMenusPolylang(t *testing.T) {
	terms, items := plMenus()
	s, imp := proposeFrom(t, plWXR("", terms, items...), nil, nil)
	want := map[string]MenuSettings{
		"main": {Locations: []string{}, Language: "en"}, "fr": {Locations: []string{}, Language: "fr"},
		"tie": {Locations: []string{}, Language: "fr"}, "none": {Locations: []string{}, Language: "en"},
		"nolang": {Locations: []string{}, Language: "en"}, "deonly": {Locations: []string{}, Language: "de"},
	}
	if !reflect.DeepEqual(s.Menus, want) {
		t.Errorf("Menus = %#v, want %#v", s.Menus, want)
	}
	var lines []string
	for _, e := range imp.Report.Entries() {
		if strings.Contains(e.Message, "the WXR has 6 menus") {
			lines = append(lines, e.Message)
		}
	}
	if len(lines) != 1 || !strings.Contains(lines[0], `the language of each menu, which Polylang keeps where the WXR does not have it, is guessed from the pages `+
		`and the terms that its items link to (language gives the slug of the language of Polylang): "main" is "en", "fr" is "fr", "tie" is "fr", `+
		`"none" is "en", "nolang" is "en", "deonly" is "de"`) {
		t.Errorf("the entries about the menus: %q", lines)
	}

	// A site with no languages writes none.
	plain, _ := proposeFrom(t, entriesWXR(menuChannel), nil, nil)
	for key, m := range plain.Menus {
		if m.Language != "" {
			t.Errorf("the menu %q of a site without Polylang has the language %q", key, m.Language)
		}
	}
}

func TestMenusPolylang(t *testing.T) {
	terms, items := plMenus()
	s := plSiteSettings()
	s.Menus = map[string]MenuSettings{
		"main":   {Locations: []string{"header", "footer"}, Language: "en"},
		"fr":     {Locations: []string{"header"}, Language: "fr"},
		"deonly": {Locations: []string{"header"}, Language: "de"},
		"none":   {Locations: []string{"top"}},
	}
	imp, site, _, _ := plMake(t, s, nil, terms, items...)
	menus, err := imp.Menus(site, s)
	if err != nil {
		t.Fatalf("Menus = %v", err)
	}
	var got []string
	for _, m := range menus {
		if err := m.Validate(site, imp.Ref); err != nil {
			t.Errorf("the menu %s does not pass Validate: %v", m.Title, err)
		}
		if ref, ok := imp.Ref(content.RefMenu, m.ID); !ok || ref.Language != m.Language {
			t.Errorf("the reference of the menu %s is %+v, %v", m.Title, ref, ok)
		}
		got = append(got, fmt.Sprintf("%s %s %s %d", m.Title, m.Location, m.Language, len(m.Items)))
	}
	sameStrings(t, "the menus", got, []string{
		"MAIN footer en 3", "MAIN header en 3", "FR header fr 4", "TIE  en 2", "NONE top en 1", "NOLANG  en 2", "DEONLY header de 1",
	})
	// The item of the French menu after the switcher is at the top.
	for _, m := range menus {
		if m.Title == "FR" {
			last := m.Items[len(m.Items)-1]
			if last.Label != "Child" || len(last.Children) != 0 {
				t.Errorf("the last item of the French menu is %+v", last)
			}
		}
	}
	var switcher []string
	for _, e := range imp.Report.Entries() {
		if strings.Contains(e.Message, "language switcher") {
			switcher = append(switcher, e.Message)
		}
	}
	sameStrings(t, "the entries about the switcher", switcher, []string{
		"the language switcher of Polylang, a link to #pll_switcher, is not imported (1 item of the menu): " +
			"the theme switches the language with the translations of the page (5.4.4)",
	})
	// The menu is made again with the same IDs.
	again, err := imp.Menus(site, s)
	if err != nil || !reflect.DeepEqual(again, menus) {
		t.Errorf("a second call gave %+v, %v", again, err)
	}
}

func TestMenusPolylangLanguageNotImported(t *testing.T) {
	terms, items := plMenus()
	s := plSiteSettings()
	s.Menus = map[string]MenuSettings{"fr": {Language: "fr"}}
	imp, site, _, _ := plMake(t, s, nil, terms, items...)
	s.Menus["fr"] = MenuSettings{Language: "xx"}
	menus, err := imp.Menus(site, s)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range menus {
		if m.Title == "FR" {
			t.Errorf("the menu of a language that is not imported is made: %+v", m)
		}
	}
	if got := plLines(imp, `its language "xx" of Polylang is not imported`); len(got) != 1 {
		t.Errorf("the entries: %q", got)
	}
}

func TestSiteMenusPolylang(t *testing.T) {
	terms, items := plMenus()
	imp := plImport(t, "", terms, items...)
	if err := imp.PlanEntries(plSiteSettings(), nil); err != nil {
		t.Fatal(err)
	}
	if err := imp.PlanMedia(); err != nil {
		t.Fatal(err)
	}
	check := func(menus map[string]MenuSettings, want ...string) {
		t.Helper()
		s := plSiteSettings()
		s.Menus = menus
		site, err := imp.Site(s, nil)
		if len(want) == 0 {
			if err != nil || site == nil {
				t.Errorf("Site(%v) = %v, %v, want no error", menus, site, err)
			}
			return
		}
		if got := errorLines(t, err); !slices.Equal(got, want) {
			t.Errorf("Site(%v) has the errors\n%s\nwant\n%s", menus, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
	// A place shows one menu in each language, and a menu with no language is in the default one.
	check(map[string]MenuSettings{"main": {Locations: []string{"header"}, Language: "en"}, "fr": {Locations: []string{"header"}, Language: "fr"},
		"deonly": {Locations: []string{"header"}, Language: "de"}})
	check(map[string]MenuSettings{"main": {Locations: []string{"header"}}, "fr": {Locations: []string{"header"}, Language: "fr"}})
	check(map[string]MenuSettings{"main": {Locations: []string{"header"}}, "none": {Locations: []string{"header"}, Language: "en"}},
		`/menus/none/locations/0: the location "header" is also that of the menu "main" in the same language: a place shows one menu in a language`)
	check(map[string]MenuSettings{"main": {Locations: []string{"header"}, Language: "fr"}, "fr": {Locations: []string{"header"}, Language: "fr"}},
		`/menus/main/locations/0: the location "header" is also that of the menu "fr" in the same language: a place shows one menu in a language`)
	check(map[string]MenuSettings{"main": {Language: "xx"}}, `/menus/main/language: "xx" is not the slug of a language in languages`)

	// A site with no languages has no language of a menu.
	e, rep := readString(t, "site.xml", entriesWXR(menuChannel))
	plain := New("site.xml", e, rep)
	s := entrySettings()
	s.Menus = map[string]MenuSettings{"main": {Language: "en"}}
	if _, err := plain.Site(s, entryDefs()); err == nil || !strings.Contains(err.Error(), `/menus/main/language: "en" is not the slug of a language in languages`) {
		t.Errorf("Site with the language of a menu and no languages = %v", err)
	}
}
