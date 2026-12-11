package wpimport

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/phpserialize"
	"github.com/WhiteRoomLab/whiteroom/internal/wxr"
)

func TestUnserialize(t *testing.T) {
	e, _ := readSample(t, "wordpress-6.xml")
	rep := NewReport(Info{})
	read := func(id int64, key string) phpserialize.Value {
		t.Helper()
		it, m := metaOf(t, e, id, key)
		v, err := Unserialize(rep, ItemSource("wordpress-6.xml", it), m)
		if err != nil {
			t.Fatalf("Unserialize(%s of %d) = %v", key, id, err)
		}
		return v
	}

	v := read(14, "_wp_attachment_metadata")
	if got, ok := v.Lookup("original_image"); v.Kind != phpserialize.Array || !ok || got.Str != "photo.jpg" {
		t.Errorf("_wp_attachment_metadata = %+v; want an array with original_image photo.jpg", v)
	}
	if sizes, _ := v.Lookup("sizes"); len(sizes.Array) != 2 {
		t.Errorf("sizes = %+v, want 2 sizes", sizes)
	}

	v = read(17, "_mail")
	if got, ok := v.Lookup("recipient"); v.Kind != phpserialize.Array || !ok || got.Str != "[_site_admin_email]" {
		t.Errorf("_mail = %+v; want an array with recipient [_site_admin_email]", v)
	}
	if body, _ := v.Lookup("body"); !strings.Contains(body.Str, "\n[your-message]\n") {
		t.Errorf("body = %q, want the message with its line breaks", body.Str)
	}

	v = read(15, "_menu_item_classes")
	if v.Kind != phpserialize.Array || len(v.Array) != 1 || v.Array[0].Key.Int != 0 || v.Array[0].Value.Kind != phpserialize.String || v.Array[0].Value.Str != "" {
		t.Errorf("_menu_item_classes = %+v, want a list of one empty string", v)
	}

	for _, tt := range []struct {
		id   int64
		key  string
		want string
	}{
		{14, "_wp_attached_file", "2026/10/photo-scaled.jpg"},
		{10, "_thumbnail_id", "14"},
		{10, "_edit_last", "2"},
		{17, "_additional_settings", ""},
		{17, "_hash", "d3b2c4e5f6a7b8c9d0e1f2a3b4c5d6e7f8a9b0c1"},
		{15, "_menu_item_menu_item_parent", "0"},
	} {
		got := read(tt.id, tt.key)
		if got.Kind != phpserialize.String || got.Str != tt.want {
			t.Errorf("%s of %d = %+v, want the string %q", tt.key, tt.id, got, tt.want)
		}
	}
	form := read(17, "_form")
	if form.Kind != phpserialize.String || !strings.Contains(form.Str, "[text* your-name]") {
		t.Errorf("_form = %+v, want the text as written", form)
	}
	if got := rep.Notes(); len(got) != 0 {
		t.Errorf("the report has %+v after reading values that are strict, want nothing", got)
	}
}

func TestUnserializeSpaceAndNesting(t *testing.T) {
	src := Source{File: "a.xml", Record: "item", ID: 1}
	rep := NewReport(Info{})
	str := func(s string) phpserialize.Value { return phpserialize.Value{Kind: phpserialize.String, Str: s} }
	tests := []struct {
		name  string
		value string
		want  phpserialize.Value
	}{
		{"not serialized", "  hello\n", str("  hello\n")},
		{"nothing", "", str("")},
		{"white space only", " \n", str(" \n")},
		{"an integer as text", "14", str("14")},
		{"null with space around", " \t\r\n\v\x00N;\x00\n", phpserialize.Value{Kind: phpserialize.Null}},
		{"an array with space around", "\n\t a:1:{i:0;s:1:\"x\";}\r\n", phpserialize.Value{Kind: phpserialize.Array, Array: []phpserialize.Entry{
			{Key: phpserialize.Value{Kind: phpserialize.Int}, Value: str("x")},
		}}},
		{"a serialized value in a string", `s:12:"a:1:{i:0;N;}";`, str("a:1:{i:0;N;}")},
		{"a serialized value in a serialized string", `s:20:"s:12:"a:1:{i:0;N;}";";`, str(`s:12:"a:1:{i:0;N;}";`)},
		{"form feed is not space", "\fN;", str("\fN;")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Unserialize(rep, src, wxr.Meta{Key: "k", Value: tt.value})
			if err != nil {
				t.Fatal(err)
			}
			if fmt.Sprintf("%+v", got) != fmt.Sprintf("%+v", tt.want) {
				t.Errorf("Unserialize(%q) = %+v, want %+v", tt.value, got, tt.want)
			}
		})
	}
	if got := rep.Notes(); len(got) != 0 {
		t.Errorf("the report has %+v, want nothing", got)
	}
}

func TestUnserializeCRLF(t *testing.T) {
	for _, tt := range []struct {
		name       string
		withFooter bool
		count      string // the number of strings in the message
		footer     string
	}{
		{"one string", false, "1 string", ""},
		{"two strings", true, "2 strings", "a\nb"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			in := head + "<link>https://example.com</link>\n" +
				"<item>\n<title>Contact</title>\n<wp:post_id>17</wp:post_id>\n<wp:post_type>wpcf7_contact_form</wp:post_type>\n" +
				"<wp:postmeta>\n<wp:meta_key>_mail</wp:meta_key>\n<wp:meta_value><![CDATA[" + crlfMail(tt.withFooter) + "]]></wp:meta_value>\n</wp:postmeta>\n</item>\n" + tail
			if !strings.Contains(in, "\r\n") {
				t.Fatal("the WXR has no CRLF")
			}
			e, _ := readString(t, "site.xml", in)
			it, m := metaOf(t, e, 17, "_mail")
			if strings.Contains(m.Value, "\r") {
				t.Fatalf("the value has a CR: %q", m.Value)
			}
			if _, err := phpserialize.Unserialize(m.Value); err == nil {
				t.Fatalf("Unserialize(%q) succeeded, want the lengths to be wrong", m.Value)
			}

			rep := NewReport(Info{})
			v, err := Unserialize(rep, ItemSource("site.xml", it), m)
			if err != nil {
				t.Fatalf("Unserialize = %v", err)
			}
			if got, _ := v.Lookup("recipient"); got.Str != "[_site_admin_email]" {
				t.Errorf("recipient = %q", got.Str)
			}
			if got, _ := v.Lookup("body"); got.Str != "line 1\nline 2\nline 3" {
				t.Errorf("body = %q, want the lines with LF", got.Str)
			}
			if got, _ := v.Lookup("footer"); got.Str != tt.footer {
				t.Errorf("footer = %q, want %q", got.Str, tt.footer)
			}
			line, column := place(t, in, "<wp:postmeta>", 1)
			want := Note{
				Kind:   Changed,
				Source: Source{File: "site.xml", Line: line, Column: column, Record: "item", ID: 17, Type: "wpcf7_contact_form", Name: "Contact", Meta: "_mail"},
				Message: "read the serialized value by counting the LF line breaks in " + tt.count +
					" as CRLF (XML turns CRLF into LF); the line breaks are kept as LF",
			}
			if got := rep.Notes(); len(got) != 1 || got[0] != want {
				t.Errorf("Notes = %+v, want [%+v]", got, want)
			}

			// A nil report only means that nothing is recorded.
			v, err = Unserialize(nil, ItemSource("site.xml", it), m)
			if err != nil {
				t.Fatalf("Unserialize(nil) = %v", err)
			}
			if got, _ := v.Lookup("body"); got.Str != "line 1\nline 2\nline 3" {
				t.Errorf("body without a report = %q", got.Str)
			}
		})
	}
}

func TestUnserializeErrors(t *testing.T) {
	nested := func(n int) string { return strings.Repeat("a:1:{i:0;", n) + "N;" + strings.Repeat("}", n) }
	long := phpString(strings.Repeat("a", phpserialize.MaxBytes))
	tests := []struct {
		name  string
		value string
		want  string
	}{
		{"33 levels", nested(33), `a.xml:3:5: the value of "k": byte 288: arrays are nested too deeply: more than 32 levels`},
		{"33 levels with space before", "  \n" + nested(33), `a.xml:3:5: the value of "k": byte 291: arrays are nested too deeply: more than 32 levels`},
		{"33 levels with space after", nested(33) + " \n", `a.xml:3:5: the value of "k": byte 288: arrays are nested too deeply: more than 32 levels`},
		{"a length that is too long", `s:9:"abc";`, `a.xml:3:5: the value of "k": byte 2: string is longer than the rest of the input`},
		{"a length that is too short", `s:2:"abc";`, `a.xml:3:5: the value of "k": byte 7: expected '"', found 'c'`},
		{"a missing value", `a:1:{s:1:"x";}`, `a.xml:3:5: the value of "k": byte 13: unexpected '}'`},
		{"an object", `O:8:"stdClass":0:{}`, `a.xml:3:5: the value of "k": byte 0: objects are not supported`},
		{"a value that is too long", long, fmt.Sprintf(`a.xml:3:5: the value of "k": byte 1048576: too long: %d bytes (max 1048576)`, len(long))},
		// The length 6 is that of the bytes a, CR, LF, b, LF, c, and the CR is gone, so that no length ends the string.
		{"CRLF and LF in a string", "a:1:{s:1:\"k\";s:6:\"a\nb\nc\";}", `a.xml:3:5: the value of "k": byte 24: expected '"', found ';'`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rep := NewReport(Info{})
			m := wxr.Meta{Pos: wxr.Pos{Line: 3, Column: 5}, Key: "k", Value: tt.value}
			v, err := Unserialize(rep, Source{File: "a.xml", Record: "item", ID: 1}, m)
			var ce *content.Error
			if !errors.As(err, &ce) {
				t.Fatalf("Unserialize = %+v, %v; want a *content.Error", v, err)
			}
			if err.Error() != tt.want {
				t.Errorf("Unserialize error = %q, want %q", err.Error(), tt.want)
			}
			if ce.File != "a.xml" || ce.Line != 3 || ce.Column != 5 || ce.Path != "" {
				t.Errorf("Unserialize error = %+v, want a.xml 3:5 with no path", *ce)
			}
			if v.Kind != phpserialize.Null || len(rep.Notes()) != 0 {
				t.Errorf("Unserialize = %+v with an error and %d notes, want the zero Value and none", v, len(rep.Notes()))
			}
		})
	}
}

// TestUnserializeBytePosition checks that the byte of the error counts from the start of the value as it is written,
// also after the space that is trimmed from its start, by finding the byte where the strict reader stops.
func TestUnserializeBytePosition(t *testing.T) {
	for _, lead := range []string{"", " ", "\n\n", " \t\r\n\v\x00"} {
		in := lead + `a:2:{s:1:"a";i:1;s:1:"b";X}` + "\n"
		_, strict := phpserialize.Unserialize(strings.Trim(in, phpSpace))
		var pe *phpserialize.Error
		if !errors.As(strict, &pe) {
			t.Fatal(strict)
		}
		_, err := Unserialize(nil, Source{File: "a.xml"}, wxr.Meta{Pos: wxr.Pos{Line: 1, Column: 1}, Key: "k", Value: in})
		want := fmt.Sprintf(`a.xml:1:1: the value of "k": byte %d: %s`, len(lead)+pe.Offset, pe.Msg)
		if err == nil || err.Error() != want {
			t.Errorf("Unserialize(%q) = %v, want %s", in, err, want)
		}
		if in[len(lead)+pe.Offset] != 'X' {
			t.Errorf("the byte %d of %q is %q, want X", len(lead)+pe.Offset, in, in[len(lead)+pe.Offset])
		}
	}
}
