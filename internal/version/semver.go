// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package version

import (
	"errors"
	"strconv"
	"strings"
)

// Release versions compare; every other stamp does not.
//
// A remote-triggered update (M5-29) may only move a member FORWARD, so
// two version strings have to be ordered. Release tags are semver
// (v1.0.0, v1.0.0-rc10, v1.2.3+build.4) and order cleanly. Development
// stamps are not ("dev", "r172-d1650f3", "cmesh-m5-f0a3936"): a build
// carrying one is some point on a development line, and "is this newer
// than v1.0.0?" has no answer for it. Such a build refuses remote
// updates rather than guess — the operator upgrades it by hand, the way
// they installed it.

// ErrNotRelease says the string is not a release version.
var ErrNotRelease = errors.New("not a release version (expected vX.Y.Z, optionally -pre and +build)")

// IsRelease reports whether s is a release version.
func IsRelease(s string) bool {
	_, _, ok := parseRelease(s)
	return ok
}

// parseRelease splits a release version into its numeric parts and its
// prerelease identifiers. Build metadata is accepted and ignored.
func parseRelease(s string) (nums [3]uint64, pre []string, ok bool) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "v")
	if s == "" || s[0] < '0' || s[0] > '9' {
		return nums, nil, false
	}
	// Build metadata never takes part in the order.
	if i := strings.IndexByte(s, '+'); i >= 0 {
		build := s[i+1:]
		s = s[:i]
		if build == "" || !isIdentList(build, true) {
			return nums, nil, false
		}
	}
	if i := strings.IndexByte(s, '-'); i >= 0 {
		preStr := s[i+1:]
		s = s[:i]
		if preStr == "" || !isIdentList(preStr, false) {
			return nums, nil, false
		}
		pre = strings.Split(preStr, ".")
	}
	parts := strings.Split(s, ".")
	// At least major.minor: a bare number is a counter or a short SHA,
	// not a release.
	if len(parts) < 2 || len(parts) > 3 {
		return nums, nil, false
	}
	for i, p := range parts {
		if p == "" || (len(p) > 1 && p[0] == '0') {
			return nums, nil, false
		}
		n, err := strconv.ParseUint(p, 10, 64)
		if err != nil {
			return nums, nil, false
		}
		nums[i] = n
	}
	return nums, pre, true
}

// isIdentList checks a dot-separated identifier list (semver §9-10): each
// identifier is non-empty, alphanumerics and hyphens only; numeric ones
// carry no leading zero.
func isIdentList(s string, allowLeadingZero bool) bool {
	if s == "" {
		return false
	}
	for _, id := range strings.Split(s, ".") {
		if id == "" {
			return false
		}
		numeric := true
		for i := 0; i < len(id); i++ {
			c := id[i]
			if !(c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '-') {
				return false
			}
			if c < '0' || c > '9' {
				numeric = false
			}
		}
		if numeric && !allowLeadingZero && len(id) > 1 && id[0] == '0' {
			return false
		}
	}
	return true
}

// Compare orders two release versions: -1, 0 or 1. Either string not
// being a release version is an error (ErrNotRelease).
func Compare(a, b string) (int, error) {
	an, ap, ok := parseRelease(a)
	if !ok {
		return 0, ErrNotRelease
	}
	bn, bp, ok := parseRelease(b)
	if !ok {
		return 0, ErrNotRelease
	}
	for i := 0; i < 3; i++ {
		if an[i] != bn[i] {
			if an[i] < bn[i] {
				return -1, nil
			}
			return 1, nil
		}
	}
	return comparePre(ap, bp), nil
}

// comparePre orders two prerelease identifier lists: no prerelease is
// higher than any prerelease; identifiers compare left to right; numeric
// ones are lower than non-numeric ones and compare numerically; a
// shorter list that is a prefix of the longer one is lower.
//
// One deliberate departure from semver §11.4, which orders non-numeric
// identifiers lexically: an identifier that is text with a trailing
// number (rc9, beta2) orders by that number when the text is equal. The
// release line is v1.0.0-rc9 → v1.0.0-rc10, and lexical order would put
// rc10 BELOW rc9 ("rc1" < "rc9") — the opposite of what every release
// line means, and a forward-only updater must not refuse its own next
// release.
func comparePre(a, b []string) int {
	switch {
	case len(a) == 0 && len(b) == 0:
		return 0
	case len(a) == 0:
		return 1
	case len(b) == 0:
		return -1
	}
	for i := 0; i < len(a) && i < len(b); i++ {
		if c := compareIdent(a[i], b[i]); c != 0 {
			return c
		}
	}
	if len(a) < len(b) {
		return -1
	}
	if len(a) > len(b) {
		return 1
	}
	return 0
}

// compareIdent orders two prerelease identifiers.
func compareIdent(x, y string) int {
	if x == y {
		return 0
	}
	xn, xErr := strconv.ParseUint(x, 10, 64)
	yn, yErr := strconv.ParseUint(y, 10, 64)
	switch {
	case xErr == nil && yErr == nil:
		if xn < yn {
			return -1
		}
		return 1
	case xErr == nil:
		return -1
	case yErr == nil:
		return 1
	}
	if xt, xnum, ok := splitIdent(x); ok {
		if yt, ynum, ok := splitIdent(y); ok && xt == yt {
			if xnum < ynum {
				return -1
			}
			return 1
		}
	}
	if x < y {
		return -1
	}
	return 1
}

// splitIdent splits a non-numeric identifier with a trailing number
// (rc10) into its text and the number.
func splitIdent(s string) (text string, num uint64, ok bool) {
	i := len(s)
	for i > 0 && s[i-1] >= '0' && s[i-1] <= '9' {
		i--
	}
	if i == 0 || i == len(s) {
		return "", 0, false
	}
	n, err := strconv.ParseUint(s[i:], 10, 64)
	if err != nil {
		return "", 0, false
	}
	return s[:i], n, true
}
