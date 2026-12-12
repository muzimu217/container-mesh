// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

//go:build windows

package mesh

import (
	"os"
	"os/exec"
)

// setProcessGroup is a no-op on Windows: there is no process group to put
// the child into, and killProcessTree below only ends the child itself.
//
// That is a real limit, not an oversight: a command on a Windows member
// that started something in the background and then lost its caller
// leaves that background process running. Ending a whole tree on Windows
// wants a job object, which needs a Windows machine to build and verify
// against — until then the honest behavior is the simple one.
func setProcessGroup(cmd *exec.Cmd) {}

// killProcessTree ends the child. On Windows it is only the child; see
// setProcessGroup for why, and what a descendant of it does.
func killProcessTree(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
}

// exitCodeOf reports the program's own exit code. A signal-ended process
// has none on Windows, and ExitCode is already -1 for it.
func exitCodeOf(ps *os.ProcessState) int {
	return ps.ExitCode()
}
