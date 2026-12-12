// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

package relay

// The panel's static layer, served from DISK.
//
// PM-1 (PLAN §10): the interface is an optional display layer, and the core
// binary embeds none of it. The Web layer is a directory on the anchor's
// disk — index.html, panel-lite.html, assets/ — pointed at by
// Config.WebRoot / SetWebRoot. An anchor installed without it answers an
// honest 404 JSON at /panel (PM-R2): the endpoint names what is missing and
// how to install it, and never dresses the absence up as anything else.
//
// The root is opened PER REQUEST with os.OpenRoot (go 1.24):
//
//   - the OS layer refuses `..` traversal and symlinks that lead out of the
//     tree, so a doctored Web root cannot turn /panel into a file server;
//   - the root PATH itself may be a symlink (the managed layout's
//     current/web), and the directory may not exist yet — both are re-read
//     on every request, so installing (or rolling back) the Web layer after
//     the anchor started takes effect without a restart.
//
// The responses never carry host paths (R-2.4): the 404/500 bodies name the
// product state, and the real filesystem error goes to the log.

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
)

// maxWebUIFileBytes caps one served file at 16 MiB. The Web layer's files
// are tens of kilobytes; anything bigger is a misplaced file, not an asset.
const maxWebUIFileBytes = 16 << 20

// SetWebRoot points the panel at the Web layer's directory on disk.
//
// Empty (the default) means "no Web layer installed": /panel and
// /panel-lite answer 404 + web_ui_not_installed while /api/mesh works
// unchanged. May be called while the server is running — the value is read
// per request.
func (s *Server) SetWebRoot(root string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.webRoot = root
}

// currentWebRoot returns the Web layer root for one request. The indirection
// through the mutex is what makes a late install visible without a restart.
func (s *Server) currentWebRoot() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.webRoot
}

// webUIError is the JSON body of every panel-side refusal. API is the one
// interface that always works, Web layer or not.
type webUIError struct {
	Error string `json:"error"`
	Hint  string `json:"hint"`
	API   string `json:"api"`
}

// writeWebUIError writes one of the panel's JSON answers. The body stays
// free of host paths; callers log the filesystem truth instead.
func writeWebUIError(w http.ResponseWriter, status int, code, hint string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(webUIError{Error: code, Hint: hint, API: "/api/mesh"})
}

// writeWebUINotInstalled is the honest 404: no Web layer, how to get one,
// and where the data surface is. Plain 404 on purpose — never a 308 (there
// is nothing to redirect INTO) and never a 500 (nothing is broken).
func writeWebUINotInstalled(w http.ResponseWriter) {
	writeWebUIError(w, http.StatusNotFound, "web_ui_not_installed",
		"Web 界面未安装：将 Web 层（index.html + assets/）放到 --web-root 指向的目录（或 CMESH_WEB_ROOT / 可执行文件旁的 web/），无需重启即生效")
}

// openWebRoot opens the Web layer for ONE request and returns the
// OS-guarded root handle.
//
// ok=false means the layer is absent (or index.html — the install marker —
// is), and the honest 404 JSON has already been written. An unreadable
// INSTALL is a 500 with the real error logged, never dressed up as
// "not installed".
func (s *Server) openWebRoot(w http.ResponseWriter) (*os.Root, bool) {
	root := s.currentWebRoot()
	if root == "" {
		writeWebUINotInstalled(w)
		return nil, false
	}
	fsRoot, err := os.OpenRoot(root)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			writeWebUINotInstalled(w)
			return nil, false
		}
		s.log.Error("web ui root is unreadable", "err", err)
		writeWebUIError(w, http.StatusInternalServerError, "web_ui_unreadable",
			"Web 界面目录不可读，请检查安装目录的权限")
		return nil, false
	}
	// index.html is what an install means: without it the directory is a
	// half-state and /panel must say "not installed", not serve fragments.
	f, err := fsRoot.Open("index.html")
	if err != nil {
		fsRoot.Close()
		if errors.Is(err, fs.ErrNotExist) {
			writeWebUINotInstalled(w)
			return nil, false
		}
		s.log.Error("web ui index.html is unreadable", "err", err)
		writeWebUIError(w, http.StatusInternalServerError, "web_ui_unreadable",
			"Web 界面文件不可读，请检查安装目录的权限")
		return nil, false
	}
	f.Close()
	return fsRoot, true
}

// handleCockpit serves the Web layer's application, mounted at /panel and
// /panel/.
//
// "/panel" without a trailing slash is REDIRECTED to "/panel/" when the Web
// layer is installed, and that is not cosmetic: the page references its
// assets relatively (./assets/x.js). For a document at "/panel" the base is
// "/", so a browser resolves that to "/assets/x.js" — which this binary
// does not serve. Without a Web layer there is no redirect at all: /panel
// is an honest 404 JSON (PM-R2), because a 308 into a 404 would be a
// promise the node cannot keep.
//
// Missing ASSETS are 404 and never fall back to index.html; unknown
// extension-less subpaths are the single-page app's own routes and fall
// back to index.html.
func (s *Server) handleCockpit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	fsRoot, ok := s.openWebRoot(w)
	if !ok {
		return
	}
	defer fsRoot.Close()
	if r.URL.Path == "/panel" {
		// 308 keeps the method and the page is an idempotent GET — but it is
		// also cached by browsers by default. Cache it and a future revert
		// (or another change of the mount) cannot be taken back cleanly, and
		// a tester disabling the redirect would read stale entries as if it
		// were still on. One header keeps the redirect uncacheable
		// (doubao-cloud-vm-01, round 60).
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, "/panel/", http.StatusPermanentRedirect)
		return
	}
	name := webUIAssetName(r.URL.Path)
	data, ctype, ok := s.readWebUIFile(w, r, fsRoot, name, true)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", ctype)
	// The app is the panel's room switcher: it fetches rosters from every
	// anchor its keyring names (any http(s) origin — each still gated by
	// that room's token). Scripts and styles still come only from this
	// origin, and the token never travels in a URL. script-src excludes
	// 'unsafe-inline' — the built app ships no inline scripts, and the
	// keyring keeps every room's key in this page's localStorage, so an
	// inline-script allowance would turn any future injection regression
	// into a key exfiltration in one step. TestPanelCSPDropsScriptInline
	// pins this.
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy",
		"default-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self' http: https:; img-src 'self' data:; font-src 'self' data:")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(data)
}

// webUIAssetName maps a /panel/* request path onto a file inside the Web
// root. The mount prefix is stripped, the rest is cleaned, and the document
// root is index.html.
func webUIAssetName(urlPath string) string {
	p := path.Clean(urlPath)
	p = strings.TrimPrefix(p, "/panel")
	name := strings.TrimPrefix(p, "/")
	if name == "" || name == "." {
		return "index.html"
	}
	return name
}

// readWebUIFile reads one file through the OS-guarded root.
//
// Refusals, in order: invalid paths (fs.ValidPath), symlink entries, then
// whatever os.Root itself refuses at the syscall layer. Directory entries
// are refused (a Web layer is files, and /assets is not a listing). A file
// above maxWebUIFileBytes is refused. A MISSING file is 404 — an asset is
// never replaced by index.html — except that an extension-less subpath is
// a single-page route and falls back to index.html. A file that exists but
// cannot be read is an honest 500 with the real error in the log.
func (s *Server) readWebUIFile(w http.ResponseWriter, r *http.Request, fsRoot *os.Root, name string, spaFallback bool) ([]byte, string, bool) {
	if !fs.ValidPath(name) {
		// fs.ValidPath rejects "", ".", "..", leading and trailing slashes —
		// anything that even looks like a traversal attempt.
		http.NotFound(w, r)
		return nil, "", false
	}
	// Symlink entries are refused before anything else: the Web layer is
	// built from a tar that forbids symlinks, so a symlink in the tree is
	// tampering or a probe. Lstat does not follow the final component, so a
	// link pointing outside the tree is caught HERE, by name, without ever
	// being opened. (os.Root would refuse the open too — this just answers
	// 404 instead of 500.)
	if st, err := fsRoot.Lstat(name); err == nil {
		if st.Mode()&fs.ModeSymlink != 0 {
			http.NotFound(w, r)
			return nil, "", false
		}
	} else if errors.Is(err, fs.ErrNotExist) {
		return s.handleWebUIMiss(w, r, fsRoot, name, spaFallback)
	} else {
		// A path THROUGH an escaping symlink lands here (os.Root refuses the
		// walk before Lstat can stat the entry). Refused, logged, never
		// served — and the answer is a 500, not a leak of what exists.
		s.log.Error("web ui entry is unreadable", "name", name, "err", err)
		writeWebUIError(w, http.StatusInternalServerError, "web_ui_unreadable",
			"Web 界面文件不可读，请检查安装目录的权限")
		return nil, "", false
	}

	f, err := fsRoot.Open(name)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return s.handleWebUIMiss(w, r, fsRoot, name, spaFallback)
		}
		s.log.Error("web ui entry is unreadable", "name", name, "err", err)
		writeWebUIError(w, http.StatusInternalServerError, "web_ui_unreadable",
			"Web 界面文件不可读，请检查安装目录的权限")
		return nil, "", false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		s.log.Error("web ui entry is unreadable", "name", name, "err", err)
		writeWebUIError(w, http.StatusInternalServerError, "web_ui_unreadable",
			"Web 界面文件不可读，请检查安装目录的权限")
		return nil, "", false
	}
	if st.IsDir() {
		http.NotFound(w, r)
		return nil, "", false
	}
	if st.Size() > maxWebUIFileBytes {
		s.log.Error("web ui file exceeds the size cap", "name", name, "bytes", st.Size())
		writeWebUIError(w, http.StatusInternalServerError, "web_ui_asset_too_large",
			"Web 界面单文件超过 16 MiB 上限")
		return nil, "", false
	}
	data, err := io.ReadAll(f)
	if err != nil {
		s.log.Error("web ui file failed to read", "name", name, "err", err)
		writeWebUIError(w, http.StatusInternalServerError, "web_ui_unreadable",
			"Web 界面文件不可读，请检查安装目录的权限")
		return nil, "", false
	}
	return data, webUIContentType(name), true
}

// handleWebUIMiss answers a request for a file that is not in the Web root.
// An extension-less subpath is a single-page route: the app's own, served
// index.html. Everything else — hashed bundles, mistyped names — is a
// plain 404, because answering a missing asset WITH index.html would serve
// an HTML document for a .js URL and leave the operator staring at a blank
// page with a 200 in the log.
func (s *Server) handleWebUIMiss(w http.ResponseWriter, r *http.Request, fsRoot *os.Root, name string, spaFallback bool) ([]byte, string, bool) {
	if name == "index.html" {
		// The document root itself vanished between the install check and
		// this read (a rollback mid-request): say "not installed".
		writeWebUINotInstalled(w)
		return nil, "", false
	}
	if spaFallback && path.Ext(name) == "" {
		return s.readWebUIFile(w, r, fsRoot, "index.html", false)
	}
	http.NotFound(w, r)
	return nil, "", false
}

// webUIContentType maps a Web root file onto its content type. Same table
// as before the embed was removed — the built app's assets are html, js,
// css, svg, json, and everything else is opaque bytes.
func webUIContentType(name string) string {
	switch path.Ext(name) {
	case ".html":
		return "text/html; charset=utf-8"
	case ".js":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".json":
		return "application/json; charset=utf-8"
	default:
		return "application/octet-stream"
	}
}
