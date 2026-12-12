// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package confluence

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/marcelocantos/vellum/adf"
	"github.com/zalando/go-keyring"
)

func testCred(site string) Credential {
	return Credential{Site: site, Email: "publisher@example.test", Token: "test-token-not-real"}
}

func TestPublish_CreateThenUpdateBumpsVersion(t *testing.T) {
	fake := NewFake()
	t.Cleanup(fake.Close)
	dir := t.TempDir()
	path := filepath.Join(dir, "notes.md")
	if err := os.WriteFile(path, []byte("---\ntitle: Notes\n---\n\n# Notes\n\nHello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	res, err := Publish(ctx, Request{Path: path, Space: "SD", Credential: testCred(fake.URL())})
	if err != nil {
		t.Fatal(err)
	}
	if fake.PagePosts() != 1 || fake.PagePuts() != 0 {
		t.Fatalf("create posts=%d puts=%d, want 1 and 0", fake.PagePosts(), fake.PagePuts())
	}
	if res.Version != 1 || res.PageID == "" || !strings.Contains(res.URL, "/wiki/spaces/SD/pages/"+res.PageID) {
		t.Fatalf("result %+v", res)
	}
	if strings.Contains(res.URL, "test-token-not-real") || strings.Contains(res.URL, "publisher@example.test") {
		t.Fatalf("URL carries credentials: %s", res.URL)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), res.PageID) || !strings.Contains(string(body), "Hello") {
		t.Fatalf("front matter was not remembered:\n%s", body)
	}
	if got := fake.Representation(res.PageID); got != "atlas_doc_format" {
		t.Fatalf("representation %q", got)
	}

	if err := os.WriteFile(path, []byte(strings.Replace(string(body), "Hello", "Hello there", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	again, err := Publish(ctx, Request{Path: path, Credential: testCred(fake.URL())})
	if err != nil {
		t.Fatal(err)
	}
	if again.PageID != res.PageID || again.Created {
		t.Fatalf("second publish created a page: %+v", again)
	}
	if fake.PagePosts() != 1 {
		t.Fatalf("posts=%d, want 1", fake.PagePosts())
	}
	if fake.SentVersion(res.PageID) != 2 || again.Version != 2 {
		t.Fatalf("sent %d result version %d, want 2", fake.SentVersion(res.PageID), again.Version)
	}
	version, stored, ok := fake.Page(res.PageID)
	if !ok || version != 2 || !strings.Contains(stored, "there") {
		t.Fatalf("stored version=%d body=%s", version, stored)
	}
}

func TestPublish_UnchangedImageIsNotReuploaded(t *testing.T) {
	fake := NewFake()
	t.Cleanup(fake.Close)
	dir := t.TempDir()
	for name, data := range map[string]string{
		"shot.png":    "png-v1",
		"photo.jpg":   "jpeg-v1",
		"diagram.svg": "<svg xmlns=\"http://www.w3.org/2000/svg\"/>",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "media.md")
	const md = "# Media\n\n![shot](shot.png)\n\n![photo](photo.jpg)\n\n![diagram](diagram.svg)\n"
	if err := os.WriteFile(path, []byte(md), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	res, err := Publish(ctx, Request{Path: path, Space: "SD", Credential: testCred(fake.URL())})
	if err != nil {
		t.Fatal(err)
	}
	if fake.Uploads() != 3 {
		t.Fatalf("uploads=%d, want 3", fake.Uploads())
	}
	ids := mediaRefs(t, res.PageID, fake)
	if len(ids) != 3 {
		t.Fatalf("media refs %+v", ids)
	}
	for _, ref := range ids {
		if strings.HasPrefix(ref.id, adf.LocalFilePrefix) || ref.collection != "contentId-"+res.PageID {
			t.Fatalf("ref %+v page %s", ref, res.PageID)
		}
	}

	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	updated := strings.Replace(string(body), "# Media", "# Media again", 1)
	if err := os.WriteFile(path, []byte(updated), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Publish(ctx, Request{Path: path, Credential: testCred(fake.URL())}); err != nil {
		t.Fatal(err)
	}
	if fake.Uploads() != 3 {
		t.Fatalf("unchanged images were uploaded again: uploads=%d", fake.Uploads())
	}
	again := mediaRefs(t, res.PageID, fake)
	if len(again) != len(ids) {
		t.Fatalf("refs changed: %+v", again)
	}
	for i := range ids {
		if again[i].id != ids[i].id {
			t.Fatalf("fileId changed from %s to %s", ids[i].id, again[i].id)
		}
	}
}

func TestPublish_ChangedImageIsReuploaded(t *testing.T) {
	fake := NewFake()
	t.Cleanup(fake.Close)
	dir := t.TempDir()
	img := filepath.Join(dir, "shot.png")
	if err := os.WriteFile(img, []byte("png-v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "media.md")
	if err := os.WriteFile(path, []byte("# Media\n\n![shot](shot.png)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	res, err := Publish(ctx, Request{Path: path, Space: "SD", Credential: testCred(fake.URL())})
	if err != nil {
		t.Fatal(err)
	}
	first := mediaRefs(t, res.PageID, fake)
	if len(first) != 1 || fake.Uploads() != 1 {
		t.Fatalf("uploads=%d refs=%+v", fake.Uploads(), first)
	}
	if err := os.WriteFile(img, []byte("png-v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Publish(ctx, Request{Path: path, Credential: testCred(fake.URL())}); err != nil {
		t.Fatal(err)
	}
	if fake.Uploads() != 2 {
		t.Fatalf("changed image uploads=%d, want 2", fake.Uploads())
	}
	second := mediaRefs(t, res.PageID, fake)
	if len(second) != 1 || second[0].id == first[0].id {
		t.Fatalf("fileId should change: before %+v after %+v", first, second)
	}
	if second[0].collection != "contentId-"+res.PageID {
		t.Fatalf("collection %s", second[0].collection)
	}
}

func TestPublish_MissingImageDoesNotTouchPage(t *testing.T) {
	fake := NewFake()
	t.Cleanup(fake.Close)
	dir := t.TempDir()
	path := filepath.Join(dir, "missing.md")
	if err := os.WriteFile(path, []byte("# C08\n\nKept.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	res, err := Publish(ctx, Request{Path: path, Space: "SD", Credential: testCred(fake.URL())})
	if err != nil {
		t.Fatal(err)
	}
	version, body, ok := fake.Page(res.PageID)
	if !ok || version != 1 {
		t.Fatalf("version %d ok %v", version, ok)
	}
	puts := fake.PagePuts()

	broken := "# C08\n\n![Missing diagram](assets/does-not-exist.png)\n\nThe paragraph after the image.\n"
	// Keep the page id the first publish wrote, and replace the body.
	stored, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	fm, _, ferr := parseFront(string(stored))
	if ferr != nil || fm.Page == "" {
		t.Fatal(ferr)
	}
	rewritten, err := writeFrontMatter(broken, fm.Page, "SD", fm.Version)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(rewritten), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = Publish(ctx, Request{Path: path, Credential: testCred(fake.URL())})
	if err == nil || !strings.Contains(err.Error(), "assets/does-not-exist.png") {
		t.Fatalf("err=%v", err)
	}
	if strings.Contains(err.Error(), "test-token-not-real") {
		t.Fatalf("error contains the token: %v", err)
	}
	gotVersion, gotBody, ok := fake.Page(res.PageID)
	if !ok || gotVersion != version || gotBody != body || fake.PagePuts() != puts || fake.PagePosts() != 1 {
		t.Fatalf("page changed: version %d->%d puts %d body %q", version, gotVersion, fake.PagePuts(), gotBody)
	}

	fresh := filepath.Join(dir, "new.md")
	if err := os.WriteFile(fresh, []byte("![Missing diagram](assets/does-not-exist.png)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Publish(ctx, Request{Path: fresh, Space: "SD", Credential: testCred(fake.URL())}); err == nil || !strings.Contains(err.Error(), "assets/does-not-exist.png") {
		t.Fatalf("create err=%v", err)
	}
	if fake.PagePosts() != 1 {
		t.Fatalf("missing image created a page, posts=%d", fake.PagePosts())
	}
}

func TestPublish_VersionConflictDoesNotOverwrite(t *testing.T) {
	fake := NewFake()
	t.Cleanup(fake.Close)
	dir := t.TempDir()
	path := filepath.Join(dir, "notes.md")
	if err := os.WriteFile(path, []byte("# Notes\n\nOriginal.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	res, err := Publish(ctx, Request{Path: path, Space: "SD", Credential: testCred(fake.URL())})
	if err != nil {
		t.Fatal(err)
	}
	version, body, _ := fake.Page(res.PageID)
	onDisk, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(onDisk), "Original.", "Edited locally.", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	fake.FailNextPageUpdate()
	_, err = Publish(ctx, Request{Path: path, Credential: testCred(fake.URL())})
	var conflict *ConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("err=%v", err)
	}
	if conflict.Sent != version+1 {
		t.Fatalf("conflict sent %d, want %d", conflict.Sent, version+1)
	}
	if fake.PagePuts() != 1 {
		t.Fatalf("puts=%d, want 1 (no retry)", fake.PagePuts())
	}
	gotVersion, gotBody, _ := fake.Page(res.PageID)
	if gotVersion != version || gotBody != body {
		t.Fatalf("page overwritten: version %d body %s", gotVersion, gotBody)
	}
}

func TestPublish_RefusesChangesSincePreviousPublish(t *testing.T) {
	fake := NewFake()
	t.Cleanup(fake.Close)
	path := filepath.Join(t.TempDir(), "notes.md")
	if err := os.WriteFile(path, []byte("# Notes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	req := Request{Path: path, Space: "SD", Credential: testCred(fake.URL())}
	res, err := Publish(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	page := fake.pages[res.PageID]
	page.version++
	page.body = "Edited in Confluence"
	fake.mu.Unlock()
	if _, err := Publish(ctx, req); err == nil || !strings.Contains(err.Error(), "changed since the last publish") {
		t.Fatalf("err=%v", err)
	}
	version, body, _ := fake.Page(res.PageID)
	if fake.PagePuts() != 0 || version != 2 || body != "Edited in Confluence" {
		t.Fatalf("puts=%d version=%d body=%q", fake.PagePuts(), version, body)
	}
}

func TestPublish_PreservesFrontMatterAndConcurrentEdits(t *testing.T) {
	const header = "---\r\ntitle: 'Notes' # keep this\r\ntags: [one,two]\r\n"
	const body = "\r\n# Notes\r\n\r\nOriginal.\r\n"
	const original = header + "---\r\n" + body
	fake := NewFake()
	t.Cleanup(fake.Close)
	path := filepath.Join(t.TempDir(), "notes.md")
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	req := Request{Path: path, Space: "SD", Credential: testCred(fake.URL())}
	res, err := Publish(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(got)
	if !strings.HasPrefix(content, header) || !strings.HasSuffix(content, body) || strings.Contains(strings.ReplaceAll(content, "\r\n", ""), "\n") {
		t.Fatalf("rewrote the user's front matter, body, or line endings: %q", content)
	}
	edited := strings.ReplaceAll(content, "Original.", "Edited locally.")
	req.HTTP = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodPut {
			if err := os.WriteFile(path, []byte(edited), 0o600); err != nil {
				return nil, err
			}
		}
		return http.DefaultTransport.RoundTrip(r)
	})}
	if _, err := Publish(ctx, req); err == nil || !strings.Contains(err.Error(), "Markdown file changed during publish") {
		t.Fatalf("err=%v", err)
	}
	got, err = os.ReadFile(path)
	if err != nil || string(got) != edited {
		t.Fatalf("saved concurrent edit=%q, err=%v", got, err)
	}
	if version, _, _ := fake.Page(res.PageID); version != 2 {
		t.Fatalf("page version=%d, want 2", version)
	}
}

func TestPublish_RejectsImagesOutsideDocumentFolder(t *testing.T) {
	fake := NewFake()
	t.Cleanup(fake.Close)
	dir := t.TempDir()
	docDir := filepath.Join(dir, "docs")
	if err := os.Mkdir(docDir, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(dir, "outside.png")
	if err := os.WriteFile(outside, []byte("outside image"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(docDir, "link.png")); err != nil {
		t.Fatal(err)
	}
	for _, dest := range []string{"../outside.png", filepath.ToSlash(outside), "link.png"} {
		path := filepath.Join(docDir, "notes.md")
		if err := os.WriteFile(path, []byte("# Notes\n\n![image]("+dest+")\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		req := Request{Path: path, Space: "SD", Credential: testCred(fake.URL())}
		if _, err := Publish(context.Background(), req); err == nil || !strings.Contains(err.Error(), "inside the Markdown file's folder") {
			t.Fatalf("destination %q: err=%v", dest, err)
		}
	}
	if fake.PagePosts() != 0 || fake.Uploads() != 0 {
		t.Fatalf("posts=%d uploads=%d", fake.PagePosts(), fake.Uploads())
	}
}

func TestPublish_StopsAtUnmanagedAttachmentCollision(t *testing.T) {
	fake := NewFake()
	t.Cleanup(fake.Close)
	dir := t.TempDir()
	path := filepath.Join(dir, "notes.md")
	if err := os.WriteFile(filepath.Join(dir, "shot.png"), []byte("local image"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("# Notes\n\n![image](shot.png)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	req := Request{Path: path, Space: "SD", Credential: testCred(fake.URL())}
	res, err := Publish(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	for _, att := range fake.pages[res.PageID].attachments {
		att.comment = "Uploaded manually"
	}
	fake.mu.Unlock()
	if _, err := Publish(context.Background(), req); err == nil || !strings.Contains(err.Error(), "conflicts with an existing attachment") {
		t.Fatalf("err=%v", err)
	}
	if fake.Uploads() != 1 || fake.PagePuts() != 1 {
		t.Fatalf("uploads=%d puts=%d, want 1 each", fake.Uploads(), fake.PagePuts())
	}
}

func TestPublish_RefusesRedirectToAnotherHost(t *testing.T) {
	var redirected atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer origin.Close()
	path := filepath.Join(t.TempDir(), "notes.md")
	if err := os.WriteFile(path, []byte("# Notes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	req := Request{Path: path, Space: "SD", Credential: testCred(origin.URL), HTTP: origin.Client()}
	if _, err := Publish(context.Background(), req); err == nil || !strings.Contains(err.Error(), "refused an HTTP redirect") {
		t.Fatalf("err=%v", err)
	}
	if count := redirected.Load(); count != 0 {
		t.Fatalf("redirect received %d requests", count)
	}
}

func TestPublish_AuthFailureOmitsToken(t *testing.T) {
	fake := NewFake()
	t.Cleanup(fake.Close)
	fake.RejectAuth()
	dir := t.TempDir()
	path := filepath.Join(dir, "notes.md")
	if err := os.WriteFile(path, []byte("# Notes\n\nHello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	token := "leaked-token-value-0123456789"
	_, err := Publish(context.Background(), Request{
		Path:       path,
		Space:      "SD",
		Credential: Credential{Site: fake.URL(), Email: "publisher@example.test", Token: token},
	})
	var auth *AuthError
	if !errors.As(err, &auth) || auth.Status != http.StatusUnauthorized {
		t.Fatalf("err=%v", err)
	}
	if strings.Contains(err.Error(), token) || strings.Contains(err.Error(), "publisher@example.test") {
		t.Fatalf("error contains the credential: %v", err)
	}
	if fake.PagePosts() != 0 {
		t.Fatalf("auth failure created a page")
	}
}

func TestPublish_MissingCredentialDoesNotDial(t *testing.T) {
	keyring.MockInit()
	dialed := false
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		dialed = true
		return nil, errors.New("dialed")
	})}
	dir := t.TempDir()
	path := filepath.Join(dir, "notes.md")
	if err := os.WriteFile(path, []byte("# Notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Publish(context.Background(), Request{Path: path, Space: "SD", HTTP: client})
	if err == nil || !strings.Contains(err.Error(), "keychain") {
		t.Fatalf("err=%v", err)
	}
	if dialed {
		t.Fatal("missing credential issued an HTTP request")
	}
}

type mediaRef struct {
	id         string
	collection string
}

func mediaRefs(t *testing.T, pageID string, fake *Fake) []mediaRef {
	t.Helper()
	_, body, ok := fake.Page(pageID)
	if !ok {
		t.Fatal("missing page")
	}
	var doc adf.Document
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatal(err)
	}
	if err := adf.Validate(&doc); err != nil {
		t.Fatalf("published media body fails the vendored ADF schema: %v", err)
	}
	var refs []mediaRef
	var walk func([]adf.Node)
	walk = func(ns []adf.Node) {
		for _, n := range ns {
			if n.Type == "media" {
				id, _ := n.Attrs["id"].(string)
				col, _ := n.Attrs["collection"].(string)
				refs = append(refs, mediaRef{id: id, collection: col})
			}
			walk(n.Content)
		}
	}
	walk(doc.Content)
	return refs
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
