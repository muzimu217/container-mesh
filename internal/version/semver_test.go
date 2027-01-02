// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package version

import "testing"

// A remote update may only move a member forward, so the ORDER of two
// version strings is load bearing: these tables pin it.

func TestCompareOrdersReleaseVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v1.0.0", "v1.0.0", 0},
		{"v1.0.0", "1.0.0", 0},
		{"v1.0.0", "v1.0.1", -1},
		{"v1.0.1", "v1.0.0", 1},
		{"v1.9.0", "v1.10.0", -1}, // numeric, not lexicographic
		{"v1.0.0", "v2.0.0", -1},
		{"v1.0", "v1.0.0", 0}, // a missing patch is zero
		{"v1.0.0", "v1.0", 0},
		// A release outranks every prerelease of itself.
		{"v1.0.0-rc9", "v1.0.0", -1},
		{"v1.0.0", "v1.0.0-rc9", 1},
		// Prerelease identifiers compare numerically: rc10 is after rc9.
		{"v1.0.0-rc9", "v1.0.0-rc10", -1},
		{"v1.0.0-rc10", "v1.0.0-rc9", 1},
		{"v1.0.0-rc2", "v1.0.0-rc10", -1},
		// The same for any text-with-trailing-number identifier — strict
		// semver would order these lexically (beta10 < beta2).
		{"v1.0.0-beta2", "v1.0.0-beta10", -1},
		{"v1.0.0-alpha2", "v1.0.0-beta1", -1},
		{"v1.0.0-rc.9", "v1.0.0-rc.10", -1}, // the strict-semver spelling agrees
		{"v1.0.0-rc1", "v1.0.0-rc1a", -1},   // no trailing number: lexical
		// A prerelease of a lower release is below a prerelease of a higher one.
		{"v1.0.0-rc10", "v1.0.1-rc1", -1},
		// Numeric identifiers sort below alphanumeric ones (semver 11.4).
		{"v1.0.0-1", "v1.0.0-alpha", -1},
		{"v1.0.0-alpha", "v1.0.0-beta", -1},
		// A shorter list that is a prefix of the longer one is lower.
		{"v1.0.0-rc1", "v1.0.0-rc1.1", -1},
		// Build metadata never takes part in the order.
		{"v1.0.0+build.5", "v1.0.0+build.9", 0},
		{"v1.0.0-rc1+b1", "v1.0.0-rc1+b2", 0},
	}
	for _, c := range cases {
		got, err := Compare(c.a, c.b)
		if err != nil {
			t.Fatalf("Compare(%q, %q): %v", c.a, c.b, err)
		}
		if got != c.want {
			t.Errorf("Compare(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
		// The order is antisymmetric.
		rev, err := Compare(c.b, c.a)
		if err != nil || rev != -c.want {
			t.Errorf("Compare(%q, %q) = %d, %v; want %d", c.b, c.a, rev, err, -c.want)
		}
	}
}

func TestCompareRefusesNonReleaseStamps(t *testing.T) {
	// Every development stamp the project has ever shipped with.
	for _, s := range []string{"dev", "r172-d1650f3", "cmesh-m5-f0a3936", "0de2542", "2484a22", "latest",
		"", "v", "v1", "v1.0.0-", "v1.0.0-rc.01", "v01.0.0", "v1.0.0.0", "v1.0.0+", "v1..0", "1.0.0 rc1"} {
		if IsRelease(s) {
			t.Errorf("IsRelease(%q) = true; a development stamp must not order as a release", s)
		}
		if _, err := Compare(s, "v1.0.0"); err == nil {
			t.Errorf("Compare(%q, v1.0.0) accepted a non-release stamp", s)
		}
		if _, err := Compare("v1.0.0", s); err == nil {
			t.Errorf("Compare(v1.0.0, %q) accepted a non-release stamp", s)
		}
	}
	for _, s := range []string{"v1.0.0", "1.2.3", "v1.0.0-rc10", "v2.0.0-rc.1", "1.5"} {
		if !IsRelease(s) {
			t.Errorf("IsRelease(%q) = false; want a release", s)
		}
	}
}
