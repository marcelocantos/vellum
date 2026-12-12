// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

//go:build !darwin

package rasterfit

import "errors"
import "testing"

func TestRecognize_Unavailable(t *testing.T) {
	if Available() {
		t.Fatal("text recognition is available off macOS")
	}
	_, _, _, err := Recognize([]byte{0x89, 'P', 'N', 'G'})
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Recognize err %v, want ErrUnavailable", err)
	}
}
