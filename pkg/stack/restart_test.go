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
	"strings"
	"testing"

	"github.com/miabi-io/miabi/pkg/stack/docker"
)

type restartEngine struct{ *specEngine }

func (restartEngine) PullImage(context.Context, string, *docker.RegistryAuth) error { return nil }

func (restartEngine) RunOneShot(context.Context, docker.RunSpec) (int, string, error) {
	return 0, "", nil
}

func (restartEngine) RestartContainer(context.Context, string, int) error { return nil }

// installedStack returns a service whose containers were stamped by the code Converge runs, and a loader that reads the manifest back as the next command would.
func installedStack(t *testing.T) (s *Service, load func() *Manifest, logs *[]string) {
	t.Helper()
	s, _, logs = geoIPService(t)
	m := Defaults("miabi/miabi:1.10.0")
	m.Domain = "miabi.example.com"
	if err := m.Normalize(); err != nil {
		t.Fatal(err)
	}
	e := restartEngine{&specEngine{running: map[string]docker.Container{}}}
	s.dc = e
	if err := s.EnsureGatewayConfig(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	for _, c := range s.components(m) {
		e.running[c.Name] = docker.Container{State: "running", Health: "healthy",
			Labels: map[string]string{docker.LabelSpecHash: specHash(c.Build(m, c.Name, *c.Image(m)))}}
	}
	if err := Save(s.manifestPath, m); err != nil {
		t.Fatal(err)
	}
	load = func() *Manifest {
		m, err := Load(s.manifestPath)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	*logs = nil
	return s, load, logs
}

// The gateway's host paths are not in the manifest file, so each command has to work them out again.
func TestAnUntouchedStackHasNothingPending(t *testing.T) {
	for _, geoIP := range []string{"", "off"} {
		t.Run("MIABI_GEOIP="+geoIP, func(t *testing.T) {
			t.Setenv("MIABI_GEOIP", geoIP)
			s, load, _ := installedStack(t)
			if got, err := s.Pending(context.Background(), load()); err != nil || len(got) != 0 {
				t.Errorf("Pending = %v, %v; want nothing", got, err)
			}
		})
	}
}

func TestRestartWarnsOnlyWhenTheManifestChanged(t *testing.T) {
	const note = "the manifest has changed"
	s, load, logs := installedStack(t)
	if err := s.Restart(context.Background(), load(), ""); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(*logs, "\n"); strings.Contains(got, note) {
		t.Errorf("restarting an untouched stack warned:\n%s", got)
	}

	*logs = nil
	m := load()
	m.Gateway.Env = map[string]string{"GOMA_LOG_LEVEL": "debug"}
	if err := s.Restart(context.Background(), m, ContainerGateway); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(*logs, "\n"); !strings.Contains(got, note) {
		t.Errorf("a changed gateway did not warn:\n%s", got)
	}
}
