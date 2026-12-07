package wpimport

import "strings"

// maxFormTags is the number of form tags that parseFormTags reads in one template.
const maxFormTags = 1000

// formTag is a tag of the template of a form of Contact Form 7, such as [text* your-name minlength:3 "default"].
type formTag struct {
	Type     string   // without the "*"
	Required bool     // the "*" after the type
	Name     string   // the first option that is not quoted
	Options  []string // the other options that are not quoted, such as "autocomplete:name"
	Values   []string // the quoted strings, without their quotes
	Content  string   // between the tag and its closing tag, for the types that have one
	// Start and End are the offsets in the template of the first byte of the tag and of the byte after its last, which
	// is the "]" of the closing tag if it has one.
	Start, End int
}

// enclosingTags are the types of the tags that can enclose text: [acceptance name]text[/acceptance].
var enclosingTags = map[string]bool{"acceptance": true}

// parseFormTags returns the tags of s in order, and whether it left some out because s has more than maxFormTags.
// "[[" starts text that is not a tag, up to "]]". A "[" that does not start a tag is text.
func parseFormTags(s string) (tags []formTag, more bool) {
	for i := 0; i < len(s); {
		if s[i] != '[' {
			i++
			continue
		}
		if i+1 < len(s) && s[i+1] == '[' {
			if end := strings.Index(s[i+2:], "]]"); end >= 0 {
				i += 2 + end + 2
			} else {
				i += 2
			}
			continue
		}
		tag, ok := parseFormTag(s, i)
		if !ok {
			i++
			continue
		}
		if len(tags) == maxFormTags {
			return tags, true
		}
		if enclosingTags[tag.Type] {
			closing := "[/" + tag.Type + "]"
			if n := strings.Index(s[tag.End:], closing); n >= 0 {
				tag.Content = s[tag.End : tag.End+n]
				tag.End += n + len(closing)
			}
		}
		tags = append(tags, tag)
		i = tag.End
	}
	return tags, false
}

// parseFormTag reads the tag that starts at s[start], which is "[".
func parseFormTag(s string, start int) (formTag, bool) {
	i := start + 1
	if i >= len(s) || !asciiLetter(rune(s[i])) {
		return formTag{}, false
	}
	typeStart := i
	for i < len(s) && (asciiLetter(rune(s[i])) || asciiDigit(rune(s[i])) || s[i] == '_' || s[i] == '-' || s[i] == ':' || s[i] == '.') {
		i++
	}
	tag := formTag{Type: s[typeStart:i], Start: start}
	if i < len(s) && s[i] == '*' {
		tag.Required = true
		i++
	}
	if i >= len(s) || (s[i] != ']' && !isSpaceByte(s[i])) {
		return formTag{}, false
	}
	first := true
	for {
		for i < len(s) && isSpaceByte(s[i]) {
			i++
		}
		if i >= len(s) {
			return formTag{}, false
		}
		c := s[i]
		if c == ']' {
			tag.End = i + 1
			return tag, true
		}
		if c == '"' || c == '\'' {
			n := strings.IndexByte(s[i+1:], c)
			if n < 0 {
				return formTag{}, false
			}
			tag.Values = append(tag.Values, s[i+1:i+1+n])
			i += n + 2
			continue
		}
		j := i
		for j < len(s) && s[j] != ']' && !isSpaceByte(s[j]) {
			j++
		}
		if word := s[i:j]; first {
			tag.Name = word
			first = false
		} else {
			tag.Options = append(tag.Options, word)
		}
		i = j
	}
}

func isSpaceByte(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f'
}
