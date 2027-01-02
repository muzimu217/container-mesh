// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package cli

import (
	"strings"
	"testing"
)

// ★ M5-29 GUARDS: THE TRIGGER NAMES A VERSION AND A MEMBER — NOTHING
// ELSE. ★ A malformed request is refused before anything dials, with
// the wording that says what a valid one looks like.

func TestUpdateRefusesAMalformedRequestBeforeDialing(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string // a substring of the refusal
	}{
		{
			name: "no arguments",
			args: []string{},
			want: "usage: cmesh update",
		},
		{
			name: "one argument",
			args: []string{"v1.0.1"},
			want: "usage: cmesh update",
		},
		{
			name: "three arguments",
			args: []string{"v1.0.1", "aaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbb"},
			want: "usage: cmesh update",
		},
		{
			name: "a development stamp instead of a version",
			args: []string{"r172-d1650f3", "aaaa"},
			want: "is not a release version",
		},
		{
			name: "the word latest",
			args: []string{"latest", "aaaa"},
			want: "is not a release version",
		},
		{
			name: "an invalid device ID",
			args: []string{"v1.0.1", "not-a-device"},
			want: "is not a valid device ID",
		},
	}
	for _, c := range cases {
		err := runUpdate(c.args)
		var exit ExitError
		if !asExitError(err, &exit) || exit.Code != 2 {
			t.Errorf("%s: err = %v; want exit code 2", c.name, err)
			continue
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: refusal = %q; want it to contain %q", c.name, err, c.want)
		}
	}
	// A valid version with a valid-shaped device ID passes validation —
	// and stops at the state directory, which does not exist here.
	err := runUpdate([]string{"--state", t.TempDir() + "/none", "v1.0.1", "aaaaaaaaaaaaaaaa"})
	var exit ExitError
	if !asExitError(err, &exit) || exit.Code == 2 {
		t.Errorf("a well-formed request was refused as a usage error: %v", err)
	}
}

func TestUpdateUsageExampleNamesBothPositionalsInOrder(t *testing.T) {
	// The refusal is the documentation a confused operator actually
	// reads: it must show the version BEFORE the device ID, because
	// flag parsing stops at the first positional and the order is
	// load bearing.
	err := runUpdate([]string{})
	if !strings.Contains(err.Error(), "<version> <deviceID>") {
		t.Errorf("the usage line does not pin the argument order: %v", err)
	}
}

// asExitError is errors.As without importing errors twice in each test.
func asExitError(err error, target *ExitError) bool {
	if e, ok := err.(ExitError); ok {
		*target = e
		return true
	}
	return false
}
