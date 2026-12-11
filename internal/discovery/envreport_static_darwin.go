package discovery

import (
	"syscall"

	"golang.org/x/sys/unix"
)

// Static hardware spec readers, macOS.

// memTotalBytes reads hw.memsize via sysctl — a native read-only call,
// no exec. 0 = unreadable, and the caller's omitempty field leaves the
// key absent rather than reporting a fabricated zero.
func memTotalBytes() uint64 {
	n, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return 0
	}
	return n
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
