// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

//go:build !windows

package mesh

import (
	"os"
	"os/exec"
	"syscall"
)

// setProcessGroup makes the child its own process group leader, so that
// killProcessTree can end the child and its descendants with one signal
// and never touch the group the member itself runs in.
func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killProcessTree ends the child's whole process group.
//
// The negative id addresses the GROUP, and the group is the child's own:
// setProcessGroup made the child its leader, so the signal can only reach
// the child and what it started. It is only ever called before Wait, so
// the id still names this command's group and no other.
func killProcessTree(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}

// exitCodeOf reports a process's exit code the way a shell does: the
// program's own code, or 128 + the signal number when a signal ended it
// (a killed command is 137, the number everyone recognizes).
func exitCodeOf(ps *os.ProcessState) int {
	if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return ps.ExitCode()
}
