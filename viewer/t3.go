// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package viewer

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/marcelocantos/vellum/convert"
	"github.com/marcelocantos/vellum/embed"
)

// T3 Code shows the viewer inside its own window: a Markdown file link
// clicked in a chat opens the document as a card, on any T3 client, so a
// phone or another machine reads and edits a file on the machine that
// hosts the thread. T3 reaches a plugin's pages only through its gateway,
// and that gateway shapes everything here:
//
//   - It forwards no fetch metadata. A request without the browser's
//     navigation headers does not grant a folder. T3 still has a
//     listener of its own, where no HTTP request grants anything: only
//     T3's own link request does, over the plugin socket (see roots.go).
//   - Its capability covers the plugin's whole origin, so the T3 listener
//     has only the routes an embedded page needs. No /mcp, no clipboard,
//     no reveal, no PDF, no homepage, no raw file but a raster image.
//   - It replaces the viewer's Content-Security-Policy with its own,
//     which allows inline script. Nothing served here may be a document
//     someone else wrote that a browser would run (HTML, SVG), and an
//     embedded page restates its script policy in a <meta> element.
//   - It refuses a path whose decoded form has a space or a percent
//     sign, and a card's path cannot carry a query. A document is
//     therefore addressed by one base64url segment, never by its path.
//   - It forwards only Accept and Content-Type and returns only
//     Content-Type, so stamps travel in the query and the body (edit.go).
//     The one other response header it reads is T3-Content-Security-Policy
//     (builds from 2026-11-24): a policy enforced beside its own. Every
//     response carries one. An older gateway ignores it, so the only
//     thing that relies on it, serving SVG, waits for the gateway to say
//     it enforces the policy (X-T3-Gateway-Features: plugin-policy).
//
// A click at the machine the viewer runs on opens the document in the
// browser, as vellum view does; a click anywhere else gets the card. T3
// asks with an `activate` request that says where the reader is, and shows
// the card when the answer declines.
//
// The protocol is T3 Code's panel-plugin protocol version 1
// (docs/operations/panel-plugins.md in the T3 Code plugin build).
const (
	// T3PluginID is the plugin's identity in T3 Code: a user's decision to
	// enable it is remembered under this id.
	T3PluginID = "github.com/marcelocantos/vellum"
	// T3PluginName is the name T3 shows in Settings → Plugins.
	T3PluginName = "Vellum"
	// T3PluginPath is the plugin endpoint on the T3 listener: a plain GET
	// is T3's probe, a WebSocket upgrade is its protocol connection.
	T3PluginPath = "/t3"
	// t3DocPrefix and t3FilePrefix are the handlers' own routes. A
	// listener reaches them through the card directory (t3CardPrefix):
	// /c/<token> is /d/<token> and /c/f/<token> is /f/<token>.
	// t3DocPrefix serves a document, where the token is t3Token of its
	// path.
	t3DocPrefix = "/d/"
	// t3FilePrefix serves a raster image a document shows: /f/<token>.
	t3FilePrefix = "/f/"
	// t3CardPrefix is the one directory a link card and everything it
	// loads live in: the card is /c/<token>, its images /c/f/<token> and
	// the viewer's own routes /c/_vellum/. T3's gateway grants a card's
	// directory and nothing beside it, so no page may reach outside it.
	t3CardPrefix = "/c/"
	// t3Root is the card directory as seen from a document page, which
	// lives in it. Every URL an embedded page uses is relative, because
	// the page's own URL is the gateway's.
	t3Root = "./"

	t3Protocol = 1
	// t3LinkID names the one link pattern: Markdown file links.
	t3LinkID = "markdown"
	// t3LinkGlob is matched by T3 against a file link's absolute path.
	t3LinkGlob = "/**/*.{md,markdown}"
	// t3LinkClick hands a click to the plugin; a decline shows the card.
	t3LinkClick = "activate"
	// t3PolicyHeader carries a Content-Security-Policy for T3's gateway to
	// enforce beside its own. In it 'self' is the gateway's origin.
	t3PolicyHeader = "T3-Content-Security-Policy"
	// t3InertPolicy is that policy for everything but a document page: if
	// the frame is navigated to the response, nothing in it runs or loads.
	t3InertPolicy = "default-src 'none'; style-src 'unsafe-inline'; img-src data:; sandbox"
	// t3FeaturesHeader is a comma list the gateway sends with every
	// request it relays; t3FeaturePolicy in it means the gateway enforces
	// t3PolicyHeader.
	t3FeaturesHeader = "X-T3-Gateway-Features"
	t3FeaturePolicy  = "plugin-policy"
	// t3SVGExt and t3SVGType: the one file /f/ serves that a browser would
	// run if the frame were navigated to it, hence the gateway check.
	t3SVGExt  = ".svg"
	t3SVGType = "image/svg+xml"
	// t3OpenBudget is how long an open at the machine may take before the
	// answer goes out as handled: T3 waits two seconds for it.
	t3OpenBudget = time.Second
	// t3CardHeight is the card's starting height in px (T3 allows 80 to
	// 800). The page asks for the whole window once it is shown.
	t3CardHeight = 640
	// t3PortOffset places the T3 listener beside the view listener when no
	// address is given: the port must not change between runs, because T3
	// asks the user again when an enabled plugin moves.
	t3PortOffset = 1
	// t3FrameLimit bounds one protocol frame; T3 sends at most 1 MiB.
	t3FrameLimit = 1 << 20
)

// t3ImageTypes are the files /f/ always serves, by extension: raster
// images. The gateway's own policy lets an SVG or HTML file run script if
// the frame is navigated to it, so HTML is never served and SVG only
// behind a gateway that enforces t3InertPolicy (see gatewayEnforcesPolicy).
var t3ImageTypes = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	".avif": "image/avif",
	".bmp":  "image/bmp",
	".ico":  "image/x-icon",
}

// t3Token names an absolute path in one URL segment: the base64url of its
// URL-path form (/Users/me/a b.md, /C:/docs/a.md), which chrome.js can
// also build from the path a watch message carries.
func t3Token(absPath string) string {
	slash := filepath.ToSlash(absPath)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	return base64.RawURLEncoding.EncodeToString([]byte(slash))
}

// t3TokenPath is t3Token's inverse. It returns a cleaned absolute path or
// an error; whether the viewer serves that path is checked where it is
// opened.
func t3TokenPath(token string) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return "", fmt.Errorf("bad document token")
	}
	u := string(raw)
	if !strings.HasPrefix(u, "/") || strings.ContainsRune(u, 0) {
		return "", fmt.Errorf("bad document token")
	}
	if runtime.GOOS == "windows" {
		return windowsURLPathToFS(u)
	}
	cleaned := filepath.Clean(u)
	if cleaned == "/" {
		return "", fmt.Errorf("missing file path")
	}
	return cleaned, nil
}

// DefaultT3Addr is the T3 listener's address when none is given: the view
// address with the next port, or "" when viewAddr has no usable port.
func DefaultT3Addr(viewAddr string) string {
	host, port, err := net.SplitHostPort(viewAddr)
	if err != nil {
		return ""
	}
	n, err := strconv.Atoi(port)
	if err != nil || n <= 0 || n+t3PortOffset > 65535 {
		return ""
	}
	return net.JoinHostPort(host, strconv.Itoa(n+t3PortOffset))
}

// embeddedRoute maps a request path to the route that serves it. Everything
// an embedded page uses lives in the card directory (t3CardPrefix), and is
// routed to the handlers' own paths: a document /c/<token> to /d/<token>,
// /c/f/<token> to /f/<token>, and /c/_vellum/... to /_vellum/.... A document
// token is base64url of a path beginning with "/", so it always starts with
// "L" and cannot be mistaken for "f" or "_vellum". Paths outside the card
// directory are unchanged; ok is false for a card-directory path that names
// nothing.
func embeddedRoute(reqPath string) (route string, ok bool) {
	rest, inCard := strings.CutPrefix(reqPath, t3CardPrefix)
	if !inCard {
		return reqPath, true
	}
	route, ok = cardRoute(rest)
	if !ok {
		return "", false
	}
	// The mux redirects an unclean path to its cleaned form, and for
	// "/c/_vellum/../t3" or "/c/.." that form lies outside the card
	// directory. A card path that is not already clean, apart from one
	// trailing slash, names nothing: "/f/x//" cleans to "/f/x" but is not
	// that path.
	if clean := path.Clean(route); route != clean && route != clean+"/" {
		return "", false
	}
	return route, true
}

func cardRoute(rest string) (route string, ok bool) {
	switch {
	case rest == "":
		return "", false
	case strings.HasPrefix(rest, "f/") || strings.HasPrefix(rest, strings.TrimPrefix(ChromePrefix, "/")):
		return "/" + rest, true
	case strings.Contains(rest, "/"):
		return "", false
	}
	return t3DocPrefix + rest, true
}

// routedInCardDirectory wraps next so that it sees the handlers' own paths
// for requests in the card directory (see embeddedRoute).
func routedInCardDirectory(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route, ok := embeddedRoute(r.URL.Path)
		if !ok {
			http.NotFound(w, r)
			return
		}
		if route != r.URL.Path {
			routed := r.Clone(r.Context())
			routed.URL.Path = route
			routed.URL.RawPath = ""
			r = routed
		}
		next.ServeHTTP(w, r)
	})
}

// T3Handler returns the HTTP handler for the T3 listener.
func (s *Server) T3Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(HealthPath, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "ok\n")
	})
	mux.HandleFunc(T3PluginPath, s.handleT3Plugin)
	mux.HandleFunc(t3DocPrefix, s.handleT3Doc)
	mux.HandleFunc(t3FilePrefix, s.handleT3File)
	mux.HandleFunc(ChromeWatchPath, s.handleWatch)
	mux.HandleFunc(ChromeTaskTogglePath, s.handleTaskToggle)
	mux.HandleFunc(ChromeEditPath, s.handleEdit)
	mux.HandleFunc(ChromeEditorPrefix, s.handleEditorAsset)
	mux.HandleFunc(ChromeFragmentPath, s.handleFragment)
	mux.HandleFunc(ChromeSVGFitPath, s.handleSVGFit)
	mux.HandleFunc(ChromeFaviconPath, s.handleFavicon)
	mux.Handle(ChromeKaTeXPrefix, http.StripPrefix(ChromeKaTeXPrefix, http.FileServerFS(embed.KaTeX())))
	stateChanging := map[string]bool{
		T3PluginPath:         true,
		ChromeTaskTogglePath: true,
		ChromeEditPath:       true,
	}
	return routedInCardDirectory(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// T3's gateway connects from this machine and forwards neither
		// Origin nor fetch metadata, so it passes as a local client. A
		// browser page that reaches this port directly is held to the
		// same rule as on the view listener.
		_, pattern := mux.Handler(r)
		if r.URL.Path != HealthPath && !localRequestAllowed(r, stateChanging[pattern]) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set(cspHeader, lockdownCSP)
		w.Header().Set(t3PolicyHeader, t3InertPolicy)
		mux.ServeHTTP(w, r)
	}))
}

// t3Probe is the answer to T3's probe, and what the discovery file says.
type t3Probe struct {
	Protocol int      `json:"protocol"`
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Scopes   []string `json:"scopes,omitempty"`
	Links    []t3Link `json:"links,omitempty"`
	// Proof shows the probe came from the process that wrote the
	// discovery file; present only when T3 sent a nonce.
	Proof string `json:"proof,omitempty"`
}

type t3Link struct {
	ID    string `json:"id"`
	Glob  string `json:"glob"`
	Click string `json:"click"`
	// Hover false: the card is a whole document, so it is shown on a
	// click (or a declined activation), never for pointing at the link.
	Hover bool `json:"hover"`
	// Href, when the remote reader is on, is where a declined click
	// leads: the document on the remote reader. T3 follows it on any
	// client that is not at this machine (a phone), instead of opening
	// the file as text.
	Href string `json:"href,omitempty"`
}

// t3MarkdownLink is the one link pattern, rewritten to the remote reader
// when that is configured.
func (s *Server) t3MarkdownLink() t3Link {
	link := t3Link{ID: t3LinkID, Glob: t3LinkGlob, Click: t3LinkClick}
	if s.Remote != nil {
		if _, _, err := s.Remote.validate(); err == nil {
			link.Href = s.Remote.remoteTargetHref()
		}
	}
	return link
}

func (s *Server) handleT3Plugin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		s.serveT3Socket(w, r)
		return
	}
	probe := t3Probe{
		Protocol: t3Protocol,
		ID:       T3PluginID,
		Name:     T3PluginName,
		Scopes:   []string{"links"},
		Links:    []t3Link{s.t3MarkdownLink()},
	}
	if nonce := r.Header.Get(t3NonceHeader); nonce != "" {
		switch {
		case s.t3Identity == nil:
			s.t3Logf("T3 Code probe asked for proof, but this viewer advertised no identity")
		case !usableT3Nonce(nonce):
			s.t3Logf("T3 Code probe has an unusable %s; answering without proof", t3NonceHeader)
		default:
			probe.Proof = s.t3Identity.proof(t3ProofProbe, nonce)
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(probe)
}

// t3Frame is one frame from T3. Fields a frame type does not use are
// empty.
type t3Frame struct {
	Type           string `json:"type"`
	RequestID      string `json:"requestId"`
	SubscriptionID string `json:"subscriptionId"`
	Protocol       int    `json:"protocol"`
	Nonce          string `json:"nonce"`
	Scope          string `json:"scope"`
	LinkID         string `json:"linkId"`
	URL            string `json:"url"`
	// Client is set on an activate request: Local says the reader sits
	// at the machine this viewer runs on.
	Client struct {
		Local bool `json:"local"`
	} `json:"client"`
}

type t3Activation struct {
	Handled bool `json:"handled"`
}

type t3WebCard struct {
	Path   string `json:"path"`
	Height int    `json:"height"`
}

type t3Result struct {
	Type      string        `json:"type"`
	RequestID string        `json:"requestId"`
	OK        bool          `json:"ok"`
	Error     string        `json:"error,omitempty"`
	Web       *t3WebCard    `json:"web,omitempty"`
	Activate  *t3Activation `json:"activate,omitempty"`
}

type t3Panels struct {
	Type           string   `json:"type"`
	SubscriptionID string   `json:"subscriptionId"`
	Panels         []string `json:"panels"`
}

// serveT3Socket is T3's protocol connection. The plugin claims Markdown
// file links only, so two requests matter: `activate` (the user clicked
// one) and `surface` for a link (T3 wants the card).
func (s *Server) serveT3Socket(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(t3FrameLimit)
	ctx := r.Context()
	for first := true; ; first = false {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		if typ != websocket.MessageText {
			continue
		}
		var frame t3Frame
		if json.Unmarshal(data, &frame) != nil {
			continue
		}
		var reply any
		switch {
		case first && frame.Type == "hello":
			// T3 challenges first, before anything else, when the
			// discovery file has a secret.
			ack, ok := s.t3HelloAck(&frame)
			if !ok {
				_ = conn.Close(websocket.StatusPolicyViolation, "invalid hello")
				return
			}
			reply = ack
		case frame.Type == "surface" && frame.RequestID != "":
			reply = s.t3LinkCard(&frame)
		case frame.Type == "activate" && frame.RequestID != "":
			reply = s.t3Activate(ctx, &frame)
		case frame.Type == "subscribe" && frame.SubscriptionID != "":
			// No panels: an empty snapshot keeps T3 from waiting for one.
			reply = t3Panels{Type: "panels", SubscriptionID: frame.SubscriptionID, Panels: []string{}}
		case frame.RequestID != "":
			reply = t3Result{Type: "result", RequestID: frame.RequestID, Error: "Vellum does not handle this request."}
		default:
			continue
		}
		out, err := json.Marshal(reply)
		if err != nil {
			continue
		}
		if err := conn.Write(ctx, websocket.MessageText, out); err != nil {
			return
		}
	}
}

type t3HelloAck struct {
	Type  string `json:"type"`
	Proof string `json:"proof"`
}

// t3HelloAck answers T3's identity challenge, or says why it cannot.
func (s *Server) t3HelloAck(frame *t3Frame) (t3HelloAck, bool) {
	switch {
	case s.t3Identity == nil:
		s.t3Logf("T3 Code sent a hello, but this viewer advertised no identity; closing")
	case frame.Protocol != t3Protocol:
		s.t3Logf("T3 Code hello has protocol %d, not %d; closing", frame.Protocol, t3Protocol)
	case !usableT3Nonce(frame.Nonce):
		s.t3Logf("T3 Code hello has a nonce that is not lowercase hex within the size limit; closing")
	default:
		return t3HelloAck{Type: "hello-ack", Proof: s.t3Identity.proof(t3ProofSocket, frame.Nonce)}, true
	}
	return t3HelloAck{}, false
}

// t3LinkPath is the Markdown file a link request names, or the reason it
// names none.
func t3LinkPath(frame *t3Frame) (abs, refusal string) {
	if frame.Scope != "link" || frame.LinkID != t3LinkID {
		return "", "Vellum shows Markdown file links only."
	}
	abs = filepath.Clean(frame.URL)
	if !filepath.IsAbs(frame.URL) || !isMarkdownPath(abs) || filepath.Dir(abs) == abs {
		return "", "Not a Markdown file path."
	}
	return abs, ""
}

// t3Activate answers a click on a link. At the machine the viewer runs on
// the document opens in the browser, on the view listener, where that
// navigation is what serves its folder. Anywhere else the answer declines
// and T3 shows the card. An open that fails declines too, so the reader
// still gets the document.
func (s *Server) t3Activate(ctx context.Context, frame *t3Frame) t3Result {
	res := t3Result{Type: "result", RequestID: frame.RequestID}
	abs, refusal := t3LinkPath(frame)
	if refusal != "" {
		res.Error = refusal
		return res
	}
	res.OK = true
	res.Activate = &t3Activation{}
	if !frame.Client.Local {
		return res
	}
	open := s.OpenURL
	if open == nil {
		open = openPath
	}
	opened := make(chan error, 1)
	go func() { opened <- open(ViewURL(s.Origin(), abs)) }()
	select {
	case err := <-opened:
		res.Activate.Handled = err == nil
	case <-time.After(t3OpenBudget):
		// Still starting the browser: T3 must not open the file as well.
		res.Activate.Handled = true
	case <-ctx.Done():
	}
	return res
}

// t3LinkCard answers a link's surface request with the document's page.
// This is the one place the T3 listener grants a folder: the request is
// T3 relaying the user's own click on a link, the same act as opening the
// document with vellum view.
func (s *Server) t3LinkCard(frame *t3Frame) t3Result {
	res := t3Result{Type: "result", RequestID: frame.RequestID}
	abs, refusal := t3LinkPath(frame)
	if refusal != "" {
		res.Error = refusal
		return res
	}
	if err := s.grant(abs); err != nil {
		res.Error = "Vellum cannot open that folder."
		return res
	}
	res.OK = true
	res.Web = &t3WebCard{Path: t3CardPrefix + t3Token(abs), Height: t3CardHeight}
	return res
}

func (s *Server) handleT3Doc(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	abs, err := t3TokenPath(strings.TrimPrefix(r.URL.Path, t3DocPrefix))
	if err != nil || !isMarkdownPath(abs) {
		http.NotFound(w, r)
		return
	}
	s.serveMarkdown(w, r, abs, true)
}

func (s *Server) handleT3File(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	abs, err := t3TokenPath(strings.TrimPrefix(r.URL.Path, t3FilePrefix))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	ext := strings.ToLower(filepath.Ext(abs))
	ctype, ok := t3ImageTypes[ext]
	if !ok && ext == t3SVGExt && gatewayEnforcesPolicy(r) {
		ctype, ok = t3SVGType, true
	}
	if !ok {
		http.Error(w, "this kind of file is not shown inside T3 Code", http.StatusUnsupportedMediaType)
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

// gatewayEnforcesPolicy reports whether the request came through a T3
// gateway that enforces t3PolicyHeader. Only the gateway can say so: it
// forwards none of the client's own headers, and a browser page cannot
// add one to a navigation or an image load.
func gatewayEnforcesPolicy(r *http.Request) bool {
	for _, value := range r.Header.Values(t3FeaturesHeader) {
		for _, feature := range strings.Split(value, ",") {
			if strings.TrimSpace(feature) == t3FeaturePolicy {
				return true
			}
		}
	}
	return false
}

var (
	srcAttrRe = regexp.MustCompile(`(?i)(<img\b[^>]*?\bsrc\s*=\s*)(["'])([^"']*)(["'])`)
	baseTagRe = regexp.MustCompile(`(?i)<base\b[^>]*>\s*`)
)

// embedLocalRefs makes a rendered document's references work from an
// embedded page, which has no <base> and whose own URL is not the
// document's path. A link to a Markdown file becomes that document's
// page; an image in a served folder becomes its /f/ URL; the viewer's
// own assets become relative. A link to any other local file is left
// without a target: nothing on the T3 listener would serve it, and a
// stray relative URL must not reach another route.
func embedLocalRefs(page, sourcePath string) string {
	dir := filepath.Dir(sourcePath)
	page = stripBaseTags(page)
	page = convert.ReplaceOutsideComments(page, hrefAttrRe, func(m string) string {
		sub := hrefAttrRe.FindStringSubmatch(m)
		prefix, q, raw := sub[1], sub[2], sub[3]
		if strings.HasPrefix(raw, ChromePrefix) {
			return prefix + q + t3Root + strings.TrimPrefix(raw, "/") + q
		}
		abs, frag, ok := localRef(raw, dir)
		if !ok {
			return m
		}
		if !isMarkdownPath(abs) {
			return `data-vellum-local=` + q + q
		}
		href := t3Root + t3Token(abs)
		if frag != "" {
			href += "#" + frag
		}
		return prefix + q + href + q
	})
	return convert.ReplaceOutsideComments(page, srcAttrRe, func(m string) string {
		sub := srcAttrRe.FindStringSubmatch(m)
		prefix, q, raw := sub[1], sub[2], sub[3]
		abs, _, ok := localRef(raw, dir)
		if !ok {
			return m
		}
		return prefix + q + t3Root + strings.TrimPrefix(t3FilePrefix, "/") + t3Token(abs) + q
	})
}

// localRef resolves raw (an href or src as written in the page: HTML- and
// URL-escaped) against dir. ok is false for a reference that is not a
// local file: a fragment, or anything with a scheme.
func localRef(raw, dir string) (abs, frag string, ok bool) {
	ref := strings.TrimSpace(html.UnescapeString(raw))
	if ref == "" || strings.HasPrefix(ref, "#") {
		return "", "", false
	}
	ref, frag = splitFragment(ref)
	if i := strings.IndexByte(ref, '?'); i >= 0 {
		ref = ref[:i]
	}
	if ref == "" || strings.HasPrefix(ref, "//") || hasScheme(ref) {
		return "", "", false
	}
	path, err := url.PathUnescape(ref)
	if err != nil {
		return "", "", false
	}
	path = filepath.FromSlash(path)
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	return filepath.Clean(path), frag, true
}

// hasScheme reports whether ref starts with a URL scheme (http:, data:,
// mailto:). A Windows drive letter is not one.
func hasScheme(ref string) bool {
	i := strings.IndexByte(ref, ':')
	if i <= 0 {
		return false
	}
	if i == 1 && runtime.GOOS == "windows" {
		return false
	}
	for _, c := range ref[:i] {
		letter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		if !letter && !(c >= '0' && c <= '9') && c != '+' && c != '-' && c != '.' {
			return false
		}
	}
	return true
}

// t3Manifest is the discovery file T3 reads.
type t3Manifest struct {
	Protocol   int          `json:"protocol"`
	ID         string       `json:"id"`
	Name       string       `json:"name"`
	Connection t3Connection `json:"connection"`
	// Secret lets T3 verify the plugin; the file is readable by its
	// owner only.
	Secret string `json:"secret,omitempty"`
}

type t3Connection struct {
	Kind    string `json:"kind"`
	BaseURL string `json:"baseUrl"`
}

// t3PluginDir is where T3 looks for advertisements:
// $XDG_DATA_HOME/t3code/plugins, or ~/.local/share/t3code/plugins.
func t3PluginDir() (string, error) {
	if x := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(x) {
		return filepath.Join(x, "t3code", "plugins"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "t3code", "plugins"), nil
}

// t3Advertise writes the discovery file for the T3 listener at ln and
// returns a function that removes it, if it still holds what was written.
// Each running viewer has its own file, named with its port, so a dev and
// a release viewer never share one.
func t3Advertise(ident *t3Identity, ln net.Addr) (remove func(), err error) {
	ta, ok := ln.(*net.TCPAddr)
	if !ok {
		return nil, errors.New("not a TCP listener")
	}
	dir, err := t3PluginDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	// T3 ignores a directory other users can write to, since they could
	// plant a manifest in it, and a link in its place could take the
	// secret elsewhere. Check before writing anything.
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a plain directory (mode %v)", dir, info.Mode())
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o022 != 0 {
		return nil, fmt.Errorf("%s is writable by other users (mode %v), so T3 Code ignores it; chmod go-w it", dir, info.Mode().Perm())
	}
	port := strconv.Itoa(ta.Port)
	body, err := json.MarshalIndent(t3Manifest{
		Protocol: t3Protocol,
		ID:       T3PluginID,
		Name:     T3PluginName,
		Connection: t3Connection{
			Kind:    "server",
			BaseURL: ident.baseURL,
		},
		Secret: ident.secret,
	}, "", "  ")
	if err != nil {
		return nil, err
	}
	body = append(body, '\n')
	name := strings.ReplaceAll(T3PluginID, "/", "+") + "+" + port + ".json"
	path := filepath.Join(dir, name)
	// T3 skips names that begin with a dot, so a half-written file is
	// never read.
	tmp := filepath.Join(dir, "."+name+".tmp")
	if err := writePrivateExclusive(tmp, body); err != nil {
		_ = os.Remove(tmp)
		return nil, err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return nil, err
	}
	return func() {
		if got, err := os.ReadFile(path); err == nil && string(got) == string(body) {
			_ = os.Remove(path)
		}
	}, nil
}

// writePrivateExclusive writes body to a new file at path, readable by its
// owner only. A leftover from a crash (or a planted file or link) is removed
// first, which removes a link rather than its target, and the create is
// exclusive (O_EXCL, which also refuses a symlink), so the write cannot
// land in a file someone else holds. 0600 is applied outright, since the
// create mode is filtered by the umask.
func writePrivateExclusive(path string, body []byte) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if err := f.Chmod(0o600); err != nil && runtime.GOOS != "windows" {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(body); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// serveT3 runs the T3 listener at Server.T3Addr until ctx ends. It never
// fails the view server: a port that is taken, or a discovery file that
// cannot be written, is reported and the viewer carries on without T3.
func (s *Server) serveT3(ctx context.Context) {
	addr := s.T3Addr
	report := func(msg string) {
		if s.Log != nil {
			s.Log(msg)
		}
	}
	if err := requireLoopbackAddr(addr); err != nil {
		report("T3 Code plugin off: " + err.Error())
		return
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		report("T3 Code plugin off: " + err.Error())
		return
	}
	remove := func() {}
	ident, err := t3IdentityFor(ln.Addr())
	if err == nil {
		s.t3Identity = ident
		remove, err = t3Advertise(ident, ln.Addr())
		if err != nil {
			s.t3Identity = nil
			remove = func() {}
		}
	}
	if err != nil {
		report("T3 Code plugin not advertised: " + err.Error())
	}
	srv := &http.Server{Handler: s.T3Handler(), ReadHeaderTimeout: readHeaderTimeout}
	go func() {
		<-ctx.Done()
		remove()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	report("T3 Code plugin listening on http://" + ln.Addr().String() + T3PluginPath)
	_ = srv.Serve(ln)
}
