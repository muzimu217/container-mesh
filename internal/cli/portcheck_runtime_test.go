// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

// The port self-check must actually reach the operator's stderr.
//
// The unit tests in portcheck_test.go pin what checkAnchorPorts returns —
// but nothing pinned the fact that serve-discovery PRINTS the report. The
// print could stop happening (moved behind a branch, deleted in a
// refactor) and every unit test would stay green while the operator's
// "why can nobody reach me?" question goes unanswered again.
//
// ★ THE MUTATION THAT MAKES THIS RED.
//
// Delete the `printPortCheck(checkAnchorPorts(...))` call in
// serveDiscovery (discovery.go, after the direct-link listener comes up).
// Every portcheck_test.go test stays green — they call the function
// directly — and this test goes red, because the "port self-check:" line
// never lands on stderr.
//
// ★ WHY A REAL PROCESS.
//
// Same reasoning as the banner probe (m4acceptance_runtime_test.go): the
// self-check is printed by serve-discovery, which BLOCKS for the whole
// life of the node, so the only faithful view of it is a real binary's
// real stderr.

import (
	"net"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestServeDiscoveryPrintsThePortSelfCheck(t *testing.T) {
	if testing.Short() {
		t.Skip("the process-level check builds and runs the real binary")
	}

	ownerDir := t.TempDir()
	pass := "test-pass-phrase"
	mustRun(t, "init", "--state", ownerDir, "--passphrase", pass)
	mustRun(t, "account", "create", "--state", ownerDir, "--passphrase", pass)
	mustRun(t, "account", "device-add", "--state", ownerDir,
		"--device-passphrase", pass, "--account-passphrase", pass)

	bin := buildCLIBinary(t)
	addr := freePort(t)
	port := 0
	if _, p, perr := net.SplitHostPort(addr); perr == nil {
		port, _ = strconv.Atoi(p)
	}
	if port == 0 {
		t.Fatalf("cannot parse the probe port from %q", addr)
	}

	cmd := exec.Command(bin, "serve-discovery", "--state", ownerDir,
		"--device-passphrase", pass, "--addr", addr)
	stderr, perr := cmd.StderrPipe()
	if perr != nil {
		t.Fatal(perr)
	}
	if serr := cmd.Start(); serr != nil {
		t.Fatal(serr)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})

	collected := make(chan string, 1)
	go func() {
		var sb strings.Builder
		buf := make([]byte, 4096)
		for {
			n, rerr := stderr.Read(buf)
			if n > 0 {
				sb.Write(buf[:n])
			}
			if rerr != nil {
				break
			}
		}
		collected <- sb.String()
	}()

	healthy := false
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		resp, herr := http.Get("http://" + addr + "/healthz")
		if herr == nil {
			resp.Body.Close()
			healthy = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !healthy {
		_ = cmd.Process.Kill()
		t.Fatal("the anchor never answered /healthz")
	}

	// The self-check prints right after the direct-link listener line;
	// give those late lines a moment to land before stopping the node.
	time.Sleep(500 * time.Millisecond)

	_ = cmd.Process.Signal(syscall.SIGTERM)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		_ = cmd.Process.Kill()
		<-done
	}

	var out string
	select {
	case out = <-collected:
	case <-time.After(10 * time.Second):
		t.Fatal("the anchor's stderr was never collected")
	}

	if !strings.Contains(out, "port self-check:") {
		t.Fatalf("serve-discovery no longer prints the port self-check section:\n%s", out)
	}
	// The check must name the discovery port the node was actually given,
	// not some hardcoded example.
	if !strings.Contains(out, strconv.Itoa(port)) {
		t.Fatalf("the port self-check does not name the real discovery port %d:\n%s", port, out)
	}
	// The check must name both protocols on that port (TCP discovery +
	// UDP direct link on the same number).
	if !strings.Contains(out, "discovery") || !strings.Contains(out, "direct link") {
		t.Fatalf("the port self-check does not name the discovery and direct-link checks:\n%s", out)
	}
	// The operator guidance must name the firewall — the #1 cause of an
	// unreachable anchor.
	if !strings.Contains(out, "firewall") {
		t.Fatalf("the port self-check does not tell the operator to check the firewall:\n%s", out)
	}
}
