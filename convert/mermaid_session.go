// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package convert

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

// mermaidSession is one confined Chromium for the process. mmdc's cost
// under load is puppeteer.launch, not the diagram, so each render is a
// page on this browser instead of a new browser (🎯T111).
type mermaidSession struct {
	mu     sync.Mutex
	mmdc   string
	cmd    *exec.Cmd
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
const mermaidStartLimit = 2 * time.Minute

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
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	data, err := s.renderLocked(ctx, src, format, svgID)
	if err != nil && s.cmd == nil && ctx.Err() == nil {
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
	worker := s.cmd.Process
	stop := context.AfterFunc(ctx, func() { _ = worker.Kill() })
	defer func() {
		if !stop() {
			s.killLocked()
		}
	}()

	if err := json.NewEncoder(s.stdin).Encode(mermaidReq{ID: id, Src: src, Format: format, SVGID: svgID}); err != nil {
		s.killLocked()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("mmdc: %w", err)
	}
	var resp mermaidResp
	if err := s.dec.Decode(&resp); err != nil {
		s.killLocked()
		if ctx.Err() != nil {
			return nil, ctx.Err()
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
	if s.cmd != nil && s.mmdc == mmdc {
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
	err = cmd.Start()
	_ = childOut.Close()
	if err != nil {
		_ = stdout.Close()
		return err
	}
	go func() { _ = cmd.Wait() }()

	s.cmd = cmd
	s.stdin = stdin
	s.stdout = stdout
	s.dec = json.NewDecoder(bufio.NewReaderSize(stdout, 64*1024))
	s.stderr = stderr
	stop := context.AfterFunc(ctx, func() { _ = cmd.Process.Kill() })
	late := time.AfterFunc(mermaidStartLimit, func() {
		_ = cmd.Process.Kill()
		_ = stdout.Close() // a process that will not die still ends the wait
	})
	var ready mermaidResp
	err = s.dec.Decode(&ready)
	stop()
	if !late.Stop() {
		s.killLocked()
		return fmt.Errorf("mmdc: %s or its Chromium did not start within %s", node, mermaidStartLimit)
	}
	if ctx.Err() != nil {
		s.killLocked()
		return ctx.Err()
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
	s.mmdc = mmdc
	return nil
}

func (s *mermaidSession) killLocked() {
	if s.cmd != nil {
		// The worker's DevTools pipe closes with it, so Chromium exits too.
		_ = s.cmd.Process.Kill()
	}
	if s.stdin != nil {
		_ = s.stdin.Close()
	}
	if s.stdout != nil {
		_ = s.stdout.Close()
	}
	s.cmd = nil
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
