package content

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func errorPaths(t *testing.T, err error) []string {
	t.Helper()
	if err == nil {
		return nil
	}
	var es Errors
	if !errors.As(err, &es) {
		t.Fatalf("error %q (%T) is not Errors", err, err)
	}
	paths := make([]string, len(es))
	for i, e := range es {
		paths[i] = e.Path
	}
	return paths
}

func TestError(t *testing.T) {
	tests := []struct {
		name string
		err  *Error
		want string
	}{
		{name: "root", err: &Error{Path: "", Msg: "m"}, want: "m"},
		{name: "nested", err: &Error{Path: "/a/0", Msg: "m"}, want: "/a/0: m"},
		{name: "position", err: &Error{Path: "/a/0", Msg: "m", Line: 3, Column: 15}, want: "3:15: /a/0: m"},
		{
			name: "file and position",
			err:  &Error{Path: "/types/works/url", Msg: "m", File: "site/schema.yaml", Line: 12, Column: 5},
			want: "site/schema.yaml:12:5: /types/works/url: m",
		},
		{name: "file", err: &Error{Path: "/a", Msg: "m", File: "settings.json"}, want: "settings.json: /a: m"},
		{name: "file at the root", err: &Error{Msg: "m", File: "settings.json"}, want: "settings.json: m"},
		{name: "position at the root", err: &Error{Msg: "m", Line: 1, Column: 1}, want: "1:1: m"},
		{
			name: "file and position without a path",
			err:  &Error{Msg: "unexpected end of JSON input", File: "settings.json", Line: 4, Column: 2},
			want: "settings.json:4:2: unexpected end of JSON input",
		},
		{name: "column without a line", err: &Error{Path: "/a", Msg: "m", Column: 7}, want: "/a: m"},
		{
			name: "file and line without a column",
			err:  &Error{Msg: "unexpected EOF", File: "templates/entry.html", Line: 3},
			want: "templates/entry.html:3: unexpected EOF",
		},
		{name: "line without a column", err: &Error{Path: "/a", Msg: "m", Line: 3}, want: "3: /a: m"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.err.Error(); got != tt.want {
				t.Errorf("Error() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestErrors(t *testing.T) {
	tests := []struct {
		name string
		errs Errors
		want string
	}{
		{name: "one", errs: Errors{{Path: "/a", Msg: "m"}}, want: "/a: m"},
		{name: "two", errs: Errors{{Path: "", Msg: "m"}, {Path: "/a/0", Msg: "n"}}, want: "m\n/a/0: n"},
		{
			name: "files",
			errs: Errors{
				{Msg: "m", File: "settings.json", Line: 1, Column: 1},
				{Path: "/types", Msg: "n", File: "site/schema.yaml", Line: 2, Column: 1},
			},
			want: "settings.json:1:1: m\nsite/schema.yaml:2:1: /types: n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.errs.Error(); got != tt.want {
				t.Errorf("Error() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestChecker(t *testing.T) {
	tests := []struct {
		name  string
		run   func(c *checker)
		paths []string
		msg   string
	}{
		{name: "empty", run: func(*checker) {}},
		{name: "nil error", run: func(c *checker) { c.add("/a", nil) }},
		{
			name: "in order",
			run: func(c *checker) {
				c.addf("/b", "unknown mark type %q", "blink")
				c.add("", errors.New("empty object"))
				c.add("/a", nil)
				c.addf("/a/0", "empty text")
			},
			paths: []string{"/b", "", "/a/0"},
			msg:   "/b: unknown mark type \"blink\"\nempty object\n/a/0: empty text",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var c checker
			tt.run(&c)
			err := c.result()
			if tt.paths == nil && err != nil {
				t.Fatalf("result() = %#v, want nil", err)
			}
			if got := errorPaths(t, err); !reflect.DeepEqual(got, tt.paths) {
				t.Errorf("paths = %q, want %q", got, tt.paths)
			}
			if err != nil && err.Error() != tt.msg {
				t.Errorf("Error() = %q, want %q", err.Error(), tt.msg)
			}
		})
	}
}

func TestErrorsOf(t *testing.T) {
	e := &Error{Path: "/a", Msg: "bad"}
	es := Errors{e, {Msg: "worse"}}
	if got := ErrorsOf(nil); got != nil {
		t.Errorf("ErrorsOf(nil) = %v, want nil", got)
	}
	if got := ErrorsOf(es); !reflect.DeepEqual(got, es) {
		t.Errorf("ErrorsOf(Errors) = %v, want %v", got, es)
	}
	if got := ErrorsOf(fmt.Errorf("wrapped: %w", e)); len(got) != 1 || got[0] != e {
		t.Errorf("ErrorsOf(wrapped *Error) = %v, want %v", got, Errors{e})
	}
	if got := ErrorsOf(errors.New("plain")); len(got) != 1 || *got[0] != (Error{Msg: "plain"}) {
		t.Errorf("ErrorsOf(plain error) = %v, want one problem at the root", got)
	}
}

func TestErrorsSorted(t *testing.T) {
	in := Errors{
		{File: "b.json", Line: 1, Msg: "m"},
		{File: "a.json", Line: 2, Column: 1, Msg: "m"},
		{File: "a.json", Line: 1, Column: 5, Msg: "m"},
		{File: "a.json", Line: 1, Column: 5, Path: "/z", Msg: "m"},
		{File: "a.json", Line: 1, Column: 5, Path: "/a", Msg: "n"},
		{File: "a.json", Line: 1, Column: 5, Path: "/a", Msg: "m"},
		{File: "a.json", Line: 1, Column: 5, Path: "/a", Msg: "m"},
		{File: "a.json", Line: 1, Column: 2, Msg: "m"},
	}
	orig := slices.Clone(in)
	var got []string
	for _, e := range in.Sorted() {
		got = append(got, e.Error())
	}
	want := []string{
		"a.json:1:2: m",
		"a.json:1:5: m",
		"a.json:1:5: /a: m",
		"a.json:1:5: /a: n",
		"a.json:1:5: /z: m",
		"a.json:2:1: m",
		"b.json:1: m",
	}
	if !slices.Equal(got, want) {
		t.Errorf("Sorted() =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if !slices.Equal(in, orig) {
		t.Errorf("Sorted() changed its receiver: %v, want %v", in, orig)
	}
	if got := Errors(nil).Sorted(); got != nil {
		t.Errorf("Errors(nil).Sorted() = %v, want nil", got)
	}
}

func TestErrorsInDir(t *testing.T) {
	in := Errors{{File: "templates/list.html", Line: 3, Msg: "m"}, {Msg: "root"}}
	got := in.InDir("theme")
	if len(got) != 2 || got[0].File != "theme/templates/list.html" || got[0].Line != 3 || got[1].File != "theme" {
		t.Errorf("InDir() = %v, want the files in theme/, and theme for a problem without a file", got)
	}
	if in[0].File != "templates/list.html" || in[1].File != "" {
		t.Errorf("InDir() changed its receiver: %v", in)
	}
	if got := (Errors{}).InDir("theme"); got == nil || len(got) != 0 {
		t.Errorf("Errors{}.InDir() = %#v, want an empty slice that is not nil", got)
	}
}
