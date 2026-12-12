// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package importer

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/marcelocantos/vellum/internal/testdeps"
)

func TestImportBytes_HTML(t *testing.T) {
	testdeps.Need(t, "pandoc")
	t.Setenv("VELLUM_IMPORT_CACHE", t.TempDir())
	html := []byte(`<h1>Title</h1>
<p>Body with <strong>bold</strong> and <em>italic</em>.</p>
<ul><li>Alpha</li><li>Beta</li></ul>`)

	r, err := ImportBytes(context.Background(), html, &Options{Format: "html"})
	if err != nil {
		t.Fatalf("ImportBytes: %v", err)
	}
	md := r.Markdown
	for _, want := range []string{"# Title", "**bold**", "*italic*", "Alpha", "Beta"} {
		if !strings.Contains(md, want) {
			t.Errorf("output missing %q\nGot:\n%s", want, md)
		}
	}
}

func TestImportFile_RTF(t *testing.T) {
	testdeps.Need(t, "pandoc")
	t.Setenv("VELLUM_IMPORT_CACHE", t.TempDir())
	dir := t.TempDir()
	rtfPath := filepath.Join(dir, "doc.rtf")
	rtf := `{\rtf1\ansi
{\fonttbl{\f0 Helvetica;}}
\f0\fs28 \b VELLUM_RTF_HEADING\b0\par
Body \b emphasis\b0  and \i slant\i0 .\par
}`
	if err := os.WriteFile(rtfPath, []byte(rtf), 0o644); err != nil {
		t.Fatalf("write rtf: %v", err)
	}

	r, err := ImportFile(context.Background(), rtfPath, &Options{})
	if err != nil {
		t.Fatalf("ImportFile: %v", err)
	}
	md := r.Markdown
	for _, want := range []string{"VELLUM_RTF_HEADING", "**emphasis**", "*slant*"} {
		if !strings.Contains(md, want) {
			t.Errorf("output missing %q\nGot:\n%s", want, md)
		}
	}
}

func TestImportFile_HTMLWithImageExtractsMedia(t *testing.T) {
	// The cited regression reports success when the HTML names an image
	// that never lands on disk. The old body only required "Hi" and a
	// MediaDir, which ImportFile creates before pandoc extracts anything.
	cache := t.TempDir()
	missing := filepath.Join(cache, "dot.png")
	decoy := Result{
		Markdown: "Hi\n\n![dot](" + missing + ")",
		MediaDir: cache,
		Assets:   []string{missing},
	}
	png := tinyPNG()
	if err := htmlImageOnDisk(decoy, png); err == nil {
		t.Fatal("negative control: an image named in the import but missing on disk still counts as extracted")
	}
	if !strings.Contains(decoy.Markdown, "Hi") || decoy.MediaDir == "" {
		t.Fatal("negative control setup: the old check required only Hi and a media directory")
	}
	wrong := filepath.Join(cache, "other.png")
	if err := os.WriteFile(wrong, []byte("not-the-named-png"), 0o644); err != nil {
		t.Fatal(err)
	}
	swapped := Result{
		Markdown: "Hi\n\n![dot](" + wrong + ")",
		MediaDir: cache,
		Assets:   []string{wrong},
	}
	if err := htmlImageOnDisk(swapped, png); err == nil {
		t.Fatal("negative control: a different file on disk still counts as the image the HTML named")
	}

	testdeps.Need(t, "pandoc")
	t.Setenv("VELLUM_IMPORT_CACHE", cache)
	work := t.TempDir()
	imgPath := filepath.Join(work, "dot.png")
	if err := os.WriteFile(imgPath, png, 0o644); err != nil {
		t.Fatal(err)
	}
	sourceDir := t.TempDir()
	// A same-named file beside the source must not change which image
	// Pandoc finds through its existing working-directory lookup.
	if err := os.WriteFile(filepath.Join(sourceDir, "dot.png"), []byte("source directory decoy"), 0o644); err != nil {
		t.Fatal(err)
	}
	html := []byte(`<p>Hi <img src="dot.png" alt="dot"/></p>`)
	htmlFile := filepath.Join(sourceDir, "in.html")
	if err := os.WriteFile(htmlFile, html, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(work)
	r, err := ImportFile(context.Background(), htmlFile, &Options{Format: "html"})
	if err != nil {
		t.Fatalf("ImportFile: %v", err)
	}
	if !strings.Contains(r.Markdown, "Hi") {
		t.Fatalf("md=%q", r.Markdown)
	}
	if err := htmlImageOnDisk(r, png); err != nil {
		t.Fatal(err)
	}
}

// htmlImageOnDisk is the shipped outcome for an HTML import that names
// an image: that image's bytes are on disk, and the Markdown points at
// them. A non-empty MediaDir is not that outcome — ImportFile creates
// the directory before pandoc runs, even when the image never lands.
func htmlImageOnDisk(r Result, png []byte) error {
	if len(r.Assets) != 1 {
		return fmt.Errorf("assets = %v, want the one png", r.Assets)
	}
	rel, err := filepath.Rel(r.MediaDir, r.Assets[0])
	if err != nil || !filepath.IsLocal(rel) || rel == "." {
		return fmt.Errorf("asset %s was not extracted under %s", r.Assets[0], r.MediaDir)
	}
	got, err := os.ReadFile(r.Assets[0])
	if err != nil {
		return fmt.Errorf("named image not on disk: %s: %v", r.Assets[0], err)
	}
	if !bytes.Equal(got, png) {
		return fmt.Errorf("asset %s is not the image the HTML named (%d bytes)", r.Assets[0], len(got))
	}
	if !strings.Contains(r.Markdown, r.Assets[0]) {
		return fmt.Errorf("markdown does not reference %s:\n%s", r.Assets[0], r.Markdown)
	}
	return nil
}

// pdfExtractedWords is the shipped outcome for a PDF import: the words
// pdftotext pulled out of the document are in the Markdown. The heading
// ImportPDF always writes ("PDF import") is not those words.
func pdfExtractedWords(md string) error {
	for _, want := range []string{"VellumPDF", "Hello PDF"} {
		if !strings.Contains(md, want) {
			return fmt.Errorf("extracted text missing %q: %s", want, md)
		}
	}
	return nil
}

func TestImportPDF_Smoke(t *testing.T) {
	// Heading, source line, and page image are written before any
	// extracted text. The old check only required "PDF import", so this
	// Markdown passed while the document's words were gone.
	headingOnly := "# PDF import\n\nSource: `p.pdf`\n\n## Pages\n\n### Page 1\n\n![page 1](/tmp/page-1.png)\n\n"
	if err := pdfExtractedWords(headingOnly); err == nil {
		t.Fatal("negative control: heading-only Markdown still counts as the extracted document")
	}
	if !strings.Contains(headingOnly, "PDF import") {
		t.Fatal("negative control setup: heading-only Markdown lost the heading the old check required")
	}

	testdeps.Need(t, PDFToPPMDep.Name, PDFToTextDep.Name)
	if err := CheckPDFDeps(); err != nil {
		t.Fatalf("PDF deps present on PATH but CheckPDFDeps failed: %v", err)
	}
	testdeps.Need(t, "weasyprint")
	t.Setenv("VELLUM_IMPORT_CACHE", t.TempDir())
	dir := t.TempDir()
	html := filepath.Join(dir, "p.html")
	pdf := filepath.Join(dir, "p.pdf")
	if err := os.WriteFile(html, []byte(`<html><body><h1>VellumPDF</h1><p>Hello PDF page.</p></body></html>`), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("weasyprint", html, pdf)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("weasyprint failed: %v %s", err, out)
	}
	r, err := ImportPDF(context.Background(), pdf, filepath.Join(dir, "media"))
	if err != nil {
		t.Fatalf("ImportPDF: %v", err)
	}
	if !strings.Contains(r.Markdown, "PDF import") {
		t.Fatalf("md=%q", r.Markdown)
	}
	if err := pdfExtractedWords(r.Markdown); err != nil {
		t.Fatal(err)
	}
	if len(r.Assets) == 0 {
		t.Fatal("expected page image assets")
	}
	for _, a := range r.Assets {
		if _, err := os.Stat(a); err != nil {
			t.Errorf("asset missing: %s: %v", a, err)
		}
		if !strings.Contains(r.Markdown, a) {
			t.Errorf("markdown missing absolute asset path %s", a)
		}
	}
}

func tinyPNG() []byte {
	return []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d,
		0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53, 0xde, 0x00, 0x00, 0x00,
		0x0c, 0x49, 0x44, 0x41, 0x54, 0x08, 0xd7, 0x63, 0xf8, 0xcf, 0xc0, 0x00,
		0x00, 0x00, 0x03, 0x00, 0x01, 0x00, 0x05, 0xfe, 0xd4, 0xef, 0x00, 0x00,
		0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82,
	}
}

func TestImportBytes_RejectsEmptyFormat(t *testing.T) {
	if _, err := ImportBytes(context.Background(), []byte("anything"), &Options{}); err == nil {
		t.Error("expected error for empty format, got nil")
	}
}

func TestImportBytes_RejectsEmptyInput(t *testing.T) {
	if _, err := ImportBytes(context.Background(), nil, &Options{Format: "html"}); err == nil {
		t.Error("expected error for empty input, got nil")
	}
}

func TestAbsolutizeMedia(t *testing.T) {
	dir := t.TempDir()
	img := filepath.Join(dir, "x.png")
	if err := os.WriteFile(img, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	md := "see ![a](x.png) please"
	out, assets, err := AbsolutizeMedia(md, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, img) {
		t.Fatalf("out=%q", out)
	}
	if len(assets) != 1 || assets[0] != img {
		t.Fatalf("assets=%v", assets)
	}
}
