// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

//go:build !darwin

package main

import (
	"fmt"
	"os"
)

// The fixture generator draws with Core Text, which is macOS. The Windows
// test run still builds this package; it does not draw the fixtures.
func main() {
	fmt.Fprintln(os.Stderr, "rasterpng draws fixtures with Core Text and runs on macOS")
	os.Exit(1)
}
