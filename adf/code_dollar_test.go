// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package adf_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/marcelocantos/vellum/adf"
	"github.com/marcelocantos/vellum/internal/mdmath"
)

// dollarsStayInADFCode is the regression check for “a dollar sign inside
// inline code stays in the ADF code span”, plus the fenced $also$ in the
// same fixture. Latex residue is not code.
func dollarsStayInADFCode(doc *adf.Document) error {
	inline, blocks, _ := codeAndLatex(doc)
	if !mdmath.PayloadHeld(inline, "$notmath$") {
		return fmt.Errorf("inline code lost $notmath$: %q", inline)
	}
	if !mdmath.PayloadHeld(blocks, "$also$") {
		return fmt.Errorf("fenced code lost $also$: %q", blocks)
	}
	return nil
}

// withoutDollars is the cited wrong output: the words remain, the dollars
// do not.
func withoutDollars(doc *adf.Document) *adf.Document {
	raw, err := json.Marshal(doc)
	if err != nil {
		panic(err)
	}
	var bad adf.Document
	if err := json.Unmarshal([]byte(strings.ReplaceAll(string(raw), "$", "")), &bad); err != nil {
		panic(err)
	}
	return &bad
}

func testCodeFormDollarsInADF(t *testing.T) {
	t.Helper()
	// A latex block that merely quotes a code fence is the failure mode.
	quoted := &adf.Document{Content: []adf.Node{{
		Type:    "codeBlock",
		Attrs:   map[string]any{"language": "latex"},
		Content: []adf.Node{{Type: "text", Text: "```\n$x$\n```"}},
	}}}
	inline, blocks, _ := codeAndLatex(quoted)
	if mdmath.PayloadHeld(inline, "$x$") || mdmath.PayloadHeld(blocks, "$x$") {
		t.Fatal("negative control: latex that quotes $x$ still counts as code")
	}

	for _, f := range mdmath.CodeForms() {
		t.Run(f.Name, func(t *testing.T) {
			doc, err := adf.Convert(f.Src, nil)
			if err != nil {
				t.Fatal(err)
			}
			inline, blocks, latex := codeAndLatex(doc)
			code := append(inline, blocks...)
			if !mdmath.PayloadHeld(code, f.Payload) {
				t.Fatalf("%q not in code: code=%q latex=%q", f.Payload, code, latex)
			}
			if !mdmath.PayloadHeld(latex, "y") {
				t.Fatalf("math outside code missing: latex=%q", latex)
			}
		})
	}
}

func codeAndLatex(doc *adf.Document) (inline, blocks, latex []string) {
	var walk func([]adf.Node)
	walk = func(ns []adf.Node) {
		for _, n := range ns {
			if n.Type == "codeBlock" {
				text := blockText(n)
				lang, _ := n.Attrs["language"].(string)
				if lang == "latex" || lang == "math" {
					latex = append(latex, text)
				} else {
					blocks = append(blocks, text)
				}
				continue
			}
			if n.Type == "text" && mark(n, "code") {
				inline = append(inline, n.Text)
			}
			walk(n.Content)
		}
	}
	walk(doc.Content)
	return inline, blocks, latex
}

func blockText(n adf.Node) string {
	var b strings.Builder
	var walk func(adf.Node)
	walk = func(n adf.Node) {
		if n.Type == "text" {
			b.WriteString(n.Text)
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

func mark(n adf.Node, kind string) bool {
	for _, m := range n.Marks {
		if m.Type == kind {
			return true
		}
	}
	return false
}
