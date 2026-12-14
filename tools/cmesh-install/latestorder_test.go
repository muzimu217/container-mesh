package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// ★ THE API'S LIST ORDER IS NOT THE PUBLISHED ORDER. (Muse, alpha id=490.)
//
// GitHub lists /releases by created_at, and v1.0.0-rc5 was created long
// before it was published — so the live list came back rc3, rc2, rc5,
// rc1. A picker that takes the first release it met installed rc3 with
// exit status 0 while rc5 was the newest release. The shell installer
// (packaging/install.sh) carried the same defect; the two are fixed
// together, and this fixture is the list the API really sent, with the
// publish times it really gave.
const liveReleaseList = `[
  {"tag_name":"v1.0.0-rc3","draft":false,"prerelease":true,"published_at":"2026-12-02T10:12:35Z"},
  {"tag_name":"v1.0.0-rc2","draft":false,"prerelease":true,"published_at":"2026-11-18T11:56:21Z"},
  {"tag_name":"v1.0.0-rc5","draft":false,"prerelease":true,"published_at":"2026-12-13T15:37:43Z"},
  {"tag_name":"v1.0.0-rc1","draft":false,"prerelease":true,"published_at":"2026-11-15T19:58:42Z"}
]`

func TestTheNewestPublishedReleaseWinsOverTheListOrder(t *testing.T) {
	got := pickInstallableRelease(parseReleasesForTest(t, liveReleaseList))
	if got != "v1.0.0-rc5" {
		t.Fatalf("resolved = %q, want v1.0.0-rc5 (the newest published release, wherever it sits in the list)", got)
	}
}

// A stable release still comes first, however new a prerelease is.
func TestAStableReleaseStillBeatsANewerPrerelease(t *testing.T) {
	body := `[
	  {"tag_name":"v1.0.0-rc6","draft":false,"prerelease":true,"published_at":"2026-12-20T00:00:00Z"},
	  {"tag_name":"v1.0.0","draft":false,"prerelease":false,"published_at":"2026-11-01T00:00:00Z"}
	]`
	got := pickInstallableRelease(parseReleasesForTest(t, body))
	if got != "v1.0.0" {
		t.Fatalf("resolved = %q, want v1.0.0 (a stable release beats a newer prerelease)", got)
	}
}

// GitHub sends published_at as null for a release that was never
// published. Such an entry must lose to any dated one, on either side of
// it in the list.
func TestAReleaseWithoutAPublishTimeLosesToADatedOne(t *testing.T) {
	for name, body := range map[string]string{
		"undated after a dated one": `[
		  {"tag_name":"v1.0.0-rc3","draft":false,"prerelease":true,"published_at":"2026-12-02T10:12:35Z"},
		  {"tag_name":"v1.0.0-rc4","draft":false,"prerelease":true,"published_at":null}
		]`,
		"undated before a dated one": `[
		  {"tag_name":"v1.0.0-rc4","draft":false,"prerelease":true,"published_at":null},
		  {"tag_name":"v1.0.0-rc3","draft":false,"prerelease":true,"published_at":"2026-12-02T10:12:35Z"}
		]`,
	} {
		got := pickInstallableRelease(parseReleasesForTest(t, body))
		if got != "v1.0.0-rc3" {
			t.Fatalf("%s: resolved = %q, want v1.0.0-rc3", name, got)
		}
	}
}

// releaseFixture serves the "latest" 404, the given release list, and a
// payload for every tag in that list — so a run lands on whichever
// release the picker chose, and the test can see which one that was.
func releaseFixture(t *testing.T, list string, tags ...string) *httptest.Server {
	t.Helper()
	payload := []byte("#!/bin/sh\necho cmesh\n")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/releases":
			w.Write([]byte(list))
		case r.URL.Path == "/latest/download/SHA256SUMS":
			http.NotFound(w, r)
		default:
			for _, tag := range tags {
				asset := fmt.Sprintf("cmesh-%s-%s-%s", tag, runtime.GOOS, runtime.GOARCH)
				if runtime.GOOS == "windows" {
					asset += ".exe"
				}
				if r.URL.Path == "/download/"+tag+"/SHA256SUMS" {
					w.Write([]byte(checksumFile(t, payload, asset)))
					return
				}
				if r.URL.Path == "/download/"+tag+"/"+asset {
					w.Write(payload)
					return
				}
			}
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func pointTheAPIAt(t *testing.T, srv *httptest.Server) {
	t.Helper()
	old := releaseAPIURLOverride
	releaseAPIURLOverride = srv.URL + "/releases"
	t.Cleanup(func() { releaseAPIURLOverride = old })
}

// ★ THE WHOLE DEFAULT PATH, ON THE LIST THE API REALLY SENT.
//
// The unit test above pins the picker. This one proves the install: the
// "latest" URL 404s, the API answers rc3, rc2, rc5, rc1, and the binary
// that ends up on disk is rc5's — not rc3's, which is what a real default
// install landed on.
func TestTheDefaultInstallLandsOnTheNewestPublishedRelease(t *testing.T) {
	srv := releaseFixture(t, liveReleaseList, "v1.0.0-rc3", "v1.0.0-rc5")
	pointTheAPIAt(t, srv)

	dir := t.TempDir()
	if err := installFrom(srv.URL, "latest", dir); err != nil {
		t.Fatalf("install: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "versions", "v1.0.0-rc5", "cmesh")); err != nil {
		t.Fatalf("the newest published release was not installed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "versions", "v1.0.0-rc3")); !os.IsNotExist(err) {
		t.Fatalf("the first release in the API list was installed instead (stat err = %v)", err)
	}
}

// ★ THE TAG THE API NAMES GOES INTO A URL.
//
// CMESH_VERSION is refused when it carries characters outside the tag
// alphabet, but the tag the API answered with used to flow into
// <base>/download/<tag>/... unchecked: a lying or compromised API answer
// could put spaces, slashes or ".." into a fetch URL. It meets the same
// alphabet now, before anything is fetched with it.
func TestAnUnsafeTagFromTheAPIIsRefusedBeforeItReachesAURL(t *testing.T) {
	const bad = "v1.0.0 /../../../etc"
	var tagged int
	payload := []byte("#!/bin/sh\necho cmesh\n")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/releases":
			w.Write([]byte(`[{"tag_name":"` + bad + `","draft":false,"prerelease":true,"published_at":"2026-12-13T15:37:43Z"}]`))
		case r.URL.Path == "/latest/download/SHA256SUMS":
			http.NotFound(w, r)
		default:
			tagged++
			// Whatever the request line normalizes to, answer as if the
			// release existed — the test is about what is ASKED, not
			// about what a server would say.
			asset := fmt.Sprintf("cmesh-%s-%s-%s", bad, runtime.GOOS, runtime.GOARCH)
			w.Write([]byte(checksumFile(t, payload, asset)))
		}
	}))
	defer srv.Close()
	pointTheAPIAt(t, srv)

	dir := t.TempDir()
	err := installFrom(srv.URL, "latest", dir)
	if err == nil {
		t.Fatal("the installer accepted an unsafe version tag from the release API")
	}
	if !strings.Contains(err.Error(), "not a usable release tag") {
		t.Fatalf("error = %v, want it to name the tag as unusable", err)
	}
	if tagged != 0 {
		t.Fatalf("%d request(s) were made with the unsafe tag", tagged)
	}
}

// ★ WHEN THE RELEASE API DOES NOT ANSWER, THE WAY FORWARD IS NAMED.
//
// GitHub answers an unauthenticated caller from a budget of 60 requests an
// hour counted per public address: everyone behind one office, campus or
// VPN exit shares it, and it runs out while the API itself is up — a 403,
// observed on a real default install. The old message called that
// "unreachable" and stopped, leaving a new user on a shared egress with no
// next step. The one route that needs no API call is a pinned version, so
// the message has to offer it.
func TestAnAPIThatDoesNotAnswerNamesTheWayForward(t *testing.T) {
	for name, status := range map[string]int{
		"out of its hourly budget": http.StatusForbidden,
		"a transport failure":      0,
	} {
		base := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.NotFound(w, r)
		}))
		api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if status == 0 {
				// Not a status: hang up mid-request, as a dead peer does.
				panic(http.ErrAbortHandler)
			}
			http.Error(w, "API rate limit exceeded", status)
		}))

		old := releaseAPIURLOverride
		releaseAPIURLOverride = api.URL + "/releases"
		err := installFrom(base.URL, "latest", t.TempDir())
		releaseAPIURLOverride = old
		api.Close()
		base.Close()

		if err == nil {
			t.Fatalf("%s: the installer installed something although the release API did not answer", name)
		}
		if !strings.Contains(err.Error(), "CMESH_VERSION") {
			t.Fatalf("%s: error = %v, want it to tell the operator to pin CMESH_VERSION", name, err)
		}
	}
}

// ★ WHEN NOTHING INSTALLABLE COMES BACK, THE INSTALL SAYS WHAT IT SAW.
//
// A list of only drafts — what GitHub answers while a release is being
// prepared — must not resolve into whatever the first entry parses into.
func TestADraftsOnlyListIsRefusedAndNamesTheTags(t *testing.T) {
	srv := releaseFixture(t, `[{"tag_name":"v1.0.0-rc4","draft":true,"prerelease":false,"published_at":null}]`)
	pointTheAPIAt(t, srv)

	dir := t.TempDir()
	err := installFrom(srv.URL, "latest", dir)
	if err == nil {
		t.Fatal("the installer resolved a draft-only list into an install")
	}
	for _, want := range []string{"v1.0.0-rc4", "CMESH_VERSION"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %v, want it to name %q", err, want)
		}
	}
}
