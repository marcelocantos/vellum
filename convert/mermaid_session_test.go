// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package convert

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// The test binary stands in for the Mermaid worker, so these need neither
// node nor Chromium.
const (
	fakeWorkerEnv  = "VELLUM_TEST_MERMAID_WORKER" // "silent" never says ready; "deaf" never answers
	fakeWorkerAddr = "VELLUM_TEST_MERMAID_ADDR"
	fakeToken      = "token"
)

func fakeMermaidWorker(mode string) {
	conn, err := net.Dial("tcp", os.Getenv(fakeWorkerAddr))
	if err != nil {
		os.Exit(1)
	}
	fmt.Fprintln(conn, "up")
	if mode == "deaf" {
		fmt.Printf("{\"ready\":true,\"token\":%q}\n", fakeToken)
	}
	// Until the test goes away.
	_, _ = io.Copy(io.Discard, conn)
	os.Exit(0)
}

// fakeWorker returns a command for the worker and a wait for it to report,
// which returns a check that it has since ended.
func fakeWorker(t *testing.T, mode string) (*exec.Cmd, func() (gone func())) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	up := make(chan net.Conn, 1)
	// The cleanup also keeps an unclaimed connection reachable: collected,
	// it would close and the worker would leave early.
	t.Cleanup(func() {
		_ = l.Close()
		select {
		case conn := <-up:
			_ = conn.Close()
		default:
		}
	})
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self)
	cmd.Env = append(os.Environ(), fakeWorkerEnv+"="+mode, fakeWorkerAddr+"="+l.Addr().String())
	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		if _, err := bufio.NewReader(conn).ReadString('\n'); err == nil {
			up <- conn
		}
	}()
	return cmd, func() func() {
		var conn net.Conn
		select {
		case conn = <-up:
		case <-time.After(time.Minute):
			t.Error("the worker never reported")
			return func() {}
		}
		t.Cleanup(func() { _ = conn.Close() })
		return func() {
			t.Helper()
			_ = conn.SetReadDeadline(time.Now().Add(20 * time.Second))
			_, err := conn.Read(make([]byte, 1))
			var ne net.Error
			if err == nil || (errors.As(err, &ne) && ne.Timeout()) {
				t.Errorf("the worker is still alive (%v)", err)
			}
		}
	}
}

func inBackground(f func() error) <-chan error {
	done := make(chan error, 1)
	go func() { done <- f() }()
	return done
}

func returned(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(time.Minute):
		t.Fatal("still waiting on the worker")
		return nil
	}
}

func TestMermaidSession_WaitsAreBounded(t *testing.T) {
	t.Parallel()
	t.Run("a worker that never says ready", func(t *testing.T) {
		t.Parallel()
		cmd, _ := fakeWorker(t, "silent")
		s := mermaidSession{startLimit: 100 * time.Millisecond}
		err := returned(t, inBackground(func() error { return s.connect(t.Context(), "node", cmd, fakeToken) }))
		if err == nil || !strings.Contains(err.Error(), "did not start within") || s.proc != nil {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("a start that is cancelled", func(t *testing.T) {
		t.Parallel()
		cmd, up := fakeWorker(t, "silent")
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var s mermaidSession
		done := inBackground(func() error { return s.connect(ctx, "node", cmd, fakeToken) })
		gone := up()
		cancel()
		if err := returned(t, done); !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v", err)
		}
		gone()
	})
	for _, tc := range []struct {
		name  string
		limit time.Duration
		want  error
	}{
		{"a diagram the worker never answers", 100 * time.Millisecond, errMermaidDraw},
		{"a diagram that is cancelled", time.Hour, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cmd, up := fakeWorker(t, "deaf")
			s := mermaidSession{drawLimit: tc.limit}
			t.Cleanup(s.killLocked)
			if err := s.connect(t.Context(), "node", cmd, fakeToken); err != nil {
				t.Fatal(err)
			}
			gone := up()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := inBackground(func() error {
				// More than a pipe holds, so writing it can block too.
				_, err := s.renderLocked(ctx, strings.Repeat("x", 1<<22), MermaidSVG, "")
				return err
			})
			if tc.want == context.Canceled {
				cancel()
			}
			if err := returned(t, done); !errors.Is(err, tc.want) || s.proc != nil {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
			gone()
		})
	}
	t.Run("a caller waiting its turn", func(t *testing.T) {
		t.Parallel()
		var s mermaidSession
		if err := s.lock(t.Context()); err != nil {
			t.Fatal(err)
		}
		defer s.unlock()
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		err := returned(t, inBackground(func() error {
			_, err := s.render(ctx, "flowchart TD", MermaidSVG, "")
			return err
		}))
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v", err)
		}
	})
}
