// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

import (
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// ★ ONE STDERR AT A TIME.
//
// os.Stderr is a process-wide variable, and three test helpers in this
// package swap it for a pipe: runCLI, captureStderrFor and newLiveStderr.
// They did not coordinate, so two of them could hold different pipes at
// once.
//
// ★ That is not a theoretical problem. The race detector caught it on
// the CI runner: the race detector reported a read of os.Stderr at
// internal/cli/discovery.go, in the goroutine that serves a direct
// link, against a write from captureStderrFor in another test. The
// serving goroutine outlives the test that started it, so it was
// still printing into whichever stderr the moment another test
// installed.
//
// ★ The symptom is a message that belongs to one test landing in
// another test's captured output, and a race report that names a
// product file even though the defect is in the test infrastructure.
//
// ★ So the swap is now serialised. A helper takes the lock before it
// installs its pipe and releases it when the pipe is closed, and a
// helper that is still holding the lock makes the next one wait.
//
// ★ The lock is process-wide on purpose: os.Stderr is process-wide.
// A per-test lock would not help, because the two parties are two
// different tests.
var stderrSwapMu sync.Mutex

// swapStderr installs w as os.Stderr and returns the previous one.
//
// The caller holds stderrSwapMu for as long as the swap is in effect.
// The atomic follows the swap so the goroutines that print through
// stderrSink() (discovery.go) land in this pipe too — and their loads
// pair with this store, which is what keeps the race detector quiet.
func swapStderr(w *os.File) *os.File {
	old := os.Stderr
	os.Stderr = w
	stderrSource.Store(w)
	return old
}

// ★ THE SWAP MUST BE SERIALISED, AND THIS IS WHAT HOLDS THAT.
//
// A helper that swapped the global without taking the lock would let
// two of them hold different pipes at once, and the race detector
// would find it again.
//
// The check is a behavioural one: a helper that does not take the lock
// is detected by the fact that the lock is still free while the pipe is
// installed. So the assertion is that the lock is TAKEN for the whole
// life of the pipe — which is what the helpers now do.
func TestTheStderrSwapIsSerialised(t *testing.T) {
	// The lock must be free between captures.
	stderrSwapMu.Lock()
	stderrSwapMu.Unlock()

	// And a capture must hold it for the whole capture.
	held := make(chan struct{})
	release := make(chan struct{})
	go func() {
		stderrSwapMu.Lock()
		close(held)
		<-release
		stderrSwapMu.Unlock()
	}()
	<-held

	// While that holds it, a capture must not be able to take it.
	acquired := make(chan struct{})
	go func() {
		captureStderrFor(t, func() {})
		close(acquired)
	}()
	select {
	case <-acquired:
		t.Fatal("a capture ran while another one held the stderr swap: " +
			"os.Stderr is process-wide and the two would race")
	case <-time.After(300 * time.Millisecond):
		// ★ The capture is waiting for the lock, which is the point.
	}
	close(release)
	select {
	case <-acquired:
	case <-time.After(10 * time.Second):
		t.Fatal("the capture never got the lock after it was released")
	}
}

// ★ AND THE HELPERS THAT SWAP MUST BE THE ONES THAT LOCK.
//
// A new helper that swaps the global without the lock would put the
// race back. The check is on the source, because the race itself only
// shows up under a particular interleaving on a particular machine.
func TestEveryStderrSwapTakesTheLock(t *testing.T) {
	for _, f := range []string{
		"mesh_test.go",
		"cred_prerevoke_test.go",
		"m4acceptance_runtime_test.go",
	} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		src := string(b)
		if strings.Contains(src, "os.Stderr = w") &&
			!strings.Contains(src, "stderrSwapMu.Lock()") {
			t.Errorf("%s swaps os.Stderr without taking stderrSwapMu: "+
				"os.Stderr is process-wide and two swaps would race", f)
		}
	}
}
