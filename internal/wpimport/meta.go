package wpimport

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/phpserialize"
	"github.com/WhiteRoomLab/whiteroom/internal/wxr"
)

// firstMeta returns the first of the postmeta l that has the key.
func firstMeta(l wxr.MetaList, key string) (wxr.Meta, bool) {
	for _, m := range l {
		if m.Key == key {
			return m, true
		}
	}
	return wxr.Meta{}, false
}

// metaID reads the postmeta key as an ID of 1 or more, and returns 0 if it is not one.
func metaID(it *wxr.Item, key string) (int64, wxr.Meta) {
	m, ok := firstMeta(it.Meta, key)
	if !ok {
		return 0, m
	}
	v := strings.TrimSpace(m.Value)
	if v == "" || !isDigits(v) {
		return 0, m
	}
	id, err := strconv.ParseInt(v, 10, 64)
	if err != nil || id < 1 {
		return 0, m
	}
	return id, m
}

// phpSpace is the set of characters that PHP's trim removes by default.
const phpSpace = " \t\n\r\v\x00"

// Unserialize returns the value of m, a postmeta or termmeta of the record src, as WordPress's maybe_unserialize does:
// if it looks serialized, the value that it serializes, and if not, the string as written. A value that cannot be read
// is a *content.Error at the place of m, with the byte of the value where reading failed. If it can only be read by
// counting the LF in a string as CRLF, which an XML parser turned into LF, it is read so, and rep, if it is not nil, has
// a note for it.
func Unserialize(rep *Report, src Source, m wxr.Meta) (phpserialize.Value, error) {
	if !phpserialize.LooksSerialized(m.Value) {
		return phpserialize.Value{Kind: phpserialize.String, Str: m.Value}, nil
	}
	s := strings.TrimLeft(m.Value, phpSpace)
	lead := len(m.Value) - len(s)
	s = strings.TrimRight(s, phpSpace)
	v, err := phpserialize.Unserialize(s)
	if err == nil {
		return v, nil
	}
	if v, n, crlfErr := phpserialize.UnserializeCRLF(s); crlfErr == nil {
		if rep != nil {
			msg := fmt.Sprintf("read the serialized value by counting the LF line breaks in %s as CRLF "+
				"(XML turns CRLF into LF); the line breaks are kept as LF", plural(n, "string", "strings"))
			rep.Add(Note{Kind: Changed, Source: MetaSource(src, m), Message: msg})
		}
		return v, nil
	}
	msg := err.Error()
	var pe *phpserialize.Error
	if errors.As(err, &pe) {
		msg = fmt.Sprintf("byte %d: %s", lead+pe.Offset, pe.Msg)
	}
	return phpserialize.Value{}, &content.Error{
		File: src.File, Line: m.Line, Column: m.Column,
		Msg: fmt.Sprintf("the value of %q: %s", m.Key, msg),
	}
}
