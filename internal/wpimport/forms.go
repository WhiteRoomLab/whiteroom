package wpimport

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/html"
	"github.com/WhiteRoomLab/whiteroom/internal/phpserialize"
	"github.com/WhiteRoomLab/whiteroom/internal/wxr"
)

// madeForm is a form that Forms made, which Entries may still change: it takes out the policy that names an entry that
// it does not import.
type madeForm struct {
	it   *wxr.Item
	form *content.Form
}

// Forms makes the forms (6.6.5) of the forms of Contact Form 7 in the WXR (items of the type wpcf7_contact_form) in the
// default language of site, in the order of the WXR, and records each as the entity that the form blocks of the bodies
// refer to (6.10.1). A form is not split by language, also if Polylang translated it: each item is one form. Its texts are
// in the default language, and a site of more languages has the same texts in each of them (recorded once for each form for
// review), as a form has its texts in every language. A consent has the privacy policy in each language that the page of its
// link has an imported translation of Polylang in. A form with no field that can be imported is not made, and the shortcodes and blocks that use it stay
// legacy. s gives the addresses of the special mail tags in the recipients (Settings.MailTags), and may be nil. What it
// leaves out or changes is recorded in the report, which has no email address.
//
// Call it once, after PlanEntries and Site and before Entries, because Body looks the forms up and a consent can link
// to an entry. Entries takes the link out of a consent if it does not import the entry (it can still leave out an entry
// that PlanEntries planned), so write the forms after Entries: the slice that Forms returns is the one that Entries
// changes. Entries takes the policy that it leaves out from the maps of the fields in place, and those maps are shared
// by the copies of a form, so a caller that copies the forms still gets what Entries changes. A form that does not pass
// validation is not made, and recorded. The error is for what should not happen, such as a default language that is not
// a language code, or two items that get the same ID.
func (imp *Import) Forms(site *content.Site, s *Settings) ([]content.Form, error) {
	if site == nil {
		return nil, errors.New("the settings of the site are needed to make forms")
	}
	if err := content.CheckLanguage(site.DefaultLanguage); err != nil {
		return nil, fmt.Errorf("the default language of the site: %w", err)
	}
	if imp.WXR == nil {
		return nil, errors.New("the WXR is needed to make forms")
	}
	var mailTags map[string]string
	if s != nil {
		mailTags = s.MailTags
	}
	imp.madeForms = nil
	var forms []content.Form
	var items []*wxr.Item
	for _, it := range imp.index().contactForms() {
		if why := discardedStatus(it.Status); why != "" {
			imp.Report.addNoAt(Note{Kind: Skipped, Source: ItemSource(imp.File, it), Message: "the form is not imported: " + why})
			continue
		}
		c := &formConv{imp: imp, site: site, lang: site.DefaultLanguage, mailTags: mailTags, it: it, src: ItemSource(imp.File, it)}
		form, ok, err := c.convert()
		if err != nil {
			return nil, err
		}
		if ok {
			forms = append(forms, form)
			items = append(items, it)
		}
	}
	for i := range forms {
		imp.madeForms = append(imp.madeForms, madeForm{it: items[i], form: &forms[i]})
	}
	return forms, nil
}

// leaveOutPolicies takes the entry with the ID id, which is not imported, out of the consent fields of the forms that Forms
// made, and records it.
func (imp *Import) leaveOutPolicies(id string) {
	for _, m := range imp.madeForms {
		for i := range m.form.Fields {
			f := &m.form.Fields[i]
			for lang, to := range f.Policy {
				if to != id {
					continue
				}
				delete(f.Policy, lang)
				if len(f.Policy) == 0 {
					f.Policy = nil
				}
				imp.Report.addNoAt(Note{
					Kind: Skipped, Source: ItemSource(imp.File, m.it),
					Message: "the link to the privacy policy is not imported: the page is not imported",
					Target:  documentTarget(content.RefForm, m.form.ID, "/fields/"+strconv.Itoa(i)+"/policy"),
				})
			}
		}
	}
}

// formConv makes the form of one item.
type formConv struct {
	imp      *Import
	site     *content.Site
	lang     string
	mailTags map[string]string
	it       *wxr.Item
	src      Source
	id       string
	notes    []Note
	// groupEntries has, for each translation group of posts that a consent names, the ID of the entry in each language code.
	groupEntries map[*plGroup]map[string]string
}

// note adds a note about the form: at pointer in its document if pointer is not empty, and about the postmeta key if it
// is not empty.
func (c *formConv) note(kind Kind, key, pointer, format string, args ...any) {
	src := c.src
	if key != "" {
		if m, ok := firstMeta(c.it.Meta, key); ok {
			src = MetaSource(src, m)
		}
	}
	e := Note{Kind: kind, Source: src, Message: noAt(fmt.Sprintf(format, args...))}
	if pointer != "" {
		e.Target = documentTarget(content.RefForm, c.id, pointer)
	}
	c.notes = append(c.notes, e)
}

// array reads the postmeta key as a PHP array. ok is false if there is none, and also if the value cannot be read, which it
// records, with what the form has instead.
func (c *formConv) array(key, instead string) (v phpserialize.Value, ok, unreadable bool) {
	m, found := firstMeta(c.it.Meta, key)
	if !found {
		return phpserialize.Value{}, false, false
	}
	v, err := Unserialize(c.imp.Report, c.src, m)
	if err != nil {
		msg := err.Error()
		var ce *content.Error
		if errors.As(err, &ce) {
			msg = ce.Msg
		}
		c.note(Skipped, key, "", "%s; %s", msg, instead)
		return phpserialize.Value{}, false, true
	}
	return v, v.Kind == phpserialize.Array, false
}

// phpField returns the string at key of the array v, or "".
func phpField(v phpserialize.Value, key string) string {
	if e, ok := v.Lookup(key); ok && e.Kind == phpserialize.String {
		return strings.ToValidUTF8(e.Str, string(rune(0xFFFD)))
	}
	return ""
}

// phpTrue reports whether v is true as PHP sees it.
func phpTrue(v phpserialize.Value) bool {
	switch v.Kind {
	case phpserialize.Bool:
		return v.Bool
	case phpserialize.Int:
		return v.Int != 0
	case phpserialize.Float:
		return v.Float != 0
	case phpserialize.String:
		return v.Str != "" && v.Str != "0"
	case phpserialize.Array:
		return len(v.Array) > 0
	case phpserialize.Null:
	}
	return false
}

// convert makes the form, and reports whether it is made. It adds to the report only what is about a form that is made,
// and for one that is not, what the tags that it could not import were.
func (c *formConv) convert() (content.Form, bool, error) {
	imp, it := c.imp, c.it
	c.id = imp.IDs.NewID(content.RefForm, PostObject(it).key())

	title, replaced := oneLine(decodeRefs(it.Title))
	title = content.NormalizeLine(title)
	switch {
	case title == "" || len(title) > content.MaxTextBytes:
		title = strconv.FormatInt(it.ID, 10)
		c.note(Changed, "", "/title", "the form has no title that can be used; its post ID is the title here")
	case replaced:
		c.note(Changed, "", "/title", "line breaks and tabs in the title are spaces here")
	}

	template, _ := it.Meta.Get("_form")
	fields, submit, lost := c.fields(template)
	if len(fields) == 0 {
		c.noteLost("_form", lost)
		for _, e := range c.notes {
			if e.Source.Meta == "_form" {
				e.Target = Target{}
				imp.Report.addNoAt(e)
			}
		}
		imp.Report.addNoAt(Note{Kind: Skipped, Source: c.src, Message: "the form is not imported: it has no field that whiteroom can import"})
		return content.Form{}, false, nil
	}
	c.noteLost("_form", lost)

	form := content.Form{ID: c.id, Title: title, Fields: fields}
	form.SubmitLabel = content.Localized{c.lang: submit}
	form.Message = content.Localized{c.lang: c.message()}
	form.Notify = c.notify()
	c.spread(&form)
	form.Normalize()
	if err := form.Validate(c.site, imp.Ref); err != nil {
		imp.Report.addNoAt(Note{Kind: Skipped, Source: c.src, Message: noAt("the form is not imported: " + clip(errorText(err), maxFormErrorText))})
		return content.Form{}, false, nil
	}
	if _, err := imp.IDs.Assign(PostObject(it), content.RefForm); err != nil {
		return content.Form{}, false, err
	}
	imp.AddRef(content.RefForm, c.id, content.Ref{})
	for _, e := range c.notes {
		imp.Report.addNoAt(e)
	}
	return form, true, nil
}

// spread gives the texts of the form, which are in the default language, to the other languages of the site too, as a form has
// its texts in each language (6.6.5), and records it once for review. The policies have their own translations.
func (c *formConv) spread(form *content.Form) {
	others := slices.DeleteFunc(slices.Clone(c.site.Languages), func(code string) bool { return code == c.lang })
	if len(others) == 0 {
		return
	}
	fill := func(l content.Localized) {
		text, ok := l[c.lang]
		if !ok {
			return
		}
		for _, code := range others {
			if _, has := l[code]; !has {
				l[code] = text
			}
		}
	}
	fill(form.SubmitLabel)
	fill(form.Message)
	for i := range form.Fields {
		f := &form.Fields[i]
		fill(f.Label)
		for j := range f.Options {
			fill(f.Options[j].Label)
		}
	}
	quoted := make([]string, len(others))
	for i, code := range others {
		quoted[i] = strconv.Quote(code)
	}
	c.notes = append(c.notes, Note{Kind: Review, Source: c.src, Target: documentTarget(content.RefForm, c.id, ""), Message: noAt(fmt.Sprintf(
		"Contact Form 7 has one text for each part of the form, so the submit button, the labels of the fields and the options, and the message after sending "+
			"are the same in %s as in %s; translate them", shownList(quoted), strconv.Quote(c.lang)))})
}

// noteLost records the tags and options that are not imported, in one note.
func (c *formConv) noteLost(key string, lost []string) {
	if len(lost) == 0 {
		return
	}
	c.note(Skipped, key, "", "the tags and options of the template are not imported: %s; whiteroom has no such settings", shownList(lost))
}

// maxFormErrorText is the length of the reason that the report gives when a form does not pass validation.
const maxFormErrorText = 300

// shownList lists the items, the first maxLostShown, and the number of the others.
func shownList(items []string) string {
	shown := items[:min(len(items), maxLostShown)]
	s := strings.Join(shown, ", ")
	if more := len(items) - len(shown); more > 0 {
		s += fmt.Sprintf(", and %d more", more)
	}
	return s
}

var fieldTypes = map[string]content.FormFieldType{
	"text": content.FormText, "email": content.FormEmail, "tel": content.FormTel, "textarea": content.FormTextarea,
	"select": content.FormSelect, "radio": content.FormRadio, "checkbox": content.FormCheckbox, "acceptance": content.FormConsent,
}

// fields makes the fields of the tags of the template, and finds the text of the submit button (the default one if the
// template has none). lost lists the tags and options that are not imported.
func (c *formConv) fields(template string) (fields []content.FormField, submit string, lost []string) {
	tags, more := parseFormTags(template)
	if more {
		c.note(Skipped, "_form", "", "the template has more than %d tags; the others are not imported", maxFormTags)
	}
	labels, labelErr := formLabels(template, tags)
	if labelErr != nil {
		c.note(Review, "_form", "", "the template is too complex to read as HTML; the names are the labels of the fields here")
	}
	used := make(map[string]bool)
	haveSubmit := false
	for i, tag := range tags {
		kind := strings.ToLower(tag.Type)
		if tag.Invalid {
			lost = append(lost, tag.Type+" (not a valid tag)")
			continue
		}
		if kind == "submit" {
			if haveSubmit {
				lost = append(lost, "submit (more than one)")
				continue
			}
			haveSubmit = true
			if len(tag.Values) > 0 {
				if s, _ := oneLine(tag.Values[0]); content.NormalizeLine(s) != "" && len(s) <= content.MaxTextBytes {
					submit = content.NormalizeLine(s)
				}
			}
			if keys := optionKeys(append([]string{tag.Name}, tag.Options...)); len(keys) > 0 {
				lost = append(lost, lostTag(formTag{Type: "submit"}, keys))
			}
			continue
		}
		typ, ok := fieldTypes[kind]
		if !ok {
			lost = append(lost, lostTag(tag, tag.Options))
			continue
		}
		if len(fields) >= content.MaxFormFields {
			lost = append(lost, fmt.Sprintf("%s (more than %d fields)", tag.Type, content.MaxFormFields))
			continue
		}
		fc := formFieldConv{c: c, tag: tag, typ: typ, label: labels[i], used: used}
		field, keys, notes, ok := fc.convert()
		if !ok {
			lost = append(lost, lostTag(tag, keys))
			continue
		}
		if len(keys) > 0 {
			lost = append(lost, lostTag(tag, keys))
		}
		used[field.Name] = true
		for _, n := range notes {
			c.note(n.kind, "", "/fields/"+strconv.Itoa(len(fields))+n.pointer, "%s", n.msg)
		}
		fields = append(fields, field)
	}
	if submit == "" {
		submit, _ = defaultFormTexts(c.lang)
		c.note(Review, "", "/submitLabel", "the template has no submit button with a text; %q, whiteroom's own word, is the text here", submit)
	}
	return fields, submit, lost
}

// defaultFormTexts returns the text of the submit button and the message after sending that whiteroom uses where Contact Form 7
// has none: the words of the core in Japanese or English by the primary subtag of language, and English for the others.
func defaultFormTexts(language string) (submit, message string) {
	primary, _, _ := strings.Cut(strings.ToLower(language), "-")
	if primary == "ja" {
		return "送信", "送信しました。"
	}
	return "Send", "Your message has been sent."
}

// lostTag describes a tag whose options, or all of it, are not imported, as the report lists it.
func lostTag(tag formTag, keys []string) string {
	s := tag.Type
	if tag.Name != "" {
		s += " " + clip(tag.Name, 60)
	}
	if keys = optionKeys(keys); len(keys) > 0 {
		s += " (" + strings.Join(keys, ", ") + ")"
	}
	return s
}

// optionKeys returns the names of the options, which are what is before the ":" of an option such as autocomplete:name,
// each once.
func optionKeys(options []string) []string {
	var keys []string
	seen := make(map[string]bool)
	for _, o := range options {
		if o == "" {
			continue
		}
		key, _, _ := strings.Cut(o, ":")
		key = clip(key, 40)
		if !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	return keys
}

// formFieldNote is a note about a field, at a pointer in it.
type formFieldNote struct {
	kind    Kind
	pointer string
	msg     string
}

// formFieldConv makes one field of a tag.
type formFieldConv struct {
	c     *formConv
	tag   formTag
	typ   content.FormFieldType
	label string // the text of the label element around the tag, or ""
	used  map[string]bool

	notes []formFieldNote
}

func (f *formFieldConv) note(kind Kind, pointer, format string, args ...any) {
	f.notes = append(f.notes, formFieldNote{kind: kind, pointer: pointer, msg: fmt.Sprintf(format, args...)})
}

var fieldNameRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_:.-]*$`)

var colonOrDot = strings.NewReplacer(":", "-", ".", "-")

// convert makes the field. keys are the options of the tag that are not imported. ok is false if there is no field.
func (f *formFieldConv) convert() (field content.FormField, keys []string, notes []formFieldNote, ok bool) {
	tag := f.tag
	if !fieldNameRE.MatchString(tag.Name) {
		return field, nil, nil, false
	}
	name := colonOrDot.Replace(tag.Name)
	if name != tag.Name {
		f.note(Changed, "/name", "the name %q is %q here: whiteroom names have no \":\" or \".\"", tag.Name, name)
	}
	if f.used[name] {
		base := name
		for n := 2; f.used[name]; n++ {
			name = base + "-" + strconv.Itoa(n)
		}
		f.note(Changed, "/name", "the name %q is also that of another field; it is %q here", base, name)
	}
	field = content.FormField{Name: name, Type: f.typ}

	var optional, invert, multiple bool
	var text string
	var policy policyLink
	switch f.typ {
	case content.FormText, content.FormTextarea:
		minLen, maxLen, rest := f.limits()
		keys = append(keys, optionKeys(rest)...)
		field.MinLength, field.MaxLength = minLen, maxLen
		if len(tag.Values) > 0 {
			keys = append(keys, "a default value")
		}
		field.Required = tag.Required
	case content.FormEmail, content.FormTel:
		keys = append(keys, optionKeys(tag.Options)...)
		if len(tag.Values) > 0 {
			keys = append(keys, "a default value")
		}
		field.Required = tag.Required
	case content.FormSelect, content.FormRadio, content.FormCheckbox:
		var rest []string
		for _, o := range tag.Options {
			if f.typ == content.FormSelect && o == "multiple" {
				multiple = true
			} else {
				rest = append(rest, o)
			}
		}
		keys = append(keys, optionKeys(rest)...)
		options, why := f.options()
		if why != "" {
			keys = append(keys, why)
			return field, keys, nil, false
		}
		field.Options = options
		field.Required = tag.Required
		if multiple {
			field.Type = content.FormCheckbox
			f.note(Changed, "/type", "the select field with multiple is a checkbox field here, which lets people choose any number of the options")
		}
	case content.FormConsent:
		var rest []string
		for _, o := range tag.Options {
			switch o {
			case "optional":
				optional = true
			case "invert":
				invert = true
			default:
				rest = append(rest, o)
			}
		}
		keys = append(keys, optionKeys(rest)...)
		if invert {
			return field, append(keys, "invert"), nil, false
		}
		text, policy = f.consent()
	}

	label := f.label
	if f.typ == content.FormConsent && text != "" {
		label = text
	}
	label, _ = oneLine(label)
	if label = content.NormalizeLine(label); label == "" || len(label) > content.MaxTextBytes {
		label = name
		f.note(Review, "/label", "no text was found for the label, the text of the label element around the tag; the name %q is the label here", name)
	}
	field.Label = content.Localized{f.c.lang: label}

	if f.typ == content.FormConsent {
		if optional {
			field.Type = content.FormCheckbox
			field.Options = []content.FormOption{{Value: "on", Label: content.Localized{f.c.lang: label}}}
			if policy.id != "" {
				f.note(Skipped, "/label", "the link to the privacy policy is not imported: an optional consent becomes a checkbox field, which has no policy")
			}
		} else if policy.id != "" {
			field.Policy = f.policies(policy)
		}
	}
	return field, keys, f.notes, true
}

// limits reads the options minlength:N and maxlength:N of a text or a textarea. rest are the other options, and those whose
// number is not a positive one or that contradict each other.
func (f *formFieldConv) limits() (minLen, maxLen int, rest []string) {
	read := func(o, prefix string) (int, bool) {
		digits, ok := strings.CutPrefix(o, prefix)
		if !ok || digits == "" || len(digits) > 9 || !isDigits(digits) {
			return 0, false
		}
		n, err := strconv.Atoi(digits)
		return n, err == nil && n >= 1
	}
	for _, o := range f.tag.Options {
		if n, ok := read(o, "minlength:"); ok && minLen == 0 {
			minLen = n
		} else if n, ok := read(o, "maxlength:"); ok && maxLen == 0 {
			maxLen = n
		} else {
			rest = append(rest, o)
		}
	}
	if maxLen > 0 && minLen > maxLen {
		minLen, maxLen = 0, 0
		rest = append(rest, "minlength", "maxlength")
	}
	return minLen, maxLen, rest
}

// options makes the options of the quoted values of the tag: "label|value" gives the label that is shown and the value that is
// sent, split at the first "|", and a value without one is both. why says why there are no options, if there are none.
func (f *formFieldConv) options() ([]content.FormOption, string) {
	values := f.tag.Values
	switch {
	case len(values) == 0:
		return nil, "no options"
	case len(values) > content.MaxFormOptions:
		return nil, fmt.Sprintf("more than %d options", content.MaxFormOptions)
	}
	var options []content.FormOption
	seen := make(map[string]bool)
	for _, v := range values {
		label, value, found := strings.Cut(v, "|")
		label, value = strings.TrimSpace(label), strings.TrimSpace(value)
		if !found || value == "" {
			value = label
		}
		if label == "" {
			label = value
		}
		label, _ = oneLine(label)
		value, _ = oneLine(value)
		label, value = content.NormalizeLine(label), content.NormalizeLine(value)
		if value == "" || label == "" || len(label) > content.MaxTextBytes || len(value) > content.MaxTextBytes || seen[value] {
			continue
		}
		seen[value] = true
		options = append(options, content.FormOption{Value: value, Label: content.Localized{f.c.lang: label}})
	}
	if len(options) == 0 {
		return nil, "no options that whiteroom accepts"
	}
	return options, ""
}

// policyLink is the entry that the address of a link is: its ID, the post ID in WordPress, and its language.
type policyLink struct {
	id       string
	post     int64
	language string
}

// policies makes the privacy policy of a consent in each language of the site: the entry of the link in its own language, and in
// each of the others the entry of its translation of Polylang. A language that has none has no policy, which is recorded.
func (f *formFieldConv) policies(from policyLink) content.Localized {
	c := f.c
	policy := content.Localized{from.language: from.id}
	var group *plGroup
	if len(c.site.Languages) > 1 {
		group = c.imp.index().polylang().PostGroup(from.post)
	}
	var missing []string
	for _, code := range c.site.Languages {
		if code == from.language {
			continue
		}
		if id := c.translatedEntry(group, code); id != "" {
			policy[code] = id
		} else {
			missing = append(missing, strconv.Quote(code))
		}
	}
	if len(missing) > 0 {
		f.note(Review, "/policy", "the page of the link to the privacy policy has no translation of Polylang that is imported in %s; "+
			"the consent has no policy in it", shownList(missing))
	}
	return policy
}

// translatedEntry returns the ID of the entry of the member of the translation group of Polylang that is in the language code, if
// it is imported. The group is read once for the form.
func (c *formConv) translatedEntry(group *plGroup, code string) string {
	if group == nil {
		return ""
	}
	ids, ok := c.groupEntries[group]
	if !ok {
		ids = make(map[string]string, len(group.Members))
		for _, mem := range group.Members {
			own := c.imp.langCodes[mem.Lang]
			if _, seen := ids[own]; own == "" || seen {
				continue
			}
			ids[own] = ""
			if kind, id, ok := c.imp.IDs.Lookup(Object{Kind: ObjectPost, ID: mem.Post}); ok && kind == content.RefEntry {
				if ref, ok := c.imp.Ref(content.RefEntry, id); ok && ref.Language == own {
					ids[own] = id
				}
			}
		}
		if c.groupEntries == nil {
			c.groupEntries = make(map[*plGroup]map[string]string)
		}
		c.groupEntries[group] = ids
	}
	return ids[code]
}

// consent returns the text of the consent of an acceptance tag, and the entry that a link in it is the address of, if it is
// one that is imported in a language of the site. The text is the text between the tag and its closing tag, else the
// first quoted value, else the label element around the tag; it is "" if there is none.
func (f *formFieldConv) consent() (text string, policy policyLink) {
	raw := f.tag.Content
	if strings.TrimSpace(raw) == "" && len(f.tag.Values) > 0 {
		raw = f.tag.Values[0]
	}
	if strings.TrimSpace(raw) == "" {
		return "", policyLink{}
	}
	text, lost, err := htmlText(raw)
	if err != nil {
		f.note(Skipped, "/label", "the text of the consent is not imported: it is too complex to read as HTML")
		return "", policyLink{}
	}
	policy, href := f.c.policyLink(raw)
	if policy.id != "" {
		lost = slices.DeleteFunc(lost, func(s string) bool { return s == "a link to "+strconv.Quote(href) })
	}
	if len(lost) > 0 {
		f.note(Changed, "/label", "%s", lostMessage(lost))
	}
	text, _ = oneLine(text)
	text = content.NormalizeLine(text)
	if len(text) > content.MaxTextBytes {
		return "", policyLink{}
	}
	return text, policy
}

// policyLink finds the first link in the HTML s that is the address of an entry that is imported in a language of the site,
// and returns the entry, and the address as the HTML has it.
func (c *formConv) policyLink(s string) (entry policyLink, href string) {
	if !strings.Contains(s, "<") {
		return policyLink{}, ""
	}
	nodes, err := parseIn("div", s)
	if err != nil {
		return policyLink{}, ""
	}
	root := &html.Node{Type: html.DocumentFragmentNode}
	for _, n := range nodes {
		root.AppendChild(n)
	}
	idx := c.imp.index().urlIndex()
	if idx.home == nil {
		return policyLink{}, ""
	}
	walkNodes(root, func(n *html.Node) bool {
		if entry.id != "" {
			return false
		}
		if n.Type == html.ElementNode && n.Namespace == html.HTML && n.Name == "a" {
			if h := strings.TrimSpace(attr(n, "href")); h != "" {
				if u, err := url.Parse(h); err == nil {
					if e := c.importedEntry(idx, idx.home.ResolveReference(u)); e.id != "" {
						entry, href = e, h
					}
				}
			}
		}
		return true
	}, nil)
	return entry, href
}

// importedEntry returns the entry that u is the address of, if it is imported in a language of the site.
func (c *formConv) importedEntry(idx *urlIndex, u *url.URL) policyLink {
	post, _, same := idx.lookup(u)
	if !same || post < 1 {
		return policyLink{}
	}
	kind, to, ok := c.imp.IDs.Lookup(Object{Kind: ObjectPost, ID: post})
	if !ok || kind != content.RefEntry {
		return policyLink{}
	}
	ref, ok := c.imp.Ref(content.RefEntry, to)
	if !ok || !slices.Contains(c.site.Languages, ref.Language) {
		return policyLink{}
	}
	return policyLink{id: to, post: post, language: ref.Language}
}

// walkNodes visits the nodes below root in order, calling enter when it gets to one, which tells whether to go into its
// children, and leave, if it is not nil, when it gets out of one that enter was called on. It is not recursive, as HTML can
// nest as deep as it is long.
func walkNodes(root *html.Node, enter func(*html.Node) bool, leave func(*html.Node)) {
	for n := root.FirstChild; n != nil; {
		if enter(n) && n.FirstChild != nil {
			n = n.FirstChild
			continue
		}
		for n != nil {
			if leave != nil {
				leave(n)
			}
			if n.NextSibling != nil {
				n = n.NextSibling
				break
			}
			if n = n.Parent; n == root {
				n = nil
			}
		}
	}
}

const (
	placeholderStart = rune(0xE000)
	placeholderEnd   = rune(0xE001)
)

var placeholderChars = strings.NewReplacer(string(placeholderStart), "", string(placeholderEnd), "")

// formLabels finds the label of each tag: the text of the label element that has it and no other tag, with its white space
// made one space. A tag that has none has "".
func formLabels(template string, tags []formTag) ([]string, error) {
	labels := make([]string, len(tags))
	if len(tags) == 0 || !strings.Contains(strings.ToLower(template), "<label") {
		return labels, nil
	}
	var b strings.Builder
	prev := 0
	for i, t := range tags {
		b.WriteString(placeholderChars.Replace(template[prev:t.Start]))
		fmt.Fprintf(&b, "%c%d%c", placeholderStart, i, placeholderEnd)
		prev = t.End
	}
	b.WriteString(placeholderChars.Replace(template[prev:]))
	nodes, err := parseIn("div", b.String())
	if err != nil {
		return labels, err
	}
	root := &html.Node{Type: html.DocumentFragmentNode}
	for _, n := range nodes {
		root.AppendChild(n)
	}
	type labelState struct {
		text strings.Builder
		tags []int
	}
	var all []*labelState
	var open []*labelState
	walkNodes(root, func(n *html.Node) bool {
		switch {
		case n.Type == html.TextNode:
			if len(open) == 0 {
				return false
			}
			cur := open[len(open)-1]
			rest := n.Data
			for rest != "" {
				start := strings.IndexRune(rest, placeholderStart)
				if start < 0 {
					cur.text.WriteString(rest)
					break
				}
				cur.text.WriteString(rest[:start])
				num, after, ok := strings.Cut(rest[start+len(string(placeholderStart)):], string(placeholderEnd))
				if !ok {
					break
				}
				if i, err := strconv.Atoi(num); err == nil {
					cur.tags = append(cur.tags, i)
				}
				rest = after
			}
			return false
		case n.Type != html.ElementNode:
			return false
		case n.Namespace != html.HTML || droppedElements[n.Name]:
			return false
		case n.Name == "label":
			st := &labelState{}
			all = append(all, st)
			open = append(open, st)
		case n.Name == "br" && len(open) > 0:
			open[len(open)-1].text.WriteByte(' ')
		}
		return true
	}, func(n *html.Node) {
		if n.Type == html.ElementNode && n.Namespace == html.HTML && n.Name == "label" && len(open) > 0 {
			open = open[:len(open)-1]
		}
	})
	for _, st := range all {
		if len(st.tags) == 1 && st.tags[0] >= 0 && st.tags[0] < len(labels) {
			labels[st.tags[0]] = strings.Join(strings.Fields(st.text.String()), " ")
		}
	}
	return labels, nil
}

// message makes the text that is shown after sending, from mail_sent_ok of the messages without the HTML tags.
func (c *formConv) message() string {
	v, ok, unreadable := c.array("_messages", fmt.Sprintf("whiteroom's own words, %q, are the message after sending here", defaultMessage(c.lang)))
	if unreadable {
		return defaultMessage(c.lang)
	}
	if !ok {
		c.note(Review, "", "/message", "the form has no message for after sending; whiteroom's own words, %q, are the message here", defaultMessage(c.lang))
		return defaultMessage(c.lang)
	}
	others := 0
	for _, e := range v.Array {
		if e.Key.Kind == phpserialize.String && e.Key.Str == "mail_sent_ok" {
			continue
		}
		if e.Value.Kind == phpserialize.String && strings.TrimSpace(e.Value.Str) != "" {
			others++
		}
	}
	if others > 0 {
		c.note(Skipped, "_messages", "", "%s other than mail_sent_ok are not imported; whiteroom has no such settings", plural(others, "message", "messages"))
	}
	text, _, err := htmlText(phpField(v, "mail_sent_ok"))
	if err != nil {
		text = ""
	}
	normal := content.Form{Message: content.Localized{c.lang: text}}
	normal.Normalize()
	text = normal.Message[c.lang]
	if text == "" || len(text) > content.MaxTextBytes {
		c.note(Review, "_messages", "/message", "the message after sending, mail_sent_ok, cannot be used; whiteroom's own words, %q, are the message here", defaultMessage(c.lang))
		return defaultMessage(c.lang)
	}
	return text
}

func defaultMessage(language string) string {
	_, message := defaultFormTexts(language)
	return message
}

// recipient is an address, or a mail tag, of the recipient of the mail.
type recipient struct {
	text string // the address, or the name of the mail tag without the brackets
	tag  bool
}

// splitRecipients splits the recipient of a mail at its commas, except those in quotes, angle brackets and square brackets,
// and gives the address of each part, which is the one in angle brackets if there are any.
func splitRecipients(s string) []recipient {
	var parts []string
	var cur strings.Builder
	quoted, angle, square := false, 0, 0
	for _, r := range s {
		switch {
		case r == '"':
			quoted = !quoted
		case quoted:
		case r == '<':
			angle++
		case r == '>' && angle > 0:
			angle--
		case r == '[':
			square++
		case r == ']' && square > 0:
			square--
		case r == ',' && angle == 0 && square == 0:
			parts = append(parts, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteRune(r)
	}
	parts = append(parts, cur.String())
	var out []recipient
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if lt := strings.LastIndexByte(p, '<'); lt >= 0 {
			if gt := strings.IndexByte(p[lt:], '>'); gt >= 0 {
				p = strings.TrimSpace(p[lt+1 : lt+gt])
			}
		}
		if inner, ok := strings.CutPrefix(p, "["); ok {
			if name, ok := strings.CutSuffix(inner, "]"); ok && fieldNameRE.MatchString(strings.TrimPrefix(name, "_")) {
				out = append(out, recipient{text: name, tag: true})
				continue
			}
		}
		out = append(out, recipient{text: p})
	}
	return out
}

var settingLineRE = regexp.MustCompile(`^([A-Za-z0-9_]+)[\t ]*:(.*)$`)

// additionalSettings reads the lines "name: value" of the additional settings of a form: the value of the first line of
// each name, in order of the names' first lines.
func additionalSettings(s string) (names []string, values map[string]string) {
	values = make(map[string]string)
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		m := settingLineRE.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if _, dup := values[m[1]]; dup {
			continue
		}
		names = append(names, m[1])
		values[m[1]] = strings.TrimSpace(m[2])
	}
	return names, values
}

// settingOn reports whether the additional setting name is on, as Contact Form 7 reads it: the value of the first line of the
// name is exactly on, true or 1.
func settingOn(values map[string]string, name string) bool {
	switch values[name] {
	case "on", "true", "1":
		return true
	}
	return false
}

// mailSkipped tells which setting stops the mail of the form it, "skip_mail" or "demo_mode", or "" if none does.
func mailSkipped(values map[string]string) string {
	for _, name := range []string{"skip_mail", "demo_mode"} {
		if settingOn(values, name) {
			return name
		}
	}
	return ""
}

// notify makes the addresses to notify from the recipient of the mail, and records the rest of the mail and the additional
// settings, which are not imported.
func (c *formConv) notify() []string {
	mail, hasMail, _ := c.array("_mail", "the form has no addresses to notify here")
	mail2, hasMail2, _ := c.array("_mail_2", "the second mail is not imported")
	settings, _ := c.it.Meta.Get("_additional_settings")
	names, values := additionalSettings(settings)
	if hasMail2 {
		if active, ok := mail2.Lookup("active"); ok && phpTrue(active) {
			c.note(Skipped, "_mail_2", "", "the second mail, which can answer the person who sent the form, is not imported; whiteroom has no such settings")
		}
	}
	var other []string
	for _, name := range names {
		if name != "skip_mail" && name != "demo_mode" {
			other = append(other, name)
		}
	}
	if len(other) > 0 {
		c.note(Skipped, "_additional_settings", "", "the additional settings %s are not imported; whiteroom has no such settings", shownList(other))
	}
	if !hasMail {
		return nil
	}
	var parts []string
	for _, key := range []struct{ key, name string }{{"subject", "subject"}, {"sender", "sender"}, {"body", "body"}, {"additional_headers", "additional headers"}} {
		if strings.TrimSpace(phpField(mail, key.key)) != "" {
			parts = append(parts, key.name)
		}
	}
	if len(parts) > 0 {
		c.note(Skipped, "_mail", "", "the %s of the mail are not imported; whiteroom has no such settings", strings.Join(parts, ", "))
	}
	if which := mailSkipped(values); which != "" {
		c.note(Changed, "_additional_settings", "/notify", "%s is on in the additional settings, so the old site sent no mail; the form has no addresses to notify here", which)
		return nil
	}

	var notify []string
	for i, r := range splitRecipients(phpField(mail, "recipient")) {
		pos := i + 1
		addr := r.text
		if r.tag {
			if !strings.HasPrefix(r.text, "_") {
				c.note(Skipped, "_mail", "/notify", "the recipient has the mail tag [%s], a field of the form, which is the address of the person who sent it; it is not imported", r.text)
				continue
			}
			addr = c.mailTags[r.text]
			if addr == "" {
				c.note(Skipped, "_mail", "/notify", "the recipient has the mail tag [%s], and mailTags in the settings has no address for it; it is not imported", r.text)
				continue
			}
		}
		addr = content.NormalizeEmail(addr)
		if content.CheckEmail(addr) != nil {
			c.note(Skipped, "_mail", "/notify", "address %d of the recipient is not an email address that whiteroom accepts; it is not imported", pos)
			continue
		}
		if slices.Contains(notify, addr) {
			continue
		}
		if len(notify) == content.MaxNotifyAddresses {
			c.note(Skipped, "_mail", "/notify", "the recipient has more than %d addresses; the first %d are imported", content.MaxNotifyAddresses, content.MaxNotifyAddresses)
			break
		}
		notify = append(notify, addr)
	}
	return notify
}
