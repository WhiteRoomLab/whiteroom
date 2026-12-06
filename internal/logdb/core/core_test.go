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

func hasSSE42(t *testing.T) bool {
	t.Helper()
	if runtime.GOARCH != "amd64" {
		return false
	}
	b, err := os.ReadFile("/proc/cpuinfo")
	if err != nil {
		t.Skipf("no /proc/cpuinfo: %v", err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "flags") {
			return slices.Contains(strings.Fields(line), "sse4_2")
		}
	}
	return false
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
	hw := hasSSE42(t)
	if hw {
		if _, ok := crc32cHW(0, []byte("x")); !ok {
			t.Fatal("the CPU has SSE4.2 but wr_crc32c_hw did not use it")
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
	if st := crcSoftRaw(nil, 1, 0, new(uint32)); st != statusBadCall {
		t.Errorf("software with NULL: status %d", st)
	}
	if _, ok := crc32cHW(0, nil); ok {
		t.Error("hardware with a nil slice: used")
	}
}

// libc names that the compiler may call on its own (block moves, the stack protector), the two that the check handlers
// call, and the linker's table.
var allowedUndefined = []string{
	"_GLOBAL_OFFSET_TABLE_",
	"__stack_chk_fail",
	"abort",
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
		"wr_crc32c", "wr_crc32c_soft", "wr_crc32c_hw", "wr_oldest", "wr_abi", "wr_nop", "wr_uvarint_get", "wr_uvarint_put", "wr_seg_header_parse",
		"wr_seg_header_put", "wr_head_slot_parse", "wr_head_parse", "wr_head_slot_put", "wr_obj_header_parse",
		"wr_obj_header_put", "wr_ckp_header_parse", "wr_ckp_parse", "wr_ckp_header_put", "wr_frame_parse", "wr_frame_put",
		"wr_body_parse", "wr_ops_begin", "wr_ops_next", "wr_body_put_start", "wr_base_end_put", "wr_op_size", "wr_op_put",
		"wr_ckp_begin", "wr_ckp_next", "wr_ckp_head_put", "wr_ckp_table_put", "wr_ckp_entry_put", "wr_ckp_object_put",
		"wr_decide_begin", "wr_decide_next", "wr_salvage_begin", "wr_salvage_fit", "wr_salvage_segment", "wr_salvage_next",
		"wr_write_open", "wr_write_commit", "wr_write_close", "wr_write_adopt", "wr_write_next", "wr_ckpt_begin", "wr_ckpt_next",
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
	for _, what := range []uint32{0, 31, 1000, 1 << 31, ^uint32(0)} {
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

func BenchmarkCRC64(b *testing.B)    { benchCRC(b, 64, coreCRC) }
func BenchmarkCRC4K(b *testing.B)    { benchCRC(b, 4096, coreCRC) }
func BenchmarkCRC8K(b *testing.B)    { benchCRC(b, 8<<10, coreCRC) }
func BenchmarkCRC64K(b *testing.B)   { benchCRC(b, 64<<10, coreCRC) }
func BenchmarkCRC1M(b *testing.B)    { benchCRC(b, 1<<20, coreCRC) }
func BenchmarkGoCRC64(b *testing.B)  { benchCRC(b, 64, goCRC) }
func BenchmarkGoCRC4K(b *testing.B)  { benchCRC(b, 4096, goCRC) }
func BenchmarkGoCRC8K(b *testing.B)  { benchCRC(b, 8<<10, goCRC) }
func BenchmarkGoCRC64K(b *testing.B) { benchCRC(b, 64<<10, goCRC) }
func BenchmarkGoCRC1M(b *testing.B)  { benchCRC(b, 1<<20, goCRC) }
