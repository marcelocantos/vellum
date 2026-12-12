// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package viewer

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/marcelocantos/vellum/internal/rasterfit"
)

// Standalone rasters are pending on the first page (OCR has not run),
// then fitted from the measurement: small text grows, tiny text stops at
// 2:1, large text stays at its natural width, a photo is not resized.
// The measurement is reused only while the image bytes match.
func TestRasterFigure_ScaleCacheAndCap(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "docs")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	small := write("small.png", "small")
	stamp := time.Unix(1700000000, 0)
	if err := os.Chtimes(small, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	write("tiny.png", "tiny")
	write("large.png", "large")
	write("photo.png", "photo")
	write("retina@2x.png", "retina")
	write("bad.png", "bad")
	write("inline.png", "inline")
	write("sized.png", "sized")
	write("secret.png", "secret")
	if err := os.WriteFile(filepath.Join(base, "outside.png"), []byte("small"), 0o644); err != nil {
		t.Fatal(err)
	}
	md := filepath.Join(dir, "doc.md")
	doc := "# Raster\n\n![small](small.png)\n\n![tiny](tiny.png)\n\n![large](large.png)\n\n![photo](photo.png)\n\n" +
		"![retina](retina@2x.png)\n\n" +
		"![invalid](bad.png)\n\n" +
		"A sentence with ![in](inline.png) inside.\n\n" +
		"<p><img src=\"tiny.png\" alt=\"sized\" width=\"80\"></p>\n\n" +
		"<p><img src=\"sized.png\" alt=\"also sized\" width=\"80\"></p>\n\n" +
		"<p><img src=\"../outside.png\" alt=\"out\"></p>\n"
	if err := os.WriteFile(md, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}

	var calls, imageOpens atomic.Int32
	s := &Server{CacheDir: filepath.Join(base, "cache"), Roots: []string{dir}}
	s.beforeOpen = func(path string) {
		if rasterfit.IsRaster(path) {
			imageOpens.Add(1)
		}
	}
	s.RecognizeRaster = func(data []byte) (float64, float64, []rasterfit.Line, error) {
		calls.Add(1)
		switch string(data) {
		case "small":
			return 400, 100, []rasterfit.Line{{Height: 8, Chars: 40}}, nil
		case "tiny":
			return 400, 80, []rasterfit.Line{{Height: 4, Chars: 20}}, nil
		case "large":
			return 400, 100, []rasterfit.Line{{Height: 20, Chars: 30}}, nil
		case "photo":
			return 280, 160, nil, nil
		case "retina":
			return 400, 100, []rasterfit.Line{{Height: 8, Chars: 24}}, nil
		case "other":
			return 400, 100, nil, nil
		case "bad":
			return 0, 0, nil, rasterfit.ErrUnavailable
		default:
			t.Errorf("recognised %q", data)
			return 0, 0, nil, rasterfit.ErrUnavailable
		}
	}
	ts := startTestServer(t, s)
	article := func(page string) string {
		t.Helper()
		start, end := strings.Index(page, "<article"), strings.Index(page, "</article>")
		if start < 0 || end < start {
			t.Fatalf("no article:\n%s", page)
		}
		return page[start:end]
	}
	_, _, page := getText(t, ViewURL(ts.URL, md))
	body := article(page)
	if n := strings.Count(body, " "+fitPendingAttr+`=""`); n != 7 {
		t.Fatalf("%d pending images, want the seven standalone rasters:\n%s", n, body)
	}
	if imageOpens.Load() != 0 || calls.Load() != 0 {
		t.Fatalf("first page opened %d rasters and ran OCR %d times", imageOpens.Load(), calls.Load())
	}
	if strings.Contains(body, `alt="sized" data-vellum-fit-pending`) || strings.Contains(body, `width="80" data-vellum-fit-pending`) {
		t.Fatal("an author-sized image was marked pending")
	}

	ask := func(src string) (int, map[string]float64) {
		t.Helper()
		u := ts.URL + ChromeSVGFitPath + "?path=" + url.QueryEscape(md) + "&src=" + url.QueryEscape(src)
		req, _ := http.NewRequest(http.MethodGet, u, nil)
		req.Header.Set(secFetchSiteHeader, secFetchSiteSameOrigin)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var got map[string]float64
		if resp.StatusCode == http.StatusOK {
			if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
				t.Fatal(err)
			}
		}
		return resp.StatusCode, got
	}
	near := func(got, want float64) bool { return got > want-0.02 && got < want+0.02 }
	status, got := ask("small.png")
	if status != http.StatusOK || !near(got["natural"], 400) || !near(got["ems"], 37.5) {
		t.Fatalf("small: %d %v, want 400px at 37.5em", status, got)
	}
	status, got = ask("tiny.png")
	if status != http.StatusOK || !near(got["natural"], 400) || !near(got["ems"], 50) {
		t.Fatalf("tiny: %d %v, want the 2:1 cap at 50em", status, got)
	}
	status, got = ask("large.png")
	if status != http.StatusOK || !near(got["natural"], 400) || !near(got["ems"], 15) {
		t.Fatalf("large: %d %v, want 15em, under the natural width", status, got)
	}
	if status, _ := ask("photo.png"); status != http.StatusNoContent {
		t.Fatalf("photo: %d, want 204", status)
	}
	status, got = ask("retina@2x.png")
	if status != http.StatusOK || !near(got["natural"], 200) || !near(got["ems"], 25) {
		t.Fatalf("2x image: %d %v, want 200 CSS px capped at 25em", status, got)
	}
	if status, _ := ask("bad.png"); status != http.StatusNoContent {
		t.Fatalf("OCR failure: %d, want 204", status)
	}
	if status, _ := ask("../outside.png"); status != http.StatusNoContent {
		t.Fatalf("outside the served folders: %d, want 204", status)
	}
	if calls.Load() != 6 {
		t.Fatalf("OCR ran %d times, want 6", calls.Load())
	}
	if _, _ = ask("small.png"); calls.Load() != 6 {
		t.Fatalf("cached image recognised again (%d)", calls.Load())
	}
	for _, src := range []string{"secret.png", "inline.png", "sized.png"} {
		if status, _ := ask(src); status != http.StatusBadRequest || calls.Load() != 6 {
			t.Fatalf("ineligible %s: status %d calls %d", src, status, calls.Load())
		}
	}

	opens := imageOpens.Load()
	_, _, page = getText(t, ViewURL(ts.URL, md))
	body = article(page)
	if strings.Contains(body, fitNaturalVar) || calls.Load() != 6 || imageOpens.Load() != opens {
		t.Fatalf("second page opened or sized images before the fit request:\n%s", body)
	}

	// The embedded page asks with the rewritten src and reuses the stamp.
	embedded := httptest.NewServer(s.T3Handler())
	t.Cleanup(embedded.Close)
	tokenSrc := "../f/" + t3Token(small)
	u := embedded.URL + ChromeSVGFitPath + "?path=" + url.QueryEscape(md) + "&src=" + url.QueryEscape(tokenSrc)
	resp, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var again map[string]float64
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("embedded fit: %d", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(&again); err != nil {
		t.Fatal(err)
	}
	if !near(again["natural"], 400) || !near(again["ems"], 37.5) || calls.Load() != 6 {
		t.Fatalf("embedded fit %v calls %d", again, calls.Load())
	}

	// Preserve the original stamp so a path + size + mtime key would
	// return the old scale instead of the new image with no text.
	if err := os.WriteFile(small, []byte("other"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(small, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if status, _ := ask("small.png"); status != http.StatusNoContent || calls.Load() != 7 {
		t.Fatalf("same-stamp replacement: status %d calls %d, want 204 and seven calls", status, calls.Load())
	}
}

// The shipped sanitiser drops srcset and inline sizes. A 2x descriptor
// still halves the CSS size, an explicit 1x beats an @2x file name, an
// inline width or height is not enlarged, and a container-bound style
// still grows. This is the cv 2637 probe.
func TestRasterFigure_SrcsetDensityAndAuthorStyle(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"small.png", "tiny.png", "shot@2x.png", "fluid.png", "tall.png"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	md := filepath.Join(dir, "doc.md")
	doc := "<p><img src=\"small.png\" alt=\"responsive\" srcset=\"small.png 2x\"></p>\n\n" +
		"<p><img src=\"tiny.png\" alt=\"authored\" style=\"width: 128px\"></p>\n\n" +
		"<p><img src=\"shot@2x.png\" alt=\"explicit\" srcset=\"shot@2x.png 1x\"></p>\n\n" +
		"<p><img src=\"fluid.png\" alt=\"fluid\" style=\"max-width: 100%; height: auto\"></p>\n\n" +
		"<p><img src=\"tall.png\" alt=\"tall\" style=\"height: 40px\"></p>\n"
	if err := os.WriteFile(md, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	s := &Server{CacheDir: filepath.Join(dir, "cache"), Roots: []string{dir}}
	s.RecognizeRaster = func(data []byte) (float64, float64, []rasterfit.Line, error) {
		calls.Add(1)
		switch string(data) {
		case "small.png", "shot@2x.png", "fluid.png":
			return 400, 100, []rasterfit.Line{{Height: 8, Chars: 40}}, nil
		case "tiny.png", "tall.png":
			t.Errorf("measured an author-sized image %q", data)
			return 400, 80, []rasterfit.Line{{Height: 4, Chars: 20}}, nil
		default:
			t.Errorf("recognised %q", data)
			return 0, 0, nil, rasterfit.ErrUnavailable
		}
	}
	ts := startTestServer(t, s)
	_, _, page := getText(t, ViewURL(ts.URL, md))
	start, end := strings.Index(page, "<article"), strings.Index(page, "</article>")
	if start < 0 || end < start {
		t.Fatalf("no article:\n%s", page)
	}
	body := page[start:end]
	tag := func(alt string) string {
		t.Helper()
		needle := `alt="` + alt + `"`
		i := strings.Index(body, needle)
		if i < 0 {
			t.Fatalf("no %s:\n%s", alt, body)
		}
		from := strings.LastIndex(body[:i], "<img")
		rel := strings.Index(body[i:], ">")
		if from < 0 || rel < 0 {
			t.Fatalf("broken %s tag:\n%s", alt, body)
		}
		return body[from : i+rel+1]
	}
	responsive, authored := tag("responsive"), tag("authored")
	explicit, fluid, tall := tag("explicit"), tag("fluid"), tag("tall")
	if strings.Contains(body, "srcset") || strings.Contains(body, "128px") || strings.Contains(body, "40px") || strings.Contains(body, "max-width") {
		t.Fatalf("srcset or a sizing style reached the page:\n%s", body)
	}
	if !strings.Contains(responsive, `data-vellum-density="2"`) || !strings.Contains(responsive, rasterPendingAttr) {
		t.Fatalf("2x image: %s", responsive)
	}
	if !strings.Contains(authored, `data-vellum-author-sized=""`) || strings.Contains(authored, fitPendingAttr) || strings.Contains(authored, "width") {
		t.Fatalf("inline width: %s", authored)
	}
	if !strings.Contains(explicit, `data-vellum-density="1"`) || !strings.Contains(explicit, rasterPendingAttr) {
		t.Fatalf("explicit 1x: %s", explicit)
	}
	if strings.Contains(fluid, rasterfit.AuthorSizedAttr) || strings.Contains(fluid, rasterfit.DensityAttr) || !strings.Contains(fluid, rasterPendingAttr) {
		t.Fatalf("container-bound style: %s", fluid)
	}
	if !strings.Contains(tall, `data-vellum-author-sized=""`) || strings.Contains(tall, fitPendingAttr) {
		t.Fatalf("inline height: %s", tall)
	}
	if calls.Load() != 0 {
		t.Fatalf("first page ran OCR %d times", calls.Load())
	}

	ask := func(src string) (int, map[string]float64) {
		t.Helper()
		u := ts.URL + ChromeSVGFitPath + "?path=" + url.QueryEscape(md) + "&src=" + url.QueryEscape(src)
		req, _ := http.NewRequest(http.MethodGet, u, nil)
		req.Header.Set(secFetchSiteHeader, secFetchSiteSameOrigin)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var got map[string]float64
		if resp.StatusCode == http.StatusOK {
			if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
				t.Fatal(err)
			}
		}
		return resp.StatusCode, got
	}
	near := func(got, want float64) bool { return got > want-0.02 && got < want+0.02 }
	status, got := ask("small.png")
	if status != http.StatusOK || !near(got["natural"], 200) || !near(got["ems"], 25) {
		t.Fatalf("srcset 2x: %d %v, want 200 CSS px capped at 25em", status, got)
	}
	status, got = ask("shot@2x.png")
	if status != http.StatusOK || !near(got["natural"], 400) || !near(got["ems"], 37.5) {
		t.Fatalf("srcset 1x on an @2x name: %d %v, want 400 CSS px at 37.5em", status, got)
	}
	status, got = ask("fluid.png")
	if status != http.StatusOK || !near(got["natural"], 400) || !near(got["ems"], 37.5) {
		t.Fatalf("container-bound style: %d %v, want it grown to 37.5em", status, got)
	}
	for _, src := range []string{"tiny.png", "tall.png"} {
		if status, _ := ask(src); status != http.StatusBadRequest {
			t.Fatalf("author-sized %s: %d, want 400", src, status)
		}
	}
	if calls.Load() != 3 {
		t.Fatalf("OCR ran %d times, want the three unsized images", calls.Load())
	}
}

func TestRasterRequests_Bounded(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var doc strings.Builder
	names := make([]string, maxRasterFigures+1)
	for i := range names {
		names[i] = fmt.Sprintf("%d.png", i)
		fmt.Fprintf(&doc, "![image](%s)\n\n", names[i])
		if err := os.WriteFile(filepath.Join(dir, names[i]), []byte(names[i]), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	md := filepath.Join(dir, "doc.md")
	if err := os.WriteFile(md, []byte(doc.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{}, maxRasterRequests+1)
	release := make(chan struct{})
	var running sync.WaitGroup
	defer func() {
		close(release)
		running.Wait()
	}()
	s := &Server{CacheDir: filepath.Join(dir, "cache"), Roots: []string{dir}}
	lastAllowed := names[maxRasterFigures-1]
	s.RecognizeRaster = func(data []byte) (float64, float64, []rasterfit.Line, error) {
		if string(data) == lastAllowed || string(data) == names[maxRasterFigures] {
			return 400, 100, nil, nil
		}
		started <- struct{}{}
		<-release
		return 400, 100, nil, nil
	}
	handler := s.Handler()
	request := func(src, density string) int {
		w := httptest.NewRecorder()
		query := url.Values{"path": {md}, "src": {src}, "density": {density}}
		r := httptest.NewRequest(http.MethodGet, "http://localhost"+ChromeSVGFitPath+"?"+query.Encode(), nil)
		r.Header.Set(secFetchSiteHeader, secFetchSiteSameOrigin)
		handler.ServeHTTP(w, r)
		return w.Code
	}
	page := httptest.NewRecorder()
	handler.ServeHTTP(page, httptest.NewRequest(http.MethodGet, ViewURL("http://localhost", md), nil))
	if got := strings.Count(page.Body.String(), rasterPendingAttr+`="1"`); got != maxRasterFigures {
		t.Fatalf("page marked %d images, want %d", got, maxRasterFigures)
	}
	if got := request(lastAllowed, "2"); got != http.StatusBadRequest {
		t.Fatalf("density the document did not declare: %d, want 400", got)
	}
	if got := request(names[maxRasterFigures], "1"); got != http.StatusBadRequest {
		t.Fatalf("image past the document limit: %d, want 400", got)
	}
	for _, name := range names[:maxRasterRequests] {
		running.Go(func() { request(name, "1") })
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatalf("recognition did not start for %s", name)
		}
	}
	overflow := make(chan int, 1)
	running.Go(func() { overflow <- request(names[maxRasterRequests], "1") })
	select {
	case got := <-overflow:
		if got != http.StatusNoContent {
			t.Fatalf("busy OCR route: %d, want 204", got)
		}
	case <-started:
		t.Fatal("started OCR past the concurrent limit")
	case <-time.After(5 * time.Second):
		t.Fatal("busy OCR request did not finish")
	}
}
