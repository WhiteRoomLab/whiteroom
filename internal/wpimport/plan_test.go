package wpimport

import (
	"strings"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/wxr"
)

func TestPlanEntries(t *testing.T) {
	in := entriesWXR("",
		wxrEntry{id: 1, title: "Post", name: "post"},
		wxrEntry{id: 2, typ: "page", status: "draft"},
		wxrEntry{id: 3, typ: "works", status: "private"},
		wxrEntry{id: 4, typ: "product"},
		wxrEntry{id: 5, typ: "attachment", status: "inherit"},
		wxrEntry{id: 6, typ: "nav_menu_item", status: "publish"},
		wxrEntry{id: 7, status: "trash"},
		wxrEntry{id: 8, typ: "page", status: "auto-draft"},
		wxrEntry{id: 9, typ: "works", status: "trash"},
		wxrEntry{id: 10, status: "pending"},
		wxrEntry{id: 11, status: "future"},
		wxrEntry{id: 12, status: "wc-completed"},
		wxrEntry{id: 13, typ: "revision", status: "inherit"},
	)
	plan := func(t *testing.T, s *Settings, defs *content.Site) *Import {
		t.Helper()
		e, rep := readString(t, "site.xml", in)
		imp := New("site.xml", e, rep)
		if err := imp.PlanEntries(s, defs); err != nil {
			t.Fatalf("PlanEntries = %v", err)
		}
		return imp
	}
	check := func(t *testing.T, imp *Import, language string, want map[int64]string) {
		t.Helper()
		for i := range imp.WXR.Items {
			it := &imp.WXR.Items[i]
			kind, id, ok := imp.IDs.Lookup(PostObject(it))
			typ, planned := want[it.ID]
			if ok != planned || (ok && kind != content.RefEntry) {
				t.Errorf("Lookup of item %d = %q, %q, %v; planned: %v", it.ID, kind, id, ok, planned)
				continue
			}
			if !planned {
				continue
			}
			if r, ok := imp.Ref(content.RefEntry, id); !ok || r != (content.Ref{Type: typ, Language: language}) {
				t.Errorf("Ref of item %d = %+v, %v, want the type %q and the language %q", it.ID, r, ok, typ, language)
			}
			if err := content.CheckID(content.RefEntry, id); err != nil {
				t.Errorf("the ID of item %d: %v", it.ID, err)
			}
			if want := imp.IDs.NewID(content.RefEntry, PostObject(it).key()); id != want {
				t.Errorf("the ID of item %d = %q, want %q", it.ID, id, want)
			}
		}
		if len(imp.refs) != len(want) {
			t.Errorf("%d references, want %d", len(imp.refs), len(want))
		}
		if lines := reportLines(t, imp.Report); len(lines) != 0 {
			t.Errorf("the report has %q, want nothing", lines)
		}
	}
	planned := map[int64]string{1: "post", 2: "page", 3: "works", 10: "post", 11: "post", 12: "post"}

	t.Run("every type that the schema file has", func(t *testing.T) {
		imp := plan(t, entrySettings(), entryDefs())
		check(t, imp, "ja", planned)
		first := entryState(imp)
		if err := imp.PlanEntries(entrySettings(), entryDefs()); err != nil {
			t.Fatal(err)
		}
		check(t, imp, "ja", planned)
		if got := entryState(imp); got != first {
			t.Errorf("a second PlanEntries changed the plan:\n%s\nwas\n%s", got, first)
		}
	})
	t.Run("the language of the settings", func(t *testing.T) {
		s := entrySettings()
		s.Site.Language = "en"
		check(t, plan(t, s, entryDefs()), "en", planned)
	})
	t.Run("no schema file", func(t *testing.T) {
		check(t, plan(t, entrySettings(), nil), "ja", map[int64]string{1: "post", 2: "page", 10: "post", 11: "post", 12: "post"})
	})
	t.Run("a schema file without the type", func(t *testing.T) {
		check(t, plan(t, entrySettings(), &content.Site{}), "ja", map[int64]string{1: "post", 2: "page", 10: "post", 11: "post", 12: "post"})
	})
	t.Run("no settings", func(t *testing.T) {
		e, rep := readString(t, "site.xml", in)
		imp := New("site.xml", e, rep)
		err := imp.PlanEntries(nil, entryDefs())
		if err == nil || err.Error() != "the settings are needed to plan the entries" {
			t.Errorf("PlanEntries = %v, want the error for settings that are missing", err)
		}
		check(t, imp, "ja", nil)
	})
	t.Run("an item that is a medium already", func(t *testing.T) {
		e, rep := readString(t, "site.xml", in)
		imp := New("site.xml", e, rep)
		if _, err := imp.IDs.Assign(PostObject(imp.WXR.Post(10)), content.RefMedia); err != nil {
			t.Fatal(err)
		}
		err := imp.PlanEntries(entrySettings(), entryDefs())
		if err == nil || err.Error() != "post 10 is already imported as media" {
			t.Errorf("PlanEntries = %v, want the error for the item that is a medium", err)
		}
	})
	t.Run("an item that was dropped", func(t *testing.T) {
		imp := plan(t, entrySettings(), entryDefs())
		_, id, _ := imp.IDs.Lookup(PostObject(imp.WXR.Post(2)))
		imp.IDs.Drop(PostObject(imp.WXR.Post(2)))
		imp.DropRef(id)
		if err := imp.PlanEntries(entrySettings(), entryDefs()); err != nil {
			t.Fatal(err)
		}
		check(t, imp, "ja", planned)
	})
}

func TestPlanMedia(t *testing.T) {
	trash := attItem(14, "2026/10/trash.jpg", "", "")
	trash.Status = "trash"
	draft := attItem(15, "2026/10/draft.jpg", "", "")
	draft.Status = "auto-draft"
	post := &wxr.Item{ID: 16, Type: "post", Status: "publish", Title: "A post"}
	e := &wxr.Export{
		Channel: wxr.Channel{Link: "https://example.com"},
		Items: []wxr.Item{
			*attItem(10, "2026/10/a.jpg", "", ""),
			*attItem(11, "2026/10/doc.pdf", "", ""),
			*attItem(12, "", uploadsURL+"2026/10/DOC.PDF", ""),
			*attItem(13, "2026/10/noext", "", ""),
			*trash, *draft, *post,
			*attItem(17, "", "", ""),
			*attItem(18, "2026/10/report.pdf.png", "", ""),
		},
	}
	imp := New("wordpress.xml", e, NewReport(Info{File: "wordpress.xml"}))
	if err := imp.PlanMedia(); err != nil {
		t.Fatal(err)
	}
	want := map[int64]string{
		10: content.MediaImage, 11: content.MediaPDF, 12: content.MediaPDF, 13: content.MediaImage, 17: content.MediaImage, 18: content.MediaImage,
	}
	ids := make(map[int64]string)
	check := func() {
		t.Helper()
		for i := range e.Items {
			it := &e.Items[i]
			kind, id, ok := imp.IDs.Lookup(PostObject(it))
			wantKind, planned := want[it.ID]
			if ok != planned {
				t.Errorf("Lookup of post %d is %v, want %v", it.ID, ok, planned)
				continue
			}
			if !planned {
				continue
			}
			if kind != content.RefMedia || id != newID(content.RefMedia, "https://example.com", PostObject(it).key()) {
				t.Errorf("Lookup of post %d = %s, %s", it.ID, kind, id)
			}
			if old, ok := ids[it.ID]; ok && old != id {
				t.Errorf("the ID of post %d is %s, and was %s", it.ID, id, old)
			}
			ids[it.ID] = id
			ref, ok := imp.Ref(content.RefMedia, id)
			if !ok || ref != (content.Ref{Type: wantKind}) {
				t.Errorf("Ref of post %d = %+v, %v; want the kind %q", it.ID, ref, ok, wantKind)
			}
			if _, ok := imp.Ref(content.RefEntry, id); ok {
				t.Errorf("Ref of post %d is found as an entry", it.ID)
			}
		}
		if len(imp.refs) != len(want) {
			t.Errorf("%d records, want %d", len(imp.refs), len(want))
		}
		if got := imp.Report.Notes(); len(got) != 0 {
			t.Errorf("the report has %+v, want nothing", got)
		}
	}
	check()
	if err := imp.PlanMedia(); err != nil {
		t.Fatal(err)
	}
	check()
}

func TestPlanMediaOfAPostThatIsAnEntry(t *testing.T) {
	e := &wxr.Export{Channel: wxr.Channel{Link: "https://example.com"}, Items: []wxr.Item{*attItem(10, "2026/10/a.jpg", "", "")}}
	imp := New("wordpress.xml", e, NewReport(Info{File: "wordpress.xml"}))
	if _, err := imp.IDs.Assign(PostObject(&e.Items[0]), content.RefEntry); err != nil {
		t.Fatal(err)
	}
	err := imp.PlanMedia()
	if err == nil || !strings.Contains(err.Error(), "post 10 is already imported as entry") {
		t.Errorf("PlanMedia = %v, want the error that the post is an entry", err)
	}
	if len(imp.refs) != 0 {
		t.Errorf("%d records, want none", len(imp.refs))
	}
}

func TestPlanMediaOfNothing(t *testing.T) {
	imp := New("wordpress.xml", &wxr.Export{}, NewReport(Info{}))
	if err := imp.PlanMedia(); err != nil {
		t.Error(err)
	}
	if len(imp.refs) != 0 {
		t.Errorf("%d records, want none", len(imp.refs))
	}
}
