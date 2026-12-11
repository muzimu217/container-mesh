package discovery

import (
	"strconv"
	"strings"
	"syscall"
)

// Static hardware spec readers, Linux.
//
// Both helpers return 0 for "not readable here" — the caller stores the
// zero into an omitempty field, so an unreadable source leaves an ABSENT
// key in the report, never a fabricated zero (the honesty rule the whole
// env block runs on).

// memTotalBytes reads MemTotal from /proc/meminfo. The kernel reports it
// in kB, so the byte value is that number times 1024.
func memTotalBytes() uint64 {
	for _, line := range readLines("/proc/meminfo", 8) {
		if !strings.HasPrefix(line, "MemTotal:") {
			continue
		}
		fields := strings.Fields(strings.TrimPrefix(line, "MemTotal:"))
		if len(fields) == 0 {
			return 0
		}
		kb, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			return 0
		}
		return kb * 1024
	}
	return 0
}

// diskTotalBytes stats the filesystem holding path (the state directory)
// and returns its total capacity.
func diskTotalBytes(path string) uint64 {
	if path == "" {
		return 0
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0
	}
	return st.Blocks * uint64(st.Bsize)
}
