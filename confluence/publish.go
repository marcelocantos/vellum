// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package confluence

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/marcelocantos/vellum/adf"
)

// Request publishes one Markdown file. An empty Credential.Token reads the
// OS keychain. HTTP, when set, replaces the default client (tests point it
// at a local server). The API token is never a flag and never logged.
type Request struct {
	Path       string
	Space      string
	PageID     string
	ParentID   string
	Title      string
	Credential Credential
	HTTP       *http.Client
}

// Result is a published page. URL is the browser address, without credentials.
type Result struct {
	PageID  string
	URL     string
	Version int
	Created bool
}

type localImage struct {
	dest string
	name string
	data []byte
	hash string
}

type boundMedia struct {
	fileID     string
	collection string
}

// Publish creates the page the first time and updates it afterwards.
// The page id is written into the file's front matter as confluence.page
// so the next run finds the same page. Local PNG, JPEG, and SVG images
// are uploaded and referenced from media nodes; a missing image fails
// before any request, so an existing page version stays as it was.
func Publish(ctx context.Context, req Request) (Result, error) {
	cred, err := req.credential()
	if err != nil {
		return Result{}, err
	}
	site, err := normalizeSite(cred.Site)
	if err != nil {
		return Result{}, err
	}
	cred.Site = site
	if strings.TrimSpace(req.Path) == "" {
		return Result{}, fmt.Errorf("confluence: a Markdown file is required so the page id can be stored in its front matter")
	}
	abs, err := filepath.Abs(req.Path)
	if err != nil {
		return Result{}, err
	}
	abs, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return Result{}, err
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		return Result{}, err
	}
	original := string(raw)
	fm, body, err := parseFront(original)
	if err != nil {
		return Result{}, err
	}
	doc, err := adf.Convert(body, &adf.ConvertArgs{ImagePolicy: adf.ImagePolicyFile})
	if err != nil {
		return Result{}, err
	}
	// Existence is checked before any request. A missing image must not
	// create a page or bump a version (corpus C08).
	files, err := collectLocalImages(doc, filepath.Dir(abs))
	if err != nil {
		return Result{}, err
	}

	pageID := firstNonEmpty(req.PageID, fm.Page)
	space := firstNonEmpty(req.Space, fm.Space)
	parent := firstNonEmpty(req.ParentID, fm.Parent)
	title := firstNonEmpty(req.Title, fm.Title, firstHeading(body), strings.TrimSuffix(filepath.Base(abs), filepath.Ext(abs)))
	if (pageID != "" && !validPageID(pageID)) || (parent != "" && !validPageID(parent)) {
		return Result{}, fmt.Errorf("confluence: page and parent IDs must be positive decimal numbers")
	}
	// Reject unsupported front matter before any remote write.
	if _, err := writeFrontMatter(original, "0", space, 1); err != nil {
		return Result{}, err
	}

	cl := newClient(cred, req.HTTP)
	var (
		created bool
		version int
		links   pageLinks
	)
	if pageID == "" {
		if space == "" {
			return Result{}, fmt.Errorf("confluence: pass --space or set confluence.space in front matter; this file has no page id yet")
		}
		spaceID, err := cl.spaceID(ctx, space)
		if err != nil {
			return Result{}, err
		}
		initial := doc
		if len(files) > 0 {
			initial = withoutLocalMedia(doc)
		}
		adfJSON, err := marshalADF(initial)
		if err != nil {
			return Result{}, err
		}
		page, err := cl.createPage(ctx, spaceID, parent, title, adfJSON)
		if err != nil {
			return Result{}, err
		}
		pageID = page.ID
		version = page.Version
		links = page.Links
		created = true
		// Remember the id before uploads so a later failure retries this
		// page instead of creating a second one.
		original, err = rememberPage(abs, original, pageID, space, version)
		if err != nil {
			return Result{}, err
		}
		if len(files) == 0 {
			url := cl.pageURL(links, space, pageID)
			if url == "" {
				return Result{}, fmt.Errorf("confluence: the created page %s had no URL", pageID)
			}
			return Result{PageID: pageID, URL: url, Version: version, Created: true}, nil
		}
	}

	if !created {
		page, err := cl.getPage(ctx, pageID)
		if err != nil {
			return Result{}, err
		}
		version = page.Version
		links = page.Links
		if fm.Page == pageID && fm.Version != 0 && fm.Version != version {
			return Result{}, fmt.Errorf("confluence: page %s changed since the last publish (saved version %d, current version %d); reconcile the page with your Markdown and set confluence.version to %d before publishing again", pageID, fm.Version, version, version)
		}
	}
	refs, err := cl.syncAttachments(ctx, pageID, files)
	if err != nil {
		return Result{}, err
	}
	if err := bindLocalMedia(doc.Content, refs); err != nil {
		return Result{}, err
	}
	adfJSON, err := marshalADF(doc)
	if err != nil {
		return Result{}, err
	}
	// The sent version is the one just read, plus one. A 409 is returned
	// to the caller; there is no second attempt.
	updated, err := cl.updatePage(ctx, pageID, title, adfJSON, version+1)
	if err != nil {
		return Result{}, err
	}
	got := updated.Version
	if _, err := rememberPage(abs, original, pageID, space, got); err != nil {
		return Result{}, err
	}
	if updated.Links.WebUI != "" {
		links = updated.Links
	}
	url := cl.pageURL(links, space, pageID)
	if url == "" {
		return Result{}, fmt.Errorf("confluence: page %s had no URL", pageID)
	}
	return Result{PageID: pageID, URL: url, Version: got, Created: created}, nil
}

func (r Request) credential() (Credential, error) {
	if strings.TrimSpace(r.Credential.Token) != "" {
		return r.Credential, nil
	}
	return LoadCredential()
}

func rememberPage(path, original, pageID, space string, version int) (string, error) {
	updated, err := writeFrontMatter(original, pageID, space, version)
	if err != nil {
		return "", err
	}
	if err := replaceMarkdown(path, original, updated); err != nil {
		return "", fmt.Errorf("confluence: page %s reached version %d, but saving its binding failed: %w; add confluence.page and confluence.version to the Markdown before retrying", pageID, version, err)
	}
	return updated, nil
}

func replaceMarkdown(path, original, updated string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("Markdown path is no longer a regular file")
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".vellum-publish-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if _, err := tmp.WriteString(updated); err != nil {
		return err
	}
	if err := tmp.Chmod(info.Mode().Perm()); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	current, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	currentInfo, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !os.SameFile(info, currentInfo) || string(current) != original {
		return fmt.Errorf("Markdown file changed during publish")
	}
	return os.Rename(tmp.Name(), path)
}

func validPageID(id string) bool {
	n, err := strconv.ParseUint(id, 10, 64)
	return err == nil && n > 0 && strconv.FormatUint(n, 10) == id
}

func collectLocalImages(doc *adf.Document, base string) ([]localImage, error) {
	var dests []string
	var walk func([]adf.Node)
	walk = func(ns []adf.Node) {
		for _, n := range ns {
			if n.Type == "media" {
				id, _ := n.Attrs["id"].(string)
				if strings.HasPrefix(id, adf.LocalFilePrefix) {
					dests = append(dests, strings.TrimPrefix(id, adf.LocalFilePrefix))
				}
			}
			walk(n.Content)
		}
	}
	if doc != nil {
		walk(doc.Content)
	}
	if len(dests) == 0 {
		return nil, nil
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	seenName := map[string]string{}
	seenDest := map[string]bool{}
	var out []localImage
	for _, dest := range dests {
		if seenDest[dest] {
			continue
		}
		seenDest[dest] = true
		switch strings.ToLower(filepath.Ext(dest)) {
		case ".png", ".jpg", ".jpeg", ".svg":
		default:
			return nil, fmt.Errorf("confluence: image %s must be PNG, JPEG, or SVG", dest)
		}
		rel := filepath.FromSlash(dest)
		if !filepath.IsLocal(rel) {
			return nil, fmt.Errorf("confluence: image %s must be inside the Markdown file's folder", dest)
		}
		info, err := root.Stat(rel)
		if err != nil {
			if os.IsNotExist(err) {
				return nil, fmt.Errorf("confluence: image %s was not found", dest)
			}
			return nil, fmt.Errorf("confluence: image %s must be readable inside the Markdown file's folder: %w", dest, err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("confluence: image %s must be a regular file", dest)
		}
		name := filepath.Base(rel)
		key := strings.ToLower(name)
		if prev, ok := seenName[key]; ok {
			return nil, fmt.Errorf("confluence: images %s and %s both upload as %s; rename one", prev, dest, name)
		}
		seenName[key] = dest
		data, err := root.ReadFile(rel)
		if err != nil {
			return nil, fmt.Errorf("confluence: image %s: %w", dest, err)
		}
		sum := sha256.Sum256(data)
		out = append(out, localImage{
			dest: dest,
			name: name,
			data: data,
			hash: hex.EncodeToString(sum[:]),
		})
	}
	return out, nil
}

func (c *client) syncAttachments(ctx context.Context, pageID string, files []localImage) (map[string]boundMedia, error) {
	if len(files) == 0 {
		return nil, nil
	}
	existing, err := c.listAttachments(ctx, pageID)
	if err != nil {
		return nil, err
	}
	byName := map[string]remoteAttachment{}
	for _, a := range existing {
		key := strings.ToLower(a.Title)
		if _, ok := byName[key]; ok {
			byName[key] = remoteAttachment{}
		} else {
			byName[key] = a
		}
	}
	for _, f := range files {
		if a, ok := byName[strings.ToLower(f.name)]; ok {
			hash, tagged := strings.CutPrefix(a.Comment, hashPrefix)
			digest, err := hex.DecodeString(hash)
			if a.Title != f.name || a.ID == "" || !tagged || err != nil || len(digest) != sha256.Size {
				return nil, fmt.Errorf("confluence: image %s conflicts with an existing attachment; rename the local image and update the Markdown link", f.dest)
			}
		}
	}
	refs := map[string]boundMedia{}
	for _, f := range files {
		comment := hashPrefix + f.hash
		collection := "contentId-" + pageID
		att, exists := byName[strings.ToLower(f.name)]
		if exists && att.Comment == comment && att.FileID != "" {
			refs[f.dest] = boundMedia{fileID: att.FileID, collection: collection}
			continue
		}
		var up remoteAttachment
		if exists {
			up, err = c.updateAttachment(ctx, pageID, att.ID, f.name, f.data, comment)
		} else {
			up, err = c.createAttachment(ctx, pageID, f.name, f.data, comment)
		}
		if err != nil {
			return nil, err
		}
		if up.FileID == "" {
			// The v1 upload response need not expose extensions.fileId.
			// The v2 attachment list documents fileId and the upload comment.
			listed, err := c.listAttachments(ctx, pageID)
			if err != nil {
				return nil, err
			}
			for _, a := range listed {
				if a.ID == up.ID && a.Comment == comment {
					up.FileID = a.FileID
					break
				}
			}
			if up.FileID == "" {
				return nil, fmt.Errorf("confluence: no fileId yet for uploaded image %s; retry to reuse the attachment", f.dest)
			}
		}
		if up.CollectionName != "" {
			collection = up.CollectionName
		}
		refs[f.dest] = boundMedia{fileID: up.FileID, collection: collection}
	}
	return refs, nil
}

func bindLocalMedia(nodes []adf.Node, refs map[string]boundMedia) error {
	for i := range nodes {
		n := &nodes[i]
		if n.Type == "media" {
			id, _ := n.Attrs["id"].(string)
			if strings.HasPrefix(id, adf.LocalFilePrefix) {
				dest := strings.TrimPrefix(id, adf.LocalFilePrefix)
				ref, ok := refs[dest]
				if !ok || ref.fileID == "" {
					return fmt.Errorf("confluence: no upload for image %s", dest)
				}
				if n.Attrs == nil {
					n.Attrs = map[string]any{}
				}
				n.Attrs["type"] = "file"
				n.Attrs["id"] = ref.fileID
				n.Attrs["collection"] = ref.collection
			}
		}
		if err := bindLocalMedia(n.Content, refs); err != nil {
			return err
		}
	}
	return nil
}

func withoutLocalMedia(doc *adf.Document) *adf.Document {
	raw, err := json.Marshal(doc)
	if err != nil {
		return doc
	}
	var copy adf.Document
	if err := json.Unmarshal(raw, &copy); err != nil {
		return doc
	}
	copy.Content = stripLocal(copy.Content)
	if len(copy.Content) == 0 {
		copy.Content = []adf.Node{{
			Type:    "paragraph",
			Content: []adf.Node{{Type: "text", Text: "Publishing…"}},
		}}
	}
	return &copy
}

func stripLocal(nodes []adf.Node) []adf.Node {
	var out []adf.Node
	for _, n := range nodes {
		if isLocalMediaSingle(n) {
			continue
		}
		n.Content = stripLocal(n.Content)
		out = append(out, n)
	}
	return out
}

func isLocalMediaSingle(n adf.Node) bool {
	if n.Type != "mediaSingle" {
		return false
	}
	for _, c := range n.Content {
		id, _ := c.Attrs["id"].(string)
		if strings.HasPrefix(id, adf.LocalFilePrefix) {
			return true
		}
	}
	return false
}

func marshalADF(doc *adf.Document) (string, error) {
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(doc); err != nil {
		return "", err
	}
	return strings.TrimRight(buf.String(), "\n"), nil
}
