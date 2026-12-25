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
// that ends this process, so those are passed on to the live trees before
// the signal takes its course.
var live struct {
	sync.Mutex
	trees    map[*tree]bool
	watching bool
}

func track(t *tree) {
	live.Lock()
	defer live.Unlock()
	if live.trees == nil {
		live.trees = map[*tree]bool{}
	}
	live.trees[t] = true
	if live.watching {
		return
	}
	var sigs []os.Signal
	for _, s := range []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT} {
		// A signal ignored by whoever started us (nohup, a background
		// job) stays ignored.
		if !signal.Ignored(s) {
			sigs = append(sigs, s)
		}
	}
	if len(sigs) == 0 {
		return
	}
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, sigs...)
	live.watching = true
	go relay(ch)
}

func untrack(t *tree) {
	live.Lock()
	defer live.Unlock()
	delete(live.trees, t)
}

func relay(ch chan os.Signal) {
	sig := (<-ch).(syscall.Signal)
	// Held to the end: no tree may be added or released meanwhile.
	live.Lock()
	for t := range live.trees {
		t.terminate()
	}
	for end := time.Now().Add(termGrace); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		alive := false
		for t := range live.trees {
			alive = alive || !t.gone()
		}
		if !alive {
			break
		}
	}
	for t := range live.trees {
		t.kill()
	}
	// With our channel gone the signal does what it would have done: it
	// ends the process, or reaches whoever else asked for it.
	signal.Stop(ch)
	_ = syscall.Kill(syscall.Getpid(), sig)
	// The lock keeps a run whose program was just stopped from returning,
	// so the process ends by the signal and not by reporting that run.
	time.Sleep(100 * time.Millisecond)
	live.watching = false
	live.Unlock()
}
