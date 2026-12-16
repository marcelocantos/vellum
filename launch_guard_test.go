// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package hygieneclaim

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTestsDoNotLaunchBundlesUnlessGatekeeperAllows is the class rule:
// a test that launches a real app can raise a system dialog nobody is
// there to answer. The only launch is openTrustedApp, and it asks
// Gatekeeper before it runs open.
func TestTestsDoNotLaunchBundlesUnlessGatekeeperAllows(t *testing.T) {
	const helper = "viewer/launch_darwin_test.go"
	var launches []string
	err := filepath.WalkDir(".", func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") || path == "launch_guard_test.go" {
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text := string(body)
		if strings.Contains(text, `Command("open"`) || strings.Contains(text, `Command("open.exe"`) {
			launches = append(launches, filepath.ToSlash(path))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(launches) != 1 || launches[0] != helper {
		t.Fatalf("bundle launches must go through %s only, found %v", helper, launches)
	}
	body, err := os.ReadFile(helper)
	if err != nil {
		t.Fatal(err)
	}
	src := string(body)
	assess := strings.Index(src, `Command("spctl"`)
	launch := strings.Index(src, `Command("open"`)
	if assess < 0 || launch < 0 || assess > launch {
		t.Fatal("openTrustedApp must run spctl --assess before open")
	}
}
