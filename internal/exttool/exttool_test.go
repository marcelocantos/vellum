// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package exttool

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// The test binary stands in for a converter, on every platform. In
// report mode each process connects back to the test, so that its death
// shows as that connection closing.
const (
	modeEnv  = "VELLUM_EXTTOOL_TEST_MODE"
	addrEnv  = "VELLUM_EXTTOOL_TEST_ADDR"
	spawnEnv = "VELLUM_EXTTOOL_TEST_SPAWN" // "holding" or "apart": the converter starts a child of its own
	deafEnv  = "VELLUM_EXTTOOL_TEST_DEAF"  // set: the converter ignores SIGTERM
)

func report() {
	role := os.Args[1]
	if role == "--version" {
		role = "probe"
	}
	if os.Getenv(deafEnv) != "" {
		signal.Ignore(syscall.SIGTERM) // its children inherit this
	}
	conn, err := net.Dial("tcp", os.Getenv(addrEnv))
	if err != nil {
		os.Exit(1)
	}
	if spawn := os.Getenv(spawnEnv); spawn != "" && role == "convert" {
		leaf := exec.Command(os.Args[0], "leaf")
		if spawn == "holding" {
			leaf.Stdout = os.Stdout
		}
		if err := leaf.Start(); err != nil {
			os.Exit(1)
		}
	}
	fmt.Fprintln(conn, role)
	// Exit when told to, or when the test has gone away.
	_, _ = bufio.NewReader(conn).ReadString('\n')
	os.Exit(0)
}

func TestMain(m *testing.M) {
	probe := len(os.Args) == 2 && os.Args[1] == "--version"
	switch os.Getenv(modeEnv) {
	case "report":
		report()
	case "supervisor": // a vellum of its own, running a converter
		self, _ := os.Executable()
		cmd := exec.CommandContext(context.Background(), self, "convert")
		cmd.Env = append(os.Environ(), modeEnv+"=report")
		_, _, _ = Run(context.Background(), cmd)
		os.Exit(7)
	case "owner":
		own()
	case "finished":
		finishThenWait()
	case "loader-failure":
		dieAtLoad()
	case "stuck": // held at launch: no argument gets an answer
		time.Sleep(time.Hour)
	case "slow": // starts, but the conversion takes a while
		if !probe {
			time.Sleep(3 * time.Second)
			os.Stdout.WriteString("converted")
		}
		os.Exit(0)
	case "fails":
		os.Stderr.WriteString("bad input")
		os.Exit(3)
	}
	os.Exit(m.Run())
}

func converter(ctx context.Context, t *testing.T, mode string) *exec.Cmd {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, self, "convert")
	cmd.Env = append(os.Environ(), modeEnv+"="+mode)
	return cmd
}

func TestRun_NamesAProgramThatNeverStarts(t *testing.T) {
	t.Parallel()
	begin := time.Now()
	lim := limits{quiet: 50 * time.Millisecond, probe: 200 * time.Millisecond, reap: 5 * time.Second}
	cmd := converter(t.Context(), t, "stuck")
	path := cmd.Path
	_, _, err := run(t.Context(), cmd, lim)
	if !errors.Is(err, ErrStuck) {
		t.Fatalf("err = %v, want ErrStuck", err)
	}
	if name := strings.TrimSuffix(filepath.Base(path), ".exe"); !strings.HasPrefix(err.Error(), name) {
		t.Errorf("%q does not name the program %q", err, name)
	}
	if d := time.Since(begin); d > 30*time.Second {
		t.Errorf("took %s to give up", d)
	}
}

func TestRun_LetsALongConversionFinish(t *testing.T) {
	t.Parallel()
	lim := limits{quiet: 50 * time.Millisecond, probe: time.Minute, reap: time.Second}
	out, _, err := run(t.Context(), converter(t.Context(), t, "slow"), lim)
	if err != nil || string(out) != "converted" {
		t.Fatalf("out = %q, err = %v", out, err)
	}
}

func TestRun_ReturnsWhatAFailingProgramSaid(t *testing.T) {
	t.Parallel()
	_, stderr, err := Run(t.Context(), converter(t.Context(), t, "fails"))
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 3 || string(stderr) != "bad input" {
		t.Fatalf("stderr = %q, err = %v", stderr, err)
	}
}

func TestRun_StopsWithItsContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	begin := time.Now()
	if _, _, err := Run(ctx, converter(ctx, t, "stuck")); err == nil {
		t.Fatal("a cancelled run reported success")
	}
	if d := time.Since(begin); d > 15*time.Second {
		t.Errorf("took %s to stop", d)
	}
}

type peer struct {
	conn net.Conn
	role string
}

// reporters listens for report-mode processes.
type reporters struct {
	t     *testing.T
	addr  string
	peers chan peer
	seen  map[string]peer
}

func newReporters(t *testing.T) *reporters {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r := &reporters{t: t, addr: l.Addr().String(), peers: make(chan peer, 8), seen: map[string]peer{}}
	t.Cleanup(func() {
		_ = l.Close()
		for _, p := range r.seen {
			_ = p.conn.Close() // any survivor exits
		}
	})
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				line, err := bufio.NewReader(conn).ReadString('\n')
				if err == nil {
					r.peers <- peer{conn, strings.TrimSpace(line)}
				}
			}()
		}
	}()
	return r
}

func (r *reporters) env(spawn string) []string {
	return append(os.Environ(), modeEnv+"=report", addrEnv+"="+r.addr, spawnEnv+"="+spawn)
}

// await returns once every role has reported.
func (r *reporters) await(roles ...string) {
	r.t.Helper()
	timeout := time.After(time.Minute)
	for _, role := range roles {
		for r.seen[role].conn == nil {
			select {
			case p := <-r.peers:
				r.seen[p.role] = p
			case <-timeout:
				r.t.Fatalf("no %s process reported", role)
			}
		}
	}
}

func (r *reporters) tellToExit(role string) {
	fmt.Fprintln(r.seen[role].conn, "exit")
}

// gone fails unless every role's process has ended.
func (r *reporters) gone(roles ...string) {
	r.t.Helper()
	for _, role := range roles {
		conn := r.seen[role].conn
		_ = conn.SetReadDeadline(time.Now().Add(20 * time.Second))
		_, err := conn.Read(make([]byte, 1))
		var ne net.Error
		if err == nil || (errors.As(err, &ne) && ne.Timeout()) {
			r.t.Errorf("the %s process is still alive (%v)", role, err)
		}
	}
}

type result struct {
	stdout []byte
	err    error
}

// start runs a report-mode converter in the background.
func (r *reporters) start(ctx context.Context, spawn string, lim limits) <-chan result {
	r.t.Helper()
	cmd := converter(ctx, r.t, "report")
	cmd.Env = r.env(spawn)
	done := make(chan result, 1)
	go func() {
		out, _, err := run(ctx, cmd, lim)
		done <- result{out, err}
	}()
	return done
}

func finish(t *testing.T, done <-chan result) result {
	t.Helper()
	select {
	case res := <-done:
		return res
	case <-time.After(time.Minute):
		t.Fatal("run did not return")
		return result{}
	}
}

var testLimits = limits{quiet: time.Hour, probe: time.Hour, reap: 5 * time.Second}

func TestRun_CancelKillsEverythingTheProgramStarted(t *testing.T) {
	t.Parallel()
	r := newReporters(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := r.start(ctx, "holding", testLimits)
	r.await("convert", "leaf")
	cancel()
	if res := finish(t, done); !errors.Is(res.err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", res.err)
	}
	r.gone("convert", "leaf")
}

func TestRun_KillsWhatAFinishedProgramLeftBehind(t *testing.T) {
	t.Parallel()
	r := newReporters(t)
	done := r.start(t.Context(), "apart", testLimits)
	r.await("convert", "leaf")
	r.tellToExit("convert")
	if res := finish(t, done); res.err != nil {
		t.Errorf("err = %v", res.err)
	}
	r.gone("convert", "leaf")
}

// The version probe is a child of run's too: it must not outlive it.
func TestRun_LeavesNoProbeBehind(t *testing.T) {
	t.Parallel()
	lim := limits{quiet: 10 * time.Millisecond, probe: time.Hour, reap: 5 * time.Second}
	t.Run("cancelled", func(t *testing.T) {
		t.Parallel()
		r := newReporters(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := r.start(ctx, "", lim)
		r.await("convert", "probe")
		cancel()
		if res := finish(t, done); !errors.Is(res.err, context.Canceled) {
			t.Errorf("err = %v, want context.Canceled", res.err)
		}
		r.gone("convert", "probe")
	})
	t.Run("conversion finished", func(t *testing.T) {
		t.Parallel()
		r := newReporters(t)
		done := r.start(t.Context(), "", lim)
		r.await("convert", "probe")
		r.tellToExit("convert")
		if res := finish(t, done); res.err != nil {
			t.Errorf("err = %v", res.err)
		}
		r.gone("convert", "probe")
	})
}

// A signal or a kill that ends vellum must end its converters too: they
// are in a group of their own, which no Ctrl-C or group kill reaches.
func TestRun_ConvertersEndWithThisProcess(t *testing.T) {
	t.Parallel()
	deliverable(t)
	for name, end := range endings {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newReporters(t)
			self, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			super := exec.CommandContext(t.Context(), self, "supervisor")
			super.Env = append(r.env("holding"), modeEnv+"=supervisor")
			if err := super.Start(); err != nil {
				t.Fatal(err)
			}
			exited := make(chan error, 1)
			go func() { exited <- super.Wait() }()
			r.await("convert", "leaf")
			if err := end.send(super.Process); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-exited:
				end.check(t, err)
			case <-time.After(time.Minute):
				_ = super.Process.Kill()
				t.Fatalf("the supervisor survived")
			}
			r.gone("convert", "leaf")
		})
	}
}

func TestLaunches(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	lim := defaultLimits
	lim.probe = time.Minute
	check := func(mode string) error {
		return launches(t.Context(), self, append(os.Environ(), modeEnv+"="+mode), lim)
	}
	t.Run("a program that rejects --version has started", func(t *testing.T) {
		t.Parallel()
		if err := check("fails"); err != nil {
			t.Error(err)
		}
	})
	t.Run("one that dies at load has not", func(t *testing.T) {
		t.Parallel()
		err := check("loader-failure")
		if err == nil || !strings.Contains(err.Error(), "did not run") {
			t.Errorf("err = %v, want a program that did not run", err)
		}
	})
	t.Run("silence is ErrStuck", func(t *testing.T) {
		t.Parallel()
		short := lim
		short.probe = 100 * time.Millisecond
		err := launches(t.Context(), self, append(os.Environ(), modeEnv+"=stuck"), short)
		if !errors.Is(err, ErrStuck) {
			t.Errorf("err = %v, want ErrStuck", err)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		t.Parallel()
		r := newReporters(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan result, 1)
		go func() { done <- result{err: launches(ctx, self, r.env(""), lim)} }()
		r.await("probe")
		cancel()
		if res := finish(t, done); !errors.Is(res.err, context.Canceled) {
			t.Errorf("err = %v, want context.Canceled", res.err)
		}
		r.gone("probe")
	})
}

func TestTool_IsStoppedAtItsLimit(t *testing.T) {
	t.Parallel()
	r := newReporters(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, "convert")
	cmd.Env = r.env("holding")
	done := make(chan result, 1)
	go func() {
		_, err := Tool(cmd, 10*time.Second)
		done <- result{err: err}
	}()
	r.await("convert", "leaf")
	if res := finish(t, done); res.err == nil || !strings.Contains(res.err.Error(), "gave no answer") {
		t.Errorf("err = %v", res.err)
	}
	r.gone("convert", "leaf")
}

// What `open` or `cmd /c start` opened stays open.
func TestOpen_LeavesWhatItOpenedRunning(t *testing.T) {
	t.Parallel()
	r := newReporters(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, "convert")
	cmd.Env = r.env("holding")
	done := make(chan result, 1)
	go func() {
		_, err := Open(cmd, time.Minute)
		done <- result{err: err}
	}()
	r.await("convert", "leaf")
	r.tellToExit("convert")
	if res := finish(t, done); res.err != nil {
		t.Errorf("err = %v", res.err)
	}
	leaf := r.seen["leaf"].conn
	_ = leaf.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	var ne net.Error
	if _, err := leaf.Read(make([]byte, 1)); !errors.As(err, &ne) || !ne.Timeout() {
		t.Errorf("what was opened has been killed (%v)", err)
	}
}

// holdStarts stands in for macOS holding every launch until released.
// Not for parallel tests: it replaces startCmd.
func holdStarts(t *testing.T) (release func()) {
	t.Helper()
	gate := make(chan struct{})
	var started sync.WaitGroup
	var mu sync.Mutex
	startCmd = func(cmd *exec.Cmd) error {
		mu.Lock()
		started.Add(1)
		mu.Unlock()
		defer started.Done()
		<-gate
		return cmd.Start()
	}
	var once sync.Once
	release = func() { once.Do(func() { close(gate) }) }
	t.Cleanup(func() {
		release()
		mu.Lock()
		defer mu.Unlock()
		started.Wait()
		startCmd = (*exec.Cmd).Start
	})
	return release
}

// Start itself does not return while a launch is held, so the limit has to
// be running before it, and the program killed when it is let go.
func TestStart_GivesUpOnAHeldLaunchAndKillsItLater(t *testing.T) {
	release := holdStarts(t)
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, "convert")
	cmd.Env = append(os.Environ(), modeEnv+"=stuck")
	cmd.Stdout = write
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	returned := make(chan error, 1)
	go func() {
		_, err := Start(ctx, cmd, write)
		returned <- err
	}()
	select {
	case err := <-returned:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want the deadline", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Start waited for the held launch")
	}
	release()
	// The pipe closes only when the program let through has been killed.
	eof := make(chan error, 1)
	go func() { _, err := read.Read(make([]byte, 1)); eof <- err }()
	select {
	case <-eof:
	case <-time.After(30 * time.Second):
		t.Fatal("the program released late was left running")
	}
}

func TestDetach_GivesUpOnAHeldLaunch(t *testing.T) {
	holdStarts(t)
	cmd := converter(t.Context(), t, "fails")
	if err := Detach(cmd, 50*time.Millisecond); !errors.Is(err, ErrStuck) {
		t.Errorf("err = %v, want ErrStuck", err)
	}
}

func TestRun_NamesAProgramHeldAtLaunch(t *testing.T) {
	holdStarts(t)
	// A held program cannot be stopped, so it is not waited for: a long
	// reap must not delay the answer.
	lim := limits{quiet: 10 * time.Millisecond, probe: 100 * time.Millisecond, reap: time.Hour}
	done := make(chan result, 1)
	cmd := converter(t.Context(), t, "stuck")
	go func() {
		_, _, err := run(t.Context(), cmd, lim)
		done <- result{err: err}
	}()
	if res := finish(t, done); !errors.Is(res.err, ErrStuck) {
		t.Errorf("err = %v, want ErrStuck", res.err)
	}
}

// A program started with exec.Cmd's own Start, Run, Output or
// CombinedOutput can hold its caller forever, and outlives it. Every
// launch outside this package goes through it. So does every command that
// catches signals (SignalContext): one that did it alone would race the
// relay, and could leave programs running. (A library that launches for
// itself, as go-keyring does, is out of this test's sight.)
func TestProgramsRunThroughExttool(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..")
	seen := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules" ||
				path == filepath.Join(root, "internal", "exttool")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(src), `"os/signal"`) {
			t.Errorf("%s: catches signals outside exttool; use exttool.SignalContext", path)
		}
		if !strings.Contains(string(src), `"os/exec"`) {
			return nil
		}
		seen++
		for _, pos := range unboundedRuns(t, path, src) {
			t.Errorf("%s: launches a program outside exttool", pos)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen < 8 {
		t.Errorf("only %d files with os/exec found; the walk is looking in the wrong place", seen)
	}

	for _, call := range []string{"Run", "Start", "Output", "CombinedOutput"} {
		bad := "package p\nfunc f() { cmd := exec.Command(\"prince\"); _ = cmd." + call + "() }\n"
		if len(unboundedRuns(t, "bad.go", []byte(bad))) != 1 {
			t.Errorf("negative control: a bare cmd.%s() is not reported", call)
		}
	}
}

// unboundedRuns finds Start, Run, Output and CombinedOutput calls without
// arguments.
func unboundedRuns(t *testing.T, name string, src []byte) []token.Position {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, 0)
	if err != nil {
		t.Fatal(err)
	}
	var found []token.Position
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 0 {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
			switch sel.Sel.Name {
			case "Run", "Start", "Output", "CombinedOutput":
				found = append(found, fset.Position(call.Pos()))
			}
		}
		return true
	})
	return found
}
