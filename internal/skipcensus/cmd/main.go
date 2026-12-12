// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

// Command skipcensus reads go test -json events on stdin. It exits 1
// for any skip without an allowed reason attribute.
package main

import (
	"fmt"
	"os"

	"github.com/marcelocantos/vellum/internal/skipcensus"
)

func main() {
	res, err := skipcensus.Check(os.Stdin)
	if err != nil {
		fmt.Fprintf(os.Stderr, "skip census: %v\n", err)
		os.Exit(2)
	}
	fmt.Printf("skipped=%d (pasteboard-exempt=%d, dev-signing-exempt=%d, baseline 0 others)\n",
		res.Skipped, res.Exempt, res.DevSigningExempt)
	if len(res.Bad) == 0 {
		return
	}
	fmt.Printf("ERROR: %d unexpected skip(s) with VELLUM_REQUIRE_DEPS=1\n", len(res.Bad))
	for _, b := range res.Bad {
		fmt.Println(b)
	}
	os.Exit(1)
}
