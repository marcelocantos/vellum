// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package viewer

import (
	"fmt"
	"os"
	"sync/atomic"
	"testing"
)

// userRootsTouched is set when a test resolves the user's served-folder
// directory. The guard test clears it; TestMain fails the run if it is
// still set, including when net/http recovered the panic.
var userRootsTouched atomic.Bool

func TestMain(m *testing.M) {
	user, err := resolveCacheDir("")
	if err == nil {
		rootsListGuard = func(dir string) {
			if sameDir(dir, user) {
				userRootsTouched.Store(true)
				panic("test touched the user's served-folder list")
			}
		}
	}
	code := m.Run()
	if userRootsTouched.Load() {
		fmt.Fprintln(os.Stderr, "test touched the user's served-folder list")
		if code == 0 {
			code = 1
		}
	}
	os.Exit(code)
}

func TestServedFolderList_GuardRefusesTheUserDirectory(t *testing.T) {
	user, err := resolveCacheDir("")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		userRootsTouched.Store(false)
		if fmt.Sprint(recover()) != "test touched the user's served-folder list" {
			t.Fatal("guard did not refuse the user's served-folder list")
		}
	}()
	rootsListGuard(user)
}

func TestServedFolderList_IsolatedCacheIsAllowed(t *testing.T) {
	dir := t.TempDir()
	s := &Server{CacheDir: dir}
	got, err := s.cacheRoot()
	if err != nil || got != dir {
		t.Fatalf("cache root err %v", err)
	}
}
