// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package viewer

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestAction_PDFDownload(t *testing.T) {
	dir := t.TempDir()
	md := filepath.Join(dir, "report.md")
	if err := os.WriteFile(md, []byte("# Report\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var converted []string
	s := &Server{
		CacheDir: filepath.Join(dir, "cache"), Roots: []string{dir},
		ConvertPDF: func(ctx context.Context, in, out string) error {
			converted = append(converted, in)
			return os.WriteFile(out, []byte("%PDF-1.4 fake"), 0o644)
		},
	}
	ts := startTestServer(t, s)

	u := ts.URL + ChromePDFPath + "?path=" + url.QueryEscape(md)
	resp, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	if got := resp.Header.Get("Content-Type"); !strings.Contains(got, "application/pdf") {
		t.Errorf("Content-Type %q", got)
	}
	if disp := resp.Header.Get("Content-Disposition"); !strings.Contains(disp, "report.pdf") {
		t.Errorf("Content-Disposition %q", disp)
	}
	if !strings.HasPrefix(string(body), "%PDF-1.4") {
		t.Errorf("body %q", body)
	}
	if len(converted) != 1 || converted[0] != md {
		t.Errorf("ConvertPDF got %v", converted)
	}

	for _, tc := range []struct {
		method, requestRange string
		status, length       int
		contentRange, body   string
	}{
		{http.MethodGet, "", http.StatusOK, len(body), "", string(body)},
		{http.MethodHead, "", http.StatusOK, len(body), "", ""},
		{http.MethodGet, "bytes=0-7", http.StatusPartialContent, 8, fmt.Sprintf("bytes 0-7/%d", len(body)), "%PDF-1.4"},
	} {
		req, err := http.NewRequest(tc.method, u, nil)
		if err != nil {
			t.Fatal(err)
		}
		if tc.requestRange != "" {
			req.Header.Set("Range", tc.requestRange)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != tc.status || resp.ContentLength != int64(tc.length) || resp.Header.Get("Content-Range") != tc.contentRange || string(data) != tc.body {
			t.Errorf("%s %q: status %d, length %d, range %q, body %q", tc.method, tc.requestRange, resp.StatusCode, resp.ContentLength, resp.Header.Get("Content-Range"), data)
		}
	}
	if len(converted) != 1 {
		t.Fatalf("expected cache hit, ConvertPDF calls=%d", len(converted))
	}
}

type beforePDFBody struct {
	*httptest.ResponseRecorder
	before func()
}

func (w beforePDFBody) WriteHeader(code int) {
	w.before()
	w.ResponseRecorder.WriteHeader(code)
}

func TestPDFResponseKeepsOpenFileDuringPublish(t *testing.T) {
	dir := t.TempDir()
	md := filepath.Join(dir, "report.md")
	if err := os.WriteFile(md, []byte("# First\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	first, second := fakePDF('A'), fakePDF('B')
	cacheDir := filepath.Join(dir, "cache")
	cachePath := filepath.Join(cacheDir, cacheName(md, ".pdf"))
	s := &Server{
		CacheDir: cacheDir, Roots: []string{dir},
		ConvertPDF: func(_ context.Context, in, out string) error {
			src, err := os.ReadFile(in)
			if err != nil {
				return err
			}
			if string(src) == "# First\n" {
				return os.WriteFile(out, first, 0o644)
			}
			return os.WriteFile(out, second, 0o644)
		},
	}
	ts := startTestServer(t, s)
	path := ChromePDFPath + "?path=" + url.QueryEscape(md)
	w := beforePDFBody{ResponseRecorder: httptest.NewRecorder(), before: func() {
		// Force a miss while the first response has its handle open and
		// before it reads the body. The first response cannot release any
		// locks until this callback returns.
		if err := os.WriteFile(md, []byte("# Second version\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		client := http.Client{Timeout: 5 * time.Second}
		resp, err := client.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK || !bytes.Equal(got, second) {
			t.Fatalf("second response: status %d, body %q, error %v", resp.StatusCode, got, err)
		}
		wantCached := second
		if runtime.GOOS == "windows" {
			// Windows declines the replacement while the first file is open.
			wantCached = first
		}
		if got, err := os.ReadFile(cachePath); err != nil || !bytes.Equal(got, wantCached) {
			t.Fatalf("cache during first response: %q, error %v", got, err)
		}
	}}
	s.handlePDF(w, httptest.NewRequest(http.MethodGet, path, nil))
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), first) {
		t.Fatalf("first response: status %d, body %q", w.Code, w.Body.Bytes())
	}
}

// TestAction_PDFFromAnEarlierViewerIsRerendered: every viewer up to
// 🎯T68 stamped its cache "v5", and those viewers let a Mermaid diagram
// draw an image file from anywhere on disk into the PDF (and, before
// 🎯T66, let the engine read what the HTML named). A PDF they cached is
// keyed by the document's mtime and size only, so after an upgrade the
// same unchanged document would keep getting the old PDF for up to
// CacheMaxAge. It must be rendered again.
func TestAction_PDFFromAnEarlierViewerIsRerendered(t *testing.T) {
	dir := t.TempDir()
	md := filepath.Join(dir, "report.md")
	if err := os.WriteFile(md, []byte("# Report\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(md)
	if err != nil {
		t.Fatal(err)
	}
	cacheDir := filepath.Join(dir, "cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cached := filepath.Join(cacheDir, cacheName(md, ".pdf"))
	if err := os.WriteFile(cached, []byte("%PDF-1.4 drawn by an earlier viewer"), 0o644); err != nil {
		t.Fatal(err)
	}
	stamp := strconv.FormatInt(info.ModTime().UnixNano(), 10) + " " + strconv.FormatInt(info.Size(), 10) + " v5\n"
	if err := os.WriteFile(stampPath(cached), []byte(stamp), 0o644); err != nil {
		t.Fatal(err)
	}
	converted := 0
	s := &Server{
		CacheDir: cacheDir, Roots: []string{dir},
		ConvertPDF: func(ctx context.Context, in, out string) error {
			converted++
			return os.WriteFile(out, []byte("%PDF-1.4 fresh"), 0o644)
		},
	}
	ts := startTestServer(t, s)
	resp, err := http.Get(ts.URL + ChromePDFPath + "?path=" + url.QueryEscape(md))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	if converted != 1 || string(body) != "%PDF-1.4 fresh" {
		t.Fatalf("served %q with %d render(s); want the earlier viewer's PDF rendered again", body, converted)
	}
}

func TestAction_ClipboardPOST(t *testing.T) {
	dir := t.TempDir()
	md := filepath.Join(dir, "doc.md")
	if err := os.WriteFile(md, []byte("# Doc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var got string
	s := &Server{
		CacheDir: filepath.Join(dir, "cache"), Roots: []string{dir},
		RenderFile: stubHTML,
		WriteClipboard: func(html string) error {
			got = html
			return nil
		},
	}
	ts := startTestServer(t, s)

	resp, err := http.Post(ts.URL+ChromeClipboardPath+"?path="+url.QueryEscape(md), "text/plain", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	if !strings.Contains(got, "cache test body") {
		t.Fatalf("clipboard HTML missing convert body:\n%s", got)
	}
	if strings.Contains(got, "vellum-toolbar") || strings.Contains(got, "data-vellum=") {
		t.Fatalf("clipboard must be chrome-free:\n%s", got)
	}
}

func TestAction_ClipboardRejectsGET(t *testing.T) {
	s := &Server{CacheDir: t.TempDir()}
	ts := startTestServer(t, s)
	resp, err := http.Get(ts.URL + ChromeClipboardPath + "?path=/tmp/x.md")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("status %d, want 405", resp.StatusCode)
	}
}

func TestAction_RevealPOST(t *testing.T) {
	dir := t.TempDir()
	md := filepath.Join(dir, "doc.md")
	if err := os.WriteFile(md, []byte("# Doc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var revealed string
	s := &Server{
		CacheDir: filepath.Join(dir, "cache"), Roots: []string{dir},
		Reveal: func(p string) error {
			revealed = p
			return nil
		},
	}
	ts := startTestServer(t, s)

	resp, err := http.Post(ts.URL+ChromeRevealPath+"?path="+url.QueryEscape(md), "text/plain", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if revealed != md {
		t.Fatalf("revealed %q, want %q", revealed, md)
	}
}

func TestAction_RevealRejectsGET(t *testing.T) {
	s := &Server{CacheDir: t.TempDir()}
	ts := startTestServer(t, s)
	resp, err := http.Get(ts.URL + ChromeRevealPath + "?path=/tmp/x.md")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("status %d, want 405", resp.StatusCode)
	}
}

func TestAction_MissingPath(t *testing.T) {
	s := &Server{CacheDir: t.TempDir()}
	ts := startTestServer(t, s)
	resp, err := http.Get(ts.URL + ChromePDFPath)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status %d, want 400", resp.StatusCode)
	}
}

func TestAction_Favicon(t *testing.T) {
	s := &Server{CacheDir: t.TempDir()}
	ts := startTestServer(t, s)
	for _, path := range []string{ChromeFaviconPath, FaviconICOPath} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s status %d", path, resp.StatusCode)
		}
		if got := resp.Header.Get("Content-Type"); !strings.Contains(got, "image/svg+xml") {
			t.Fatalf("%s Content-Type %q", path, got)
		}
		if !strings.Contains(string(body), `viewBox="0 0 32 32"`) || !strings.Contains(string(body), "vellum-mark-left") {
			t.Fatalf("%s missing mark:\n%s", path, body)
		}
	}
}

func TestAction_ReservedPrefixNotFilesystem(t *testing.T) {
	s := &Server{CacheDir: t.TempDir()}
	ts := startTestServer(t, s)
	resp, err := http.Get(ts.URL + "/_vellum/nope")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status %d, want 404", resp.StatusCode)
	}
}

func TestDownloadName(t *testing.T) {
	if got := downloadName("/Users/me/My Report.md", ".pdf"); got != "My Report.pdf" {
		t.Errorf("got %q", got)
	}
	if got := downloadName(`/tmp/weird"name.md`, ".pdf"); strings.Contains(got, `"`) {
		t.Errorf("quote survived: %q", got)
	}
}
