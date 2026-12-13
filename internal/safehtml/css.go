// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package safehtml

import (
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/css"
)

// cssDecoded canonicalizes legacy escaped SVG paint. The result goes
// through token validation before it replaces the attribute.
func cssDecoded(css string) string {
	if !strings.Contains(css, `\`) && !strings.ContainsAny(css, "\r\f\x00") {
		return css
	}
	css = strings.ReplaceAll(css, "\r\n", "\n")
	css = strings.ReplaceAll(css, "\r", "\n")
	css = strings.ReplaceAll(css, "\f", "\n")
	css = strings.ReplaceAll(css, "\x00", "\uFFFD")
	if !strings.Contains(css, `\`) {
		return css
	}
	var b strings.Builder
	b.Grow(len(css))
	for i := 0; i < len(css); {
		if css[i] != '\\' {
			b.WriteByte(css[i])
			i++
			continue
		}
		i++
		if i >= len(css) {
			b.WriteRune('\uFFFD')
			break
		}
		if css[i] == '\n' {
			i++
			continue
		}
		if isHex(css[i]) {
			j := i
			for n := 0; n < 6 && j < len(css) && isHex(css[j]); n++ {
				j++
			}
			r, err := strconv.ParseUint(css[i:j], 16, 32)
			i = j
			if i < len(css) && isCSSSpace(css[i]) {
				i++
			}
			if err != nil || r == 0 || r > 0x10FFFF || (r >= 0xD800 && r <= 0xDFFF) {
				b.WriteRune('\uFFFD')
			} else {
				b.WriteRune(rune(r))
			}
			continue
		}
		r, size := utf8.DecodeRuneInString(css[i:])
		b.WriteRune(r)
		i += size
	}
	return b.String()
}

func isHex(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func isCSSSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n'
}

// These are the paint, label and layout properties emitted by Mermaid and
// KaTeX. In particular there is no arbitrary custom property, animation,
// positioning, or overflow that a fragment can set.
const fragmentCSSProperties = " alignment-baseline background background-color border border-bottom border-bottom-width border-collapse border-color border-radius border-style border-width box-sizing color cursor display dominant-baseline fill fill-opacity fill-rule font font-family font-size font-style font-variant font-weight height letter-spacing line-height margin margin-bottom margin-left margin-right margin-top marker-end marker-mid marker-start max-height max-width min-height min-width opacity padding padding-bottom padding-left padding-right padding-top paint-order shape-rendering stop-color stop-opacity stroke stroke-dasharray stroke-dashoffset stroke-linecap stroke-linejoin stroke-opacity stroke-width text-align text-anchor text-decoration text-overflow transform transform-origin vertical-align visibility white-space width word-break word-spacing word-wrap "

var (
	diagramID     = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_-]*$`)
	cssSelector   = regexp.MustCompile(`^[a-zA-Z0-9_ .#*,:>+~\t\r\n-]+$`)
	localPaintURL = regexp.MustCompile(`(?i)^url\(\s*(?:#[a-z0-9_.-]+|"#[a-z0-9_.-]+"|'#[a-z0-9_.-]+')\s*\)$`)
)

// diagramStyles accepts flat rules and gives every selector a subject in
// the diagram's own SVG. At-rules and nesting have wider side effects,
// so only ordinary rule sets are emitted.
func diagramStyles(source, id string) string {
	if !diagramID.MatchString(id) {
		return ""
	}
	prefix := ":where(svg#" + id + ",svg#" + id + " *):is("
	parser := css.NewParser(parse.NewInputString(source), false)
	var sheet, declarations strings.Builder
	var selector string
	depth := 0
	for {
		grammar, _, name := parser.Next()
		switch grammar {
		case css.ErrorGrammar:
			return sheet.String()
		case css.BeginAtRuleGrammar:
			depth++
		case css.EndAtRuleGrammar:
			depth--
		case css.BeginRulesetGrammar:
			if depth == 0 {
				var prelude strings.Builder
				declarations.Reset()
				for _, token := range parser.Values() {
					prelude.Write(token.Data)
				}
				selector = prelude.String()
				if value, ok := strings.CutPrefix(selector, prefix); ok {
					selector, _ = strings.CutSuffix(value, ")")
				}
			}
			depth++
		case css.DeclarationGrammar:
			if depth == 1 && selector != "" {
				if value, ok := fragmentDeclaration(string(name), parser.Values()); ok {
					declarations.WriteString(string(name) + ":" + value + ";")
				}
			}
		case css.EndRulesetGrammar:
			depth--
			if depth == 0 && declarations.Len() > 0 && cssSelector.MatchString(selector) {
				sheet.WriteString(prefix + selector + "){" + declarations.String() + "}")
			}
		}
	}
}

// fragmentInlineStyle validates each declaration on its own and preserves
// the formatting of accepted inline dimensions for the fit pipeline.
func fragmentInlineStyle(style string, math bool) string {
	var out strings.Builder
	for remaining := style; remaining != ""; {
		decl, rest, semi := strings.Cut(remaining, ";")
		remaining = rest
		if strings.ContainsAny(decl, "\\{}<>\x00") || strings.Contains(decl, "/*") {
			continue
		}
		parser := css.NewParser(parse.NewInputString(decl), true)
		grammar, _, name := parser.Next()
		if grammar != css.DeclarationGrammar {
			continue
		}
		prop := string(name)
		if !inlineDeclarationAllowed(prop, parser.Values(), math) {
			continue
		}
		if end, _, _ := parser.Next(); end != css.ErrorGrammar || parser.Err() != io.EOF {
			continue
		}
		out.WriteString(decl)
		if semi {
			out.WriteByte(';')
		}
	}
	return out.String()
}

func inlineDeclarationAllowed(name string, tokens []css.Token, math bool) bool {
	if math {
		switch name {
		case "top", "left":
			// KaTeX offsets children inside its vertical list. The
			// stylesheet supplies their positioning.
			return len(tokens) == 1 && tokens[0].TokenType == css.DimensionToken &&
				strings.HasSuffix(string(tokens[0].Data), "em")
		case "position":
			return len(tokens) == 1 && string(tokens[0].Data) == "relative"
		}
	}
	_, ok := fragmentDeclaration(name, tokens)
	return ok
}

func fragmentDeclaration(name string, tokens []css.Token) (string, bool) {
	if name == "" || !strings.Contains(fragmentCSSProperties, " "+name+" ") {
		return "", false
	}
	return fragmentCSSValue(tokens)
}

func fragmentCSSValue(tokens []css.Token) (string, bool) {
	var value strings.Builder
	depth := 0
	for _, token := range tokens {
		raw := string(token.Data)
		if strings.ContainsAny(raw, "\\{}<>;\x00") {
			return "", false
		}
		switch token.TokenType {
		case css.IdentToken, css.HashToken, css.NumberToken,
			css.PercentageToken, css.DimensionToken, css.WhitespaceToken, css.CommaToken:
		case css.StringToken:
			if len(raw) < 2 || raw[0] != raw[len(raw)-1] || strings.ContainsAny(raw, "\n\r\f") {
				return "", false
			}
		case css.DelimToken:
			if !strings.Contains("!/+*-", raw) {
				return "", false
			}
		case css.FunctionToken:
			switch strings.ToLower(raw) {
			case "rgb(", "rgba(", "hsl(", "hsla(", "calc(", "min(", "max(", "clamp(",
				"translate(", "translatex(", "translatey(", "rotate(", "scale(", "matrix(":
				depth++
			default:
				return "", false
			}
		case css.RightParenthesisToken:
			depth--
			if depth < 0 {
				return "", false
			}
		case css.URLToken:
			if !localPaintURL.MatchString(raw) {
				return "", false
			}
		default:
			return "", false
		}
		value.WriteString(raw)
	}
	return value.String(), depth == 0 && value.Len() > 0
}

// Only these SVG presentation attributes can load a paint server. Other
// attributes have their own grammars and are validated by the element
// and attribute allow-lists.
var svgPaintAttrs = map[string]bool{
	"clip-path": true, "color-profile": true, "cursor": true, "fill": true,
	"filter": true, "marker": true, "marker-end": true, "marker-mid": true,
	"marker-start": true, "mask": true, "stroke": true,
}

func paintValue(value string) string {
	decoded := cssDecoded(value)
	lexer := css.NewLexer(parse.NewInputString(decoded))
	var tokens []css.Token
	for {
		kind, data := lexer.Next()
		if kind == css.ErrorToken {
			if lexer.Err() != io.EOF {
				return ""
			}
			break
		}
		tokens = append(tokens, css.Token{TokenType: kind, Data: data})
	}
	paint, ok := fragmentCSSValue(tokens)
	if !ok {
		return ""
	}
	return paint
}
