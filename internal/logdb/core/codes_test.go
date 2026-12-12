//go:build linux && cgo && whiteroom_core

package core

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var (
	cBlockComment = regexp.MustCompile(`(?s)/\*.*?\*/`)
	cDefineLine   = regexp.MustCompile(`(?m)^[ \t]*#[ \t]*define[ \t]+(WR_\w+)[ \t]*(.*)$`)
	cDefineValue  = regexp.MustCompile(`^(?:(-?\d+)|\((-\d+)\))$`)
	cStruct       = regexp.MustCompile(`typedef\s+struct\s*\{([^}]*)\}\s*(\w+)\s*;`)
	cField        = regexp.MustCompile(`^(\w+) (\w+)(?:\[(\d+)\])?$`)
	adaIdent      = regexp.MustCompile(`^\w+$`)
	adaRecord     = regexp.MustCompile(`(?is)\btype\s+(\w+)\s+is\s+record\b(.*?)\bend\s+record\b(\s*with\s+[^;]*?\bConvention\s*=>\s*C\b)?`)
	adaConvRecord = regexp.MustCompile(`(?is)\bend\s+record\s+with\s+[^;]*?\bConvention\s*=>\s*C\b`)
	adaComponent  = regexp.MustCompile(`(?s)^([\w\s,]+?)\s*:\s*([\w.]+)\s*(?::=.*)?$`)
)

// coreHeader is core.h without its comments.
func coreHeader(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("core.h")
	if err != nil {
		t.Fatal(err)
	}
	return cBlockComment.ReplaceAllString(string(b), "")
}

// coreDefines returns every #define WR_ of core.h with its value; a define that is not an integer fails the test.
func coreDefines(t *testing.T) map[string]int64 {
	t.Helper()
	out := map[string]int64{}
	for _, m := range cDefineLine.FindAllStringSubmatch(coreHeader(t), -1) {
		v := cDefineValue.FindStringSubmatch(strings.TrimSpace(m[2]))
		if v == nil {
			t.Fatalf("core.h: %s has the value %q, want an integer", m[1], strings.TrimSpace(m[2]))
		}
		n, err := strconv.ParseInt(v[1]+v[2], 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		if _, dup := out[m[1]]; dup {
			t.Fatalf("core.h defines %s twice", m[1])
		}
		out[m[1]] = n
	}
	if len(out) == 0 {
		t.Fatal("core.h has no #define WR_")
	}
	return out
}

func adaSpec(t *testing.T, file string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("ada", "src", file))
	if err != nil {
		t.Fatal(err)
	}
	return adaCode(string(b))
}

// adaEnum returns the literals of the enumeration typ, in order.
func adaEnum(t *testing.T, file, code, typ string) []string {
	t.Helper()
	m := regexp.MustCompile(`(?i)\btype\s+` + regexp.QuoteMeta(typ) + `\s+is\s*\(([^)]*)\)\s*;`).FindStringSubmatch(code)
	if m == nil {
		t.Fatalf("%s has no enumeration %s", file, typ)
	}
	var out []string
	for _, lit := range strings.Split(m[1], ",") {
		lit = strings.TrimSpace(lit)
		if !adaIdent.MatchString(lit) {
			t.Fatalf("%s: the literal %q of %s is not a name", file, lit, typ)
		}
		out = append(out, lit)
	}
	return out
}

type adaNumber struct {
	name string
	val  int64
}

// adaNumbers returns the named numbers (NAME : constant := N;) whose names start with prefix, in order.
func adaNumbers(code, prefix string) []adaNumber {
	re := regexp.MustCompile(`(?i)\b(` + regexp.QuoteMeta(prefix) + `\w*)\s*:\s*constant\s*:=\s*(\d+)\s*;`)
	var out []adaNumber
	for _, m := range re.FindAllStringSubmatch(code, -1) {
		n, _ := strconv.ParseInt(m[2], 10, 64)
		out = append(out, adaNumber{m[1], n})
	}
	return out
}

// codeFamily is the codes of core.h that start with prefix and the Ada enumeration typ of file (the position of a literal
// is its code), or, with typ empty, the named numbers of file that start with strip.
type codeFamily struct {
	prefix, file, typ, strip string
	skip                     []string          // literals that core.h does not define
	alias                    map[string]string // literal -> the name after prefix, where it is not the literal's
}

var codeFamilies = []codeFamily{
	{prefix: "WR_KIND_", file: "core-failures.ads", typ: "Failure_Kind", skip: []string{"Bad_Call"}},
	{prefix: "WR_EV_", file: "core-decisions.ads", typ: "Event_Kind", strip: "Ev_", skip: []string{"Ev_None", "Ev_Need_Body"}},
	{
		prefix: "WR_PATH_", file: "core-decisions.ads", typ: "Path_Kind",
		alias: map[string]string{
			"No_Path": "NONE", "Seg_Path": "SEGMENT", "Ckp_Path": "CHECKPOINT", "Head_Path": "HEAD", "Log_Path": "LOG",
		},
	},
	{prefix: "WR_CKP_", file: "core-decisions.ads", typ: "Ckp_Status", strip: "Ckp_"},
	{prefix: "WR_SALVAGE_SEG_", file: "core-salvage.ads", typ: "Decision", alias: map[string]string{"Version_Error": "VERSION"}},
	{
		prefix: "WR_SALVAGE_EV_", file: "core-salvage.ads", typ: "Event_Kind",
		alias: map[string]string{"Segment_End": "END", "Record_Found": "RECORD"},
	},
	{prefix: "WR_I_", file: "core-write_model.ads", typ: "Instr_Kind", strip: "K_"},
	{prefix: "WR_R_", file: "core-write_model.ads", typ: "Role_Kind", strip: "R_"},
	{prefix: "WR_W_", file: "core-write_model.ads", typ: "What_Kind", strip: "W_"},
	{prefix: "WR_P_", file: "core-write_model.ads", typ: "Point_Kind", strip: "P_"},
	{prefix: "WR_O_", file: "core-write_model.ads", typ: "Outcome_Kind", strip: "O_"},
	{prefix: "WR_OFFER_", file: "core-compact_order.ads", typ: "Offer_Kind", strip: "Of_"},
	{prefix: "WR_WANT_", file: "core-compact_order.ads", strip: "Want_"},
	{prefix: "WR_PLACE_", file: "core-checkpoints.ads", strip: "Place_"},
}

// The codes of core.h that no Ada enumeration or named number has: the kinds of the items of a checkpoint body live only
// in a comment of Core.Checkpoints, and the codes of wr_abi are compared with the sizes by TestABI.
var codePrefixesWithoutAda = []string{"WR_ITEM_", "WR_ABI_"}

var codeSingles = []string{"WR_OK", "WR_BAD_CALL", "WR_SHORT", "WR_BAD"}

// expected returns the names of the defines that the family has, with their values.
func (f codeFamily) expected(t *testing.T) []adaNumber {
	t.Helper()
	code := adaSpec(t, f.file)
	var out []adaNumber
	used := map[string]bool{}
	if f.typ == "" {
		for _, n := range adaNumbers(code, f.strip) {
			out = append(out, adaNumber{f.prefix + strings.ToUpper(strings.TrimPrefix(n.name, f.strip)), n.val})
		}
		if len(out) == 0 {
			t.Fatalf("%s has no named number %s*", f.file, f.strip)
		}
		return out
	}
	for i, lit := range adaEnum(t, f.file, code, f.typ) {
		if slices.Contains(f.skip, lit) {
			used[lit] = true
			continue
		}
		name, ok := f.alias[lit]
		if ok {
			used[lit] = true
		} else {
			if !strings.HasPrefix(lit, f.strip) {
				t.Fatalf("%s: the literal %s of %s does not start with %q", f.file, lit, f.typ, f.strip)
			}
			name = strings.ToUpper(strings.TrimPrefix(lit, f.strip))
		}
		out = append(out, adaNumber{f.prefix + name, int64(i)})
	}
	for _, lit := range slices.Concat(f.skip, mapKeys(f.alias)) {
		if !used[lit] {
			t.Errorf("%s: the table of %s names %s, which %s does not have", f.file, f.prefix, lit, f.typ)
		}
	}
	return out
}

func mapKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// bindingCodes returns the WR_ names that the non-test Go files of the package take from core.h as C.<name>.
func bindingCodes(t *testing.T) map[string]bool {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("the Go files: %v, %v", files, err)
	}
	used := map[string]bool{}
	fset := token.NewFileSet()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		af, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(af, func(n ast.Node) bool {
			if s, ok := n.(*ast.SelectorExpr); ok {
				if id, ok := s.X.(*ast.Ident); ok && id.Name == "C" && strings.HasPrefix(s.Sel.Name, "WR_") {
					used[s.Sel.Name] = true
				}
			}
			return true
		})
	}
	return used
}

// goReasons returns the names of the constants from ReasonNone up to reasonCount in core.go.
func goReasons(t *testing.T) []string {
	t.Helper()
	af, err := parser.ParseFile(token.NewFileSet(), "core.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range af.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		var names []string
		for _, s := range gd.Specs {
			for _, n := range s.(*ast.ValueSpec).Names {
				names = append(names, n.Name)
			}
		}
		if len(names) == 0 || names[0] != "ReasonNone" {
			continue
		}
		if names[len(names)-1] != "reasonCount" {
			t.Fatalf("core.go: the constants of ReasonNone end in %s, want reasonCount", names[len(names)-1])
		}
		return names[:len(names)-1]
	}
	t.Fatal("core.go has no const block that starts with ReasonNone")
	return nil
}

// The codes of core.h are the positions of the Ada enumerations (and the values of the named numbers) that they name, by
// name too; every code belongs to one family; the binding takes each from core.h; and the reasons of the binding are
// those of Core.Failures.Reason, in order.
func TestCodes(t *testing.T) {
	defs := coreDefines(t)
	for _, f := range codeFamilies {
		want := f.expected(t)
		what := f.file + " " + f.typ
		if f.typ == "" {
			what = f.file + " " + f.strip + "*"
		}
		have := map[string]bool{}
		for i, w := range want {
			have[w.name] = true
			got, ok := defs[w.name]
			switch {
			case !ok:
				t.Errorf("%s* (%s): entry %d is %s, which core.h does not define", f.prefix, what, i, w.name)
			case got != w.val:
				t.Errorf("%s* (%s): %s is %d in core.h, %d in Ada", f.prefix, what, w.name, got, w.val)
			}
		}
		for _, name := range sortedNames(defs) {
			if strings.HasPrefix(name, f.prefix) && !have[name] {
				t.Errorf("%s* (%s): core.h defines %s, which Ada does not have", f.prefix, what, name)
			}
		}
	}

	for _, name := range sortedNames(defs) {
		n := 0
		for _, f := range codeFamilies {
			if strings.HasPrefix(name, f.prefix) {
				n++
			}
		}
		for _, p := range codePrefixesWithoutAda {
			if strings.HasPrefix(name, p) {
				n++
			}
		}
		if slices.Contains(codeSingles, name) {
			n++
		}
		if n != 1 {
			t.Errorf("%s belongs to %d families of the table of codes_test.go, want 1", name, n)
		}
	}

	used := bindingCodes(t)
	for _, name := range sortedNames(defs) {
		if !used[name] {
			t.Errorf("no non-test Go file of the binding takes %s from core.h as C.%s", name, name)
		}
	}
	for name := range used {
		if _, ok := defs[name]; !ok {
			t.Errorf("the binding uses C.%s, which core.h does not define", name)
		}
	}

	ada := adaEnum(t, "core-failures.ads", adaSpec(t, "core-failures.ads"), "Reason")
	goNames := goReasons(t)
	if len(ada) != len(goNames) {
		t.Errorf("Core.Failures.Reason has %d reasons, core.go %d", len(ada), len(goNames))
	}
	for i := 0; i < min(len(ada), len(goNames)); i++ {
		if want := "Reason" + strings.ReplaceAll(ada[i], "_", ""); !strings.EqualFold(goNames[i], want) {
			t.Errorf("reason %d is %s in Ada, %s in core.go", i, ada[i], goNames[i])
		}
	}
}

func sortedNames(m map[string]int64) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// structRows pairs each typedef struct of core.h with the Ada record that has its fields.
var structRows = []struct{ c, file, typ string }{
	{"wr_params", "core-c_api.ads", "C_Params"},
	{"wr_failure", "core-c_api.ads", "C_Failure"},
	{"wr_ckp_header", "core-c_api.ads", "C_Ckp_Header"},
	{"wr_counts", "core-c_api.ads", "C_Counts"},
	{"wr_instr", "core-c_api.ads", "C_Instr"},
	{"wr_op", "core-records.ads", "Desc"},
	{"wr_seg_name", "core-lists.ads", "Seg_Name"},
	{"wr_seg_header", "core-c_api-formats.ads", "C_Seg_Header"},
	{"wr_head_slot", "core-c_api-formats.ads", "C_Head_Slot"},
	{"wr_body_info", "core-c_api-formats.ads", "C_Body_Info"},
	{"wr_ops_cursor", "core-c_api-formats.ads", "C_Ops_Cursor"},
	{"wr_ckp_head", "core-c_api-formats.ads", "C_Ckp_Head"},
	{"wr_ckp_cursor", "core-c_api-formats.ads", "C_Ckp_Cursor"},
	{"wr_ckp_item", "core-c_api-formats.ads", "C_Ckp_Item"},
	{"wr_decide", "core-c_api-decide.ads", "C_Decide"},
	{"wr_decide_event", "core-c_api-decide.ads", "C_Decide_Event"},
	{"wr_salvage", "core-c_api-salvage.ads", "C_Salvage"},
	{"wr_salvage_seg", "core-c_api-salvage.ads", "C_Salvage_Segment"},
	{"wr_salvage_event", "core-c_api-salvage.ads", "C_Salvage_Event"},
	{"wr_writer", "core-c_api-write.ads", "C_Writer"},
	{"wr_open_in", "core-c_api-write.ads", "C_Open_In"},
	{"wr_commit_in", "core-c_api-write.ads", "C_Commit_In"},
	{"wr_dir_entry", "core-c_api-write.ads", "C_Dir_Entry"},
	{"wr_adopt_in", "core-c_api-write.ads", "C_Adopt_In"},
	{"wr_checkpoint", "core-c_api-write.ads", "C_Checkpoint"},
	{"wr_compact", "core-c_api-compact.ads", "C_Compact"},
	{"wr_compact_in", "core-c_api-compact.ads", "C_Compact_In"},
	{"wr_offer", "core-c_api-compact.ads", "C_Offer"},
}

var adaBaseTypes = map[string]string{
	"Unsigned_64": "uint64_t", "Interfaces.Unsigned_64": "uint64_t", "U64": "uint64_t",
	"Integer_64": "int64_t", "Interfaces.Integer_64": "int64_t",
	"Unsigned_32": "uint32_t", "Interfaces.Unsigned_32": "uint32_t", "U32": "uint32_t",
}

// cStructs returns the field types of every typedef struct of core.h, in order (an array field is T[N]).
func cStructs(t *testing.T) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for _, m := range cStruct.FindAllStringSubmatch(coreHeader(t), -1) {
		var fields []string
		for _, f := range strings.Split(m[1], ";") {
			f = strings.Join(strings.Fields(f), " ")
			if f == "" {
				continue
			}
			p := cField.FindStringSubmatch(f)
			if p == nil {
				t.Fatalf("core.h: %s has the field %q, which the test cannot read", m[2], f)
			}
			typ := p[1]
			if p[3] != "" {
				typ += "[" + p[3] + "]"
			}
			fields = append(fields, typ)
		}
		if _, dup := out[m[2]]; dup {
			t.Fatalf("core.h defines %s twice", m[2])
		}
		out[m[2]] = fields
	}
	return out
}

type adaRec struct {
	comps []string // the types of the components, in order, as written
	conv  bool
}

// adaRecords returns the records of code by name.
func adaRecords(t *testing.T, file, code string) map[string]adaRec {
	t.Helper()
	out := map[string]adaRec{}
	for _, m := range adaRecord.FindAllStringSubmatch(code, -1) {
		var r adaRec
		r.conv = m[3] != ""
		for _, c := range strings.Split(m[2], ";") {
			c = strings.TrimSpace(c)
			if c == "" {
				continue
			}
			p := adaComponent.FindStringSubmatch(c)
			if p == nil {
				t.Fatalf("%s: the record %s has the component %q, which the test cannot read", file, m[1], c)
			}
			for range strings.Split(p[1], ",") {
				r.comps = append(r.comps, p[2])
			}
		}
		out[strings.ToLower(m[1])] = r
	}
	return out
}

// adaNamed returns the value of the named number name in the first of the codes that has it.
func adaNamed(name string, codes ...string) (int64, bool) {
	for _, code := range codes {
		for _, n := range adaNumbers(code, name) {
			if strings.EqualFold(n.name, name) {
				return n.val, true
			}
		}
	}
	return 0, false
}

// adaArray returns T[N] for an array type of the C layer, whose bounds and element it finds in the file of the record
// first and then in core-c_api.ads (the context sizes of the children have the same names and different values).
func adaArray(t *testing.T, name string, codes ...string) (string, bool) {
	t.Helper()
	re := regexp.MustCompile(`(?is)\btype\s+` + regexp.QuoteMeta(name) + `\s+is\s+array\s*\(\s*0\s*\.\.\s*([^)]*?)\s*\)\s+of\s+([\w.]+)`)
	for _, code := range codes {
		m := re.FindStringSubmatch(code)
		if m == nil {
			continue
		}
		elem, ok := adaBaseTypes[m[2]]
		if !ok {
			t.Fatalf("the array %s has the element %s, which the test does not know", name, m[2])
		}
		var n int64
		if v, err := strconv.ParseInt(m[1], 10, 64); err == nil {
			n = v + 1
		} else if b := regexp.MustCompile(`^(\w+)\s*-\s*1$`).FindStringSubmatch(m[1]); b != nil {
			v, ok := adaNamed(b[1], codes...)
			if !ok {
				t.Fatalf("the array %s has the bound %s, which is no named number", name, m[1])
			}
			n = v
		} else {
			t.Fatalf("the array %s has the bound %q, which the test cannot read", name, m[1])
		}
		return elem + "[" + strconv.FormatInt(n, 10) + "]", true
	}
	return "", false
}

// The field types of every struct of core.h, in order, are the component types of its Ada record (which has the layout of
// C: Convention => C, or a representation clause). The sizes (TestABI) do not see two fields of different types that
// are swapped; the types here do. Two fields of the same type that are swapped, neither sees.
func TestStructs(t *testing.T) {
	cs := cStructs(t)
	cOfAda := map[string]string{}
	rowFor := map[string]bool{}
	for _, r := range structRows {
		cOfAda[strings.ToLower(r.typ)] = r.c
		rowFor[r.c] = true
		if _, ok := cs[r.c]; !ok {
			t.Errorf("the table has the row %s, which core.h does not define", r.c)
		}
	}
	for _, name := range slices.Sorted(mapsKeys(cs)) {
		if !rowFor[name] {
			t.Errorf("core.h defines the struct %s, which the table of codes_test.go does not have", name)
		}
	}

	codes := map[string]string{}
	codeOf := func(file string) string {
		if c, ok := codes[file]; ok {
			return c
		}
		codes[file] = adaSpec(t, file)
		return codes[file]
	}
	rows := map[string]bool{}
	for _, r := range structRows {
		rows[r.file+" "+strings.ToLower(r.typ)] = true
		want, ok := cs[r.c]
		if !ok {
			continue
		}
		rec, ok := adaRecords(t, r.file, codeOf(r.file))[strings.ToLower(r.typ)]
		if !ok {
			t.Errorf("%s: %s has no record %s", r.c, r.file, r.typ)
			continue
		}
		var got []string
		bad := false
		for _, comp := range rec.comps {
			if b, ok := adaBaseTypes[comp]; ok {
				got = append(got, b)
			} else if c, ok := cOfAda[strings.ToLower(comp)]; ok {
				got = append(got, c)
			} else if a, ok := adaArray(t, comp, codeOf(r.file), codeOf("core-c_api.ads")); ok {
				got = append(got, a)
			} else {
				t.Errorf("%s: the component type %s of %s (%s) is not known to the test", r.c, comp, r.typ, r.file)
				bad = true
			}
		}
		if bad {
			continue
		}
		if len(got) != len(want) {
			t.Errorf("%s has %d fields in core.h (%v), %s has %d in %s (%v)", r.c, len(want), want, r.typ, len(got), r.file, got)
			continue
		}
		for i := range want {
			if want[i] != got[i] {
				t.Errorf("%s: field %d is %s in core.h, %s in %s of %s (core.h: %v; Ada: %v)", r.c, i, want[i], got[i], r.typ, r.file, want, got)
			}
		}
	}

	files, err := filepath.Glob(filepath.Join("ada", "src", "*.ads"))
	if err != nil {
		t.Fatal(err)
	}
	var conv []string
	for _, f := range files {
		base := filepath.Base(f)
		if !adaConvRecord.MatchString(codeOf(base)) {
			continue
		}
		conv = append(conv, base)
		for name, rec := range adaRecords(t, base, codeOf(base)) {
			if rec.conv && !rows[base+" "+name] {
				t.Errorf("%s has the record %s with Convention => C, which the table of codes_test.go does not have", base, name)
			}
		}
	}
	if !slices.Contains(conv, "core-c_api.ads") || !slices.Contains(conv, "core-records.ads") {
		t.Fatalf("the specs with records of Convention => C are %v, want core-c_api.ads and core-records.ads among them", conv)
	}
}

func mapsKeys[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}
