// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package convert

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/marcelocantos/vellum/internal/exttool"
)

// mermaidSession is one confined Chromium for the process. mmdc's cost
// under load is puppeteer.launch, not the diagram, so each render is a
// page on this browser instead of a new browser (🎯T111).
type mermaidSession struct {
	// slot holds one token while a render has the session. It is a channel
	// so a caller waiting its turn still sees its context end.
	once sync.Once
	slot chan struct{}

	// startLimit and drawLimit override the defaults below; tests set them.
	startLimit, drawLimit time.Duration

	mmdc   string
	proc   *exttool.Process
	stdin  io.WriteCloser
	stdout *os.File
	dec    *json.Decoder
	stderr *tailBuf
	nextID int
}

var sharedMermaid mermaidSession

// mermaidStartLimit is how long the worker and its Chromium have to come
// up. Puppeteer's own launch limit is 30s; this one also covers a program
// the system holds at launch, which would otherwise wait forever.
//
// mermaidDrawLimit is how long one diagram may take. Puppeteer gives up
// on a Chromium call after 3 minutes; this one also covers a worker that
// has stopped answering altogether.
const (
	mermaidStartLimit = 2 * time.Minute
	mermaidDrawLimit  = 5 * time.Minute
)

var (
	errMermaidStart = errors.New("did not start")
	errMermaidDraw  = errors.New("was not drawn")
)

func (s *mermaidSession) lock(ctx context.Context) error {
	s.once.Do(func() { s.slot = make(chan struct{}, 1) })
	select {
	case s.slot <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *mermaidSession) unlock() { <-s.slot }

// await runs one exchange with the worker, giving up when ctx ends. It
// stops the worker then, which also ends the exchange; what the exchange
// wrote to must not be read after an error.
func (s *mermaidSession) await(ctx context.Context, exchange func() error) error {
	done := make(chan error, 1)
	go func() { done <- exchange() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		s.killLocked()
		return context.Cause(ctx)
	}
}

type mermaidReq struct {
	ID     int    `json:"id"`
	Src    string `json:"src"`
	Format string `json:"format"`
	SVGID  string `json:"svgId,omitempty"`
}

type mermaidResp struct {
	Ready bool   `json:"ready"`
	Token string `json:"token"`
	ID    int    `json:"id"`
	OK    bool   `json:"ok"`
	Data  string `json:"data"`
	Error string `json:"error"`
}

func (s *mermaidSession) render(ctx context.Context, src, format, svgID string) ([]byte, error) {
	if err := s.lock(ctx); err != nil {
		return nil, err
	}
	defer s.unlock()
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	data, err := s.renderLocked(ctx, src, format, svgID)
	if err != nil && s.proc == nil && ctx.Err() == nil && !errors.Is(err, errMermaidDraw) {
		if err := s.ensure(ctx); err != nil {
			return nil, err
		}
		return s.renderLocked(ctx, src, format, svgID)
	}
	return data, err
}

func (s *mermaidSession) renderLocked(ctx context.Context, src, format, svgID string) ([]byte, error) {
	s.nextID++
	id := s.nextID
	limit := cmp.Or(s.drawLimit, mermaidDrawLimit)
	drawCtx, cancel := context.WithTimeoutCause(ctx, limit, errMermaidDraw)
	defer cancel()

	stdin, dec := s.stdin, s.dec
	var resp mermaidResp
	err := s.await(drawCtx, func() error {
		if err := json.NewEncoder(stdin).Encode(mermaidReq{ID: id, Src: src, Format: format, SVGID: svgID}); err != nil {
			return err
		}
		return dec.Decode(&resp)
	})
	if err != nil {
		s.killLocked()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, errMermaidDraw) {
			return nil, fmt.Errorf("mmdc: diagram %w within %s", errMermaidDraw, limit)
		}
		return nil, fmt.Errorf("mmdc: %w: %s", err, s.stderr.string())
	}
	if resp.ID != id {
		s.killLocked()
		return nil, fmt.Errorf("mmdc: response ID %d, want %d", resp.ID, id)
	}
	if !resp.OK {
		msg := resp.Error
		if msg == "" {
			msg = s.stderr.string()
		}
		return nil, fmt.Errorf("mmdc: %s", msg)
	}
	data, err := base64.StdEncoding.DecodeString(resp.Data)
	if err != nil {
		return nil, fmt.Errorf("mmdc: diagram output: %w", err)
	}
	return data, nil
}

func (s *mermaidSession) ensure(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	mmdc, err := exec.LookPath("mmdc")
	if err != nil {
		return fmt.Errorf("mmdc: %w", err)
	}
	// A test that points PATH at another mmdc must not keep drawing with
	// the previous browser.
	if s.proc != nil && s.mmdc == mmdc {
		return nil
	}
	return s.start(ctx, mmdc)
}

func (s *mermaidSession) start(ctx context.Context, mmdc string) error {
	s.killLocked()

	node, script, err := mmdcNodeAndScript(mmdc)
	if err != nil {
		return err
	}
	resolved, err := filepath.EvalSymlinks(script)
	if err != nil {
		resolved = script
	}
	entry := filepath.Join(filepath.Dir(resolved), "index.js")
	if _, err := os.Stat(entry); err != nil {
		return notConfined(err.Error())
	}
	var tokenBytes [16]byte
	if _, err := rand.Read(tokenBytes[:]); err != nil {
		return fmt.Errorf("mmdc: confine token: %w", err)
	}
	token := "vellum-mmdc-confined-" + hex.EncodeToString(tokenBytes[:])

	// Both scripts come from the binary. Evaluating the worker as an ES
	// module leaves standard input available for the render requests.
	cmd := exec.Command(node, "--import", mermaidConfineHookURL(), "--input-type=module", "--eval", mermaidReuseWorker)
	cmd.Env = append(os.Environ(), "VELLUM_MMDC_CONFINED_TOKEN="+token, "VELLUM_MMDC_ENTRY="+entry)
	if err := s.connect(ctx, node, cmd, token); err != nil {
		return err
	}
	s.mmdc = mmdc
	return nil
}

// connect starts the worker cmd and waits for its ready line, within the
// start limit from before the launch itself.
func (s *mermaidSession) connect(ctx context.Context, node string, cmd *exec.Cmd, token string) error {
	limit := cmp.Or(s.startLimit, mermaidStartLimit)
	startCtx, cancel := context.WithTimeoutCause(ctx, limit, errMermaidStart)
	defer cancel()
	// failed names why the worker is not up, when a context says.
	failed := func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(context.Cause(startCtx), errMermaidStart) {
			return fmt.Errorf("mmdc: %s or its Chromium %w within %s", node, errMermaidStart, limit)
		}
		return nil
	}

	// Own the reader so cmd.Wait cannot close stdout during a decode.
	stdout, childOut, err := os.Pipe()
	if err != nil {
		return err
	}
	cmd.Stdout = childOut
	stdin, err := cmd.StdinPipe()
	if err != nil {
		_ = stdout.Close()
		_ = childOut.Close()
		return err
	}
	stderr := &tailBuf{}
	cmd.Stderr = stderr
	proc, err := exttool.Start(startCtx, cmd, childOut)
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return cmp.Or(failed(), err)
	}

	s.proc = proc
	s.stdin = stdin
	s.stdout = stdout
	s.dec = json.NewDecoder(bufio.NewReaderSize(stdout, 64*1024))
	s.stderr = stderr
	dec := s.dec
	var ready mermaidResp
	err = s.await(startCtx, func() error { return dec.Decode(&ready) })
	if stopped := failed(); stopped != nil {
		s.killLocked()
		return stopped
	}
	if err != nil || !ready.Ready || ready.Token != token {
		s.killLocked()
		detail := stderr.string()
		if err != nil && detail == "" {
			detail = err.Error()
		}
		if ready.Token != "" && ready.Token != token {
			detail = "confine token mismatch"
		}
		return notConfined(detail)
	}
	return nil
}

// killLocked stops the worker and everything it started, and reaps it.
func (s *mermaidSession) killLocked() {
	if s.stdin != nil {
		_ = s.stdin.Close()
	}
	if s.stdout != nil {
		_ = s.stdout.Close()
	}
	if s.proc != nil {
		// The worker's DevTools pipe closes with it, so Chromium exits too.
		s.proc.Stop()
	}
	s.proc = nil
	s.stdin = nil
	s.stdout = nil
	s.dec = nil
}

func notConfined(detail string) error {
	return fmt.Errorf("mmdc: renderer not confined (the confine hook did not recognise this mermaid-cli); refusing its output: %s", detail)
}

// tailBuf keeps the tail of a process's stderr so a failed launch can
// name the hook's refusal without an unbounded buffer.
type tailBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (t *tailBuf) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	_, _ = t.b.Write(p)
	if t.b.Len() > 8192 {
		rest := append([]byte(nil), t.b.Bytes()[t.b.Len()-8192:]...)
		t.b.Reset()
		_, _ = t.b.Write(rest)
	}
	return len(p), nil
}

func (t *tailBuf) string() string {
	if t == nil {
		return ""
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.b.String()
}
