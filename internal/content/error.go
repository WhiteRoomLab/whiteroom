package content

import (
	"cmp"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
)

// Error is a problem at Path, an RFC 6901 JSON Pointer ("" for the root). In a document read from a file, it is
// also at Line and Column of File, which start at 1; Column counts characters, and is 0 if only the line is known.
type Error struct {
	Path   string
	Msg    string
	File   string
	Line   int
	Column int
}

func (e *Error) Error() string {
	s := e.Msg
	if e.Path != "" {
		s = e.Path + ": " + s
	}
	var loc []string
	if e.File != "" {
		loc = append(loc, e.File)
	}
	if e.Line > 0 {
		loc = append(loc, strconv.Itoa(e.Line))
		if e.Column > 0 {
			loc = append(loc, strconv.Itoa(e.Column))
		}
	}
	if len(loc) > 0 {
		s = strings.Join(loc, ":") + ": " + s
	}
	return s
}

// Errors lists the problems found by Validate, in document order, or by LoadSite in the files of the site settings.
type Errors []*Error

func (es Errors) Error() string {
	msgs := make([]string, len(es))
	for i, e := range es {
		msgs[i] = e.Error()
	}
	return strings.Join(msgs, "\n")
}

// ErrorsOf returns the problems in err: those of Errors, an *Error, or else err as one at the root.
func ErrorsOf(err error) Errors {
	var es Errors
	var e *Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &es):
		return es
	case errors.As(err, &e):
		return Errors{e}
	}
	return Errors{{Msg: err.Error()}}
}

// Sorted returns a copy of es sorted by file, line, column, JSON Pointer and message, without duplicates, as the build
// sorts the problems of each of its stages (4.3).
func (es Errors) Sorted() Errors {
	es = slices.Clone(es)
	slices.SortFunc(es, func(a, b *Error) int {
		return cmp.Or(
			strings.Compare(a.File, b.File),
			cmp.Compare(a.Line, b.Line),
			cmp.Compare(a.Column, b.Column),
			strings.Compare(a.Path, b.Path),
			strings.Compare(a.Msg, b.Msg),
		)
	})
	return slices.CompactFunc(es, func(a, b *Error) bool { return *a == *b })
}

// InDir returns copies of es with their files in dir, as the build puts the problems of the theme in theme/.
func (es Errors) InDir(dir string) Errors {
	in := make(Errors, len(es))
	for i, e := range es {
		c := *e
		c.File = path.Join(dir, c.File)
		in[i] = &c
	}
	return in
}

type checker struct {
	errs Errors
	doc  *docState // nil outside a document of blocks, as in Style.Validate and RichText.Validate
}

func (c *checker) addf(path, format string, args ...any) {
	c.errs = append(c.errs, &Error{Path: path, Msg: fmt.Sprintf(format, args...)})
}

func (c *checker) add(path string, err error) {
	if err == nil {
		return
	}
	c.errs = append(c.errs, &Error{Path: path, Msg: err.Error()})
}

// required checks v, the value of the required item key at the root, with check, or reports it missing.
func (c *checker) required(key, v string, check func(string) error) {
	if v == "" {
		c.addf("/"+key, "missing %s", key)
	} else {
		c.add("/"+key, check(v))
	}
}

// addError adds err, which has its own path as an *Error from reading JSON, if it is not nil.
func (c *checker) addError(err error) {
	var e *Error
	switch {
	case err == nil:
	case errors.As(err, &e):
		c.errs = append(c.errs, e)
	default:
		c.errs = append(c.errs, &Error{Msg: err.Error()})
	}
}

func (c *checker) result() error {
	if len(c.errs) == 0 {
		return nil
	}
	return c.errs
}
