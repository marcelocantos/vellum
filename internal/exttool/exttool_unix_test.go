// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package exttool

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"testing"
	"time"
)

// dieAtLoad ends as a binary with a bad signature does.
func dieAtLoad() {
	_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
	time.Sleep(time.Hour)
}

type ending struct {
	send  func(*os.Process) error
	check func(*testing.T, error)
}

// endedBy sends sig and requires the process to die of it, as it would
// have with no handler in the way.
func endedBy(sig syscall.Signal) ending {
	return ending{
		send: func(p *os.Process) error { return p.Signal(sig) },
		check: func(t *testing.T, err error) {
			var exit *exec.ExitError
			if !errors.As(err, &exit) {
				t.Errorf("exit = %v, want death by %v", err, sig)
				return
			}
			if ws := exit.Sys().(syscall.WaitStatus); !ws.Signaled() || ws.Signal() != sig {
				t.Errorf("exit = %v, want death by %v", err, sig)
			}
		},
	}
}

// deliverable lets children receive the signals even when the test run
// itself started with them ignored (a detached job, nohup): a signal the
// parent catches is back to its default in a child.
func deliverable(t *testing.T) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	t.Cleanup(func() { signal.Stop(ch) })
}

var endings = map[string]ending{
	"interrupted": endedBy(syscall.SIGINT),
	"terminated":  endedBy(syscall.SIGTERM),
	"hung up":     endedBy(syscall.SIGHUP),
}
