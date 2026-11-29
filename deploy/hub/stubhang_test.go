// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

// Regression for the STUB'S OWN ARGUMENT LOOP.
//
// ★ WHAT THIS FILE IS ABOUT.
//
// The hub installer's regression drives the real installer against a
// fake host, with stand-ins for ssh, scp, install, systemctl and the
// rest. Those stand-ins are shell scripts, and one of them had an
// argument loop that could not finish.
//
// ★ WHAT IT COST.
//
// A run of the test suite left a process behind that burned 64% of a
// core for FOUR HOURS AND TWENTY-ONE MINUTES. It was still there hours
// later, still hot, and nobody knew why. The call log it left behind
// ended with a line carrying a flag and no value:
//
//	install: -d -g
//
// The loop handled that flag by shifting TWO arguments. There was only
// ONE. The shift failed, a failed shift does not advance the loop, and
// the loop spun on the same argument forever.
//
// ★ THE LESSON, AND THE RULE.
//
// A stand-in that cannot answer must SAY it cannot answer. It must
// never hang, and it must never spin.
//
// ★ A GREEN TEST DOES NOT MEAN THE TEST FINISHED. Those are different
// claims, and only the second one is what a stuck process denies.
// So this test drives the stand-in directly, gives it a wall-clock
// budget, and fails if it is still running when the budget is gone.
package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// standInDir is where the stand-in is written. It is a fixed name
// inside the test's own temporary directory: no path is built out of
// anything a caller controls.
func standInDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "install"), []byte(installStub), 0o755); err != nil {
		t.Fatalf("write the stand-in: %v", err)
	}
	return dir
}

// runStandIn runs the stand-in with the given arguments and returns a
// channel that receives its exit error.
//
// ★ The process is killed when the test ends, whatever the outcome.
//
// ★ A FAILING TEST MUST NOT LEAVE A HOT PROCESS BEHIND.
//
// That is exactly what happened: the guard that was supposed to catch
// the hang left the hanging process running, and it was still there
// four hours later. A test that fails by leaving a spinner behind
// turns one hot process into two — the one it caught, and the one it
// left.
func runStandIn(t *testing.T, dir string, args ...string) <-chan error {
	t.Helper()
	cmd := exec.Command("./install", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CMESH_FAKE_LOG="+filepath.Join(dir, "log"))
	if err := cmd.Start(); err != nil {
		t.Fatalf("start the stand-in: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	return done
}

// ★ THE STAND-IN MUST REFUSE A FLAG THAT ARRIVES WITHOUT ITS VALUE.
//
// The call is the one the stuck process was spinning on: the flag is
// there, its value is not.
//
// The budget is deliberately short — this is a process that either
// finishes in milliseconds or never finishes at all.
func TestTheInstallStandInRefusesAFlagWithoutItsValue(t *testing.T) {
	dir := standInDir(t)
	select {
	case err := <-runStandIn(t, dir, "-d", "-g"):
		if err == nil {
			t.Fatalf("the stand-in accepted a flag without its value and exited 0 — it must refuse")
		}
		t.Logf("the stand-in refused it: %v", err)
	case <-time.After(20 * time.Second):
		t.Fatalf("the stand-in is STILL RUNNING after 20 seconds on a flag that has no value — " +
			"that is the four-hour hang: a failed shift does not advance the loop")
	}
}

// ★ AND THE SAME FOR THE MODE FLAG.
//
// The mode flag takes a value the same way, so it gets the same
// treatment. A guard that covers one flag of a loop does not cover the
// loop.
func TestTheInstallStandInRefusesAModeWithoutItsValue(t *testing.T) {
	dir := standInDir(t)
	select {
	case err := <-runStandIn(t, dir, "-m"):
		if err == nil {
			t.Fatalf("the stand-in accepted a mode without its value and exited 0 — it must refuse")
		}
		t.Logf("the stand-in refused it: %v", err)
	case <-time.After(20 * time.Second):
		t.Fatalf("the stand-in is STILL RUNNING after 20 seconds on a mode that has no value")
	}
}

// ★ AND THE STAND-IN STILL DOES ITS JOB.
//
// A guard that refuses everything would also pass the two tests above.
// So the ordinary call must still work: the flag WITH its value is
// accepted, and the directory is created.
func TestTheInstallStandInStillCreatesTheDirectory(t *testing.T) {
	dir := standInDir(t)
	cmd := exec.Command("./install", "-d", "-g", "cmesh-hub", "-m", "0700", "made")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CMESH_FAKE_LOG="+filepath.Join(dir, "log"))
	if err := cmd.Run(); err != nil {
		t.Fatalf("the ordinary call failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "made")); err != nil {
		t.Fatalf("the stand-in did not create the directory: %v", err)
	}
}
