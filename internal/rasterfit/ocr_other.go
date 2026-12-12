// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

//go:build !darwin

package rasterfit

// Available reports whether Recognize can read text. It is false off
// macOS: Windows keeps a raster image at its present size, and this
// package does not call Windows.Media.Ocr.
func Available() bool { return false }

// Recognize reports that text recognition is not available. Callers
// leave the image at its present size. This is not a skipped test: the
// scale rule is covered without Vision, and a build that is not macOS
// asserts this error.
func Recognize(data []byte) (w, h float64, lines []Line, err error) {
	return 0, 0, nil, ErrUnavailable
}
