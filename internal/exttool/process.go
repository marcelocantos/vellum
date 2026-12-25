// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package exttool

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

// termGrace is how long a process tree has to leave after being asked,
// before it is killed outright. Asking first lets the mermaid worker's
// Puppeteer close the Chromium it put in a group of its own.
const termGrace = 500 * time.Millisecond

// startCmd is exec.Cmd.Start. A test replaces it to stand in for a
// program the system holds at launch.
var startCmd = (*exec.Cmd).Start

type launchArgs struct {
	// tree runs the program as the root of a process group (Unix) or job
	// (Windows). Stopping it stops everything it started, and whatever it
	// leaves behind is killed when it ends. Not for openers, whose job is
	// to leave something running.
	tree bool
	// reap is how long the program's output may stay open after it ends,
	// and how long a killed program has to go.
	reap time.Duration
	// handedOver are files that are the child's once Start has returned.
	handedOver []*os.File
}

type process struct {
	started  chan struct{} // closed once Start has succeeded
	done     chan struct{} // closed once the program is reaped, or never started
	err      error         // from Start or Wait; read after done
	unwanted chan struct{} // closed to have the program stopped
	once     sync.Once
	bound    time.Duration // the longest a stopped program is waited for
}

// launch starts cmd off the caller's goroutine. Start itself does not
// return while the system holds the program at launch, and nothing can
// interrupt it, so nothing here may be waited on without a limit. A
// program released after its caller gave up is killed at once.
func launch(cmd *exec.Cmd, args launchArgs) *process {
	if cmd.WaitDelay == 0 {
		// A child that keeps the output open must not hold Wait.
		cmd.WaitDelay = args.reap
	}
	p := &process{
		started:  make(chan struct{}),
		done:     make(chan struct{}),
		unwanted: make(chan struct{}),
		bound:    termGrace + cmd.WaitDelay + args.reap,
	}
	var t tree
	if args.tree {
		t.prepare(cmd)
		if cmd.Cancel != nil {
			// exec's own cancel kills the program alone.
			cmd.Cancel = func() error { p.kill(); return nil }
		}
	}
	start := startCmd
	if args.tree {
		expect() // before Start, so no signal finds the program unaccounted for
	}
	go func() {
		defer close(p.done)
		err := start(cmd)
		for _, f := range args.handedOver {
			_ = f.Close()
		}
		if err != nil {
			if args.tree {
				unexpect()
			}
			p.err = err
			return
		}
		if args.tree {
			if err := t.adopt(cmd); err != nil {
				unexpect()
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				p.err = err
				return
			}
			track(&t)
		}
		close(p.started)

		ended, killed := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(killed)
			select {
			case <-p.unwanted:
			case <-ended:
				return
			}
			if !args.tree {
				_ = cmd.Process.Kill()
				return
			}
			t.terminate()
			grace := time.NewTimer(termGrace)
			defer grace.Stop()
			select {
			case <-ended:
			case <-grace.C:
			}
			t.kill()
		}()
		p.err = cmd.Wait()
		close(ended)
		<-killed
		if args.tree {
			untrack(&t)
			t.kill() // whatever the program left behind
			t.release()
		}
	}()
	return p
}

// kill asks for the program to be stopped, without waiting.
func (p *process) kill() { p.once.Do(func() { close(p.unwanted) }) }

// stop kills the program and waits, within its bound, for it to be
// reaped. It reports false when it was not.
func (p *process) stop() bool {
	p.kill()
	t := time.NewTimer(p.bound)
	defer t.Stop()
	select {
	case <-p.done:
		return true
	case <-t.C:
		return false
	}
}

// end is stop, except that a program still being launched is not waited
// for: Start cannot be interrupted, so it is killed when the system lets
// it go.
func (p *process) end() bool {
	select {
	case <-p.started:
	case <-p.done:
	default:
		p.kill()
		return false
	}
	return p.stop()
}

// Process is a started program together with everything it starts.
type Process struct{ p *process }

// Start starts cmd, which the caller talks to over pipes, and returns
// once it is running. It gives up when ctx ends, even while the system is
// holding the program at launch. handedOver are the child's ends of the
// caller's pipes, closed once the child has them. The program's process
// tree is killed when it ends, on Stop, and when this process is
// signalled.
func Start(ctx context.Context, cmd *exec.Cmd, handedOver ...*os.File) (*Process, error) {
	if ctx.Err() != nil {
		for _, f := range handedOver {
			_ = f.Close()
		}
		return nil, context.Cause(ctx)
	}
	p := launch(cmd, launchArgs{tree: true, reap: defaultLimits.reap, handedOver: handedOver})
	select {
	case <-p.started:
	case <-p.done:
		select {
		case <-p.started: // it ran, and has ended already
		default:
			return nil, p.err
		}
	case <-ctx.Done():
		p.end()
		return nil, context.Cause(ctx)
	}
	return &Process{p}, nil
}

// Stop kills the program's process tree and reaps it, within a bound. It
// reports false when the program would not go.
func (p *Process) Stop() bool { return p.p.stop() }

// Tool runs a short system command (codesign, sips, schtasks) that has no
// business taking longer than limit, and returns its combined output.
func Tool(cmd *exec.Cmd, limit time.Duration) ([]byte, error) {
	return bounded(cmd, limit, true)
}

// Open runs a command that hands a path to the desktop (open, xdg-open,
// cmd /c start) and returns its combined output. Only the command itself
// is bounded and killed: what it opened is left running.
func Open(cmd *exec.Cmd, limit time.Duration) ([]byte, error) {
	out, err := bounded(cmd, limit, false)
	if errors.Is(err, exec.ErrWaitDelay) {
		// The command succeeded; what it opened still holds its output.
		err = nil
	}
	return out, err
}

func bounded(cmd *exec.Cmd, limit time.Duration, tree bool) ([]byte, error) {
	var out lockedBuffer
	cmd.Stdout, cmd.Stderr = &out, &out
	name := filepath.Base(cmd.Path)
	p := launch(cmd, launchArgs{tree: tree, reap: defaultLimits.reap})
	t := time.NewTimer(limit)
	defer t.Stop()
	select {
	case <-p.done:
		return out.bytes(), p.err
	case <-t.C:
		p.end()
		return out.bytes(), fmt.Errorf("%s gave no answer in %s and was stopped", name, limit)
	}
}

// Detach starts a program meant to outlive the caller (a server, a file
// manager window). Only the launch is bounded. The program is never
// killed, and is reaped if it ends while this process still runs.
func Detach(cmd *exec.Cmd, limit time.Duration) error {
	name := filepath.Base(cmd.Path)
	started := make(chan error, 1)
	start := startCmd
	go func() {
		err := start(cmd)
		started <- err
		if err == nil {
			_ = cmd.Wait() // reaps it; an unreaped child stays a zombie
		}
	}()
	t := time.NewTimer(limit)
	defer t.Stop()
	select {
	case err := <-started:
		return err
	case <-t.C:
		return fmt.Errorf("%s %w within %s", name, ErrStuck, limit)
	}
}

// lockedBuffer is a buffer that can be read while a process that would
// not die is still writing to it.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) bytes() []byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	return bytes.Clone(l.b.Bytes())
}
