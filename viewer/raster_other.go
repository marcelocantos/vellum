// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

//go:build !darwin

package viewer

import "os"

const rasterReadFlags = os.O_RDONLY
