// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package viewer

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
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
