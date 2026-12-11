package wpimport

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/wxr"
)

const (
	nsDecl = `xmlns:excerpt="http://wordpress.org/export/1.2/excerpt/" xmlns:content="http://purl.org/rss/1.0/modules/content/" ` +
		`xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:wp="http://wordpress.org/export/1.2/"`
	// head is a WXR 1.2 up to the line after wp:wxr_version, which is the third.
	head = `<rss version="2.0" ` + nsDecl + ">\n<channel>\n<wp:wxr_version>1.2</wp:wxr_version>\n"
	tail = "</channel>\n</rss>\n"
)

func readString(t *testing.T, name, in string) (*wxr.Export, *Report) {
	t.Helper()
	e, rep, err := Read(context.Background(), name, strings.NewReader(in))
	if err != nil {
		t.Fatalf("Read(%s) = %v", name, err)
	}
	return e, rep
}

func readSample(t *testing.T, name string) (*wxr.Export, *Report) {
	t.Helper()
	f, err := os.Open(filepath.Join("..", "wxr", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	e, rep, err := Read(context.Background(), name, f)
	if err != nil {
		t.Fatalf("Read(%s) = %v", name, err)
	}
	return e, rep
}

// place returns the line and the column of the nth occurrence of sub in s, counting from 1, and the columns in
// characters.
func place(t *testing.T, s, sub string, nth int) (line, column int) {
	t.Helper()
	i := -1
	for range nth {
		j := strings.Index(s[i+1:], sub)
		if j < 0 {
			t.Fatalf("%q does not occur %d times in %q", sub, nth, s)
		}
		i += 1 + j
	}
	line, column = 1, 1
	for _, r := range s[:i] {
		if r == '\n' {
			line, column = line+1, 1
		} else {
			column++
		}
	}
	return line, column
}

func TestRead(t *testing.T) {
	for _, tt := range []struct {
		name  string
		info  Info
		notes []Note
	}{
		{
			name: "wordpress-6.xml",
			info: Info{File: "wordpress-6.xml", Version: "1.2", WordPress: "6.8.3", Site: "https://example.com"},
			notes: []Note{{
				Kind:    Skipped,
				Source:  Source{File: "wordpress-6.xml", Line: 12, Column: 1, Record: "channel"},
				Message: "2 comments on 1 item are not imported; whiteroom has no comments",
			}},
		},
		{
			name: "wordpress-3.3.xml",
			info: Info{File: "wordpress-3.3.xml", Version: "1.1", WordPress: "3.3.1", Site: "http://blog.example.com"},
		},
		{
			name: "wordpress-3.0.xml",
			info: Info{File: "wordpress-3.0.xml", Version: "1.0", WordPress: "3.0", Site: "http://notes.example.com"},
			notes: []Note{{
				Kind:    Skipped,
				Source:  Source{File: "wordpress-3.0.xml", Line: 12, Column: 1, Record: "channel"},
				Message: "1 comment on 1 item is not imported; whiteroom has no comments",
			}},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e, rep := readSample(t, tt.name)
			if e.Version != tt.info.Version || len(e.Items) == 0 {
				t.Errorf("Export has Version %q and %d items", e.Version, len(e.Items))
			}
			if rep.info != tt.info {
				t.Errorf("Info = %+v, want %+v", rep.info, tt.info)
			}
			got := rep.Notes()
			if len(got) != len(tt.notes) {
				t.Fatalf("Notes = %+v, want %+v", got, tt.notes)
			}
			for i := range got {
				if got[i] != tt.notes[i] {
					t.Errorf("Notes()[%d] = %+v, want %+v", i, got[i], tt.notes[i])
				}
			}
		})
	}
}

func TestReadComments(t *testing.T) {
	comment := "<wp:comment><wp:comment_id>1</wp:comment_id></wp:comment>"
	item := func(id int, comments int) string {
		return fmt.Sprintf("<item><wp:post_id>%d</wp:post_id><wp:post_type>post</wp:post_type>%s</item>\n", id, strings.Repeat(comment, comments))
	}
	for _, tt := range []struct {
		name  string
		items string
		want  string
	}{
		{"none", item(1, 0) + item(2, 0), ""},
		{"one", item(1, 0) + item(2, 1), "1 comment on 1 item is not imported; whiteroom has no comments"},
		{"two on one item", item(1, 2), "2 comments on 1 item are not imported; whiteroom has no comments"},
		{"two on two items", item(1, 1) + item(2, 1) + item(3, 0), "2 comments on 2 items are not imported; whiteroom has no comments"},
		{"five on three items", item(1, 3) + item(2, 1) + item(3, 0) + item(4, 1), "5 comments on 3 items are not imported; whiteroom has no comments"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			in := head + "<link>https://example.com</link>\n" + tt.items + tail
			_, rep := readString(t, "site.xml", in)
			notes := rep.Notes()
			if tt.want == "" {
				if len(notes) != 0 {
					t.Errorf("Notes = %+v, want none", notes)
				}
				return
			}
			line, column := place(t, in, "<channel>", 1)
			want := Note{Kind: Skipped, Source: Source{File: "site.xml", Line: line, Column: column, Record: "channel"}, Message: tt.want}
			if len(notes) != 1 || notes[0] != want {
				t.Errorf("Notes = %+v, want [%+v]", notes, want)
			}
		})
	}
}

func TestReadNotes(t *testing.T) {
	u := func(r rune) string { return string(r) }
	vt, soh, stx, etx := u(0x0b), u(0x01), u(0x02), u(0x03)
	in := head +
		"<title>Site" + vt + "</title>\n" +
		"<link>https://example.com</link>\n" +
		"<wp:author><wp:author_id>3</wp:author_id><wp:author_login>ed" + soh + "itor</wp:author_login></wp:author>\n" +
		"<wp:category><wp:term_id>5</wp:term_id><wp:category_nicename>news</wp:category_nicename><wp:cat_name>Ne" + stx + "ws</wp:cat_name></wp:category>\n" +
		"<item>\n<title>He" + etx + "llo" + etx + "</title>\n<wp:post_id>45</wp:post_id>\n<wp:post_type>post</wp:post_type>\n</item>\n" +
		tail
	_, rep := readString(t, "site.xml", in)

	// at returns the source with the place of the nth occurrence of char, and that place as the line and column.
	at := func(src Source, char string, nth int) (Source, string) {
		line, column := place(t, in, char, nth)
		src.File, src.Line, src.Column = "site.xml", line, column
		return src, fmt.Sprintf("U+%04X at %d:%d", []rune(char)[0], line, column)
	}
	channel, chMsg := at(Source{Record: "channel"}, vt, 1)
	author, auMsg := at(Source{Record: "author", ID: 3, Name: "editor"}, soh, 1)
	term, teMsg := at(Source{Record: "term", ID: 5, Type: "category", Name: "News"}, stx, 1)
	item, it1 := at(Source{Record: "item", ID: 45, Type: "post", Name: "Hello"}, etx, 1)
	_, it2 := at(Source{}, etx, 2)
	want := []Note{
		{Kind: Changed, Source: channel, Message: "removed 1 character that XML does not allow: " + chMsg},
		{Kind: Changed, Source: author, Message: "removed 1 character that XML does not allow: " + auMsg},
		{Kind: Changed, Source: term, Message: "removed 1 character that XML does not allow: " + teMsg},
		{Kind: Changed, Source: item, Message: "removed 2 characters that XML does not allow: " + it1 + ", " + it2},
	}
	got := rep.Notes()
	if len(got) != len(want) {
		t.Fatalf("Notes = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("Notes()[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}

	// The login of an author who is an email address is not named: the note shows the author by the ID.
	in = head +
		"<link>https://example.com</link>\n" +
		"<wp:author><wp:author_id>3</wp:author_id><wp:author_login>mary@example.org</wp:author_login>" +
		"<wp:author_email>mary@example.org</wp:author_email><wp:author_display_name>Ma" + soh + "ry</wp:author_display_name></wp:author>\n" +
		tail
	_, rep = readString(t, "site.xml", in)
	line, column := place(t, in, soh, 1)
	wantNote := Note{
		Kind:    Changed,
		Source:  Source{File: "site.xml", Line: line, Column: column, Record: "author", ID: 3},
		Message: fmt.Sprintf("removed 1 character that XML does not allow: U+0001 at %d:%d", line, column),
	}
	if got := rep.Notes(); len(got) != 1 || got[0] != wantNote {
		t.Errorf("Notes = %+v, want [%+v]", got, wantNote)
	}
	var text, js strings.Builder
	if err := rep.WriteText(&text); err != nil {
		t.Fatal(err)
	}
	if err := rep.WriteJSON(&js); err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("site.xml:%d:%d: changed: author 3: %s\n", line, column, wantNote.Message); text.String() != want {
		t.Errorf("WriteText = %q, want %q", text.String(), want)
	}
	if strings.Contains(text.String()+js.String(), "mary@example.org") {
		t.Errorf("the email address is in the report:\n%s\n%s", text.String(), js.String())
	}
}

func TestReadErrors(t *testing.T) {
	t.Run("a file with a problem", func(t *testing.T) {
		for _, in := range []string{
			"",
			"hello",
			head + "<item>\n<wp:post_id>1</wp:post_id>\n<wp:post_type>post</wp:post_type>\n" + tail,
			head + "<item>\n<wp:post_id>x</wp:post_id>\n<wp:post_type>post</wp:post_type>\n</item>\n" + tail,
		} {
			e, rep, err := Read(context.Background(), "site.xml", strings.NewReader(in))
			_, direct := wxr.Read(context.Background(), strings.NewReader(in), wxr.Options{})
			var we *wxr.Error
			if !errors.As(direct, &we) {
				t.Fatalf("wxr.Read(%q) = %v, want a *wxr.Error", in, direct)
			}
			var ce *content.Error
			if !errors.As(err, &ce) {
				t.Fatalf("Read(%q) = %v, want a *content.Error", in, err)
			}
			if want := (content.Error{File: "site.xml", Line: we.Line, Column: we.Column, Msg: we.Msg}); *ce != want {
				t.Errorf("Read(%q) = %+v, want %+v", in, *ce, want)
			}
			if want := fmt.Sprintf("site.xml:%d:%d: %s", we.Line, we.Column, we.Msg); err.Error() != want {
				t.Errorf("Read(%q).Error() = %q, want %q", in, err.Error(), want)
			}
			if e != nil || rep != nil {
				t.Errorf("Read(%q) = %v, %v with an error, want nil", in, e, rep)
			}
		}
	})
	t.Run("the error as it is written", func(t *testing.T) {
		_, _, err := Read(context.Background(), "empty.xml", strings.NewReader(""))
		if want := "empty.xml:1:1: not a WXR file: missing <rss>"; err == nil || err.Error() != want {
			t.Errorf("Read(empty) = %v, want %s", err, want)
		}
	})
	t.Run("a reader that fails", func(t *testing.T) {
		boom := errors.New("boom")
		e, rep, err := Read(context.Background(), "site.xml", iotest.ErrReader(boom))
		var ce *content.Error
		if !errors.Is(err, boom) || errors.As(err, &ce) || e != nil || rep != nil {
			t.Errorf("Read = %v, %v, %v; want the error of the reader, not a *content.Error", e, rep, err)
		}
	})
	t.Run("a canceled context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		e, rep, err := Read(ctx, "site.xml", strings.NewReader(head+tail))
		var ce *content.Error
		if !errors.Is(err, context.Canceled) || errors.As(err, &ce) || e != nil || rep != nil {
			t.Errorf("Read = %v, %v, %v; want context.Canceled", e, rep, err)
		}
	})
}

// metaOf returns the item whose ID is id, and its first postmeta that has key.
func metaOf(t *testing.T, e *wxr.Export, id int64, key string) (*wxr.Item, wxr.Meta) {
	t.Helper()
	it := e.Post(id)
	if it == nil {
		t.Fatalf("no item %d", id)
	}
	for _, m := range it.Meta {
		if m.Key == key {
			return it, m
		}
	}
	t.Fatalf("item %d has no postmeta %q", id, key)
	return nil, wxr.Meta{}
}

// phpString writes s as PHP does, with the length of its bytes.
func phpString(s string) string {
	return fmt.Sprintf("s:%d:\"%s\";", len(s), s)
}

// crlfMail is a mail as PHP serializes it when the body, and the footer if it has one, have CRLF, as a text box in a
// browser gives. PHP counts the CR in the lengths, and an XML parser removes it from the CDATA.
func crlfMail(withFooter bool) string {
	entries := phpString("recipient") + phpString("[_site_admin_email]") + phpString("body") + phpString("line 1\r\nline 2\r\nline 3")
	n := 2
	if withFooter {
		entries += phpString("footer") + phpString("a\r\nb")
		n++
	}
	return fmt.Sprintf("a:%d:{%s%sb:1;}", n+1, entries, phpString("active"))
}
