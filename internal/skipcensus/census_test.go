// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package skipcensus

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

const skipProbe = `package skipprobe

import (
	"fmt"
	"testing"
)

func Test_pasteboard_named(t *testing.T) { t.Skip("mmdc missing") }
func TestNoReason(t *testing.T) { t.SkipNow() }

func TestWriteRoundTrip(t *testing.T) {
	t.Attr("` + ReasonAttribute + `", "pasteboard")
	t.Skip("pasteboard unavailable")
}

func TestOuter(t *testing.T) {
	t.Run("pasteboard_child", func(t *testing.T) { t.Skip("mmdc missing") })
	t.Run("reason_ok", TestWriteRoundTrip)
}

var active = make(chan struct{})
var logged = make(chan struct{})

func TestParallelSkip(t *testing.T) {
	t.Parallel()
	t.Log("started")
	close(active)
	<-logged
	t.SkipNow()
}

func TestParallelOutput(t *testing.T) {
	t.Parallel()
	<-active
	// Raw stdout can be attributed to whichever test was active.
	fmt.Println("    skip_test.go:1: pasteboard spectator output")
	close(logged)
}

func TestLoggedPasteboardThenSkip(t *testing.T) {
	t.Log("pasteboard diagnostic")
	t.SkipNow()
}

func TestPasses(t *testing.T) {}
`

func TestCheck_RealJSON(t *testing.T) {
	out := goTestProbe(t, "-json", ".")
	res, err := Check(strings.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	wantBad := map[BadSkip]bool{
		{"example.com/skipprobe", "Test_pasteboard_named"}:        true,
		{"example.com/skipprobe", "TestNoReason"}:                 true,
		{"example.com/skipprobe", "TestOuter/pasteboard_child"}:   true,
		{"example.com/skipprobe", "TestParallelSkip"}:             true,
		{"example.com/skipprobe", "TestLoggedPasteboardThenSkip"}: true,
	}
	gotBad := map[BadSkip]bool{}
	for _, b := range res.Bad {
		gotBad[b] = true
	}
	if res.Skipped != 7 || res.Exempt != 2 || !reflect.DeepEqual(gotBad, wantBad) {
		t.Fatalf("census = %+v, want 7 skips, 2 exemptions, and %v\n%s", res, wantBad, out)
	}
}

func TestCheck_MatchesPackageAndTest(t *testing.T) {
	out := goTestProbe(t, "-json", "-run", "^TestWriteRoundTrip$", "./...")
	res, err := Check(strings.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	want := Result{Skipped: 2, Exempt: 1, Bad: []BadSkip{{"example.com/skipprobe/other", "TestWriteRoundTrip"}}}
	if !reflect.DeepEqual(res, want) {
		t.Fatalf("census = %+v, want %+v\n%s", res, want, out)
	}
}

func TestCheck_InterleavedPackages(t *testing.T) {
	const log = `{"Action":"run","Package":"clipboard","Test":"TestRoundTrip"}
{"Action":"run","Package":"convert","Test":"TestRoundTrip"}
{"Action":"attr","Package":"clipboard","Test":"TestRoundTrip","Key":"` + ReasonAttribute + `","Value":"pasteboard"}
{"Action":"skip","Package":"convert","Test":"TestRoundTrip"}
{"Action":"skip","Package":"clipboard","Test":"TestRoundTrip"}
{"Action":"pass","Package":"clipboard"}
{"Action":"pass","Package":"convert"}`
	res, err := Check(strings.NewReader(log))
	if err != nil {
		t.Fatal(err)
	}
	want := Result{Skipped: 2, Exempt: 1, Bad: []BadSkip{{"convert", "TestRoundTrip"}}}
	if !reflect.DeepEqual(res, want) {
		t.Fatalf("census = %+v, want %+v", res, want)
	}
}

func TestCheck_DevSigningExemptionIsScoped(t *testing.T) {
	const test = "TestConsecutiveDevBuildsShareDesignatedRequirement/signed"
	const log = `{"Action":"attr","Package":"github.com/marcelocantos/vellum/scripts","Test":"` + test + `","Key":"` + ReasonAttribute + `","Value":"` + DevSigningIdentityUnavailable + `"}
{"Action":"attr","Package":"other","Test":"` + test + `","Key":"` + ReasonAttribute + `","Value":"` + DevSigningIdentityUnavailable + `"}
{"Action":"skip","Package":"github.com/marcelocantos/vellum/scripts","Test":"` + test + `"}
{"Action":"skip","Package":"other","Test":"` + test + `"}
{"Action":"pass","Package":"github.com/marcelocantos/vellum/scripts"}
{"Action":"pass","Package":"other"}`
	res, err := Check(strings.NewReader(log))
	if err != nil {
		t.Fatal(err)
	}
	want := Result{Skipped: 2, DevSigningExempt: 1, Bad: []BadSkip{{"other", test}}}
	if !reflect.DeepEqual(res, want) {
		t.Fatalf("census = %+v, want %+v", res, want)
	}
}

func TestCheck_RejectsVerboseLog(t *testing.T) {
	out := goTestProbe(t, "-v", "-run", "^Test_pasteboard_named$", ".")
	if _, err := Check(strings.NewReader(out)); err == nil {
		t.Fatalf("census accepted verbose text as JSON:\n%s", out)
	}
}

func TestCommand_ExitMatchesReasons(t *testing.T) {
	bad := goTestProbe(t, "-json", "-run", "^Test_pasteboard_named$", ".")
	if out, err := runCommand(t, bad); err == nil || !strings.Contains(out, "example.com/skipprobe Test_pasteboard_named") {
		t.Fatalf("command did not reject the skip by name: %v\n%s", err, out)
	}
	for _, name := range []string{"TestWriteRoundTrip", "TestPasses"} {
		good := goTestProbe(t, "-json", "-run", "^"+name+"$", ".")
		if out, err := runCommand(t, good); err != nil {
			t.Fatalf("command rejected %s: %v\n%s", name, err, out)
		}
	}
}

func goTestProbe(t *testing.T, args ...string) string {
	t.Helper()
	dir := t.TempDir()
	for path, content := range map[string]string{
		"go.mod":             "module example.com/skipprobe\n\ngo 1.26\n",
		"skip_test.go":       skipProbe,
		"other/skip_test.go": "package other\nimport \"testing\"\nfunc TestWriteRoundTrip(t *testing.T) { t.Skip(\"mmdc missing\") }\n",
		"empty/empty.go":     "package empty\n",
	} {
		file := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("go", append([]string{"test", "-count=1", "-parallel=2"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go test: %v\n%s", err, out)
	}
	return string(out)
}

func runCommand(t *testing.T, log string) (string, error) {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("no caller")
	}
	cmd := exec.Command("go", "run", "./internal/skipcensus/cmd")
	cmd.Dir = filepath.Join(filepath.Dir(file), "..", "..")
	cmd.Stdin = strings.NewReader(log)
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=")
	out, err := cmd.CombinedOutput()
	return string(out), err
}
