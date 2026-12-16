// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

//go:build darwin

package viewer

import (
	"os/exec"
	"strings"
	"testing"
)

// gatekeeperRefusal reports why Launch Services would ask the user before
// opening appPath. An empty string means Gatekeeper would allow the launch
// with no dialog. spctl --assess is a read: it does not register the bundle
// and it does not add trust.
func gatekeeperRefusal(appPath string) string {
	out, err := exec.Command("spctl", "--assess", "--type", "execute", "--verbose=4", appPath).CombinedOutput()
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(string(out))
	if msg == "" {
		msg = err.Error()
	}
	if note := signatureNote(appPath); note != "" {
		msg += "; " + note
	}
	return msg
}

func signatureNote(appPath string) string {
	out, _ := exec.Command("codesign", "-dv", "--verbose=4", appPath).CombinedOutput()
	text := string(out)
	var bits []string
	for _, key := range []string{"Signature=", "TeamIdentifier=", "flags="} {
		i := strings.Index(text, key)
		if i < 0 {
			continue
		}
		line := text[i:]
		if n := strings.IndexByte(line, '\n'); n >= 0 {
			line = line[:n]
		}
		bits = append(bits, strings.TrimSpace(line))
	}
	return strings.Join(bits, ", ")
}

// openTrustedApp runs `open -W -a appPath doc` only when Gatekeeper would
// allow that launch without asking the user. Otherwise the test fails and
// open is not called. A linker-signed ad-hoc applet is launch-disabled:
// open asks CoreServicesUIAgent to trust it, and that dialog has no one
// to answer it.
func openTrustedApp(t *testing.T, appPath, doc string) {
	t.Helper()
	if reason := gatekeeperRefusal(appPath); reason != "" {
		t.Fatalf("refusing to launch %s: Gatekeeper would ask before opening it: %s", appPath, reason)
	}
	cmd := exec.Command("open", "-W", "-a", appPath, doc)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("open -a: %v\n%s", err, out)
	}
}
