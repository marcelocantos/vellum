// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

// Package exttool runs the external converters (Prince, WeasyPrint,
// pandoc, Poppler, node) without letting one that cannot start hold the
// caller forever.
//
// macOS holds a downloaded program at launch while it asks "are you sure
// you want to open it?". Nobody sees that dialog when the caller is a
// daemon or a gate, and the program neither runs nor exits. Every
// converter therefore runs through Run, never through exec.Cmd's own
// Run, Output or CombinedOutput (TestConvertersRunThroughExttool).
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
// the program turns out unable to start, the error wraps ErrStuck.
func Run(ctx context.Context, cmd *exec.Cmd) (stdout, stderr []byte, err error) {
	return run(ctx, cmd, defaultLimits)
}

func run(ctx context.Context, cmd *exec.Cmd, lim limits) (stdout, stderr []byte, err error) {
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	// Read before launch: exec.Cmd belongs to launch's goroutine after it.
	path, env := cmd.Path, cmd.Env
	p := launch(cmd)

	quiet := time.NewTimer(lim.quiet)
	defer quiet.Stop()
	var probe chan error
	for {
		select {
		case err := <-p.done:
			return out.Bytes(), errOut.Bytes(), err
		case <-ctx.Done():
			if err, ok := p.stop(lim.reap); ok {
				return out.Bytes(), errOut.Bytes(), err
			}
			return nil, nil, ctx.Err()
		case <-quiet.C:
			probe = make(chan error, 1)
			go func(c chan<- error) { c <- launches(path, env, lim) }(probe)
		case err := <-probe:
			if err != nil {
				// The buffers are dropped: a process that would not die
				// could still be writing to them.
				p.stop(lim.reap)
				return nil, nil, err
			}
			probe = nil // it starts, so this is a long conversion
		}
	}
}

// Launches reports whether the program at path starts within limit, by
// asking its version. Any exit counts: a program that rejects --version
// has started.
func Launches(path string, limit time.Duration) error {
	lim := defaultLimits
	lim.probe = limit
	return launches(path, nil, lim)
}

func launches(path string, env []string, lim limits) error {
	cmd := exec.Command(path, "--version")
	cmd.Env = env
	p := launch(cmd)
	limit := time.NewTimer(lim.probe)
	defer limit.Stop()
	select {
	case err := <-p.done:
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) && !errors.Is(err, exec.ErrWaitDelay) {
			return err
		}
		return nil
	case <-limit.C:
		p.stop(lim.reap)
		return stuckError(path, lim.probe)
	}
}

type process struct {
	stopped chan struct{} // closed to have the process killed
	done    chan error    // the result of Start or Wait, once
}

// launch starts cmd off the caller's goroutine. Start itself does not
// return while the system holds the program at launch, and a process held
// there may outlive a kill, so nothing here may be waited on without a
// limit.
func launch(cmd *exec.Cmd) *process {
	if cmd.WaitDelay == 0 {
		// A child that keeps the output open must not hold Wait.
		cmd.WaitDelay = 10 * time.Second
	}
	p := &process{stopped: make(chan struct{}), done: make(chan error, 1)}
	go func() {
		if err := cmd.Start(); err != nil {
			p.done <- err
			return
		}
		ended := make(chan struct{})
		go func() {
			select {
			case <-p.stopped:
				_ = cmd.Process.Kill()
			case <-ended:
			}
		}()
		err := cmd.Wait()
		close(ended)
		p.done <- err
	}()
	return p
}

// stop kills the process and waits up to reap for it to go. ok is false
// when it did not.
func (p *process) stop(reap time.Duration) (err error, ok bool) {
	close(p.stopped)
	select {
	case err := <-p.done:
		return err, true
	case <-time.After(reap):
		return nil, false
	}
}
