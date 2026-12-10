// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package viewer

// renameDestInUse reports whether err is a Windows rename onto a file
// another process holds open. On other systems a rename in the same
// directory replaces the destination.
func renameDestInUse(error) bool { return false }
