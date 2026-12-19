// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package viewer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A watched path must keep reporting after its file is deleted: the
// watch follows the path, not the file's inode. Each case ends with a
// stamp for whatever is on disk at the path now, on the same connection
// that reported the delete.
func TestWatch_RecreateAfterDeleteIsReported(t *testing.T) {
	cases := []struct {
		name string
		gap  time.Duration
	}{
		{"within milliseconds", 0},
		{"after a pause", 1500 * time.Millisecond},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			md := filepath.Join(dir, "doc.md")
			if err := os.WriteFile(md, []byte("# Doc\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			s := &Server{CacheDir: filepath.Join(dir, "cache"), Roots: []string{dir}, WatchHeartbeat: time.Hour}
			ts := startTestServer(t, s)
			conn, ctx, _ := dialWatch(t, ts.URL, md)
			if msg := readWatchText(t, ctx, conn); !strings.HasPrefix(msg, "stamp ") {
				t.Fatalf("first %q", msg)
			}
			if err := os.Remove(md); err != nil {
				t.Fatal(err)
			}
			if msg := readWatchText(t, ctx, conn); msg != "delete" {
				t.Fatalf("want delete, got %q", msg)
			}
			time.Sleep(tc.gap)
			if err := os.WriteFile(md, []byte("# Doc\n\nback again\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			msg := readWatchText(t, ctx, conn)
			info, err := os.Stat(md)
			if err != nil {
				t.Fatal(err)
			}
			if msg != "stamp "+sourceStamp(info) {
				t.Fatalf("message %q, want stamp %s", msg, sourceStamp(info))
			}
		})
	}
}

// Deleting and recreating over and over: the connection ends up reporting
// the state of the path, and a final delete is still reported.
func TestWatch_RepeatedChurnTracksTheLatestState(t *testing.T) {
	dir := t.TempDir()
	md := filepath.Join(dir, "doc.md")
	if err := os.WriteFile(md, []byte("# Doc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Server{CacheDir: filepath.Join(dir, "cache"), Roots: []string{dir}, WatchHeartbeat: time.Hour}
	ts := startTestServer(t, s)
	conn, ctx, _ := dialWatch(t, ts.URL, md)
	if msg := readWatchText(t, ctx, conn); !strings.HasPrefix(msg, "stamp ") {
		t.Fatalf("first %q", msg)
	}
	// Off macOS the watcher polls every 400ms. Keep the churn short so a
	// stuck watch still fails inside dialWatch's lifetime.
	const cycles = 3
	for i := 0; i < cycles; i++ {
		if err := os.Remove(md); err != nil {
			t.Fatal(err)
		}
		if msg := readWatchText(t, ctx, conn); msg != "delete" {
			t.Fatalf("cycle %d: want delete, got %q", i, msg)
		}
		if err := os.WriteFile(md, []byte(strings.Repeat("x", i+1)), 0o644); err != nil {
			t.Fatal(err)
		}
		msg := readWatchText(t, ctx, conn)
		info, err := os.Stat(md)
		if err != nil {
			t.Fatal(err)
		}
		if msg != "stamp "+sourceStamp(info) {
			t.Fatalf("cycle %d: message %q, want stamp %s", i, msg, sourceStamp(info))
		}
	}
	if err := os.Remove(md); err != nil {
		t.Fatal(err)
	}
	if msg := readWatchText(t, ctx, conn); msg != "delete" {
		t.Fatalf("final: want delete, got %q", msg)
	}
}
