// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package convert

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/marcelocantos/vellum/confluence"
	"github.com/zalando/go-keyring"
)

func TestRun_ConfluencePublish(t *testing.T) {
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
	res, err := Run(context.Background(), &Request{
		From:            Endpoint{Media: MediaFile, Path: path},
		To:              Endpoint{Media: MediaConfluence},
		ConfluenceSpace: "SD",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ToFormat != "confluence" || !strings.Contains(res.Content, "/wiki/spaces/SD/pages/") {
		t.Fatalf("result %+v", res)
	}
	if strings.Contains(res.Content, "test-token-not-real") {
		t.Fatalf("result contains the token: %s", res.Content)
	}
	if fake.PagePosts() != 1 {
		t.Fatalf("posts=%d", fake.PagePosts())
	}
}
