// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

//go:build darwin

package rasterfit

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
)

func TestRecognize_RejectsOversizedDimensions(t *testing.T) {
	for _, size := range []image.Point{{X: 8193, Y: 1}, {X: 5000, Y: 3500}} {
		var data bytes.Buffer
		if err := png.Encode(&data, image.NewGray(image.Rectangle{Max: size})); err != nil {
			t.Fatal(err)
		}
		if data.Len() >= MaxBytes {
			t.Fatal("fixture exceeds the byte limit")
		}
		_, _, _, err := Recognize(data.Bytes())
		if err == nil || !strings.Contains(err.Error(), "oversized image dimensions") {
			t.Fatalf("%v: got %v, want a dimension error", size, err)
		}
	}
}

// The fixtures are the ones the viewer journey draws. Heights were measured
// with Vision: 8px text is about 10px tall (grows, short of 2:1), 5px text
// is 6px tall (the reading-size rule and the 2:1 cap meet), 16px text is
// taller than reading size.
func TestRecognize_TextAndPhoto(t *testing.T) {
	png, err := RenderText("Cancel Save Settings", 8, 400, 40)
	if err != nil {
		t.Fatal(err)
	}
	w, h, lines, err := Recognize(png)
	if err != nil {
		t.Fatal(err)
	}
	if w != 400 || h != 40 || len(lines) == 0 {
		t.Fatalf("size %.0fx%.0f lines %v", w, h, lines)
	}
	fit, ok := FitLines(w, h, 1, lines)
	if !ok {
		t.Fatal("FitLines refused")
	}
	grown := Ems(fit) * 16
	if grown < fit.Width+40 || grown > fit.Width*MaxScale-40 {
		t.Fatalf("8px text drew %.1f, want it wider than %.0f and short of 2:1 (lines %v)", grown, fit.Width, lines)
	}

	large, err := RenderText("Readable heading", 16, 360, 64)
	if err != nil {
		t.Fatal(err)
	}
	lw, _, ll, err := Recognize(large)
	if err != nil || len(ll) == 0 {
		t.Fatalf("large fixture: lines %v err %v", ll, err)
	}
	lfit, ok := FitLines(lw, 64, 1, ll)
	if !ok || Ems(lfit)*16 > lfit.Width+1 {
		t.Fatalf("large text grew: lines %v drawn %.1f natural %.1f", ll, Ems(lfit)*16, lfit.Width)
	}

	tiny, err := RenderText("Cancel Save Settings", 5, 400, 80)
	if err != nil {
		t.Fatal(err)
	}
	tw, _, tl, err := Recognize(tiny)
	if err != nil || len(tl) == 0 {
		t.Fatalf("tiny fixture: lines %v err %v", tl, err)
	}
	tfit, ok := FitLines(tw, 80, 1, tl)
	if !ok {
		t.Fatal("FitLines refused tiny")
	}
	if got := Ems(tfit) * 16; got < tw*MaxScale-4 || got > tw*MaxScale+1 {
		t.Fatalf("tiny text drew %.1f, want the 2:1 cap %.0f (lines %v)", got, tw*MaxScale, tl)
	}

	photo, err := GradientPNG(280, 160)
	if err != nil {
		t.Fatal(err)
	}
	_, _, pl, err := Recognize(photo)
	if err != nil {
		t.Fatal(err)
	}
	pfit, ok := FitLines(280, 160, 1, pl)
	if !ok || Ems(pfit) != 0 {
		t.Fatalf("photo grew from lines %v", pl)
	}

	img, _, err := image.Decode(bytes.NewReader(png))
	if err != nil {
		t.Fatal(err)
	}
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	_, _, jl, err := Recognize(jpg.Bytes())
	if err != nil || len(jl) == 0 {
		t.Fatalf("jpeg: lines %v err %v", jl, err)
	}
}
