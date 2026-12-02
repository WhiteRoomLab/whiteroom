//go:build linux && cgo && whiteroom_core

package core

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// sparkOffFiles are the files of the C layers and of the tables, which are not in SPARK: every other unit is proved.
var sparkOffFiles = []string{
	"ada/src/core-c_api-decide.adb",
	"ada/src/core-c_api-decide.ads",
	"ada/src/core-c_api.adb",
	"ada/src/core-c_api.ads",
	"ada/src/core-c_salvage.adb",
	"ada/src/core-c_salvage.ads",
	"ada/src/core-c_write.adb",
	"ada/src/core-c_write.ads",
	"ada/src/core-checks.adb",
	"ada/src/core-checks.ads",
	"ada/src/core-crc-tables.adb",
}

// adaCode is src without its comments and the text of its strings: what the rules look at.
func adaCode(src string) string {
	var out strings.Builder
	for i := 0; i < len(src); i++ {
		switch c := src[i]; {
		case c == '-' && i+1 < len(src) && src[i+1] == '-':
			for i < len(src) && src[i] != '\n' {
				i++
			}
			out.WriteByte('\n')
		case c == '"':
			// A string; "" inside it is a quote.
			for i++; i < len(src); i++ {
				if src[i] == '"' {
					if i+1 >= len(src) || src[i+1] != '"' {
						break
					}
					i++
				}
			}
			out.WriteString(`""`)
		case c == '\'' && i+2 < len(src) && src[i+2] == '\'':
			// A character literal; an attribute (X'Length) has no second quote.
			out.WriteString("' '")
			i += 2
		default:
			out.WriteByte(c)
		}
	}
	return out.String()
}

var (
	adaForbidden = map[string]*regexp.Regexp{
		"pragma Annotate":    regexp.MustCompile(`(?i)\bpragma\s+annotate\b`),
		"pragma Assume":      regexp.MustCompile(`(?i)\bpragma\s+assume\b`),
		"an Annotate aspect": regexp.MustCompile(`(?i)\bannotate\s*=>`),
	}
	adaSparkMode = regexp.MustCompile(`(?i)\bspark_mode\b\s*(?:\(\s*|=>\s*)(?:value\s*=>\s*)?(\w+)`)
	adaSparkOn   = regexp.MustCompile(`(?i)\bpragma\s+spark_mode\s*\(\s*on\s*\)\s*;`)
)

// A unit that justifies a check, assumes one, or leaves SPARK, and a unit that forgets SPARK_Mode, would pass the proof
// job (gnatprove accepts them): the rules of AGENTS.md are checked here.
func TestSource(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("ada", "src", "*.ad[sb]"))
	if err != nil || len(files) < 40 {
		t.Fatalf("the sources: %d files, %v", len(files), err)
	}
	config := filepath.Join("ada", "gnat.adc")
	var off []string
	for _, f := range append(files, config) {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		code := adaCode(string(b))
		for what, re := range adaForbidden {
			if re.MatchString(code) {
				t.Errorf("%s has %s: a check is proved, not justified", f, what)
			}
		}
		for _, m := range adaSparkMode.FindAllStringSubmatch(code, -1) {
			if !strings.EqualFold(m[1], "on") {
				off = append(off, filepath.ToSlash(f))
				break
			}
		}
		if f == config && !adaSparkOn.MatchString(code) {
			t.Errorf("%s does not say pragma SPARK_Mode (On): a unit without SPARK_Mode would not be proved", f)
		}
	}
	slices.Sort(off)
	for _, f := range off {
		if !slices.Contains(sparkOffFiles, f) {
			t.Errorf("%s leaves SPARK: only the C layers and the tables do (sparkOffFiles)", f)
		}
	}
	for _, f := range sparkOffFiles {
		if !slices.Contains(off, f) {
			t.Errorf("%s is in sparkOffFiles but is in SPARK", f)
		}
	}
}
