// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package viewer

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/marcelocantos/vellum/convert"
	"github.com/marcelocantos/vellum/embed"
)

// The remote reader lets another device read documents on this machine,
// for example a phone on the same tailnet following a Markdown link in a
// T3 Code chat. It is a third listener, on loopback like the others; a
// reverse proxy the user runs (tailscale serve) publishes it under
// RemoteReader.URL. It differs from the view listener in four ways:
//
//   - It reads and never writes: no editor, no clipboard, no reveal, no
//     PDF, no /mcp, no homepage. Only GET and HEAD, with one exception:
//     when RemoteReader.TaskWriteback is on, POST /_vellum/task-toggle
//     ticks or unticks one checklist item (remoteTaskToggle). Off by
//     default; without it a page keeps ticks in the reader's browser.
//   - It serves only RemoteReader.Folders. No request grants a folder,
//     and the view listener's granted folders do not apply.
//   - Below a folder, nothing whose resolved path has a component that
//     begins with a dot is served (.git, .env, .ssh, .claude ...).
//   - The Host header must be the published URL's host (or loopback, for
//     a check on this machine), so a rebound DNS name cannot reach it.
//   - Nothing makes a request on a document's behalf, from either end.
//     The Mac fetches no URL a document names (no /_vellum/svg-fit, which
//     measures remote SVGs), and the page's policy lets the phone load
//     images, fonts and styles only from the reader itself
//     (remoteDocumentCSP). A remote image becomes a button the reader
//     taps to open it deliberately (remoteImagePlaceholders).
//
// Pages use the embedded page format (t3.go): a document is /c/<token>,
// an image /c/f/<token>, and every URL in a page is relative, so the page
// works under whatever origin the proxy gives it.

// DefaultRemoteAddr is the remote reader's loopback address when the
// configuration names none.
const DefaultRemoteAddr = "127.0.0.1:18749"

// RemoteViewPath takes ?path=<absolute path> and redirects to that
// document's page. It is the address T3 Code's link rewrite uses.
const RemoteViewPath = "/view"

// RemoteReader configures the remote reader.
type RemoteReader struct {
	// URL is where the proxy publishes the listener, such as
	// https://mac.tailnet.ts.net:18749. Its host is the only non-loopback
	// Host accepted.
	URL string
	// Addr is the loopback listen address. Empty means DefaultRemoteAddr.
	Addr string
	// Folders are the only folders served, absolute.
	Folders []string
	// TaskWriteback allows the one write: toggling a checklist marker in
	// a served Markdown file. Everything else stays read-only.
	TaskWriteback bool
}

// remoteImageTypes are the files /f/ serves on the remote reader. SVG is
// served under the lockdown policy, so a navigation to one runs nothing.
var remoteImageTypes = map[string]string{
	".svg": "image/svg+xml",
}

// remoteTargetHref is the T3 link rewrite: {url} is the link's absolute
// path as one URL component.
func (rr *RemoteReader) remoteTargetHref() string {
	return strings.TrimRight(rr.URL, "/") + RemoteViewPath + "?path={url}"
}

// validate checks the configuration before anything listens.
func (rr *RemoteReader) validate() (origin, host string, err error) {
	u, err := url.Parse(strings.TrimSpace(rr.URL))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return "", "", fmt.Errorf("remote reader url %q: want http(s)://host[:port]", rr.URL)
	}
	if u.Path != "" && u.Path != "/" {
		return "", "", fmt.Errorf("remote reader url %q: must have no path", rr.URL)
	}
	if len(rr.Folders) == 0 {
		return "", "", errors.New("remote reader has no folders")
	}
	// Compared resolved, so a symlink to the home folder or to / is
	// refused like the folder itself.
	home, _ := os.UserHomeDir()
	if h, err := filepath.EvalSymlinks(home); err == nil {
		home = h
	}
	for _, f := range rr.Folders {
		clean := filepath.Clean(f)
		if !filepath.IsAbs(clean) {
			return "", "", fmt.Errorf("remote reader folder %q: must be absolute", f)
		}
		if resolved, err := filepath.EvalSymlinks(clean); err == nil {
			clean = resolved
		}
		if filepath.Dir(clean) == clean || clean == filepath.Clean(home) {
			return "", "", fmt.Errorf("remote reader folder %q: must be a folder below the home folder or a filesystem root, not either itself", f)
		}
	}
	return publishedOrigin(u), u.Hostname(), nil
}

// publishedOrigin is u's origin as a browser writes it in an Origin
// header: the port is left out when it is the scheme's default, so a
// configured https://host:443 matches the https://host a browser sends.
func publishedOrigin(u *url.URL) string {
	host := u.Hostname()
	if strings.Contains(host, ":") {
		host = "[" + host + "]" // IPv6 literal
	}
	if port := u.Port(); port != "" && port != defaultPort(u.Scheme) {
		host += ":" + port
	}
	return u.Scheme + "://" + host
}

// defaultPort is the port a URL of scheme uses when it names none.
func defaultPort(scheme string) string {
	if scheme == "https" {
		return "443"
	}
	return "80"
}

// newRemoteServer is the Server the remote listener runs: the same
// rendering settings as s, its own folders, no grants, and read-only pages.
func (s *Server) newRemoteServer() *Server {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		// No randomness, no token: every toggle is refused.
		key = nil
	}
	return &Server{
		csrfKey:         key,
		Log:             s.Log,
		CacheDir:        s.CacheDir,
		Style:           s.Style,
		Backend:         s.Backend,
		MaxBytes:        s.MaxBytes,
		MaxAge:          s.MaxAge,
		Now:             s.Now,
		RenderFile:      s.RenderFile,
		RenderFragments: s.RenderFragments,
		RecognizeRaster: s.RecognizeRaster,
		WatchHeartbeat:  s.WatchHeartbeat,
		Roots:           append([]string(nil), s.Remote.Folders...),
		readOnly:        true,
		noDotted:        true,
		taskWriteback:   s.Remote.TaskWriteback,
		sharedWriteMu:   s.writeLock(),
		// Never read the view listener's persisted grants.
		grantsLoaded: true,
	}
}

// dottedBelow reports whether rel (relative to a served folder) has a
// component that begins with a dot.
func dottedBelow(rel string) bool {
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if strings.HasPrefix(part, ".") && part != "." {
			return true
		}
	}
	return false
}

// RemoteHandler returns the remote listener's handler. origin and host
// come from RemoteReader.URL (validate).
func (s *Server) RemoteHandler(origin, host string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(HealthPath, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "ok\n")
	})
	mux.HandleFunc(RemoteViewPath, s.handleRemoteView)
	mux.HandleFunc(t3DocPrefix, s.handleT3Doc)
	mux.HandleFunc(t3FilePrefix, s.handleRemoteFile)
	mux.HandleFunc(ChromeWatchPath, s.handleWatch)
	mux.HandleFunc(ChromeFragmentPath, s.handleFragment)
	mux.HandleFunc(ChromeFaviconPath, s.handleFavicon)
	mux.Handle(ChromeKaTeXPrefix, http.StripPrefix(ChromeKaTeXPrefix, http.FileServerFS(embed.KaTeX())))
	return routedInCardDirectory(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		toggle := s.taskWriteback && r.Method == http.MethodPost && r.URL.Path == ChromeTaskTogglePath
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !toggle {
			http.Error(w, "this reader is read-only", http.StatusMethodNotAllowed)
			return
		}
		if !remoteRequestAllowed(r, origin, host) {
			if toggle {
				s.logRefusedToggle(r)
			}
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if toggle {
			// The one write. It is its own route, never in the mux above,
			// so nothing else can reach it by accident.
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set(cspHeader, lockdownCSP)
			s.remoteTaskToggle(w, r, origin)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-DNS-Prefetch-Control", "off")
		w.Header().Set(cspHeader, lockdownCSP)
		mux.ServeHTTP(w, r)
	}))
}

// requestHostName splits r.Host into its name and port. The port is ""
// when the header names none.
func requestHostName(r *http.Request) (name, port string) {
	h, p, err := net.SplitHostPort(r.Host)
	if err != nil {
		return strings.Trim(r.Host, "[]"), ""
	}
	return h, p
}

// loopbackHost reports whether name is this machine's own loopback name
// or address, the only Host (besides the published one) the reader answers.
func loopbackHost(name string) bool {
	return strings.EqualFold(name, "localhost") || net.ParseIP(name).IsLoopback()
}

// hostPort is port, or u's scheme's default when port is empty.
func hostPort(port string, u *url.URL) string {
	if port == "" {
		return defaultPort(u.Scheme)
	}
	return port
}

// remoteOriginAllowed: an Origin header is the published origin, or, on a
// loopback Host only, this request's own origin (a check on this machine).
// Every Origin check on the reader goes through here, so the loopback
// condition is written once.
func remoteOriginAllowed(r *http.Request, origin, o string) bool {
	if strings.EqualFold(o, origin) {
		return true
	}
	name, _ := requestHostName(r)
	return loopbackHost(name) && strings.EqualFold(o, requestOrigin(r))
}

// remoteRequestAllowed: Host is the published host and port, or loopback
// (any port: a check on this machine), checked as written; a present
// Origin is allowed by remoteOriginAllowed; and a cross-site request
// passes only as a top-level navigation, as on the view listener.
func remoteRequestAllowed(r *http.Request, origin, host string) bool {
	name, port := requestHostName(r)
	if !loopbackHost(name) {
		if !strings.EqualFold(name, host) {
			return false
		}
		// The published port too: another port on the same name is not
		// this reader's address. A browser leaves out a default port.
		if u, err := url.Parse(origin); err != nil || hostPort(port, u) != hostPort(u.Port(), u) {
			return false
		}
	}
	for _, o := range r.Header.Values("Origin") {
		if !remoteOriginAllowed(r, origin, o) {
			return false
		}
	}
	for _, site := range r.Header.Values(secFetchSiteHeader) {
		if site != secFetchSiteSameOrigin && site != secFetchSiteNone {
			return r.Header.Get(secFetchModeHeader) == secFetchModeNavigate &&
				r.Header.Get(secFetchDestHeader) == secFetchDestDocument
		}
	}
	return true
}

// ChromeCSRFHeader carries a remote page's task-toggle token.
const ChromeCSRFHeader = "X-Vellum-CSRF"

// csrfToken is the token a remote page for abs carries: an HMAC of the
// path under a key that lives only in this process. A page from another
// site cannot read it, and it cannot send a custom header cross-site
// without a preflight this listener never answers.
func (s *Server) csrfToken(abs string) string {
	if len(s.csrfKey) == 0 {
		return ""
	}
	mac := hmac.New(sha256.New, s.csrfKey)
	mac.Write([]byte("task-toggle\x00" + abs))
	return hex.EncodeToString(mac.Sum(nil))
}

// remoteTaskToggle is the remote reader's only write: handleTaskToggle,
// the same code the view listener runs (one marker flipped, only if the
// index, the line, the state and the whole file's stamp all match what
// the page rendered; Markdown files only; inside the served folders and
// no dotted component; atomic replace), behind four checks of its own:
// the Origin header is present and is the published origin, a fetch
// metadata header that is present says same-origin, the request carries
// the page's token for this path, and nothing else is allowed through.
func (s *Server) remoteTaskToggle(w http.ResponseWriter, r *http.Request, origin string) {
	deny := func(reason string) {
		s.logf("remote task toggle refused: %s (%s)", reason, remotePeer(r))
		http.Error(w, "forbidden: "+reason, http.StatusForbidden)
	}
	origins := r.Header.Values("Origin")
	if len(origins) != 1 || !remoteOriginAllowed(r, origin, origins[0]) {
		deny("the request does not come from this reader's own page")
		return
	}
	for _, site := range r.Header.Values(secFetchSiteHeader) {
		if site != secFetchSiteSameOrigin {
			deny("the request does not come from this reader's own page")
			return
		}
	}
	abs, err := queryAbsPath(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	want := s.csrfToken(abs)
	got := r.Header.Get(ChromeCSRFHeader)
	if want == "" || !hmac.Equal([]byte(got), []byte(want)) {
		deny("this page is out of date (the reader restarted); reload it")
		return
	}
	rec := &statusRecorder{ResponseWriter: w}
	s.handleTaskToggle(rec, r)
	s.logf("remote task toggle %q line %s from %s: status %d", abs, quoteForLog(r.URL.Query().Get("line")), remotePeer(r), rec.status())
}

// tailscaleLoginHeader names the tailnet user `tailscale serve` says made a
// request. It is not proof: it is only as good as the proxy that sets it.
const tailscaleLoginHeader = "Tailscale-User-Login"

// remotePeer says who made a request, for the log. r.RemoteAddr is always
// the loopback proxy, so the tailnet user the proxy names comes with it
// when there is one. Quoted: the header is peer-influenced text.
func remotePeer(r *http.Request) string {
	if login := r.Header.Get(tailscaleLoginHeader); login != "" {
		return fmt.Sprintf("tailnet user %q via %s", login, r.RemoteAddr)
	}
	return r.RemoteAddr
}

// statusRecorder remembers the status a handler answered with.
type statusRecorder struct {
	http.ResponseWriter
	code int
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.code == 0 {
		r.code = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.code == 0 {
		r.code = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

func (r *statusRecorder) status() int {
	if r.code == 0 {
		return http.StatusOK
	}
	return r.code
}

// logLineMax bounds a request-derived value in the log.
const logLineMax = 64

// quoteForLog quotes a request-derived string for the log: control
// characters (a forged newline) come out escaped, and a long value is cut.
func quoteForLog(v string) string {
	if len(v) > logLineMax {
		v = v[:logLineMax] + "..."
	}
	return strconv.Quote(v)
}

// refusedToggleLogEvery is the least gap between logged refusals at the
// front door, so a flood of forged requests cannot flood the log.
const refusedToggleLogEvery = time.Second

// logRefusedToggle logs a toggle POST turned away before the toggle
// handler saw it (wrong Host, Origin or fetch metadata), at most once per
// refusedToggleLogEvery.
func (s *Server) logRefusedToggle(r *http.Request) {
	now := time.Now().UnixNano()
	last := s.refusedToggleLogAt.Load()
	if now-last < int64(refusedToggleLogEvery) || !s.refusedToggleLogAt.CompareAndSwap(last, now) {
		return
	}
	s.logf("remote task toggle refused: request not allowed for this reader (host %s, origin %s, %s)",
		quoteForLog(r.Host), quoteForLog(strings.Join(r.Header.Values("Origin"), ",")), remotePeer(r))
}

// logf logs one line. Whatever the arguments hold, the message is a
// single line: a raw newline in it is escaped, so no request can forge
// a second log line.
func (s *Server) logf(format string, args ...any) {
	if s.Log != nil {
		msg := fmt.Sprintf(format, args...)
		msg = strings.NewReplacer("\r", `\r`, "\n", `\n`).Replace(msg)
		s.Log(msg)
	}
}

func (s *Server) handleRemoteView(w http.ResponseWriter, r *http.Request) {
	abs, err := queryAbsPath(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if !isMarkdownPath(abs) {
		http.Error(w, "only Markdown documents are shown here", http.StatusUnsupportedMediaType)
		return
	}
	// Refuse here, not on the page, so a refused path says why at once.
	if err := s.checkServed(abs); err != nil {
		http.Error(w, "forbidden: "+filepath.Base(abs)+" is outside the folders this reader serves", http.StatusForbidden)
		return
	}
	target := strings.TrimPrefix(t3CardPrefix, "/") + t3Token(abs)
	if frag := r.URL.Query().Get("fragment"); frag != "" {
		target += "#" + url.PathEscape(frag)
	}
	// Relative, so it works under any published origin.
	http.Redirect(w, r, target, http.StatusFound)
}

func (s *Server) handleRemoteFile(w http.ResponseWriter, r *http.Request) {
	abs, err := t3TokenPath(strings.TrimPrefix(r.URL.Path, t3FilePrefix))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	ext := strings.ToLower(filepath.Ext(abs))
	ctype, ok := t3ImageTypes[ext]
	if !ok {
		ctype, ok = remoteImageTypes[ext]
	}
	if !ok {
		http.Error(w, "only images are served here", http.StatusUnsupportedMediaType)
		return
	}
	f, err := s.openServed(abs)
	if servedStatus(w, r, err) {
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "", info.ModTime(), f)
}

// serveRemote runs the remote listener until ctx ends. Like the T3
// listener it never fails the view server: a bad configuration or a
// taken port is reported and the viewer carries on without it.
func (s *Server) serveRemote(ctx context.Context) {
	report := func(msg string) {
		if s.Log != nil {
			s.Log(msg)
		}
	}
	rr := s.Remote
	origin, host, err := rr.validate()
	if err != nil {
		report("remote reader off: " + err.Error())
		return
	}
	addr := rr.Addr
	if addr == "" {
		addr = DefaultRemoteAddr
	}
	if err := requireLoopbackAddr(addr); err != nil {
		report("remote reader off: " + err.Error())
		return
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		report("remote reader off: " + err.Error())
		return
	}
	remote := s.newRemoteServer()
	srv := &http.Server{Handler: remote.RemoteHandler(origin, host), ReadHeaderTimeout: readHeaderTimeout}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	report("remote reader on http://" + ln.Addr().String() + ", published as " + origin + " for " + strings.Join(rr.Folders, ", "))
	_ = srv.Serve(ln)
}

// remoteDocumentCSP is documentCSP for the remote reader: everything a
// page loads comes from the reader or is inline data, so opening a
// document tells no other server that it was opened.
func remoteDocumentCSP(nonce string) string {
	return "default-src 'none'" +
		"; script-src 'nonce-" + nonce + "'" +
		"; style-src 'self' 'unsafe-inline'" +
		"; img-src 'self' data:" +
		"; font-src 'self' data:" +
		"; connect-src 'self'" +
		"; media-src 'none'" +
		"; object-src 'none'" +
		"; base-uri 'none'" +
		"; form-action 'none'" +
		"; frame-ancestors 'none'"
}

var (
	imgSrcAttrRe = regexp.MustCompile(`(?i)\bsrc\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	imgAltAttrRe = regexp.MustCompile(`(?i)\balt\s*=\s*(?:"([^"]*)"|'([^']*)')`)
)

// remoteImagePlaceholders replaces each image that names another server
// with a button that opens it in a new tab when tapped (chrome.js), so
// the image is fetched only when the reader asks for it. A button, not a
// link: the image may already sit inside a link.
func remoteImagePlaceholders(page string) string {
	return convert.ReplaceOutsideComments(page, imgTagRe, func(tag string) string {
		m := imgSrcAttrRe.FindStringSubmatch(tag)
		if m == nil {
			return tag
		}
		raw := html.UnescapeString(m[1] + m[2])
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || u.Host == "" || (u.Scheme != "" && u.Scheme != "http" && u.Scheme != "https") {
			return tag
		}
		if u.Scheme == "" {
			u.Scheme = "https"
		}
		label := "Image from " + u.Hostname()
		if a := imgAltAttrRe.FindStringSubmatch(tag); a != nil {
			if alt := strings.TrimSpace(html.UnescapeString(a[1] + a[2])); alt != "" {
				label += ": " + alt
			}
		}
		return `<button type="button" class="vellum-remote-img" data-remote-src="` + html.EscapeString(u.String()) +
			`" title="` + html.EscapeString(u.String()) + `">` + html.EscapeString(label) + ` (tap to open)</button>`
	})
}
