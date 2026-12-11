package wpimport

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
)

// formItem is a form of Contact Form 7 of the WXR with the ID 7, with the template and the postmeta.
func formItem(id int, template string, meta ...[2]string) wxrEntry {
	m := [][2]string{{"_form", template}}
	return wxrEntry{id: id, typ: formType, title: fmt.Sprintf("Form %d", id), name: fmt.Sprintf("form-%d", id), meta: append(m, meta...)}
}

func mailMeta(recipient string) [2]string {
	return [2]string{"_mail", phpArray(phpString("recipient"), phpString(recipient), phpString("active"), "b:1;")}
}

func messagesMeta(ok string) [2]string {
	return [2]string{"_messages", phpArray(phpString("mail_sent_ok"), phpString(ok))}
}

// formRun is Forms run for the WXR of the items, in a site of the language lang, with the page 5 and the others as entries.
type formRun struct {
	imp   *Import
	site  *content.Site
	forms []content.Form
	lines []string
}

func runForms(t *testing.T, lang string, tags map[string]string, items ...wxrEntry) *formRun {
	t.Helper()
	r, err := tryForms(t, lang, tags, items...)
	if err != nil {
		t.Fatalf("Forms = %v", err)
	}
	return r
}

func tryForms(t *testing.T, lang string, tags map[string]string, items ...wxrEntry) (*formRun, error) {
	t.Helper()
	e, rep := readString(t, "site.xml", entriesWXR("", items...))
	imp := New("site.xml", e, rep)
	s := entrySettings()
	s.Site.Language = lang
	if err := imp.PlanEntries(s, nil); err != nil {
		t.Fatal(err)
	}
	site := &content.Site{Languages: []string{lang}, DefaultLanguage: lang}
	s.MailTags = tags
	forms, err := imp.Forms(site, s)
	if err != nil {
		return nil, err
	}
	r := &formRun{imp: imp, site: site, forms: forms}
	for _, e := range imp.Report.Notes() {
		line := string(e.Kind) + ": "
		if e.Source.Meta != "" {
			line += "[" + e.Source.Meta + "] "
		}
		line += e.Message
		if e.Target.Pointer != "" {
			line += " -> " + e.Target.Pointer
		}
		if e.Source.Record == recordItem && !strings.HasPrefix(e.Message, "the XML") {
			r.lines = append(r.lines, line)
		}
	}
	for _, f := range forms {
		if err := f.Validate(site, imp.Ref); err != nil {
			t.Errorf("the form %s does not pass Validate: %v", f.ID, err)
		}
		b, err := f.MarshalJSON()
		if err != nil {
			t.Fatal(err)
		}
		var back content.Form
		if err := back.UnmarshalJSON(b); err != nil || !reflect.DeepEqual(back, f) {
			t.Errorf("the form %s reads back as %+v, %v; want %+v", f.ID, back, err, f)
		}
	}
	for _, e := range imp.Report.Notes() {
		if strings.Contains(e.Message, "@") || strings.Contains(e.Source.Meta, "@") {
			t.Errorf("the report has an email address: %s", e.Message)
		}
	}
	return r, nil
}

// describe writes the fields of the form on one line each.
func describe(f content.Form, lang string) []string {
	var out []string
	for _, x := range f.Fields {
		s := fmt.Sprintf("%s %s %q", x.Type, x.Name, x.Label[lang])
		if x.Required {
			s += " required"
		}
		if x.MinLength > 0 {
			s += fmt.Sprintf(" min=%d", x.MinLength)
		}
		if x.MaxLength > 0 {
			s += fmt.Sprintf(" max=%d", x.MaxLength)
		}
		for _, o := range x.Options {
			s += fmt.Sprintf(" [%s=%s]", o.Label[lang], o.Value)
		}
		if p := x.Policy[lang]; p != "" {
			s += " policy"
		}
		out = append(out, s)
	}
	return out
}

func TestFormsFields(t *testing.T) {
	const tpl = `<label> Your name
  [text* your-name minlength:2 maxlength:50 autocomplete:name] </label>
<label>Mail <br>[email* your-email]</label>
<label>Phone [tel phone maxlength:20]</label>
<label>Message
 [textarea message maxlength:500 placeholder "hello"]</label>
<label>Topic [select topic "Quote|quote" "Jobs | recruit" "other"]</label>
<label>Contact by [radio how "Mail" "Phone"]</label>
<label>Interests [checkbox* interests "A|a" "B|b|c"]</label>
[submit "Go"]`
	r := runForms(t, "en", nil, formItem(7, tpl))
	if len(r.forms) != 1 {
		t.Fatalf("%d forms, want 1; %v", len(r.forms), r.lines)
	}
	f := r.forms[0]
	sameStrings(t, "fields", describe(f, "en"), []string{
		`text your-name "Your name" required min=2 max=50`,
		`email your-email "Mail" required`,
		`tel phone "Phone"`,
		`textarea message "Message" max=500`,
		`select topic "Topic" [Quote=quote] [Jobs=recruit] [other=other]`,
		`radio how "Contact by" [Mail=Mail] [Phone=Phone]`,
		`checkbox interests "Interests" required [A=a] [B=b|c]`,
	})
	if f.SubmitLabel["en"] != "Go" || f.Title != "Form 7" || f.Message["en"] != "Your message has been sent." || f.Notify != nil {
		t.Errorf("the form is %+v", f)
	}
	if f.ID == "" || f.ID != r.forms[0].ID {
		t.Errorf("the ID is %q", f.ID)
	}
	if kind, id, ok := r.imp.IDs.Lookup(Object{Kind: ObjectPost, ID: 7}); !ok || kind != content.RefForm || id != f.ID {
		t.Errorf("the table has %v %q %t for the item, want the form %q", kind, id, ok, f.ID)
	}
	if _, ok := r.imp.Ref(content.RefForm, f.ID); !ok {
		t.Error("the form is not recorded as a reference")
	}
	sameSet(t, "the report", r.lines, []string{
		"skipped: [_form] the tags and options of the template are not imported: text your-name (autocomplete), tel phone (maxlength), textarea message (placeholder, a default value); whiteroom has no such settings",
		"review: the form has no message for after sending; whiteroom's own words, \"Your message has been sent.\", are the message here -> /message",
	})
}

func TestFormsFieldRules(t *testing.T) {
	t.Run("names", func(t *testing.T) {
		r := runForms(t, "en", nil, formItem(7, `[text a:b] [text a-b] [text a.b] [text a-b] [text 1x] [text] [text _x] [text c-1]`))
		sameStrings(t, "fields", describe(r.forms[0], "en"), []string{
			`text a-b "a-b"`, `text a-b-2 "a-b-2"`, `text a-b-3 "a-b-3"`, `text a-b-4 "a-b-4"`, `text c-1 "c-1"`,
		})
		for _, line := range []string{
			`changed: the name "a:b" is "a-b" here: whiteroom names have no ":" or "." -> /fields/0/name`,
			`changed: the name "a.b" is "a-b" here: whiteroom names have no ":" or "." -> /fields/2/name`,
			`changed: the name "a-b" is also that of another field; it is "a-b-2" here -> /fields/1/name`,
			`changed: the name "a-b" is also that of another field; it is "a-b-3" here -> /fields/2/name`,
			`changed: the name "a-b" is also that of another field; it is "a-b-4" here -> /fields/3/name`,
			`review: no text was found for the label, the text of the label element around the tag; the name "a-b" is the label here -> /fields/0/label`,
		} {
			if !slices.Contains(r.lines, line) {
				t.Errorf("the report lacks %q: %q", line, r.lines)
			}
		}
	})
	t.Run("the label is that of the label element that has only this tag", func(t *testing.T) {
		r := runForms(t, "en", nil, formItem(7, `<label>Two [text a] [text b]</label> <label>One<br>line [text c]</label> `+
			`<p>Not [text d]</p> <label>Nested <b>bold</b> [text e]</label>`))
		sameStrings(t, "fields", describe(r.forms[0], "en"), []string{`text a "a"`, `text b "b"`, `text c "One line"`, `text d "d"`, `text e "Nested bold"`})
	})
	t.Run("limits of text and textarea only, and a limit that does not fit", func(t *testing.T) {
		r := runForms(t, "en", nil, formItem(7, `[text a minlength:5 maxlength:2] [text b minlength:0] [email c maxlength:5] [text d maxlength:abc] [textarea e minlength:1]`))
		sameStrings(t, "fields", describe(r.forms[0], "en"), []string{`text a "a"`, `text b "b"`, `email c "c"`, `text d "d"`, `textarea e "e" min=1`})
		if !slices.ContainsFunc(r.lines, func(l string) bool {
			return strings.Contains(l, "text a (minlength, maxlength), text b (minlength), email c (maxlength), text d (maxlength)")
		}) {
			t.Errorf("the lost options are not in the report: %q", r.lines)
		}
	})
	t.Run("options: the first pipe splits, blanks and duplicates", func(t *testing.T) {
		r := runForms(t, "en", nil, formItem(7, `[radio a " X | one|two " "|y" "z|" "w" "w|other" "x|one"]`))
		sameStrings(t, "fields", describe(r.forms[0], "en"), []string{`radio a "a" [X=one|two] [y=y] [z=z] [w=w] [w=other] [x=one]`})
	})
	t.Run("a field with no options is not made", func(t *testing.T) {
		r := runForms(t, "en", nil, formItem(7, `[select a] [radio b] [text c]`))
		sameStrings(t, "fields", describe(r.forms[0], "en"), []string{`text c "c"`})
		if !slices.ContainsFunc(r.lines, func(l string) bool { return strings.Contains(l, "select a (no options), radio b (no options)") }) {
			t.Errorf("the lost tags are not in the report: %q", r.lines)
		}
	})
	t.Run("select with multiple", func(t *testing.T) {
		r := runForms(t, "en", nil, formItem(7, `[select* a multiple include_blank "x" "y"]`))
		sameStrings(t, "fields", describe(r.forms[0], "en"), []string{`checkbox a "a" required [x=x] [y=y]`})
		sameSet(t, "the report", r.lines, []string{
			"changed: the select field with multiple is a checkbox field here, which lets people choose any number of the options -> /fields/0/type",
			"review: no text was found for the label, the text of the label element around the tag; the name \"a\" is the label here -> /fields/0/label",
			"skipped: [_form] the tags and options of the template are not imported: select a (include_blank); whiteroom has no such settings",
			"review: the template has no submit button with a text; \"Send\", whiteroom's own word, is the text here -> /submitLabel",
			"review: the form has no message for after sending; whiteroom's own words, \"Your message has been sent.\", are the message here -> /message",
		})
	})
	t.Run("other tags are not imported, listed once with a limit", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("[text a]")
		for i := range 12 {
			fmt.Fprintf(&b, " [url u%d]", i)
		}
		r := runForms(t, "en", nil, formItem(7, b.String()))
		want := "skipped: [_form] the tags and options of the template are not imported: url u0, url u1, url u2, url u3, url u4, url u5, url u6, url u7, url u8, url u9, and 2 more; whiteroom has no such settings"
		if !slices.Contains(r.lines, want) {
			t.Errorf("the report lacks %q: %q", want, r.lines)
		}
	})
	t.Run("more than 100 fields", func(t *testing.T) {
		var b strings.Builder
		for i := range content.MaxFormFields + 3 {
			fmt.Fprintf(&b, "[text f%d]", i)
		}
		r := runForms(t, "en", nil, formItem(7, b.String()))
		if len(r.forms[0].Fields) != content.MaxFormFields {
			t.Errorf("%d fields, want %d", len(r.forms[0].Fields), content.MaxFormFields)
		}
		if !slices.ContainsFunc(r.lines, func(l string) bool { return strings.Contains(l, "(more than 100 fields)") }) {
			t.Errorf("the extra fields are not in the report: %q", r.lines)
		}
	})
}

func TestFormsConsent(t *testing.T) {
	policyPage := wxrEntry{id: 5, typ: "page", title: "Privacy", name: "privacy", link: "https://example.com/privacy/"}
	en := wxrEntry{id: 6, typ: "page", title: "Elsewhere", name: "elsewhere", link: "https://example.com/else/"}
	const consent = `[acceptance agree]I agree to <a href="https://example.com/privacy/">the privacy policy</a>.[/acceptance]`
	t.Run("a link to an imported page is the policy", func(t *testing.T) {
		r := runForms(t, "en", nil, policyPage, en, formItem(7, consent))
		f := r.forms[0]
		sameStrings(t, "fields", describe(f, "en"), []string{`consent agree "I agree to the privacy policy." policy`})
		if _, to, ok := r.imp.IDs.Lookup(Object{Kind: ObjectPost, ID: 5}); !ok || f.Fields[0].Policy["en"] != to {
			t.Errorf("the policy is %v, want the entry %q", f.Fields[0].Policy, to)
		}
		for _, l := range r.lines {
			if strings.Contains(l, "link") {
				t.Errorf("the report has a line about the link: %s", l)
			}
		}
	})
	t.Run("a relative link, and a link to a page in another language", func(t *testing.T) {
		r := runForms(t, "en", nil, policyPage, formItem(7, `[acceptance a]See <a href="/privacy/">this</a>[/acceptance]`))
		if got := r.forms[0].Fields[0].Policy; len(got) != 1 {
			t.Errorf("the policy of a relative link is %v", got)
		}
		r = runForms(t, "en", nil, policyPage, formItem(7, `[acceptance a]See <a href="https://example.com/privacy/">this</a>[/acceptance]`))
		e := r.imp.IDs
		_, to, _ := e.Lookup(Object{Kind: ObjectPost, ID: 5})
		r.imp.AddRef(content.RefEntry, to, content.Ref{Type: "page", Language: "ja"})
		var again []content.Form
		again, err := r.imp.Forms(r.site, nil)
		if err != nil || len(again) != 1 || again[0].Fields[0].Policy != nil {
			t.Errorf("Forms with the page in another language = %+v, %v; want no policy", again, err)
		}
	})
	t.Run("a link to another site, or to a page that is not imported, keeps its text only", func(t *testing.T) {
		r := runForms(t, "en", nil, policyPage, formItem(7, `[acceptance a]See <a href="https://other.example.org/terms">terms</a> and <a href="/nothing/">more</a>[/acceptance]`))
		sameStrings(t, "fields", describe(r.forms[0], "en"), []string{`consent a "See terms and more"`})
		if !slices.Contains(r.lines, `changed: kept only the text of the HTML; lost a link to "https://other.example.org/terms", a link to "/nothing/" -> /fields/0/label`) {
			t.Errorf("the report: %q", r.lines)
		}
	})
	t.Run("the text is the first value, the label, or the name", func(t *testing.T) {
		r := runForms(t, "en", nil, formItem(7, `[acceptance a "Value text"] <label>[acceptance b] From label</label> [acceptance c]`))
		sameStrings(t, "fields", describe(r.forms[0], "en"), []string{`consent a "Value text"`, `consent b "From label"`, `consent c "c"`})
	})
	t.Run("optional is a checkbox of one option, and the star never makes it required", func(t *testing.T) {
		r := runForms(t, "en", nil, policyPage, formItem(7, `[acceptance* a optional]Sign me up <a href="/privacy/">policy</a>[/acceptance]`))
		sameStrings(t, "fields", describe(r.forms[0], "en"), []string{`checkbox a "Sign me up policy" [Sign me up policy=on]`})
		if !slices.Contains(r.lines, "skipped: the link to the privacy policy is not imported: an optional consent becomes a checkbox field, which has no policy -> /fields/0/label") {
			t.Errorf("the report: %q", r.lines)
		}
	})
	t.Run("invert is not imported", func(t *testing.T) {
		r := runForms(t, "en", nil, formItem(7, `[acceptance a invert]No thanks[/acceptance] [text b]`))
		sameStrings(t, "fields", describe(r.forms[0], "en"), []string{`text b "b"`})
		if !slices.ContainsFunc(r.lines, func(l string) bool { return strings.Contains(l, "acceptance a (invert)") }) {
			t.Errorf("the report: %q", r.lines)
		}
	})
}

func TestFormsPolicyOfDiscardedEntry(t *testing.T) {
	const zero = "0000-00-00 00:00:00"
	bad := wxrEntry{id: 5, typ: "page", title: "Privacy", name: "privacy", link: "https://example.com/privacy/",
		date: zero, dateGMT: zero, modified: zero, modifiedGMT: zero}
	good := wxrEntry{id: 6, typ: "page", title: "Terms", name: "terms", link: "https://example.com/terms/"}
	form := formItem(7, `[text a] [acceptance x]<a href="/privacy/">Privacy</a>[/acceptance] [acceptance y]<a href="/terms/">Terms</a>[/acceptance]`)
	imp, site := planEntries(t, nil, nil, entriesWXR("", bad, good, form))
	s := entrySettings()
	forms, err := imp.Forms(site, s)
	if err != nil || len(forms) != 1 {
		t.Fatalf("Forms = %+v, %v", forms, err)
	}
	if forms[0].Fields[1].Policy == nil || forms[0].Fields[2].Policy == nil {
		t.Fatalf("the forms have policies %v and %v before Entries, want both", forms[0].Fields[1].Policy, forms[0].Fields[2].Policy)
	}
	docs, err := collectEntries(context.Background(), imp, s, site)
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 1 || docs[0].Post != 6 {
		t.Fatalf("Entries gave %d entries, want only the page 6", len(docs))
	}
	if forms[0].Fields[1].Policy != nil || forms[0].Fields[2].Policy["ja"] == "" {
		t.Errorf("after Entries the policies are %v and %v, want none and the page 6", forms[0].Fields[1].Policy, forms[0].Fields[2].Policy)
	}
	if err := forms[0].Validate(site, imp.Ref); err != nil {
		t.Errorf("the form does not pass Validate after Entries: %v", err)
	}
	var found bool
	for _, e := range imp.Report.Notes() {
		if e.Message == "the link to the privacy policy is not imported: the page is not imported" {
			found = true
			if e.Target.File != "forms/"+forms[0].ID+".json" || e.Target.Pointer != "/fields/1/policy" || e.Kind != Skipped {
				t.Errorf("the record is %+v", e)
			}
		}
	}
	if !found {
		t.Error("the report does not say that the policy was taken out")
	}
}

func TestFormsSubmitAndMessage(t *testing.T) {
	for _, tt := range []struct {
		name, lang, tpl string
		meta            [][2]string
		submit, message string
		lines           []string
	}{
		{name: "a text", lang: "ja", tpl: `[text a] [submit "Send it"]`, meta: [][2]string{messagesMeta("Thanks!")},
			submit: "Send it", message: "Thanks!"},
		{name: "options and no text", lang: "en", tpl: `[text a] [submit class:big]`, meta: [][2]string{messagesMeta("Done")},
			submit: "Send", lines: []string{
				`review: the template has no submit button with a text; "Send", whiteroom's own word, is the text here -> /submitLabel`,
				`skipped: [_form] the tags and options of the template are not imported: submit (class); whiteroom has no such settings`,
			}, message: "Done"},
		{name: "no submit, in Japanese", lang: "ja-JP", tpl: `[text a]`, meta: [][2]string{messagesMeta("")}, submit: "送信", message: "送信しました。",
			lines: []string{
				`review: the template has no submit button with a text; "送信", whiteroom's own word, is the text here -> /submitLabel`,
				`review: [_messages] the message after sending, mail_sent_ok, cannot be used; whiteroom's own words, "送信しました。", are the message here -> /message`,
			}},
		{name: "another language gets English", lang: "fr", tpl: `[text a] [submit]`, submit: "Send", message: "Your message has been sent.", lines: []string{
			`review: the template has no submit button with a text; "Send", whiteroom's own word, is the text here -> /submitLabel`,
			`review: the form has no message for after sending; whiteroom's own words, "Your message has been sent.", are the message here -> /message`,
		}},
		{name: "html in the message and other messages", lang: "en", tpl: `[text a] [submit "Go"]`, submit: "Go", message: "Sent!\n\nThanks <3",
			meta: [][2]string{{"_messages", phpArray(phpString("mail_sent_ok"), phpString("<p>Sent!</p><p><b>Thanks</b> &lt;3</p>"),
				phpString("mail_sent_ng"), phpString("Failed"), phpString("validation_error"), phpString("Check"), phpString("spam"), phpString(""))}},
			lines: []string{"skipped: [_messages] 2 messages other than mail_sent_ok are not imported; whiteroom has no such settings"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := runForms(t, tt.lang, nil, formItem(7, tt.tpl, tt.meta...))
			f := r.forms[0]
			if f.SubmitLabel[tt.lang] != tt.submit || f.Message[tt.lang] != tt.message {
				t.Errorf("the form has the submit label %q and the message %q, want %q and %q", f.SubmitLabel[tt.lang], f.Message[tt.lang], tt.submit, tt.message)
			}
			for _, l := range tt.lines {
				if !slices.Contains(r.lines, l) {
					t.Errorf("the report lacks %q: %q", l, r.lines)
				}
			}
			if len(f.ThanksPage) != 0 {
				t.Errorf("thanksPage is %v", f.ThanksPage)
			}
		})
	}
}

func skipMail(setting string) [2]string { return [2]string{"_additional_settings", setting} }

func TestFormsNotify(t *testing.T) {
	tags := map[string]string{"_site_admin_email": "Admin@Example.JP", "_empty": ""}
	for _, tt := range []struct {
		name      string
		recipient string
		extra     [][2]string
		notify    []string
		lines     []string
	}{
		{name: "an address", recipient: "info@example.jp", notify: []string{"info@example.jp"}},
		{name: "a name and an address, a quoted comma, and a duplicate", recipient: `"Last, First" <A@Example.COM>, Name <b@example.com>, a@example.com`,
			notify: []string{"A@example.com", "b@example.com", "a@example.com"}},
		{name: "a mail tag with an address", recipient: "[_site_admin_email]", notify: []string{"Admin@example.jp"}},
		{name: "a mail tag with no address, a field tag and an invalid address", recipient: "[_empty], [_unknown], [your-email], not-an-address, x@y",
			lines: []string{
				"skipped: [_mail] the recipient has the mail tag [_empty], and mailTags in the settings has no address for it; it is not imported -> /notify",
				"skipped: [_mail] the recipient has the mail tag [_unknown], and mailTags in the settings has no address for it; it is not imported -> /notify",
				"skipped: [_mail] the recipient has the mail tag [your-email], a field of the form, which is the address of the person who sent it; it is not imported -> /notify",
				"skipped: [_mail] address 4 of the recipient is not an email address that whiteroom accepts; it is not imported -> /notify",
				"skipped: [_mail] address 5 of the recipient is not an email address that whiteroom accepts; it is not imported -> /notify",
			}},
		{name: "more than ten", recipient: "a1@example.com,a2@example.com,a3@example.com,a4@example.com,a5@example.com,a6@example.com,a7@example.com,a8@example.com,a9@example.com,a10@example.com,a11@example.com",
			notify: []string{"a1@example.com", "a2@example.com", "a3@example.com", "a4@example.com", "a5@example.com", "a6@example.com", "a7@example.com", "a8@example.com", "a9@example.com", "a10@example.com"},
			lines:  []string{"skipped: [_mail] the recipient has more than 10 addresses; the first 10 are imported -> /notify"}},
		{name: "skip_mail: on", recipient: "info@example.jp", extra: [][2]string{skipMail("skip_mail: on")},
			lines: []string{"changed: [_additional_settings] skip_mail is on in the additional settings, so the old site sent no mail; the form has no addresses to notify here -> /notify"}},
		{name: "demo_mode: on", recipient: "info@example.jp", extra: [][2]string{skipMail("demo_mode: on")},
			lines: []string{"changed: [_additional_settings] demo_mode is on in the additional settings, so the old site sent no mail; the form has no addresses to notify here -> /notify"}},
		{name: "true and 1 are on, with the colon tight, or after a tab, and CRLF", recipient: "info@example.jp", extra: [][2]string{skipMail("flag: x\r\nskip_mail:1\r\n")},
			lines: []string{"changed: [_additional_settings] skip_mail is on in the additional settings, so the old site sent no mail; the form has no addresses to notify here -> /notify"}},
		{name: "skip_mail: true with a space before the colon", recipient: "info@example.jp", extra: [][2]string{skipMail("skip_mail\t: true")},
			lines: []string{"changed: [_additional_settings] skip_mail is on in the additional settings, so the old site sent no mail; the form has no addresses to notify here -> /notify"}},
		{name: "skip_mail: off is not on", recipient: "info@example.jp", extra: [][2]string{skipMail("skip_mail: off")}, notify: []string{"info@example.jp"}},
		{name: "values other than on, true and 1 are not on", recipient: "info@example.jp", extra: [][2]string{skipMail("skip_mail: ON\ndemo_mode: yes")},
			notify: []string{"info@example.jp"}, lines: nil},
		{name: "the name is case-sensitive", recipient: "info@example.jp", extra: [][2]string{skipMail("Skip_mail: on")}, notify: []string{"info@example.jp"},
			lines: []string{"skipped: [_additional_settings] the additional settings Skip_mail are not imported; whiteroom has no such settings"}},
		{name: "only the first line of a name counts", recipient: "info@example.jp", extra: [][2]string{skipMail("skip_mail: off\nskip_mail: on")}, notify: []string{"info@example.jp"}},
		{name: "the first line on, a later off", recipient: "info@example.jp", extra: [][2]string{skipMail("skip_mail: on\nskip_mail: off")},
			lines: []string{"changed: [_additional_settings] skip_mail is on in the additional settings, so the old site sent no mail; the form has no addresses to notify here -> /notify"}},
		{name: "other settings are listed", recipient: "info@example.jp", extra: [][2]string{skipMail("subscribers_only: true\n# a comment\ndemo_mode: off\nlocate_summary: false")},
			notify: []string{"info@example.jp"},
			lines:  []string{"skipped: [_additional_settings] the additional settings subscribers_only, locate_summary are not imported; whiteroom has no such settings"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			meta := append([][2]string{mailMeta(tt.recipient), messagesMeta("ok")}, tt.extra...)
			r := runForms(t, "en", tags, formItem(7, `[text a] [submit "Go"]`, meta...))
			if got := r.forms[0].Notify; !slices.Equal(got, tt.notify) {
				t.Errorf("notify = %q, want %q", got, tt.notify)
			}
			for _, l := range tt.lines {
				if !slices.Contains(r.lines, l) {
					t.Errorf("the report lacks %q: %q", l, r.lines)
				}
			}
			if tt.lines == nil {
				for _, l := range r.lines {
					if strings.Contains(l, "mail") || strings.Contains(l, "notify") {
						t.Errorf("the report has the unexpected line %q", l)
					}
				}
			}
		})
	}
}

func TestFormsMailRecords(t *testing.T) {
	meta := [][2]string{
		{"_mail", phpArray(phpString("recipient"), phpString("a@example.jp"), phpString("subject"), phpString("S"), phpString("sender"), phpString("Me <m@example.jp>"),
			phpString("body"), phpString("B"), phpString("additional_headers"), phpString("Reply-To: [your-email]"), phpString("active"), "b:1;")},
		{"_mail_2", phpArray(phpString("subject"), phpString("S2"), phpString("active"), "b:1;")},
		messagesMeta("ok"),
	}
	r := runForms(t, "en", nil, formItem(7, `[text a] [submit "Go"]`, meta...))
	sameSet(t, "the report", r.lines, []string{
		"skipped: [_mail] the subject, sender, body, additional headers of the mail are not imported; whiteroom has no such settings",
		"skipped: [_mail_2] the second mail, which can answer the person who sent the form, is not imported; whiteroom has no such settings",
		"review: no text was found for the label, the text of the label element around the tag; the name \"a\" is the label here -> /fields/0/label",
	})
	if !slices.Equal(r.forms[0].Notify, []string{"a@example.jp"}) {
		t.Errorf("notify = %q", r.forms[0].Notify)
	}
	// An inactive second mail is not recorded.
	meta[1] = [2]string{"_mail_2", phpArray(phpString("subject"), phpString("S2"), phpString("active"), "b:0;")}
	r = runForms(t, "en", nil, formItem(7, `[text a] [submit "Go"]`, meta...))
	for _, l := range r.lines {
		if strings.Contains(l, "second mail") {
			t.Errorf("the report has %q", l)
		}
	}
}

func TestFormsNotMade(t *testing.T) {
	page := wxrEntry{id: 3, typ: "page", title: "Page", name: "page", link: "https://example.com/page/",
		content: `[contact-form-7 id="7" title="Form 7"]`}
	r := runForms(t, "en", nil, page,
		formItem(7, `<p>[url a] [number b min:1] [hidden c]</p> [submit "Go"]`),
		formItem(8, `plain text`),
		wxrEntry{id: 9, typ: formType, title: "No template"},
		formItem(10, `[text a]`).withStatus("trash"),
		formItem(11, `[text a]`).withStatus("auto-draft"),
		formItem(12, `[text a]`).withStatus("draft"),
	)
	if len(r.forms) != 1 || r.forms[0].Title != "Form 12" {
		t.Fatalf("Forms made %+v, want only the draft form 12", r.forms)
	}
	for _, post := range []int64{7, 8, 9, 10, 11} {
		if kind, _, ok := r.imp.IDs.Lookup(Object{Kind: ObjectPost, ID: post}); ok {
			t.Errorf("the item %d is %s in the table, want none", post, kind)
		}
	}
	form7 := r.imp.WXR.Post(7)
	c := &bodyConv{env: r.imp.bodyEnv()}
	if _, err := c.formBlock(form7, 7, "Form 7"); err == nil || err.Error() != `the form "Form 7" is not imported` {
		t.Errorf("formBlock for the form that is not made = %v, want a legacy error", err)
	}
	sameSet(t, "the report", r.lines, []string{
		"skipped: [_form] the tags and options of the template are not imported: url a, number b (min), hidden c; whiteroom has no such settings",
		"skipped: the form is not imported: it has no field that whiteroom can import",
		"skipped: the form is not imported: it has no field that whiteroom can import",
		"skipped: the form is not imported: it has no field that whiteroom can import",
		"skipped: the form is not imported: it is in the trash",
		"skipped: the form is not imported: it is an auto-draft",
		"review: no text was found for the label, the text of the label element around the tag; the name \"a\" is the label here -> /fields/0/label",
		"review: the template has no submit button with a text; \"Send\", whiteroom's own word, is the text here -> /submitLabel",
		"review: the form has no message for after sending; whiteroom's own words, \"Your message has been sent.\", are the message here -> /message",
	})
}

func (x wxrEntry) withStatus(status string) wxrEntry {
	x.status = status
	return x
}

func TestFormsTitle(t *testing.T) {
	item := formItem(7, `[text a]`)
	item.title = ""
	r := runForms(t, "en", nil, item)
	if r.forms[0].Title != "7" || !slices.Contains(r.lines, "changed: the form has no title that can be used; its post ID is the title here -> /title") {
		t.Errorf("the title is %q; the report %q", r.forms[0].Title, r.lines)
	}
	item.title = "News &amp; <i>Mail</i>"
	r = runForms(t, "en", nil, item)
	if got := r.forms[0].Title; got != "News & <i>Mail</i>" {
		t.Errorf("the title is %q", got)
	}
}

func TestFormsUnreadableValue(t *testing.T) {
	const bad = `a:1:{s:9:"recipient";`
	for _, tt := range []struct {
		key, instead string
		notify       bool
	}{
		{"_mail", "the form has no addresses to notify here", false},
		{"_mail_2", "the second mail is not imported", true},
		{"_messages", `whiteroom's own words, "Your message has been sent.", are the message after sending here`, true},
	} {
		meta := [][2]string{{tt.key, bad}}
		if tt.key != "_mail" {
			meta = append(meta, mailMeta("a@example.jp"))
		}
		r, err := tryForms(t, "en", nil, formItem(7, `[text a]`, meta...))
		if err != nil || len(r.forms) != 1 {
			t.Errorf("Forms with an unreadable %s = %d forms, %v, want the form and no error", tt.key, len(r.forms), err)
			continue
		}
		f := r.forms[0]
		if got := len(f.Notify) == 1; got != tt.notify {
			t.Errorf("with an unreadable %s the form notifies %q, want an address: %t", tt.key, f.Notify, tt.notify)
		}
		if f.Message["en"] != "Your message has been sent." {
			t.Errorf("with an unreadable %s the message is %q, want the default", tt.key, f.Message["en"])
		}
		prefix := `skipped: [` + tt.key + `] the value of "` + tt.key + `": byte `
		if !slices.ContainsFunc(r.lines, func(l string) bool { return strings.HasPrefix(l, prefix) && strings.HasSuffix(l, "; "+tt.instead) }) {
			t.Errorf("with an unreadable %s the report is %q, want a line that starts %q and ends %q", tt.key, r.lines, prefix, "; "+tt.instead)
		}
	}
	// Not serialized: not an array, so there is nothing to read.
	r := runForms(t, "en", nil, formItem(7, `[text a]`, [2]string{"_mail", "plain"}, [2]string{"_messages", "plain"}))
	if len(r.forms) != 1 || r.forms[0].Notify != nil {
		t.Errorf("Forms = %+v", r.forms)
	}
}

func TestFormsDoNotPassValidation(t *testing.T) {
	long := strings.Repeat("a", 1<<20+1)
	page := wxrEntry{id: 3, typ: "page", title: "Page", name: "page", link: "https://example.com/page/",
		content: `[contact-form-7 id="7" title="Form 7"]`}
	r, err := tryForms(t, "en", nil, page, formItem(7, "[text "+long+"]"), formItem(8, `[text ok]`))
	if err != nil {
		t.Fatalf("Forms = %v, want the import to go on", err)
	}
	if len(r.forms) != 1 || r.forms[0].Fields[0].Name != "ok" {
		t.Errorf("Forms made %+v, want only the form 8", r.forms)
	}
	var skipped []string
	for _, l := range r.lines {
		if strings.HasPrefix(l, "skipped: the form is not imported") {
			skipped = append(skipped, l)
		}
	}
	if len(skipped) != 1 || len(skipped[0]) > 500 {
		t.Errorf("the records of the form that is not imported are %q, want one that is short", skipped)
	}
	form7 := r.imp.WXR.Post(7)
	if kind, _, ok := r.imp.IDs.Lookup(PostObject(form7)); ok && kind == content.RefForm {
		t.Error("the form that is not imported has an ID")
	}
	would := r.imp.IDs.NewID(content.RefForm, PostObject(form7).key())
	if _, ok := r.imp.Ref(content.RefForm, would); ok {
		t.Errorf("the form that is not imported is known as %s", would)
	}
	if len(r.imp.madeForms) != 1 || r.imp.madeForms[0].form.ID == would {
		t.Errorf("the forms that are kept for the policy fix-up are %d, want only the form 8", len(r.imp.madeForms))
	}
	c := &bodyConv{env: r.imp.bodyEnv()}
	if _, err := c.formBlock(form7, 7, "Form 7"); err == nil || err.Error() != `the form "Form 7" is not imported` {
		t.Errorf("formBlock for the form that is not imported = %v, want a legacy error", err)
	}
}

func TestFormsInvalidTags(t *testing.T) {
	r := runForms(t, "en", nil, formItem(7, `[text a "b] [radio r "x" "y] [email* e "x@y] [select s "a" multiple] [text your:nick] [select topic "A|a" "B|b"] [text ok]`))
	var names []string
	for _, f := range r.forms[0].Fields {
		names = append(names, f.Name)
	}
	if want := []string{"your-nick", "topic", "ok"}; !slices.Equal(names, want) {
		t.Errorf("the fields are %q, want %q", names, want)
	}
	want := "skipped: [_form] the tags and options of the template are not imported: text (not a valid tag), radio (not a valid tag), " +
		"email (not a valid tag), select (not a valid tag); whiteroom has no such settings"
	if !slices.Contains(r.lines, want) {
		t.Errorf("the report is %q, want the line %q", r.lines, want)
	}
}

func TestFormsEnclosingTagWithTag(t *testing.T) {
	r := runForms(t, "en", nil, formItem(7, `<label>[acceptance a] I agree [text b] [/acceptance]</label>`))
	var names []string
	for _, f := range r.forms[0].Fields {
		names = append(names, f.Name)
	}
	if want := []string{"a", "b"}; !slices.Equal(names, want) {
		t.Errorf("the fields are %q, want %q", names, want)
	}
	if got := r.forms[0].Fields[0]; got.Type != content.FormConsent || got.Label["en"] != "a" {
		t.Errorf("the acceptance field is %+v, want a consent with the name as its label", got)
	}
}

func TestOptionKeysMany(t *testing.T) {
	const k = 40000
	var options []string
	for i := range k {
		options = append(options, "o"+strconv.Itoa(i%(k/2))+":x")
	}
	start := time.Now()
	keys := optionKeys(options)
	d := time.Since(start)
	t.Logf("%d options: %v", k, d)
	if len(keys) != k/2 || keys[0] != "o0" || keys[1] != "o1" {
		t.Errorf("%d keys, the first %q, want %d in the order of the options", len(keys), keys[:2], k/2)
	}
	if d > 2*time.Second {
		t.Errorf("optionKeys took %v", d)
	}
}

func TestFormsReportHasNoAt(t *testing.T) {
	// tryForms fails the test if any note of the report has an @.
	r := runForms(t, "en", map[string]string{"_x@y": ""}, formItem(7, `[text a autocomplete@x] [bogus@tag b@c] [acceptance c]<a href="mailto:a@b.jp">x@y</a>[/acceptance] [submit s@t]`,
		mailMeta("[_x@y], [@bad]")))
	if len(r.forms) != 1 {
		t.Fatalf("%d forms", len(r.forms))
	}
	got := strings.Join(r.lines, "\n")
	if !strings.Contains(got, "%40") {
		t.Errorf("the report has no %%40 for the @ of the WXR: %s", got)
	}
}

func TestFormsArguments(t *testing.T) {
	e, rep := readString(t, "site.xml", entriesWXR(""))
	imp := New("site.xml", e, rep)
	if _, err := imp.Forms(nil, nil); err == nil {
		t.Error("Forms(nil) did not fail")
	}
	if _, err := imp.Forms(&content.Site{DefaultLanguage: "ja!"}, nil); err == nil {
		t.Error("Forms with a language that is not one did not fail")
	}
	forms, err := imp.Forms(&content.Site{Languages: []string{"ja"}, DefaultLanguage: "ja"}, nil)
	if err != nil || len(forms) != 0 {
		t.Errorf("Forms of a WXR with no form = %v, %v", forms, err)
	}
}

// plForms makes the forms of plSample plus the form items, in the site of its three languages.
func plForms(t *testing.T, edit func(items []wxrEntry), forms ...wxrEntry) (*Import, *content.Site, []content.Form) {
	t.Helper()
	s := plSiteSettings()
	terms, items := plSample()
	if edit != nil {
		edit(items)
	}
	imp, site := plPlan(t, s, nil, terms, append(items, forms...)...)
	made, err := imp.Forms(site, s)
	if err != nil {
		t.Fatalf("Forms = %v", err)
	}
	for _, f := range made {
		if err := f.Validate(site, imp.Ref); err != nil {
			t.Errorf("the form %s does not pass Validate: %v", f.ID, err)
		}
	}
	return imp, site, made
}

func TestFormsPolylang(t *testing.T) {
	const tpl = `<label>Name [text* name]</label> <label>Topic [select topic "A|a" "B|b"]</label> ` +
		`[acceptance both]<a href="https://example.com/home/">Home</a>[/acceptance] ` +
		`[acceptance part]<a href="https://example.com/blog/">Blog</a>[/acceptance] ` +
		`[acceptance fr]<a href="https://example.com/fr/accueil/">Accueil</a>[/acceptance] [submit "Go"]`
	french := formItem(8, `[text a]`)
	french.terms = []wxrTermRef{{"language", "fr", "fr"}}
	imp, site, forms := plForms(t, nil, formItem(7, tpl, messagesMeta("Sent!")), french)
	if len(forms) != 2 {
		t.Fatalf("Forms made %d forms, want one for each item", len(forms))
	}
	f := forms[0]
	for _, code := range site.Languages {
		if f.SubmitLabel[code] != "Go" || f.Message[code] != "Sent!" || f.Fields[0].Label[code] != "Name" {
			t.Errorf("in %s the submit button is %q, the message %q, the first label %q", code, f.SubmitLabel[code], f.Message[code], f.Fields[0].Label[code])
		}
		for _, o := range f.Fields[1].Options {
			if o.Label[code] == "" || o.Label[code] != o.Label["en"] {
				t.Errorf("the option %q has the label %q in %s", o.Value, o.Label[code], code)
			}
		}
	}
	if len(f.ThanksPage) != 0 {
		t.Errorf("thanksPage is %v", f.ThanksPage)
	}
	id := func(post int64) string { return lookupID(t, imp, post) }
	for name, want := range map[string]content.Localized{
		"both": {"en": id(100), "fr": id(101), "de": id(102)},
		"part": {"en": id(110), "fr": id(111)},
		"fr":   {"en": id(100), "fr": id(101), "de": id(102)},
	} {
		i := slices.IndexFunc(f.Fields, func(x content.FormField) bool { return x.Name == name })
		if i < 0 || !reflect.DeepEqual(f.Fields[i].Policy, want) {
			t.Errorf("the policy of %s is %v, want %v", name, f.Fields[i].Policy, want)
		}
	}
	if got := plLines(imp, "Contact Form 7 has one text"); len(got) != 2 {
		t.Errorf("the same texts are recorded %d times, want once for each form: %q", len(got), got)
	}
	want := []string{`review: the page of the link to the privacy policy has no translation of Polylang that is imported in "de"; the consent has no policy in it`}
	sameStrings(t, "the notes about the missing policy", plLines(imp, "no translation of Polylang"), want)

	// A translation that is not imported is not one.
	imp, _, forms = plForms(t, func(items []wxrEntry) {
		for i := range items {
			if items[i].id == 111 {
				items[i].status = "trash"
			}
		}
	}, formItem(7, tpl))
	if p := forms[0].Fields[3].Policy; len(p) != 1 || p["en"] == "" {
		t.Errorf("the policy with the translation in the trash is %v, want the English page only", p)
	}
	if got := plLines(imp, "no translation of Polylang"); len(got) != 1 || !strings.Contains(got[0], `"fr", "de"`) {
		t.Errorf("the notes about the missing policy: %q", got)
	}
}

func TestFormsPolylangDefaultsAndOneLanguage(t *testing.T) {
	// A form with no submit button, no label and no messages has the default words, in each language.
	_, _, forms := plForms(t, nil, formItem(7, `[text a] [select b "x"]`))
	f := forms[0]
	for _, code := range []string{"en", "fr", "de"} {
		if f.SubmitLabel[code] != "Send" || f.Message[code] != "Your message has been sent." || f.Fields[1].Options[0].Label[code] != "x" {
			t.Errorf("in %s: %q, %q, %v", code, f.SubmitLabel[code], f.Message[code], f.Fields[1].Options)
		}
	}
	// A site of one language has no record of the texts.
	r := runForms(t, "en", nil, formItem(7, `[text a]`))
	for _, l := range r.lines {
		if strings.Contains(l, "Contact Form 7 has one text") {
			t.Errorf("a site of one language has the record %q", l)
		}
	}
	if len(r.forms[0].SubmitLabel) != 1 {
		t.Errorf("the submit button is %v", r.forms[0].SubmitLabel)
	}
}

// A translation group that has many members in languages over the limit does not make the policy of each consent slow: the
// group keeps the members of the languages that are imported.
func TestFormsPolylangPolicyOfGroupWithManyDroppedMembers(t *testing.T) {
	const dropped, consents = 2000, 2000
	var terms []string
	s := plSiteSettings()
	s.Languages = map[string]LanguageSettings{}
	for i := range maxPolylangLanguages {
		code := string(rune('a'+i/26)) + string(rune('a'+i%26))
		terms = append(terms, plLanguageXML(1000+i, code, "L"+code, ""))
		ls := LanguageSettings{Code: code}
		if i > 0 {
			ls.Name = "N"
		}
		s.Languages[code] = ls
	}
	s.Site.Language = "aa"
	items := []wxrEntry{plItem(1, "page", "https://example.com/policy/", "aa", "pll_g"), plItem(2, "page", "https://example.com/ab/policy/", "ab", "pll_g")}
	for i := range dropped {
		items = append(items, plItem(10+i, "page", fmt.Sprintf("https://example.com/zz%d/p/", i), fmt.Sprintf("zz%d", i), "pll_g"))
	}
	for i := range consents {
		items = append(items, formItem(100000+i, `[text a] [acceptance x]<a href="https://example.com/policy/">Policy</a>[/acceptance]`))
	}
	e, rep := readString(t, "site.xml", plWXR("", terms, items...))
	imp := New("site.xml", e, rep)
	if err := imp.PlanEntries(s, nil); err != nil {
		t.Fatal(err)
	}
	if err := imp.PlanMedia(); err != nil {
		t.Fatal(err)
	}
	site, err := imp.Site(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	if g := imp.index().polylang().PostGroup(1); g == nil || len(g.Members) != 2 || len(imp.unplanned) != dropped {
		t.Fatalf("the group is %+v, and %d items are not planned", g, len(imp.unplanned))
	}
	start := time.Now()
	forms, err := imp.Forms(site, s)
	if err != nil || len(forms) != consents {
		t.Fatalf("Forms = %d, %v", len(forms), err)
	}
	if took := time.Since(start); took > time.Minute {
		t.Errorf("Forms took %v", took)
	}
	policy := forms[0].Fields[1].Policy
	if len(policy) != 2 || policy["aa"] == "" || policy["ab"] == "" {
		t.Errorf("the policy is %v, want it in aa and ab", policy)
	}
}

func TestFormsPolylangPolicyOfDiscardedEntry(t *testing.T) {
	imp, site, forms := plForms(t, nil, formItem(7, `[text a] [acceptance x]<a href="https://example.com/home/">Home</a>[/acceptance]`))
	if len(forms) != 1 || len(forms[0].Fields[1].Policy) != 3 {
		t.Fatalf("the forms are %+v, want one with a policy in three languages", forms)
	}
	imp.leaveOutPolicies(forms[0].Fields[1].Policy["fr"])
	if p := forms[0].Fields[1].Policy; len(p) != 2 || p["fr"] != "" {
		t.Errorf("after leaving out the French page the policy is %v", p)
	}
	if err := forms[0].Validate(site, imp.Ref); err != nil {
		t.Errorf("Validate = %v", err)
	}
}
