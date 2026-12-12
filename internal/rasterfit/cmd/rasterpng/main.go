// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

//go:build darwin

package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/marcelocantos/vellum/internal/rasterfit"
)

// Writes the raster-fit journey's fixtures. The sizes are the ones Vision
// measures stably: 8px text about 10px tall, 5px text 6px tall, 16px text
// above reading size.
func main() {
	dir := flag.String("dir", ".", "directory to write the PNGs into")
	flag.Parse()
	files := []struct {
		name string
		png  []byte
		err  error
	}{
		{name: "small.png"},
		{name: "tiny.png"},
		{name: "large.png"},
	}
	files[0].png, files[0].err = rasterfit.RenderText("Cancel Save Settings", 8, 400, 40)
	files[1].png, files[1].err = rasterfit.RenderText("Cancel Save Settings", 5, 400, 80)
	files[2].png, files[2].err = rasterfit.RenderText("Readable heading", 16, 360, 64)
	for _, f := range files {
		if f.err != nil {
			fmt.Fprintln(os.Stderr, f.err)
			os.Exit(1)
		}
		if err := os.WriteFile(filepath.Join(*dir, f.name), f.png, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}
