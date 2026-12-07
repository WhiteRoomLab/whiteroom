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
	// Invalid is set for a tag whose text after the type does not have the shape that Contact Form 7 reads (see
	// parseFormAtts), which gives such a tag no name: the old site showed nothing for it. It has no name, options and values.
	Invalid bool
	// Start and End are the offsets in the template of the first byte of the tag and of the byte after its last, which
	// is the "]" of the closing tag if it has one.
	Start, End int
}

// enclosingTags are the types of the tags that can enclose text: [acceptance name]text[/acceptance].
var enclosingTags = map[string]bool{"acceptance": true}

// parseFormTags returns the tags of s in order, and whether it left some out because s has more than maxFormTags.
// "[[" starts text that is not a tag, up to "]]". A "[" that does not start a tag is text. A tag ends at the first "]"
// after its type, even inside quotes, as the tag pattern of Contact Form 7 does. When no "]" follows a "[", no later tag can
// end either. The content of an enclosing tag has no "[", so its closing tag is looked for only before the next "[".
func parseFormTags(s string) (tags []formTag, more bool) {
	last := strings.LastIndexByte(s, ']')
	noEscapeEnd := false
	for i := 0; i < last; {
		if s[i] != '[' {
			i++
			continue
		}
		if i+1 < len(s) && s[i+1] == '[' {
			end := -1
			if !noEscapeEnd {
				end = strings.Index(s[i+2:], "]]")
			}
			if end >= 0 {
				i += 2 + end + 2
			} else {
				noEscapeEnd = true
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
		if enclosingTags[tag.Type] && !tag.Invalid {
			closing := "[/" + tag.Type + "]"
			if n := strings.IndexByte(s[tag.End:], '['); n >= 0 && strings.HasPrefix(s[tag.End+n:], closing) {
				tag.Content = s[tag.End : tag.End+n]
				tag.End += n + len(closing)
			}
		}
		tags = append(tags, tag)
		i = tag.End
	}
	return tags, false
}

// parseFormTag reads the tag that starts at s[start], which is "[". It looks for the "]" only after it has checked the
// type, so that a "[" that starts no tag costs no more than its type.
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
	n := strings.IndexByte(s[i:], ']')
	if n < 0 {
		return formTag{}, false
	}
	tag.End = i + n + 1
	if !parseFormAtts(&tag, s[i:i+n]) {
		tag.Invalid = true
		tag.Name, tag.Options, tag.Values = "", nil, nil
	}
	return tag, true
}

var attSpaces = strings.NewReplacer("\u00a0", " ", "\u200b", " ")

// attWordByte reports whether c can be in an option of a tag, as Contact Form 7 reads it.
func attWordByte(c byte) bool {
	return asciiLetter(rune(c)) || asciiDigit(rune(c)) || strings.IndexByte("-+*=:.!?#$&@_/|%", c) >= 0
}

// parseFormAtts reads the text of a tag after its type: the options, separated by white space, the first of which is the name,
// and then the quoted values. It is false if the text is not of that shape.
func parseFormAtts(tag *formTag, text string) bool {
	text = strings.TrimSpace(attSpaces.Replace(text))
	first, inValues := true, false
	for j := 0; j < len(text); {
		c := text[j]
		switch {
		case isSpaceByte(c):
			j++
		case c == '"' || c == '\'':
			k := strings.IndexByte(text[j+1:], c)
			if k < 0 {
				return false
			}
			inValues = true
			tag.Values = append(tag.Values, text[j+1:j+1+k])
			j += k + 2
		case inValues || !attWordByte(c):
			return false
		default:
			k := j
			for k < len(text) && attWordByte(text[k]) {
				k++
			}
			if k < len(text) && !isSpaceByte(text[k]) && text[k] != '"' && text[k] != '\'' {
				return false
			}
			if first {
				tag.Name = text[j:k]
				first = false
			} else {
				tag.Options = append(tag.Options, text[j:k])
			}
			j = k
		}
	}
	return true
}

func isSpaceByte(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f'
}
