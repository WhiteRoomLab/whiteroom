//go:build darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd

package build

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/html"
	"github.com/WhiteRoomLab/whiteroom/internal/serve"
)

// checkCSP checks that the pages in public, the directory of a release, fit the CSP of the built-in server: no
// style, no inline script, no javascript: URL, nothing that the policy refuses to load.
func checkCSP(t *testing.T, public, siteURL string) {
	t.Helper()
	for _, name := range listFiles(t, public) {
		if path.Ext(name) != ".html" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(public, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range pageProblems(name, string(data), siteURL) {
			t.Error(p)
		}
	}
}

// urlAttrs are the attributes whose values are URLs that a javascript: value would run.
var urlAttrs = []string{"href", "src", "action", "formaction", "poster", "cite", "data"}

// pageProblems returns what in the page s, whose file is name, the CSP refuses: style elements and attributes, event
// handler attributes, javascript: URLs, scripts that are not data blocks and have no src, scripts, stylesheets and a
// base that are not under siteURL, and objects and embeds.
func pageProblems(name, s, siteURL string) []string {
	doc, err := html.Parse(s, html.Options{})
	if err != nil {
		return []string{fmt.Sprintf("%s: %v", name, err)}
	}
	var problems []string
	add := func(n *html.Node, format string, args ...any) {
		problems = append(problems, fmt.Sprintf("%s: <%s> %s", name, n.Name, fmt.Sprintf(format, args...)))
	}
	attr := func(n *html.Node, name string) (string, bool) {
		for _, a := range n.Attrs {
			if a.Namespace == "" && a.Name == name {
				return a.Value, true
			}
		}
		return "", false
	}
	outside := func(n *html.Node, what, v string) {
		u, err := url.Parse(v)
		if err != nil || ((u.Scheme != "" || u.Host != "") && !strings.HasPrefix(v, siteURL+"/")) {
			add(n, "has %s %q, which is not under the site URL", what, v)
		}
	}
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			for _, a := range n.Attrs {
				switch {
				case a.Namespace == "" && a.Name == "style":
					add(n, "has a style attribute")
				case a.Namespace == "" && strings.HasPrefix(strings.ToLower(a.Name), "on"):
					add(n, "has the attribute %s", a.Name)
				case (a.Namespace == "" && slices.Contains(urlAttrs, a.Name)) || (a.Namespace == "xlink" && a.Name == "href"):
					if isJavaScriptURL(a.Value) {
						add(n, "has %s=%q", a.Name, a.Value)
					}
				}
			}
			switch n.Name {
			case "style", "object", "embed":
				add(n, "is an element that the CSP refuses")
			case "script":
				src, ok := attr(n, "src")
				typ, _ := attr(n, "type")
				switch {
				case ok:
					outside(n, "src", src)
				case !strings.EqualFold(typ, "application/ld+json"):
					add(n, "has no src")
				}
			case "link":
				rel, _ := attr(n, "rel")
				if href, ok := attr(n, "href"); ok && slices.ContainsFunc(strings.Fields(rel), func(s string) bool {
					return strings.EqualFold(s, "stylesheet")
				}) {
					outside(n, "href", href)
				}
			case "base":
				if href, ok := attr(n, "href"); ok {
					outside(n, "href", href)
				}
			}
		}
		if n.Content != nil {
			walk(n.Content)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return problems
}

// isJavaScriptURL reports whether v starts, as a browser reads it, with javascript:.
func isJavaScriptURL(v string) bool {
	v = strings.TrimFunc(v, func(r rune) bool { return r <= ' ' })
	v = strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, v)
	return strings.HasPrefix(strings.ToLower(v), "javascript:")
}

// TestPageProblems checks pageProblems against pages that the CSP refuses and pages that it does not.
func TestPageProblems(t *testing.T) {
	const siteURL = "https://example.com"
	page := func(head, body string) string {
		return "<!doctype html><html><head>" + head + "</head><body>" + body + "</body></html>"
	}
	for _, tt := range []struct {
		what string
		html string
		bad  bool
	}{
		{"a style element", page("<style>p{}</style>", ""), true},
		{"a style attribute", page("", `<p style="x">`), true},
		{"an onclick attribute", page("", `<p onclick="x">`), true},
		{"a javascript: URL", page("", `<a href="javascript:x">`), true},
		{"a JavaScript: URL", page("", `<a href="JavaScript:x">`), true},
		{"a javascript: URL after a space", page("", `<a href=" javascript:x">`), true},
		{"a javascript: URL with a tab", page("", "<a href=\"java\tscript:x\">"), true},
		{"a javascript: action", page("", `<form action="javascript:x">`), true},
		{"an xlink:href with javascript:", page("", `<svg><a xlink:href="javascript:x"></a></svg>`), true},
		{"a script without src", page("", `<script>x</script>`), true},
		{"a script with another site", page("", `<script src="https://cdn.example.net/a.js"></script>`), true},
		{"a script with another host", page("", `<script src="//cdn.example.net/a.js"></script>`), true},
		{"a stylesheet of another site", page(`<link rel="stylesheet" href="https://cdn.example.net/a.css">`, ""), true},
		{"an alternate stylesheet", page(`<link rel="alternate stylesheet" href="https://cdn.example.net/a.css">`, ""), true},
		{"a stylesheet of a site that starts with the site URL",
			page(`<link rel="stylesheet" href="https://example.com.example.net/a.css">`, ""), true},
		{"an object", page("", `<object></object>`), true},
		{"an embed", page("", `<embed>`), true},
		{"a base of another site", page(`<base href="https://other.example.net/">`, ""), true},
		{"a style attribute in a template", page("", `<template><p style="x"></p></template>`), true},
		{"a style element in an SVG", page("", `<svg><style>p{}</style></svg>`), true},
		{"a data block", page(`<script type="application/ld+json">{}</script>`, ""), false},
		{"a data block in capitals", page(`<script type="Application/LD+JSON">{}</script>`, ""), false},
		{"a stylesheet of the site", page(`<link rel="stylesheet" href="/css/site.css">`, ""), false},
		{"a stylesheet under the site URL", page(`<link rel="stylesheet" href="https://example.com/css/a.css">`, ""), false},
		{"a script of the site", page("", `<script src="/a.js"></script>`), false},
		{"a link", page("", `<a href="/x">`), false},
		{"an image of another site", page("", `<img src="https://other.example.net/a.png">`), false},
		{"a base under the site URL", page(`<base href="https://example.com/">`, ""), false},
	} {
		t.Run(tt.what, func(t *testing.T) {
			got := pageProblems("page.html", tt.html, siteURL)
			if tt.bad && len(got) == 0 {
				t.Errorf("pageProblems(%q) = none, want a problem", tt.html)
			}
			if !tt.bad && len(got) > 0 {
				t.Errorf("pageProblems(%q) = %q, want none", tt.html, got)
			}
		})
	}
}

// checkNotify checks that no file in public, the directory of a release, has an address that a form of the sample site
// notifies.
func checkNotify(t *testing.T, public string) {
	t.Helper()
	docs, err := openSample(t).Documents(content.RefForm)
	if err != nil {
		t.Fatal(err)
	}
	var addrs []string
	for _, f := range docs {
		var form content.Form
		if err := json.Unmarshal(f.Data, &form); err != nil {
			t.Fatalf("%s: %v", f.Name, err)
		}
		addrs = append(addrs, form.Notify...)
	}
	if len(addrs) == 0 {
		t.Fatal("the forms of the sample site notify no address")
	}
	for _, name := range listFiles(t, public) {
		data, err := os.ReadFile(filepath.Join(public, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range addrs {
			if bytes.Contains(data, []byte(a)) {
				t.Errorf("%s has the address %q, which a form notifies", name, a)
			}
		}
	}
}

// checkServed checks that the built-in server, serving the output directory out, answers 200 with the whole file for
// each file in public, the directory of its release, but .htaccess.
func checkServed(t *testing.T, out, public string) {
	t.Helper()
	h, err := serve.New(out, log.New(t.Output(), "", 0))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	base, err := h.Base()
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	skipped := 0
	for _, name := range listFiles(t, public) {
		if name == ".htaccess" {
			skipped++
			continue
		}
		data, err := os.ReadFile(filepath.Join(public, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		segs := strings.Split(name, "/")
		for i, s := range segs {
			segs[i] = url.PathEscape(s)
		}
		p := base + "/" + strings.Join(segs, "/")
		resp, err := client.Get(srv.URL + p)
		if err != nil {
			t.Errorf("%s: GET %s: %v", name, p, err)
			continue
		}
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		switch {
		case err != nil:
			t.Errorf("%s: GET %s: %v", name, p, err)
		case resp.StatusCode != http.StatusOK:
			t.Errorf("%s: GET %s = %d, want 200", name, p, resp.StatusCode)
		case len(body) != len(data):
			t.Errorf("%s: GET %s has %d bytes, want %d", name, p, len(body), len(data))
		}
	}
	if skipped != 1 {
		t.Errorf("%d files of public/ are .htaccess, want 1", skipped)
	}
}
