// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package exttool

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The test binary stands in for a converter, on every platform.
const modeEnv = "VELLUM_EXTTOOL_TEST_MODE"

func TestMain(m *testing.M) {
	probe := len(os.Args) == 2 && os.Args[1] == "--version"
	switch os.Getenv(modeEnv) {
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

// A converter started with exec.Cmd's own Run, Output or CombinedOutput
// waits forever for a program the system holds at launch.
func TestConvertersRunThroughExttool(t *testing.T) {
	t.Parallel()
	for _, dir := range []string{"convert", "importer", "internal/pandoc"} {
		files, err := filepath.Glob(filepath.Join("..", "..", filepath.FromSlash(dir), "*.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("no Go files in %s (%v)", dir, err)
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			src, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			for _, pos := range unboundedRuns(t, file, src) {
				t.Errorf("%s: runs an external program without a limit; use exttool.Run", pos)
			}
		}
	}

	const bad = "package p\nfunc f() { cmd := exec.Command(\"prince\"); _ = cmd.Run() }\n"
	if len(unboundedRuns(t, "bad.go", []byte(bad))) != 1 {
		t.Error("negative control: a bare cmd.Run() is not reported")
	}
}

// unboundedRuns finds Run, Output and CombinedOutput calls without
// arguments; in these packages only exec.Cmd has them.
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
			case "Run", "Output", "CombinedOutput":
				found = append(found, fset.Position(call.Pos()))
			}
		}
		return true
	})
	return found
}
