// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

//go:build darwin

package viewer

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func sameBundlePath(a, b string) bool {
	if a == b {
		return true
	}
	aa, errA := filepath.EvalSymlinks(a)
	bb, errB := filepath.EvalSymlinks(b)
	if errA != nil {
		aa = a
	}
	if errB != nil {
		bb = b
	}
	return aa == bb
}

// launchRefusal reports why opening appPath would ask the user to trust it.
// An empty string means the bundle may be launched. The check does not
// launch the bundle and does not change trust: it verifies the signature,
// rejects a quarantine attribute, registers the bundle, and reads the
// Launch Services record back. spctl --assess is not used: it rejects
// every ad-hoc bundle, including one macOS will open without asking.
func launchRefusal(appPath string) string {
	if q := quarantineAttr(appPath); q != "" {
		return "quarantine attribute: " + q
	}
	if out, err := exec.Command("codesign", "--verify", "--strict", appPath).CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return "signature is not whole: " + msg
	}
	if err := lsregister(appPath); err != nil {
		return "lsregister: " + err.Error()
	}
	return launchDisabled(appPath)
}

func quarantineAttr(appPath string) string {
	out, err := exec.Command("xattr", "-p", "com.apple.quarantine", appPath).CombinedOutput()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// launchDisabled reads the Launch Services record for appPath. A record
// whose bundle flags include launch-disabled is the state CoreServicesUIAgent
// turns into the trust dialog when something then opens the bundle.
func launchDisabled(appPath string) string {
	ls := "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"
	out, err := exec.Command(ls, "-dump").Output()
	if err != nil {
		return "lsregister -dump: " + err.Error()
	}
	lines := strings.Split(string(out), "\n")
	found := false
	for i, line := range lines {
		trim := strings.TrimSpace(line)
		if !strings.HasPrefix(trim, "path:") {
			continue
		}
		rest := strings.TrimSpace(strings.TrimPrefix(trim, "path:"))
		if j := strings.LastIndex(rest, " (0x"); j >= 0 {
			rest = rest[:j]
		}
		if !sameBundlePath(rest, appPath) {
			continue
		}
		found = true
		for _, later := range lines[i+1:] {
			l := strings.TrimSpace(later)
			if strings.HasPrefix(l, "path:") {
				break
			}
			if strings.HasPrefix(l, "bundle flags:") {
				if strings.Contains(l, "launch-disabled") {
					return "Launch Services registered it launch-disabled: " + l
				}
				return ""
			}
		}
	}
	if !found {
		return "Launch Services has no record for " + appPath
	}
	return "Launch Services record has no bundle flags for " + appPath
}

// openTrustedApp runs `open -W -a appPath doc` only when launchRefusal
// says macOS would not ask the user. Otherwise the test fails and open
// is not called.
func openTrustedApp(t *testing.T, appPath, doc string) {
	t.Helper()
	if reason := launchRefusal(appPath); reason != "" {
		t.Fatalf("refusing to launch %s: macOS would ask before opening it: %s", appPath, reason)
	}
	cmd := exec.Command("open", "-W", "-a", appPath, doc)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("open -a: %v\n%s", err, out)
	}
}
