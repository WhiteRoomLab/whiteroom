// Package benchtest records the machine and the runtime that a benchmark of the tests ran on, for the results that it
// writes (results.md, env.json). It reads /proc, so other systems get empty values. It is for tests only.
package benchtest

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// First returns the first line of the file name if key is "", or else the value of the first line of key, trimmed; ""
// if there is none.
func First(name, key string) string {
	data, err := os.ReadFile(name)
	if err != nil {
		return ""
	}
	for line := range strings.Lines(string(data)) {
		if key == "" {
			return strings.TrimSpace(line)
		}
		if k, v, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(k) == key {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// Mount is a line of /proc/mounts.
type Mount struct {
	Point, Device, Type, Options string
}

// String returns "<Type> on <Device>", or "" if m has no Type.
func (m Mount) String() string {
	if m.Type == "" {
		return ""
	}
	return m.Type + " on " + m.Device
}

// MountOf returns the mount of /proc/mounts that has path, an absolute path without symbolic links.
func MountOf(path string) Mount {
	data, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return Mount{}
	}
	return mountIn(string(data), path)
}

// AllowMemoryEnv is the environment variable that, set to 1, lets a benchmark measure in a work directory in memory.
const AllowMemoryEnv = "WHITEROOM_BENCH_TMPFS"

// InMemory reports whether m is a file system in memory (tmpfs or ramfs).
func (m Mount) InMemory() bool { return m.Type == "tmpfs" || m.Type == "ramfs" }

// CheckWork returns an error if dir is in memory (tmpfs or ramfs) and AllowMemoryEnv is not 1. It never fails where
// /proc/mounts is missing.
func CheckWork(dir string) error {
	abs, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return fmt.Errorf("work directory: %w", err)
	}
	return checkWork(abs, MountOf(abs), os.Getenv(AllowMemoryEnv) == "1")
}

func checkWork(dir string, m Mount, allowed bool) error {
	if m.InMemory() && !allowed {
		return fmt.Errorf("the work directory %s is in memory (%s): "+
			"put it on a real disk (TMPDIR), or set %s=1 to measure in memory", dir, m, AllowMemoryEnv)
	}
	return nil
}

// mountIn returns the longest mount point of mounts that is path, "/" or a parent of path; the later line of a tie.
func mountIn(mounts, path string) Mount {
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	var best Mount
	for line := range strings.Lines(mounts) {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		point := unescape.Replace(f[1])
		inside := point == "/" || path == point || strings.HasPrefix(path, point+"/")
		if inside && len(point) >= len(best.Point) {
			best = Mount{Point: point, Device: f[0], Type: f[2], Options: f[3]}
		}
	}
	return best
}

// Status returns a line of /proc/self/status that is a size, such as VmRSS or VmHWM, in bytes.
func Status(key string) (int64, error) {
	kb, err := strconv.ParseInt(strings.TrimSuffix(First("/proc/self/status", key), " kB"), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%s of /proc/self/status: %w", key, err)
	}
	return kb << 10, nil
}

// MaxRSS returns the largest resident set of the process since it has started the test binary, in bytes: VmHWM of
// /proc/self/status. Not ru_maxrss of getrusage, which Linux keeps across execve: a process of os/exec has the memory
// of its parent until then (vfork), and so starts with the largest resident set of the parent.
func MaxRSS() (int64, error) { return Status("VmHWM") }

// Load returns the load averages of the machine of the last 1, 5 and 15 minutes; "unknown" if there are none.
func Load() string {
	f := strings.Fields(First("/proc/loadavg", ""))
	if len(f) < 3 {
		return "unknown"
	}
	return strings.Join(f[:3], " ")
}

// Machine is the machine and the Go toolchain of a benchmark, as env.json has them.
type Machine struct {
	Go, OS, Arch, Kernel, CPU string
	CPUs                      int
	MemoryBytes               int64
	WorkDir                   string
	Mount                     Mount  // the file system of WorkDir
	Engine                    string // the storage engine that ran (logdb.Engine); "" if the benchmark runs none
}

// ReadMachine returns the Machine that the process runs on, with work, a path without symbolic links, as its WorkDir,
// and engine as its Engine.
func ReadMachine(work, engine string) Machine {
	m := Machine{Go: runtime.Version(), OS: runtime.GOOS, Arch: runtime.GOARCH,
		Kernel: First("/proc/sys/kernel/osrelease", ""), CPU: First("/proc/cpuinfo", "model name"),
		CPUs: runtime.NumCPU(), WorkDir: work, Mount: MountOf(work), Engine: engine}
	if kb, err := strconv.ParseInt(strings.TrimSuffix(First("/proc/meminfo", "MemTotal"), " kB"), 10, 64); err == nil {
		m.MemoryBytes = kb << 10
	}
	return m
}

// Markdown returns the lines of a results.md that tell the machine: three, and a fourth for the engine if m has one.
func (m Machine) Markdown() string {
	mount := m.Mount.String()
	if m.Mount.InMemory() {
		mount += "; in memory, which " + AllowMemoryEnv + "=1 allowed"
	}
	s := fmt.Sprintf("- %s %s/%s\n- %s, %d CPUs, %d MiB of memory, Linux %s\n- Work directory %s (%s)\n",
		m.Go, m.OS, m.Arch, m.CPU, m.CPUs, m.MemoryBytes>>20, m.Kernel, m.WorkDir, mount)
	if m.Engine != "" {
		s += "- Storage engine: " + m.Engine + " (logdb.Engine)\n"
	}
	return s
}

// RuntimeSettings returns the settings of the Go runtime that a results.md tells, after its label: GOGC, GOMEMLIMIT and
// GODEBUG from the environment, each marked if it is unset, and gomaxprocs.
func RuntimeSettings(gomaxprocs int) string {
	var b strings.Builder
	for _, name := range []string{"GOGC", "GOMEMLIMIT", "GODEBUG"} {
		v, ok := os.LookupEnv(name)
		fmt.Fprintf(&b, " %s=%q", name, v)
		if !ok {
			b.WriteString(" (unset)")
		}
	}
	fmt.Fprintf(&b, " GOMAXPROCS=%d", gomaxprocs)
	return b.String()
}

// LoadLine returns the line of a results.md that tells the load averages (Load) at the start and at the end.
func LoadLine(start, end string) string {
	return "- Load average of the machine (1, 5 and 15 minutes, /proc/loadavg), other processes included: " +
		start + " at the start, " + end + " at the end\n"
}
