// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package discovery

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

// TestNotAMemberHintTargetsOnlyJoinedDevices pins the hint's truth
// table: the recovery paragraph is for a device that HAD joined and is
// now refused with 401 — every other shape stays silent, because the
// wrong advice on the wrong shape is worse than no advice.
//
//   - never joined + 401: the normal pre-approval state; a hint here
//     would fire on every joiner waiting for approval.
//   - joined + network fault: "unreachable" has no membership recovery.
//   - joined + 401: the lapsed-certificate shape — hint names the
//     re-enroll command and says the device key is kept.
func TestNotAMemberHintTargetsOnlyJoinedDevices(t *testing.T) {
	notMember := error(&RegisterRejectedError{
		Addr:   "http://mesh.example:18090",
		Status: http.StatusUnauthorized,
		Body:   "discovery: device is not a member",
	})
	netFault := errors.New("dial tcp: connection refused")

	if got := NotAMemberHint(false, notMember); got != "" {
		t.Fatalf("a never-joined device must stay silent (pre-approval is normal): %q", got)
	}
	if got := NotAMemberHint(true, netFault); got != "" {
		t.Fatalf("a network fault must stay silent (no membership advice applies): %q", got)
	}
	if got := NotAMemberHint(true, nil); got != "" {
		t.Fatalf("no error must stay silent: %q", got)
	}
	got := NotAMemberHint(true, notMember)
	if got == "" {
		t.Fatal("a joined device refused with 401 must get the recovery hint")
	}
	for _, want := range []string{"401 not a member", "SAME state directory", "cmesh join --state <dir> --cred-file <credential>", "device key is kept"} {
		if !strings.Contains(got, want) {
			t.Fatalf("the hint is missing %q:\n%s", want, got)
		}
	}
}
