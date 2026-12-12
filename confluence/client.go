// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package confluence

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"path/filepath"
	"strings"
)

// Page create, read, and update are Confluence Cloud REST API v2:
//
//	POST /wiki/api/v2/pages
//	GET  /wiki/api/v2/pages/{id}
//	PUT  /wiki/api/v2/pages/{id}
//	https://developer.atlassian.com/cloud/confluence/rest/v2/api-group-page/
//
// A space key is resolved with GET /wiki/api/v2/spaces?keys=:
// https://developer.atlassian.com/cloud/confluence/rest/v2/api-group-space/#api-spaces-get
//
// v2 lists attachments but cannot upload them (CONFCLOUD-77196). Upload
// stays on REST API v1, which requires the header X-Atlassian-Token: nocheck:
//
//	POST /wiki/rest/api/content/{id}/child/attachment
//	POST /wiki/rest/api/content/{id}/child/attachment/{attachmentId}/data
//	https://developer.atlassian.com/cloud/confluence/rest/v1/api-group-content---attachments/
//
// The list used for content-hash reuse is v2, which returns fileId (the id
// atlas_doc_format media nodes reference, distinct from the attachment id)
// and comment:
//
//	GET /wiki/api/v2/pages/{id}/attachments
//	https://developer.atlassian.com/cloud/confluence/rest/v2/api-group-attachment/#api-pages-id-attachments-get
//
// A file media node then uses that fileId and collection contentId-<page id>.

const hashPrefix = "sha256:"

// AuthError is a rejected credential. The message does not include the token.
type AuthError struct {
	Status int
}

func (e *AuthError) Error() string {
	if e.Status == 401 {
		return "confluence: authentication failed; the API token in the keychain was rejected"
	}
	return fmt.Sprintf("confluence: the server refused the credential (HTTP %d)", e.Status)
}

// ConflictError is HTTP 409 from a page update. The page was not overwritten.
type ConflictError struct {
	PageID string
	Sent   int
}

func (e *ConflictError) Error() string {
	return fmt.Sprintf("confluence: page %s changed in Confluence since it was read (HTTP 409 on version %d). Review the Confluence changes alongside your Markdown before publishing again", e.PageID, e.Sent)
}

type pageLinks struct {
	WebUI string
}

func (c *client) pageURL(l pageLinks, space, pageID string) string {
	if web, err := url.Parse(l.WebUI); err == nil && web.User == nil && web.Opaque == "" && web.Path != "" {
		if web.Host == "" && web.Scheme == "" {
			linkPath := "/" + strings.TrimLeft(web.EscapedPath(), "/")
			if !strings.HasPrefix(linkPath, "/wiki/") {
				linkPath = "/wiki" + linkPath
			}
			web, _ = url.Parse(c.site + linkPath)
		}
		if web != nil && web.Scheme+"://"+web.Host == c.site {
			web.RawQuery, web.Fragment, web.RawFragment = "", "", ""
			web.ForceQuery = false
			if !c.containsCredential(web.Path) && !c.containsCredential(web.String()) {
				return web.String()
			}
		}
	}
	if space != "" {
		fallback := c.site + "/wiki/spaces/" + url.PathEscape(space) + "/pages/" + pageID
		if !c.containsCredential(fallback) && !c.containsCredential(space) {
			return fallback
		}
	}
	return ""
}

type remotePage struct {
	ID      string
	Version int
	Links   pageLinks
}

type remoteAttachment struct {
	ID             string
	Title          string
	FileID         string
	Comment        string
	CollectionName string
}

type client struct {
	site  string
	email string
	token string
	http  *http.Client
}

func newClient(cred Credential, hc *http.Client) *client {
	var transport http.Client
	if hc != nil {
		transport = *hc
	}
	// A redirect can change the host, scheme, or write method.
	transport.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &client{site: cred.Site, email: cred.Email, token: cred.Token, http: &transport}
}

func normalizeSite(site string) (string, error) {
	site = strings.TrimRight(strings.TrimSpace(site), "/")
	site = strings.TrimSuffix(site, "/wiki")
	u, err := url.Parse(site)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", fmt.Errorf("confluence: site must be an HTTPS origin with no embedded credentials")
	}
	// Plain HTTP is only for the local fake server.
	if u.Scheme != "https" && (u.Scheme != "http" || !net.ParseIP(u.Hostname()).IsLoopback()) {
		return "", fmt.Errorf("confluence: site must use HTTPS")
	}
	return u.Scheme + "://" + u.Host, nil
}

func (c *client) spaceID(ctx context.Context, key string) (string, error) {
	q := url.Values{}
	q.Set("keys", key)
	body, status, err := c.do(ctx, http.MethodGet, "/wiki/api/v2/spaces?"+q.Encode(), nil, "")
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", httpErr("looking up the space", status)
	}
	var listed struct {
		Results []struct {
			ID  string `json:"id"`
			Key string `json:"key"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &listed); err != nil {
		return "", fmt.Errorf("confluence: invalid space lookup response")
	}
	for _, sp := range listed.Results {
		if strings.EqualFold(sp.Key, key) && sp.ID != "" {
			return sp.ID, nil
		}
	}
	return "", fmt.Errorf("confluence: space %q was not found", key)
}

type adfBody struct {
	Representation string `json:"representation"`
	Value          string `json:"value"`
}

func (c *client) createPage(ctx context.Context, spaceID, parentID, title, adf string) (remotePage, error) {
	payload := map[string]any{
		"spaceId": spaceID,
		"status":  "current",
		"title":   title,
		"body":    adfBody{Representation: "atlas_doc_format", Value: adf},
	}
	if parentID != "" {
		payload["parentId"] = parentID
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return remotePage{}, err
	}
	body, status, err := c.do(ctx, http.MethodPost, "/wiki/api/v2/pages", raw, "application/json")
	if err != nil {
		return remotePage{}, err
	}
	if status != http.StatusOK && status != http.StatusCreated {
		return remotePage{}, httpErr("creating the page", status)
	}
	return decodePage(body)
}

func (c *client) getPage(ctx context.Context, pageID string) (remotePage, error) {
	// body-format is omitted: only the version number is required here.
	// https://developer.atlassian.com/cloud/confluence/rest/v2/api-group-page/#api-pages-id-get
	body, status, err := c.do(ctx, http.MethodGet, "/wiki/api/v2/pages/"+url.PathEscape(pageID), nil, "")
	if err != nil {
		return remotePage{}, err
	}
	if status == http.StatusNotFound {
		return remotePage{}, fmt.Errorf("confluence: page %s was not found", pageID)
	}
	if status != http.StatusOK {
		return remotePage{}, httpErr("reading the page", status)
	}
	return decodePage(body)
}

func (c *client) updatePage(ctx context.Context, pageID, title, adf string, version int) (remotePage, error) {
	// version.number must be exactly one greater than the stored version.
	// Any other number is HTTP 409. Callers pass current+1 and do not retry,
	// so a page edited in Confluence is not silently overwritten.
	// https://developer.atlassian.com/cloud/confluence/rest/v2/api-group-page/#api-pages-id-put
	payload := map[string]any{
		"id":     pageID,
		"status": "current",
		"title":  title,
		"body": adfBody{
			Representation: "atlas_doc_format",
			Value:          adf,
		},
		"version": map[string]any{
			"number":  version,
			"message": "Published from Markdown",
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return remotePage{}, err
	}
	body, status, err := c.do(ctx, http.MethodPut, "/wiki/api/v2/pages/"+url.PathEscape(pageID), raw, "application/json")
	if err != nil {
		return remotePage{}, err
	}
	if status == http.StatusConflict {
		return remotePage{}, &ConflictError{PageID: pageID, Sent: version}
	}
	if status != http.StatusOK {
		return remotePage{}, httpErr("updating the page", status)
	}
	return decodePage(body)
}

func decodePage(body []byte) (remotePage, error) {
	var raw struct {
		ID      string `json:"id"`
		Version struct {
			Number int `json:"number"`
		} `json:"version"`
		Links struct {
			WebUI string `json:"webui"`
		} `json:"_links"`
	}
	if err := json.Unmarshal(body, &raw); err != nil || !validPageID(raw.ID) || raw.Version.Number < 1 {
		return remotePage{}, fmt.Errorf("confluence: page response had no valid id or version")
	}
	return remotePage{
		ID:      raw.ID,
		Version: raw.Version.Number,
		Links:   pageLinks{WebUI: raw.Links.WebUI},
	}, nil
}

func (c *client) listAttachments(ctx context.Context, pageID string) ([]remoteAttachment, error) {
	var all []remoteAttachment
	seen := map[string]bool{}
	path := "/wiki/api/v2/pages/" + url.PathEscape(pageID) + "/attachments?limit=250"
	for path != "" {
		if seen[path] {
			return nil, fmt.Errorf("confluence: repeated attachment list link")
		}
		seen[path] = true
		body, status, err := c.do(ctx, http.MethodGet, path, nil, "")
		if err != nil {
			return nil, err
		}
		if status != http.StatusOK {
			return nil, httpErr("listing attachments", status)
		}
		var listed struct {
			Results []struct {
				ID      string `json:"id"`
				Title   string `json:"title"`
				FileID  string `json:"fileId"`
				Comment string `json:"comment"`
			} `json:"results"`
			Links struct {
				Next string `json:"next"`
			} `json:"_links"`
		}
		if err := json.Unmarshal(body, &listed); err != nil {
			return nil, fmt.Errorf("confluence: invalid attachment list response")
		}
		for _, a := range listed.Results {
			all = append(all, remoteAttachment{ID: a.ID, Title: a.Title, FileID: a.FileID, Comment: a.Comment})
		}
		next, err := c.nextPath(listed.Links.Next)
		if err != nil {
			return nil, err
		}
		path = next
	}
	return all, nil
}

func (c *client) nextPath(next string) (string, error) {
	if next == "" {
		return "", nil
	}
	if strings.HasPrefix(next, "/") {
		return next, nil
	}
	u, err := url.Parse(next)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("confluence: attachment list next link was not a URL on this site")
	}
	site, err := url.Parse(c.site)
	if err != nil || !strings.EqualFold(u.Host, site.Host) {
		return "", fmt.Errorf("confluence: refused an attachment list link on another host")
	}
	if u.RawQuery == "" {
		return u.Path, nil
	}
	return u.Path + "?" + u.RawQuery, nil
}

func (c *client) createAttachment(ctx context.Context, pageID string, filename string, data []byte, comment string) (remoteAttachment, error) {
	// Create attachment (v1). A file of the same name is rejected; the
	// caller updates it through the data endpoint instead.
	// https://developer.atlassian.com/cloud/confluence/rest/v1/api-group-content---attachments/#api-wiki-rest-api-content-id-child-attachment-post
	path := "/wiki/rest/api/content/" + url.PathEscape(pageID) + "/child/attachment"
	return c.upload(ctx, http.MethodPost, path, filename, data, comment)
}

func (c *client) updateAttachment(ctx context.Context, pageID, attachmentID, filename string, data []byte, comment string) (remoteAttachment, error) {
	// New version of an existing attachment (v1).
	// https://developer.atlassian.com/cloud/confluence/rest/v1/api-group-content---attachments/#api-wiki-rest-api-content-id-child-attachment-attachmentid-data-post
	path := "/wiki/rest/api/content/" + url.PathEscape(pageID) + "/child/attachment/" + url.PathEscape(attachmentID) + "/data"
	return c.upload(ctx, http.MethodPost, path, filename, data, comment)
}

func (c *client) upload(ctx context.Context, method, path, filename string, data []byte, comment string) (remoteAttachment, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	// MIME type comes from the checked local image extension, including SVG.
	contentType := mime.TypeByExtension(strings.ToLower(filepath.Ext(filename)))
	partHeader := multipart.FileContentDisposition("file", filename)
	part, err := w.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {partHeader},
		"Content-Type":        {contentType},
	})
	if err != nil {
		return remoteAttachment{}, err
	}
	if _, err := part.Write(data); err != nil {
		return remoteAttachment{}, err
	}
	if err := w.WriteField("comment", comment); err != nil {
		return remoteAttachment{}, err
	}
	if err := w.WriteField("minorEdit", "true"); err != nil {
		return remoteAttachment{}, err
	}
	if err := w.Close(); err != nil {
		return remoteAttachment{}, err
	}
	req, err := http.NewRequestWithContext(ctx, method, c.site+path, &buf)
	if err != nil {
		return remoteAttachment{}, fmt.Errorf("confluence: could not build an attachment request")
	}
	req.SetBasicAuth(c.email, c.token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("X-Atlassian-Token", "nocheck")
	body, status, err := c.roundTrip(req)
	if err != nil {
		return remoteAttachment{}, err
	}
	if status != http.StatusOK && status != http.StatusCreated {
		return remoteAttachment{}, httpErr("uploading "+filename, status)
	}
	att, err := decodeAttachment(body)
	if err != nil {
		return remoteAttachment{}, err
	}
	return att, nil
}

func decodeAttachment(body []byte) (remoteAttachment, error) {
	var wrapped struct {
		Results []v1Attachment `json:"results"`
	}
	if err := json.Unmarshal(body, &wrapped); err == nil && len(wrapped.Results) > 0 {
		return wrapped.Results[0].remote(), nil
	}
	var one v1Attachment
	if err := json.Unmarshal(body, &one); err != nil || (one.ID == "" && one.Extensions.FileID == "") {
		return remoteAttachment{}, fmt.Errorf("confluence: attachment response had no fileId")
	}
	return one.remote(), nil
}

type v1Attachment struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Metadata struct {
		Comment string `json:"comment"`
	} `json:"metadata"`
	Extensions struct {
		FileID         string `json:"fileId"`
		Comment        string `json:"comment"`
		CollectionName string `json:"collectionName"`
	} `json:"extensions"`
}

func (a v1Attachment) remote() remoteAttachment {
	comment := a.Extensions.Comment
	if comment == "" {
		comment = a.Metadata.Comment
	}
	return remoteAttachment{
		ID:             a.ID,
		Title:          a.Title,
		FileID:         a.Extensions.FileID,
		Comment:        comment,
		CollectionName: a.Extensions.CollectionName,
	}
}

func (c *client) do(ctx context.Context, method, path string, payload []byte, contentType string) ([]byte, int, error) {
	var r io.Reader
	if payload != nil {
		r = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.site+path, r)
	if err != nil {
		return nil, 0, fmt.Errorf("confluence: could not build an API request")
	}
	req.SetBasicAuth(c.email, c.token)
	req.Header.Set("Accept", "application/json")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return c.roundTrip(req)
}

func (c *client) roundTrip(req *http.Request) ([]byte, int, error) {
	if req.URL.User != nil || c.containsCredential(req.URL.String()) || c.containsCredential(req.URL.Path) {
		return nil, 0, fmt.Errorf("confluence: refused a request that would carry the API token in the URL")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if req.Context().Err() != nil {
			return nil, 0, req.Context().Err()
		}
		return nil, 0, fmt.Errorf("confluence: %s request to the configured site failed", req.Method)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return nil, resp.StatusCode, fmt.Errorf("confluence: refused an HTTP redirect (status %d); check the site configured in the keychain", resp.StatusCode)
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		// The body is dropped on purpose: a 401 page can echo the token.
		return nil, resp.StatusCode, &AuthError{Status: resp.StatusCode}
	}
	if resp.StatusCode >= 400 {
		return nil, resp.StatusCode, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("confluence: could not read the API response")
	}
	return body, resp.StatusCode, nil
}

func httpErr(what string, status int) error {
	return fmt.Errorf("confluence: %s failed (HTTP %d)", what, status)
}

func (c *client) containsCredential(s string) bool {
	return strings.Contains(s, c.token) || strings.Contains(s, c.email) ||
		strings.Contains(s, base64.StdEncoding.EncodeToString([]byte(c.email+":"+c.token)))
}
