// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

//go:build windows

package viewer

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/marcelocantos/vellum/convert"
)

// holdOpen keeps path open the way http.ServeFile does. os.Open shares
// read and write but not delete, so os.Rename (MoveFileEx with
// MOVEFILE_REPLACE_EXISTING) cannot replace the file.
func holdOpen(t *testing.T, path string) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
}

func TestPDFRenameServesFreshBytesWhenDestOpen(t *testing.T) {
	dir := t.TempDir()
	md := filepath.Join(dir, "report.md")
	if err := os.WriteFile(md, []byte("# Report\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cacheDir := filepath.Join(dir, "cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cachePath := filepath.Join(cacheDir, cacheName(md, ".pdf"))
	old := fakePDF('A')
	fresh := fakePDF('B')
	if err := os.WriteFile(cachePath, old, 0o644); err != nil {
		t.Fatal(err)
	}
	holdOpen(t, cachePath)

	s := &Server{
		CacheDir: cacheDir,
		Roots:    []string{dir},
		ConvertPDF: func(_ context.Context, _, out string) error {
			return os.WriteFile(out, fresh, 0o644)
		},
	}
	ts := startTestServer(t, s)
	resp, err := http.Get(ts.URL + ChromePDFPath + "?path=" + url.QueryEscape(md))
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	if !bytes.Equal(body, fresh) {
		t.Fatalf("served %d bytes, want the new PDF", len(body))
	}
	got, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, old) {
		t.Fatalf("open cache file changed (%d bytes)", len(got))
	}
	noTempsLeft(t, cacheDir)
}

// noTempsLeft fails when a ".tmp" remains in dir. A request that served
// its finished temp has read it, so the temp is not left for pruneCache.
func noTempsLeft(t *testing.T, dir string) {
	t.Helper()
	dents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range dents {
		if strings.HasSuffix(d.Name(), ".tmp") {
			t.Fatalf("served temp left behind: %s", d.Name())
		}
	}
}

func TestCLIRenderOpensTempWhenDestOpen(t *testing.T) {
	dir := t.TempDir()
	md := filepath.Join(dir, "report.md")
	if err := os.WriteFile(md, []byte("# Report\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	abs, err := filepath.Abs(md)
	if err != nil {
		t.Fatal(err)
	}
	cacheDir := filepath.Join(dir, "cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cachePath := filepath.Join(cacheDir, cacheName(abs, ".pdf"))
	old := fakePDF('A')
	fresh := fakePDF('B')
	if err := os.WriteFile(cachePath, old, 0o644); err != nil {
		t.Fatal(err)
	}
	holdOpen(t, cachePath)

	var opened string
	got, err := View(context.Background(), abs, &ViewOptions{
		Format:   FormatPDF,
		CacheDir: cacheDir,
		Open: func(p string) error {
			opened = p
			return nil
		},
		Convert: func(_ context.Context, _, out string) error {
			return os.WriteFile(out, fresh, 0o644)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got != opened {
		t.Fatalf("View returned %s, Open saw %s", got, opened)
	}
	body, err := os.ReadFile(opened)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(body, fresh) {
		t.Fatalf("opened %d bytes, want the new PDF", len(body))
	}
	cached, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(cached, old) {
		t.Fatalf("open cache file changed (%d bytes)", len(cached))
	}
}

func TestMarkdownReadServesTempWhenDestOpen(t *testing.T) {
	dir := t.TempDir()
	md := filepath.Join(dir, "doc.md")
	if err := os.WriteFile(md, []byte("# Doc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cacheDir := filepath.Join(dir, "cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cachePath := filepath.Join(cacheDir, cacheName(md, ".html"))
	if err := os.WriteFile(cachePath, []byte("<p>old</p>"), 0o644); err != nil {
		t.Fatal(err)
	}
	holdOpen(t, cachePath)

	const fresh = "<p>fresh</p>"
	s := &Server{
		CacheDir: cacheDir,
		Roots:    []string{dir},
		RenderFile: func(context.Context, string, *convert.Options) (string, []string, error) {
			return fresh, nil, nil
		},
	}
	shell, _, err := s.cachedHTML(context.Background(), md)
	if err != nil {
		t.Fatal(err)
	}
	if string(shell) != fresh {
		t.Fatalf("served %q, want the new HTML", shell)
	}
	got, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "<p>old</p>" {
		t.Fatalf("open cache file changed to %q", got)
	}
	noTempsLeft(t, cacheDir)
}
