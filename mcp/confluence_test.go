// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/marcelocantos/vellum/confluence"
	"github.com/zalando/go-keyring"
)

func TestConvert_ConfluencePublish(t *testing.T) {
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
	if err := os.WriteFile(path, []byte("# From MCP\n\nHello\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverSession, err := newServer("test", nil, "", "").Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { serverSession.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "vellum-confluence-test", Version: "test"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })

	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "convert",
		Arguments: ConvertInput{
			From:            &Endpoint{Media: "file", Path: path},
			To:              &Endpoint{Media: "confluence"},
			ConfluenceSpace: "SD",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	text := toolText(result)
	if result.IsError || !strings.Contains(text, "/wiki/spaces/SD/pages/") {
		t.Fatalf("result error=%v text=%s", result.IsError, text)
	}
	if strings.Contains(text, "test-token-not-real") {
		t.Fatalf("tool result contains the token: %s", text)
	}
	if fake.PagePosts() != 1 {
		t.Fatalf("posts=%d", fake.PagePosts())
	}
}
