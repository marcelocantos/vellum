// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

// Package skipcensus checks skip events from go test -json. Go emits Skip
// messages as ordinary log output, so exempt tests set an attribute
// before skipping.
package skipcensus

import (
	"encoding/json"
	"fmt"
	"io"
)

// ReasonAttribute names the test attribute carrying the skip reason category.
const ReasonAttribute = "vellum-skip-reason"

// DevSigningIdentityUnavailable names the reason for skipping the Developer ID check.
const DevSigningIdentityUnavailable = "dev-signing-identity-unavailable"

var devSigningTest = BadSkip{
	Package: "github.com/marcelocantos/vellum/scripts",
	Name:    "TestConsecutiveDevBuildsShareDesignatedRequirement/signed",
}

// BadSkip identifies a test that skipped without an allowed reason.
type BadSkip struct {
	Package string
	Name    string
}

func (b BadSkip) String() string {
	return b.Package + " " + b.Name
}

// Result is the census of a go test -json stream.
type Result struct {
	Skipped          int
	Exempt           int
	DevSigningExempt int
	Bad              []BadSkip
}

// Check matches each test skip to a reason attribute in the same package
// and test. A package-level skip for a package with no tests does not count.
func Check(r io.Reader) (Result, error) {
	dec := json.NewDecoder(r)
	reasons := map[BadSkip]string{}
	var res Result
	var sawPackageResult bool
	for {
		var event struct {
			Action  string
			Package string
			Test    string
			Key     string
			Value   string
		}
		if err := dec.Decode(&event); err != nil {
			if err == io.EOF {
				break
			}
			return Result{}, fmt.Errorf("reading go test -json output: %w", err)
		}
		if event.Test == "" {
			if event.Package != "" && (event.Action == "pass" || event.Action == "fail" || event.Action == "skip") {
				sawPackageResult = true
			}
			continue
		}

		test := BadSkip{Package: event.Package, Name: event.Test}
		switch event.Action {
		case "attr":
			if event.Key == ReasonAttribute {
				reasons[test] = event.Value
			}
		case "skip":
			res.Skipped++
			switch {
			case reasons[test] == "pasteboard":
				res.Exempt++
			case test == devSigningTest && reasons[test] == DevSigningIdentityUnavailable:
				res.DevSigningExempt++
			default:
				res.Bad = append(res.Bad, test)
			}
			delete(reasons, test)
		case "pass", "fail":
			delete(reasons, test)
		}
	}
	if !sawPackageResult {
		return Result{}, fmt.Errorf("go test -json output has no package result")
	}
	return res, nil
}
