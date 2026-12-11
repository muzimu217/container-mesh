package discovery

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// CollectEnvReport reads the facts this process can honestly state about
// its own runtime environment, for the announce's optional Env block.
//
// Every read here uses only files and syscalls the member process may
// already touch — /proc self-files, marker files, the working directory —
// no privilege, no exec, nothing outside the process's own reach. A fact
// the platform cannot provide simply has no key in the result: on macOS
// there are no capabilities and no cgroup limits, so those fields stay
// nil/zero and the JSON omits them — the reader sees "not reported on
// this platform", never a fabricated false.
//
// Called ONCE at join startup: every fact here is static for the life of
// the process (the build does not change, the cgroup does not move, and
// the machine's hardware spec — hostname, core count, total memory, the
// state directory's disk — does not either), so the announce can ride the
// cached report on every heartbeat.
func CollectEnvReport(version string) *MemberEnv {
	env := &MemberEnv{Version: version, OSArch: runtime.GOOS + "/" + runtime.GOARCH}
	env.Runtime = detectContainerRuntime()
	root := os.Geteuid() == 0
	env.Root = &root
	// Static hardware spec. hostname and the core count exist on every
	// platform; the memory total and the disk total have a readable source
	// on Linux and macOS only. A helper returning 0/"" means "not readable
	// here" and omitempty drops the key — absence, never a fabricated zero.
	env.Hostname, _ = os.Hostname()
	env.CPUCores = runtime.NumCPU()
	env.MemTotalBytes = memTotalBytes()
	if runtime.GOOS == "linux" {
		capNetAdmin := hasCapNetAdmin()
		env.CapNetAdmin = &capNetAdmin
		tun := tunDeviceOpenable()
		env.Tun = &tun
		env.MemMaxBytes = cgroupMemoryMax()
	}
	if wd, err := os.Getwd(); err == nil {
		env.Workdir = wd
	}
	env.DiskTotalBytes = diskTotalBytes(env.Workdir)
	return env
}

// detectContainerRuntime names the container runtime from marker files
// and cgroup lines. Best effort by nature: a runtime that hides its
// markers gets "" (bare host) — the panel labels this field as a
// detection, not a certainty.
func detectContainerRuntime() string {
	if fileExists("/.dockerenv") {
		return "docker"
	}
	if fileExists("/run/.containerenv") {
		return "podman"
	}
	for _, line := range readLines("/proc/self/cgroup", 20) {
		if strings.Contains(line, "/docker") || strings.Contains(line, "docker/") {
			return "docker"
		}
		if strings.Contains(line, "/podman") || strings.Contains(line, "libpod") {
			return "podman"
		}
		if strings.Contains(line, "/containerd") || strings.Contains(line, "containerd") {
			return "containerd"
		}
	}
	return ""
}

// hasCapNetAdmin reads the process's effective capability set from
// /proc/self/status and tests CAP_NET_ADMIN (bit 12).
func hasCapNetAdmin() bool {
	for _, line := range readLines("/proc/self/status", 40) {
		if !strings.HasPrefix(line, "CapEff:") {
			continue
		}
		hex := strings.TrimSpace(strings.TrimPrefix(line, "CapEff:"))
		caps, err := strconv.ParseUint(hex, 16, 64)
		if err != nil {
			return false
		}
		return caps&(1<<12) != 0
	}
	return false
}

// tunDeviceOpenable reports whether /dev/net/tun exists and opens —
// the honest answer to "could this process claim a TUN device".
func tunDeviceOpenable() bool {
	f, err := os.OpenFile("/dev/net/tun", os.O_RDWR, 0)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}

// cgroupMemoryMax reads the member's cgroup v2 memory.max (0 = unlimited
// or unreadable). cgroup v1 hosts report 0 too — a v1 reader is a
// rabbit hole for a field the panel renders as "no limit readable".
func cgroupMemoryMax() uint64 {
	for _, line := range readLines("/sys/fs/cgroup/memory.max", 1) {
		line = strings.TrimSpace(line)
		if line == "" || line == "max" {
			return 0
		}
		n, err := strconv.ParseUint(line, 10, 64)
		if err != nil {
			return 0
		}
		return n
	}
	return 0
}

// fileExists is os.Stat without the error ceremony.
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// readLines reads up to max lines of a file, empty slice on any error —
// every caller treats "unreadable" the same as "absent".
func readLines(path string, max int) []string {
	b, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return nil
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(lines) > max {
		lines = lines[:max]
	}
	return lines
}
