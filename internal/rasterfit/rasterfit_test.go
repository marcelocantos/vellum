// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package rasterfit

import (
	"math"
	"testing"

	"github.com/marcelocantos/vellum/internal/svgfit"
)

func near(a, b float64) bool { return math.Abs(a-b) <= 0.01 }

func drawn(fit svgfit.Fit) float64 {
	ems := Ems(fit)
	if ems*16 > fit.Width {
		return ems * 16
	}
	return fit.Width
}

func TestFitLines_SmallTextGrows(t *testing.T) {
	fit, ok := FitLines(400, 120, 1, []Line{{Height: 8, Chars: 40}})
	if !ok {
		t.Fatal("refused")
	}
	// Uniform 8px text grows until it is 12px: 1.5×, under the 2:1 cap.
	if !near(fit.Width, 400) || !near(fit.Small, 8) || !near(fit.Typical, 8) {
		t.Fatalf("fit %+v", fit)
	}
	if !near(Ems(fit), 37.5) || !near(drawn(fit), 600) {
		t.Fatalf("ems %.2f drawn %.1f, want 37.5em and 600px", Ems(fit), drawn(fit))
	}
}

func TestFitLines_LargeTextStays(t *testing.T) {
	fit, ok := FitLines(400, 120, 1, []Line{{Height: 20, Chars: 30}})
	if !ok {
		t.Fatal("refused")
	}
	if drawn(fit) != fit.Width {
		t.Fatalf("large text drawn at %.1f, want the natural %.1f", drawn(fit), fit.Width)
	}
	if Ems(fit) <= 0 {
		t.Fatal("text was treated as absent")
	}
}

func TestFitLines_NoTextStays(t *testing.T) {
	fit, ok := FitLines(400, 120, 1, nil)
	if !ok {
		t.Fatal("refused a picture")
	}
	if Ems(fit) != 0 || drawn(fit) != 400 {
		t.Fatalf("no text grew: ems %.2f drawn %.1f", Ems(fit), drawn(fit))
	}
	blank, ok := FitLines(400, 120, 1, []Line{{Height: 8, Chars: 0}, {Height: 0, Chars: 10}})
	if !ok || Ems(blank) != 0 {
		t.Fatalf("empty runs grew: %+v ems %.2f", blank, Ems(blank))
	}
}

func TestFitLines_WidthCap(t *testing.T) {
	// 4px text would need 3× to reach 12px. Growth stops at 2×.
	fit, ok := FitLines(400, 80, 1, []Line{{Height: 4, Chars: 20}})
	if !ok {
		t.Fatal("refused")
	}
	if !near(Ems(fit), 50) || !near(drawn(fit), 800) {
		t.Fatalf("ems %.2f drawn %.1f, want 50em and 800px", Ems(fit), drawn(fit))
	}
	uncapped := fit.GrowEm() * 16
	if uncapped <= 800 {
		t.Fatalf("fixture does not exceed the cap (uncapped %.1f)", uncapped)
	}
}

func TestFitLines_DensityIsCSSPixels(t *testing.T) {
	// A @2x bitmap: 400 image pixels, 8px bitmap text, is 200 CSS pixels
	// with 4px text. Reading size wants 3×; the cap stops at 2× the CSS width.
	fit, ok := FitLines(400, 100, 2, []Line{{Height: 8, Chars: 24}})
	if !ok {
		t.Fatal("refused")
	}
	if !near(fit.Width, 200) || !near(fit.Small, 4) {
		t.Fatalf("CSS size %+v, want 200px wide and 4px text", fit)
	}
	if !near(drawn(fit), 400) {
		t.Fatalf("drawn %.1f, want 400 CSS px", drawn(fit))
	}
}

func TestFitLines_MedianAndSmallPrint(t *testing.T) {
	// A few tiny notes under large labels do not set the size, same as SVG.
	fit, ok := FitLines(300, 100, 1, []Line{{Height: 16, Chars: 90}, {Height: 4, Chars: 10}})
	if !ok {
		t.Fatal("refused")
	}
	if drawn(fit) != fit.Width {
		t.Fatalf("notes inflated the image to %.1f", drawn(fit))
	}
	// The median stops growth before the small print would.
	mixed, ok := FitLines(300, 100, 1, []Line{{Height: 14, Chars: 60}, {Height: 10, Chars: 40}})
	if !ok {
		t.Fatal("refused")
	}
	// small is 10 (more than a tenth are smaller), typical is 14.
	// scale = min(12/10, 16/14) = 16/14.
	if !near(mixed.Small, 10) || !near(mixed.Typical, 14) {
		t.Fatalf("sizes %+v", mixed)
	}
	if !near(drawn(mixed), 300*16.0/14) {
		t.Fatalf("drawn %.1f, want %.1f", drawn(mixed), 300*16.0/14)
	}
}

func TestNotedDensity(t *testing.T) {
	if got := NotedDensity("shot@2x.png", "", "1"); got != 1 {
		t.Fatalf("recorded 1x lost to the file name: %v", got)
	}
	if got := NotedDensity("shot.png", "", "2"); got != 2 {
		t.Fatalf("recorded 2x: %v", got)
	}
	if got := NotedDensity("shot@2x.png", "shot@2x.png 3x", "1"); got != 3 {
		t.Fatalf("srcset should win over the note: %v", got)
	}
	if got := NotedDensity("shot@2x.png", "", "nope"); got != 2 {
		t.Fatalf("unreadable note should leave the file name: %v", got)
	}
	if !StyleSized("width: 128px") || !StyleSized("height: 40px") || !StyleSized("max-width: 80%") {
		t.Fatal("an authored size was ignored")
	}
	if StyleSized("max-width: 100%; height: auto") || StyleSized("width: auto") || StyleSized("text-align: center") {
		t.Fatal("a container-bound style counted as an authored size")
	}
}

func TestDensity(t *testing.T) {
	cases := []struct {
		src, srcset string
		want        float64
	}{
		{"shot.png", "", 1},
		{"shot@2x.png", "", 2},
		{"Shot@3X.JPEG", "", 3},
		{"a.png", "a.png 2x", 2},
		{"a.png", "a.png 1x, a@2x.png 2x", 1},
		{"a@2x.png", "a@2x.png 2x", 2},
		{"dir/a@2x.png", "a@2x.png 1x", 1},
		{"a.png", "b.png 3x", 1},
		{"a.png?v=1", "a.png 2x", 2},
	}
	for _, c := range cases {
		if got := Density(c.src, c.srcset); got != c.want {
			t.Errorf("Density(%q, %q) = %v, want %v", c.src, c.srcset, got, c.want)
		}
	}
	for _, name := range []string{"a.png", "a.JPG", "a.jpeg", "a.webp", "dir/a.PNG"} {
		if !IsRaster(name) {
			t.Errorf("%s not a raster", name)
		}
	}
	for _, name := range []string{"a.svg", "a.gif", "a.png.bak", ""} {
		if IsRaster(name) {
			t.Errorf("%s counted as a raster", name)
		}
	}
}

func TestFitLines_RefusesABadSize(t *testing.T) {
	if _, ok := FitLines(0, 10, 1, nil); ok {
		t.Fatal("zero width accepted")
	}
	if _, ok := FitLines(10, 10, 0, nil); ok {
		t.Fatal("zero density accepted")
	}
}
