// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package viewer

import (
	"bytes"
	"context"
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
			if !bytes.Equal(b, []byte(bodyA)) && !bytes.Equal(b, []byte(bodyB)) {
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
	if !bytes.Equal(final, []byte(bodyA)) && !bytes.Equal(final, []byte(bodyB)) {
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
