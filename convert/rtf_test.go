// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package convert

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/marcelocantos/vellum/clipboard"
	"github.com/marcelocantos/vellum/internal/pandoc"
	"github.com/marcelocantos/vellum/internal/testdeps"
)

const rtfFixtureMarkdown = `# Quarterly Report

A **bold phrase**, an *italic phrase*, and ` + "`inlineCode()`" + `.

## Details

- Bullet alpha
- Bullet beta

1. First step
2. Second step

Visit [Example Docs](https://example.com/docs) for details.

` + "```go\nfunc hello() string { return \"ok\" }\n```" + `

| Metric | Value |
|--------|-------|
| Users  | 42    |

Non-ASCII: café, naïve résumé 日本語.
`

// rtfHasSingleRoot checks the text and control groups in this fixture.
// Escaped braces and backslashes are text.
func rtfHasSingleRoot(rtf []byte) bool {
	depth := 0
	for i := 0; i < len(rtf); i++ {
		switch rtf[i] {
		case '\\':
			i++
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i == len(rtf)-1
			}
		}
	}
	return false
}

func TestRun_RTFFileStructureAndConstructs(t *testing.T) {
	testdeps.Need(t, pandoc.Binary)

	// File-to-file conversion must leave every clipboard route untouched.
	origWrite := clipboardWriteFn
	origRead := clipboardReadImportableFn
	origWriteRefs := clipboardWriteFileRefsFn
	origReadRefs := clipboardReadFileRefsFn
	t.Cleanup(func() {
		clipboardWriteFn = origWrite
		clipboardReadImportableFn = origRead
		clipboardWriteFileRefsFn = origWriteRefs
		clipboardReadFileRefsFn = origReadRefs
	})

	clipboardWriteFn = func(clipboard.Payload) (clipboard.WriteReport, error) {
		t.Fatal("RTF file conversion unexpectedly called clipboard.Write")
		return clipboard.WriteReport{}, nil
	}
	clipboardReadImportableFn = func() ([]byte, string, error) {
		t.Fatal("RTF file conversion unexpectedly called clipboard.ReadImportable")
		return nil, "", nil
	}
	clipboardWriteFileRefsFn = func(clipboard.FileRefPayload) error {
		t.Fatal("RTF file conversion unexpectedly called clipboard.WriteFileRefs")
		return nil
	}
	clipboardReadFileRefsFn = func() ([]string, error) {
		t.Fatal("RTF file conversion unexpectedly called clipboard.ReadFileRefs")
		return nil, nil
	}

	dir := t.TempDir()
	in := filepath.Join(dir, "report.md")
	out := filepath.Join(dir, "report.rtf")
	if err := os.WriteFile(in, []byte(rtfFixtureMarkdown), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Run(context.Background(), &Request{
		From: Endpoint{Media: MediaFile, Path: in},
		To:   Endpoint{Media: MediaFile, Format: FormatRTF},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.ToFormat != FormatRTF || !slices.Equal(res.Paths, []string{out}) {
		t.Fatalf("Run returned format %q and paths %v, want %q at %q", res.ToFormat, res.Paths, FormatRTF, out)
	}

	rtf, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(rtf, []byte(`{\rtf`)) || !rtfHasSingleRoot(bytes.TrimSpace(rtf)) {
		t.Fatalf("output is missing a standalone RTF group: %q", rtf)
	}
	if !bytes.Contains(rtf, []byte(`\trowd`)) {
		t.Error("RTF output is missing table row controls")
	}

	roundTrip, err := exec.Command(pandoc.Binary, "-f", "rtf", "-t", "gfm", "--wrap=none", out).CombinedOutput()
	if err != nil {
		t.Fatalf("pandoc round-trip: %v\n%s", err, roundTrip)
	}
	lines := strings.Split(strings.ReplaceAll(string(roundTrip), "\r\n", "\n"), "\n")
	for _, want := range []string{
		"# Quarterly Report",
		"A **bold phrase**, an *italic phrase*, and `inlineCode()`.",
		"## Details",
		"- Bullet alpha",
		"- Bullet beta",
		"1.  First step",
		"2.  Second step",
		"Visit <u>[Example Docs](https://example.com/docs)</u> for details.",
		"    func hello() string { return \"ok\" }",
		"Non-ASCII: café, naïve résumé 日本語.",
	} {
		if !slices.Contains(lines, want) {
			t.Errorf("round-trip missing Markdown line %q:\n%s", want, roundTrip)
		}
	}
	// Pandoc pads the columns for display. Match the table syntax and
	// fixture cells after collapsing that padding.
	for i, line := range lines {
		lines[i] = strings.Join(strings.Fields(line), " ")
	}
	for _, want := range []string{"| Metric | Value |", "| Users | 42 |"} {
		if !slices.Contains(lines, want) {
			t.Errorf("round-trip missing table row %q:\n%s", want, roundTrip)
		}
	}
}
