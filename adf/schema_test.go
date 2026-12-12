// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package adf_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/marcelocantos/vellum/adf"
)

func TestSchema_Provenance(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("schema", "SOURCE"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	for _, needle := range []string{
		"package: " + adf.SchemaPackage,
		"version: " + adf.SchemaVersion,
		"source: " + adf.SchemaSourceURL,
		"license: Apache-2.0",
	} {
		if !strings.Contains(text, needle) {
			t.Errorf("SOURCE missing %q", needle)
		}
	}
	if !strings.Contains(adf.SchemaSourceURL, "@"+adf.SchemaVersion+"/") {
		t.Fatalf("source URL %s does not pin version %s", adf.SchemaSourceURL, adf.SchemaVersion)
	}
	body, err := os.ReadFile(filepath.Join("schema", "full.json"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	got := hex.EncodeToString(sum[:])
	if !strings.Contains(text, "sha256: "+got) {
		t.Fatalf("SOURCE sha256 does not match schema/full.json (%s)", got)
	}
}

func TestSchema_FixtureMatchesVendoredSchema(t *testing.T) {
	doc := convertFixture(t)
	if err := adf.Validate(doc); err != nil {
		t.Fatal(err)
	}
	assertNesting(t, doc)
}

func TestSchema_FixtureCoversEveryEmittedConstruct(t *testing.T) {
	src, err := os.ReadFile("convert.go")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`(?:\bType:\s*|mark\.Type\s*=\s*|\btyp\s*:?=\s*)"([^"]+)"`)
	want := map[string]bool{}
	for _, m := range re.FindAllSubmatch(src, -1) {
		want[string(m[1])] = true
	}
	if len(want) < 10 {
		t.Fatalf("construct scan found %d names, the pattern is wrong", len(want))
	}
	doc := convertFixture(t)
	got := collectTypes(doc.Content)
	got[doc.Type] = true
	var missing []string
	for name := range want {
		if !got[name] {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		t.Errorf("fixture does not emit %s", strings.Join(missing, ", "))
	}
}

func TestSchema_CorpusWithoutMedia(t *testing.T) {
	for _, name := range []string{"table-shapes.md", "table-content.md", "rich-structure.md"} {
		t.Run(name, func(t *testing.T) {
			b, err := os.ReadFile(filepath.Join("..", "test", "confluence", name))
			if err != nil {
				t.Fatal(err)
			}
			doc, err := adf.Convert(string(b), nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := adf.Validate(doc); err != nil {
				t.Fatal(err)
			}
			assertNesting(t, doc)
		})
	}
}

func TestTaskItem_RichStructureIsInline(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "test", "confluence", "rich-structure.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := adf.Convert(string(b), nil)
	if err != nil {
		t.Fatal(err)
	}
	done, ok := taskItemContaining(doc, "A completed task")
	if !ok {
		t.Fatal("missing completed task")
	}
	if done.Attrs["state"] != "DONE" {
		t.Fatalf("completed state=%v", done.Attrs["state"])
	}
	open, ok := taskItemContaining(doc, "An open task")
	if !ok {
		t.Fatal("missing open task")
	}
	if open.Attrs["state"] != "TODO" {
		t.Fatalf("open state=%v", open.Attrs["state"])
	}
	for _, item := range []adf.Node{done, open} {
		for _, child := range item.Content {
			if child.Type != "text" && child.Type != "hardBreak" {
				t.Errorf("taskItem contains %s", child.Type)
			}
		}
	}
}

func TestTaskItem_FlattensSecondParagraphAndLiftsNestedLists(t *testing.T) {
	doc := convertFixture(t)
	open, ok := taskItemContaining(doc, "Open task")
	if !ok {
		t.Fatal("missing open task")
	}
	if !strings.Contains(nodeText(open), "Second paragraph of the open task") {
		t.Fatalf("second paragraph dropped: %#v", open.Content)
	}
	sawBreak := false
	for _, child := range open.Content {
		if child.Type == "hardBreak" {
			sawBreak = true
		}
		if child.Type != "text" && child.Type != "hardBreak" {
			t.Errorf("open task contains %s", child.Type)
		}
	}
	if !sawBreak {
		t.Fatal("second paragraph was not joined with a hardBreak")
	}

	parents, bullet, ok := findTyped(doc.Content, nil, "listItem", "Plain nested bullet")
	if !ok {
		t.Fatal("missing nested bullet")
	}
	_ = bullet
	if containsString(parents, "taskItem") || containsString(parents, "taskList") {
		t.Fatalf("nested bullet stayed inside the task list: %v", parents)
	}

	parents, child, ok := findTyped(doc.Content, nil, "taskItem", "Nested done task")
	if !ok {
		t.Fatal("missing nested task")
	}
	if child.Attrs["state"] != "DONE" {
		t.Fatalf("nested task state=%v", child.Attrs["state"])
	}
	if !nestedInside(parents, "taskList", "taskList") {
		t.Fatalf("nested task list was not kept inside its parent task list: %v", parents)
	}
}

func TestSchema_LiftsDisallowedChildren(t *testing.T) {
	quote, err := adf.Convert("> # Quoted heading\n>\n> Quoted text\n", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := adf.Validate(quote); err != nil {
		t.Fatal(err)
	}
	parents, _, ok := findTyped(quote.Content, nil, "heading", "Quoted heading")
	if !ok {
		t.Fatal("missing quoted heading")
	}
	if containsString(parents, "blockquote") {
		t.Fatalf("heading remained inside blockquote: %v", parents)
	}
	if _, _, ok := findTyped(quote.Content, nil, "paragraph", "Quoted text"); !ok {
		t.Fatal("quoted text dropped")
	}

	item, err := adf.Convert("- before\n\n  > quoted inside\n", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := adf.Validate(item); err != nil {
		t.Fatal(err)
	}
	parents, _, ok = findTyped(item.Content, nil, "blockquote", "quoted inside")
	if !ok {
		t.Fatal("missing lifted quote")
	}
	if containsString(parents, "listItem") {
		t.Fatalf("blockquote remained inside listItem: %v", parents)
	}

	img, err := adf.Convert("before ![alt](https://example.com/a.png) after\n", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := adf.Validate(img); err != nil {
		t.Fatal(err)
	}
	parents, _, ok = findTyped(img.Content, nil, "mediaSingle", "")
	if !ok {
		t.Fatal("missing mediaSingle")
	}
	if containsString(parents, "paragraph") || containsString(parents, "heading") {
		t.Fatalf("mediaSingle stayed inline: %v", parents)
	}
	if !collectTypes(img.Content)["media"] {
		t.Fatal("missing media")
	}
}

func TestSchema_LiftedBlocksKeepSourceOrder(t *testing.T) {
	for _, tc := range []struct {
		name, markdown string
		topLevel       []string
		content        []string
	}{
		{
			name:     "heading image",
			markdown: "# before ![image](https://example.com/a.png) after\n",
			topLevel: []string{"heading", "mediaSingle", "heading"},
			content:  []string{"before", "image", "after"},
		},
		{
			name:     "quoted heading",
			markdown: "> before\n>\n> # heading\n>\n> after\n",
			topLevel: []string{"blockquote", "heading", "blockquote"},
			content:  []string{"before", "heading", "after"},
		},
		{
			name:     "ordered list with quote",
			markdown: "3. before\n\n   > quote\n\n   after\n\n4. next\n",
			topLevel: []string{"orderedList", "blockquote", "paragraph", "orderedList"},
			content:  []string{"before", "quote", "after", "next"},
		},
		{
			name:     "ordered list item with only a quote",
			markdown: "3. > quote\n4. next\n",
			topLevel: []string{"orderedList", "blockquote", "orderedList"},
			content:  []string{"quote", "next"},
		},
		{
			name:     "task image and nested task",
			markdown: "- [x] before ![image](https://example.com/a.png) after\n  - [ ] nested\n- [ ] next\n",
			topLevel: []string{"taskList", "mediaSingle", "paragraph", "taskList"},
			content:  []string{"before", "image", "after", "nested", "next"},
		},
		{
			name:     "task with a block between paragraphs",
			markdown: "- [x] before\n\n  > quote\n\n  after\n- [ ] next\n",
			topLevel: []string{"taskList", "blockquote", "paragraph", "taskList"},
			content:  []string{"before", "quote", "after", "next"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := adf.Convert(tc.markdown, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := adf.Validate(doc); err != nil {
				t.Fatal(err)
			}
			var types, content []string
			var read func([]adf.Node)
			read = func(nodes []adf.Node) {
				for _, node := range nodes {
					switch node.Type {
					case "text":
						content = append(content, strings.TrimSpace(node.Text))
					case "media":
						content = append(content, node.Attrs["alt"].(string))
					}
					read(node.Content)
				}
			}
			for _, node := range doc.Content {
				types = append(types, node.Type)
			}
			read(doc.Content)
			if !slices.Equal(types, tc.topLevel) || !slices.Equal(content, tc.content) {
				t.Fatalf("got blocks %v and content %q, want blocks %v and content %q", types, content, tc.topLevel, tc.content)
			}
			if doc.Content[0].Type == "orderedList" {
				if first, last := doc.Content[0].Attrs["order"], doc.Content[len(doc.Content)-1].Attrs["order"]; first != 3 || last != 4 {
					t.Errorf("ordered list starts at %v and resumes at %v, want 3 and 4", first, last)
				}
			}
			if doc.Content[0].Type == "taskList" && doc.Content[0].Content[0].Attrs["state"] != "DONE" {
				t.Error("completed task lost its state")
			}
		})
	}
}

func TestSchema_EmptyCodeBlocks(t *testing.T) {
	doc, err := adf.Convert("```go\n```\n\n```mermaid\n```\n", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := adf.Validate(doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Content) != 2 || doc.Content[0].Type != "codeBlock" || doc.Content[1].Type != "bodiedExtension" {
		t.Fatalf("empty fences not preserved: %#v", doc.Content)
	}
}

func TestCodeMarkKeepsTextAndLink(t *testing.T) {
	doc, err := adf.Convert("**`bold code`** *`italic code`* ~~`struck code`~~ [**`linked code`**](https://example.com) and ***both***\n", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := adf.Validate(doc); err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"bold code": {"code"}, "italic code": {"code"}, "struck code": {"code"},
		"linked code": {"link", "code"}, "both": {"strong", "em"},
	}
	var walk func([]adf.Node)
	walk = func(ns []adf.Node) {
		for _, n := range ns {
			if expected, ok := want[n.Text]; ok {
				var got []string
				for _, m := range n.Marks {
					got = append(got, m.Type)
					if m.Type == "link" && m.Attrs["href"] != "https://example.com" {
						t.Errorf("linked code lost its destination: %v", m.Attrs)
					}
				}
				slices.Sort(got)
				slices.Sort(expected)
				if !slices.Equal(got, expected) {
					t.Errorf("%q marks=%v, want %v", n.Text, got, expected)
				}
				delete(want, n.Text)
			}
			walk(n.Content)
		}
	}
	walk(doc.Content)
	if len(want) != 0 {
		t.Fatalf("missing marked text: %v", want)
	}
}

func TestSchema_RejectsParagraphInsideTaskItem(t *testing.T) {
	doc := &adf.Document{
		Version: 1,
		Type:    "doc",
		Content: []adf.Node{{
			Type:  "taskList",
			Attrs: map[string]any{"localId": "tasklist-plant"},
			Content: []adf.Node{{
				Type:  "taskItem",
				Attrs: map[string]any{"localId": "task-plant", "state": "TODO"},
				Content: []adf.Node{{
					Type:    "paragraph",
					Content: []adf.Node{{Type: "text", Text: "not inline"}},
				}},
			}},
		}},
	}
	err := adf.Validate(doc)
	if err == nil {
		t.Fatal("paragraph inside taskItem was accepted")
	}
	if !strings.Contains(err.Error(), "/content/0/content/0/content/0") {
		t.Fatalf("error did not name the paragraph inside the task item: %v", err)
	}
}

func convertFixture(t *testing.T) *adf.Document {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "all-constructs.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := adf.Convert(string(b), nil)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func assertNesting(t *testing.T, doc *adf.Document) {
	t.Helper()
	inline := map[string]bool{"text": true, "hardBreak": true}
	listItem := map[string]bool{
		"paragraph": true, "bulletList": true, "orderedList": true,
		"taskList": true, "mediaSingle": true, "codeBlock": true, "extension": true,
	}
	cell := map[string]bool{
		"paragraph": true, "blockquote": true, "orderedList": true, "bulletList": true,
		"rule": true, "heading": true, "codeBlock": true, "mediaSingle": true,
		"taskList": true, "extension": true,
	}
	var walk func(string, []adf.Node)
	walk = func(parent string, nodes []adf.Node) {
		for _, n := range nodes {
			switch parent {
			case "taskItem", "heading", "paragraph":
				if !inline[n.Type] {
					t.Errorf("%s contains %s", parent, n.Type)
				}
			case "listItem":
				if !listItem[n.Type] {
					t.Errorf("listItem contains %s", n.Type)
				}
			case "tableCell", "tableHeader":
				if !cell[n.Type] {
					t.Errorf("%s contains %s", parent, n.Type)
				}
			case "taskList":
				if n.Type != "taskItem" && n.Type != "taskList" {
					t.Errorf("taskList contains %s", n.Type)
				}
			}
			walk(n.Type, n.Content)
		}
	}
	walk("doc", doc.Content)
}

func taskItemContaining(doc *adf.Document, text string) (adf.Node, bool) {
	_, n, ok := findTyped(doc.Content, nil, "taskItem", text)
	return n, ok
}

func findTyped(nodes []adf.Node, parents []string, typ, text string) ([]string, adf.Node, bool) {
	for _, n := range nodes {
		chain := append(append([]string{}, parents...), n.Type)
		if n.Type == typ && (text == "" || strings.Contains(nodeText(n), text)) {
			return chain[:len(chain)-1], n, true
		}
		if p, found, ok := findTyped(n.Content, chain, typ, text); ok {
			return p, found, true
		}
	}
	return nil, adf.Node{}, false
}

func containsString(ss []string, want string) bool {
	for _, s := range ss {
		if s == want {
			return true
		}
	}
	return false
}

// nestedInside reports whether inner occurs somewhere after outer in the
// parent chain. Both are type names, and they may be the same name when
// a task list sits inside a task list. The chain runs from the root down
// to the parent of the matched node.
func nestedInside(parents []string, outer, inner string) bool {
	for i, p := range parents {
		if p != outer {
			continue
		}
		for _, q := range parents[i+1:] {
			if q == inner {
				return true
			}
		}
	}
	return false
}
