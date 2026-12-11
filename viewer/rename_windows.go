// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

//go:build windows

package viewer

import (
	"errors"
	"syscall"
)

// errorSharingViolation is Win32 ERROR_SHARING_VIOLATION (32). package
// syscall does not declare it. MoveFileEx returns it, or
// ERROR_ACCESS_DENIED, when the destination is open.
const errorSharingViolation syscall.Errno = 32

func renameDestInUse(err error) bool {
	return errors.Is(err, syscall.ERROR_ACCESS_DENIED) || errors.Is(err, errorSharingViolation)
}
