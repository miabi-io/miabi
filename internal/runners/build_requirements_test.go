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

package runners

import (
	"slices"
	"testing"
	"time"

	"github.com/miabi-io/runner/proto"
)

func TestBuildRequirements(t *testing.T) {
	for name, tc := range map[string]struct {
		cfg     *proto.BuildConfig
		feature bool
		version string
	}{
		"plain":                {&proto.BuildConfig{Method: "auto"}, false, ""},
		"dockerfile in subdir": {&proto.BuildConfig{Method: "dockerfile", Context: "api", Dockerfile: "api/Dockerfile"}, false, minBuildInputsVersion},
		"build args":           {&proto.BuildConfig{BuildArgs: map[string]string{"A": "1"}}, false, minBuildInputsVersion},
		"target":               {&proto.BuildConfig{Method: "dockerfile", Target: "runtime"}, true, ""},
		"secrets":              {&proto.BuildConfig{BuildSecrets: map[string]string{"K": "v"}}, true, ""},
		"auto with a path":     {&proto.BuildConfig{Method: "auto", Context: "api", Dockerfile: "api/Dockerfile"}, true, minBuildInputsVersion},
	} {
		t.Run(name, func(t *testing.T) {
			features, version := BuildRequirements(tc.cfg)
			if got := slices.Contains(features, proto.FeatureBuildOptions); got != tc.feature {
				t.Errorf("build-options required = %v, want %v", got, tc.feature)
			}
			if version != tc.version {
				t.Errorf("min version = %q, want %q", version, tc.version)
			}
		})
	}
}

func TestBuildOnlyJobSpecMasksBuildSecrets(t *testing.T) {
	_, mask := buildOnlyJobSpec(BuildInputs{AppID: 1, Secrets: []string{"tok"}}, nil, time.Time{})
	if !slices.Contains(mask, "tok") {
		t.Errorf("mask = %v, want the build secret in it", mask)
	}
}
