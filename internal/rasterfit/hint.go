// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package rasterfit

import (
	"strconv"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const (
	// DensityAttr carries the srcset density descriptor for an img's src.
	// The viewer sanitiser drops srcset; it keeps this number instead.
	DensityAttr = "data-vellum-density"
	// AuthorSizedAttr marks an img whose inline style sets a width, height
	// or max-width the viewer must not override. The sanitiser drops that
	// style and keeps this empty attribute.
	AuthorSizedAttr = "data-vellum-author-sized"
)

// StyleSized reports whether a style gives the element a size.
//
// A declaration that only keeps the drawing inside its container does not
// count: max-width of 100% or more (or none), and width or height auto.
// "max-width: 100%; height: auto" is the usual responsive-image idiom, and
// a page exported with it still wants the drawing grown to reading size.
// Anything marked !important counts, since the viewer cannot override it.
func StyleSized(style string) bool {
	for _, d := range strings.Split(style, ";") {
		k, v, ok := strings.Cut(d, ":")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.ToLower(strings.TrimSpace(v))
		switch k {
		case "width", "height":
			if v != "auto" {
				return true
			}
		case "max-width":
			if !containerBound(v) {
				return true
			}
		}
	}
	return false
}

// containerBound reports whether a max-width value at most holds a drawing
// to its container: none, or a percentage of 100 or more.
func containerBound(v string) bool {
	if v == "none" {
		return true
	}
	pct, ok := strings.CutSuffix(v, "%")
	if !ok {
		return false
	}
	n, err := strconv.ParseFloat(strings.TrimSpace(pct), 64)
	return err == nil && n >= 100
}

// NoteImage records the srcset density and inline author sizing of an img
// on DensityAttr and AuthorSizedAttr, and drops any copy of those
// attributes the document itself brought. Call it before a sanitiser
// removes srcset and non-alignment styles. Width and height attributes
// are not copied: today's allow-list keeps them, and the viewer treats
// them as author sizing on their own.
func NoteImage(n *html.Node) {
	if n == nil || n.Type != html.ElementNode || n.DataAtom != atom.Img {
		return
	}
	src := nodeAttr(n, "src")
	srcset := nodeAttr(n, "srcset")
	style := nodeAttr(n, "style")
	kept := n.Attr[:0]
	for _, a := range n.Attr {
		if a.Namespace == "" && (strings.EqualFold(a.Key, DensityAttr) || strings.EqualFold(a.Key, AuthorSizedAttr)) {
			continue
		}
		kept = append(kept, a)
	}
	n.Attr = kept
	if d := SrcsetDensity(src, srcset); d >= 1 {
		n.Attr = append(n.Attr, html.Attribute{Key: DensityAttr, Val: strconv.FormatFloat(d, 'f', -1, 64)})
	}
	if StyleSized(style) {
		n.Attr = append(n.Attr, html.Attribute{Key: AuthorSizedAttr, Val: ""})
	}
}

func nodeAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Namespace == "" && strings.EqualFold(a.Key, key) {
			return a.Val
		}
	}
	return ""
}
