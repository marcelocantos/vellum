// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package viewer

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
)

var pageTokenRe = regexp.MustCompile(`data-task-token="([0-9a-f]+)"`)

// remotePage returns the remote reader's page for md: its stamp, its task
// token ("" when the page has none) and its tasks.
func (f *remoteFixture) remotePage(t *testing.T, md string) (stamp, token string, tasks []servedTask, page string) {
	t.Helper()
	resp, body := f.do(t, http.MethodGet, viewQuery(md), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("page %s: %d %s", md, resp.StatusCode, body)
	}
	m := pageStampRe.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("remote page has no data-stamp:\n%s", body)
	}
	if tm := pageTokenRe.FindStringSubmatch(body); tm != nil {
		token = tm[1]
	}
	for _, tm := range pageTaskRe.FindAllStringSubmatch(body, -1) {
		i, _ := strconv.Atoi(tm[1])
		l, _ := strconv.Atoi(tm[2])
		tasks = append(tasks, servedTask{index: i, line: l, checked: strings.Contains(tm[3], "checked")})
	}
	return m[1], token, tasks, body
}

// toggle sends the request chrome.js sends from a remote page, with
// edit applied to it afterwards.
func (f *remoteFixture) toggle(t *testing.T, md, stamp, token string, task servedTask, edit func(*http.Request)) (int, string) {
	t.Helper()
	was := "0"
	if task.checked {
		was = "1"
	}
	q := "?path=" + url.QueryEscape(md) + "&index=" + strconv.Itoa(task.index) + "&line=" + strconv.Itoa(task.line) +
		"&checked=" + was + "&" + StampParam + "=" + url.QueryEscape(stamp)
	resp, body := f.do(t, http.MethodPost, ChromeTaskTogglePath+q, func(r *http.Request) {
		r.Header.Set("Origin", testRemoteURL)
		r.Header.Set(secFetchSiteHeader, secFetchSiteSameOrigin)
		r.Header.Set(ChromeCSRFHeader, token)
		r.Host = "mac.example.ts.net:18749"
		if edit != nil {
			edit(r)
		}
	})
	return resp.StatusCode, body
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRemoteTaskToggle_PagesSayWhichModeTheyAreIn(t *testing.T) {
	off := newRemoteFixtureWith(t, false)
	_, token, _, page := off.remotePage(t, filepath.Join(off.root, "list.md"))
	if token != "" || !strings.Contains(page, `data-tasks="local"`) {
		t.Errorf("write-back off: token %q, local marker %v", token, strings.Contains(page, `data-tasks="local"`))
	}
	on := newRemoteFixtureWith(t, true)
	_, token, _, page = on.remotePage(t, filepath.Join(on.root, "list.md"))
	if token == "" || strings.Contains(page, `data-tasks="local"`) {
		t.Errorf("write-back on: token %q, local marker %v", token, strings.Contains(page, `data-tasks="local"`))
	}
}

func TestRemoteTaskToggle_OffByDefaultNothingWrites(t *testing.T) {
	f := newRemoteFixtureWith(t, false)
	md := filepath.Join(f.root, "list.md")
	before := readFile(t, md)
	stamp, _, tasks, _ := f.remotePage(t, md)
	status, _ := f.toggle(t, md, stamp, f.remote.csrfToken(md), tasks[0], nil)
	if status != http.StatusMethodNotAllowed {
		t.Errorf("toggle with write-back off: status %d", status)
	}
	if got := readFile(t, md); got != before {
		t.Errorf("file changed:\n%s", got)
	}
}

// markerCol is where "- [ ] x" keeps its marker character.
const markerCol = 3

func TestRemoteTaskToggle_ChangesOneMarkerAndNothingElse(t *testing.T) {
	f := newRemoteFixtureWith(t, true)
	md := filepath.Join(f.root, "list.md")
	original := strings.Split(readFile(t, md), "\n")
	// Clicks by task index: one (tick), two (tick), three (untick), two
	// (untick). The file's lines never move and each click changes
	// exactly one marker character.
	for step, idx := range []int{0, 1, 2, 1} {
		before := strings.Split(readFile(t, md), "\n")
		stamp, token, tasks, _ := f.remotePage(t, md)
		if status, body := f.toggle(t, md, stamp, token, tasks[idx], nil); status != http.StatusOK {
			t.Fatalf("step %d, task %d: %d %s", step, idx, status, body)
		}
		after := strings.Split(readFile(t, md), "\n")
		if len(after) != len(original) {
			t.Fatalf("step %d: line count changed: %q", step, after)
		}
		changed := 0
		for i := range after {
			if after[i] == before[i] {
				continue
			}
			changed++
			if len(after[i]) != len(before[i]) || after[i][:markerCol] != before[i][:markerCol] || after[i][markerCol+1:] != before[i][markerCol+1:] {
				t.Fatalf("step %d: line %d changed beyond its marker: %q -> %q", step, i, before[i], after[i])
			}
		}
		if changed != 1 {
			t.Fatalf("step %d: %d lines changed", step, changed)
		}
	}
	if got, want := readFile(t, md), "# List\n\n- [x] one\n- [ ] two\n- [ ] three\n- [ ] four\n"; got != want {
		t.Errorf("file:\n%s\nwant:\n%s", got, want)
	}
}

func TestRemoteTaskToggle_RefusesWhatIsNotThePagesOwnRequest(t *testing.T) {
	f := newRemoteFixtureWith(t, true)
	md := filepath.Join(f.root, "list.md")
	before := readFile(t, md)
	stamp, token, tasks, _ := f.remotePage(t, md)
	cases := []struct {
		name string
		edit func(*http.Request)
		tok  string
		want int
	}{
		{"no Origin", func(r *http.Request) { r.Header.Del("Origin") }, token, http.StatusForbidden},
		{"foreign Origin", func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }, token, http.StatusForbidden},
		{"two Origins", func(r *http.Request) { r.Header.Add("Origin", testRemoteURL) }, token, http.StatusForbidden},
		{"cross-site fetch", func(r *http.Request) { r.Header.Set(secFetchSiteHeader, "cross-site") }, token, http.StatusForbidden},
		{"same-site fetch", func(r *http.Request) { r.Header.Set(secFetchSiteHeader, "same-site") }, token, http.StatusForbidden},
		// "none" is a typed URL or a bookmark: a navigation, never the page's own fetch.
		{"fetch site none", func(r *http.Request) { r.Header.Set(secFetchSiteHeader, secFetchSiteNone) }, token, http.StatusForbidden},
		{"two fetch sites", func(r *http.Request) { r.Header.Add(secFetchSiteHeader, "cross-site") }, token, http.StatusForbidden},
		// This listener's own address as the published host's origin: only a loopback Host may use it.
		{"own origin on the published host", func(r *http.Request) { r.Header.Set("Origin", "http://mac.example.ts.net:18749") }, token, http.StatusForbidden},
		{"loopback origin on the published host", func(r *http.Request) { r.Header.Set("Origin", f.ts.URL) }, token, http.StatusForbidden},
		{"another port on the published host", func(r *http.Request) { r.Host = "mac.example.ts.net:9999" }, token, http.StatusForbidden},
		{"no port on a published host that has one", func(r *http.Request) { r.Host = "mac.example.ts.net" }, token, http.StatusForbidden},
		{"foreign Host", func(r *http.Request) { r.Host = "rebound.example" }, token, http.StatusForbidden},
		{"no token", nil, "", http.StatusForbidden},
		{"wrong token", nil, strings.Repeat("0", len(token)), http.StatusForbidden},
		{"another document's token", nil, f.remote.csrfToken(filepath.Join(f.root, "other.md")), http.StatusForbidden},
	}
	for _, c := range cases {
		if status, body := f.toggle(t, md, stamp, c.tok, tasks[0], c.edit); status != c.want {
			t.Errorf("%s: status %d, want %d: %s", c.name, status, c.want, body)
		}
	}
	if got := readFile(t, md); got != before {
		t.Errorf("a refused request changed the file:\n%s", got)
	}
	// GET never toggles, with a perfect token.
	resp, _ := f.do(t, http.MethodGet, ChromeTaskTogglePath+"?path="+url.QueryEscape(md), func(r *http.Request) { r.Header.Set(ChromeCSRFHeader, token) })
	if resp.StatusCode == http.StatusOK {
		t.Errorf("GET toggle answered 200")
	}
}

func TestRemoteTaskToggle_StalePageIsRefusedVisibly(t *testing.T) {
	f := newRemoteFixtureWith(t, true)
	md := filepath.Join(f.root, "list.md")
	stamp, token, tasks, _ := f.remotePage(t, md)
	// Another editor changes the line the page rendered.
	edited := "# List\n\n- [ ] one, reworded\n- [ ] two\n- [x] three\n- [ ] four\n"
	if err := os.WriteFile(md, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	bumpMtime(t, md)
	status, body := f.toggle(t, md, stamp, token, tasks[0], nil)
	if status != http.StatusConflict || !strings.Contains(body, "reload") {
		t.Errorf("stale toggle: %d %q", status, body)
	}
	if got := readFile(t, md); got != edited {
		t.Errorf("a refused toggle changed the file:\n%s", got)
	}
}

func TestRemoteTaskToggle_OnlyServedMarkdownInsideTheFolders(t *testing.T) {
	f := newRemoteFixtureWith(t, true)
	md := filepath.Join(f.root, "list.md")
	stamp, _, tasks, _ := f.remotePage(t, md)
	outside := map[string]string{
		"outside the folders": f.outside,
		"symlink out":         filepath.Join(f.root, "escape.md"),
		"dotted folder":       filepath.Join(f.root, ".secret", "x.md"),
		"parent traversal":    filepath.Join(f.root, "..", "private", "keys.md"),
	}
	for name, p := range outside {
		before := readFile(t, f.outside)
		// A valid token for that path: only the folder rule is on trial.
		status, _ := f.toggle(t, p, stamp, f.remote.csrfToken(p), tasks[0], nil)
		if status != http.StatusForbidden && status != http.StatusNotFound {
			t.Errorf("%s: status %d", name, status)
		}
		if got := readFile(t, f.outside); got != before {
			t.Errorf("%s: the file outside changed", name)
		}
	}
	csv := filepath.Join(f.root, "table.csv")
	if status, _ := f.toggle(t, csv, stamp, f.remote.csrfToken(csv), tasks[0], nil); status != http.StatusBadRequest {
		t.Errorf("non-Markdown: status %d", status)
	}
}

// Browsers older than Fetch Metadata send no Sec-Fetch-Site at all. The
// request is still the page's own on every other count (Origin, the
// per-page token, the stamp), so the toggle goes through. Pinned here so
// a change to that is deliberate.
func TestRemoteTaskToggle_AnAbsentFetchSiteHeaderIsNotRefused(t *testing.T) {
	f := newRemoteFixtureWith(t, true)
	md := filepath.Join(f.root, "list.md")
	stamp, token, tasks, _ := f.remotePage(t, md)
	status, body := f.toggle(t, md, stamp, token, tasks[0], func(r *http.Request) { r.Header.Del(secFetchSiteHeader) })
	if status != http.StatusOK {
		t.Fatalf("no Sec-Fetch-Site: %d %s", status, body)
	}
	if got, want := readFile(t, md), "# List\n\n- [x] one\n- [ ] two\n- [x] three\n- [ ] four\n"; got != want {
		t.Errorf("file:\n%s", got)
	}
	// Still refused without the Origin the page sends.
	stamp, token, tasks, _ = f.remotePage(t, md)
	status, _ = f.toggle(t, md, stamp, token, tasks[1], func(r *http.Request) {
		r.Header.Del(secFetchSiteHeader)
		r.Header.Del("Origin")
	})
	if status != http.StatusForbidden {
		t.Errorf("no Sec-Fetch-Site and no Origin: %d", status)
	}
}

// A check on this machine reaches the reader by a loopback Host, and the
// page there sends that address as its Origin.
func TestRemoteTaskToggle_LoopbackOriginOnALoopbackHost(t *testing.T) {
	f := newRemoteFixtureWith(t, true)
	md := filepath.Join(f.root, "list.md")
	stamp, token, tasks, _ := f.remotePage(t, md)
	loopbackHost := strings.TrimPrefix(f.ts.URL, "http://")
	here := func(r *http.Request) {
		r.Host = loopbackHost
		r.Header.Set("Origin", f.ts.URL)
	}
	if status, body := f.toggle(t, md, stamp, token, tasks[0], here); status != http.StatusOK {
		t.Fatalf("loopback origin on a loopback host: %d %s", status, body)
	}
	// Not another loopback port's origin.
	stamp, token, tasks, _ = f.remotePage(t, md)
	if status, _ := f.toggle(t, md, stamp, token, tasks[1], func(r *http.Request) {
		r.Host = loopbackHost
		r.Header.Set("Origin", "http://127.0.0.1:1")
	}); status != http.StatusForbidden {
		t.Errorf("another loopback origin: %d", status)
	}
	// The published origin is still the page's own on a loopback Host.
	if status, body := f.toggle(t, md, stamp, token, tasks[1], func(r *http.Request) { r.Host = loopbackHost }); status != http.StatusOK {
		t.Errorf("published origin on a loopback host: %d %s", status, body)
	}
}

// The toggle is the only write. With write-back on, every other route
// still refuses a POST, and anything but POST on the toggle's own path,
// even with every header and token the page would send.
func TestRemoteTaskToggle_OnlyTheToggleRouteWrites(t *testing.T) {
	f := newRemoteFixtureWith(t, true)
	md := filepath.Join(f.root, "list.md")
	before := readFile(t, md)
	_, token, _, _ := f.remotePage(t, md)
	q := "?path=" + url.QueryEscape(md)
	for _, c := range []struct{ method, path string }{
		{http.MethodPost, RemoteViewPath + q},
		{http.MethodPost, t3CardPrefix + t3Token(md)},
		{http.MethodPost, t3CardPrefix + "f/" + t3Token(filepath.Join(f.root, "pic.png"))},
		{http.MethodPost, ChromeEditPath + q},
		{http.MethodPut, ChromeEditPath + q},
		{http.MethodPost, ChromeWatchPath + q},
		{http.MethodPost, ChromeFragmentPath + q},
		{http.MethodPost, "/mcp"},
		{http.MethodPost, HealthPath},
		{http.MethodPost, "/"},
		{http.MethodPut, ChromeTaskTogglePath + q},
		{http.MethodDelete, ChromeTaskTogglePath + q},
		{http.MethodPost, ChromeTaskTogglePath + "/extra" + q},
		{http.MethodPost, strings.ToUpper(ChromeTaskTogglePath) + q},
	} {
		resp, body := f.do(t, c.method, c.path, func(r *http.Request) {
			r.Header.Set("Origin", testRemoteURL)
			r.Header.Set(secFetchSiteHeader, secFetchSiteSameOrigin)
			r.Header.Set(ChromeCSRFHeader, token)
			r.Host = "mac.example.ts.net:18749"
		})
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("%s %s: status %d, want 405: %.80s", c.method, c.path, resp.StatusCode, body)
		}
	}
	if got := readFile(t, md); got != before {
		t.Errorf("a refused request changed the file:\n%s", got)
	}
}

// A link named x.md that points at a file that is not Markdown is not a
// Markdown file: the page the reader renders for it is not a way to write
// it. The same link to a Markdown file does toggle.
func TestRemoteTaskToggle_RefusesALinkNamedMarkdownThatPointsElsewhere(t *testing.T) {
	f := newRemoteFixtureWith(t, true)
	const text = "# Notes\n\n- [ ] not markdown\n"
	notes := filepath.Join(f.root, "notes.txt")
	alias := filepath.Join(f.root, "alias.md")
	good := filepath.Join(f.root, "good.md")
	list := filepath.Join(f.root, "list.md")
	if err := os.WriteFile(notes, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{alias: notes, good: list} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	stamp, token, tasks, _ := f.remotePage(t, alias)
	if len(tasks) != 1 || token == "" {
		t.Fatalf("the link's page has %d tasks and token %q: the test would prove nothing", len(tasks), token)
	}
	if status, body := f.toggle(t, alias, stamp, token, tasks[0], nil); status != http.StatusBadRequest {
		t.Errorf("toggle through alias.md -> notes.txt: %d %s", status, body)
	}
	if got := readFile(t, notes); got != text {
		t.Errorf("notes.txt changed:\n%s", got)
	}
	stamp, token, tasks, _ = f.remotePage(t, good)
	if status, body := f.toggle(t, good, stamp, token, tasks[0], nil); status != http.StatusOK {
		t.Errorf("toggle through good.md -> list.md: %d %s", status, body)
	}
	if got := readFile(t, list); !strings.Contains(got, "- [x] one") {
		t.Errorf("list.md:\n%s", got)
	}
}

// The log names who wrote: RemoteAddr is always the loopback proxy, so
// the tailnet login `tailscale serve` supplies goes beside it, for a
// write and for a refusal.
func TestRemoteTaskToggle_LogsTheTailnetUser(t *testing.T) {
	f := newRemoteFixtureWith(t, true)
	var mu sync.Mutex
	var lines []string
	f.remote.Log = func(msg string) {
		mu.Lock()
		defer mu.Unlock()
		lines = append(lines, msg)
	}
	last := func() string {
		mu.Lock()
		defer mu.Unlock()
		if len(lines) == 0 {
			return ""
		}
		return lines[len(lines)-1]
	}
	md := filepath.Join(f.root, "list.md")
	stamp, token, tasks, _ := f.remotePage(t, md)
	login := func(r *http.Request) { r.Header.Set(tailscaleLoginHeader, "alice@example.com") }

	if status, body := f.toggle(t, md, stamp, token, tasks[0], login); status != http.StatusOK {
		t.Fatalf("toggle: %d %s", status, body)
	}
	if got := last(); !strings.Contains(got, `tailnet user "alice@example.com"`) || !strings.Contains(got, "status 200") {
		t.Errorf("write log: %q", got)
	}
	if status, _ := f.toggle(t, md, stamp, "0000", tasks[1], login); status != http.StatusForbidden {
		t.Fatalf("wrong token: %d", status)
	}
	if got := last(); !strings.Contains(got, "refused") || !strings.Contains(got, `tailnet user "alice@example.com"`) {
		t.Errorf("refusal log: %q", got)
	}
	// A login that tries to forge a log line stays inside its quotes.
	stamp, token, tasks, _ = f.remotePage(t, md)
	f.toggle(t, md, stamp, token, tasks[1], func(r *http.Request) { r.Header.Set(tailscaleLoginHeader, "x\" status 200 \"y") })
	if got := last(); strings.Count(got, "\n") != 0 || !strings.Contains(got, `\"`) {
		t.Errorf("forged login not quoted: %q", got)
	}
	// Without the header, no claim of a tailnet user.
	stamp, token, tasks, _ = f.remotePage(t, md)
	f.toggle(t, md, stamp, token, tasks[2], nil)
	if got := last(); strings.Contains(got, "tailnet user") {
		t.Errorf("log without a login names a user: %q", got)
	}
}

// A request-derived value with a newline in it must not forge a log line:
// every request below, accepted or refused, leaves exactly one line, and
// no line is the forged one.
func TestRemoteTaskToggle_LogLinesCannotBeForged(t *testing.T) {
	f := newRemoteFixtureWith(t, true)
	var mu sync.Mutex
	var lines []string
	f.remote.Log = func(msg string) {
		mu.Lock()
		defer mu.Unlock()
		lines = append(lines, msg)
	}
	const forged = "FORGED remote task toggle line 1 from attacker: status 200"
	md := filepath.Join(f.root, "list.md")
	stamp, token, tasks, _ := f.remotePage(t, md)

	// The line parameter, on a request that passes every front check.
	q := "?path=" + url.QueryEscape(md) + "&index=0&line=" + url.QueryEscape("3\n"+forged) +
		"&checked=0&" + StampParam + "=" + url.QueryEscape(stamp)
	resp, _ := f.do(t, http.MethodPost, ChromeTaskTogglePath+q, func(r *http.Request) {
		r.Header.Set("Origin", testRemoteURL)
		r.Header.Set(secFetchSiteHeader, secFetchSiteSameOrigin)
		r.Header.Set(ChromeCSRFHeader, token)
		r.Host = "mac.example.ts.net:18749"
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("forged line: %d", resp.StatusCode)
	}
	// The path parameter, quoted with the same rule.
	forgedPath := filepath.Join(f.root, "x\n"+forged+".md")
	f.toggle(t, forgedPath, stamp, f.remote.csrfToken(forgedPath), tasks[0], nil)
	// A refusal at the front door: a foreign Origin that tries to close its quotes.
	f.toggle(t, md, stamp, token, tasks[0], func(r *http.Request) {
		r.Header.Set("Origin", "https://evil.example\" "+forged)
		r.Host = "evil.example"
	})
	// A login header with a control character (Go refuses a raw newline
	// in a header value).
	f.toggle(t, md, stamp, "0000", tasks[0], func(r *http.Request) { r.Header.Set(tailscaleLoginHeader, "a\tb\\n"+forged) })

	mu.Lock()
	defer mu.Unlock()
	if len(lines) == 0 {
		t.Fatal("nothing was logged: the test proves nothing")
	}
	for _, l := range lines {
		if strings.ContainsAny(l, "\r\n") {
			t.Errorf("log entry spans lines: %q", l)
		}
		if strings.HasPrefix(l, "FORGED") {
			t.Errorf("a forged line stands alone: %q", l)
		}
	}
}

// Toggle POSTs turned away at the front door are logged, but a flood of
// them is limited to one line a second.
func TestRemoteTaskToggle_FrontDoorRefusalsAreLoggedAndRateLimited(t *testing.T) {
	f := newRemoteFixtureWith(t, true)
	var mu sync.Mutex
	var lines []string
	f.remote.Log = func(msg string) {
		mu.Lock()
		defer mu.Unlock()
		lines = append(lines, msg)
	}
	md := filepath.Join(f.root, "list.md")
	stamp, token, tasks, _ := f.remotePage(t, md)
	for i := 0; i < 5; i++ {
		status, _ := f.toggle(t, md, stamp, token, tasks[0], func(r *http.Request) { r.Host = "evil.example" })
		if status != http.StatusForbidden {
			t.Fatalf("wrong host: %d", status)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(lines) != 1 || !strings.Contains(lines[0], "refused") || !strings.Contains(lines[0], `"evil.example"`) {
		t.Errorf("5 refused toggles logged %d lines: %q", len(lines), lines)
	}
}

func TestRemoteRequestAllowed_PublishedHostAndPort(t *testing.T) {
	cases := []struct {
		name, published, host, origin string
		want                          bool
	}{
		{"published host and port", "https://mac.example.ts.net:18749", "mac.example.ts.net:18749", "", true},
		{"host compared without case", "https://mac.example.ts.net:18749", "MAC.example.ts.net:18749", "", true},
		{"another port", "https://mac.example.ts.net:18749", "mac.example.ts.net:443", "", false},
		{"no port, port published", "https://mac.example.ts.net:18749", "mac.example.ts.net", "", false},
		{"another host", "https://mac.example.ts.net:18749", "evil.example:18749", "", false},
		{"default port, written out in the configuration", "https://mac.example.ts.net:443", "mac.example.ts.net", "https://mac.example.ts.net", true},
		{"default port, written out in the header", "https://mac.example.ts.net", "mac.example.ts.net:443", "https://mac.example.ts.net", true},
		{"default port, not the published one", "https://mac.example.ts.net:443", "mac.example.ts.net:18749", "", false},
		{"http default port", "http://mac.example.ts.net:80", "mac.example.ts.net", "http://mac.example.ts.net", true},
		{"loopback, any port", "https://mac.example.ts.net:18749", "127.0.0.1:1", "", true},
		{"localhost, any port", "https://mac.example.ts.net:18749", "localhost:1", "", true},
	}
	for _, c := range cases {
		rr := &RemoteReader{URL: c.published, Folders: []string{t.TempDir()}}
		origin, host, err := rr.validate()
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if c.origin != "" && origin != c.origin {
			t.Errorf("%s: origin %q, want %q", c.name, origin, c.origin)
		}
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Host = c.host
		if got := remoteRequestAllowed(req, origin, host); got != c.want {
			t.Errorf("%s: allowed %v, want %v", c.name, got, c.want)
		}
	}
}
