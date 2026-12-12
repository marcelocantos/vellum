// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package mdmath

import "strings"

// CodeForm is one CommonMark code form holding a dollar payload.
// Src wraps the form in a $$ pair and a following $y$, which is math
// outside the code. A scanner that lets display math cover code takes
// the payload; PayloadAt is the payload's byte offset in Src.
type CodeForm struct {
	Name      string
	Payload   string
	PayloadAt int
	Src       string
}

// Code payloads every form is checked with: a matched pair, a doubled
// dollar, and one unbalanced dollar.
var CodePayloads = []string{"$x$", "$$", "$"}

// CodeForms is every code form 🎯T65 names, crossed with CodePayloads.
// The catalogue is shared by the Find, HTML, PDF, viewer and ADF checks
// so the rows cannot drift apart.
func CodeForms() []CodeForm {
	type builder struct {
		name  string
		build func(payload string) string
	}
	forms := []builder{
		{"span-1", func(p string) string { return "`" + p + "`\n" }},
		{"span-2", func(p string) string { return "``" + p + "``\n" }},
		{"span-3", func(p string) string { return "```" + p + "```\n" }},
		{"span-4", func(p string) string { return "````" + p + "````\n" }},
		{"span-padded", func(p string) string { return "` " + p + " `\n" }},
		{"fence", func(p string) string { return "```\n" + p + "\n```\n" }},
		{"fence-1", func(p string) string { return " ```\n " + p + "\n ```\n" }},
		{"fence-3", func(p string) string { return "   ```\n" + p + "\n   ```\n" }},
		{"tilde", func(p string) string { return "~~~\n" + p + "\n~~~\n" }},
		{"tilde-2", func(p string) string { return "  ~~~\n" + p + "\n  ~~~\n" }},
		// A blank line first: an indented code block cannot interrupt the
		// opening $$ paragraph, so without it the dollars are not code.
		{"indent", func(p string) string { return "\n    " + p + "\n\n" }},
		{"tab", func(p string) string { return "\n\t" + p + "\n\n" }},
		{"list-span", func(p string) string { return "- `" + p + "`\n" }},
		{"list-fence", func(p string) string { return "1. ```\n   " + p + "\n   ```\n" }},
		{"list-indent", func(p string) string { return "- item\n\n      " + p + "\n" }},
		{"quote-span", func(p string) string { return "> `" + p + "`\n" }},
		{"quote-fence", func(p string) string { return "> ```\n> " + p + "\n> ```\n" }},
		{"quote-indent", func(p string) string { return ">     " + p + "\n" }},
		{"quote-list", func(p string) string { return "> - `" + p + "`\n" }},
		{"table", func(p string) string { return "| h |\n| --- |\n| `" + p + "` |\n" }},
	}
	out := make([]CodeForm, 0, len(forms)*len(CodePayloads))
	for _, f := range forms {
		for _, p := range CodePayloads {
			body := f.build(p)
			at := strings.Index(body, p)
			if at < 0 {
				panic("mdmath: code form " + f.name + " dropped payload " + p)
			}
			const open = "$$\n"
			out = append(out, CodeForm{
				Name:      f.name + "/" + p,
				Payload:   p,
				PayloadAt: len(open) + at,
				Src:       open + body + "$$\n\n$y$\n",
			})
		}
	}
	return out
}

// JoinedCodeForms is every CodeForm source in order. PayloadAt values
// shift by the bytes written before each source.
func JoinedCodeForms() (string, []CodeForm) {
	forms := CodeForms()
	var b strings.Builder
	for i, f := range forms {
		forms[i].PayloadAt = b.Len() + f.PayloadAt
		b.WriteString(f.Src)
	}
	return b.String(), forms
}

// PayloadHeld reports whether texts, each a code element's own text, has
// payload as one whole line. A math error that quotes the same characters
// is not code text, so it does not count.
func PayloadHeld(texts []string, payload string) bool {
	for _, text := range texts {
		for _, line := range strings.Split(text, "\n") {
			if strings.TrimSpace(line) == payload {
				return true
			}
		}
	}
	return false
}
