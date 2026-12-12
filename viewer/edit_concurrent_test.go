// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package viewer

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marcelocantos/vellum/convert"
)

// overlapAtWrite starts first and holds it inside writeServed: the stamp
// check has passed and the file has not been replaced. It then starts
// second.
//
// first is already inside writeServed before second starts, so a held
// writeMu belongs to first, not to second. TryLock is the observation.
//
// If the PUT does not hold writeMu, second is held in the same window
// before either write. Both passed one stamp. A sleep is not involved:
// second's arrival is the channel send from WriteFile, and the file is
// still the original until release.
//
// If the PUT holds writeMu, second cannot pass the check until the PUT
// writes. Releasing the PUT lets exactly one commit.
func overlapAtWrite(t *testing.T, s *Server, startFirst, startSecond func()) {
	t.Helper()
	release := make(chan struct{})
	var once sync.Once
	closeRelease := func() { once.Do(func() { close(release) }) }
	t.Cleanup(closeRelease)

	arrived := make(chan struct{}, 2)
	s.WriteFile = func(p string, data []byte) error {
		arrived <- struct{}{}
		<-release
		if err := os.WriteFile(p, data, 0o644); err != nil {
			return err
		}
		// A same-size write (a task marker flip) still has to move the
		// stamp, whatever the filesystem's clock resolution.
		info, err := os.Stat(p)
		if err != nil {
			return err
		}
		later := info.ModTime().Add(time.Second)
		return os.Chtimes(p, later, later)
	}

	startFirst()
	waitWrite(t, arrived)
	if s.writeMu.TryLock() {
		s.writeMu.Unlock()
		startSecond()
		waitWrite(t, arrived)
	} else {
		startSecond()
	}
	closeRelease()
}

func waitWrite(t *testing.T, arrived <-chan struct{}) {
	t.Helper()
	<-arrived
}

type writerOutcome struct {
	name, payload string
	code          int
	body, stamp   string
	err           error
}

func startWriter(wg *sync.WaitGroup, out chan<- writerOutcome, o writerOutcome, req *http.Request) {
	wg.Add(1)
	go func() {
		defer wg.Done()
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			o.err = err
			out <- o
			return
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		o.code = resp.StatusCode
		o.body = string(data)
		o.stamp = resp.Header.Get(StampHeader)
		out <- o
	}()
}

func editRaceDoc(t *testing.T, content string) (string, *Server, *httptest.Server) {
	t.Helper()
	dir := t.TempDir()
	md := filepath.Join(dir, "doc.md")
	if err := os.WriteFile(md, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Server{CacheDir: filepath.Join(dir, "cache"), Roots: []string{dir}}
	return md, s, startTestServer(t, s)
}

func putEdit(u, stamp, body string) (*http.Request, error) {
	req, err := http.NewRequest(http.MethodPut, u, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set(StampHeader, stamp)
	return req, nil
}

// One stamp, two writers, real HTTP. Exactly one commit; the other is the
// handler's existing 409 and names the winner's stamp. The file is the
// winner's bytes.
func TestEdit_OverlappingWritersOnOneStamp(t *testing.T) {
	t.Run("two puts", func(t *testing.T) {
		const (
			src = "# old\n"
			a   = "# from A\n"
			b   = "# from B, longer\n"
		)
		md, s, ts := editRaceDoc(t, src)
		u := ts.URL + ChromeEditPath + "?path=" + url.QueryEscape(md)
		resp, _ := doEdit(t, http.MethodGet, u, "", "", nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %d", resp.StatusCode)
		}
		stamp := resp.Header.Get(StampHeader)

		var wg sync.WaitGroup
		out := make(chan writerOutcome, 2)
		start := func(name, body string) {
			t.Helper()
			req, err := putEdit(u, stamp, body)
			if err != nil {
				t.Fatal(err)
			}
			startWriter(&wg, out, writerOutcome{name: name, payload: body}, req)
		}
		overlapAtWrite(t, s, func() { start("put A", a) }, func() { start("put B", b) })
		wg.Wait()
		assertOneCommit(t, md, []writerOutcome{<-out, <-out})
	})

	// Both orderings: with the toggle parked inside writeServed, the PUT
	// arrives while the toggle holds writeMu. Dropping the toggle's own
	// lock is invisible to the PUT-first ordering.
	for _, toggleFirst := range []bool{false, true} {
		name := "put and task toggle"
		if toggleFirst {
			name = "task toggle and put"
		}
		t.Run(name, func(t *testing.T) {
			const (
				src = "- [ ] alpha\n"
				ed  = "# editor saved a longer note\n"
			)
			tasks, err := convert.Tasks([]byte(src))
			if err != nil || len(tasks) != 1 {
				t.Fatalf("tasks: %v (%d)", err, len(tasks))
			}
			toggled, err := toggleTask([]byte(src), tasks[0].Index, tasks[0].Line, tasks[0].Checked)
			if err != nil {
				t.Fatal(err)
			}
			md, s, ts := editRaceDoc(t, src)
			u := ts.URL + ChromeEditPath + "?path=" + url.QueryEscape(md)
			resp, _ := doEdit(t, http.MethodGet, u, "", "", nil)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("GET %d", resp.StatusCode)
			}
			stamp := resp.Header.Get(StampHeader)
			toggleStamp, _ := renderTasks(t, ts.URL, md)

			q := url.Values{}
			q.Set("path", md)
			q.Set("index", strconv.Itoa(tasks[0].Index))
			q.Set("line", strconv.Itoa(tasks[0].Line))
			q.Set("checked", "0")
			if tasks[0].Checked {
				q.Set("checked", "1")
			}
			q.Set(StampParam, toggleStamp)
			toggleURL := ts.URL + ChromeTaskTogglePath + "?" + q.Encode()

			var wg sync.WaitGroup
			out := make(chan writerOutcome, 2)
			startPut := func() {
				req, err := putEdit(u, stamp, ed)
				if err != nil {
					t.Fatal(err)
				}
				startWriter(&wg, out, writerOutcome{name: "put", payload: ed}, req)
			}
			startToggle := func() {
				req, err := http.NewRequest(http.MethodPost, toggleURL, nil)
				if err != nil {
					t.Fatal(err)
				}
				startWriter(&wg, out, writerOutcome{name: "toggle", payload: string(toggled)}, req)
			}
			if toggleFirst {
				overlapAtWrite(t, s, startToggle, startPut)
			} else {
				overlapAtWrite(t, s, startPut, startToggle)
			}
			wg.Wait()
			assertOneCommit(t, md, []writerOutcome{<-out, <-out})
		})
	}

	// Two clicks that both read the stamp before either write. The first
	// lands; the second is refused and its bytes are not the file.
	t.Run("two task toggles", func(t *testing.T) {
		const src = "- [ ] one\n- [ ] two\n"
		tasks, err := convert.Tasks([]byte(src))
		if err != nil || len(tasks) != 2 {
			t.Fatalf("tasks: %v (%d)", err, len(tasks))
		}
		payloads := make([]string, 2)
		for i, task := range tasks {
			out, err := toggleTask([]byte(src), task.Index, task.Line, task.Checked)
			if err != nil {
				t.Fatal(err)
			}
			payloads[i] = string(out)
		}
		md, s, ts := editRaceDoc(t, src)
		stamp, _ := renderTasks(t, ts.URL, md)

		var wg sync.WaitGroup
		out := make(chan writerOutcome, 2)
		start := func(i int) func() {
			return func() {
				q := url.Values{}
				q.Set("path", md)
				q.Set("index", strconv.Itoa(tasks[i].Index))
				q.Set("line", strconv.Itoa(tasks[i].Line))
				q.Set("checked", "0")
				q.Set(StampParam, stamp)
				req, err := http.NewRequest(http.MethodPost, ts.URL+ChromeTaskTogglePath+"?"+q.Encode(), nil)
				if err != nil {
					t.Fatal(err)
				}
				startWriter(&wg, out, writerOutcome{name: "toggle " + strconv.Itoa(i), payload: payloads[i]}, req)
			}
		}
		overlapAtWrite(t, s, start(0), start(1))
		wg.Wait()
		assertOneCommit(t, md, []writerOutcome{<-out, <-out})
	})
}

func assertOneCommit(t *testing.T, md string, got []writerOutcome) {
	t.Helper()
	var wins, losses []writerOutcome
	for _, o := range got {
		if o.err != nil {
			t.Fatalf("%s: %v", o.name, o.err)
		}
		switch o.code {
		case http.StatusOK:
			wins = append(wins, o)
		case http.StatusConflict:
			losses = append(losses, o)
		default:
			t.Fatalf("%s: status %d, want 200 or 409\n%s", o.name, o.code, o.body)
		}
	}
	if len(wins) != 1 || len(losses) != 1 {
		t.Fatalf("want one 200 and one 409, got %s and %s (%d %q / %d %q)",
			got[0].name, got[1].name, got[0].code, got[0].body, got[1].code, got[1].body)
	}
	win, lose := wins[0], losses[0]
	if win.payload == lose.payload {
		t.Fatalf("payloads are identical (%q); the winner is not observable", win.payload)
	}
	file, err := os.ReadFile(md)
	if err != nil {
		t.Fatal(err)
	}
	if string(file) != win.payload {
		t.Fatalf("file is %q, want winner %s %q (not %s)", file, win.name, win.payload, lose.name)
	}
	info, err := os.Stat(md)
	if err != nil {
		t.Fatal(err)
	}
	for _, result := range []writerOutcome{win, lose} {
		stamp := sourceStamp(info)
		if strings.HasPrefix(result.name, "toggle") {
			stamp = taskStamp(info, file)
		}
		if result.stamp != stamp || !strings.HasSuffix(strings.TrimSpace(result.body), "stamp "+stamp) {
			t.Fatalf("%s (%d) stamp header %q body %q, want file stamp %q", result.name, result.code, result.stamp, result.body, stamp)
		}
	}
}
