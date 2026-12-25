// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

// Package exttool runs every external program vellum launches: the
// converters (Prince, WeasyPrint, pandoc, Poppler, node), the Mermaid
// worker and the system commands. No caller is held forever by one that
// cannot start, and none is left running or unreaped by the way out
// taken: success, failure, cancel, time limit or a signal to vellum.
//
// macOS holds a downloaded program at launch while it asks "are you sure
// you want to open it?". Nobody sees that dialog when the caller is a
// daemon or a gate, and the program neither runs nor exits. Every launch
// therefore goes through this package, never through exec.Cmd's own
// Start, Run, Output or CombinedOutput (TestProgramsRunThroughExttool).
//
// A converter runs in a process group of its own (a job on Windows), so
// stopping it stops what it started. SIGKILL of vellum itself is the one
// ending Unix gives no chance to pass on. A command that returns with
// something still running calls StopAll, and one that catches signals
// does so with SignalContext.
package exttool

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// A conversion may legitimately take minutes, so its length is not
// limited. One still running after quiet is suspect, and a second launch
// of the same program that only asks its version settles whether the
// program can start at all. Fast conversions pay nothing.
type limits struct {
	quiet time.Duration // how long a run goes unquestioned
	probe time.Duration // how long the version launch may take
	reap  time.Duration // how long a killed process has to go
}

var defaultLimits = limits{quiet: 20 * time.Second, probe: 30 * time.Second, reap: 2 * time.Second}

// ErrStuck marks a program that was launched but never started running.
var ErrStuck = errors.New("did not start")

func stuckError(path string, limit time.Duration) error {
	name := strings.TrimSuffix(filepath.Base(path), ".exe")
	hint := "Run it once by hand to see what it is waiting for."
	if runtime.GOOS == "darwin" {
		hint = "macOS may be asking whether to open it: look for a dialog on this Mac's screen, " +
			"or allow it in System Settings > Privacy & Security, then try again."
	}
	return fmt.Errorf("%s %w: `%s --version` gave no answer in %s. %s", name, ErrStuck, path, limit, hint)
}

// Run runs cmd, which must have been made by exec.CommandContext with
// ctx, and returns what it wrote. It sets cmd's Stdout and Stderr. When
// the program turns out unable to start, the error wraps ErrStuck. On
// every way out, the program, whatever it started, and any version probe
// are killed and reaped.
func Run(ctx context.Context, cmd *exec.Cmd) (stdout, stderr []byte, err error) {
	return run(ctx, cmd, defaultLimits)
}

func run(ctx context.Context, cmd *exec.Cmd, lim limits) (stdout, stderr []byte, err error) {
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	// Read before launch: exec.Cmd belongs to launch's goroutine after it.
	path, env := cmd.Path, cmd.Env
	p := launch(cmd, launchArgs{tree: true, reap: lim.reap})

	probeCtx, stopProbe := context.WithCancel(ctx)
	var probe chan error // non-nil while a version launch is out
	defer func() {
		stopProbe()
		if probe != nil {
			<-probe // bounded: launches gives up on a process that will not go
		}
	}()

	quiet := time.NewTimer(lim.quiet)
	defer quiet.Stop()
	// finished is the result of a reaped program.
	finished := func() ([]byte, []byte, error) {
		err := p.err
		if err != nil && ctx.Err() != nil {
			err = fmt.Errorf("%w: %w", ctx.Err(), err)
		}
		return out.Bytes(), errOut.Bytes(), err
	}
	for {
		select {
		case <-p.done:
			return finished()
		case <-ctx.Done():
			// The buffers are dropped when it would not go: it could
			// still be writing to them.
			if p.end() {
				return finished()
			}
			return nil, nil, ctx.Err()
		case <-quiet.C:
			probe = make(chan error, 1)
			go func(c chan<- error) { c <- launches(probeCtx, path, env, lim) }(probe)
		case err := <-probe:
			probe = nil
			// Only silence condemns the run. A probe that failed some
			// other way (the program was upgraded under us, the system
			// killed it) says nothing about the conversion in progress.
			if errors.Is(err, ErrStuck) {
				p.end()
				return nil, nil, err
			}
		}
	}
}

// Launches reports whether the program at path starts within limit, by
// asking its version. Exiting with any status counts: a program that
// rejects --version has started. Dying by a signal or a loader failure
// does not.
func Launches(ctx context.Context, path string, limit time.Duration) error {
	lim := defaultLimits
	lim.probe = limit
	return launches(ctx, path, nil, lim)
}

func launches(ctx context.Context, path string, env []string, lim limits) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cmd := exec.Command(path, "--version")
	cmd.Env = env
	p := launch(cmd, launchArgs{tree: true, reap: lim.reap})
	limit := time.NewTimer(lim.probe)
	defer limit.Stop()
	select {
	case <-p.done:
		return verdict(path, p.err)
	case <-limit.C:
		p.end()
		return stuckError(path, lim.probe)
	case <-ctx.Done():
		p.end()
		return ctx.Err()
	}
}

// verdict reads how a version launch ended.
func verdict(path string, err error) error {
	var exit *exec.ExitError
	switch {
	case err == nil, errors.Is(err, exec.ErrWaitDelay):
		return nil
	case errors.As(err, &exit) && ranItself(exit.ExitCode()):
		return nil
	}
	name := strings.TrimSuffix(filepath.Base(path), ".exe")
	return fmt.Errorf("%s did not run: `%s --version` ended with %w", name, path, err)
}

// ranItself reports whether an exit status is one the program chose. -1
// is death by a signal (macOS kills a badly signed binary, dyld aborts on
// a missing library). On Windows an NTSTATUS error such as a missing DLL
// arrives as a status from 0xC0000000 up.
func ranItself(code int) bool {
	return code >= 0 && (runtime.GOOS != "windows" || uint32(code) < 0xC0000000)
}
