// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package viewer

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// A folder grant needs a secret this process minted at startup and shared
// only with the browser or T3 client it launched. The secret is a file of
// mode 0600 in the cache directory, so vellum view (another process) can
// put it on the URL it opens, and the T3 discovery file can put it on the
// plugin URL T3 dials. Fetch metadata stays necessary on the view listener
// — it is what a top-level navigation looks like — but it is not sufficient:
// any local HTTP client can send it.
const (
	// openQueryKey is the URL query that carries the secret. The viewer
	// redirects it away after checking, so it does not stay in the bar,
	// in a copied link, or in a subresource's Referer.
	openQueryKey = "open"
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
	var buf [openTokenBytes]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	token := hex.EncodeToString(buf[:])
	root, err := s.cacheRoot()
	if err != nil {
		return "", err
	}
	if err := writeCredentialFile(filepath.Join(root, openTokenFile), []byte(token+"\n")); err != nil {
		return "", err
	}
	s.openToken = token
	return token, nil
}

// Publish private contents without following or inheriting permissions
// from an existing file at path.
func writeCredentialFile(path string, data []byte) error {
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

// authorizedViewURL is the URL the T3 listener opens in the system browser.
func (s *Server) authorizedViewURL(absPath string) string {
	u := ViewURL(s.Origin(), absPath)
	token, err := s.ensureOpenToken()
	if err != nil || token == "" {
		return u
	}
	return u + "?" + openQueryKey + "=" + url.QueryEscape(token)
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
// query, without the secret.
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
