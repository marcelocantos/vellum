// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package viewer

import (
	"errors"
	"sync"
	"testing"
	"time"
)

// errMachineWait is the wait error a path-machine row injects.
var errMachineWait = errors.New("wait failed")

// Durations below are written out, not read from watchQuiescence, so
// moving that constant fails the quiescence row and every row that arms
// a deadline. The two 400ms figures are the sleeps in pathMachine.run;
// pollWatch's idle poll is a different 400ms and these rows do not touch it.
const (
	machineQuiescence = 50 * time.Millisecond
	machineReopenWait = 400 * time.Millisecond
)

func TestPathMachine(t *testing.T) {
	t.Run("quiescence", func(t *testing.T) {
		if watchQuiescence != machineQuiescence {
			t.Fatalf("watchQuiescence = %s, want %s", watchQuiescence, machineQuiescence)
		}
	})

	clock := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	states := []watchState{watchAbsent, watchSettling, watchPresent}
	events := []string{
		"content", "appeared", "replaced", "unlinked", "renamed",
		"empty", "wait-error",
		"timeout-stamp-changed", "timeout-reconcile-empty", "timeout-reconcile-note",
	}
	var rows []machineSpec
	for _, state := range states {
		for _, event := range events {
			rows = append(rows, machineSpecFor(state, event, clock))
		}
	}
	rows = append(rows,
		machineSpecFor(watchPresent, "content-same-stamp", clock),
		machineSpecFor(watchSettling, "timeout-stamp-same", clock),
	)
	seen := make(map[string]bool, len(rows))
	for _, row := range rows {
		if seen[row.name] {
			t.Fatalf("duplicate row %s", row.name)
		}
		seen[row.name] = true
	}
	for _, name := range []string{
		"Absent/unlinked",
		"Settling/unlinked",
		"Settling/renamed",
		"Present/content-same-stamp",
		"Settling/empty",
		"Settling/timeout-stamp-changed",
		"Settling/timeout-stamp-same",
	} {
		if !seen[name] {
			t.Fatalf("missing row %s", name)
		}
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			runMachineSpec(t, row, clock)
		})
	}
}

// TestPathMachineReopen observes the two 400ms sleeps in pathMachine.run
// through the after hook. It does not sleep, and it does not read pollWatch.
func TestPathMachineReopen(t *testing.T) {
	t.Run("open-error/400ms", func(t *testing.T) {
		runReopen(t, true, false)
	})
	t.Run("loop-error/400ms", func(t *testing.T) {
		runReopen(t, false, false)
	})
	t.Run("open-error/stop", func(t *testing.T) {
		runReopen(t, true, true)
	})
	t.Run("loop-error/stop", func(t *testing.T) {
		runReopen(t, false, true)
	})
}

type machineSpec struct {
	name          string
	start         watchState
	note          pathNote
	timedOut      bool
	waitErr       error
	stamp         string
	stampOK       bool
	reconcile     pathNote
	published     string
	deadline      time.Time
	wantState     watchState
	wantPublished string
	wantDeadline  time.Time
	wantMsgs      []string
}

func machineSpecFor(start watchState, event string, clock time.Time) machineSpec {
	const prior = "prior"
	stale := clock.Add(time.Second)
	armed := clock.Add(machineQuiescence)
	renamed := "/renamed file.md"
	spec := machineSpec{
		name:          watchStateName(start) + "/" + event,
		start:         start,
		stamp:         prior,
		stampOK:       true,
		published:     "stamp " + prior,
		deadline:      stale,
		wantState:     start,
		wantPublished: "stamp " + prior,
		wantDeadline:  stale,
	}
	switch event {
	case "content":
		if start == watchPresent {
			spec.stamp = "next"
		}
		spec.note = pathNote{content: true}
		spec.wantState = watchSettling
		spec.wantDeadline = armed
	case "content-same-stamp":
		spec.note = pathNote{content: true}
		if start != watchPresent {
			spec.wantState = watchSettling
			spec.wantDeadline = armed
		}
	case "appeared":
		spec.note = pathNote{appeared: true}
		spec.wantState = watchSettling
		spec.wantDeadline = armed
	case "replaced":
		spec.note = pathNote{replaced: true}
		spec.wantState = watchSettling
		spec.wantDeadline = armed
	case "unlinked":
		spec.note = pathNote{unlinked: true}
		if start != watchAbsent {
			spec.wantMsgs = []string{"delete"}
		}
		spec.wantPublished = ""
		spec.wantState = watchAbsent
		spec.wantDeadline = time.Time{}
	case "renamed":
		spec.note = pathNote{renamed: renamed}
		spec.wantMsgs = []string{"rename " + pathURL(renamed)}
		spec.wantPublished = ""
		spec.wantState = watchAbsent
		spec.wantDeadline = time.Time{}
	case "empty":
	case "wait-error":
		spec.waitErr = errMachineWait
	case "timeout-stamp-changed":
		spec.timedOut = true
		spec.stamp = "next"
		if start == watchSettling {
			spec.wantMsgs = []string{"stamp next"}
			spec.wantPublished = "stamp next"
			spec.wantState = watchPresent
		}
	case "timeout-stamp-same":
		spec.timedOut = true
		if start == watchSettling {
			spec.wantState = watchPresent
		}
	case "timeout-reconcile-empty":
		spec.timedOut = true
		spec.stampOK = false
		if start == watchSettling {
			spec.wantDeadline = armed
		}
	case "timeout-reconcile-note":
		spec.timedOut = true
		spec.stampOK = false
		spec.reconcile = pathNote{renamed: renamed}
		if start == watchSettling {
			spec.wantMsgs = []string{"rename " + pathURL(renamed)}
			spec.wantPublished = ""
			spec.wantState = watchAbsent
			spec.wantDeadline = time.Time{}
		}
	default:
		panic("unknown path-machine event " + event)
	}
	return spec
}

func runMachineSpec(t *testing.T, spec machineSpec, clock time.Time) {
	t.Helper()
	sub := newWatchSub()
	m := &pathMachine{
		subs:  map[*watchSub]struct{}{sub: {}},
		stop:  make(chan struct{}),
		clock: func() time.Time { return clock },
	}
	src := &scriptedSource{
		steps: []scriptedStep{{
			note:     spec.note,
			timedOut: spec.timedOut,
			err:      spec.waitErr,
		}},
		stampVal: spec.stamp,
		stampOK:  spec.stampOK,
		noteBack: spec.reconcile,
	}
	state := spec.start
	deadline := spec.deadline
	published := spec.published
	err := m.loop(src, &state, &deadline, &published)
	if spec.waitErr != nil {
		if !errors.Is(err, spec.waitErr) {
			t.Fatalf("error %v, want %v", err, spec.waitErr)
		}
	} else if !errors.Is(err, errWatchStopped) {
		t.Fatalf("error %v, want stopped", err)
	}
	if state != spec.wantState {
		t.Fatalf("state %s, want %s", watchStateName(state), watchStateName(spec.wantState))
	}
	if published != spec.wantPublished {
		t.Fatalf("published %q, want %q", published, spec.wantPublished)
	}
	if !deadline.Equal(spec.wantDeadline) {
		t.Fatalf("deadline %s, want %s", deadline.Format(time.RFC3339Nano), spec.wantDeadline.Format(time.RFC3339Nano))
	}
	if got := sub.drain(); !sameStrings(got, spec.wantMsgs) {
		t.Fatalf("messages %q, want %q", got, spec.wantMsgs)
	}
	wantFirst := time.Time{}
	if spec.start == watchSettling {
		wantFirst = spec.deadline
	}
	if len(src.deadlines) < 1 || !src.deadlines[0].Equal(wantFirst) {
		t.Fatalf("first wait deadline %s, want %s", formatTimes(src.deadlines), wantFirst.Format(time.RFC3339Nano))
	}
	if spec.waitErr != nil {
		if len(src.deadlines) != 1 {
			t.Fatalf("wait error continued: %s", formatTimes(src.deadlines))
		}
		return
	}
	wantNext := time.Time{}
	if spec.wantState == watchSettling {
		wantNext = spec.wantDeadline
	}
	if len(src.deadlines) != 2 || !src.deadlines[1].Equal(wantNext) {
		t.Fatalf("next wait deadline %s, want %s", formatTimes(src.deadlines), wantNext.Format(time.RFC3339Nano))
	}
}

func runReopen(t *testing.T, openErr, stopDuring bool) {
	t.Helper()
	sub := newWatchSub()
	m := &pathMachine{
		subs: map[*watchSub]struct{}{sub: {}},
		stop: make(chan struct{}),
	}
	var stopOnce sync.Once
	stop := func() { stopOnce.Do(func() { close(m.stop) }) }
	t.Cleanup(stop)

	wantMsg := "error wait failed"
	if openErr {
		wantMsg = "error open failed"
	}
	var (
		opens int
		msgs  []string
		waits []time.Duration
	)
	entered := make(chan time.Duration, 1)
	m.after = func(d time.Duration) <-chan time.Time {
		msgs = append(msgs, sub.drain()...)
		waits = append(waits, d)
		if stopDuring {
			entered <- d
			return make(chan time.Time)
		}
		ch := make(chan time.Time, 1)
		ch <- time.Time{}
		return ch
	}
	m.openSource = func(string, <-chan struct{}) (pathSource, error) {
		opens++
		if opens > 1 {
			return nil, errWatchStopped
		}
		if openErr {
			return nil, errors.New("open failed")
		}
		return &scriptedSource{steps: []scriptedStep{{err: errMachineWait}}}, nil
	}

	finished := make(chan struct{})
	go func() {
		m.run()
		close(finished)
	}()
	if stopDuring {
		select {
		case d := <-entered:
			if d != machineReopenWait {
				t.Fatalf("reopen wait %s, want %s", d, machineReopenWait)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("run did not reach the reopen wait")
		}
		stop()
	}
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("run did not return")
	}
	if len(waits) != 1 || waits[0] != machineReopenWait {
		t.Fatalf("reopen waits %v, want [%s]", waits, machineReopenWait)
	}
	if !sameStrings(msgs, []string{wantMsg}) {
		t.Fatalf("messages %q, want %q", msgs, wantMsg)
	}
	wantOpens := 2
	if stopDuring {
		wantOpens = 1
	}
	if opens != wantOpens {
		t.Fatalf("opens %d, want %d", opens, wantOpens)
	}
}

type scriptedStep struct {
	note     pathNote
	timedOut bool
	err      error
}

type scriptedSource struct {
	steps     []scriptedStep
	n         int
	deadlines []time.Time
	stampVal  string
	stampOK   bool
	noteBack  pathNote
}

func (s *scriptedSource) close()             {}
func (s *scriptedSource) interrupt()         {}
func (s *scriptedSource) watchingFile() bool { return false }

func (s *scriptedSource) stamp() (string, bool) {
	return s.stampVal, s.stampOK
}

func (s *scriptedSource) reconcile() (pathNote, error) {
	return s.noteBack, nil
}

func (s *scriptedSource) wait(deadline time.Time) (pathNote, bool, error) {
	s.deadlines = append(s.deadlines, deadline)
	if s.n >= len(s.steps) {
		return pathNote{}, false, errWatchStopped
	}
	step := s.steps[s.n]
	s.n++
	return step.note, step.timedOut, step.err
}

func watchStateName(state watchState) string {
	switch state {
	case watchAbsent:
		return "Absent"
	case watchSettling:
		return "Settling"
	case watchPresent:
		return "Present"
	default:
		return "unknown"
	}
}

func sameStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func formatTimes(ts []time.Time) string {
	if len(ts) == 0 {
		return "[]"
	}
	out := "["
	for i, ts := range ts {
		if i > 0 {
			out += " "
		}
		if ts.IsZero() {
			out += "0"
			continue
		}
		out += ts.Format(time.RFC3339Nano)
	}
	return out + "]"
}
