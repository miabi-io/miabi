// Copyright (c) 2026 Jonas Kaninda.
//
// This file is part of Miabi.
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package pipeline_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/miabi-io/miabi/internal/services/pipeline"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"gopkg.in/yaml.v3"
)

const committedPipelineSchema = "../../../schema/" + pipeline.SchemaFileName

func TestCommittedPipelineSchemaIsCurrent(t *testing.T) {
	want, err := pipeline.JSONSchema()
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	got, err := os.ReadFile(committedPipelineSchema)
	if err != nil {
		t.Fatalf("read %s: %v — run `make schema`", committedPipelineSchema, err)
	}
	if !bytes.Equal(bytes.TrimSpace(got), bytes.TrimSpace(want)) {
		t.Fatalf("%s is stale — run `make schema` and commit the result", committedPipelineSchema)
	}
}

func compiledPipelineSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	raw, err := pipeline.JSONSchema()
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource(pipeline.SchemaID, doc); err != nil {
		t.Fatal(err)
	}
	s, err := c.Compile(pipeline.SchemaID)
	if err != nil {
		t.Fatalf("the generated schema does not compile: %v", err)
	}
	return s
}

func asJSONValue(t *testing.T, src []byte) any {
	t.Helper()
	var node any
	if err := yaml.Unmarshal(src, &node); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(node)
	if err != nil {
		t.Fatal(err)
	}
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// A schema stricter than the parser would flag correct pipeline files in the editor.
func TestPipelineExamplesValidateAgainstSchema(t *testing.T) {
	files, err := filepath.Glob("../../../examples/pipeline/*.yaml")
	if err != nil || len(files) == 0 {
		t.Skip("no example pipelines")
	}
	schema := compiledPipelineSchema(t)
	for _, path := range files {
		t.Run(filepath.Base(path), func(t *testing.T) {
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := pipeline.ParseSpec(src); err != nil {
				t.Skipf("the parser rejects this example: %v", err)
			}
			if err := schema.Validate(asJSONValue(t, src)); err != nil {
				t.Errorf("parser accepts it but the schema does not:\n%v", err)
			}
		})
	}
}

func TestPipelineSchemaRejectsWhatTheParserRejects(t *testing.T) {
	schema := compiledPipelineSchema(t)
	head := "apiVersion: miabi.io/v1\nkind: Pipeline\nmetadata: {name: web}\n"
	cases := map[string]string{
		"unknown top-level key":        head + "stepz: []\nsteps: [{name: b, uses: build}]\n",
		"container step without image": head + "steps: [{name: test, run: go test ./...}]\n",
		"unknown built-in":             head + "steps: [{name: b, uses: publish}]\n",
		"reserved env name":            head + "env: {MIABI_TOKEN: x}\nsteps: [{name: b, uses: build}]\n",
		"no steps":                     head + "steps: []\n",
		"wrong kind":                   "apiVersion: miabi.io/v1\nkind: Application\nmetadata: {name: web}\nsteps: [{name: b, uses: build}]\n",
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := pipeline.ParseSpec([]byte(src)); err == nil {
				t.Fatalf("the parser accepts this; the case is wrong")
			}
			if err := schema.Validate(asJSONValue(t, []byte(src))); err == nil {
				t.Errorf("the schema accepts what the parser rejects")
			}
		})
	}
}

func TestPipelineSchemaAcceptsAMinimalFile(t *testing.T) {
	src := "apiVersion: miabi.io/v1\nkind: Pipeline\nmetadata: {name: web}\nsteps:\n  - name: build\n    uses: build\n"
	if _, err := pipeline.ParseSpec([]byte(src)); err != nil {
		t.Fatalf("parser: %v", err)
	}
	if err := compiledPipelineSchema(t).Validate(asJSONValue(t, []byte(src))); err != nil {
		t.Errorf("schema: %v", err)
	}
}
