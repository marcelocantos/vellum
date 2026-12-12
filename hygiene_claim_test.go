// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package hygieneclaim

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The gate line the tree ships. Evidence that still matches after
// "windows" is deleted does not state this line.
const claimedGateLine = "!gate: fmt vet test skip-census cli-contract windows journeys lifecycle"

// gateEvidenceRejectsFalseClaim fails when evidence stays true for a
// gate line that is not the one the claim names. The old pattern was a
// prefix of claimedGateLine, so deleting windows left it satisfied.
func gateEvidenceRejectsFalseClaim(evidenceRegex, gateLine string) error {
	re, err := regexp.Compile(evidenceRegex)
	if err != nil {
		return fmt.Errorf("gate evidence: %w", err)
	}
	if gateLine != claimedGateLine {
		return fmt.Errorf("gate line = %q, want %q", gateLine, claimedGateLine)
	}
	if !re.MatchString(gateLine) {
		return fmt.Errorf("evidence does not match the gate line %q", gateLine)
	}
	falseLines := []string{
		"!gate: fmt vet test skip-census cli-contract",                  // windows deleted
		"!gate: vet test skip-census cli-contract windows",              // fmt deleted
		"!gate: fmt vet test skip-census windows",                       // cli-contract deleted
		"!gate: fmt vet test skip-census cli-contract windows",          // journeys deleted
		"!gate: fmt vet test skip-census cli-contract windows journeys", // lifecycle deleted
		claimedGateLine + " extra",                                      // a token added
	}
	for _, line := range falseLines {
		if re.MatchString(line) {
			return fmt.Errorf("evidence still matches a false gate line %q", line)
		}
	}
	return nil
}

// windowsSkipClaim fails when the claim's stated allow-list is not the
// script's allowed_skips. "0 skips" while the list names a test is the
// claim the clipboard "HTML Format" evidence left green.
func windowsSkipClaim(desc string, skips []string) error {
	if strings.Contains(desc, "0 skips") && len(skips) > 0 {
		return fmt.Errorf("claim says 0 skips, but allowed_skips names %s", skips)
	}
	named := regexp.MustCompile(`\bTest[A-Za-z0-9_]+\b`).FindAllString(desc, -1)
	if !slices.Equal(named, skips) {
		return fmt.Errorf("claim names %v, allowed_skips is %v", named, skips)
	}
	return nil
}

// windowsEvidenceRejectsALongerList fails when the evidence regex matches
// allowed_skips after another name is inserted. A substring of the one
// allowed test still matches then; the old evidence did not look at the
// list at all.
func windowsEvidenceRejectsALongerList(evidenceRegex, script string) error {
	re, err := regexp.Compile(evidenceRegex)
	if err != nil {
		return fmt.Errorf("windows evidence: %w", err)
	}
	if !re.MatchString(script) {
		return fmt.Errorf("windows evidence does not match allowed_skips")
	}
	const open = "allowed_skips=("
	i := strings.Index(script, open)
	if i < 0 {
		return fmt.Errorf("allowed_skips not found")
	}
	j := strings.Index(script[i:], "\n)")
	if j < 0 {
		return fmt.Errorf("allowed_skips closer not found")
	}
	j += i
	grown := script[:j] + "\n\tTestPlantedSkip # planted" + script[j:]
	if re.MatchString(grown) {
		return fmt.Errorf("windows evidence still matches after allowed_skips gains TestPlantedSkip")
	}
	return nil
}

func allowedSkipNames(script string) ([]string, error) {
	const open = "allowed_skips=("
	i := strings.Index(script, open)
	if i < 0 {
		return nil, fmt.Errorf("allowed_skips not found")
	}
	rest := script[i+len(open):]
	j := strings.Index(rest, ")")
	if j < 0 {
		return nil, fmt.Errorf("allowed_skips not closed")
	}
	var names []string
	for line := range strings.SplitSeq(rest[:j], "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if hash := strings.Index(line, "#"); hash >= 0 {
			line = strings.TrimSpace(line[:hash])
		}
		fields := strings.Fields(line)
		if len(fields) != 1 {
			return nil, fmt.Errorf("allowed_skips entry %q", line)
		}
		names = append(names, fields[0])
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("allowed_skips is empty")
	}
	return names, nil
}

// fuzzingClaim fails when the reason denies a Fuzz target the tree has,
// or when it is silent about FuzzDocument, the fuzz loop, or make fuzz.
// The old evidence only required that a make fuzz target be absent, which
// stayed true while the reason said there were no Fuzz targets.
func fuzzingClaim(reason string, fuzzFuncs []string, makeFuzz, fuzzLoop bool) error {
	if len(fuzzFuncs) == 0 {
		return fmt.Errorf("the tree has no Fuzz target for the claim to name")
	}
	if strings.Contains(reason, "no Fuzz target") {
		return fmt.Errorf("reason says there are no Fuzz targets, but %s exist", fuzzFuncs)
	}
	for _, name := range fuzzFuncs {
		if !strings.Contains(reason, name) {
			return fmt.Errorf("reason omits fuzz target %s", name)
		}
	}
	if makeFuzz {
		return fmt.Errorf("Makefile has a fuzz target, but the claim says a make fuzz target does not")
	}
	if !strings.Contains(reason, "make fuzz") {
		return fmt.Errorf("reason does not state that a make fuzz target is absent")
	}
	if fuzzLoop {
		return fmt.Errorf("the gate runs the fuzz loop, but the claim says it does not")
	}
	if !strings.Contains(reason, "fuzz loop") {
		return fmt.Errorf("reason does not state that the fuzz loop does not run")
	}
	return nil
}

func TestHygieneEvidence_FailsWhenTheClaimIsFalse(t *testing.T) {
	items := mustHygieneItems(t)
	cv := mustRead(t, "cvfile")
	line, err := gateDirective(cv)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("gate", func(t *testing.T) {
		// The old evidence is this prefix. It matches the shipped line
		// and the same line with windows deleted.
		const old = `(?m)^!gate: fmt vet test skip-census cli-contract`
		dropped := strings.Replace(line, " windows", "", 1)
		re := regexp.MustCompile(old)
		if dropped == line || !re.MatchString(line) || !re.MatchString(dropped) {
			t.Fatal("negative control setup: the old gate evidence no longer matches a line that dropped windows")
		}
		if err := gateEvidenceRejectsFalseClaim(old, line); err == nil {
			t.Fatal("negative control: unanchored gate evidence still counts when windows is dropped from the gate line")
		}

		item := items["correctness.tests"]
		path, match, ok := fileEvidence(item.Evidence)
		if !ok || path != "cvfile" {
			t.Fatalf("gate evidence = %v, want a cvfile match", item.Evidence)
		}
		if !strings.Contains(item.Desc, "windows") {
			t.Fatalf("gate claim does not name windows: %s", item.Desc)
		}
		if err := gateEvidenceRejectsFalseClaim(match, line); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("windows", func(t *testing.T) {
		script := mustRead(t, "scripts/windows-gate.sh")
		skips, err := allowedSkipNames(script)
		if err != nil {
			t.Fatal(err)
		}
		clip := mustRead(t, "clipboard/clipboard_windows.go")
		if !strings.Contains(clip, "HTML Format") {
			t.Fatal("negative control setup: clipboard no longer contains HTML Format, so the old evidence would have failed too")
		}
		const falseDesc = "Proven by the suite with VELLUM_REQUIRE_DEPS=1 and 0 skips on the VM"
		if err := windowsSkipClaim(falseDesc, skips); err == nil {
			t.Fatal("negative control: a zero-skip claim still counts while allowed_skips names a test")
		}

		item := items["correctness.windows"]
		path, match, ok := fileEvidence(item.Evidence)
		if !ok || path != "scripts/windows-gate.sh" {
			t.Fatalf("windows evidence = %v, want scripts/windows-gate.sh", item.Evidence)
		}
		if err := windowsSkipClaim(item.Desc, skips); err != nil {
			t.Fatal(err)
		}
		if err := windowsEvidenceRejectsALongerList(match, script); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("fuzzing", func(t *testing.T) {
		funcs := fuzzFuncNames(t, ".")
		makeFuzz := makefileHasFuzzTarget(mustRead(t, "Makefile"))
		fuzzLoop := testRecipeRunsFuzzLoop(cv)
		if makeFuzz {
			t.Fatal("negative control setup: Makefile has a fuzz target, so the old absent-evidence would have failed too")
		}
		const old = "Package tests and the import corpus cover parsers; no Fuzz targets or make fuzz."
		if err := fuzzingClaim(old, funcs, false, false); err == nil {
			t.Fatal("negative control: a no-Fuzz-targets claim still counts while Fuzz targets exist")
		}

		item := items["correctness.fuzzing"]
		if !absentMakeTarget(item.Evidence, "fuzz") {
			t.Fatalf("fuzzing evidence = %v, want make target fuzz absent", item.Evidence)
		}
		if err := fuzzingClaim(item.Reason, funcs, makeFuzz, fuzzLoop); err != nil {
			t.Fatal(err)
		}
	})
}

type hygieneItem struct {
	ID       string         `yaml:"id"`
	Desc     string         `yaml:"desc"`
	Reason   string         `yaml:"reason"`
	Evidence map[string]any `yaml:"evidence"`
}

func mustHygieneItems(t *testing.T) map[string]hygieneItem {
	t.Helper()
	b := mustRead(t, "hygiene.yaml")
	var doc struct {
		Items []hygieneItem `yaml:"items"`
	}
	if err := yaml.Unmarshal([]byte(b), &doc); err != nil {
		t.Fatal(err)
	}
	out := make(map[string]hygieneItem, len(doc.Items))
	for _, it := range doc.Items {
		out[it.ID] = it
	}
	return out
}

func fileEvidence(ev map[string]any) (path, matches string, ok bool) {
	file, ok := ev["file"].(map[string]any)
	if !ok {
		return "", "", false
	}
	path, _ = file["path"].(string)
	matches, _ = file["matches"].(string)
	if path == "" || matches == "" {
		return "", "", false
	}
	return path, matches, true
}

func absentMakeTarget(ev map[string]any, name string) bool {
	absent, ok := ev["absent"].(map[string]any)
	if !ok {
		return false
	}
	got, _ := absent["make_target"].(string)
	return got == name
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func gateDirective(cv string) (string, error) {
	for line := range strings.SplitSeq(cv, "\n") {
		if strings.HasPrefix(line, "!gate:") {
			return strings.TrimRight(line, "\r"), nil
		}
	}
	return "", fmt.Errorf("cvfile has no !gate: line")
}

func makefileHasFuzzTarget(mk string) bool {
	return regexp.MustCompile(`(?m)^fuzz\s*:`).MatchString(mk)
}

func testRecipeRunsFuzzLoop(cv string) bool {
	lines := strings.Split(cv, "\n")
	for i, line := range lines {
		if !strings.HasPrefix(line, "!test:") {
			continue
		}
		var b strings.Builder
		for _, next := range lines[i+1:] {
			if strings.HasPrefix(next, "!") {
				break
			}
			b.WriteString(next)
			b.WriteByte('\n')
		}
		return strings.Contains(b.String(), "-fuzz")
	}
	return false
}

func fuzzFuncNames(t *testing.T, root string) []string {
	t.Helper()
	var names []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if path != root && (name == ".git" || name == "node_modules" || name == "dist" || name == "vendor" || name == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range regexp.MustCompile(`(?m)^func (Fuzz[A-Za-z0-9_]+)\(`).FindAllSubmatch(b, -1) {
			names = append(names, string(m[1]))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(names) == 0 {
		t.Fatal("no Fuzz functions in the tree")
	}
	return names
}
