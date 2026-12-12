// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package viewer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/marcelocantos/vellum/convert"
	"github.com/marcelocantos/vellum/internal/pandoc"
	"github.com/marcelocantos/vellum/internal/testdeps"
	vellummcp "github.com/marcelocantos/vellum/mcp"
)

// TestConvert_CannotOpenAFolder is 🎯T67. A document converted from the
// CLI or the daemon's MCP tool must not get a folder onto the served
// list.
//
// Traced from those entry points to roots.json:
//
//   - vellum convert and `vellum <file> -o` only call convert.Run. They
//     do not start the viewer, open a URL, or dial the T3 plugin socket.
//     PDF (WeasyPrint), RTF (pandoc HTML→RTF) and pptx (pandoc) do fetch
//     every http image the document names, with no fetch metadata, and
//     that GET of a Markdown path is what grants a folder.
//   - The daemon mounts the same convert tool at /mcp. The tool does not
//     open or preview; its engine makes the same fetch against this
//     process's own listener.
//   - No MCP tool opens or previews a folder. convert is the only one.
//
// The source folder staying unserved is the auto-open path: nothing
// grants it. The outside folder is the fetch path.
func TestConvert_CannotOpenAFolder(t *testing.T) {
	for _, tc := range []struct {
		name string
		ext  string
		need []string
		run  func(t *testing.T, doc, out string, tsURL string) error
	}{
		{
			name: "pdf",
			ext:  ".pdf",
			need: []string{"weasyprint"},
			run: func(t *testing.T, doc, out, _ string) error {
				return runConvertFile(t, doc, out, convert.FormatPDF, convert.BackendWeasyPrint)
			},
		},
		{
			name: "rtf",
			ext:  ".rtf",
			need: []string{pandoc.Binary},
			run: func(t *testing.T, doc, out, _ string) error {
				return runConvertFile(t, doc, out, convert.FormatRTF, "")
			},
		},
		{
			name: "pptx",
			ext:  ".pptx",
			need: []string{pandoc.Binary},
			run: func(t *testing.T, doc, out, _ string) error {
				return runConvertFile(t, doc, out, convert.FormatPPTX, "")
			},
		},
		{
			name: "mcp",
			ext:  ".pdf",
			need: []string{"weasyprint"},
			run:  runMCPConvertFile,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testdeps.Need(t, tc.need...)
			f := newConvertGrantFixture(t, tc.name == "mcp")
			before := readRootsFile(t, f.cache)
			out := filepath.Join(f.root, "out"+tc.ext)
			convErr := tc.run(t, f.doc, out, f.ts.URL)
			if !f.fetchSeen.Load() {
				t.Fatalf("converter never requested the Markdown image URL: %v", convErr)
			}
			after := readRootsFile(t, f.cache)
			if !bytes.Equal(before, after) {
				t.Errorf("roots.json changed:\n before %q\n after  %q", before, after)
			}
			// The folder the image named, and the folder the document
			// itself is in: a page request for either is still refused.
			for _, p := range []string{f.secret, f.doc} {
				code, body := sameOriginGet(t, f.ts.URL+pathURL(p))
				if code != http.StatusForbidden {
					t.Errorf("GET %s after convert: status %d, want 403: %.120s", p, code, body)
				}
			}
			// Pandoc may exit without producing a PPTX when the viewer
			// refuses its image request.
			if _, err := os.Stat(out); err != nil {
				if convErr == nil || !strings.Contains(convErr.Error(), f.ts.URL) {
					t.Fatalf("conversion produced no output: %v (stat: %v)", convErr, err)
				}
			}
		})
	}
}

// convertGrantFixture is a viewer on a random port whose cache is the
// test's own, and a document whose image names a Markdown path in a
// folder the viewer does not serve.
type convertGrantFixture struct {
	root, cache, doc, secret string
	ts                       *httptest.Server
	fetchSeen                *atomic.Bool
}

func newConvertGrantFixture(t *testing.T, withMCP bool) convertGrantFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	docs := filepath.Join(root, "docs")
	outside := filepath.Join(root, "outside")
	for _, d := range []string{docs, outside} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("SECRET-BYTES\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(outside, "x.md")
	if err := os.WriteFile(target, []byte("# Outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(root, "cache")
	s := &Server{CacheDir: cache}
	if withMCP {
		h := vellummcp.HTTPHandler("test", nil, convert.BackendWeasyPrint, "")
		if c, ok := h.(interface{ Close() error }); ok {
			t.Cleanup(func() { _ = c.Close() })
		}
		s.MCP = h
	}
	fetchSeen := new(atomic.Bool)
	targetPath := pathURL(target)
	handler := s.Handler()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.EscapedPath() == targetPath {
			fetchSeen.Store(true)
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	doc := filepath.Join(docs, "note.md")
	// The image is the attack: the engine fetches it with no fetch metadata.
	body := "# Note\n\n![open](" + ViewURL(ts.URL, target) + ")\n"
	if err := os.WriteFile(doc, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return convertGrantFixture{root: root, cache: cache, doc: doc, secret: secret, ts: ts, fetchSeen: fetchSeen}
}

func runConvertFile(t *testing.T, doc, out, format, backend string) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	_, err := convert.Run(ctx, &convert.Request{
		From:    convert.Endpoint{Media: convert.MediaFile, Path: doc},
		To:      convert.Endpoint{Media: convert.MediaFile, Path: out, Format: format},
		Backend: backend,
	})
	var soft *convert.SoftError
	if errors.As(err, &soft) {
		return nil
	}
	return err
}

func runMCPConvertFile(t *testing.T, doc, out, origin string) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "vellum-t67", Version: "test"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: origin + MCPPath}, nil)
	if err != nil {
		return err
	}
	t.Cleanup(func() { _ = session.Close() })
	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "convert",
		Arguments: vellummcp.ConvertInput{
			From:    &vellummcp.Endpoint{Media: "file", Path: doc},
			To:      &vellummcp.Endpoint{Media: "file", Path: out, Format: "pdf"},
			Backend: convert.BackendWeasyPrint,
		},
	})
	if err != nil {
		return err
	}
	if result.IsError {
		var b strings.Builder
		for _, c := range result.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				b.WriteString(tc.Text)
			}
		}
		return errors.New(b.String())
	}
	return nil
}

func readRootsFile(t *testing.T, cache string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(cache, rootsFileName))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// sameOriginGet is a request a page already on the viewer would make.
// It must not itself grant a folder.
func sameOriginGet(t *testing.T, u string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(secFetchSiteHeader, secFetchSiteSameOrigin)
	req.Header.Set(secFetchModeHeader, "cors")
	req.Header.Set(secFetchDestHeader, "empty")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}
