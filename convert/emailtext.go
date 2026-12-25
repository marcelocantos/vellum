// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package convert

import (
	"strconv"
	"strings"
	"unicode/utf8"

	nethtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// emailBlocks are the elements the plain-text part lays out as blocks.
// Anything else is inline text.
var emailBlocks = map[atom.Atom]bool{
	atom.H1: true, atom.H2: true, atom.H3: true, atom.H4: true, atom.H5: true, atom.H6: true,
	atom.P: true, atom.Div: true, atom.Blockquote: true, atom.Pre: true,
	atom.Ul: true, atom.Ol: true, atom.Li: true, atom.Table: true, atom.Hr: true,
	atom.Dl: true, atom.Dt: true, atom.Dd: true, atom.Details: true, atom.Summary: true,
	atom.Figure: true, atom.Figcaption: true,
}

// brMark stands for a <br> while whitespace is collapsed around it.
const brMark = "\x00"

// emailText is the text/plain part for the tree normalise produced: what
// a person would type in a plain mail. Headings are underlined or bare,
// links carry their address in brackets, lists and quotes keep their
// markers, tables are aligned columns, code is indented. Lines are not
// wrapped; the mail client does that.
func emailText(root *nethtml.Node) string {
	lines := textChildren(root, false)
	return strings.Join(lines, "\n") + "\n"
}

// textChildren lays out the children of a block: runs of inline content
// become paragraphs, block children are laid out on their own. tight
// leaves no blank line between them (a list item with no paragraphs).
func textChildren(parent *nethtml.Node, tight bool) []string {
	var out []string
	var inline strings.Builder
	add := func(block []string) {
		if len(block) == 0 {
			return
		}
		if len(out) > 0 && !tight {
			out = append(out, "")
		}
		out = append(out, block...)
	}
	flush := func() {
		if s := collapseText(inline.String()); s != "" {
			add(strings.Split(s, "\n"))
		}
		inline.Reset()
	}
	for c := parent.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == nethtml.ElementNode && emailBlocks[c.DataAtom] {
			flush()
			add(textBlock(c))
			continue
		}
		textInline(c, &inline)
	}
	flush()
	return out
}

func textBlock(n *nethtml.Node) []string {
	switch n.DataAtom {
	case atom.H1, atom.H2:
		lines := textChildren(n, true)
		if len(lines) == 0 {
			return nil
		}
		rule := "="
		if n.DataAtom == atom.H2 {
			rule = "-"
		}
		width := 0
		for _, l := range lines {
			width = max(width, utf8.RuneCountInString(l))
		}
		return append(lines, strings.Repeat(rule, width))
	case atom.Blockquote:
		return prefixLines(textChildren(n, false), "> ", "> ")
	case atom.Pre:
		code := strings.TrimRight(nodeText(n), "\n")
		return prefixLines(strings.Split(code, "\n"), "    ", "    ")
	case atom.Ul, atom.Ol:
		return textList(n)
	case atom.Table:
		return textTable(n)
	case atom.Hr:
		return []string{strings.Repeat("-", 40)}
	case atom.Dd:
		return prefixLines(textChildren(n, false), "    ", "    ")
	default:
		return textChildren(n, false)
	}
}

func textList(list *nethtml.Node) []string {
	num := 1
	if s := getAttr(list, "start"); s != "" {
		if v, err := strconv.Atoi(s); err == nil {
			num = v
		}
	}
	loose := false
	for li := list.FirstChild; li != nil; li = li.NextSibling {
		for c := li.FirstChild; c != nil; c = c.NextSibling {
			if c.DataAtom == atom.P {
				loose = true
			}
		}
	}
	var out []string
	for li := list.FirstChild; li != nil; li = li.NextSibling {
		if li.DataAtom != atom.Li {
			continue
		}
		marker := "- "
		if list.DataAtom == atom.Ol {
			marker = strconv.Itoa(num) + ". "
			num++
		}
		lines := textChildren(li, !loose)
		if len(lines) == 0 {
			lines = []string{""}
		}
		// A task item says its state in brackets, as it is typed.
		if rest, ok := strings.CutPrefix(lines[0], "☑ "); ok {
			lines[0] = "[x] " + rest
		} else if rest, ok := strings.CutPrefix(lines[0], "☐ "); ok {
			lines[0] = "[ ] " + rest
		}
		if loose && len(out) > 0 {
			out = append(out, "")
		}
		out = append(out, prefixLines(lines, marker, strings.Repeat(" ", len(marker)))...)
	}
	return out
}

func textTable(table *nethtml.Node) []string {
	var rows [][]string
	header := -1 // index of the last header row
	var walk func(n *nethtml.Node, inHead bool)
	walk = func(n *nethtml.Node, inHead bool) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type != nethtml.ElementNode {
				continue
			}
			switch c.DataAtom {
			case atom.Tr:
				var cells []string
				for cell := c.FirstChild; cell != nil; cell = cell.NextSibling {
					if cell.DataAtom == atom.Td || cell.DataAtom == atom.Th {
						var b strings.Builder
						for k := cell.FirstChild; k != nil; k = k.NextSibling {
							textInline(k, &b)
						}
						cells = append(cells, strings.ReplaceAll(collapseText(b.String()), "\n", " "))
					}
				}
				if inHead {
					header = len(rows)
				}
				rows = append(rows, cells)
			default:
				walk(c, inHead || c.DataAtom == atom.Thead)
			}
		}
	}
	walk(table, false)

	var widths []int
	for _, r := range rows {
		for i, cell := range r {
			if i >= len(widths) {
				widths = append(widths, 0)
			}
			widths[i] = max(widths[i], utf8.RuneCountInString(cell))
		}
	}
	var out []string
	for i, r := range rows {
		parts := make([]string, len(widths))
		for j, w := range widths {
			cell := ""
			if j < len(r) {
				cell = r[j]
			}
			parts[j] = cell + strings.Repeat(" ", w-utf8.RuneCountInString(cell))
		}
		out = append(out, strings.TrimRight(strings.Join(parts, " | "), " "))
		if i == header {
			rule := make([]string, len(widths))
			for j, w := range widths {
				rule[j] = strings.Repeat("-", w)
			}
			out = append(out, strings.Join(rule, "-+-"))
		}
	}
	return out
}

// textInline writes n as running text. A link is followed by its address
// unless the text already is the address.
func textInline(n *nethtml.Node, b *strings.Builder) {
	switch n.Type {
	case nethtml.TextNode:
		b.WriteString(n.Data)
		return
	case nethtml.ElementNode:
	default:
		return
	}
	switch n.DataAtom {
	case atom.Br:
		b.WriteString(brMark)
		return
	case atom.Img:
		if alt := getAttr(n, "alt"); alt != "" {
			b.WriteString("[image: " + alt + "]")
		} else {
			b.WriteString("[image]")
		}
		return
	}
	var inner strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == nethtml.ElementNode && emailBlocks[c.DataAtom] {
			// A block inside inline markup (raw HTML): keep its words.
			inner.WriteString(" " + strings.Join(textBlock(c), " ") + " ")
			continue
		}
		textInline(c, &inner)
	}
	b.WriteString(inner.String())
	if n.DataAtom == atom.A {
		href := strings.TrimSpace(getAttr(n, "href"))
		label := strings.TrimSpace(inner.String())
		bare := strings.TrimPrefix(strings.TrimPrefix(href, "mailto:"), "tel:")
		if href != "" && label != href && label != bare {
			b.WriteString(" (" + href + ")")
		}
	}
}

// collapseText folds whitespace the way a browser does for running text,
// keeping the line breaks <br> asked for.
func collapseText(s string) string {
	s = strings.ReplaceAll(s, "\u00a0", " ")
	parts := strings.Split(s, brMark)
	for i, p := range parts {
		parts[i] = strings.Join(strings.Fields(p), " ")
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

func prefixLines(lines []string, first, rest string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		p := rest
		if i == 0 {
			p = first
		}
		out[i] = strings.TrimRight(p+l, " ")
	}
	return out
}
