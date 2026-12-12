// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package convert

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/marcelocantos/vellum/internal/testdeps"
)

// 🎯T97: scripts/pdf-anchor-check.py is the release check for #name.
// An explicit /Dest array for a different heading must not pass.

func pythonBin(t *testing.T) string {
	t.Helper()
	for _, name := range []string{"python3", "python"} {
		p, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		if exec.Command(p, "--version").Run() == nil {
			return p
		}
	}
	testdeps.Need(t, "python3")
	return ""
}

func pdfAnchorScript(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("no caller")
	}
	p := filepath.Join(filepath.Dir(file), "..", "scripts", "pdf-anchor-check.py")
	if _, err := os.Stat(p); err != nil {
		t.Fatal(err)
	}
	return p
}

func runAnchorCheck(t *testing.T, py, script, body, name string) ([]byte, error) {
	t.Helper()
	dir := t.TempDir()
	pdf := filepath.Join(dir, "doc.pdf")
	if err := os.WriteFile(pdf, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return exec.Command(py, script, pdf, name).CombinedOutput()
}

func TestPDFAnchorCheck_RejectsWrongDestination(t *testing.T) {
	py := pythonBin(t)
	script := pdfAnchorScript(t)

	const (
		xyz      = "[6 0 R /XYZ 62.25 698.67 0]"
		fitH     = "[6 0 R /FitH 698.67]"
		link     = "<< /Subtype /Link /Dest "
		nameTree = "<< /Dests << /Names [(second-heading) "
	)

	for _, tc := range []struct {
		name, dest, definition, rejection string
	}{
		{"different page", "[7 0 R /XYZ 62.25 698.67 0]", xyz, "no internal destination"},
		{"different left", "[6 0 R /XYZ 10 698.67 0]", xyz, "no internal destination"},
		{"different top", "[6 0 R /XYZ 62.25 20 0]", xyz, "no internal destination"},
		{"matching XYZ", "[6 0 R /XYZ 62.250 698.67 null]", xyz, ""},
		{"matching FitH", fitH, fitH, ""},
		{"different FitH top", "[6 0 R /FitH 20]", fitH, "no internal destination"},
		{"matching name", "(second-heading)", fitH, ""},
		{"undefined name", "(second-heading)", "", "which the PDF does not define"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := link + tc.dest + " >>\n"
			if tc.definition != "" {
				body += nameTree + tc.definition + "] >> >>\n"
			}
			out, err := runAnchorCheck(t, py, script, body, "second-heading")
			if tc.rejection == "" {
				if err != nil {
					t.Fatalf("rejected link to #second-heading: %v\n%s", err, out)
				}
			} else if err == nil || !strings.Contains(string(out), tc.rejection) {
				t.Fatalf("want rejection %q, got %v\n%s", tc.rejection, err, out)
			}
		})
	}
}

func TestPDFAnchorCheck_Rendered(t *testing.T) {
	testdeps.Need(t, "weasyprint")
	py := pythonBin(t)
	script := pdfAnchorScript(t)

	for _, backend := range backends(t) {
		t.Run(backend, func(t *testing.T) {
			dir := t.TempDir()
			in := filepath.Join(dir, "doc.md")
			pdf := filepath.Join(dir, "doc.pdf")
			const md = "# First\n\nJump to [the table](#second-heading).\n\n## Second Heading\n\nBody.\n"
			if err := os.WriteFile(in, []byte(md), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := Convert(context.Background(), in, pdf, &Options{Backend: backend}); err != nil {
				t.Fatalf("Convert: %v", err)
			}
			if out, err := exec.Command(py, script, pdf, "second-heading", "Second Heading").CombinedOutput(); err != nil {
				t.Fatalf("rejected rendered link to #second-heading: %v\n%s", err, out)
			}
			if out, err := exec.Command(py, script, pdf, "first", "First").CombinedOutput(); err == nil ||
				!strings.Contains(string(out), "no internal destination for #first") {
				t.Fatalf("want rejection for unlinked heading #first, got %v\n%s", err, out)
			}
		})
	}
}
