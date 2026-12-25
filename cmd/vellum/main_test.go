// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/marcelocantos/vellum/internal/pandoc"
	"github.com/marcelocantos/vellum/internal/testdeps"
)

// captureStdout redirects os.Stdout to a pipe for the duration of fn and
// returns whatever was written. run() uses fmt.Print / fmt.Println which
// write to the package-level os.Stdout, so swapping the file descriptor
// here is the standard way to observe its output without modifying
// production code.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	orig := os.Stdout
	os.Stdout = w

	var buf bytes.Buffer
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(&buf, r)
	}()

	defer func() {
		// Restore even on panic.
		os.Stdout = orig
	}()

	fn()

	_ = w.Close()
	wg.Wait()
	_ = r.Close()
	return buf.String()
}

// withArgs temporarily swaps os.Args and restores it after fn returns.
func withArgs(t *testing.T, args []string, fn func()) {
	t.Helper()
	orig := os.Args
	defer func() { os.Args = orig }()
	os.Args = args
	fn()
}

func TestRun_HelpLong(t *testing.T) {
	var err error
	out := captureStdout(t, func() {
		withArgs(t, []string{"vellum", "--help"}, func() {
			err = run()
		})
	})
	if err != nil {
		t.Fatalf("run() returned error: %v", err)
	}
	if !strings.Contains(out, "Usage: vellum") {
		t.Errorf("help output missing usage line:\n%s", out)
	}
	if !strings.Contains(out, "--mcp") {
		t.Errorf("help output missing --mcp description:\n%s", out)
	}
	if !strings.Contains(out, "serve-view") {
		t.Errorf("help output missing serve-view subcommand:\n%s", out)
	}
	if !strings.Contains(out, "/mcp") {
		t.Errorf("help output missing HTTP MCP path /mcp:\n%s", out)
	}
}

func TestRun_HelpShort(t *testing.T) {
	var err error
	out := captureStdout(t, func() {
		withArgs(t, []string{"vellum", "-help"}, func() {
			err = run()
		})
	})
	if err != nil {
		t.Fatalf("run() returned error: %v", err)
	}
	if !strings.Contains(out, "Usage: vellum") {
		t.Errorf("help output missing usage line:\n%s", out)
	}
}

func TestRun_Version(t *testing.T) {
	var err error
	out := captureStdout(t, func() {
		withArgs(t, []string{"vellum", "--version"}, func() {
			err = run()
		})
	})
	if err != nil {
		t.Fatalf("run() returned error: %v", err)
	}
	got := strings.TrimSpace(out)
	if got != version {
		t.Errorf("version output = %q, want %q", got, version)
	}
}

func TestRun_NoArgs(t *testing.T) {
	// runCLI prints usage on stdout, then returns an error. We want to
	// see both: the error (non-nil), and its message mentioning
	// "no input files".
	var err error
	_ = captureStdout(t, func() {
		withArgs(t, []string{"vellum"}, func() {
			err = run()
		})
	})
	if err == nil {
		t.Fatalf("run() with no args should have returned an error")
	}
	if !strings.Contains(err.Error(), "no input files") {
		t.Errorf("error message = %q, want it to mention %q", err.Error(), "no input files")
	}
}

func TestRun_UnknownFlag(t *testing.T) {
	var err error
	_ = captureStdout(t, func() {
		withArgs(t, []string{"vellum", "--nope"}, func() {
			err = run()
		})
	})
	if err == nil {
		t.Fatalf("run() with unknown flag should have returned an error")
	}
	if !strings.Contains(err.Error(), "unknown flag") {
		t.Errorf("error message = %q, want it to mention %q", err.Error(), "unknown flag")
	}
}

// TestRun_PPTXByOutputExtension pins the top-level sugar: `vellum deck.md
// -o deck.pptx` writes a PowerPoint deck, where it used to write a PDF
// under the .pptx name. --template is accepted on that path too.
func TestRun_PPTXByOutputExtension(t *testing.T) {
	testdeps.Need(t, pandoc.Binary)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	in := filepath.Join(dir, "deck.md")
	if err := os.WriteFile(in, []byte("# One\n\n- a\n\n# Two\n\n- b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "deck.pptx")

	var err error
	withArgs(t, []string{"vellum", in, "-o", out, "--template", "default"}, func() {
		_ = captureStdout(t, func() { err = run() })
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	r, err := zip.OpenReader(out)
	if err != nil {
		t.Fatalf("%s is not a pptx zip: %v", out, err)
	}
	defer r.Close()
	var slides int
	for _, f := range r.File {
		if strings.HasPrefix(f.Name, "ppt/slides/slide") && strings.HasSuffix(f.Name, ".xml") {
			slides++
		}
	}
	if slides != 2 {
		t.Errorf("slides = %d, want 2", slides)
	}

	withArgs(t, []string{"vellum", in, "-o", out, "--template", "no-such-template"}, func() {
		_ = captureStdout(t, func() { err = run() })
	})
	if err == nil || !strings.Contains(err.Error(), "no-such-template") {
		t.Errorf("missing template: err = %v, want one naming it", err)
	}
}

func TestRun_RTFByOutputExtension(t *testing.T) {
	testdeps.Need(t, pandoc.Binary)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	in := filepath.Join(dir, "report.md")
	const source = "A **bold phrase** and an *italic phrase*.\n\n![Line art](line-art.png)\n"
	if err := os.WriteFile(in, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	image, err := os.ReadFile(filepath.Join("..", "..", "test", "line-art.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "line-art.png"), image, 0o644); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		args []string
	}{
		{"convert", []string{"vellum", "convert", "--from", "file", "--to", "file", in}},
		{"shorthand", []string{"vellum", in}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "report.rtf")
			var runErr error
			_ = captureStdout(t, func() {
				withArgs(t, append(tc.args, "-o", out), func() { runErr = run() })
			})
			if runErr != nil {
				t.Fatalf("run: %v", runErr)
			}
			rtf, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.HasPrefix(rtf, []byte(`{\rtf`)) {
				t.Fatal("output has no RTF signature")
			}
			if !bytes.Contains(rtf, []byte(`\pngblip`)) {
				t.Fatal("output did not embed the source-relative PNG")
			}
			roundTrip, err := exec.Command(pandoc.Binary, "-f", "rtf", "-t", "gfm", out).CombinedOutput()
			if err != nil {
				t.Fatalf("pandoc round-trip: %v\n%s", err, roundTrip)
			}
			line, _, _ := strings.Cut(string(roundTrip), "\n")
			const want = "A **bold phrase** and an *italic phrase*."
			if strings.TrimSuffix(line, "\r") != want {
				t.Errorf("round-trip missing Markdown line %q:\n%s", want, roundTrip)
			}
		})
	}
}

// TestRun_BareMarkdownFailsFastWithoutBackend is the CLI half of the
// ENT-005 oracle (🎯T30.5): `vellum doc.md` with WeasyPrint missing
// fails up front with the RequiredDeps wording instead of an exec error
// from inside the backend, and writes no PDF.
func TestRun_BareMarkdownFailsFastWithoutBackend(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	in := filepath.Join(dir, "doc.md")
	if err := os.WriteFile(in, []byte("Hello **world**.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testdeps.StubPath(t, "node", "mmdc")

	var err error
	withArgs(t, []string{"vellum", in}, func() {
		_ = captureStdout(t, func() { err = run() })
	})
	if err == nil || !strings.Contains(err.Error(), `required dependency "weasyprint" not found on PATH`) {
		t.Fatalf("run err = %v, want the RequiredDeps wording for weasyprint", err)
	}
	if strings.Contains(err.Error(), "exec:") {
		t.Errorf("err = %q: the backend was executed before the check", err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "doc.pdf")); statErr == nil {
		t.Error("doc.pdf was written despite the missing renderer")
	}
}

// TestRun_ConvertEmail: the file sink writes the HTML body and the
// plain-text part beside it; the content sink prints the HTML alone.
func TestRun_ConvertEmail(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	in := filepath.Join(dir, "note.md")
	if err := os.WriteFile(in, []byte("# Hi\n\nA **bold** [link](https://example.com).\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "mail.html")

	var err error
	var stdout string
	withArgs(t, []string{"vellum", "convert", "--from", "file", "--to", "file", in, "--to-format", "email", "-o", out}, func() {
		stdout = captureStdout(t, func() { err = run() })
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	textPath := filepath.Join(dir, "mail.txt")
	if stdout != out+"\n"+textPath+"\n" {
		t.Errorf("stdout = %q", stdout)
	}
	html, _ := os.ReadFile(out)
	text, _ := os.ReadFile(textPath)
	if !strings.HasPrefix(string(html), `<div style="`) || strings.Contains(string(html), "<style") {
		t.Errorf("mail.html = %q", html)
	}
	if string(text) != "Hi\n==\n\nA bold link (https://example.com).\n" {
		t.Errorf("mail.txt = %q", text)
	}

	withArgs(t, []string{"vellum", "convert", "--from", "file", "--to", "content", in, "--to-format", "email"}, func() {
		stdout = captureStdout(t, func() { err = run() })
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if stdout != string(html) {
		t.Errorf("content sink printed %q, want the HTML body alone", stdout)
	}
}
