package dbschema

import (
	"encoding/hex"
	"math"
	"strings"
	"testing"

	"github.com/WhiteRoomLab/whiteroom/internal/dbwire"
)

func TestTables(t *testing.T) {
	var appendOnly []uint32
	for table := range uint32(100) {
		if AppendOnly(table) {
			appendOnly = append(appendOnly, table)
		}
	}
	if len(appendOnly) != 3 || appendOnly[0] != 3 || appendOnly[1] != 4 || appendOnly[2] != 5 {
		t.Errorf("append only tables: %v, want 3, 4, 5", appendOnly)
	}
	if AppendOnly(TableChains) {
		t.Error("the table chains is append only: the maintenance of the daemon replaces its start rows")
	}
	if AppendOnly(math.MaxUint32) {
		t.Error("the table 2^32-1 is append only")
	}
	if TableVersion != 11 || TableMeta != 1 || MetaSchema != "schema" || TableHistory != 3 || TableRevisions != 4 ||
		TableEntryRevisions != 5 || TableHeads != 11 || TableChains != 12 || MaxHeadKey != 64 || dbwire.MaxHeadLine != 255 {
		t.Error("a fact about the tables is not the one of the plan")
	}

	line := "audit head login 12 sha256:" + strings.Repeat("0123456789abcdef", 4)
	for _, c := range []struct {
		name       string
		key, value string
		ok         bool
	}{
		{"a head", "login", line, true},
		{"the key with every kind of character", "aZ09._-", line, true},
		{"the shortest", "a", " ", true},
		{"the longest key", strings.Repeat("k", 64), line, true},
		{"the longest line", "login", strings.Repeat("~", 255), true},
		{"all printable", "login", " !\"#$%&'()*+,-./0123456789:;<=>?@AZ[\\]^_`az{|}~", true},
		{"an empty key", "", line, false},
		{"a key of 65 bytes", strings.Repeat("k", 65), line, false},
		{"a key with a space", "log in", line, false},
		{"a key with a slash", "a/b", line, false},
		{"a key with a newline", "a\n", line, false},
		{"a key that is not ASCII", "café", line, false},
		{"an empty line", "login", "", false},
		{"a line of 256 bytes", "login", strings.Repeat("a", 256), false},
		{"a line with a newline", "login", line + "\n", false},
		{"a line with a newline inside", "login", "a\nb", false},
		{"a line with a tab", "login", "a\tb", false},
		{"a line with 0x7F", "login", "a\x7fb", false},
		{"a line with 0x1F", "login", "a\x1fb", false},
		{"a line with a NUL", "login", "a\x00b", false},
		{"a line that is not ASCII", "login", "café", false},
	} {
		if got := ValidHeadRow([]byte(c.key), []byte(c.value)); got != c.ok {
			t.Errorf("%s: ValidHeadRow = %v, want %v", c.name, got, c.ok)
		}
	}
	if ValidHeadRow(nil, nil) || ValidHeadRow([]byte("login"), nil) {
		t.Error("nil is a valid row")
	}
}

func TestParseHeadLine(t *testing.T) {
	hex64 := strings.Repeat("0123456789abcdef", 4)
	var hash [32]byte
	for i := range hash {
		hash[i] = byte(i * 7)
	}
	for _, c := range []struct {
		line string
		log  string
		n    uint64
	}{
		{"audit head login 1 sha256:" + hex64, "login", 1},
		{"audit head activity 12 sha256:" + hex64, "activity", 12},
		{"audit head activity 18446744073709551615 sha256:" + hex64, "activity", math.MaxUint64},
	} {
		log, n, h, ok := ParseHeadLine([]byte(c.line))
		if !ok || log != c.log || n != c.n || hex.EncodeToString(h[:]) != hex64 {
			t.Errorf("ParseHeadLine(%q) = %q, %d, %x, %v", c.line, log, n, h, ok)
		}
		if !dbwire.ValidHeadLine([]byte(c.line)) {
			t.Errorf("%q is no valid row of the heads", c.line)
		}
	}
	line := "audit head login 3 sha256:" + hex.EncodeToString(hash[:])
	if log, n, h, ok := ParseHeadLine([]byte(line)); !ok || log != "login" || n != 3 || h != hash {
		t.Errorf("ParseHeadLine(%q) = %q, %d, %x, %v", line, log, n, h, ok)
	}
	for name, line := range map[string]string{
		"nil":                        "",
		"no prefix":                  "login 1 sha256:" + hex64,
		"a prefix of a logger":       "journal: audit head login 1 sha256:" + hex64,
		"a log that is not one":      "audit head other 1 sha256:" + hex64,
		"a log in upper case":        "audit head Login 1 sha256:" + hex64,
		"the number 0":               "audit head login 0 sha256:" + hex64,
		"a leading zero":             "audit head login 01 sha256:" + hex64,
		"a plus sign":                "audit head login +1 sha256:" + hex64,
		"a negative number":          "audit head login -1 sha256:" + hex64,
		"a number over 64 bits":      "audit head login 18446744073709551616 sha256:" + hex64,
		"a number that is no number": "audit head login x sha256:" + hex64,
		"hash digits in upper case":  "audit head login 1 sha256:" + strings.ToUpper(hex64),
		"a digit that is not hex":    "audit head login 1 sha256:" + hex64[:63] + "g",
		"63 digits":                  "audit head login 1 sha256:" + hex64[:63],
		"65 digits":                  "audit head login 1 sha256:" + hex64 + "0",
		"another algorithm":          "audit head login 1 sha512:" + hex64,
		"no algorithm":               "audit head login 1 " + hex64,
		"two spaces":                 "audit head login  1 sha256:" + hex64,
		"a tab":                      "audit head login\t1 sha256:" + hex64,
		"a space at the end":         "audit head login 1 sha256:" + hex64 + " ",
		"a newline at the end":       "audit head login 1 sha256:" + hex64 + "\n",
		"a field more":               "audit head login 1 sha256:" + hex64 + " x",
		"a field less":               "audit head login sha256:" + hex64,
		"the prefix in upper case":   "AUDIT HEAD login 1 sha256:" + hex64,
		"the prefix without a space": "audit headlogin 1 sha256:" + hex64,
		"a space before the prefix":  " audit head login 1 sha256:" + hex64,
	} {
		if log, n, h, ok := ParseHeadLine([]byte(line)); ok {
			t.Errorf("%s: ParseHeadLine(%q) = %q, %d, %x", name, line, log, n, h)
		}
	}
}
