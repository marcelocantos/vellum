// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package exttool

import (
	"context"
	"os"
	"os/signal"
)

// SignalContext is signal.NotifyContext for a command that ends itself on
// sigs: the context is cancelled when one arrives, and exttool neither
// acts on it nor raises it again. stop ends whatever is still running
// (StopAll) before giving the signals back, so a second signal cannot cut
// that short. Every command that catches signals does it through here
// (TestProgramsRunThroughExttool), and calls stop on its way out.
func SignalContext(parent context.Context, sigs ...os.Signal) (ctx context.Context, stop func()) {
	ctx, cancel := signal.NotifyContext(parent, sigs...)
	release := leave(sigs)
	return ctx, func() {
		StopAll()
		cancel()
		release()
	}
}
