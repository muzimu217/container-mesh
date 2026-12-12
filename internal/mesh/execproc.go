// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package mesh

// This is the one place where a remote request becomes a process. It starts
// argv[0] with argv[1:] and nothing else: no shell reads the arguments, so
// nothing in them is concatenated, parsed or expanded — a remote caller
// gets exactly the program it named, with exactly the words it sent. Who is
// allowed to send at all is decided before this is called, in receiveExec.

import (
	"io"
	"os/exec"
)

// startExecProcess starts argv[0] with argv[1:], with env as the program's
// environment and no stdin (a read from stdin returns EOF at once), and
// returns the started command plus pipes for its stdout and stderr.
//
// On error nothing is left running. The caller owns what was started: it
// closes the pipes, and it ends the process with killProcessTree or waits
// for it with cmd.Wait.
func startExecProcess(argv, env []string) (cmd *exec.Cmd, stdout, stderr io.ReadCloser, err error) {
	cmd = exec.Command(argv[0], argv[1:]...)
	cmd.Env = env
	cmd.Stdin = nil
	setProcessGroup(cmd)
	stdout, err = cmd.StdoutPipe()
	if err != nil {
		return nil, nil, nil, err
	}
	stderr, err = cmd.StderrPipe()
	if err != nil {
		_ = stdout.Close()
		return nil, nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = stdout.Close()
		_ = stderr.Close()
		return nil, nil, nil, err
	}
	return cmd, stdout, stderr, nil
}
