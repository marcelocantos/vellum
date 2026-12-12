// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package mdmath

import (
	"reflect"
	"testing"
)

// Every form of code CommonMark has keeps its dollars.
func TestFind_NoMathInCode(t *testing.T) {
	for _, src := range []string{
		"```\n$E = mc^2$\n```\n",
		" ```\n $E = mc^2$\n ```\n",
		"   ```\n$E = mc^2$\n   ```\n",
		"~~~\n$E = mc^2$\n~~~\n",
		"  ~~~ text\n$a$ and $b$\n  ~~~\n",
		"````\n```\n$a$\n```\n````\n",
		"``` $info$\nx\n```\n",
		"    price is $5 and $10\n",
		"para\n\n\tcost $5 and $10\n",
		"``$x$``\n",
		"`` a ` $b$ ``\n",
		"- item\n\n      $x$ in list code\n",
		"> ```\n> $x$\n> ```\n",
		"1. ```\n   $x$\n   ```\n",
		"```\n$$\nx\n$$\n```\n",
		"~~~\nunclosed fence $x$\n",
	} {
		if spans := Find(src); len(spans) != 0 {
			t.Errorf("%q: math found in code: %+v", src, spans)
		}
	}
}

// Every code form, with $x$, $$, and an unbalanced $, wrapped in a $$
// pair. The pair is display math only when it does not cover the code;
// $y$ after it is math either way.
func TestFind_CodeFormsKeepDollars(t *testing.T) {
	for _, f := range CodeForms() {
		t.Run(f.Name, func(t *testing.T) {
			spans := Find(f.Src)
			for _, sp := range spans {
				if sp.Start < f.PayloadAt+len(f.Payload) && sp.End > f.PayloadAt {
					t.Fatalf("math took %q at %d: %+v\n%s", f.Payload, f.PayloadAt, spans, f.Src)
				}
			}
			if !hasExpr(spans, "y") {
				t.Fatalf("math outside code missing: %+v\n%s", spans, f.Src)
			}
		})
	}
}

// The same rows in one document: a $$ line that closed one row must not
// pair with the next row's opener across that row's code.
func TestFind_JoinedCodeFormsKeepDollars(t *testing.T) {
	src, forms := JoinedCodeForms()
	spans := Find(src)
	if len(spans) == 0 {
		t.Fatal("no math outside code")
	}
	for _, f := range forms {
		for _, sp := range spans {
			if sp.Start < f.PayloadAt+len(f.Payload) && sp.End > f.PayloadAt {
				t.Errorf("%s: math [%d:%d] %q covers %q", f.Name, sp.Start, sp.End, sp.Expr, f.Payload)
			}
		}
	}
}

func hasExpr(spans []Span, expr string) bool {
	for _, sp := range spans {
		if sp.Expr == expr {
			return true
		}
	}
	return false
}

func TestFind_MathOutsideCode(t *testing.T) {
	cases := []struct {
		src  string
		want []Span
	}{
		{"a $x$ b\n", []Span{{2, 5, "x", false}}},
		{"`$5` then $y$\n", []Span{{10, 13, "y", false}}},
		{"``$5`` $y$\n", []Span{{7, 10, "y", false}}},
		{"$a `b` c$\n", []Span{{0, 9, "a `b` c", false}}},
		{"```\n$$\n```\n\n$$\nx = 1\n$$\n", []Span{{12, 23, "x = 1", true}}},
		{"    $code$\n\n$$\nx\n$$\n\n$y$\n", []Span{{12, 19, "x", true}, {21, 24, "y", false}}},
		// Not display math (text after the closing $$), so the inline rule
		// reads it as the old regular expression did.
		{"$$\na\n$$ and $b$\n", []Span{{6, 13, "and", false}}},
		{"cost $5 and $10\n", []Span{{5, 13, "5 and", false}}},
	}
	for _, c := range cases {
		if got := Find(c.src); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q:\n got %+v\nwant %+v", c.src, got, c.want)
		}
	}
}

func TestFind_MathAdjacentToCode(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		want      []string
		display   bool
	}{
		{"inline-before-and-after", "$a$`$x$`$b$\nUnmatched $\n", []string{"$a$", "$b$"}, false},
		{"inline-list", "- ``$``$a$\n", []string{"$a$"}, false},
		{"inline-quote", "> $a$`$`\n", []string{"$a$"}, false},
		{"inline-table", "| Header |\n| --- |\n| `$x$`$a$ |\n", []string{"$a$"}, false},
		{"display-before-and-after", "$$\na\n$$\n```\n$x$\n$$\n```\n$$\nb\n$$\n", []string{"$$\na\n$$", "$$\nb\n$$"}, true},
		{"display-after-rejected-pair", "$$\n~~~\n$x$\n~~~\n$$\n$$\nb\n$$\n", []string{"$$\nb\n$$"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, span := range Find(tc.src) {
				if span.Display != tc.display {
					t.Errorf("unexpected math mode: %+v", span)
				}
				got = append(got, tc.src[span.Start:span.End])
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("math = %q, want %q", got, tc.want)
			}
		})
	}
}
