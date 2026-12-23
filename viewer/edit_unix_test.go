// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

// Symlinks need Developer Mode or elevation on Windows, so this lives
// beside the other platform-scoped tests rather than skipping there.

package viewer

import (
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteServed_FollowsSymlinkAndKeepsIt(t *testing.T) {
	dir := t.TempDir()
	md := filepath.Join(dir, "doc.md")
	if err := os.WriteFile(md, []byte("# Target\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.md")
	if err := os.Symlink(md, link); err != nil {
		t.Fatal(err)
	}
	s := &Server{CacheDir: t.TempDir(), Roots: []string{dir}}
	if _, err := s.writeServed(link, []byte("# Via link\n")); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		t.Fatalf("link replaced by a regular file (err %v)", err)
	}
	got, err := os.ReadFile(md)
	if err != nil || string(got) != "# Via link\n" {
		t.Fatalf("target %q (err %v)", got, err)
	}
	if fi, _ := os.Stat(md); fi.Mode().Perm() != 0o640 {
		t.Fatalf("mode %v, want 0640 preserved", fi.Mode().Perm())
	}
}

// A link named x.md that points at x.txt is not opened for editing: the
// editor would show a file it then refuses to save.
func TestEdit_GetRefusesALinkNamedMarkdownThatPointsElsewhere(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "x.txt"), []byte("plain\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "x.txt"), filepath.Join(dir, "x.md")); err != nil {
		t.Fatal(err)
	}
	s := &Server{CacheDir: filepath.Join(dir, "cache"), Roots: []string{dir}}
	ts := startTestServer(t, s)
	u := ts.URL + ChromeEditPath + "?path=" + url.QueryEscape(filepath.Join(dir, "x.md"))
	resp, body := doEdit(t, http.MethodGet, u, "", "", nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("GET through x.md -> x.txt: %d %s", resp.StatusCode, body)
	}
	if strings.Contains(body, "plain") {
		t.Fatalf("the refused response carries the file: %q", body)
	}
}
