// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package viewer

import (
	"encoding/json"
	"image/color"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
)

const testRemoteURL = "https://mac.example.ts.net:18749"

type remoteFixture struct {
	remote  *Server
	ts      *httptest.Server
	root    string
	doc     string
	outside string
}

// newRemoteFixture serves one folder with a document, an image, a hidden
// folder, a symlink out of the folder, and a document beside the folder.
func newRemoteFixture(t *testing.T) *remoteFixture {
	t.Helper()
	return newRemoteFixtureWith(t, false)
}

// newRemoteFixtureWith is newRemoteFixture with task write-back on or off.
func newRemoteFixtureWith(t *testing.T, writeback bool) *remoteFixture {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "work")
	for _, d := range []string{root, filepath.Join(root, ".secret"), filepath.Join(base, "private")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f := &remoteFixture{
		root:    root,
		doc:     filepath.Join(root, "ideas.md"),
		outside: filepath.Join(base, "private", "keys.md"),
	}
	for path, body := range map[string]string{
		f.doc:                                    "# Ideas\n\nSee [other](other.md#part).\n\n![pic](pic.png)\n\n- [ ] a task\n",
		filepath.Join(root, "other.md"):          "# Other\n\n## Part\n",
		filepath.Join(root, "list.md"):           "# List\n\n- [ ] one\n- [ ] two\n- [x] three\n- [ ] four\n",
		filepath.Join(root, ".secret", "x.md"):   "# hidden\n",
		filepath.Join(root, "table.csv"):         "a,b\n",
		f.outside:                                "# private\n",
		filepath.Join(base, "private", "id.png"): "not really",
	} {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "pic.png"), pngBytes(t, 3, 2, color.RGBA{0, 0, 255, 255}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(f.outside, filepath.Join(root, "escape.md")); err != nil {
		t.Fatal(err)
	}
	main := &Server{
		CacheDir: filepath.Join(base, "cache"),
		Remote:   &RemoteReader{URL: testRemoteURL, Folders: []string{root}, TaskWriteback: writeback},
	}
	origin, host, err := main.Remote.validate()
	if err != nil {
		t.Fatal(err)
	}
	f.remote = main.newRemoteServer()
	f.ts = httptest.NewServer(f.remote.RemoteHandler(origin, host))
	t.Cleanup(f.ts.Close)
	return f
}

func (f *remoteFixture) do(t *testing.T, method, path string, edit func(*http.Request)) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, f.ts.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if edit != nil {
		edit(req)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

func viewQuery(p string) string { return RemoteViewPath + "?path=" + url.QueryEscape(p) }

func TestRemote_ViewRendersReadOnlyWithRelativeLinks(t *testing.T) {
	f := newRemoteFixture(t)
	resp, body := f.do(t, http.MethodGet, viewQuery(f.doc), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("view: status %d: %s", resp.StatusCode, body)
	}
	if want := "/c/" + t3Token(f.doc); resp.Request.URL.Path != want {
		t.Fatalf("redirected to %s, want %s", resp.Request.URL.Path, want)
	}
	for _, want := range []string{
		`data-readonly`,
		`href="./` + t3Token(filepath.Join(f.root, "other.md")) + `#part"`,
		`./f/` + t3Token(filepath.Join(f.root, "pic.png")),
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %s", want)
		}
	}
	for _, refused := range []string{`class="vellum-btn" data-vellum="edit"`, `data-editor=`, `class="vellum-btn vellum-home"`} {
		if strings.Contains(body, refused) {
			t.Errorf("read-only page has %s", refused)
		}
	}
	resp, _ = f.do(t, http.MethodGet, "/c/f/"+t3Token(filepath.Join(f.root, "pic.png")), nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("image: status %d type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
}

func TestRemote_RefusesEverythingOutsideTheFolders(t *testing.T) {
	f := newRemoteFixture(t)
	for name, p := range map[string]string{
		"outside":      f.outside,
		"dot-dot":      f.root + "/../private/keys.md",
		"symlink out":  filepath.Join(f.root, "escape.md"),
		"hidden below": filepath.Join(f.root, ".secret", "x.md"),
	} {
		resp, body := f.do(t, http.MethodGet, viewQuery(p), nil)
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s: /view status %d, want 403: %.80s", name, resp.StatusCode, body)
		}
		resp, body = f.do(t, http.MethodGet, "/c/"+t3Token(p), nil)
		if resp.StatusCode == http.StatusOK || strings.Contains(body, "private") || strings.Contains(body, "hidden") {
			t.Errorf("%s: /d/ status %d served it", name, resp.StatusCode)
		}
	}
	for name, path := range map[string]string{
		"image outside": "/c/f/" + t3Token(filepath.Join(filepath.Dir(f.outside), "id.png")),
		"not an image":  "/c/f/" + t3Token(filepath.Join(f.root, "table.csv")),
		"not markdown":  viewQuery(filepath.Join(f.root, "table.csv")),
		"relative":      RemoteViewPath + "?path=work/ideas.md",
	} {
		if resp, _ := f.do(t, http.MethodGet, path, nil); resp.StatusCode == http.StatusOK {
			t.Errorf("%s: served", name)
		}
	}
}

func TestRemote_OnlyReadsAndOnlyForItsHost(t *testing.T) {
	f := newRemoteFixture(t)
	page := "/c/" + t3Token(f.doc)
	if resp, _ := f.do(t, http.MethodPost, page, nil); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST: status %d", resp.StatusCode)
	}
	for _, route := range []string{ChromeEditPath, ChromeTaskTogglePath, ChromeClipboardPath, ChromePDFPath, MCPPath, T3PluginPath, "/"} {
		if resp, _ := f.do(t, http.MethodGet, route+"?path="+url.QueryEscape(f.doc), nil); resp.StatusCode == http.StatusOK {
			t.Errorf("%s is served by the remote reader", route)
		}
	}
	if resp, _ := f.do(t, http.MethodGet, page, func(r *http.Request) { r.Host = "mac.example.ts.net:18749" }); resp.StatusCode != http.StatusOK {
		t.Errorf("published host: status %d", resp.StatusCode)
	}
	if resp, _ := f.do(t, http.MethodGet, page, func(r *http.Request) { r.Host = "rebound.example" }); resp.StatusCode != http.StatusForbidden {
		t.Errorf("foreign host: status %d", resp.StatusCode)
	}
	if resp, _ := f.do(t, http.MethodGet, page, func(r *http.Request) {
		r.Host = "mac.example.ts.net:18749"
		r.Header.Set("Origin", "https://evil.example")
	}); resp.StatusCode != http.StatusForbidden {
		t.Errorf("foreign origin: status %d", resp.StatusCode)
	}
	if resp, _ := f.do(t, http.MethodGet, page, func(r *http.Request) {
		r.Header.Set(secFetchSiteHeader, "cross-site")
		r.Header.Set(secFetchModeHeader, "no-cors")
		r.Header.Set(secFetchDestHeader, "image")
	}); resp.StatusCode != http.StatusForbidden {
		t.Errorf("cross-site subresource: status %d", resp.StatusCode)
	}
}

func TestRemote_ConfigRefusesBroadOrBadSettings(t *testing.T) {
	home, _ := os.UserHomeDir()
	toHome := filepath.Join(t.TempDir(), "home-link")
	toRoot := filepath.Join(t.TempDir(), "root-link")
	links := os.Symlink(home, toHome) == nil && os.Symlink(string(filepath.Separator), toRoot) == nil
	for name, rr := range map[string]RemoteReader{
		"no folders":  {URL: testRemoteURL},
		"home":        {URL: testRemoteURL, Folders: []string{home}},
		"filesystem":  {URL: testRemoteURL, Folders: []string{"/"}},
		"relative":    {URL: testRemoteURL, Folders: []string{"work"}},
		"path in url": {URL: testRemoteURL + "/x", Folders: []string{"/srv/docs"}},
		"no scheme":   {URL: "mac.example", Folders: []string{"/srv/docs"}},
	} {
		if strings.HasPrefix(name, "link") && !links {
			continue
		}
		if _, _, err := rr.validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestT3_ProbeRewritesLinksToTheRemoteReader(t *testing.T) {
	s := &Server{Remote: &RemoteReader{URL: testRemoteURL, Folders: []string{t.TempDir()}}}
	ts := httptest.NewServer(s.T3Handler())
	defer ts.Close()
	resp, err := http.Get(ts.URL + T3PluginPath)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var probe t3Probe
	if err := json.NewDecoder(resp.Body).Decode(&probe); err != nil {
		t.Fatal(err)
	}
	if len(probe.Links) != 1 || probe.Links[0].Href != testRemoteURL+"/view?path={url}" || probe.Links[0].Click != "activate" {
		t.Fatalf("links %+v", probe.Links)
	}
}

// TestRemote_NoRequestOnADocumentsBehalf: a document full of references to
// another server makes the reader fetch nothing, and the page's policy
// lets the phone load nothing from there either. A remote image becomes a
// button that opens it only when tapped.
func TestRemote_NoRequestOnADocumentsBehalf(t *testing.T) {
	var hits atomic.Int64
	attacker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = io.WriteString(w, `<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"/>`)
	}))
	defer attacker.Close()
	f := newRemoteFixture(t)
	a := attacker.URL
	doc := filepath.Join(f.root, "tracker.md")
	body := "# Tracker\n\n" +
		"![pixel](" + a + "/pixel.png)\n\n" +
		"![diagram](" + a + "/diagram.svg)\n\n" +
		"[![badge](" + a + "/badge.svg)](" + a + "/project)\n\n" +
		"<img src=\"" + a + "/raw.svg\" alt=\"raw\">\n\n" +
		"<img src=\"//" + strings.TrimPrefix(a, "http://") + "/relproto.png\">\n\n" +
		"<p style=\"background:url(" + a + "/bg.png)\">styled</p>\n\n" +
		"<svg><image href=\"" + a + "/inline.png\"/></svg>\n\n" +
		"[a link](" + a + "/page)\n"
	if err := os.WriteFile(doc, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	resp, page := f.do(t, http.MethodGet, "/c/"+t3Token(doc), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("page: status %d", resp.StatusCode)
	}
	// What chrome.js would ask for on its own: a measurement of each image.
	for _, src := range []string{a + "/diagram.svg", a + "/badge.svg", a + "/raw.svg"} {
		r, _ := f.do(t, http.MethodGet, ChromeSVGFitPath+"?path="+url.QueryEscape(doc)+"&src="+url.QueryEscape(src), nil)
		if r.StatusCode == http.StatusOK {
			t.Errorf("svg-fit is served by the remote reader")
		}
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("the reader made %d requests to a server the document names", n)
	}
	policy := resp.Header.Get(cspHeader)
	for _, want := range []string{"default-src 'none'", "img-src 'self' data:", "font-src 'self' data:", "connect-src 'self'", "style-src 'self' 'unsafe-inline'"} {
		if !strings.Contains(policy, want) {
			t.Errorf("policy %q lacks %q", policy, want)
		}
	}
	for _, refused := range []string{"*", "http:", "https:", "ws:", "wss:", "blob:", "127.0.0.1"} {
		if strings.Contains(policy, refused) {
			t.Errorf("policy %q admits %q", policy, refused)
		}
	}
	host := strings.TrimPrefix(a, "http://")
	if regexp.MustCompile(`(?i)<img\b[^>]*\bsrcs?e?t?\s*=\s*["'][^"']*` + regexp.QuoteMeta(host)).MatchString(page) {
		t.Errorf("an <img> still loads from %s", host)
	}
	if got := strings.Count(page, `class="vellum-remote-img"`); got != 5 {
		t.Errorf("%d remote-image buttons, want 5", got)
	}
	if !strings.Contains(page, `data-remote-src="`+a+`/pixel.png"`) || !strings.Contains(page, "Image from 127.0.0.1: pixel") {
		t.Errorf("the pixel's button does not name the image and its server")
	}
}
