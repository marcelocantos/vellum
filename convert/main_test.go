// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package convert

import (
	"fmt"
	"os"
	"testing"
)

// TestMain gives the package's tests a private import cache. Clipboard and
// content imports unpack into a per-user cache directory named after the
// hash of the bytes, so two runs importing the same bytes at once (another
// checkout's gate, or this package's tests beside another package's) share
// one source file; one run rewrites it while the other's pandoc reads it,
// and the import comes back empty ("content sink lost the marker").
func TestMain(m *testing.M) {
	if mode := os.Getenv(fakeWorkerEnv); mode != "" {
		fakeMermaidWorker(mode)
	}
	cache, err := os.MkdirTemp("", "vellum-convert-import-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "convert tests: private import cache:", err)
		os.Exit(1)
	}
	os.Setenv("VELLUM_IMPORT_CACHE", cache)
	code := m.Run()
	os.RemoveAll(cache)
	os.Exit(code)
}
