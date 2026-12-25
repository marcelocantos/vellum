// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package exttool

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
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

const ownEnv = "VELLUM_EXTTOOL_TEST_OWN" // what an "owner" has running

// reportReady tells the test this process is waiting for its signal.
func reportReady() {
	conn, err := net.Dial("tcp", os.Getenv(addrEnv))
	if err != nil {
		os.Exit(2)
	}
	fmt.Fprintln(conn, "ready")
}

func reportConverter() *exec.Cmd {
	self, _ := os.Executable()
	cmd := exec.Command(self, "convert")
	cmd.Env = append(os.Environ(), modeEnv+"=report")
	return cmd
}

// runToTheEnd runs a few converters at once and waits for them.
func runToTheEnd() {
	self, _ := os.Executable()
	done := make(chan struct{})
	for range 4 {
		go func() {
			cmd := exec.Command(self, "convert")
			cmd.Env = append(os.Environ(), modeEnv+"=fails")
			_, _, _ = Run(context.Background(), cmd)
			done <- struct{}{}
		}()
	}
	for range 4 {
		<-done
	}
}

// own is a command that ends itself on a signal, as serve-view does: it
// waits for the signal, stops and exits 0. Its converters also hold its
// stdout, so the test sees that stream end only when all are dead.
func own() {
	ctx, stop := SignalContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	var released bool
	switch os.Getenv(ownEnv) {
	case "busy": // a render detached from its request
		cmd := reportConverter()
		cmd.ExtraFiles = []*os.File{os.Stdout}
		go func() { _, _, _ = Run(context.WithoutCancel(ctx), cmd) }()
	case "launching": // one whose Start has not returned when the signal comes
		startCmd = func(cmd *exec.Cmd) error {
			<-ctx.Done()
			time.Sleep(100 * time.Millisecond)
			err := cmd.Start()
			released = true
			return err
		}
		cmd := reportConverter()
		cmd.ExtraFiles = []*os.File{os.Stdout}
		go func() { _, _, _ = Run(context.WithoutCancel(ctx), cmd) }()
		for { // until the launch is out
			live.Lock()
			n := live.starting
			live.Unlock()
			if n > 0 {
				break
			}
			time.Sleep(time.Millisecond)
		}
	default:
		runToTheEnd()
	}
	reportReady()
	<-ctx.Done()
	stop()
	if os.Getenv(ownEnv) == "launching" && !released {
		os.Stderr.WriteString("stop did not wait for the launch in progress")
		os.Exit(8)
	}
	// What is launched after the stop must not be left running either.
	startCmd = (*exec.Cmd).Start
	self, _ := os.Executable()
	late := exec.Command(self, "convert")
	late.Env = append(os.Environ(), modeEnv+"=stuck")
	limit, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, _, err := Run(limit, late); err == nil || limit.Err() != nil {
		os.Stderr.WriteString("a program launched after stop was left to run")
		os.Exit(9)
	}
	os.Exit(0)
}

// finishThenWait is a command with no handler of its own whose converters
// have all ended: nothing of the relay may remain.
func finishThenWait() {
	runToTheEnd()
	stacks := make([]byte, 1<<20)
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if !strings.Contains(string(stacks[:runtime.Stack(stacks, true)]), "exttool.relay(") {
			break
		}
		if time.Now().After(end) {
			os.Stderr.WriteString("the relay is still armed with nothing running")
			os.Exit(8)
		}
	}
	reportReady()
	time.Sleep(time.Hour)
}

var exitsCleanly = func(t *testing.T, err error) {
	if err != nil {
		t.Errorf("exit = %v, want 0", err)
	}
}

// signalled starts the test binary in mode, waits for the named
// processes, sends end's signal (again, after a moment, if twice), and
// checks the exit and that nothing outlives it.
func signalled(t *testing.T, mode string, env []string, end ending, twice bool, roles ...string) {
	t.Helper()
	r := newReporters(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), self, "supervisor")
	cmd.Env = append(append(r.env("holding"), env...), modeEnv+"="+mode)
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	var said strings.Builder
	cmd.Stdout, cmd.Stderr = write, &said
	cmd.WaitDelay = time.Minute
	err = cmd.Start()
	_ = write.Close()
	if err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	r.await(roles...)
	if err := end.send(cmd.Process); err != nil {
		t.Fatal(err)
	}
	if twice {
		time.Sleep(100 * time.Millisecond) // inside the stop
		_ = end.send(cmd.Process)
	}
	select {
	case err := <-exited:
		end.check(t, err)
	case <-time.After(time.Minute):
		_ = cmd.Process.Kill()
		t.Fatal("the process survived")
	}
	if t.Failed() {
		t.Log(said.String())
	}
	_ = read.SetReadDeadline(time.Now().Add(20 * time.Second))
	if _, err := io.ReadAll(read); err != nil {
		t.Errorf("something that held the process's stdout is still running: %v", err)
	}
	for _, role := range roles {
		if role != "ready" {
			r.gone(role)
		}
	}
}

// A command that catches the stop signals itself (serve-view) ends
// cleanly on them, converters and all; a signal it does not catch still
// takes its course.
func TestSignalContext(t *testing.T) {
	t.Parallel()
	deliverable(t)
	clean := func(sig syscall.Signal) ending {
		return ending{send: func(p *os.Process) error { return p.Signal(sig) }, check: exitsCleanly}
	}
	busy := []string{"ready", "convert", "leaf"}
	for name, c := range map[string]struct {
		own, deaf string
		end       ending
		twice     bool
		roles     []string
	}{
		"interrupted while converting":          {own: "busy", end: clean(syscall.SIGINT), roles: busy},
		"terminated while converting":           {own: "busy", end: clean(syscall.SIGTERM), roles: busy},
		"interrupted, converter will not leave": {own: "busy", deaf: "1", end: clean(syscall.SIGINT), roles: busy},
		"terminated, converter will not leave":  {own: "busy", deaf: "1", end: clean(syscall.SIGTERM), roles: busy},
		"interrupted twice":                     {own: "busy", deaf: "1", end: clean(syscall.SIGINT), twice: true, roles: busy},
		"terminated during a launch":            {own: "launching", end: clean(syscall.SIGTERM), roles: []string{"ready"}},
		"interrupted with nothing running":      {end: clean(syscall.SIGINT), roles: []string{"ready"}},
		"terminated with nothing running":       {end: clean(syscall.SIGTERM), roles: []string{"ready"}},
		"hung up while converting":              {own: "busy", deaf: "1", end: endedBy(syscall.SIGHUP), roles: busy},
		"hung up with nothing running":          {end: endedBy(syscall.SIGHUP), roles: []string{"ready"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			env := []string{ownEnv + "=" + c.own, deafEnv + "=" + c.deaf}
			signalled(t, "owner", env, c.end, c.twice, c.roles...)
		})
	}
}

// With nothing running, a command that has no handler of its own is as if
// no converter had ever run.
func TestRun_ReleasesTheSignalsWhenNothingRuns(t *testing.T) {
	t.Parallel()
	deliverable(t)
	for name, end := range endings {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			signalled(t, "finished", nil, end, false, "ready")
		})
	}
}
