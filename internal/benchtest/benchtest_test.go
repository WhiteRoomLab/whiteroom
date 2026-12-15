package benchtest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const mounts = `rootfs / rootfs rw 0 0
/dev/vda / ext4 rw,relatime 0 0
/dev/vdb /home ext4 rw 0 0
/dev/vdc /home/my\040data ext4 rw 0 0
/dev/vdd /homework xfs ro 0 0
tmpfs /tmp tmpfs rw 0 0
/dev/vde /tmp tmpfs rw 0 0
short /line
`

func TestMountIn(t *testing.T) {
	for _, tc := range []struct {
		path string
		want Mount
	}{
		{"/", Mount{"/", "/dev/vda", "ext4", "rw,relatime"}},
		{"/var/lib", Mount{"/", "/dev/vda", "ext4", "rw,relatime"}},
		{"/home", Mount{"/home", "/dev/vdb", "ext4", "rw"}},
		{"/home/user", Mount{"/home", "/dev/vdb", "ext4", "rw"}},
		{"/home/my data", Mount{"/home/my data", "/dev/vdc", "ext4", "rw"}},
		{"/home/my data/x", Mount{"/home/my data", "/dev/vdc", "ext4", "rw"}},
		{"/home/my", Mount{"/home", "/dev/vdb", "ext4", "rw"}},
		{"/homework/a", Mount{"/homework", "/dev/vdd", "xfs", "ro"}},
		{"/homewor", Mount{"/", "/dev/vda", "ext4", "rw,relatime"}},
		{"/tmp/x", Mount{"/tmp", "/dev/vde", "tmpfs", "rw"}},
	} {
		if got := mountIn(mounts, tc.path); got != tc.want {
			t.Errorf("mountIn(%q) = %+v, want %+v", tc.path, got, tc.want)
		}
	}
	if got := mountIn("", "/x"); got != (Mount{}) {
		t.Errorf("mountIn of no mounts = %+v", got)
	}
}

func TestMountString(t *testing.T) {
	if got := (Mount{Device: "/dev/vda", Type: "ext4"}).String(); got != "ext4 on /dev/vda" {
		t.Errorf("String = %q", got)
	}
	if got := (Mount{Device: "/dev/vda"}).String(); got != "" {
		t.Errorf("String without a type = %q", got)
	}
}

func TestInMemory(t *testing.T) {
	for typ, want := range map[string]bool{"tmpfs": true, "ramfs": true, "ext4": false, "xfs": false, "": false} {
		if got := (Mount{Type: typ}).InMemory(); got != want {
			t.Errorf("InMemory of %q = %v, want %v", typ, got, want)
		}
	}
}

func TestCheckWork(t *testing.T) {
	tmpfs := Mount{Point: "/tmp", Device: "tmpfs", Type: "tmpfs"}
	err := checkWork("/tmp/x", tmpfs, false)
	if err == nil || !strings.Contains(err.Error(), "/tmp/x") || !strings.Contains(err.Error(), AllowMemoryEnv) {
		t.Errorf("checkWork of tmpfs = %v", err)
	}
	for name, tc := range map[string]struct {
		m       Mount
		allowed bool
	}{
		"tmpfs allowed": {tmpfs, true},
		"ext4":          {Mount{Type: "ext4", Device: "/dev/vda"}, false},
		"no mount":      {Mount{}, false},
	} {
		if err := checkWork("/x", tc.m, tc.allowed); err != nil {
			t.Errorf("%s: checkWork = %v", name, err)
		}
	}
	if err := CheckWork(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("CheckWork of a missing directory = nil")
	}
}

func TestFirst(t *testing.T) {
	name := filepath.Join(t.TempDir(), "info")
	if err := os.WriteFile(name, []byte("  first line \nkey one : value 1 \nkey: value 2\nkey: later\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ key, want string }{
		{"", "first line"},
		{"key", "value 2"},
		{"key one", "value 1"},
		{"missing", ""},
	} {
		if got := First(name, tc.key); got != tc.want {
			t.Errorf("First(%q) = %q, want %q", tc.key, got, tc.want)
		}
	}
	if got := First(filepath.Join(t.TempDir(), "none"), ""); got != "" {
		t.Errorf("First of a missing file = %q", got)
	}
}

func TestMachineMarkdown(t *testing.T) {
	m := Machine{Go: "go1.26", OS: "linux", Arch: "amd64", Kernel: "6.1", CPU: "cpu", CPUs: 4, MemoryBytes: 8 << 30,
		WorkDir: "/w", Mount: Mount{Device: "/dev/vda", Type: "ext4"}}
	want := "- go1.26 linux/amd64\n- cpu, 4 CPUs, 8192 MiB of memory, Linux 6.1\n- Work directory /w (ext4 on /dev/vda)\n"
	if got := m.Markdown(); got != want {
		t.Errorf("Markdown = %q, want %q", got, want)
	}
	m.Engine = "go"
	if got, want := m.Markdown(), want+"- Storage engine: go (logdb.Engine)\n"; got != want {
		t.Errorf("Markdown with an engine = %q, want %q", got, want)
	}
	m.Engine = ""
	m.Mount = Mount{Device: "tmpfs", Type: "tmpfs"}
	if got := m.Markdown(); !strings.Contains(got, "(tmpfs on tmpfs; in memory, which WHITEROOM_BENCH_TMPFS=1 allowed)\n") {
		t.Errorf("Markdown in memory = %q", got)
	}
}
