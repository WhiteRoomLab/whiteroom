//go:build linux && cgo && whiteroom_core

package core

import (
	"debug/elf"
	"hash/crc32"
	"io/fs"
	"math/rand/v2"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

var castagnoli = crc32.MakeTable(crc32.Castagnoli)

func sysoName() string { return "wrcore_linux_" + runtime.GOARCH + ".syso" }

func randBytes(r *rand.Rand, n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return b
}

// hwMin is Hw_Min of core-crc.adb: from this length on, CRC32C asks for the hardware.
func hwMin(t *testing.T) int {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("ada", "src", "core-crc.adb"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`Hw_Min\s*:\s*constant\s*:=\s*(\d+)\s*;`).FindSubmatch(b)
	if m == nil {
		t.Fatal("core-crc.adb has no Hw_Min")
	}
	n, err := strconv.Atoi(string(m[1]))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// cpuFlags says whether /proc/cpuinfo lists the flags (the "flags" line on amd64, "Features" on arm64); on other
// architectures none is true.
func cpuFlags(t testing.TB, names ...string) []bool {
	t.Helper()
	has := make([]bool, len(names))
	var key string
	switch runtime.GOARCH {
	case "amd64":
		key = "flags"
	case "arm64":
		key = "Features"
	default:
		return has
	}
	b, err := os.ReadFile("/proc/cpuinfo")
	if err != nil {
		t.Skipf("no /proc/cpuinfo: %v", err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, key) {
			fields := strings.Fields(line)
			for i, name := range names {
				has[i] = slices.Contains(fields, name)
			}
			break
		}
	}
	return has
}

// hwWord describes the feature word of crc_hw.c on this architecture: the bit that turns the hardware on (CPUID leaf 1
// ECX SSE4.2 on amd64; HWCAP_CRC32 on arm64), the bit that adds the interleaved path (PCLMULQDQ; arm64 has none), and
// the /proc/cpuinfo names of the two. On other architectures all are zero.
type hwWord struct {
	plain, wide         uint32
	plainFlag, wideFlag string
}

func hwWordOf() hwWord {
	switch runtime.GOARCH {
	case "amd64":
		return hwWord{1 << 20, 1 << 1, "sse4_2", "pclmulqdq"}
	case "arm64":
		return hwWord{plain: 1 << 7, plainFlag: "crc32"}
	}
	return hwWord{}
}

// hasHW says whether the CPU has the hardware that crc_hw.c turns on by the plain bit; hasWide, the interleaved path.
func hasHW(t testing.TB) bool {
	w := hwWordOf()
	return w.plainFlag != "" && cpuFlags(t, w.plainFlag)[0]
}

func hasWide(t testing.TB) bool {
	w := hwWordOf()
	return w.wideFlag != "" && hasHW(t) && cpuFlags(t, w.wideFlag)[0]
}

func TestCRCCheckValue(t *testing.T) {
	const want = 0xE3069283
	in := []byte("123456789")
	if got := crc32.Checksum(in, castagnoli); got != want {
		t.Fatalf("hash/crc32: %08x, want %08x", got, want)
	}
	if got := CRC32C(0, in); got != want {
		t.Fatalf("CRC32C: %08x, want %08x", got, want)
	}
	if got := crc32cSoft(0, in); got != want {
		t.Fatalf("software: %08x, want %08x", got, want)
	}
}

func TestCRC(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	hw := hasHW(t)
	if hw {
		if _, ok := crc32cHW(0, []byte("x")); !ok {
			t.Fatal("the CPU has the hardware CRC but wr_crc32c_hw did not use it")
		}
	}
	// All ways give hash/crc32's value: CRC32C (which picks by length), software, and the hardware if the CPU has it.
	check := func(b []byte, init uint32) {
		t.Helper()
		want := crc32.Update(init, castagnoli, b)
		if got := CRC32C(init, b); got != want {
			t.Fatalf("length %d, init %08x: %08x, want %08x", len(b), init, got, want)
		}
		if got := crc32cSoft(init, b); got != want {
			t.Fatalf("software, length %d, init %08x: %08x, want %08x", len(b), init, got, want)
		}
		if len(b) == 0 {
			return
		}
		if got, ok := crc32cHW(init, b); ok != hw || ok && got != want {
			t.Fatalf("hardware, length %d, init %08x: %08x, %v, want %08x, %v", len(b), init, got, ok, want, hw)
		}
	}
	minLen := hwMin(t)
	for n := range 2*minLen + 18 {
		check(randBytes(r, n), r.Uint32())
	}
	for range 3000 {
		check(randBytes(r, r.IntN(5001)), r.Uint32())
	}
	big := randBytes(r, 1<<20)
	check(big, 0)
	check(big, r.Uint32())
	for range 200 {
		off := r.IntN(32)
		check(big[off:off+r.IntN(5000)], r.Uint32())
		check(big[1+2*r.IntN(100):], r.Uint32())
		check(big[off:off+max(minLen-2, 0)+r.IntN(5)], r.Uint32())
		check(big[off:off+r.IntN(1<<17)], r.Uint32())
	}
	check(nil, 0x12345678)
	check([]byte{}, 0x12345678)

	for _, n := range [][2]int{{777, 1234}, {minLen + 3, 3*minLen + 5}} {
		a, b := randBytes(r, n[0]), randBytes(r, n[1])
		if got, want := CRC32C(CRC32C(0, a), b), CRC32C(0, slices.Concat(a, b)); got != want {
			t.Fatalf("continued %d and %d: %08x, want %08x", n[0], n[1], got, want)
		}
	}
	checkHWPaths(t, r)
	if st := crcSoftRaw(nil, 1, 0, new(uint32)); st != statusBadCall {
		t.Errorf("software with NULL: status %d", st)
	}
	if _, ok := crc32cHW(0, nil); ok {
		t.Error("hardware with a nil slice: used")
	}
}

// checkHWPaths drives each hardware path of crc_hw.c, and every wrong bit, by the feature word (wr_crc32c_hw_with).
// A path runs only if the CPU has what it uses; a word that names a bit the CPU lacks must not reach its instructions.
func checkHWPaths(t *testing.T, r *rand.Rand) {
	t.Helper()
	hw := hwWordOf()
	data := randBytes(r, 1<<20+32)
	const sentinel = 0xdeadbeef
	run := func(word uint32, b []byte, init uint32) (uint32, int) {
		t.Helper()
		var out uint32
		path := crc32cHWWith(word, init, b, &out)
		return out, path
	}
	if hw.plain == 0 {
		for _, word := range []uint32{0, 1, 1 << 7, 1 << 20, 1<<20 | 1<<1, ^uint32(0)} {
			if _, path := run(word, data[:64], 0); path != 0 {
				t.Errorf("word %08x: path %d, want 0 (no hardware path on %s)", word, path, runtime.GOARCH)
			}
		}
		if _, ok := crc32cHW(0, data[:64]); ok {
			t.Errorf("wr_crc32c_hw used the hardware on %s", runtime.GOARCH)
		}
		return
	}
	// Without the plain bit in the word, nothing is done and nothing is written, whatever the other bits say.
	for k := range 32 {
		if 1<<k == hw.plain {
			continue
		}
		for _, word := range []uint32{1 << k, ^uint32(0) &^ hw.plain &^ (1 << k)} {
			out := uint32(sentinel)
			if path := crc32cHWWith(word, 7, data[:64], &out); path != 0 || out != sentinel {
				t.Errorf("word %08x: path %d, out %08x, want 0 and untouched", word, path, out)
			}
		}
	}
	if !hasHW(t) {
		return
	}
	want := func(b []byte, init uint32) uint32 { return crc32.Update(init, castagnoli, b) }
	// The plain bit and any other bit but the wide one: the one-stream path.
	for k := range 32 {
		if 1<<k == hw.plain || 1<<k == hw.wide {
			continue
		}
		if got, path := run(hw.plain|1<<k, data[:100], 5); path != 1 || got != want(data[:100], 5) {
			t.Errorf("word %08x: path %d, crc %08x, want path 1 and %08x", hw.plain|1<<k, path, got, want(data[:100], 5))
		}
	}
	type wordPath struct {
		word uint32
		path int
	}
	words := []wordPath{{hw.plain, 1}, {^uint32(0) &^ hw.wide, 1}}
	if hasWide(t) {
		words = append(words, wordPath{hw.plain | hw.wide, 2}, wordPath{^uint32(0), 2})
	}
	minLen := hwMin(t)
	for _, w := range words {
		for n := 1; n <= 3*3*hwBlock+17; n++ {
			init := r.Uint32()
			if got, path := run(w.word, data[:n], init); path != w.path || got != want(data[:n], init) {
				t.Fatalf("word %08x, length %d: path %d, crc %08x, want path %d and %08x", w.word, n, path, got, w.path, want(data[:n], init))
			}
		}
		lengths := []int{minLen - 1, minLen, minLen + 1, 1 << 20, 1<<20 - 1, 3 * hwBlock, 3*hwBlock - 1, 3*hwBlock + 1}
		for range 30 {
			lengths = append(lengths, r.IntN(1<<17), minLen-8+r.IntN(17))
		}
		for _, n := range lengths {
			off := r.IntN(32)
			init := r.Uint32()
			b := data[off : off+n]
			if got, path := run(w.word, b, init); path != w.path || got != want(b, init) {
				t.Fatalf("word %08x, length %d at %d: path %d, crc %08x, want path %d and %08x", w.word, n, off, path, got, w.path, want(b, init))
			}
		}
	}
	if _, path := run(hw.plain|hw.wide, nil, 0); path != 0 {
		t.Errorf("nil slice: path %d, want 0", path)
	}
}

// hwBlock is the length of a stream of the interleaved path (CRC_BLOCK in crc_hw.c).
const hwBlock = 512

// libc names that the compiler may call on its own (block moves, the stack protector), the two that the check handlers
// call, getauxval (the hardware CRC on arm64 asks the kernel's HWCAP word), and the linker's table.
var allowedUndefined = []string{
	"_GLOBAL_OFFSET_TABLE_",
	"__stack_chk_fail",
	"abort",
	"getauxval",
	"memcmp",
	"memcpy",
	"memmove",
	"memset",
	"write",
}

func TestSymbols(t *testing.T) {
	f, err := elf.Open(sysoName())
	if err != nil {
		t.Fatalf("%v (run internal/logdb/core/build.sh in nix develop .#core)", err)
	}
	defer func() { _ = f.Close() }()
	syms, err := f.Symbols()
	if err != nil {
		t.Fatal(err)
	}
	defined := map[string]bool{}
	var undefined []string
	for _, s := range syms {
		switch {
		case s.Name == "":
		case s.Section == elf.SHN_UNDEF:
			undefined = append(undefined, s.Name)
		default:
			defined[s.Name] = true
		}
	}
	var extra []string
	for _, name := range undefined {
		if !defined[name] && !slices.Contains(allowedUndefined, name) {
			extra = append(extra, name)
		}
	}
	slices.Sort(extra)
	if len(extra) > 0 {
		t.Errorf("undefined symbols outside the libc allowlist (the core must not need the GNAT run time): %v", extra)
	}
	for name := range defined {
		switch {
		case name == "adainit", name == "adafinal", strings.Contains(name, "___elab"),
			strings.HasPrefix(name, "_Unwind_"), strings.HasPrefix(name, "__gnat_personality"),
			name == "__gnat_install_handler":
			t.Errorf("the object defines %s: the core must not need elaboration or the exception machinery", name)
		}
	}
	for _, name := range []string{
		"wr_crc32c", "wr_crc32c_soft", "wr_crc32c_hw", "wr_crc32c_hw_with", "wr_oldest", "wr_abi", "wr_nop", "wr_uvarint_get", "wr_uvarint_put", "wr_seg_header_parse",
		"wr_seg_header_put", "wr_head_slot_parse", "wr_head_parse", "wr_head_slot_put", "wr_obj_header_parse",
		"wr_obj_header_put", "wr_ckp_header_parse", "wr_ckp_parse", "wr_ckp_header_put", "wr_frame_parse", "wr_frame_put",
		"wr_body_parse", "wr_ops_begin", "wr_ops_next", "wr_body_put_start", "wr_base_end_put", "wr_op_size", "wr_op_put",
		"wr_ckp_begin", "wr_ckp_next", "wr_ckp_head_put", "wr_ckp_table_put", "wr_ckp_entry_put", "wr_ckp_object_put",
		"wr_decide_begin", "wr_decide_next", "wr_salvage_begin", "wr_salvage_fit", "wr_salvage_segment", "wr_salvage_next",
		"wr_write_open", "wr_write_commit", "wr_write_close", "wr_write_next", "wr_checkpoint_begin", "wr_checkpoint_next",
		"wr_compact_begin", "wr_compact_next", "wr_compact_offer", "wr_write_adopt_compacted",
		"__gnat_rcheck_CE_Index_Check",
	} {
		if !defined[name] {
			t.Errorf("the object does not define %s", name)
		}
	}
}

func TestABI(t *testing.T) {
	for _, s := range abiSizes() {
		if s.ada == 0 || s.ada != s.cgo {
			t.Errorf("%s: Ada lays it out in %d bytes, cgo in %d", s.name, s.ada, s.cgo)
		}
	}
	if got := abiReasons(); got != uint64(reasonCount) {
		t.Errorf("Ada has %d reasons, the binding %d", got, reasonCount)
	}
	first := int64(-1)
	for name, v := range coreDefines(t) {
		if strings.HasPrefix(name, "WR_ABI_") {
			first = max(first, v)
		}
	}
	if first < 0 {
		t.Fatal("core.h has no WR_ABI_ code")
	}
	for _, what := range []uint32{0, uint32(first) + 1, 1000, 1 << 31, ^uint32(0)} {
		if got := abi(what); got != 0 {
			t.Errorf("wr_abi(%d) = %d, want 0 for an unknown code", what, got)
		}
	}
}

func TestGuards(t *testing.T) {
	buf := make([]byte, 16)
	const sentinel = 0xdeadbeef
	crc := func(p unsafe.Pointer, n uint64, out *uint32) (int, uint32) {
		t.Helper()
		if out != nil {
			*out = sentinel
		}
		st := crcRaw(p, n, 7, out)
		if out == nil {
			return st, 0
		}
		return st, *out
	}
	for _, n := range []uint64{1, 16, 1 << 20} {
		if st, out := crc(nil, n, new(uint32)); st != statusBadCall || out != 0 {
			t.Errorf("NULL with length %d: status %d, out %08x", n, st, out)
		}
	}
	for _, n := range []uint64{1 << 62, 1<<62 + 1, 1 << 63, ^uint64(0)} {
		if st, out := crc(unsafe.Pointer(&buf[0]), n, new(uint32)); st != statusBadCall || out != 0 {
			t.Errorf("length %d: status %d, out %08x", n, st, out)
		}
	}
	if st, _ := crc(unsafe.Pointer(&buf[0]), 16, nil); st != statusBadCall {
		t.Errorf("NULL out: status %d", st)
	}
	if st, out := crc(nil, 0, new(uint32)); st != statusOK || out != 7 {
		t.Errorf("NULL with length 0: status %d, out %08x, want ok and the initial value", st, out)
	}

	var out uint32
	for _, p := range []Params{{0, 100}, {1, 0}, {1, 8}, {1, 1<<28 + 1}, {^uint32(0), ^uint32(0)}, {0, 0}} {
		out = sentinel
		if st := oldestRaw(&p, &out); st != statusBadCall || out != 0 {
			t.Errorf("params %+v: status %d, out %08x", p, st, out)
		}
		if _, ok := Oldest(p); ok {
			t.Errorf("Oldest(%+v) accepted invalid params", p)
		}
	}
	if st := oldestRaw(nil, &out); st != statusBadCall {
		t.Errorf("NULL params: status %d", st)
	}
	if st := oldestRaw(&Params{2, 100}, nil); st != statusBadCall {
		t.Errorf("NULL out: status %d", st)
	}
	for _, c := range []struct {
		p    Params
		want uint32
	}{{Params{1, 9}, 1}, {Params{2, 1 << 28}, 1}, {Params{3, 100}, 2}, {Params{^uint32(0), 9}, ^uint32(0) - 1}} {
		if got, ok := Oldest(c.p); !ok || got != c.want {
			t.Errorf("Oldest(%+v) = %d, %v, want %d", c.p, got, ok, c.want)
		}
	}
}

// The Go runtime's own signal handling still works after the core ran: nothing in the core installs a handler.
func TestSignals(t *testing.T) {
	CRC32C(0, []byte("x"))
	func() {
		defer func() {
			if recover() == nil {
				t.Error("a nil dereference did not panic")
			}
		}()
		_ = deref(nil)
	}()
	CRC32C(0, []byte("y"))

	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGUSR1)
	defer signal.Stop(c)
	if err := syscall.Kill(syscall.Getpid(), syscall.SIGUSR1); err != nil {
		t.Fatal(err)
	}
	select {
	case <-c:
	case <-time.After(10 * time.Second):
		t.Fatal("SIGUSR1 did not reach signal.Notify")
	}
}

func deref(p *int) int { return *p }

// The test links the object that build.sh made: a stale one would test an old core.
func TestFresh(t *testing.T) {
	st, err := os.Stat(sysoName())
	if err != nil {
		t.Fatalf("%v (run internal/logdb/core/build.sh in nix develop .#core)", err)
	}
	err = filepath.WalkDir("ada", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path == filepath.Join("ada", "obj") || path == filepath.Join("ada", "lib") {
				return filepath.SkipDir
			}
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		if fi.ModTime().After(st.ModTime()) {
			t.Errorf("%s is newer than %s: run internal/logdb/core/build.sh in nix develop .#core", path, sysoName())
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

var sink uint64

func BenchmarkCall(b *testing.B) {
	for i := 0; b.Loop(); i++ {
		sink += nop(uint64(i))
	}
}

func benchCRC(b *testing.B, n int, f func([]byte) uint32) {
	buf := randBytes(rand.New(rand.NewPCG(3, 4)), n)
	b.SetBytes(int64(n))
	for b.Loop() {
		sink += uint64(f(buf))
	}
}

func coreCRC(b []byte) uint32 { return CRC32C(0, b) }
func goCRC(b []byte) uint32   { return crc32.Checksum(b, castagnoli) }

// benchCRCHw measures the hardware CRC by one path, chosen by the feature word: wide=false takes the one-stream path (the
// word without the interleaved bit), wide=true the CPU's own word.
func benchCRCHw(b *testing.B, n int, wide bool) {
	hw := hwWordOf()
	if !hasHW(b) || wide && !hasWide(b) {
		b.Skip("the CPU lacks the path")
	}
	word := hw.plain
	if wide {
		word |= hw.wide
	}
	buf := randBytes(rand.New(rand.NewPCG(3, 4)), n)
	var out uint32
	b.SetBytes(int64(n))
	for b.Loop() {
		if crc32cHWWith(word, 0, buf, &out) == 0 {
			b.Fatal("no path")
		}
		sink += uint64(out)
	}
}

func BenchmarkCRCHw1_64K(b *testing.B) { benchCRCHw(b, 64<<10, false) }
func BenchmarkCRCHw1_1M(b *testing.B)  { benchCRCHw(b, 1<<20, false) }
func BenchmarkCRCHw3_64K(b *testing.B) { benchCRCHw(b, 64<<10, true) }
func BenchmarkCRCHw3_1M(b *testing.B)  { benchCRCHw(b, 1<<20, true) }

func BenchmarkCRC64(b *testing.B)    { benchCRC(b, 64, coreCRC) }
func BenchmarkCRC4K(b *testing.B)    { benchCRC(b, 4096, coreCRC) }
func BenchmarkCRC8K(b *testing.B)    { benchCRC(b, 8<<10, coreCRC) }
func BenchmarkCRC16K(b *testing.B)   { benchCRC(b, 16<<10, coreCRC) }
func BenchmarkCRC64K(b *testing.B)   { benchCRC(b, 64<<10, coreCRC) }
func BenchmarkCRC1M(b *testing.B)    { benchCRC(b, 1<<20, coreCRC) }
func BenchmarkGoCRC64(b *testing.B)  { benchCRC(b, 64, goCRC) }
func BenchmarkGoCRC4K(b *testing.B)  { benchCRC(b, 4096, goCRC) }
func BenchmarkGoCRC8K(b *testing.B)  { benchCRC(b, 8<<10, goCRC) }
func BenchmarkGoCRC16K(b *testing.B) { benchCRC(b, 16<<10, goCRC) }
func BenchmarkGoCRC64K(b *testing.B) { benchCRC(b, 64<<10, goCRC) }
func BenchmarkGoCRC1M(b *testing.B)  { benchCRC(b, 1<<20, goCRC) }

func TestReasonNotInLog(t *testing.T) {
	f := &Failure{Kind: KindCorrupt, Code: ReasonNotInLog, Args: [4]uint64{3, 1, 2, 64}}
	const want = "the log does not have sequence 3 at segment 2 of generation 1 offset 64"
	if got := f.Reason(nil); got != want {
		t.Fatalf("Reason = %q, want %q", got, want)
	}
}
