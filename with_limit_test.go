// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package hygieneclaim

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The gate's backstop stops a command at its limit and names it, with
// coreutils' timeout under either of its names.
func TestWithLimit(t *testing.T) {
	timeout, err := exec.LookPath("timeout")
	if err != nil {
		timeout, err = exec.LookPath("gtimeout")
	}
	if err != nil {
		t.Fatal("the gate needs coreutils' timeout on PATH")
	}
	gOnly := t.TempDir()
	if err := os.Symlink(timeout, filepath.Join(gOnly, "gtimeout")); err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{
		"timeout":  os.Getenv("PATH"),
		"gtimeout": gOnly + ":/bin",
	} {
		t.Run(name, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), "/bin/sh", "scripts/with-limit.sh", "1s", "sleep", "60")
			cmd.Env = append(os.Environ(), "PATH="+path)
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 124 ||
				!strings.Contains(string(out), "stopped after 1s without finishing: sleep 60") {
				t.Errorf("err = %v, output %q", err, out)
			}
		})
	}
}
