// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package exttool

import (
	"os"
	"testing"
)

// dieAtLoad ends as a program missing a DLL does (STATUS_DLL_NOT_FOUND).
func dieAtLoad() {
	code := uint32(0xC0000135)
	os.Exit(int(code))
}

type ending struct {
	send  func(*os.Process) error
	check func(*testing.T, error)
}

// Windows has no dispositions to inherit.
func deliverable(*testing.T) {}

var endings = map[string]ending{
	"killed": {
		send:  (*os.Process).Kill,
		check: func(*testing.T, error) {},
	},
}

// The signal stand-ins are Unix only.
func own()            {}
func finishThenWait() {}
