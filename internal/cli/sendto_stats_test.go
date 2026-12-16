// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSendToReportsActualConnections(t *testing.T) {
	f := newCLIRelayFixture(t)
	dir := t.TempDir()
	for _, tc := range []struct {
		name, requested, want string
		size, prefix          int
	}{
		{"single", "1", "link=direct requested=1 established=1 used=1 fallback=false resume_from=17", 4097, 17},
		{"one-chunk", "2", "link=direct requested=2 established=2 used=1 fallback=false resume_from=0", 4097, 0},
		{"empty", "2", "link=direct requested=2 established=1 used=0 fallback=true resume_from=0", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := make([]byte, tc.size)
			for i := range payload {
				payload[i] = byte(i % 251)
			}
			src := filepath.Join(dir, tc.name)
			if err := os.WriteFile(src, payload, 0o600); err != nil {
				t.Fatal(err)
			}
			inbox := filepath.Join(f.ownerDir, "inbox")
			if err := os.MkdirAll(inbox, 0o700); err != nil {
				t.Fatal(err)
			}
			if tc.prefix > 0 {
				if err := os.WriteFile(filepath.Join(inbox, tc.name+".part"), payload[:tc.prefix], 0o600); err != nil {
					t.Fatal(err)
				}
			}
			out := captureStderrFor(t, func() {
				if err := runSendTo([]string{"--state", f.joinerDir, "--device-passphrase", f.pass,
					"--aggregation", tc.requested, "--file", src, f.ownerDev.String()}); err != nil {
					t.Fatal(err)
				}
			})
			if !strings.Contains(out, tc.want) || !strings.Contains(out, "receiver verified") {
				t.Fatalf("missing actual transfer summary %q in %q", tc.want, out)
			}
			if !waitForInboxFile(t, f.ownerDir, tc.name, payload, 5*time.Second) {
				t.Fatal("sender reported success without matching receiver bytes")
			}
		})
	}
}

func TestSendToReportsRelayFallback(t *testing.T) {
	f := newM4CLIRelayFixture(t)
	src := filepath.Join(t.TempDir(), "relay.bin")
	payload := []byte("relay fallback")
	if err := os.WriteFile(src, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	live := newLiveStderr(t)
	if err := runSendTo([]string{"--state", f.requesterDir, "--device-passphrase", f.pass,
		"--aggregation", "2", "--file", src, f.peerDev.String()}); err != nil {
		t.Fatal(err)
	}
	if live.waitFor(t, "link=relay requested=2 established=1 used=1 fallback=true resume_from=0", 3*time.Second) == "" {
		t.Fatalf("missing relay fallback summary in %q", live.String())
	}
	if !waitForInboxFile(t, f.peerDir, "relay.bin", payload, 5*time.Second) {
		t.Fatal("relayed bytes did not arrive")
	}
}
