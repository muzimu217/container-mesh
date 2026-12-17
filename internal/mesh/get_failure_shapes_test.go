// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package mesh

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestGetFailureShapesAreDistinguishable pins G11: the pull's three
// failure shapes — INTERRUPTED, SOURCE-MISMATCH, ALREADY-EXISTS — must
// reach the operator as three DIFFERENT, actionable messages. A single
// "get failed" for all three would send the operator down the wrong
// recovery path: an interrupt wants a re-run (resumes), a mismatch wants
// the source checked, an existing file wants --force. The messages are
// the recovery manual; this guard keeps them distinct.
func TestGetFailureShapesAreDistinguishable(t *testing.T) {
	f := newDirectFixture(t)
	share := t.TempDir()
	// A body large enough to truncate deterministically mid-flight.
	body := make([]byte, 4<<20)
	if _, err := rand.Read(body); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(share, "shape.bin"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	eps := newGetSourceListener(t, f, share, nil)

	// ── Shape 1: INTERRUPTED — the budget is a cancel, and the error must
	// say where it stopped and that a re-run resumes.
	out1 := filepath.Join(t.TempDir(), "shape.bin")
	errInterrupt := pullUntilPartial(t, f, eps, "shape.bin", out1, 512<<10)
	if errInterrupt == nil {
		t.Fatal("the truncated pull succeeded")
	}
	if !strings.Contains(errInterrupt.Error(), "transfer interrupted at") ||
		!strings.Contains(errInterrupt.Error(), "re-run to resume") {
		t.Fatalf("the INTERRUPTED message does not name the stop point and the resume action: %v", errInterrupt)
	}
	if _, err := os.Stat(out1 + ".part"); err != nil {
		t.Fatalf("the interrupted shape must leave a .part (the resume offer): %v", err)
	}

	// ── Shape 2: SOURCE-MISMATCH — a .part+.meta from a DIFFERENT source
	// must be refused with the mismatch message, not silently pulled over.
	// Driven at getAttempt (the identity check lives there; SendGetFile's
	// clean-retry wrapper absorbs one mismatch, so the raw check is the
	// surface under test).
	out2 := filepath.Join(t.TempDir(), "shape.bin")
	if err := os.WriteFile(out2+".part", body[:4096], 0o600); err != nil {
		t.Fatal(err)
	}
	staleMeta := []byte(`{"path":"shape.bin","size":999,"sha256":"deadbeef","serve_from":4096}`)
	if err := os.WriteFile(out2+".part.meta", staleMeta, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, errMismatch := getAttempt(ctx, DialConfig{
		Device:    f.bob,
		Resolver:  MemberListAdapter{List: f.members},
		Target:    f.aline.ID(),
		Endpoints: eps,
	}, "shape.bin", out2, out2+".part", out2+".part.meta", false, 4096)
	if !errors.Is(errMismatch, ErrGetSourceChanged) {
		t.Fatalf("the stale sidecar was not detected as a source mismatch: %v", errMismatch)
	}
	if !strings.Contains(errMismatch.Error(), "source file changed") {
		t.Fatalf("the MISMATCH message does not name the cause: %v", errMismatch)
	}

	// ── Shape 3: ALREADY-EXISTS — an existing --out refuses without
	// --force, naming both the fact and the flag.
	out3 := filepath.Join(t.TempDir(), "shape.bin")
	if err := os.WriteFile(out3, []byte("the local original"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, errExists := pull(t, f, eps, "shape.bin", out3, false, 20*time.Second)
	if errExists == nil {
		t.Fatal("the pull replaced an existing --out without --force")
	}
	if !strings.Contains(errExists.Error(), "already exists") ||
		!strings.Contains(errExists.Error(), "--force") {
		t.Fatalf("the ALREADY-EXISTS message does not name the file and the flag: %v", errExists)
	}
	if got, err := os.ReadFile(out3); err != nil || string(got) != "the local original" {
		t.Fatalf("the local file was touched by the refusal: %q (%v)", got, err)
	}

	// ── And the three messages must be pairwise distinct: one blur is one
	// wrong recovery path.
	msgs := []string{errInterrupt.Error(), errMismatch.Error(), errExists.Error()}
	for i := 0; i < len(msgs); i++ {
		for j := i + 1; j < len(msgs); j++ {
			if msgs[i] == msgs[j] {
				t.Fatalf("failure messages %d and %d are identical: %q", i, j, msgs[i])
			}
		}
	}
}
