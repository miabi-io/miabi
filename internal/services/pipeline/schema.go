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

package pipeline

import (
	_ "embed"
	"encoding/json"
	"reflect"
	"slices"
	"sort"

	"github.com/miabi-io/miabi/internal/declarative"
	"github.com/miabi-io/miabi/internal/models"
)

//go:embed spec.go
var specSource string

// SchemaID must be the URL the file is served from, since editors resolve $ref against it.
const SchemaID = "https://docs.miabi.io/schema/pipeline.miabi.io-v1.schema.json"

const SchemaFileName = "pipeline.miabi.io-v1.schema.json"

func JSONSchema() ([]byte, error) {
	_, defs := declarative.ObjectSchema(reflect.TypeOf(Spec{}), specSource)
	root := defs["Spec"].(map[string]any)
	delete(defs, "Spec")

	props := root["properties"].(map[string]any)
	props["apiVersion"] = map[string]any{"const": apiVersion, "description": "The only accepted API version."}
	props["kind"] = map[string]any{"const": kindPipeline}
	// ParseSpec requires these four; `on` may be omitted, and a schema stricter than the parser flags valid files.
	root["required"] = []string{"apiVersion", "kind", "metadata", "steps"}
	steps := props["steps"].(map[string]any)
	steps["minItems"] = 1
	envNames := map[string]any{"pattern": envKeyRe.String(), "not": map[string]any{"pattern": "^[Mm][Ii][Aa][Bb][Ii]_"}}
	props["env"].(map[string]any)["propertyNames"] = envNames

	step := defs["Step"].(map[string]any)
	stepProps := step["properties"].(map[string]any)
	stepProps["uses"].(map[string]any)["enum"] = []string{UsesBuild, UsesDeploy}
	stepProps["env"].(map[string]any)["propertyNames"] = envNames
	stepProps["platforms"].(map[string]any)["items"] = map[string]any{"type": "string", "enum": platformEnum()}
	step["required"] = []string{"name"}
	// A container step needs an image; a built-in step runs none.
	step["if"] = map[string]any{"not": map[string]any{"required": []string{"uses"}}}
	step["then"] = map[string]any{"required": []string{"image"}}

	settings := defs["Settings"].(map[string]any)
	delete(settings, "required")
	setProps := settings["properties"].(map[string]any)
	setProps["scheme"].(map[string]any)["enum"] = []string{
		string(models.VersionSchemeSemver), string(models.VersionSchemeCalver), string(models.VersionSchemeRun),
	}
	setProps["bump"].(map[string]any)["enum"] = []string{string(models.BumpPatch), string(models.BumpMinor), string(models.BumpMajor)}
	branches := defs["BranchSettings"].(map[string]any)["properties"].(map[string]any)
	branches["others"].(map[string]any)["enum"] = []string{models.OtherBranchesPrerelease, models.OtherBranchesRunTag}

	schema := map[string]any{}
	for k, v := range root {
		schema[k] = v
	}
	schema["$schema"] = "http://json-schema.org/draft-07/schema#"
	schema["$id"] = SchemaID
	schema["title"] = "Miabi pipeline (" + apiVersion + ")"
	schema["description"] = "A pipeline-as-code file. Strictly parsed: an unknown key is an error, not a silently ignored typo."
	schema["$defs"] = defs
	return json.MarshalIndent(schema, "", "  ")
}

func platformEnum() []string {
	out := make([]string, 0, len(buildPlatforms)+1)
	for p := range buildPlatforms {
		out = append(out, p)
	}
	out = append(out, "linux/arm64/v8")
	sort.Strings(out)
	return slices.Compact(out)
}
