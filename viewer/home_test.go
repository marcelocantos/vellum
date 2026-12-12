// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package viewer

import (
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHome_ListsTreeAndRecent(t *testing.T) {
	dir := t.TempDir()
	docs := filepath.Join(dir, "docs")
	nested := filepath.Join(docs, "nested")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(docs, ".secret"), 0o755); err != nil {
		t.Fatal(err)
	}
	alpha := filepath.Join(docs, "alpha.md")
	beta := filepath.Join(nested, "beta.md")
	if err := os.WriteFile(alpha, []byte("# Alpha title\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(beta, []byte("# Beta title\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docs, "note.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docs, ".secret", "nope.md"), []byte("# Hidden\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cache := filepath.Join(dir, "cache")
	s := &Server{CacheDir: cache}
	ts := startTestServer(t, s)

	if body := getBody(t, ts.URL+"/"); strings.Contains(body, "Alpha title") {
		t.Fatalf("homepage listed a file before any view:\n%s", body)
	}

	if code := userOpen(t, s, ts.URL, alpha); code != http.StatusOK {
		t.Fatalf("open alpha: %d", code)
	}
	if code := userOpen(t, s, ts.URL, beta); code != http.StatusOK {
		t.Fatalf("open beta: %d", code)
	}
	body := getBody(t, ts.URL+"/")
	recent, files := splitHome(t, body)
	if i, j := strings.Index(recent, "Beta title"), strings.Index(recent, "Alpha title"); i < 0 || j < 0 || i > j {
		t.Fatalf("recent order beta then alpha, got indexes %d %d\n%s", i, j, recent)
	}
	if !strings.Contains(recent, pathURL(beta)) || !strings.Contains(recent, pathURL(alpha)) {
		t.Fatalf("recent links missing:\n%s", recent)
	}
	if !strings.Contains(files, pathURL(alpha)) || !strings.Contains(files, pathURL(beta)) {
		t.Fatalf("tree links missing:\n%s", files)
	}
	if strings.Contains(body, "note.txt") || strings.Contains(body, "nope.md") || strings.Contains(body, "Hidden") {
		t.Fatalf("homepage listed a non-markdown or hidden file:\n%s", body)
	}

	if code := userOpen(t, s, ts.URL, alpha); code != http.StatusOK {
		t.Fatalf("open alpha again: %d", code)
	}
	ts2 := startTestServer(t, &Server{CacheDir: cache})
	recent, _ = splitHome(t, getBody(t, ts2.URL+"/"))
	if i, j := strings.Index(recent, "Alpha title"), strings.Index(recent, "Beta title"); i < 0 || j < 0 || i > j {
		t.Fatalf("persisted recent order alpha then beta, got indexes %d %d\n%s", i, j, recent)
	}
}

func TestHome_IsReadOnlyAndLoopback(t *testing.T) {
	dir := t.TempDir()
	s := &Server{CacheDir: filepath.Join(dir, "cache"), Roots: []string{dir}}
	handler := s.Handler()

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "evil.example"
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("foreign host status %d, want 403", w.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "127.0.0.1:18742"
	req.Header.Set("Origin", "null")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("origin null status %d, want 403", w.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/", nil)
	req.Host = "127.0.0.1:18742"
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST / status %d, want 405", w.Code)
	}
	if _, err := os.Stat(filepath.Join(dir, "cache", "mru.json")); err == nil {
		t.Fatal("POST / wrote the recent list")
	}

	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "127.0.0.1:18742"
	req.Header.Set("Sec-Fetch-Site", "none")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("loopback GET / status %d, want 200", w.Code)
	}
	if strings.Contains(w.Body.String(), "<form") || strings.Contains(w.Body.String(), ChromeTaskTogglePath) {
		t.Fatalf("homepage offers a write:\n%s", w.Body.String())
	}
}

func getBody(t *testing.T, u string) string {
	t.Helper()
	resp, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s status %d: %s", u, resp.StatusCode, body)
	}
	return string(body)
}

func splitHome(t *testing.T, body string) (recent, files string) {
	t.Helper()
	const recentMark = `id="recent"`
	const filesMark = `id="files"`
	ri := strings.Index(body, recentMark)
	fi := strings.Index(body, filesMark)
	if ri < 0 || fi < 0 || ri > fi {
		t.Fatalf("homepage missing recent and files sections:\n%s", body)
	}
	return body[ri:fi], body[fi:]
}

// A document deleted since it was viewed, and a folder with no Markdown
// left in it, are not listed: each would be a row that leads nowhere.
func TestHome_DropsDeletedDocumentsAndEmptyFolders(t *testing.T) {
	dir := t.TempDir()
	kept := filepath.Join(dir, "kept")
	gone := filepath.Join(dir, "gone")
	for _, d := range []string{kept, gone} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	keptDoc := filepath.Join(kept, "stays.md")
	goneDoc := filepath.Join(gone, "leaves.md")
	if err := os.WriteFile(keptDoc, []byte("# Stays here\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(goneDoc, []byte("# Leaves soon\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Server{CacheDir: filepath.Join(dir, "cache")}
	ts := startTestServer(t, s)
	if code := userOpen(t, s, ts.URL, keptDoc); code != http.StatusOK {
		t.Fatalf("open kept: %d", code)
	}
	if code := userOpen(t, s, ts.URL, goneDoc); code != http.StatusOK {
		t.Fatalf("open gone: %d", code)
	}
	if body := getBody(t, ts.URL+"/"); !strings.Contains(body, "Leaves soon") || !strings.Contains(body, homePath(gone)) {
		t.Fatalf("homepage does not list a viewed document and its folder:\n%s", body)
	}

	if err := os.Remove(goneDoc); err != nil {
		t.Fatal(err)
	}
	body := getBody(t, ts.URL+"/")
	if strings.Contains(body, "Leaves soon") || strings.Contains(body, "leaves.md") {
		t.Fatalf("homepage lists a deleted document:\n%s", body)
	}
	if strings.Contains(body, html.EscapeString(homePath(gone))+"<") {
		t.Fatalf("homepage lists a folder with no Markdown left:\n%s", body)
	}
	if !strings.Contains(body, "Stays here") || !strings.Contains(body, pathURL(keptDoc)) {
		t.Fatalf("homepage lost the document that is still there:\n%s", body)
	}
}

// Paths under the home folder are shown the way a shell shows them.
func TestHomePath(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skip("no home folder")
	}
	sep := string(filepath.Separator)
	for in, want := range map[string]string{
		home:                                  "~",
		filepath.Join(home, "docs", "a.md"):   "~" + sep + filepath.Join("docs", "a.md"),
		home + "-other" + sep + "a.md":        home + "-other" + sep + "a.md",
		filepath.Join(sep+"tmp", "x", "a.md"): filepath.Join(sep+"tmp", "x", "a.md"),
	} {
		if got := homePath(in); got != want {
			t.Errorf("homePath(%q) = %q, want %q", in, got, want)
		}
	}
}
