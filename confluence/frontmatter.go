// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package confluence

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// frontMatter is the destination remembered in the Markdown file.
//
//	---
//	title: Notes
//	confluence:
//	  page: "12345"
//	  space: SD
//	  parent: "99"
//	  version: 1
//	---
type frontMatter struct {
	Title   string
	Page    string
	Space   string
	Parent  string
	Version int
}

func splitFrontMatter(s string) (yamlText, body, closing string) {
	opening, rest, ok := strings.Cut(s, "\n")
	if !ok || strings.TrimSuffix(opening, "\r") != "---" {
		return "", s, ""
	}
	for offset := 0; offset < len(rest); {
		line, _, hasNewline := strings.Cut(rest[offset:], "\n")
		end := offset + len(line)
		if hasNewline {
			end++
		}
		if strings.TrimSuffix(line, "\r") == "---" {
			return rest[:offset], rest[end:], rest[offset:end]
		}
		offset = end
	}
	return "", s, ""
}

func parseFront(s string) (frontMatter, string, error) {
	yamlText, body, _ := splitFrontMatter(s)
	fm, err := readFront(yamlText)
	if err != nil {
		return frontMatter{}, "", err
	}
	return fm, body, nil
}

func readFront(yamlText string) (frontMatter, error) {
	if strings.TrimSpace(yamlText) == "" {
		return frontMatter{}, nil
	}
	var raw map[string]any
	dec := yaml.NewDecoder(strings.NewReader(yamlText))
	if err := dec.Decode(&raw); err == io.EOF {
		return frontMatter{}, nil
	} else if err != nil {
		return frontMatter{}, fmt.Errorf("confluence: front matter: %w", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err != io.EOF {
		return frontMatter{}, fmt.Errorf("confluence: expected one YAML document in front matter")
	}
	fm := frontMatter{Title: asString(raw["title"])}
	if c, ok := raw["confluence"].(map[string]any); ok {
		fm.Page = asString(c["page"])
		fm.Space = asString(c["space"])
		fm.Parent = asString(c["parent"])
		if v, ok := c["version"]; ok {
			version, err := strconv.Atoi(asString(v))
			if err != nil || version < 1 {
				return frontMatter{}, fmt.Errorf("confluence: front matter version must be a positive integer")
			}
			fm.Version = version
		}
	}
	return fm, nil
}

func asString(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case uint64:
		return strconv.FormatUint(t, 10)
	case float64:
		if t == math.Trunc(t) && t < 1e15 {
			return strconv.FormatInt(int64(t), 10)
		}
		return ""
	default:
		return ""
	}
}

// writeFrontMatter saves the page binding and leaves the Markdown body unchanged.
func writeFrontMatter(original, pageID, space string, version int) (string, error) {
	yamlText, body, closing := splitFrontMatter(original)
	nl := "\n"
	if strings.HasSuffix(strings.SplitN(original, "\n", 2)[0], "\r") {
		nl = "\r\n"
	}
	if closing == "" {
		closing = "---" + nl
	}
	var doc yaml.Node
	if strings.TrimSpace(yamlText) != "" {
		if err := yaml.Unmarshal([]byte(yamlText), &doc); err != nil {
			return "", fmt.Errorf("confluence: front matter: %w", err)
		}
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		doc = yaml.Node{
			Kind:    yaml.DocumentNode,
			Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}},
		}
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return "", fmt.Errorf("confluence: front matter must be a mapping to store the page id")
	}
	conf := mapValue(root, "confluence")
	prefix := ""
	if conf == nil {
		conf = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		// Append to a plain top-level block mapping without reformatting it.
		// Flow maps, indented maps, and explicit YAML endings need re-encoding.
		if root.Style&yaml.FlowStyle == 0 && root.Column <= 1 && !strings.HasSuffix(strings.TrimSpace(yamlText), "...") {
			prefix = yamlText
			root = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		}
		root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "confluence"}, conf)
	}
	if conf.Kind != yaml.MappingNode {
		return "", fmt.Errorf("confluence: front matter confluence key must be a mapping to store the page id")
	}
	setScalar(conf, "page", "!!str", pageID)
	if space != "" {
		setScalar(conf, "space", "!!str", space)
	}
	setScalar(conf, "version", "!!int", strconv.Itoa(version))
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(root); err != nil {
		return "", err
	}
	if err := enc.Close(); err != nil {
		return "", err
	}
	yamlOut := buf.String()
	if !strings.HasSuffix(yamlOut, "\n") {
		yamlOut += "\n"
	}
	return "---" + nl + prefix + strings.ReplaceAll(yamlOut, "\n", nl) + closing + body, nil
}

func mapValue(parent *yaml.Node, key string) *yaml.Node {
	if parent == nil || parent.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(parent.Content); i += 2 {
		if parent.Content[i].Value == key {
			return parent.Content[i+1]
		}
	}
	return nil
}

func setScalar(parent *yaml.Node, key, tag, value string) {
	if v := mapValue(parent, key); v != nil {
		v.Kind = yaml.ScalarNode
		v.Tag = tag
		v.Value = value
		v.Content = nil
		v.Alias = nil
		if tag == "!!int" {
			v.Style = 0
		}
		return
	}
	parent.Content = append(parent.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: value},
	)
}

func firstHeading(body string) string {
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(strings.TrimRight(line, "\r"))
		if strings.HasPrefix(line, "# ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "# "))
		}
	}
	return ""
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
