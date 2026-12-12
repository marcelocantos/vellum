// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package viewer

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestGrant_ForgedFetchMetadataDoesNotAddARoot is 🎯T118. Fetch metadata
// is caller-controlled on raw HTTP. A client that sends the headers of a
// top-level navigation, and nothing the viewer handed to a browser it
// launched, must leave the served-folder list unchanged.
func TestGrant_ForgedFetchMetadataDoesNotAddARoot(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	doc := filepath.Join(dir, "secret.md")
	if err := os.WriteFile(doc, []byte("# Secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Server{CacheDir: filepath.Join(dir, "cache")}
	ts := startTestServer(t, s)

	req := openNavigation(t, ViewURL(ts.URL, doc))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("forged navigation: status %d, want 403: %.200s", resp.StatusCode, body)
	}
	if err := s.checkServed(doc); err == nil {
		t.Fatal("forged fetch metadata added a served root")
	}
	if _, err := os.Stat(filepath.Join(s.CacheDir, rootsFileName)); err == nil {
		t.Fatal("forged fetch metadata wrote roots.json")
	}
}

// TestGrant_OpenCodeAuthorizesAndLeavesTheBar is the open vellum view
// makes. The code is redeemed, the folder is granted, the response sets
// an HttpOnly SameSite=Strict cookie and redirects to the URL without the
// secret. A later top-level navigation that sends the cookie grants another
// folder. The same cookie on a page's own request does not.
func TestGrant_OpenCodeAuthorizesAndLeavesTheBar(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	doc := filepath.Join(dir, "note.md")
	if err := os.WriteFile(doc, []byte("# Note\n\nHello token.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Server{CacheDir: filepath.Join(dir, "cache")}
	ts := startTestServer(t, s)
	token, err := s.ensureOpenToken()
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(s.CacheDir, openTokenFile))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("open token mode %v, want 0600", info.Mode().Perm())
	}

	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	launch := prepareTestOpen(t, s, ts.URL, doc)
	req := openNavigation(t, launch)
	resp, err := noFollow.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("authorized open: status %d, want 302", resp.StatusCode)
	}
	if resp.Header.Get("Referrer-Policy") != "no-referrer" ||
		resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("launch redirect exposes the credential to referrers or caches")
	}
	loc := resp.Header.Get("Location")
	if strings.Contains(loc, openQueryKey+"=") || loc != pathURL(doc) {
		t.Fatalf("redirect Location %q, want %s without the secret", loc, pathURL(doc))
	}
	rawCookie := resp.Header.Get("Set-Cookie")
	if !strings.Contains(rawCookie, openCookieName+"="+token) || !strings.Contains(rawCookie, "HttpOnly") || !strings.Contains(rawCookie, "SameSite=Strict") {
		t.Fatal("missing launch cookie or its required attributes")
	}
	if err := s.checkServed(doc); err != nil {
		t.Fatal("authorized open did not grant the folder")
	}
	replay, err := noFollow.Do(openNavigation(t, launch))
	if err != nil {
		t.Fatal(err)
	}
	replay.Body.Close()
	if replay.StatusCode != http.StatusForbidden || len(replay.Cookies()) != 0 {
		t.Fatal("a spent open code did not receive a refusal")
	}
	if replay.Header.Get("Referrer-Policy") != "no-referrer" ||
		replay.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("a refused launch URL is missing referrer or cache protection")
	}
	page, err := http.Get(ts.URL + pathURL(doc))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(page.Body)
	page.Body.Close()
	if page.StatusCode != http.StatusOK || strings.Contains(string(body), token) {
		t.Fatalf("page after the redirect: status %d, secret leaked: %v", page.StatusCode, strings.Contains(string(body), token))
	}

	// An unspent code requires a top-level navigation.
	other, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bare := filepath.Join(other, "bare.md")
	if err := os.WriteFile(bare, []byte("# Bare\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bareReq, err := http.NewRequest(http.MethodGet, prepareTestOpen(t, s, ts.URL, bare), nil)
	if err != nil {
		t.Fatal(err)
	}
	bareResp, err := http.DefaultClient.Do(bareReq)
	if err != nil {
		t.Fatal(err)
	}
	bareResp.Body.Close()
	if bareResp.StatusCode != http.StatusForbidden {
		t.Fatalf("secret without navigation: status %d, want 403", bareResp.StatusCode)
	}
	if bareResp.Header.Get("Referrer-Policy") != "no-referrer" ||
		bareResp.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("a refused non-navigation is missing referrer or cache protection")
	}
	if err := s.checkServed(bare); err == nil {
		t.Fatal("secret without navigation added a root")
	}

	// A later typed URL sends the cookie and grants.
	fresh, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	next := filepath.Join(fresh, "next.md")
	if err := os.WriteFile(next, []byte("# Next\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	nextReq, err := http.NewRequest(http.MethodGet, ts.URL+pathURL(next), nil)
	if err != nil {
		t.Fatal(err)
	}
	nextReq.Header.Set(secFetchSiteHeader, secFetchSiteNone)
	nextReq.Header.Set(secFetchModeHeader, secFetchModeNavigate)
	nextReq.Header.Set(secFetchDestHeader, secFetchDestDocument)
	nextReq.AddCookie(resp.Cookies()[0])
	nextResp, err := http.DefaultClient.Do(nextReq)
	if err != nil {
		t.Fatal(err)
	}
	nextResp.Body.Close()
	if nextResp.StatusCode != http.StatusOK {
		t.Fatalf("typed URL with the cookie: status %d, want 200", nextResp.StatusCode)
	}
	if err := s.checkServed(next); err != nil {
		t.Fatal("cookie did not grant the folder")
	}

	// A page's own request carries the cookie and still does not grant.
	linkedDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(linkedDir, "linked.md")
	if err := os.WriteFile(linked, []byte("# Linked\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	linkReq, err := http.NewRequest(http.MethodGet, ts.URL+pathURL(linked), nil)
	if err != nil {
		t.Fatal(err)
	}
	linkReq.Header.Set(secFetchSiteHeader, secFetchSiteSameOrigin)
	linkReq.Header.Set(secFetchModeHeader, "cors")
	linkReq.Header.Set(secFetchDestHeader, "empty")
	linkReq.AddCookie(resp.Cookies()[0])
	linkResp, err := http.DefaultClient.Do(linkReq)
	if err != nil {
		t.Fatal(err)
	}
	linkResp.Body.Close()
	if linkResp.StatusCode != http.StatusForbidden {
		t.Fatalf("page request with the cookie: status %d, want 403", linkResp.StatusCode)
	}
	if err := s.checkServed(linked); err == nil {
		t.Fatal("a page request with the cookie added a root")
	}
}

func TestGrant_RestartReplacesLaunchToken(t *testing.T) {
	root := t.TempDir()
	first := &Server{CacheDir: root}
	old, err := first.ensureOpenToken()
	if err != nil {
		t.Fatal(err)
	}
	second := &Server{CacheDir: root}
	ts := startTestServer(t, second)
	stored, err := readOpenToken(root)
	if err != nil {
		t.Fatal(err)
	}
	if stored == old {
		t.Fatal("restarted viewer published its previous credential")
	}
	requireBrowserCredentialRefused(t, second, ts.URL, old)
}

func TestGrant_T3CredentialDoesNotAuthorizeBrowser(t *testing.T) {
	s := &Server{}
	ts := startTestServer(t, s)
	t3Credential := strings.TrimPrefix(s.t3EndpointPath(), T3PluginPath+"/")
	requireBrowserCredentialRefused(t, s, ts.URL, t3Credential)
}

func TestGrant_RebindingHostDoesNotAddARoot(t *testing.T) {
	s := &Server{}
	ts := startTestServer(t, s)
	token, err := readOpenToken(s.CacheDir)
	if err != nil {
		t.Fatal(err)
	}
	doc := filepath.Join(t.TempDir(), "rebind.md")
	mustWrite(t, doc, "# Note\n")
	for _, req := range []*http.Request{
		prepareOpenRequest(t, ts.URL, doc, token),
		openNavigation(t, prepareTestOpen(t, s, ts.URL, doc)),
	} {
		req.Host = "foreign.example"
		requireGrantRefused(t, s, doc, req)
	}
}

func requireBrowserCredentialRefused(t *testing.T, s *Server, origin, token string) {
	t.Helper()
	doc := filepath.Join(t.TempDir(), "note.md")
	mustWrite(t, doc, "# Note\n")
	base := ViewURL(origin, doc)
	t.Run("code issuance", func(t *testing.T) {
		requireGrantRefused(t, s, doc, prepareOpenRequest(t, origin, doc, token))
	})
	t.Run("launch URL", func(t *testing.T) {
		requireGrantRefused(t, s, doc, openNavigation(t, base+"?"+openQueryKey+"="+token))
	})
	t.Run("session cookie", func(t *testing.T) {
		req := openNavigation(t, base)
		req.AddCookie(&http.Cookie{Name: openCookieName, Value: token})
		requireGrantRefused(t, s, doc, req)
	})
}

func TestGrant_OpenCodeRequiresBearerAndExpiresForItsDocument(t *testing.T) {
	now := time.Now()
	var expired atomic.Bool
	s := &Server{Now: func() time.Time {
		if expired.Load() {
			return now.Add(openCodeLifetime)
		}
		return now
	}}
	ts := startTestServer(t, s)
	doc := filepath.Join(t.TempDir(), "note.md")
	other := filepath.Join(t.TempDir(), "other.md")
	mustWrite(t, doc, "# Note\n")
	mustWrite(t, other, "# Other\n")
	requireGrantRefused(t, s, doc, prepareOpenRequest(t, ts.URL, doc, ""))
	launch := prepareTestOpen(t, s, ts.URL, doc)
	_, query, _ := strings.Cut(launch, "?")
	requireGrantRefused(t, s, other, openNavigation(t, ViewURL(ts.URL, other)+"?"+query))
	expired.Store(true)
	requireGrantRefused(t, s, doc, openNavigation(t, launch))
}

func prepareOpenRequest(t *testing.T, origin, doc, token string) *http.Request {
	t.Helper()
	q := url.Values{"path": {doc}}.Encode()
	req, err := http.NewRequest(http.MethodPost, origin+openPreparePath+"?"+q, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req
}

func prepareTestOpen(t *testing.T, s *Server, origin, doc string) string {
	t.Helper()
	token, err := s.ensureOpenToken()
	if err != nil {
		t.Fatal(err)
	}
	code, err := requestOpenCode(context.Background(), origin, filepath.Clean(doc), token)
	if err != nil {
		t.Fatal(err)
	}
	return ViewURL(origin, doc) + "?" + openQueryKey + "=" + code
}

func openNavigation(t *testing.T, u string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		t.Fatal("could not build navigation request")
	}
	req.Header.Set(secFetchSiteHeader, secFetchSiteNone)
	req.Header.Set(secFetchModeHeader, secFetchModeNavigate)
	req.Header.Set(secFetchDestHeader, secFetchDestDocument)
	return req
}

func requireGrantRefused(t *testing.T, s *Server, doc string, req *http.Request) {
	t.Helper()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal("navigation failed before receiving a response")
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("navigation: status %d, want 403", resp.StatusCode)
	}
	if s.checkServed(doc) == nil {
		t.Error("navigation added a served root")
	}
	if _, err := os.Stat(filepath.Join(s.CacheDir, rootsFileName)); !os.IsNotExist(err) {
		t.Error("navigation left a roots file")
	}
}
