// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package viewer

import (
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/marcelocantos/vellum/internal/rasterfit"
	"github.com/marcelocantos/vellum/internal/svgfit"
)

// A standalone PNG, JPEG or WebP is fitted like an SVG once its text
// has been measured (internal/rasterfit). Measuring is OCR, so the page
// is sent first: the image is marked pending, and chrome.js asks
// ChromeSVGFitPath after paint. The raster is opened and checked there,
// including on cache hits.

const (
	// rasterPendingAttr carries the declared density of this occurrence.
	rasterPendingAttr = "data-vellum-raster-fit-pending"
	maxRasterFigures  = 16
	maxRasterRequests = 2
	rasterCacheSize   = 128
)

// rasterRecognizer is the test stand-in for rasterfit.Recognize.
type rasterRecognizer func([]byte) (w, h float64, lines []rasterfit.Line, err error)

type rasterMemo struct {
	w, h  float64
	lines []rasterfit.Line
}

type rasterFits struct {
	active atomic.Int32
	mu     sync.Mutex
	memo   map[[sha256.Size]byte]rasterMemo
}

func (s *Server) rasterAvailable() bool {
	return s.RecognizeRaster != nil || rasterfit.Available()
}

func (s *Server) recognize(data []byte) (float64, float64, []rasterfit.Line, error) {
	if s.RecognizeRaster != nil {
		return s.RecognizeRaster(data)
	}
	return rasterfit.Recognize(data)
}

// rasterMeasured keys the private in-memory cache by the bytes sent to
// Vision. File replacement or edits that preserve metadata cannot hit it.
func (s *Server) rasterMeasured(abs string) rasterMemo {
	f, err := s.openServedFile(abs, rasterReadFlags)
	if err != nil {
		return rasterMemo{}
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > rasterfit.MaxBytes {
		return rasterMemo{}
	}
	data, err := io.ReadAll(io.LimitReader(f, rasterfit.MaxBytes+1))
	if err != nil || len(data) > rasterfit.MaxBytes {
		return rasterMemo{}
	}
	key := sha256.Sum256(data)
	cache := &s.rasters
	cache.mu.Lock()
	memo, ok := cache.memo[key]
	cache.mu.Unlock()
	if ok {
		return memo
	}

	w, h, lines, err := s.recognize(data)
	if err == nil {
		memo = rasterMemo{w: w, h: h, lines: lines}
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.memo == nil {
		cache.memo = make(map[[sha256.Size]byte]rasterMemo)
	}
	if _, exists := cache.memo[key]; !exists && len(cache.memo) >= rasterCacheSize {
		for old := range cache.memo {
			delete(cache.memo, old)
			break
		}
	}
	cache.memo[key] = memo
	return memo
}

func rasterDrawn(memo rasterMemo, density float64) (svgfit.Fit, float64, bool) {
	fit, ok := rasterfit.FitLines(memo.w, memo.h, density, memo.lines)
	if !ok {
		return svgfit.Fit{}, 0, false
	}
	ems := rasterfit.Ems(fit)
	if !(ems > 0) || !(fit.Width > 0) {
		return fit, 0, false
	}
	return fit, ems, true
}

// rasterFigure identifies a candidate without reading the image.
func (s *Server) rasterFigure(attrs map[string]string, dir string) *figure {
	if !s.rasterAvailable() {
		return nil
	}
	src := strings.TrimSpace(attrs["src"])
	abs, _, ok := localRef(src, dir)
	if !ok || !rasterfit.IsRaster(abs) {
		return nil
	}
	return &figure{
		pending:       true,
		rasterPath:    abs,
		rasterDensity: rasterfit.NotedDensity(src, attrs["srcset"], attrs[rasterfit.DensityAttr]),
	}
}

// writeRasterFit answers the fit request for a local raster image.
func (s *Server) writeRasterFit(w http.ResponseWriter, abs string, density float64) {
	fit, ems, grew := rasterDrawn(s.rasterMeasured(abs), density)
	if !grew {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]float64{"natural": fit.Width, "ems": ems})
}

// rasterTarget checks that the document has a standalone raster with this
// path and density. Requests without a density use the first match.
func (s *Server) rasterTarget(page, docDir, want string, requested float64) (density float64) {
	s.walkFigures(page, docDir, false, true, func(f *figure, _ *openElement) {
		if density == 0 && f.rasterPath == want && (requested == 0 || requested == f.rasterDensity) {
			density = f.rasterDensity
		}
	})
	return density
}

func resolveAsked(src, docDir string) (string, bool) {
	if abs, ok := fileTokenAbs(src); ok {
		return abs, true
	}
	abs, _, ok := localRef(src, docDir)
	return abs, ok
}

// fileTokenAbs is the path an embedded page's /f/<token> src names.
func fileTokenAbs(src string) (string, bool) {
	i := strings.LastIndex(src, t3FilePrefix)
	if i < 0 {
		return "", false
	}
	token := src[i+len(t3FilePrefix):]
	if j := strings.IndexAny(token, "?#"); j >= 0 {
		token = token[:j]
	}
	if token == "" || strings.Contains(token, "/") {
		return "", false
	}
	abs, err := t3TokenPath(token)
	if err != nil {
		return "", false
	}
	return abs, true
}
