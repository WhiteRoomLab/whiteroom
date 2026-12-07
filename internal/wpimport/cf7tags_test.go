package wpimport

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParseFormTags(t *testing.T) {
	for _, tt := range []struct {
		name string
		in   string
		want []formTag
	}{
		{name: "no tag", in: "<p>plain [ text ] and [1] and [-x]</p>"},
		{name: "required star", in: "[text* your-name]", want: []formTag{
			{Type: "text", Required: true, Name: "your-name", Start: 0, End: 17}}},
		{name: "options", in: `<p>[email your-email autocomplete:email class:wide]</p>`, want: []formTag{
			{Type: "email", Name: "your-email", Options: []string{"autocomplete:email", "class:wide"}, Start: 3, End: 51}}},
		{name: "quoted values of both kinds", in: `[radio r "one two" 'three "x"' "a|b"]`, want: []formTag{
			{Type: "radio", Name: "r", Values: []string{"one two", `three "x"`, "a|b"}, Start: 0, End: 37}}},
		{name: "a tag without a name", in: `[submit "Send now"]`, want: []formTag{
			{Type: "submit", Name: "", Values: []string{"Send now"}, Start: 0, End: 19}}},
		{name: "a tag with a line break between options", in: "[text\nname\n  maxlength:5]", want: []formTag{
			{Type: "text", Name: "name", Options: []string{"maxlength:5"}, Start: 0, End: 25}}},
		{name: "an enclosing tag", in: `[acceptance a optional]I agree to <a href="/p/">the policy</a>.[/acceptance] [submit]`, want: []formTag{
			{Type: "acceptance", Name: "a", Options: []string{"optional"}, Content: `I agree to <a href="/p/">the policy</a>.`, Start: 0, End: 76},
			{Type: "submit", Start: 77, End: 85},
		}},
		{name: "an acceptance tag with no closing tag", in: `[acceptance a "I agree"]`, want: []formTag{
			{Type: "acceptance", Name: "a", Values: []string{"I agree"}, Start: 0, End: 24}}},
		{name: "an escaped tag", in: "[[text a]] [text b]", want: []formTag{{Type: "text", Name: "b", Start: 11, End: 19}}},
		{name: "an escape without its end", in: "[[text a] [text b]", want: []formTag{{Type: "text", Name: "b", Start: 10, End: 18}}},
		{name: "an unterminated tag", in: "[text a", want: nil},
		{name: "a quote with no closing quote before the ]", in: `[text a "b] [text c]`, want: []formTag{
			{Type: "text", Invalid: true, Start: 0, End: 11}, {Type: "text", Name: "c", Start: 12, End: 20}}},
		{name: "a ] in quotes ends the tag", in: `[radio r "a]b" "c"]`, want: []formTag{{Type: "radio", Invalid: true, Start: 0, End: 12}}},
		{name: "a ] in single quotes ends the tag", in: `[radio r 'x' 'a]b'] [text t]`, want: []formTag{
			{Type: "radio", Invalid: true, Start: 0, End: 16}, {Type: "text", Name: "t", Start: 20, End: 28}}},
		{name: "an unclosed value in an email tag", in: `[email* e "x@y]`, want: []formTag{{Type: "email", Required: true, Invalid: true, Start: 0, End: 15}}},
		{name: "an option after a value", in: `[select s "a" multiple]`, want: []formTag{{Type: "select", Invalid: true, Start: 0, End: 23}}},
		{name: "a character that no option has", in: `[text a<b] [text c;d] [text e,f]`, want: []formTag{
			{Type: "text", Invalid: true, Start: 0, End: 10}, {Type: "text", Invalid: true, Start: 11, End: 21}, {Type: "text", Invalid: true, Start: 22, End: 32}}},
		{name: "a name with a colon, and values with a bar", in: `[text your:nick] [select topic "A|a" "B|b"] [radio r "a""b" 'c']`, want: []formTag{
			{Type: "text", Name: "your:nick", Start: 0, End: 16},
			{Type: "select", Name: "topic", Values: []string{"A|a", "B|b"}, Start: 17, End: 43},
			{Type: "radio", Name: "r", Values: []string{"a", "b", "c"}, Start: 44, End: 64}}},
		{name: "a value that follows a word at once", in: `[radio r"a"]`, want: []formTag{{Type: "radio", Name: "r", Values: []string{"a"}, Start: 0, End: 12}}},
		{name: "a non-breaking space and a zero-width space are spaces", in: "[text a\u00a0b\u200bc]", want: []formTag{
			{Type: "text", Name: "a", Options: []string{"b", "c"}, Start: 0, End: 15}}},
		{name: "a nested bracket", in: "[text [a] b]", want: []formTag{{Type: "text", Invalid: true, Start: 0, End: 9}}},
		{name: "an enclosing tag with a tag in it", in: `<label>[acceptance a] I agree [text b] [/acceptance]</label>`, want: []formTag{
			{Type: "acceptance", Name: "a", Start: 7, End: 21}, {Type: "text", Name: "b", Start: 30, End: 38}}},
		{name: "a closing tag with no opening tag", in: `[/acceptance] [text a]`, want: []formTag{{Type: "text", Name: "a", Start: 14, End: 22}}},
		{name: "the type must be followed by a space or ]", in: "[text/ a] [text*x]", want: nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, more := parseFormTags(tt.in)
			if more {
				t.Error("more = true")
			}
			if len(got) == 0 && len(tt.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("parseFormTags(%q) = %+v, want %+v", tt.in, got, tt.want)
			}
		})
	}
}

func TestParseFormTagsLimit(t *testing.T) {
	got, more := parseFormTags(strings.Repeat("[text a]", maxFormTags))
	if len(got) != maxFormTags || more {
		t.Errorf("%d tags, more %t, want %d and false", len(got), more, maxFormTags)
	}
	got, more = parseFormTags(strings.Repeat("[text a]", maxFormTags+5))
	if len(got) != maxFormTags || !more {
		t.Errorf("%d tags, more %t, want %d and true", len(got), more, maxFormTags)
	}
}

func TestParseFormTagsLarge(t *testing.T) {
	const size = 1 << 20
	for _, unit := range []string{"[a ", "[[", "[acceptance a]", "[a [a ]", "[a \"", "[a b"} {
		s := strings.Repeat(unit, size/len(unit))
		start := time.Now()
		tags, _ := parseFormTags(s)
		t.Logf("%d bytes of %q: %d tags, %v", len(s), unit, len(tags), time.Since(start))
		if d := time.Since(start); d > time.Second {
			t.Errorf("parseFormTags of %d bytes of %q took %v, want it linear", len(s), unit, d)
		}
	}
}

func FuzzFormTags(f *testing.F) {
	for _, s := range []string{
		"", "[", "[[", "]]", "[text a]", "[text* a minlength:3 \"x\"]", "[[text a]]", "[acceptance a]x[/acceptance]",
		"[acceptance a]x", "[radio r \"a|b\" 'c']", "[text a", "[text [a] b]", "[submit]", "<label>x [text a]</label>",
		strings.Repeat("[", 50), "[a \"b", "[a*]", "[a*b]",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		tags, _ := parseFormTags(s)
		prev := 0
		for _, tag := range tags {
			if tag.Start < prev || tag.End <= tag.Start || tag.End > len(s) {
				t.Fatalf("tag %+v of %q has offsets out of order or out of the input (previous end %d)", tag, s, prev)
			}
			if got := s[tag.Start:tag.End]; got[0] != '[' || got[len(got)-1] != ']' {
				t.Fatalf("s[%d:%d] = %q does not start with [ and end with ]", tag.Start, tag.End, got)
			}
			prev = tag.End
		}
	})
}
