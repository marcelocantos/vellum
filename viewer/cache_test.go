// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package viewer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/marcelocantos/vellum/convert"
)

func TestPruneCache_TempCutoff(t *testing.T) {
	t.Run("cutoff", func(t *testing.T) {
		if cacheTempCutoff != time.Hour {
			t.Fatalf("row cutoff: cacheTempCutoff = %s, want 1h0m0s", cacheTempCutoff)
		}
	})

	// Age is measured from the mtime the filesystem stored, so the
	// boundary does not depend on timestamp rounding.
	rows := []struct {
		name string
		age  time.Duration
		gone bool
	}{
		{"younger than cutoff survives", cacheTempCutoff - time.Nanosecond, false},
		{"at cutoff survives", cacheTempCutoff, false},
		{"older than cutoff is removed", cacheTempCutoff + time.Nanosecond, true},
	}
	// Names match the temps renderMarkdown and writeCachedFragment create.
	temps := []string{
		"frag-diagram.123456.tmp",
		"0123456789abcdef.html.123456.tmp",
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			for _, name := range temps {
				t.Run(name, func(t *testing.T) {
					pruneTempRow(t, name, row.age, row.gone)
				})
			}
		})
	}

	t.Run("open temp still being written survives", func(t *testing.T) {
		dir := t.TempDir()
		keep := filepath.Join(dir, "keep.html")
		if err := os.WriteFile(keep, []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
		f, err := os.CreateTemp(dir, "frag-open.*.tmp")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.Close() })
		if _, err := f.WriteString("partial"); err != nil {
			t.Fatal(err)
		}
		if err := f.Sync(); err != nil {
			t.Fatal(err)
		}
		st, err := f.Stat()
		if err != nil {
			t.Fatal(err)
		}
		if err := pruneCache(dir, keep, -1, -1, st.ModTime()); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(f.Name()); err != nil {
			t.Fatalf("row open temp still being written survives: %v", err)
		}
		if _, err := f.WriteString("-rest"); err != nil {
			t.Fatalf("row open temp still being written survives: write after prune: %v", err)
		}
	})

	t.Run("size cap leaves a young temp", func(t *testing.T) {
		dir := t.TempDir()
		name := "0123456789abcdef.html.999.tmp"
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, bytes.Repeat([]byte("x"), 1000), 0o644); err != nil {
			t.Fatal(err)
		}
		st, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		keep := filepath.Join(dir, "keep.html")
		if err := os.WriteFile(keep, []byte("keep-bytes"), 0o644); err != nil {
			t.Fatal(err)
		}
		// Temp is younger than the cutoff and older than keep, and the
		// directory is over the cap. A size pass that still considers
		// the temp deletes it; the age rule must have already set it aside.
		now := st.ModTime().Add(cacheTempCutoff - time.Second)
		if err := os.Chtimes(keep, now, now); err != nil {
			t.Fatal(err)
		}
		if err := pruneCache(dir, keep, 1, -1, now); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("row size cap leaves a young temp: %v", err)
		}
		if _, err := os.Stat(keep); err != nil {
			t.Fatalf("row size cap leaves a young temp: keep removed: %v", err)
		}
	})
}

func pruneTempRow(t *testing.T, name string, age time.Duration, gone bool) {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("partial"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(dir, "keep.html")
	if err := os.WriteFile(keep, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := pruneCache(dir, keep, -1, -1, st.ModTime().Add(age)); err != nil {
		t.Fatal(err)
	}
	_, err = os.Stat(p)
	if gone {
		if !os.IsNotExist(err) {
			t.Fatalf("row %s: temp still present (%v)", t.Name(), err)
		}
		return
	}
	if err != nil {
		t.Fatalf("row %s: temp removed: %v", t.Name(), err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "partial" {
		t.Fatalf("row %s: temp bytes %q", t.Name(), b)
	}
}

func TestOverlappingMarkdownCacheMisses(t *testing.T) {
	dir := t.TempDir()
	md := filepath.Join(dir, "doc.md")
	if err := os.WriteFile(md, []byte("# doc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cacheDir := filepath.Join(dir, "cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cachePath := filepath.Join(cacheDir, cacheName(md, ".html"))
	info, err := os.Stat(md)
	if err != nil {
		t.Fatal(err)
	}
	prefix := []byte("<!--vellum-source " + stampFormat + " " + taskStamp(info, []byte("# doc\n")) + "-->\n")
	// A miss that still writes the fixed cachePath+".tmp" fails here
	// instead of racing the other miss on that name.
	if err := os.Mkdir(cachePath+".tmp", 0o755); err != nil {
		t.Fatal(err)
	}

	const n = 4096
	bodyA := "<p>" + strings.Repeat("A", n) + "</p>"
	bodyB := "<p>" + strings.Repeat("B", n) + "</p>"

	var mu sync.Mutex
	waiting := 0
	bothIn := make(chan struct{})
	release := make(chan struct{})
	s := &Server{
		CacheDir: cacheDir,
		Roots:    []string{dir},
		RenderFile: func(context.Context, string, *convert.Options) (string, []string, error) {
			mu.Lock()
			waiting++
			mine := waiting
			if waiting == 2 {
				close(bothIn)
			}
			mu.Unlock()
			<-bothIn
			<-release
			if mine == 1 {
				return bodyA, nil, nil
			}
			return bodyB, nil, nil
		},
	}

	type result struct {
		shell []byte
		err   error
	}
	results := make(chan result, 2)
	for range 2 {
		go func() {
			shell, _, err := s.cachedHTML(context.Background(), md)
			results <- result{shell, err}
		}()
	}

	select {
	case <-bothIn:
	case <-time.After(5 * time.Second):
		t.Fatal("renders did not overlap")
	}

	var bad atomic.Value
	stop := make(chan struct{})
	var readers sync.WaitGroup
	readers.Add(1)
	go func() {
		defer readers.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			b, err := os.ReadFile(cachePath)
			if err != nil {
				continue
			}
			body, ok := bytes.CutPrefix(b, prefix)
			if !ok || (!bytes.Equal(body, []byte(bodyA)) && !bytes.Equal(body, []byte(bodyB))) {
				bad.Store(len(b))
				return
			}
		}
	}()

	close(release)
	var got [2]result
	for i := range got {
		select {
		case got[i] = <-results:
		case <-time.After(5 * time.Second):
			close(stop)
			readers.Wait()
			t.Fatal("render did not finish")
		}
	}
	close(stop)
	readers.Wait()

	for i, g := range got {
		if g.err != nil {
			t.Fatalf("render %d: %v", i, g.err)
		}
		if !bytes.Equal(g.shell, []byte(bodyA)) && !bytes.Equal(g.shell, []byte(bodyB)) {
			t.Fatalf("render %d returned %d bytes, not one complete body", i, len(g.shell))
		}
	}
	final, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	final, stamped := bytes.CutPrefix(final, prefix)
	if !stamped || (!bytes.Equal(final, []byte(bodyA)) && !bytes.Equal(final, []byte(bodyB))) {
		t.Fatalf("cache path holds %d bytes, not one complete render", len(final))
	}
	if v := bad.Load(); v != nil {
		t.Fatalf("reader saw a splice or short write (%d bytes)", v.(int))
	}

	hits := s.ConvertCount.Load()
	shell, _, err := s.cachedHTML(context.Background(), md)
	if err != nil {
		t.Fatal(err)
	}
	if s.ConvertCount.Load() != hits {
		t.Fatalf("cache hit rendered again (%d -> %d)", hits, s.ConvertCount.Load())
	}
	if !bytes.Equal(shell, final) {
		t.Fatal("cache hit did not serve the cached HTML")
	}
}

func fakePDF(mark byte) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	b.Write(bytes.Repeat([]byte{mark}, 128))
	b.WriteString("\n%%EOF\n")
	return b.Bytes()
}

func TestOverlappingPDFCacheMisses(t *testing.T) {
	dir := t.TempDir()
	md := filepath.Join(dir, "report.md")
	if err := os.WriteFile(md, []byte("# Report\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cacheDir := filepath.Join(dir, "cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cachePath := filepath.Join(cacheDir, cacheName(md, ".pdf"))
	pdfA := fakePDF('A')
	pdfB := fakePDF('B')

	var mu sync.Mutex
	var outs []string
	arrived := 0
	ready := make(chan struct{})
	hold := make(chan struct{})
	var holdOnce sync.Once
	release := func() { holdOnce.Do(func() { close(hold) }) }

	s := &Server{
		CacheDir: cacheDir,
		Roots:    []string{dir},
		ConvertPDF: func(_ context.Context, _, out string) error {
			mu.Lock()
			outs = append(outs, out)
			mine := len(outs)
			mu.Unlock()

			body := pdfA
			if mine == 2 {
				body = pdfB
			}
			f, err := os.OpenFile(out, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
			if err != nil {
				return err
			}
			if _, err := f.Write(body[:8]); err != nil {
				f.Close()
				return err
			}
			if err := f.Sync(); err != nil {
				f.Close()
				return err
			}
			mu.Lock()
			arrived++
			if arrived == 2 {
				close(ready)
			}
			mu.Unlock()
			select {
			case <-ready:
			case <-hold:
			}
			<-hold
			if _, err := f.Write(body[8:]); err != nil {
				f.Close()
				return err
			}
			return f.Close()
		},
	}
	ts := startTestServer(t, s)
	t.Cleanup(release)

	u := ts.URL + ChromePDFPath + "?path=" + url.QueryEscape(md)
	type httpResult struct {
		body []byte
		code int
		err  error
	}
	results := make(chan httpResult, 2)
	for range 2 {
		go func() {
			resp, err := http.Get(u)
			if err != nil {
				results <- httpResult{err: err}
				return
			}
			b, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			results <- httpResult{body: b, code: resp.StatusCode, err: err}
		}()
	}

	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		release()
		t.Fatal("pdf renders did not overlap")
	}

	mu.Lock()
	gotOuts := append([]string(nil), outs...)
	mu.Unlock()
	if len(gotOuts) != 2 {
		release()
		t.Fatalf("ConvertPDF calls = %d, want 2", len(gotOuts))
	}
	if gotOuts[0] == gotOuts[1] {
		t.Errorf("overlapping misses write %s at the same time", gotOuts[0])
	}
	for _, out := range gotOuts {
		if out == cachePath {
			t.Errorf("engine was given the served path %s", cachePath)
		}
	}
	if b, err := os.ReadFile(cachePath); err == nil && !bytes.Equal(b, pdfA) && !bytes.Equal(b, pdfB) {
		t.Errorf("reader saw %d bytes of the served path while the engine was writing", len(b))
	} else if err != nil && !os.IsNotExist(err) {
		t.Errorf("reading served path: %v", err)
	}
	if err := pruneCache(cacheDir, cachePath, -1, -1, time.Now()); err != nil {
		t.Error(err)
	}
	for _, out := range gotOuts {
		if _, err := os.Stat(out); err != nil {
			t.Errorf("in-flight render file removed: %s: %v", out, err)
		}
	}

	release()
	for i := range 2 {
		select {
		case r := <-results:
			if r.err != nil {
				t.Fatalf("response %d: %v", i, r.err)
			}
			if r.code != http.StatusOK {
				t.Fatalf("response %d: status %d: %s", i, r.code, r.body)
			}
			if !bytes.Equal(r.body, pdfA) && !bytes.Equal(r.body, pdfB) {
				t.Fatalf("response %d is %d bytes, not one complete PDF", i, len(r.body))
			}
		case <-time.After(5 * time.Second):
			t.Fatal("pdf response did not finish")
		}
	}

	resp, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	hit, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("cache hit status %d: %s", resp.StatusCode, hit)
	}
	if !bytes.Equal(hit, pdfA) && !bytes.Equal(hit, pdfB) {
		t.Fatalf("cache hit served %d bytes, not the stored PDF", len(hit))
	}
	mu.Lock()
	calls := len(outs)
	mu.Unlock()
	if calls != 2 {
		t.Fatalf("cache hit ran the engine (%d calls)", calls)
	}

	// Abandoned temps are still pruned; a temp younger than the cutoff is not.
	old := filepath.Join(cacheDir, "abandoned.pdf.1.tmp")
	young := filepath.Join(cacheDir, "young.pdf.2.tmp")
	if err := os.WriteFile(old, []byte("partial"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(young, []byte("partial"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(old)
	if err != nil {
		t.Fatal(err)
	}
	now := st.ModTime().Add(cacheTempCutoff + time.Nanosecond)
	if err := os.Chtimes(young, now, now); err != nil {
		t.Fatal(err)
	}
	if err := pruneCache(cacheDir, cachePath, -1, -1, now); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("abandoned temp still present: %v", err)
	}
	if _, err := os.Stat(young); err != nil {
		t.Fatalf("young temp removed: %v", err)
	}
	if cached, err := os.ReadFile(cachePath); err != nil || (!bytes.Equal(cached, pdfA) && !bytes.Equal(cached, pdfB)) {
		t.Fatalf("prune disturbed the cached PDF: %v (%d bytes)", err, len(cached))
	}
}

// TestOverlappingCLIRenderAndReader: View's PDF path shares the cache
// file an HTTP download serves. A reader during the render must see a
// complete PDF, the previous one or the finished one.
func TestOverlappingCLIRenderAndReader(t *testing.T) {
	dir := t.TempDir()
	md := filepath.Join(dir, "report.md")
	if err := os.WriteFile(md, []byte("# Report\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	abs, err := filepath.Abs(md)
	if err != nil {
		t.Fatal(err)
	}
	cacheDir := filepath.Join(dir, "cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cachePath := filepath.Join(cacheDir, cacheName(abs, ".pdf"))
	pdfA := fakePDF('A')
	pdfB := fakePDF('B')
	if err := os.WriteFile(cachePath, pdfA, 0o644); err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{})
	hold := make(chan struct{})
	var holdOnce sync.Once
	release := func() { holdOnce.Do(func() { close(hold) }) }
	t.Cleanup(release)

	var outPath string
	errc := make(chan error, 1)
	go func() {
		_, viewErr := View(context.Background(), abs, &ViewOptions{
			Format:   FormatPDF,
			CacheDir: cacheDir,
			Open:     func(string) error { return nil },
			Convert: func(_ context.Context, _, out string) error {
				outPath = out
				f, err := os.OpenFile(out, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
				if err != nil {
					return err
				}
				if _, err := f.Write(pdfB[:8]); err != nil {
					f.Close()
					return err
				}
				if err := f.Sync(); err != nil {
					f.Close()
					return err
				}
				close(started)
				<-hold
				if _, err := f.Write(pdfB[8:]); err != nil {
					f.Close()
					return err
				}
				return f.Close()
			},
		})
		errc <- viewErr
	}()

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		release()
		t.Fatal("CLI render did not start")
	}

	if outPath == cachePath {
		t.Errorf("CLI render wrote the served path %s", cachePath)
	}
	got, err := os.ReadFile(cachePath)
	if err != nil {
		t.Errorf("reading served path: %v", err)
	} else if !bytes.Equal(got, pdfA) && !bytes.Equal(got, pdfB) {
		t.Errorf("reader saw %d bytes of the served path while the engine was writing", len(got))
	}

	release()
	select {
	case err := <-errc:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("CLI render did not finish")
	}
	final, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(final, pdfB) {
		t.Fatalf("cache path holds %d bytes, want the finished PDF", len(final))
	}
	if outPath != "" {
		if _, err := os.Stat(outPath); !os.IsNotExist(err) {
			t.Fatalf("temp still present after rename: %v", err)
		}
	}
}

func TestCLIRenderFailureRemovesTemp(t *testing.T) {
	dir := t.TempDir()
	md := filepath.Join(dir, "report.md")
	if err := os.WriteFile(md, []byte("# Report\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	abs, err := filepath.Abs(md)
	if err != nil {
		t.Fatal(err)
	}
	cacheDir := filepath.Join(dir, "cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cachePath := filepath.Join(cacheDir, cacheName(abs, ".pdf"))
	pdfA := fakePDF('A')
	if err := os.WriteFile(cachePath, pdfA, 0o644); err != nil {
		t.Fatal(err)
	}

	_, err = View(context.Background(), abs, &ViewOptions{
		Format:   FormatPDF,
		CacheDir: cacheDir,
		Open:     func(string) error { return nil },
		Convert: func(_ context.Context, _, out string) error {
			if err := os.WriteFile(out, []byte("partial"), 0o644); err != nil {
				return err
			}
			return errors.New("engine failed")
		},
	})
	if err == nil || !strings.Contains(err.Error(), "engine failed") {
		t.Fatalf("View err = %v, want engine failed", err)
	}
	got, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, pdfA) {
		t.Fatalf("failed render replaced the cache with %d bytes", len(got))
	}
	dents, err := os.ReadDir(cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range dents {
		if strings.HasSuffix(d.Name(), ".tmp") {
			t.Fatalf("temp left behind: %s", d.Name())
		}
	}
}
