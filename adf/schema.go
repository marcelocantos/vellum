// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package adf

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

//go:embed schema/full.json
var schemaJSON []byte

// SchemaPackage, SchemaVersion and SchemaSourceURL identify the vendored
// Atlassian Document Format JSON schema (adf/schema/full.json).
// adf/schema/SOURCE records the same version, the source URL and the sha256.
const (
	SchemaPackage   = "@atlaskit/adf-schema"
	SchemaVersion   = "57.7.85"
	SchemaSourceURL = "https://cdn.jsdelivr.net/npm/@atlaskit/adf-schema@57.7.85/dist/json-schema/v1/full.json"
)

var (
	schemaOnce sync.Once
	schemaProg *jsonschema.Schema
	schemaErr  error
)

// refuseNetwork makes schema compilation fail if it tries to fetch a
// resource. The vendored document and the library's built-in metaschemas
// are the only inputs.
type refuseNetwork struct{}

func (refuseNetwork) Load(url string) (any, error) {
	return nil, fmt.Errorf("adf: offline schema validation refused to fetch %s", url)
}

func compiledSchema() (*jsonschema.Schema, error) {
	schemaOnce.Do(func() {
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemaJSON))
		if err != nil {
			schemaErr = fmt.Errorf("adf: parse vendored schema: %w", err)
			return
		}
		c := jsonschema.NewCompiler()
		c.UseLoader(refuseNetwork{})
		if err := c.AddResource(SchemaSourceURL, doc); err != nil {
			schemaErr = fmt.Errorf("adf: add vendored schema: %w", err)
			return
		}
		schemaProg, err = c.Compile(SchemaSourceURL)
		if err != nil {
			schemaErr = fmt.Errorf("adf: compile vendored schema: %w", err)
			return
		}
	})
	return schemaProg, schemaErr
}

// Validate checks doc against the vendored ADF JSON schema.
// It does not contact Confluence or fetch the schema.
func Validate(doc *Document) error {
	sch, err := compiledSchema()
	if err != nil {
		return err
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	if err := sch.Validate(inst); err != nil {
		return summarizeSchemaError(err)
	}
	return nil
}

// summarizeSchemaError reports the anyOf branch that failed least. The
// schema's top-level anyOf otherwise lists every rejected block type, which
// is tens of thousands of lines and hides the node that actually failed.
func summarizeSchemaError(err error) error {
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		return fmt.Errorf("adf: schema: %w", err)
	}
	msg := strings.TrimSpace(pruneAnyOf(ve).Error())
	lines := strings.Split(msg, "\n")
	if len(lines) > 40 {
		msg = strings.Join(lines[:40], "\n") + "\n..."
	}
	return errors.New("adf: schema: " + msg)
}

// pruneAnyOf keeps, at each anyOf or oneOf, the alternative whose type
// matched and which then failed the least. A rule schema fails in two
// leaves, so "fewest leaves" alone picks it over the task list the node
// actually is.
func pruneAnyOf(err *jsonschema.ValidationError) *jsonschema.ValidationError {
	switch err.ErrorKind.(type) {
	case *kind.AnyOf, *kind.OneOf:
		if len(err.Causes) == 0 {
			return err
		}
		pool := err.Causes[:0:0]
		for _, cause := range err.Causes {
			if !rejectsNodeType(cause, err.InstanceLocation) {
				pool = append(pool, cause)
			}
		}
		if len(pool) == 0 {
			pool = err.Causes
		}
		best := pool[0]
		bestN := leafCount(best)
		for _, cause := range pool[1:] {
			if n := leafCount(cause); n < bestN {
				best, bestN = cause, n
			}
		}
		return pruneAnyOf(best)
	default:
		if len(err.Causes) == 0 {
			return err
		}
		cp := *err
		cp.Causes = make([]*jsonschema.ValidationError, len(err.Causes))
		for i, cause := range err.Causes {
			cp.Causes[i] = pruneAnyOf(cause)
		}
		return &cp
	}
}

// rejectsNodeType reports whether err includes an enum failure on the
// type property of the node at loc. That alternative is a different node.
func rejectsNodeType(err *jsonschema.ValidationError, loc []string) bool {
	if _, ok := err.ErrorKind.(*kind.Enum); ok && isTypeLocation(err.InstanceLocation, loc) {
		return true
	}
	for _, cause := range err.Causes {
		if rejectsNodeType(cause, loc) {
			return true
		}
	}
	return false
}

func isTypeLocation(got, node []string) bool {
	if len(got) != len(node)+1 || got[len(got)-1] != "type" {
		return false
	}
	for i := range node {
		if got[i] != node[i] {
			return false
		}
	}
	return true
}

func leafCount(err *jsonschema.ValidationError) int {
	if len(err.Causes) == 0 {
		return 1
	}
	n := 0
	for _, cause := range err.Causes {
		n += leafCount(cause)
	}
	return n
}
