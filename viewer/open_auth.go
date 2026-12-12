// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package viewer

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// vellum view uses the mode-0600 launch secret to request an open code.
// A browser navigation needs a code or the session cookie as well as the
// expected Fetch Metadata headers. T3 uses a separate socket credential.
const (
	// Only a document-bound exchange code travels on the opener's command
	// line. The viewer exchanges it once and redirects it out of the URL.
	openQueryKey     = "open"
	openPreparePath  = ChromePrefix + "open"
	openCodeLifetime = 10 * time.Second
	maxOpenCodes     = 128
	// openCookieName is the session cookie set by that redirect. A later
	// typed URL or bookmark in that tab sends it. A page's own link does
	// not count as an open (see openedByUser).
	openCookieName = "vellum_open"
	// openTokenFile is the secret's name in the cache directory.
	openTokenFile = "open-token"
	// openTokenBytes is the secret's length before hex encoding.
	openTokenBytes = 32
)

// ensureOpenToken returns the process's open secret, generating it on
// the first call and writing it where vellum view can read it. Later
// calls return the same value even if the file changes.
func (s *Server) ensureOpenToken() (string, error) {
	s.openMu.Lock()
	defer s.openMu.Unlock()
	if s.openToken != "" {
		return s.openToken, nil
	}
	token := newOpenToken()
	root, err := s.cacheRoot()
	if err != nil {
		return "", err
	}
	if err := writeCredentialFile(filepath.Join(root, openTokenFile), []byte(token+"\n"), &s.openTokenFileInfo); err != nil {
		return "", err
	}
	s.openToken = token
	return token, nil
}

func newOpenToken() string {
	var buf [openTokenBytes]byte
	rand.Read(buf[:])
	return hex.EncodeToString(buf[:])
}

// Publish private contents without following or inheriting permissions
// from an existing file at path. Save the inode before writing so the
// serving guard also recognizes a hard link or a moved credential file.
// The caller holds openMu while publishing the file and its identity.
func writeCredentialFile(path string, data []byte, identity *os.FileInfo) error {
	dir := filepath.Dir(path)
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("credential directory %q is writable by other users", dir)
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	info, err = f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	*identity = info
	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

// readOpenToken reads the secret a running viewer wrote. cacheDir is the
// viewer's cache (empty for the default). vellum view and the viewer are
// different processes, so the file is the hand-off.
func readOpenToken(cacheDir string) (string, error) {
	root, err := resolveCacheDir(cacheDir)
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(filepath.Join(root, openTokenFile))
	if err != nil {
		return "", fmt.Errorf("reading the view server's open token: %w", err)
	}
	token := strings.TrimSpace(string(b))
	if decoded, err := hex.DecodeString(token); err != nil || len(decoded) != openTokenBytes {
		return "", fmt.Errorf("view server open token is unusable")
	}
	return token, nil
}

type browserOpenCode struct {
	path    string
	expires time.Time
}

// issueOpenCode is called by the authenticated CLI route and by local
// activation on the authenticated T3 socket.
func (s *Server) issueOpenCode(absPath string) (string, error) {
	s.openMu.Lock()
	defer s.openMu.Unlock()
	now := s.now()
	for code, pending := range s.openCodes {
		if !now.Before(pending.expires) {
			delete(s.openCodes, code)
		}
	}
	if len(s.openCodes) >= maxOpenCodes {
		return "", fmt.Errorf("too many pending browser opens")
	}
	if s.openCodes == nil {
		s.openCodes = make(map[string]browserOpenCode)
	}
	code := newOpenToken()
	s.openCodes[code] = browserOpenCode{path: absPath, expires: now.Add(openCodeLifetime)}
	return code, nil
}

func (s *Server) redeemOpenCode(absPath, code string) bool {
	s.openMu.Lock()
	defer s.openMu.Unlock()
	pending, ok := s.openCodes[code]
	if !ok || pending.path != absPath {
		return false
	}
	delete(s.openCodes, code)
	return s.now().Before(pending.expires)
}

func (s *Server) handlePrepareOpen(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !s.openTokenMatches(bearer) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	path, err := queryAbsPath(r)
	if err != nil || !isMarkdownPath(path) {
		http.Error(w, "expected an absolute Markdown path", http.StatusBadRequest)
		return
	}
	if !s.openablePath(path) {
		servedStatus(w, r, errOutsideRoots)
		return
	}
	code, err := s.issueOpenCode(path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, code)
}

// requestOpenCode sends the launch secret only to the local listener.
// It never follows a redirect or passes the secret to the platform opener.
func requestOpenCode(ctx context.Context, origin, absPath, token string) (string, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "http" || u.User != nil ||
		(!strings.EqualFold(u.Hostname(), "localhost") && !net.ParseIP(u.Hostname()).IsLoopback()) {
		return "", fmt.Errorf("browser opens require a loopback HTTP origin")
	}
	u.Path = openPreparePath
	u.RawQuery = url.Values{"path": {absPath}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	client := &http.Client{
		Timeout:       2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("view server did not authorize the browser open: %s", resp.Status)
	}
	code, err := io.ReadAll(io.LimitReader(resp.Body, 2*openTokenBytes+1))
	if err != nil {
		return "", err
	}
	if decoded, err := hex.DecodeString(string(code)); err != nil || len(decoded) != openTokenBytes {
		return "", fmt.Errorf("view server returned an unusable browser open code")
	}
	return string(code), nil
}

// openTokenMatches reports whether got is the process's secret. The
// comparison of an equal-length value does not stop at the first
// differing byte. A different length is not the secret; the length
// itself is fixed.
func (s *Server) openTokenMatches(got string) bool {
	if got == "" {
		return false
	}
	token, err := s.ensureOpenToken()
	if err != nil || len(got) != len(token) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(token)) == 1
}

func openCookieValue(r *http.Request) string {
	c, err := r.Cookie(openCookieName)
	if err != nil {
		return ""
	}
	return c.Value
}

func (s *Server) setOpenCookie(w http.ResponseWriter) {
	token, err := s.ensureOpenToken()
	if err != nil {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     openCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
}

// stripOpenQuery is the redirect target: the same path and any other
// query, without the exchange code.
func stripOpenQuery(u *url.URL) string {
	q := u.Query()
	q.Del(openQueryKey)
	loc := u.EscapedPath()
	if loc == "" {
		loc = "/"
	}
	if enc := q.Encode(); enc != "" {
		loc += "?" + enc
	}
	return loc
}
