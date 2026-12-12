// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package viewer

import (
	"os"
	"syscall"
)

// A named pipe must not hold an OCR slot while waiting for a writer.
const rasterReadFlags = os.O_RDONLY | syscall.O_NONBLOCK
