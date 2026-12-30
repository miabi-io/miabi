// Copyright (c) 2026 Jonas Kaninda.
//
// This file is part of Miabi.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     https://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//
// SPDX-License-Identifier: Apache-2.0

package stack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/miabi-io/miabi/pkg/stack/docker"
)

// wget drops the body of a 503, which names what failed; nc needs its stdin held open or the server sees a hang-up.
const readyScript = `wget -q -T 10 -O- http://%[1]s:9000/readyz 2>/dev/null || ` +
	`(printf 'GET /readyz HTTP/1.0\r\nHost: %[1]s\r\n\r\n'; sleep 8) | nc %[1]s 9000`

// NotReady lists the dependencies the control plane cannot reach, which its container's health does not show.
func (s *Service) NotReady(ctx context.Context, m *Manifest) ([]string, error) {
	spec := docker.RunSpec{
		Name:       "mb-readycheck",
		Image:      m.Images.Miabi,
		Entrypoint: []string{"/bin/sh", "-c"},
		Cmd:        []string{fmt.Sprintf(readyScript, ContainerControlPlane)},
		Networks:   []string{m.InternalNetwork.Name},
		Labels:     map[string]string{docker.LabelPartOf: docker.PartOfMiabi, docker.LabelRole: "readycheck"},
	}
	_ = s.dc.RemoveContainer(ctx, spec.Name, true) // a leftover from a killed run
	_, out, err := s.dc.RunOneShot(ctx, spec)
	if err != nil {
		return nil, err
	}
	return parseReadiness(out)
}

func parseReadiness(out string) ([]string, error) {
	start := strings.Index(out, "{")
	if start < 0 {
		return nil, errors.New("no answer from /readyz")
	}
	var r struct{ Database, Redis, Docker string }
	if err := json.NewDecoder(strings.NewReader(out[start:])).Decode(&r); err != nil {
		return nil, fmt.Errorf("read /readyz: %w", err)
	}
	var failed []string
	for _, c := range []struct{ name, state string }{{"database", r.Database}, {"redis", r.Redis}, {"docker", r.Docker}} {
		if c.state != "" && c.state != "ok" {
			failed = append(failed, c.name+": "+c.state)
		}
	}
	return failed, nil
}
