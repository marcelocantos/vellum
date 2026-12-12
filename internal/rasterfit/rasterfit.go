// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

// Package rasterfit decides how wide a standalone raster image should be
// drawn so the text in it reaches reading size.
//
// On macOS, Recognize measures line heights with Vision
// (VNRecognizeTextRequest). The viewer caches that by image content and
// runs OCR after the page loads. FitLines turns those heights into the
// same Fit an SVG uses (internal/svgfit): growth stops when the small print reaches 0.75em or
// the median text reaches 1em. It also stops at MaxScale times the
// image's CSS width, because past two CSS pixels per CSS pixel the
// bitmap is soft and further growth does not help. A declared density
// (a srcset "2x", kept as data-vellum-density when a sanitiser drops
// srcset, or otherwise a name ending in @2x) is applied first, so the
// heights and the cap are in the image's own CSS pixels. An image the
// author sized, with a width or height attribute or an inline style
// (kept as data-vellum-author-sized when that style is dropped), is
// not grown.
//
// Windows keeps today's behaviour. Recognize returns ErrUnavailable and
// does not call Windows.Media.Ocr, so a raster image is not grown. The
// tests that need Vision are built only on macOS; the scale rule itself
// runs everywhere and is not skipped.
package rasterfit

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/marcelocantos/vellum/internal/svgfit"
)

const (
	// MaxBytes is the largest image Recognize reads. A larger one is
	// left at its present size.
	MaxBytes = 32 << 20

	// MaxScale is the most a raster may grow, relative to its CSS width
	// after density: 2 CSS pixels per one of the image's CSS pixels.
	// On a 1x image that is twice the bitmap width.
	MaxScale = 2
)

// ErrUnavailable is returned where text recognition is not provided.
var ErrUnavailable = errors.New("rasterfit: text recognition is not available on this system")

// Line is one run of text Vision found. Height is in bitmap pixels.
// Chars is the number of non-space characters, which weights the median.
type Line struct {
	Height float64
	Chars  int
}

// IsRaster reports whether name is a PNG, JPEG or WebP, ignoring a
// query or fragment.
func IsRaster(name string) bool {
	switch strings.ToLower(filepath.Ext(pathOnly(name))) {
	case ".png", ".jpg", ".jpeg", ".webp":
		return true
	}
	return false
}

// Density is the CSS pixels per image CSS pixel declared for src: a
// srcset density descriptor for that URL, otherwise an @2x-style suffix
// on the file name, otherwise 1.
func Density(src, srcset string) float64 {
	return NotedDensity(src, srcset, "")
}

// SrcsetDensity is the density descriptor srcset declares for src, or 0
// when none does. Width descriptors (400w) are not a density.
func SrcsetDensity(src, srcset string) float64 {
	if d := srcsetDensity(src, srcset); d >= 1 {
		return clampDensity(d)
	}
	return 0
}

// NotedDensity is Density, except a sanitiser that has already dropped
// srcset can pass the density it recorded. A recorded value, including
// 1, wins over a density implied by the file name. An empty or unreadable
// note leaves the file name, then 1.
func NotedDensity(src, srcset, noted string) float64 {
	if d := srcsetDensity(src, srcset); d >= 1 {
		return clampDensity(d)
	}
	if d, ok := parseNotedDensity(noted); ok {
		return clampDensity(d)
	}
	if d := nameDensity(src); d >= 1 {
		return clampDensity(d)
	}
	return 1
}

func parseNotedDensity(noted string) (float64, bool) {
	noted = strings.TrimSpace(noted)
	if noted == "" {
		return 0, false
	}
	d, err := strconv.ParseFloat(noted, 64)
	if err != nil || d < 1 || math.IsNaN(d) || math.IsInf(d, 0) {
		return 0, false
	}
	return d, true
}

// FitLines builds the Fit an SVG measurement would, from bitmap pixel
// size and line heights. density converts bitmap pixels into the image's
// CSS pixels. ok is false when the size is unusable. A result with no
// text has a width and zero GrowEm, which the caller leaves alone.
func FitLines(pixelW, pixelH, density float64, lines []Line) (fit svgfit.Fit, ok bool) {
	if !(pixelW > 0) || !(pixelH > 0) || !(density > 0) || math.IsInf(pixelW, 0) || math.IsInf(pixelH, 0) {
		return svgfit.Fit{}, false
	}
	samples := make([]svgfit.Sample, 0, len(lines))
	for _, ln := range lines {
		if ln.Chars <= 0 || !(ln.Height > 0) || math.IsInf(ln.Height, 0) {
			continue
		}
		samples = append(samples, svgfit.Sample{Size: ln.Height / density, Weight: ln.Chars})
	}
	small, typical := svgfit.TextSizes(samples)
	return svgfit.Fit{
		Width:   pixelW / density,
		Height:  pixelH / density,
		Small:   small,
		Typical: typical,
	}, true
}

// Ems is the width, in ems of 16px text, up to which the image may grow.
// It is 0 when the image has no text. The 2:1 cap is applied here.
func Ems(fit svgfit.Fit) float64 {
	return fit.GrowEmAtMost(MaxScale)
}

// GradientPNG is a picture with no glyphs, for tests that must not grow.
func GradientPNG(w, h int) ([]byte, error) {
	if w <= 0 || h <= 0 {
		return nil, errors.New("rasterfit: non-positive image")
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{
				R: uint8(x * 180 / w),
				G: uint8(40 + y*100/h),
				B: 90,
				A: 255,
			})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func clampDensity(d float64) float64 {
	if math.IsNaN(d) || math.IsInf(d, 0) || d < 1 {
		return 1
	}
	if d > 8 {
		return 8
	}
	return d
}

var retinaName = regexp.MustCompile(`(?i)@([0-9]+(?:\.[0-9]+)?)x$`)

func nameDensity(src string) float64 {
	base := filepath.Base(pathOnly(src))
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	m := retinaName.FindStringSubmatch(stem)
	if m == nil {
		return 0
	}
	d, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0
	}
	return d
}

func srcsetDensity(src, srcset string) float64 {
	if strings.TrimSpace(srcset) == "" {
		return 0
	}
	for _, part := range strings.Split(srcset, ",") {
		fields := strings.Fields(part)
		if len(fields) < 2 {
			continue
		}
		d, ok := parseDensity(fields[len(fields)-1])
		if !ok || !sameImage(fields[0], src) {
			continue
		}
		return d
	}
	return 0
}

func parseDensity(desc string) (float64, bool) {
	desc = strings.ToLower(strings.TrimSpace(desc))
	if !strings.HasSuffix(desc, "x") {
		return 0, false
	}
	n, err := strconv.ParseFloat(strings.TrimSuffix(desc, "x"), 64)
	if err != nil || !(n >= 1) || math.IsInf(n, 0) {
		return 0, false
	}
	return n, true
}

func sameImage(a, b string) bool {
	au, bu := unescape(pathOnly(a)), unescape(pathOnly(b))
	if au == bu {
		return true
	}
	return filepath.Base(au) == filepath.Base(bu) && filepath.Base(au) != "" && filepath.Base(au) != "."
}

func unescape(s string) string {
	u, err := url.PathUnescape(s)
	if err != nil {
		return s
	}
	return u
}

func pathOnly(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "?#"); i >= 0 {
		s = s[:i]
	}
	return s
}
