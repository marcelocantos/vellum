// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package hygieneclaim

import (
	"fmt"
	"go/build/constraint"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Journeys the Makefile runs with node, whose scripts can exit non-zero.
// cv gate used to depend on fmt, vet, test, skip-census, cli-contract and
// windows only, so dropping one of these targets, or ending its recipe
// in `|| true`, left the gate green.
type failingJourney struct {
	target string
	script string
	recipe []string
}

func TestGate_RejectsJourneyLeftOutOrSwallowed(t *testing.T) {
	cv := mustRead(t, "cvfile")
	mk := mustRead(t, "Makefile")
	read := readFile
	if err := journeysInGate(cv, mk, read); err != nil {
		t.Fatal(err)
	}
	names := journeyNames(t, mk, read)

	leftOut, err := withoutMakeGoal(cv, names[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := journeysInGate(leftOut, mk, read); err == nil {
		t.Fatalf("negative control: leaving %s out of the gate still counts", names[0])
	}

	swallowed, err := withSwallowedGoal(cv, names[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := journeysInGate(swallowed, mk, read); err == nil {
		t.Fatalf("negative control: %s || true still counts as a gate failure", names[0])
	}

	ignored := strings.Replace(cv, "$runner make "+names[0], "set +e\n    $runner make "+names[0], 1)
	if ignored == cv {
		t.Fatalf("negative control setup: cvfile has no make %s line", names[0])
	}
	if err := journeysInGate(ignored, mk, read); err == nil {
		t.Fatalf("negative control: an ignored exit from %s still counts", names[0])
	}

	mkSwallow, err := withSwallowedRecipe(mk, names[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := journeysInGate(cv, mkSwallow, read); err == nil {
		t.Fatalf("negative control: a swallowed %s recipe still counts", names[0])
	}

	for _, suffix := range []string{"; true", " | cat"} {
		const recipe = "node scripts/viewer-chrome-journey.cjs"
		modified := strings.Replace(mk, recipe, recipe+suffix, 1)
		if modified == mk {
			t.Fatal("negative control setup: missing test-chrome recipe")
		}
		if err := journeysInGate(cv, modified, read); err == nil {
			t.Fatalf("negative control: test-chrome Make recipe with %q still counts", suffix)
		}
	}
	const goal = "$runner make test-chrome"
	piped := strings.Replace(cv, goal, goal+" | cat", 1)
	if piped == cv {
		t.Fatal("negative control setup: missing test-chrome invocation in cvfile")
	}
	if err := journeysInGate(piped, mk, read); err == nil {
		t.Fatal("negative control: piping test-chrome in cvfile still counts")
	}

	readExit0 := func(path string) (string, error) {
		body, err := read(path)
		if err != nil {
			return "", err
		}
		if strings.HasSuffix(path, "served-folder-list-check.sh") {
			next := strings.Replace(body, `exit "$status"`, "exit 0", 1)
			if next == body {
				return "", fmt.Errorf("wrapper has no exit \"$status\"")
			}
			return next, nil
		}
		return body, nil
	}
	if err := journeysInGate(cv, mk, readExit0); err == nil {
		t.Fatal("negative control: a journey wrapper that exits 0 still counts")
	}
}

// Refusal tests named by docs/audits/test-honesty-2026-11-28.md:146, plus
// every other TestServed_ and TestRevealAndWatch_ in the viewer package.
// The Windows script runs `go test ./...` and then only inspects tests
// that printed --- SKIP. A -run/-skip that never starts these tests, or
// an allowed_skips entry for one of them, produced no skip line and the
// gate stayed green. A //go:build !windows on the file compiled them out
// the same way: they never started, so the census could not see them.
var requiredRefusalTests = []string{
	"TestServed_EveryRouteRefusesPathsOutsideItsRoots",
	"TestServed_GrantsComeOnlyFromTheUser",
	"TestServed_GrantSurvivesRestart",
	"TestHome_ListsOnlyServedDocuments",
}

func TestWindowsGate_RejectsFilteredOrSkippedRefusalTests(t *testing.T) {
	script := mustRead(t, "scripts/windows-gate.sh")
	sources := viewerTestSources(t)
	if err := refusalTestsReachWindowsGate(script, sources); err != nil {
		t.Fatal(err)
	}

	skipped := strings.Replace(script, "go test ", "go test -skip TestServed_ ", 1)
	if skipped == script {
		t.Fatal("negative control setup: windows gate has no go test")
	}
	if err := refusalTestsReachWindowsGate(skipped, sources); err == nil {
		t.Fatal("negative control: -skip TestServed_ still counts as running the refusal tests")
	}
	filtered := strings.Replace(script, "go test ", "go test -run ^TestRender ", 1)
	if err := refusalTestsReachWindowsGate(filtered, sources); err == nil {
		t.Fatal("negative control: -run ^TestRender still counts as running the refusal tests")
	}

	allowed, err := withExtraAllowedSkip(script, requiredRefusalTests[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := refusalTestsReachWindowsGate(allowed, sources); err == nil {
		t.Fatal("negative control: allowed_skips still counts when it names a refusal test")
	}

	tagged := maps.Clone(sources)
	var taggedOne bool
	for path, src := range tagged {
		if strings.Contains(src, "func "+requiredRefusalTests[0]+"(") {
			tagged[path] = "//go:build !windows\n" + src
			taggedOne = true
		}
	}
	if !taggedOne {
		t.Fatalf("negative control setup: %s is not in a viewer test file", requiredRefusalTests[0])
	}
	if err := refusalTestsReachWindowsGate(script, tagged); err == nil {
		t.Fatal("negative control: //go:build !windows still counts as the Windows gate running the test")
	}
}

func journeyNames(t *testing.T, makefile string, read func(string) (string, error)) []string {
	t.Helper()
	js, err := failingJourneys(makefile, read)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(js))
	for i, j := range js {
		names[i] = j.target
	}
	return names
}

func journeysInGate(cv, makefile string, read func(string) (string, error)) error {
	js, err := failingJourneys(makefile, read)
	if err != nil {
		return err
	}
	if len(js) == 0 {
		return fmt.Errorf("no browser journey that can fail was found; the check would pass vacuously")
	}
	tasks, err := parseCVTasks(cv)
	if err != nil {
		return err
	}
	vars := makefileVars(makefile)
	for _, j := range js {
		if err := journeyRecipeHonest(j, vars, read); err != nil {
			return err
		}
		ran, swallowed, ignored, err := gateRunsJourney(tasks, j.target)
		if err != nil {
			return err
		}
		if ran {
			continue
		}
		if swallowed {
			return fmt.Errorf("journey %s failure is swallowed", j.target)
		}
		if ignored {
			return fmt.Errorf("journey %s exit status is ignored", j.target)
		}
		return fmt.Errorf("journey %s is left out of the gate", j.target)
	}
	return nil
}

func journeyRecipeHonest(j failingJourney, vars map[string]string, read func(string) (string, error)) error {
	sawScript := false
	for _, line := range j.recipe {
		expanded := expandMakeVars(line, vars)
		if !strings.Contains(expanded, j.script) {
			continue
		}
		sawScript = true
		if lineSwallowsMake(expanded) {
			return fmt.Errorf("journey %s failure is swallowed in the Makefile: %s", j.target, strings.TrimSpace(line))
		}
		if !strings.Contains(expanded, "served-folder-list-check.sh") {
			continue
		}
		body, err := read("scripts/served-folder-list-check.sh")
		if err != nil {
			return err
		}
		if err := wrapperPropagates(body); err != nil {
			return fmt.Errorf("journey %s: %w", j.target, err)
		}
	}
	if !sawScript {
		return fmt.Errorf("journey %s recipe no longer runs %s", j.target, j.script)
	}
	return nil
}

func wrapperPropagates(body string) error {
	if statusSwallowed(body) {
		return fmt.Errorf("served-folder-list-check.sh swallows the command")
	}
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), `"$@"`) && hasPipeline(line) {
			return fmt.Errorf("served-folder-list-check.sh pipes the command")
		}
	}
	if !strings.Contains(body, "status=$?") {
		return fmt.Errorf("served-folder-list-check.sh does not record the command status")
	}
	if !regexp.MustCompile(`exit\s+"\$status"`).MatchString(body) && !regexp.MustCompile(`exit\s+\$status\b`).MatchString(body) {
		return fmt.Errorf("served-folder-list-check.sh does not exit with the command's status")
	}
	return nil
}

func failingJourneys(makefile string, read func(string) (string, error)) ([]failingJourney, error) {
	var out []failingJourney
	for _, tgt := range makefileTargets(makefile) {
		script := ""
		for _, line := range tgt.recipe {
			m := nodeScript.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			script = m[1]
			break
		}
		if script == "" {
			continue
		}
		body, err := read(script)
		if err != nil {
			return nil, fmt.Errorf("journey %s script: %w", tgt.name, err)
		}
		if !scriptCanFail(body) {
			continue
		}
		out = append(out, failingJourney{target: tgt.name, script: script, recipe: tgt.recipe})
	}
	return out, nil
}

var nodeScript = regexp.MustCompile(`\bnode\s+(\S+\.cjs)\b`)

func scriptCanFail(src string) bool {
	if regexp.MustCompile(`process\.exitCode\s*=\s*1\b`).MatchString(src) {
		return true
	}
	if regexp.MustCompile(`process\.exit\(\s*1\s*\)`).MatchString(src) {
		return true
	}
	return regexp.MustCompile(`\bthrow\b`).MatchString(src)
}

type makeTarget struct {
	name   string
	recipe []string
}

func makefileTargets(makefile string) []makeTarget {
	var targets []makeTarget
	var cur *makeTarget
	finish := func() {
		if cur != nil {
			targets = append(targets, *cur)
			cur = nil
		}
	}
	for _, line := range strings.Split(makefile, "\n") {
		if name, ok := makefileTargetName(line); ok {
			finish()
			cur = &makeTarget{name: name}
			continue
		}
		if cur != nil && (strings.HasPrefix(line, "\t") || (len(line) > 0 && line[0] == ' ' && strings.TrimSpace(line) != "")) {
			cur.recipe = append(cur.recipe, strings.TrimRight(line, "\r"))
			continue
		}
		if strings.TrimSpace(line) == "" {
			continue
		}
		finish()
	}
	finish()
	return targets
}

func makefileTargetName(line string) (string, bool) {
	if line == "" || line[0] == '\t' || line[0] == ' ' || line[0] == '#' {
		return "", false
	}
	name, rest, ok := strings.Cut(line, ":")
	if !ok || strings.HasPrefix(rest, "=") {
		return "", false
	}
	name = strings.TrimSpace(name)
	if !regexp.MustCompile(`^[A-Za-z0-9_-]+$`).MatchString(name) || strings.HasPrefix(name, ".") {
		return "", false
	}
	return name, true
}

func makefileVars(makefile string) map[string]string {
	vars := map[string]string{}
	re := regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(.*)$`)
	for _, line := range strings.Split(makefile, "\n") {
		m := re.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		vars[m[1]] = strings.TrimSpace(m[2])
	}
	return vars
}

func expandMakeVars(line string, vars map[string]string) string {
	return regexp.MustCompile(`\$\(([A-Za-z_][A-Za-z0-9_]*)\)`).ReplaceAllStringFunc(line, func(m string) string {
		name := m[2 : len(m)-1]
		if v, ok := vars[name]; ok {
			return v
		}
		return m
	})
}

type cvTask struct {
	name  string
	deps  []string
	lines []string
}

func parseCVTasks(cv string) (map[string]cvTask, error) {
	tasks := map[string]cvTask{}
	var cur *cvTask
	finish := func() {
		if cur == nil {
			return
		}
		if _, ok := tasks[cur.name]; ok {
			cur = nil
			return
		}
		tasks[cur.name] = *cur
		cur = nil
	}
	for _, line := range strings.Split(cv, "\n") {
		if strings.HasPrefix(line, "!") {
			finish()
			body := strings.TrimPrefix(line, "!")
			name, deps, _ := strings.Cut(body, ":")
			name = strings.TrimSpace(name)
			if name == "" {
				return nil, fmt.Errorf("cvfile has an empty task name")
			}
			cur = &cvTask{name: name, deps: strings.Fields(deps)}
			continue
		}
		if cur == nil {
			continue
		}
		if strings.TrimSpace(line) == "" {
			continue
		}
		if line[0] == ' ' || line[0] == '\t' {
			cur.lines = append(cur.lines, strings.TrimRight(line, "\r"))
			continue
		}
		finish()
	}
	finish()
	if _, ok := tasks["gate"]; !ok {
		return nil, fmt.Errorf("cvfile has no !gate task")
	}
	return tasks, nil
}

func gateRunsJourney(tasks map[string]cvTask, journey string) (ran, swallowed, ignored bool, err error) {
	seen := map[string]bool{}
	var walk func(string) error
	walk = func(name string) error {
		if seen[name] {
			return nil
		}
		seen[name] = true
		task, ok := tasks[name]
		if !ok {
			return fmt.Errorf("cvfile gate depends on %s, which is not a task", name)
		}
		for _, dep := range task.deps {
			if _, ok := tasks[dep]; !ok {
				continue // file prerequisite, such as $binary
			}
			if err := walk(dep); err != nil {
				return err
			}
		}
		exitOn := true // a cv recipe is one shell started with set -e
		for _, line := range task.lines {
			if regexp.MustCompile(`(^|[;&])\s*set\s+\+e\b`).MatchString(line) {
				exitOn = false
			}
			if regexp.MustCompile(`(^|[;&])\s*set\s+-[A-Za-z]*e`).MatchString(line) {
				exitOn = true
			}
			if !slices.Contains(makeGoals(line), journey) {
				continue
			}
			switch {
			case lineSwallowsCV(line):
				swallowed = true
			case !exitOn:
				ignored = true
			default:
				ran = true
			}
		}
		return nil
	}
	if err := walk("gate"); err != nil {
		return false, false, false, err
	}
	return ran, swallowed, ignored, nil
}

func makeGoals(line string) []string {
	line = strings.NewReplacer("'", " ", "\"", " ", "`", " ", "&&", " ", ";", " ").Replace(line)
	fields := strings.Fields(line)
	var goals []string
	seenMake := false
	for _, f := range fields {
		if f == "make" || strings.HasSuffix(f, "/make") {
			seenMake = true
			continue
		}
		if !seenMake || strings.HasPrefix(f, "-") || strings.Contains(f, "=") || f == "||" || f == "true" {
			continue
		}
		goals = append(goals, f)
	}
	return goals
}

func lineSwallowsCV(line string) bool {
	s := strings.TrimSpace(line)
	for strings.HasPrefix(s, "@") {
		s = strings.TrimSpace(strings.TrimPrefix(s, "@"))
	}
	if strings.HasPrefix(s, "-") {
		return true
	}
	return statusSwallowed(s) || hasPipeline(s)
}

func lineSwallowsMake(line string) bool {
	s := strings.TrimSpace(line)
	if strings.HasPrefix(s, "-") || strings.Contains(s, "set +e") || statusSwallowed(s) || hasPipeline(s) {
		return true
	}
	if i := strings.Index(s, ".cjs"); i >= 0 && strings.Contains(s[i:], ";") {
		return true
	}
	return false
}

func statusSwallowed(s string) bool {
	return regexp.MustCompile(`\|\|\s*(?:true|:|exit\s+0)\b`).MatchString(s)
}

// Each journey recipe must call the next command directly. A pipeline under
// the default recipe shell can return the consumer's status after a failure.
func hasPipeline(s string) bool {
	return strings.Contains(strings.ReplaceAll(s, "||", ""), "|")
}

func withoutMakeGoal(cv, goal string) (string, error) {
	var b strings.Builder
	removed := 0
	for _, line := range strings.Split(cv, "\n") {
		if slices.Contains(makeGoals(line), goal) {
			removed++
			continue
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	if removed == 0 {
		return "", fmt.Errorf("negative control setup: %s is not a make goal in cvfile", goal)
	}
	return b.String(), nil
}

func withSwallowedGoal(cv, goal string) (string, error) {
	var b strings.Builder
	n := 0
	for _, line := range strings.Split(cv, "\n") {
		if n == 0 && slices.Contains(makeGoals(line), goal) {
			line += " || true"
			n++
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	if n == 0 {
		return "", fmt.Errorf("negative control setup: %s is not a make goal in cvfile", goal)
	}
	return b.String(), nil
}

func withSwallowedRecipe(makefile, target string) (string, error) {
	var b strings.Builder
	in := false
	n := 0
	for _, line := range strings.Split(makefile, "\n") {
		if name, ok := makefileTargetName(line); ok {
			in = name == target
		} else if in && strings.Contains(line, ".cjs") && n == 0 {
			line += " || true"
			n++
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	if n == 0 {
		return "", fmt.Errorf("negative control setup: %s has no .cjs recipe line", target)
	}
	return b.String(), nil
}

func refusalTestsReachWindowsGate(script string, sources map[string]string) error {
	tests, err := refusalTests(sources)
	if err != nil {
		return err
	}
	for _, name := range requiredRefusalTests {
		info, ok := tests[name]
		if !ok {
			return fmt.Errorf("windows gate cannot run %s: the test is not in the tree", name)
		}
		if !info.onWindows {
			return fmt.Errorf("windows gate cannot run %s: %s excludes windows (%s)", name, info.file, info.constraint)
		}
	}
	for name, info := range tests {
		if !info.onWindows {
			return fmt.Errorf("windows gate cannot run %s: %s excludes windows (%s)", name, info.file, info.constraint)
		}
	}
	args, line, err := goTestInvocation(script)
	if err != nil {
		return err
	}
	if statusSwallowed(line) {
		return fmt.Errorf("windows gate swallows the go test exit")
	}
	if !coversViewer(testPackages(args)) {
		return fmt.Errorf("windows gate go test packages %q do not include ./viewer", testPackages(args))
	}
	if runs := flagValues(args, "-run"); len(runs) > 0 {
		pattern := runs[len(runs)-1]
		re, err := regexp.Compile(pattern)
		if err != nil {
			return fmt.Errorf("windows gate -run %q: %w", pattern, err)
		}
		for name := range tests {
			if !re.MatchString(name) {
				return fmt.Errorf("windows gate filters out %s (-run %s)", name, pattern)
			}
		}
	}
	if skips := flagValues(args, "-skip"); len(skips) > 0 {
		pattern := skips[len(skips)-1]
		re, err := regexp.Compile(pattern)
		if err != nil {
			return fmt.Errorf("windows gate -skip %q: %w", pattern, err)
		}
		for name := range tests {
			if re.MatchString(name) {
				return fmt.Errorf("windows gate filters out %s (-skip %s)", name, pattern)
			}
		}
	}
	allowed, err := allowedSkipNames(script)
	if err != nil {
		return err
	}
	for _, name := range allowed {
		if _, ok := tests[name]; ok {
			return fmt.Errorf("windows gate allows %s to skip", name)
		}
	}
	return nil
}

type refusalTest struct {
	file       string
	onWindows  bool
	constraint string
}

var refusalFunc = regexp.MustCompile(`(?m)^func (Test(?:Served_[A-Za-z0-9_]+|Home_ListsOnlyServed[A-Za-z0-9_]*|RevealAndWatch_[A-Za-z0-9_]+))\(`)

func refusalTests(sources map[string]string) (map[string]refusalTest, error) {
	out := map[string]refusalTest{}
	for path, src := range sources {
		on, expr, err := buildsOnWindows(src)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		for _, m := range refusalFunc.FindAllStringSubmatch(src, -1) {
			name := m[1]
			if prev, ok := out[name]; ok {
				return nil, fmt.Errorf("%s declared in %s and %s", name, prev.file, path)
			}
			out[name] = refusalTest{file: path, onWindows: on, constraint: expr}
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no served-root refusal tests found; the check would pass vacuously")
	}
	return out, nil
}

func buildsOnWindows(src string) (bool, string, error) {
	var line string
	for _, raw := range strings.Split(src, "\n") {
		trim := strings.TrimSpace(raw)
		if strings.HasPrefix(trim, "package ") {
			break
		}
		if constraint.IsGoBuild(trim) {
			line = trim
		}
	}
	if line == "" {
		return true, "", nil
	}
	parsed, err := constraint.Parse(line)
	if err != nil {
		return false, line, err
	}
	ok := parsed.Eval(func(tag string) bool {
		return tag == "windows" || strings.HasPrefix(tag, "go1.")
	})
	return ok, line, nil
}

func viewerTestSources(t *testing.T) map[string]string {
	t.Helper()
	matches, err := filepath.Glob("viewer/*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) == 0 {
		t.Fatal("no viewer tests")
	}
	out := make(map[string]string, len(matches))
	for _, path := range matches {
		out[path] = mustRead(t, path)
	}
	return out
}

func goTestInvocation(script string) (args []string, line string, err error) {
	const key = "go test "
	i := strings.Index(script, key)
	if i < 0 {
		return nil, "", fmt.Errorf("windows gate has no go test")
	}
	if strings.Contains(script[i+len(key):], key) {
		return nil, "", fmt.Errorf("windows gate has more than one go test")
	}
	rest := script[i:]
	if nl := strings.IndexAny(rest, "\n\r"); nl >= 0 {
		line = rest[:nl]
	} else {
		line = rest
	}
	seg := line[len(key):]
	if cut := strings.IndexAny(seg, "|;"); cut >= 0 {
		seg = seg[:cut]
	}
	seg = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(seg), "2>&1"))
	return strings.Fields(seg), line, nil
}

func testPackages(args []string) []string {
	takesValue := map[string]bool{
		"-run": true, "-skip": true, "-count": true, "-timeout": true,
		"-parallel": true, "-cpu": true, "-bench": true, "-benchtime": true,
		"-coverprofile": true, "-memprofile": true, "-cpuprofile": true,
		"-blockprofile": true, "-mutexprofile": true, "-outputdir": true,
		"-testlogfile": true, "-shuffle": true, "-vet": true, "-coverpkg": true,
		"-exec": true, "-o": true,
	}
	var pkgs []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		if strings.HasPrefix(a, "-") {
			name, _, _ := strings.Cut(a, "=")
			if takesValue[name] && !strings.Contains(a, "=") {
				i++
			}
			continue
		}
		if strings.Contains(a, ">") {
			continue
		}
		pkgs = append(pkgs, a)
	}
	return pkgs
}

func coversViewer(pkgs []string) bool {
	for _, p := range pkgs {
		switch p {
		case "./...", "...", "./viewer", "./viewer/", "./viewer/...", "github.com/marcelocantos/vellum/viewer":
			return true
		}
	}
	return false
}

func flagValues(args []string, name string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == name {
			if i+1 < len(args) {
				out = append(out, args[i+1])
			}
			continue
		}
		if rest, ok := strings.CutPrefix(a, name+"="); ok {
			out = append(out, rest)
		}
	}
	return out
}

func withExtraAllowedSkip(script, name string) (string, error) {
	const open = "allowed_skips=("
	i := strings.Index(script, open)
	if i < 0 {
		return "", fmt.Errorf("allowed_skips not found")
	}
	j := strings.Index(script[i:], "\n)")
	if j < 0 {
		return "", fmt.Errorf("allowed_skips closer not found")
	}
	j += i
	return script[:j] + "\n\t" + name + " # planted" + script[j:], nil
}

func readFile(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
