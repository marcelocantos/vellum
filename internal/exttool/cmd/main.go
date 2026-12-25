// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

// Command cmd launches each named program once, all at the same time, and
// fails with the name of every one that is missing or does not start. The
// gate runs it before any suite (cvfile, deps-present). A name ending in
// "?" may be missing, but must start when it is there.
package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/marcelocantos/vellum/internal/exttool"
)

const limit = 30 * time.Second

func main() {
	problems := make([]string, len(os.Args)-1)
	var wg sync.WaitGroup
	for i, arg := range os.Args[1:] {
		wg.Go(func() {
			name, optional := strings.CutSuffix(arg, "?")
			path, err := exec.LookPath(name)
			if err != nil {
				if !optional {
					problems[i] = "missing converter: " + name
				}
				return
			}
			if err := exttool.Launches(context.Background(), path, limit); err != nil {
				problems[i] = err.Error()
			}
		})
	}
	wg.Wait()
	failed := false
	for _, p := range problems {
		if p != "" {
			fmt.Fprintln(os.Stderr, "deps-present: "+p)
			failed = true
		}
	}
	if failed {
		os.Exit(1)
	}
}
