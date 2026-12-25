// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

// Package mcp exposes vellum's document conversion pipeline as an MCP
// (Model Context Protocol) server over streamable HTTP and stdio.
package mcp

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/marcelocantos/vellum/config"
	"github.com/marcelocantos/vellum/convert"
)

// Endpoint is one side of a conversion (source or sink) in the MCP schema.
type Endpoint struct {
	Media   string   `json:"media" jsonschema:"transport medium: file | content | clipboard | file_reference | confluence"`
	Path    string   `json:"path,omitempty" jsonschema:"absolute path (file media; or write path for file_reference)"`
	Paths   []string `json:"paths,omitempty" jsonschema:"multiple absolute paths (file media batch only)"`
	Content string   `json:"content,omitempty" jsonschema:"raw text (content media only)"`
	Format  string   `json:"format,omitempty" jsonschema:"optional document format override (markdown, html, rtf, pdf, pptx, docx, …); to.format email returns a mail body"`
}

// FilePair is sugar for Markdown → PDF file batches (legacy convert shape).
type FilePair struct {
	Input  string `json:"input" jsonschema:"absolute path to a .md file"`
	Output string `json:"output,omitempty" jsonschema:"output PDF path (defaults to input with .pdf extension)"`
}

// ConvertInput is the input schema for the unified convert tool.
type ConvertInput struct {
	From     *Endpoint      `json:"from,omitempty" jsonschema:"source medium descriptor (required unless files is set)"`
	To       *Endpoint      `json:"to,omitempty" jsonschema:"sink medium descriptor (required unless files is set)"`
	Files    []FilePair     `json:"files,omitempty" jsonschema:"legacy sugar: batch Markdown file → PDF file pairs"`
	Style    *convert.Style `json:"style,omitempty" jsonschema:"per-call style overrides; each field overlays the corresponding config-file value"`
	Backend  string         `json:"backend,omitempty" jsonschema:"renderer backend for this call: \"weasyprint\" (default) or \"prince\"; empty falls through to the config file"`
	Template string         `json:"template,omitempty" jsonschema:"PowerPoint reference deck for pptx output. Takes a .pptx or .potx path, a bare name in the templates subdirectory of $XDG_CONFIG_HOME/vellum when set, otherwise %APPDATA%\\vellum when available on Windows, with ~/.config/vellum as the fallback, or \"default\" for the installed pandoc's deck. An empty value uses the config file."`
	// ConfluenceSpace is the space key for to.media confluence. The page id
	// is remembered in the Markdown file. The API token is not an argument;
	// publish reads it from the OS keychain.
	ConfluenceSpace  string `json:"confluence_space,omitempty" jsonschema:"Confluence space key when to.media is confluence and the file has no page id yet"`
	ConfluencePage   string `json:"confluence_page,omitempty" jsonschema:"existing Confluence page id to update; empty uses the id stored in the file"`
	ConfluenceParent string `json:"confluence_parent,omitempty" jsonschema:"parent page id when creating a Confluence page"`
	ConfluenceTitle  string `json:"confluence_title,omitempty" jsonschema:"page title; empty uses front matter, the first heading, or the file name"`
}

// ConvertOutput is the structured output schema for convert.
type ConvertOutput struct {
	FromMedia  string   `json:"from_media,omitempty" jsonschema:"resolved source media"`
	ToMedia    string   `json:"to_media,omitempty" jsonschema:"resolved sink media"`
	FromFormat string   `json:"from_format,omitempty" jsonschema:"detected or forced source format"`
	ToFormat   string   `json:"to_format,omitempty" jsonschema:"detected or forced sink format"`
	Paths      []string `json:"paths,omitempty" jsonschema:"written file paths (file / file_reference sinks)"`
	Content    string   `json:"content,omitempty" jsonschema:"inline result text (content sink)"`
	Errors     []string `json:"errors,omitempty" jsonschema:"per-item errors for batch conversions"`
	MediaDir   string   `json:"media_dir,omitempty" jsonschema:"directory holding extracted import media (images, PDF pages)"`
	Assets     []string `json:"assets,omitempty" jsonschema:"absolute paths of extracted media files referenced by the Markdown"`
	// Text and Attachments are set by to.format email.
	Text        string       `json:"text,omitempty" jsonschema:"to.format email: the plain-text alternative of the HTML body (the text/plain part)"`
	Attachments []Attachment `json:"attachments,omitempty" jsonschema:"to.format email: local images the HTML body shows as cid: references; attach each inline with its Content-ID"`
}

// Attachment is one inline image of an email body.
type Attachment struct {
	CID         string `json:"cid" jsonschema:"Content-ID, without angle brackets; the HTML refers to it as cid:<cid>"`
	Path        string `json:"path" jsonschema:"absolute path of the image file"`
	ContentType string `json:"content_type" jsonschema:"MIME type of the image"`
	Filename    string `json:"filename" jsonschema:"file name to give the attachment"`
}

// serverInstructions is the server-level description clients show
// alongside the tool list. It is empty: the single convert tool carries
// its own documentation, and a second place to name tools is a second
// place to name tools that no longer exist. Anything added here must
// name only registered tools — see TestAdvertisedToolNamesResolve.
const serverInstructions = ""

// idleSessionTimeout closes HTTP MCP sessions that have gone quiet so a
// long-running brew-service process does not accumulate abandoned sessions.
const idleSessionTimeout = 30 * time.Minute

// Serve runs a vellum MCP server on stdio until the client disconnects.
// version is reported in the Implementation info sent to the client.
// Prefer HTTPHandler on the brew-service listener; this is the fallback
// for clients that cannot speak streamable HTTP.
func Serve(ctx context.Context, version string) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("loading config: %w", err)
	}
	return newServer(version, cfg.Style, cfg.Backend, cfg.Template).Run(ctx, &mcp.StdioTransport{})
}

// HTTPHandler returns a streamable HTTP handler for the vellum MCP
// server. Mount it at /mcp on the localhost daemon (same process as
// the Markdown view server). One shared MCP server instance serves
// every session; convert is request-scoped.
func HTTPHandler(version string, baseStyle *convert.Style, baseBackend, baseTemplate string) http.Handler {
	server := newServer(version, baseStyle, baseBackend, baseTemplate)
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return server
	}, &mcp.StreamableHTTPOptions{SessionTimeout: idleSessionTimeout})
}

// newServer builds the MCP server with every tool vellum exposes, ready
// to connect over any transport. Serve wires it to stdio; HTTPHandler
// wires it to streamable HTTP; the tool-name consistency check connects
// it in memory and reads the wire.
func newServer(version string, baseStyle *convert.Style, baseBackend, baseTemplate string) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{
		Name:    "vellum",
		Version: version,
	}, &mcp.ServerOptions{Instructions: serverInstructions})

	mcp.AddTool(server, &mcp.Tool{
		Name:  "convert",
		Title: "Convert between file, content, clipboard, and file references",
		Description: strings.TrimSpace(`
Convert documents across media: file, content (inline text), clipboard (rich text), and file_reference (Finder pasteboard file URLs on macOS, CF_HDROP on Windows).

Provide from + to (each with media and media-specific fields), or files for legacy Markdown→PDF batch sugar.

Examples:
  { "from": { "media": "content", "content": "# Hi" }, "to": { "media": "clipboard" } }
  { "from": { "media": "clipboard" }, "to": { "media": "content" } }
  { "from": { "media": "file", "path": "/abs/in.md" }, "to": { "media": "file", "path": "/abs/out.pdf" } }
  { "from": { "media": "file", "path": "/abs/doc.docx" }, "to": { "media": "content" } }
  { "from": { "media": "file", "path": "/abs/in.md" }, "to": { "media": "file_reference", "path": "/abs/out.pdf" } }
  { "from": { "media": "file", "path": "/abs/deck.md" }, "to": { "media": "file", "path": "/abs/deck.pptx" }, "template": "/abs/brand.pptx" }
  { "files": [{ "input": "/abs/a.md" }, { "input": "/abs/b.md", "output": "/abs/b.pdf" }] }

Formats are inferred aggressively (file extension, clipboard UTI, markdown default for content, pdf for md→file, markdown for rich→file). Optional from.format / to.format override.

Email: to.format email turns Markdown (or any importable source) into a mail body. content is an HTML fragment (one <div>, every style an inline style attribute, no <style> block, class or page CSS) for the text/html part, text is the plain-text alternative for the text/plain part. With to.media content both are returned inline; with to.media file the HTML is written to to.path and the text beside it with a .txt extension. Local PNG, JPEG, GIF and WebP images become cid: references listed in attachments (cid, path, content_type, filename): attach each inline with that Content-ID, or the image is broken. Relative image paths need from.media file. http(s) images are left for the mail client to fetch. What a mail cannot carry is degraded and reported in errors with isError set, the body still returned: math and Mermaid stay as source, SVG and data: images become their alt text, relative links lose their address. Code is not syntax-coloured, and style, backend and template do not apply.

RTF file output uses pandoc and preserves structural formatting such as bold and italic. Select it with a .rtf output path or to.format rtf.

PowerPoint: to.path ending .pptx (or to.format pptx) writes a deck through pandoc. Headings at the slide level become slides, headings above it section slides, a YAML title block the title slide; lists, tables, images, code, math and ::: notes speaker notes carry through; Mermaid blocks become PNG pictures. Optional template takes a .pptx or .potx path, a bare name in the config directory's templates folder, or default for the installed pandoc's deck. The config directory is $XDG_CONFIG_HOME/vellum when set, otherwise %APPDATA%\vellum when available on Windows, with ~/.config/vellum as the fallback.

Confluence: to.media confluence publishes the Markdown file. The page id is written into the file's front matter under confluence.page, and the next call updates that page. Pass confluence_space the first time, or confluence_page to target an existing page. Relative PNG, JPEG, and SVG images are uploaded. The API token is read from the OS keychain and is not a tool argument.

Rich import (rtf/docx/html/… via pandoc; pdf via pdftoppm+pdftotext) extracts images/page renders under os.UserCacheDir()/vellum/import (~/Library/Caches/vellum/import on macOS, %LocalAppData%\vellum\import on Windows), or VELLUM_IMPORT_CACHE when set. When an import opens a bundle, the cache tries to remove other bundles unused for more than 7 days, then evicts the oldest remaining bundles to reach 200 MiB. The current bundle is kept. Markdown image links use absolute asset paths. The result's media_dir gives the bundle directory. Clipboard import probes RTF, HTML, then PDF (e.g. PowerPoint com.adobe.pdf).

Disallowed (intractable): to.media content|clipboard with format pdf or pptx (binary out). PDF *input* is allowed; pptx input is not. clipboard and file_reference need macOS or Windows. Optional style, backend and template overlay the user config for this call only.
`),
	}, makeConvertHandler(baseStyle, baseBackend, baseTemplate))

	return server
}

func makeConvertHandler(baseStyle *convert.Style, baseBackend, baseTemplate string) func(context.Context, *mcp.CallToolRequest, ConvertInput) (*mcp.CallToolResult, ConvertOutput, error) {
	return func(ctx context.Context, _ *mcp.CallToolRequest, input ConvertInput) (*mcp.CallToolResult, ConvertOutput, error) {
		backend := input.Backend
		if backend == "" {
			backend = baseBackend
		}
		template := input.Template
		if template == "" {
			template = baseTemplate
		}
		req := &convert.Request{
			Style:            input.Style.OverlayOn(baseStyle),
			Backend:          backend,
			Template:         template,
			ConfluenceSpace:  input.ConfluenceSpace,
			ConfluencePage:   input.ConfluencePage,
			ConfluenceParent: input.ConfluenceParent,
			ConfluenceTitle:  input.ConfluenceTitle,
		}

		if len(input.Files) > 0 {
			for _, f := range input.Files {
				req.Files = append(req.Files, toFilePair(f))
			}
		} else {
			if input.From == nil || input.To == nil {
				return errorResult(fmt.Errorf("convert: provide from+to, or files for Markdown→PDF batch sugar")), ConvertOutput{}, nil
			}
			req.From = toEndpoint(input.From)
			req.To = toEndpoint(input.To)
		}

		res, err := convert.Run(ctx, req)
		out := ConvertOutput{}
		if res != nil {
			out = fromResult(res)
		}
		if err != nil {
			// SoftError still carries paths/content/errors on res; hard
			// failures may only have the error text.
			msg := err.Error()
			if res != nil {
				if m := formatMessage(out); m != "" && m != "OK" {
					msg = m + "\n" + err.Error()
				}
			}
			return &mcp.CallToolResult{
				IsError: true,
				Content: []mcp.Content{&mcp.TextContent{Text: msg}},
			}, out, nil
		}
		msg := formatMessage(out)
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: msg}},
			IsError: len(out.Paths) == 0 && out.Content == "" && len(out.Errors) > 0,
		}, out, nil
	}
}

func toEndpoint(e *Endpoint) convert.Endpoint {
	if e == nil {
		return convert.Endpoint{}
	}
	return convert.Endpoint{
		Media:   convert.Media(e.Media),
		Path:    e.Path,
		Paths:   e.Paths,
		Content: e.Content,
		Format:  e.Format,
	}
}

func toFilePair(f FilePair) convert.FilePair {
	return convert.FilePair{Input: f.Input, Output: f.Output}
}

func fromResult(r *convert.Result) ConvertOutput {
	if r == nil {
		return ConvertOutput{}
	}
	out := ConvertOutput{
		FromMedia:  string(r.FromMedia),
		ToMedia:    string(r.ToMedia),
		FromFormat: r.FromFormat,
		ToFormat:   r.ToFormat,
		Paths:      r.Paths,
		Content:    r.Content,
		Errors:     r.Errors,
		MediaDir:   r.MediaDir,
		Assets:     r.Assets,
		Text:       r.Text,
	}
	for _, a := range r.Attachments {
		out.Attachments = append(out.Attachments, Attachment{
			CID: a.CID, Path: a.Path, ContentType: a.ContentType, Filename: a.Filename,
		})
	}
	return out
}

func formatMessage(out ConvertOutput) string {
	var b strings.Builder
	if out.ToFormat == convert.FormatEmail {
		// Two bodies in one message: say which is which, for a client
		// that shows the text content and not the structured output.
		if out.Content != "" {
			b.WriteString("HTML part (content):\n" + strings.TrimRight(out.Content, "\n") + "\n\n")
		}
		if out.Text != "" && out.Content != "" {
			b.WriteString("Plain-text part (text):\n" + strings.TrimRight(out.Text, "\n") + "\n\n")
		}
	} else if out.Content != "" {
		b.WriteString(out.Content)
		if !strings.HasSuffix(out.Content, "\n") {
			b.WriteByte('\n')
		}
	}
	if len(out.Paths) > 0 {
		fmt.Fprintf(&b, "Converted %d path(s) (%s → %s):\n", len(out.Paths), out.FromMedia, out.ToMedia)
		for _, p := range out.Paths {
			fmt.Fprintf(&b, "  %s\n", p)
		}
	} else if out.Content == "" {
		if out.ToMedia == "clipboard" || out.ToMedia == string(convert.MediaClipboard) {
			fmt.Fprintf(&b, "Copied to clipboard (%s → %s).\n", out.FromMedia, out.ToMedia)
		} else if out.ToMedia == string(convert.MediaFileReference) {
			fmt.Fprintf(&b, "Placed file reference on clipboard.\n")
		}
	}
	if len(out.Attachments) > 0 {
		b.WriteString("Inline images (attach each with its Content-ID):\n")
		for _, a := range out.Attachments {
			fmt.Fprintf(&b, "  cid:%s  %s  (%s)\n", a.CID, a.Path, a.ContentType)
		}
	}
	if out.MediaDir != "" {
		fmt.Fprintf(&b, "Media dir: %s\n", out.MediaDir)
	}
	if len(out.Assets) > 0 {
		fmt.Fprintf(&b, "Assets (%d):\n", len(out.Assets))
		for _, a := range out.Assets {
			fmt.Fprintf(&b, "  %s\n", a)
		}
	}
	if len(out.Errors) > 0 {
		b.WriteString("Errors:\n")
		for _, e := range out.Errors {
			fmt.Fprintf(&b, "  %s\n", e)
		}
	}
	s := strings.TrimRight(b.String(), "\n")
	if s == "" {
		return "OK"
	}
	return s
}

func errorResult(err error) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}},
	}
}
