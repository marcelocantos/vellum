// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package viewer

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A file written at the path in the window between the watch finding the
// path empty and arming its directory raises no directory event. The
// watch must still report it: as a replacement, so the client sees an
// edit, never a delete it is not told the end of.
func TestWatch_CreateInTheAbsentGapIsReported(t *testing.T) {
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
	var fired atomic.Bool
	hook := func() {
		if !fired.CompareAndSwap(false, true) {
			return
		}
		if err := os.WriteFile(md, []byte("# Doc\n\nsaved\n"), 0o644); err != nil {
			t.Error(err)
		}
	}
	absentGapHook.Store(&hook)
	t.Cleanup(func() { absentGapHook.Store(nil) })
	if err := os.Remove(md); err != nil {
		t.Fatal(err)
	}
	msg := readWatchText(t, ctx, conn)
	if !fired.Load() {
		t.Fatalf("the gap was not exercised; got %q", msg)
	}
	info, err := os.Stat(md)
	if err != nil {
		t.Fatal(err)
	}
	if msg != "stamp "+sourceStamp(info) {
		t.Fatalf("message %q, want stamp %s", msg, sourceStamp(info))
	}
}
