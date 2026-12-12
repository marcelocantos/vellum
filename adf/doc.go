// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

// Package adf converts Markdown to Atlassian Document Format (ADF) for
// Confluence-oriented sinks (Rovo MCP contentFormat=adf, or direct REST).
//
// The conversion is pure: no network, no Confluence credentials, and no
// mmdc rendering. Mermaid fences become extension nodes that preserve
// source for a Confluence Mermaid macro; media edges follow an explicit
// ImagePolicy (never silent link demotion). ImagePolicyFile records a
// relative PNG, JPEG, or SVG as a media id prefixed with LocalFilePrefix
// so a publisher can upload it; this package still does not read files.
//
// # Declared residue
//
// The following Markdown / vellum specials are intentionally not given a
// full Confluence-native mapping yet and are handled as documented so they
// are not silently wrong:
//
//   - KaTeX / LaTeX math ($…$ and $$…$$): rewritten to fenced latex source and
//     emitted as a codeBlock with language "latex" so the expression is
//     preserved and visible, not left as prose with dollar signs or dropped.
//     Explicit ```latex fences take the same path.
//   - Inline raw HTML other than trivial line breaks: ignored or reduced to
//     text where goldmark surfaces it; not mapped to storage macros.
//   - Footnotes and definition lists: not specially mapped (GFM core path
//     only for T26); content may appear as ordinary blocks if goldmark
//     flattens them.
//
// # Nesting
//
// Confluence rejects a paragraph inside a task item, and the published ADF
// schema agrees: taskItem content is inline. Convert flattens a task item
// as follows. Consecutive paragraphs at the start of an item become one
// inline sequence separated by a hardBreak. A nested task list stays inside
// the parent task list until a lifted block interrupts it. Other blocks,
// including any paragraphs after that interruption, follow in source order.
// An image splits its paragraph or heading into sibling blocks. A block
// that the schema disallows inside a quote splits the quote at that point.
// In an ordinary list item, the first disallowed block and the rest of that
// item follow the list in order. The next item resumes the list with its
// original number. Each source item gets one marker.
//
// Inline code keeps its text and any link. The ADF schema excludes strong,
// emphasis and strikethrough on the same text node as a code mark, so the
// converter omits those styles on the code span.
//
// Callers that need equation macros or HTML passthrough should extend
// ConvertArgs and the walker deliberately rather than relying on silent
// defaults.
package adf
