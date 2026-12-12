// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

//go:build darwin

package clipboard

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/marcelocantos/vellum/internal/skipcensus"
)

// macOS pasteboard UTI constants. NSPasteboard exposes these as
// NSPasteboardType* constants; we use the same string values the
// system maps them to.
const (
	utiRTF   = "public.rtf"
	utiHTML  = "public.html"
	utiPlain = "public.utf8-plain-text"
)

const (
	privatePasteboardEnv    = "VELLUM_TEST_PASTEBOARD"
	privatePasteboardPrefix = "vellum-clipboard-test-"
)

var privatePasteboardSeq atomic.Uint64

func init() {
	pasteboardNameOverride = func() string {
		name := os.Getenv(privatePasteboardEnv)
		if strings.HasPrefix(name, privatePasteboardPrefix) {
			return name
		}
		return ""
	}
}

// requirePasteboard gives this test and any sandbox child it launches
// their own pasteboard. Concurrent tests and other apps can write without
// replacing its contents between the write and readback (🎯T61).
//
// GitHub's macOS runners have no window server, so NSPasteboard setData
// fails outright and reads return whatever a previous process happened
// to leave behind — which surfaces as a confusing cross-run path
// mismatch rather than an honest "unavailable". These tests cover real
// behaviour and pass against a real pasteboard, so they are gated
// rather than deleted; `cv gate` runs them for real on a developer Mac,
// which is where this darwin-only surface has to work.
func requirePasteboard(t *testing.T) {
	t.Helper()
	// Hosted runners can pass a probe and still fail the next write.
	if os.Getenv("CI") != "" {
		skipPasteboard(t, "unusable on hosted CI runners (no window server); "+
			"cv gate runs these for real on a developer Mac")
	}
	name := fmt.Sprintf("%s%d-%d", privatePasteboardPrefix, os.Getpid(), privatePasteboardSeq.Add(1))
	t.Setenv(privatePasteboardEnv, name)
	t.Cleanup(func() { releaseNamedPasteboard(name) })
	if !probeNamedPasteboard() {
		skipPasteboard(t, "unavailable (headless session): plain-text probe did not round-trip")
	}
}

func skipPasteboard(t *testing.T, reason string) {
	t.Helper()
	t.Attr(skipcensus.ReasonAttribute, "pasteboard")
	t.Skip("pasteboard " + reason)
}

// TestWriteRoundTrip exercises the macOS NSPasteboard backend end-to-end:
// writes a known HTML fragment, reads each representation back as raw
// pasteboard data via readPasteboardData, and asserts that:
//   - the RTF payload is well-formed (starts with the `{\rtf` signature)
//     and contains the marker word — proving HTML→RTF conversion ran
//     and the data was placed under public.rtf
//   - the HTML payload is present under public.html
//   - the plain-text payload contains the marker and does NOT leak raw
//     RTF source — the failure mode the textutil+osascript path produces
//     when only RTF is set and apps fall back to plain text
func TestWriteRoundTrip(t *testing.T) {
	requirePasteboard(t)
	const marker = "vellum-clipboard-roundtrip-marker"
	html := "<html><body><p><b>" + marker + "</b></p></body></html>"

	if _, err := Write(Payload{HTML: html}); err != nil {
		t.Fatalf("Write: %v", err)
	}

	rtf := readPasteboardData(utiRTF)
	if !bytes.HasPrefix(rtf, []byte(`{\rtf`)) {
		t.Errorf("RTF payload missing `{\\rtf` signature; got %q", firstN(rtf, 40))
	}
	if !bytes.Contains(rtf, []byte(marker)) {
		t.Errorf("RTF payload does not contain marker %q", marker)
	}

	htmlData := readPasteboardData(utiHTML)
	if len(htmlData) == 0 {
		t.Error("HTML payload missing from pasteboard")
	}

	plain := readPasteboardData(utiPlain)
	if !bytes.Contains(plain, []byte(marker)) {
		t.Errorf("plain payload does not contain marker %q; got %q", marker, plain)
	}
	if strings.Contains(string(plain), `{\rtf`) {
		t.Errorf("plain payload leaked raw RTF source; got %q", firstN(plain, 80))
	}
}

// TestWriteFragmentsHTMLAndStripsLineSeparators covers the two
// regressions that surfaced from the first round of paste-target
// testing:
//   - Slack rejects a full HTML document with <head><style>; the
//     pasteboard's public.html rep must be a body fragment.
//   - VS Code (and other editors) flag U+2028 LINE SEPARATOR / U+2029
//     PARAGRAPH SEPARATOR as "unusual line terminators". The plain-text
//     rep must use ordinary U+000A newlines.
func TestWriteFragmentsHTMLAndStripsLineSeparators(t *testing.T) {
	requirePasteboard(t)
	const marker = "vellum-fragment-marker"
	full := `<!DOCTYPE html><html><head><meta charset="utf-8"><style>body{color:red}</style></head><body><p>` + marker + `</p><p>second paragraph</p></body></html>`

	if _, err := Write(Payload{HTML: full}); err != nil {
		t.Fatalf("Write: %v", err)
	}

	htmlData := readPasteboardData(utiHTML)
	htmlStr := string(htmlData)
	if !strings.Contains(htmlStr, marker) {
		t.Errorf("HTML rep missing marker; got %q", htmlStr)
	}
	for _, forbidden := range []string{"<head>", "<style>", "<!DOCTYPE", "<html>"} {
		if strings.Contains(htmlStr, forbidden) {
			t.Errorf("HTML rep should be a body fragment, but contains %q; got %q", forbidden, htmlStr)
		}
	}

	plain := string(readPasteboardData(utiPlain))
	if strings.ContainsRune(plain, ' ') {
		t.Errorf("plain-text rep contains U+2028 LINE SEPARATOR; should have been normalised to \\n; got %q", plain)
	}
	if strings.ContainsRune(plain, ' ') {
		t.Errorf("plain-text rep contains U+2029 PARAGRAPH SEPARATOR; should have been normalised to \\n; got %q", plain)
	}
}

func TestWriteEmptyHTMLRejected(t *testing.T) {
	if _, err := Write(Payload{}); err == nil {
		t.Fatal("expected error for empty payload, got nil")
	}
}

func TestFileRefRoundTrip(t *testing.T) {
	requirePasteboard(t)
	dir := t.TempDir()
	path := dir + "/vellum-file-ref-marker.txt"
	if err := os.WriteFile(path, []byte("ref"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileRefs(FileRefPayload{Paths: []string{path}}); err != nil {
		t.Fatalf("WriteFileRefs: %v", err)
	}
	got, err := ReadFileRefs()
	if err != nil {
		t.Fatalf("ReadFileRefs: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d paths: %v", len(got), got)
	}
	if got[0] != path {
		// Allow cleaned absolute forms.
		if filepath.Clean(got[0]) != filepath.Clean(path) {
			t.Fatalf("path: got %q want %q", got[0], path)
		}
	}
}
