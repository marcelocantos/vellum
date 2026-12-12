// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/marcelocantos/vellum/confluence"
	"github.com/zalando/go-keyring"
)

func TestPublish_CommandPrintsURLAndRemembersPage(t *testing.T) {
	keyring.MockInit()
	fake := confluence.NewFake()
	t.Cleanup(fake.Close)
	if err := confluence.StoreCredential(confluence.Credential{
		Site:  fake.URL(),
		Email: "publisher@example.test",
		Token: "test-token-not-real",
	}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "notes.md")
	if err := os.WriteFile(path, []byte("# Notes\n\nHello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var err error
	out := captureStdout(t, func() {
		err = runPublish([]string{"--space", "SD", path})
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "/wiki/spaces/SD/pages/") {
		t.Fatalf("stdout %q", out)
	}
	if strings.Contains(out, "test-token-not-real") || strings.Contains(out, "publisher@example.test") {
		t.Fatalf("stdout contains the credential: %s", out)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "confluence:") || !strings.Contains(string(body), "Hello") {
		t.Fatalf("file:\n%s", body)
	}
	if fake.PagePosts() != 1 {
		t.Fatalf("posts=%d", fake.PagePosts())
	}
}

func TestPublish_MissingCredential(t *testing.T) {
	keyring.MockInit()
	dir := t.TempDir()
	path := filepath.Join(dir, "notes.md")
	if err := os.WriteFile(path, []byte("# Notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := runPublish([]string{"--space", "SD", path})
	if err == nil || !strings.Contains(err.Error(), "keychain") {
		t.Fatalf("err=%v", err)
	}
}

func TestPublish_SecretFlagDoesNotEcho(t *testing.T) {
	err := runPublish([]string{"--token=super-secret-value", "notes.md"})
	if err == nil || strings.Contains(err.Error(), "super-secret-value") {
		t.Fatalf("err=%v", err)
	}
	if !strings.Contains(err.Error(), "keychain") {
		t.Fatalf("err=%v", err)
	}
}

func TestPublishAuth_DoesNotEcho(t *testing.T) {
	keyring.MockInit()
	const token = "auth-token-must-not-print"
	var err error
	stderr := captureStderr(t, func() {
		withStdin(t, "https://example.atlassian.net\npublisher@example.test\n"+token+"\n", func() {
			err = runPublish([]string{"auth"})
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := confluence.LoadCredential()
	if err != nil {
		t.Fatal(err)
	}
	if got.Token != token || got.Email != "publisher@example.test" {
		t.Fatalf("stored %+v", got)
	}
	combined := stderr
	if strings.Contains(combined, token) || strings.Contains(combined, "publisher@example.test") {
		t.Fatalf("auth output contains the credential:\n%s", combined)
	}
	if !strings.Contains(combined, "OS keychain") {
		t.Fatalf("stderr %q", combined)
	}
}

func withStdin(t *testing.T, s string, fn func()) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stdin
	os.Stdin = r
	go func() {
		_, _ = io.WriteString(w, s)
		_ = w.Close()
	}()
	defer func() { os.Stdin = orig }()
	fn()
	_ = r.Close()
}

func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stderr
	os.Stderr = w
	var buf bytes.Buffer
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(&buf, r)
		close(done)
	}()
	fn()
	os.Stderr = orig
	_ = w.Close()
	<-done
	_ = r.Close()
	return buf.String()
}
