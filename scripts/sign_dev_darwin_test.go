// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

//go:build darwin

package scripts

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/marcelocantos/vellum/internal/skipcensus"
)

// TestConsecutiveDevBuildsShareDesignatedRequirement compares the macOS
// designated requirements of two distinct Go builds. The test inspects
// signatures without executing the binaries or exercising privacy grants.
func TestConsecutiveDevBuildsShareDesignatedRequirement(t *testing.T) {
	first := buildProbe(t, "rebuild-1")
	second := buildProbe(t, "rebuild-2")

	t.Run("adhoc", func(t *testing.T) {
		adhocFirst := designatedRequirement(t, first)
		adhocSecond := designatedRequirement(t, second)
		if adhocFirst == adhocSecond {
			t.Fatalf("ad-hoc designated requirements matched (%s); a rebuild must change the cdhash", adhocFirst)
		}
		for _, req := range []string{adhocFirst, adhocSecond} {
			if !strings.HasPrefix(req, `designated => cdhash H"`) || strings.Count(req, `"`) != 2 || !strings.HasSuffix(req, `"`) {
				t.Fatalf("ad-hoc requirement %q should contain only the cdhash", req)
			}
		}
	})

	t.Run("signed", func(t *testing.T) {
		identity := os.Getenv("VELLUM_DEV_SIGN_IDENTITY")
		cmd := exec.Command(filepath.Join(repoRoot(t), "scripts", "sign-dev-binary.sh"), first)
		out, err := cmd.CombinedOutput()
		const identityUnavailable = 77
		if exit, ok := err.(*exec.ExitError); ok && exit.ExitCode() == identityUnavailable {
			t.Attr(skipcensus.ReasonAttribute, skipcensus.DevSigningIdentityUnavailable)
			t.Skip(strings.TrimSpace(string(out)))
		}
		if err != nil {
			t.Fatalf("sign-dev-binary.sh: %v\n%s", err, out)
		}
		teamStart := strings.LastIndex(identity, " (")
		if teamStart < 0 || !strings.HasSuffix(identity, ")") || teamStart+2 == len(identity)-1 {
			t.Fatalf("could not read the team from the configured Developer ID name %q", identity)
		}
		team := identity[teamStart+2 : len(identity)-1]

		cmd = exec.Command(cmd.Path, second)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("sign-dev-binary.sh: %v\n%s", err, out)
		}
		signedFirst := designatedRequirement(t, first)
		signedSecond := designatedRequirement(t, second)
		if hash := codeDirectoryHash(t, first); hash == codeDirectoryHash(t, second) {
			t.Fatalf("signed builds share cdhash %s; the check did not cover two different binaries", hash)
		}
		if signedFirst != signedSecond {
			t.Fatalf("designated requirements differ after signing:\n%s\n%s", signedFirst, signedSecond)
		}
		if strings.Contains(signedFirst, "cdhash") {
			t.Fatalf("signed requirement still keys on cdhash: %s", signedFirst)
		}
		if !strings.Contains(signedFirst, `identifier "com.marcelocantos.vellum.dev"`) {
			t.Fatalf("signed requirement missing the dev identifier: %s", signedFirst)
		}
		if !strings.Contains(signedFirst, "certificate leaf[subject.OU] = "+team) {
			t.Fatalf("signed requirement missing the team: %s", signedFirst)
		}
	})
}

func TestDevViewerStartsWithoutSigningIdentity(t *testing.T) {
	dir := launcherTree(t)
	cmd := exec.Command(filepath.Join(dir, "launchd", "run-view.sh"))
	cmd.Env = append(os.Environ(), "VELLUM_DEV_SIGN_IDENTITY=")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "VELLUM_DEV_SIGN_IDENTITY is unset") ||
		!strings.Contains(string(out), "vellum probe: serve-view") {
		t.Fatalf("expected the launcher to log and start the viewer without signing: %v\n%s", err, out)
	}
}

// The stub tools are shell scripts, and starting one can take seconds on a
// machine under load. The signing timeout must outlast that start, or the
// launcher kills the stub before it records its pid and the test sees a
// missing file instead of a hang. Every other wait is on a condition with
// a ceiling far above an idle run.
const (
	signTimeoutSeconds = "5"
	launcherBound      = 90 * time.Second
	processExitCeiling = 30 * time.Second
)

// TestDevViewerStartsWhenCodesignStalls substitutes codesign and security
// so the real tools never run. A hang and a denial must both leave the
// built binary untouched and let run-view.sh reach serve-view inside the
// timeout, which is the LaunchAgent case: nobody is present to answer a
// keychain dialog.
func TestDevViewerStartsWhenCodesignStalls(t *testing.T) {
	const identity = "Developer ID Application: Test (TESTTEAM)"
	security := "#!/bin/sh\nprintf '%s\\n' '  1) AABBCCDD \"Developer ID Application: Test (TESTTEAM)\"'\n"

	t.Run("hangs", func(t *testing.T) {
		dir := launcherTree(t)
		before := readFile(t, filepath.Join(dir, "vellum"))
		codesign := writeLauncherTool(t, dir, "codesign-hang", `#!/bin/sh
for last do :; done
for arg in "$@"; do
  if [ "$arg" = "--sign" ]; then
    printf 'partial signature\n' >"$last"
    exec 3>"$(dirname "$0")/signer.pid"
    printf '%s\n' "$$" >&3
    sleep 60 &
    printf '%s\n' "$!" >&3
    wait
  fi
done
echo "not signed" >&2
exit 1
`)
		sec := writeLauncherTool(t, dir, "security-ok", security)
		out, elapsed := runLauncher(t, dir, []string{
			"VELLUM_DEV_SIGN_IDENTITY=" + identity,
			"VELLUM_DEV_SIGN_TIMEOUT=" + signTimeoutSeconds,
			"VELLUM_CODESIGN=" + codesign,
			"VELLUM_SECURITY=" + sec,
		}, launcherBound)
		if !strings.Contains(out, "keychain access may be waiting") || !strings.Contains(out, "running") {
			t.Fatalf("expected a one-line keychain-wait warning:\n%s", out)
		}
		if strings.Count(out, "run-view:") != 1 {
			t.Fatalf("expected one run-view warning:\n%s", out)
		}
		if got := readFile(t, filepath.Join(dir, "vellum")); got != before {
			t.Fatalf("hung codesign changed the binary")
		}
		if leftovers, err := filepath.Glob(filepath.Join(dir, "vellum.signing.*")); err != nil || len(leftovers) != 0 {
			t.Fatalf("signing copy cleanup: files=%v, error=%v", leftovers, err)
		}
		pids := strings.Fields(readFile(t, filepath.Join(dir, "signer.pid")))
		if len(pids) != 2 {
			t.Fatalf("expected two PIDs for the signer and its child, got %v", pids)
		}
		for _, value := range pids {
			pid, err := strconv.Atoi(value)
			if err != nil || pid <= 1 {
				t.Fatalf("invalid PID %q", value)
			}
			deadline := time.Now().Add(processExitCeiling)
			for err = syscall.Kill(pid, 0); err == nil && time.Now().Before(deadline); err = syscall.Kill(pid, 0) {
				time.Sleep(10 * time.Millisecond)
			}
			if err != syscall.ESRCH {
				t.Errorf("signing process %d survived timeout (kill probe: %v)", pid, err)
			}
		}
		t.Logf("launcher finished in %s", elapsed)
	})

	t.Run("denied", func(t *testing.T) {
		dir := launcherTree(t)
		before := readFile(t, filepath.Join(dir, "vellum"))
		codesign := writeLauncherTool(t, dir, "codesign-deny", `#!/bin/sh
for arg in "$@"; do
  if [ "$arg" = "--sign" ]; then
    echo "errSecInteractionNotAllowed: user interaction is not allowed" >&2
    exit 1
  fi
done
echo "not signed" >&2
exit 1
`)
		sec := writeLauncherTool(t, dir, "security-ok", security)
		out, _ := runLauncher(t, dir, []string{
			"VELLUM_DEV_SIGN_IDENTITY=" + identity,
			"VELLUM_DEV_SIGN_TIMEOUT=" + signTimeoutSeconds,
			"VELLUM_CODESIGN=" + codesign,
			"VELLUM_SECURITY=" + sec,
		}, launcherBound)
		if !strings.Contains(out, "user interaction is not allowed") || !strings.Contains(out, "running as built") {
			t.Fatalf("expected a one-line denial warning:\n%s", out)
		}
		if got := readFile(t, filepath.Join(dir, "vellum")); got != before {
			t.Fatalf("denied codesign changed the binary")
		}
	})

	t.Run("signs", func(t *testing.T) {
		dir := launcherTree(t)
		codesign := writeLauncherTool(t, dir, "codesign-ok", `#!/bin/sh
for arg in "$@"; do
  if [ "$arg" = "--sign" ]; then
    last=
    for a in "$@"; do last=$a; done
    printf '\n# signed\n' >>"$last"
    exit 0
  fi
done
echo "not signed" >&2
exit 1
`)
		sec := writeLauncherTool(t, dir, "security-ok", security)
		out, _ := runLauncher(t, dir, []string{
			"VELLUM_DEV_SIGN_IDENTITY=" + identity,
			"VELLUM_DEV_SIGN_TIMEOUT=" + signTimeoutSeconds,
			"VELLUM_CODESIGN=" + codesign,
			"VELLUM_SECURITY=" + sec,
		}, launcherBound)
		if !strings.Contains(out, "signed") || !strings.Contains(out, "com.marcelocantos.vellum.dev") {
			t.Fatalf("expected the launcher to record a dev signature:\n%s", out)
		}
		if !strings.Contains(readFile(t, filepath.Join(dir, "vellum")), "# signed") {
			t.Fatal("successful codesign did not replace the binary")
		}
	})
}

func launcherTree(t *testing.T) string {
	t.Helper()
	root := repoRoot(t)
	dir := t.TempDir()
	for _, name := range []string{"launchd", "scripts"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{
		"launchd/run-view.sh",
		"scripts/sign-dev-binary.sh",
		"scripts/release-signing.sh",
	} {
		src, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), src, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	probe := "#!/bin/sh\nprintf 'vellum probe: %s\\n' \"$*\"\n"
	if err := os.WriteFile(filepath.Join(dir, "vellum"), []byte(probe), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func writeLauncherTool(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func runLauncher(t *testing.T, dir string, extra []string, bound time.Duration) (string, time.Duration) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), bound)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(dir, "launchd", "run-view.sh"))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if err == syscall.ESRCH {
			return nil
		}
		return err
	}
	cmd.Env = append(os.Environ(), extra...)
	start := time.Now()
	out, err := cmd.CombinedOutput()
	elapsed := time.Since(start)
	if ctx.Err() != nil {
		t.Fatalf("launcher did not finish within %s (ran %s): %v\n%s", bound, elapsed, err, out)
	}
	if err != nil {
		t.Fatalf("launcher: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "vellum probe: serve-view") {
		t.Fatalf("viewer did not start:\n%s", out)
	}
	return string(out), elapsed
}

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("no caller")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), ".."))
}

func buildProbe(t *testing.T, stamp string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/t86probe\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := fmt.Sprintf("package main\n\nfunc main() { println(%q) }\n", stamp)
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "probe")
	cmd := exec.Command("go", "build", "-o", bin, ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOWORK=off", "GOFLAGS=", "GOOS=darwin", "GOARCH="+runtime.GOARCH)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	// The Go linker leaves Intel binaries unsigned. Apply an ad-hoc
	// signature there to exercise the same requirement comparison.
	if runtime.GOARCH != "arm64" {
		if out, err := exec.Command("codesign", "--sign", "-", bin).CombinedOutput(); err != nil {
			t.Fatalf("sign ad hoc: %v\n%s", err, out)
		}
	}
	return bin
}

func designatedRequirement(t *testing.T, bin string) string {
	t.Helper()
	out, err := exec.Command("codesign", "-d", "-r-", bin).CombinedOutput()
	if err != nil {
		t.Fatalf("codesign -d -r- %s: %v\n%s", bin, err, out)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if i := strings.Index(line, "designated =>"); i >= 0 {
			return strings.TrimSpace(line[i:])
		}
	}
	t.Fatalf("codesign -d -r- printed no designated requirement:\n%s", out)
	return ""
}

func codeDirectoryHash(t *testing.T, bin string) string {
	t.Helper()
	out, err := exec.Command("codesign", "-dvvv", bin).CombinedOutput()
	if err != nil {
		t.Fatalf("codesign -dvvv %s: %v\n%s", bin, err, out)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if hash, ok := strings.CutPrefix(line, "CDHash="); ok {
			return hash
		}
	}
	t.Fatalf("codesign -dvvv printed no CDHash:\n%s", out)
	return ""
}
