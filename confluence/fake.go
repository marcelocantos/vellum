// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package confluence

import (
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
)

// Fake is a local stand-in for the Confluence endpoints the publisher
// calls. It never dials Atlassian. Tests use it; the command does not.
type Fake struct {
	srv *httptest.Server

	mu          sync.Mutex
	pages       map[string]*fakePage
	nextPage    int
	nextFile    int
	nextAtt     int
	spaceKey    string
	uploads     int
	pagePosts   int
	pagePuts    int
	sentVersion map[string]int
	failNextPut bool
	rejectAuth  bool
}

type fakePage struct {
	id             string
	title          string
	body           string
	representation string
	version        int
	attachments    map[string]*fakeAtt
}

type fakeAtt struct {
	id      string
	fileID  string
	title   string
	comment string
	data    []byte
}

// NewFake serves the page and attachment routes on 127.0.0.1.
func NewFake() *Fake {
	f := &Fake{
		pages:       map[string]*fakePage{},
		sentVersion: map[string]int{},
	}
	f.srv = httptest.NewServer(f)
	return f
}

// URL is the site origin to store in a test credential.
func (f *Fake) URL() string { return f.srv.URL }

// Close shuts the server down.
func (f *Fake) Close() { f.srv.Close() }

// Uploads is how many attachment create or update requests were stored.
func (f *Fake) Uploads() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.uploads
}

// PagePosts is how many pages were created.
func (f *Fake) PagePosts() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pagePosts
}

// PagePuts is how many page update requests arrived, including those rejected with 409.
func (f *Fake) PagePuts() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pagePuts
}

// Representation is the body.representation stored for id.
func (f *Fake) Representation(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.pages[id]
	if p == nil {
		return ""
	}
	return p.representation
}

// Page returns the stored version and atlas_doc_format body.
func (f *Fake) Page(id string) (version int, body string, ok bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.pages[id]
	if !ok {
		return 0, "", false
	}
	return p.version, p.body, true
}

// SentVersion is the version.number on the last update attempt for id.
func (f *Fake) SentVersion(id string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sentVersion[id]
}

// FailNextPageUpdate makes the next page PUT return 409 and leave the page unchanged.
func (f *Fake) FailNextPageUpdate() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failNextPut = true
}

// RejectAuth makes every request 401. The body echoes the password so a
// test can see whether the client copied it into the error.
func (f *Fake) RejectAuth() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rejectAuth = true
}

func (f *Fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	user, pass, ok := r.BasicAuth()
	f.mu.Lock()
	reject := f.rejectAuth
	f.mu.Unlock()
	if reject || !ok || user == "" || pass == "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprintf(w, `{"message":"rejected %s"}`, pass)
		return
	}
	if strings.Contains(r.URL.RequestURI(), pass) || strings.Contains(r.URL.RequestURI(), user) {
		http.Error(w, "credential in URL", http.StatusBadRequest)
		return
	}

	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/wiki/api/v2/spaces":
		f.spaces(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/wiki/api/v2/pages":
		f.createPage(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/wiki/api/v2/pages/") && strings.HasSuffix(r.URL.Path, "/attachments"):
		f.listAttachments(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/wiki/api/v2/pages/"):
		f.getPage(w, r)
	case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/wiki/api/v2/pages/"):
		f.putPage(w, r)
	case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/child/attachment/") && strings.HasSuffix(r.URL.Path, "/data"):
		f.updateAttachment(w, r)
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/child/attachment"):
		f.createAttachment(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (f *Fake) spaces(w http.ResponseWriter, r *http.Request) {
	key := r.URL.Query().Get("keys")
	f.mu.Lock()
	f.spaceKey = key
	f.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"results": []map[string]string{{"id": "100", "key": key}},
	})
}

func (f *Fake) createPage(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SpaceID string `json:"spaceId"`
		Title   string `json:"title"`
		Body    struct {
			Representation string `json:"representation"`
			Value          string `json:"value"`
		} `json:"body"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextPage++
	f.pagePosts++
	id := fmt.Sprintf("%d", f.nextPage)
	f.pages[id] = &fakePage{
		id:             id,
		title:          req.Title,
		body:           req.Body.Value,
		representation: req.Body.Representation,
		version:        1,
		attachments:    map[string]*fakeAtt{},
	}
	writeJSON(w, http.StatusOK, f.pageJSON(f.pages[id]))
}

func (f *Fake) getPage(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/wiki/api/v2/pages/")
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.pages[id]
	if !ok {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, http.StatusOK, f.pageJSON(p))
}

func (f *Fake) putPage(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/wiki/api/v2/pages/")
	var req struct {
		Title string `json:"title"`
		Body  struct {
			Representation string `json:"representation"`
			Value          string `json:"value"`
		} `json:"body"`
		Version struct {
			Number int `json:"number"`
		} `json:"version"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pagePuts++
	f.sentVersion[id] = req.Version.Number
	p, ok := f.pages[id]
	if !ok {
		http.NotFound(w, r)
		return
	}
	if f.failNextPut || req.Version.Number != p.version+1 {
		f.failNextPut = false
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		fmt.Fprint(w, `{"errors":[{"title":"Version must be incremented on update."}]}`)
		return
	}
	p.version = req.Version.Number
	p.title = req.Title
	p.body = req.Body.Value
	p.representation = req.Body.Representation
	writeJSON(w, http.StatusOK, f.pageJSON(p))
}

func (f *Fake) listAttachments(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/wiki/api/v2/pages/"), "/attachments")
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.pages[id]
	if !ok {
		http.NotFound(w, r)
		return
	}
	var results []map[string]any
	for _, a := range p.attachments {
		results = append(results, map[string]any{
			"id":      a.id,
			"title":   a.title,
			"fileId":  a.fileID,
			"comment": a.comment,
			"pageId":  id,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}

func (f *Fake) createAttachment(w http.ResponseWriter, r *http.Request) {
	if !nocheck(w, r) {
		return
	}
	id := contentID(r.URL.Path)
	name, data, comment, err := readUpload(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.pages[id]
	if !ok {
		http.NotFound(w, r)
		return
	}
	if _, exists := p.attachments[name]; exists {
		http.Error(w, "attachment exists", http.StatusBadRequest)
		return
	}
	f.uploads++
	att := f.newAtt(name, comment, data)
	p.attachments[name] = att
	writeJSON(w, http.StatusOK, f.attJSON(id, att))
}

func (f *Fake) updateAttachment(w http.ResponseWriter, r *http.Request) {
	if !nocheck(w, r) {
		return
	}
	id := contentID(r.URL.Path)
	attID := attachmentID(r.URL.Path)
	name, data, comment, err := readUpload(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.pages[id]
	if !ok {
		http.NotFound(w, r)
		return
	}
	var att *fakeAtt
	for _, a := range p.attachments {
		if a.id == attID {
			att = a
			break
		}
	}
	if att == nil {
		http.NotFound(w, r)
		return
	}
	f.uploads++
	f.nextFile++
	if name != "" {
		delete(p.attachments, att.title)
		att.title = name
	}
	att.fileID = fmt.Sprintf("file-%d", f.nextFile)
	att.comment = comment
	att.data = data
	p.attachments[att.title] = att
	writeJSON(w, http.StatusOK, f.attJSON(id, att))
}

func (f *Fake) newAtt(name, comment string, data []byte) *fakeAtt {
	f.nextAtt++
	f.nextFile++
	return &fakeAtt{
		id:      fmt.Sprintf("att-%d", f.nextAtt),
		fileID:  fmt.Sprintf("file-%d", f.nextFile),
		title:   name,
		comment: comment,
		data:    append([]byte(nil), data...),
	}
}

func (f *Fake) pageJSON(p *fakePage) map[string]any {
	key := f.spaceKey
	if key == "" {
		key = "SD"
	}
	return map[string]any{
		"id":     p.id,
		"status": "current",
		"title":  p.title,
		"version": map[string]any{
			"number": p.version,
		},
		"body": map[string]any{
			"atlas_doc_format": map[string]string{
				"representation": p.representation,
				"value":          p.body,
			},
		},
		"_links": map[string]string{
			"base":  f.srv.URL + "/wiki",
			"webui": "/spaces/" + key + "/pages/" + p.id,
		},
	}
}

func (f *Fake) attJSON(pageID string, a *fakeAtt) map[string]any {
	one := map[string]any{
		"id":    a.id,
		"type":  "attachment",
		"title": a.title,
		"metadata": map[string]string{
			"comment": a.comment,
		},
		"extensions": map[string]string{
			"fileId":         a.fileID,
			"comment":        a.comment,
			"collectionName": "contentId-" + pageID,
		},
	}
	return map[string]any{"results": []any{one}, "size": 1}
}

func nocheck(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get("X-Atlassian-Token") != "nocheck" {
		http.Error(w, "X-Atlassian-Token: nocheck is required", http.StatusBadRequest)
		return false
	}
	return true
}

func contentID(path string) string {
	const p = "/wiki/rest/api/content/"
	rest := strings.TrimPrefix(path, p)
	id, _, _ := strings.Cut(rest, "/")
	return id
}

func attachmentID(path string) string {
	rest := strings.TrimPrefix(path, "/wiki/rest/api/content/")
	_, rest, _ = strings.Cut(rest, "/child/attachment/")
	id, _, _ := strings.Cut(rest, "/")
	return id
}

func readUpload(r *http.Request) (name string, data []byte, comment string, err error) {
	mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || !strings.HasPrefix(mediaType, "multipart/") {
		return "", nil, "", fmt.Errorf("expected multipart")
	}
	mr := multipart.NewReader(r.Body, params["boundary"])
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", nil, "", err
		}
		slurp, err := io.ReadAll(part)
		if err != nil {
			return "", nil, "", err
		}
		switch part.FormName() {
		case "file":
			name = part.FileName()
			data = slurp
		case "comment":
			comment = string(slurp)
		}
	}
	if name == "" {
		return "", nil, "", fmt.Errorf("missing file")
	}
	return name, data, comment, nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
