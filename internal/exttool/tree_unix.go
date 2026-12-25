// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package exttool

import (
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

// tree is a program's process group, which it leads.
type tree struct {
	pgid   int
	leader *os.Process
}

func (t *tree) prepare(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

func (t *tree) adopt(cmd *exec.Cmd) error {
	t.pgid, t.leader = cmd.Process.Pid, cmd.Process
	return nil
}

func (t *tree) signal(sig syscall.Signal) {
	_ = syscall.Kill(-t.pgid, sig)
	// The leader may have moved itself to another group.
	_ = t.leader.Signal(sig)
}

func (t *tree) terminate() { t.signal(syscall.SIGTERM) }
func (t *tree) kill()      { t.signal(syscall.SIGKILL) }
func (t *tree) gone() bool { return syscall.Kill(-t.pgid, 0) != nil }
func (t *tree) release()   {}

// A group of its own does not receive the Ctrl-C, hang-up or group kill
// that ends this process, so while anything is running (and only then)
// those are caught, passed on to the trees and raised again. A signal a
// command ends itself on (SignalContext) is left to that command.
var live struct {
	sync.Mutex
	trees    map[*tree]bool
	starting int               // launches not yet tracked
	closed   bool              // what is launched now is killed at once
	owned    map[os.Signal]int // signals a SignalContext holds
	caught   chan os.Signal    // non-nil while the relay is armed
}

// shutting is held while every tree is being stopped, so that no tree is
// released, and no run returns to report its stopped program, meanwhile.
var shutting sync.Mutex

// expect is called before a tree's program is launched.
func expect() {
	live.Lock()
	defer live.Unlock()
	live.starting++
	arm()
}

// unexpect is called instead of track when the launch failed.
func unexpect() {
	live.Lock()
	defer live.Unlock()
	live.starting--
	disarmIfIdle()
}

func track(t *tree) {
	live.Lock()
	defer live.Unlock()
	live.starting--
	if live.trees == nil {
		live.trees = map[*tree]bool{}
	}
	live.trees[t] = true
	if live.closed {
		t.kill() // launched too late to be wanted
	}
}

func untrack(t *tree) {
	shutting.Lock()
	defer shutting.Unlock()
	live.Lock()
	defer live.Unlock()
	delete(live.trees, t)
	disarmIfIdle()
}

// arm starts catching, if it has not, the signals nothing else owns. The
// caller holds live.
func arm() {
	if live.caught != nil {
		return
	}
	var sigs []os.Signal
	for _, s := range []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT} {
		// A signal ignored by whoever started us (nohup, a background
		// job) stays ignored.
		if live.owned[s] == 0 && !signal.Ignored(s) {
			sigs = append(sigs, s)
		}
	}
	if len(sigs) == 0 {
		return
	}
	live.caught = make(chan os.Signal, 1)
	signal.Notify(live.caught, sigs...)
	go relay(live.caught)
}

// disarm gives the signals back and ends the relay. A signal that had
// already arrived is still relayed. The caller holds live.
func disarm() {
	if live.caught == nil {
		return
	}
	signal.Stop(live.caught) // nothing is sent after it returns
	close(live.caught)
	live.caught = nil
}

func disarmIfIdle() {
	if len(live.trees) == 0 && live.starting == 0 {
		disarm()
	}
}

func relay(caught <-chan os.Signal) {
	s, ok := <-caught
	if !ok {
		return
	}
	sig := s.(syscall.Signal)
	shutting.Lock()
	defer shutting.Unlock()
	live.Lock()
	was := live.closed
	live.closed = true // nothing new may outlive what is about to happen
	live.Unlock()
	endTrees()

	live.Lock()
	disarm()
	owned := live.owned[sig] > 0
	live.Unlock()
	if !owned {
		// With the relay gone the signal does what it would have done.
		_ = syscall.Kill(syscall.Getpid(), sig)
		// shutting is still held, so the process ends by the signal and not
		// by reporting the run that was stopped.
		time.Sleep(100 * time.Millisecond)
	}

	live.Lock()
	defer live.Unlock()
	live.closed = was
	if len(live.trees) > 0 || live.starting > 0 {
		arm() // still here, so still responsible for them
	}
}

// endTrees asks every tree, and any still being launched, to leave, and
// kills what has not within termGrace. The caller holds shutting.
func endTrees() {
	asked := map[*tree]bool{}
	for end := time.Now().Add(termGrace); ; time.Sleep(10 * time.Millisecond) {
		late := time.Now().After(end)
		live.Lock()
		alive := live.starting > 0
		for t := range live.trees {
			if !asked[t] {
				asked[t] = true
				t.terminate()
			}
			alive = alive || !t.gone()
		}
		if !alive || late {
			for t := range live.trees {
				t.kill()
			}
			live.Unlock()
			return
		}
		live.Unlock()
	}
}

// StopAll stops everything still running, and returns once it has been
// told to end. It is for the way out of the process: a program launched
// afterwards is killed as soon as it starts.
func StopAll() {
	shutting.Lock()
	defer shutting.Unlock()
	live.Lock()
	live.closed = true
	live.Unlock()
	endTrees()
}

// leave has the relay keep its hands off sigs until the returned func is
// called. The caller must already be catching them.
func leave(sigs []os.Signal) func() {
	change := func(by int) {
		live.Lock()
		defer live.Unlock()
		if live.owned == nil {
			live.owned = map[os.Signal]int{}
		}
		for _, s := range sigs {
			live.owned[s] += by
		}
		if live.caught != nil {
			disarm()
			arm()
		}
	}
	change(1)
	return func() { change(-1) }
}
