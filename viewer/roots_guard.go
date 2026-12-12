// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package viewer

import "path/filepath"

// rootsListGuard runs before a test creates or reads the view cache.
// The running viewer leaves it nil. Tests install a guard that panics
// when dir is the user's served-folder directory, so a test that forgot
// its own cache fails instead of reading or writing roots.json there.
var rootsListGuard func(dir string)

func sameDir(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if a == b {
		return true
	}
	ra, ea := filepath.EvalSymlinks(a)
	rb, eb := filepath.EvalSymlinks(b)
	return ea == nil && eb == nil && filepath.Clean(ra) == filepath.Clean(rb)
}
