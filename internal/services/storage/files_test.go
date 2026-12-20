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

package storage

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/models"
)

// helperDocker behaves like a daemon that refuses a container name already in use.
type helperDocker struct {
	docker.Client
	names     map[string]bool
	pulls     int
	deadlines []bool
	out       string
}

func (h *helperDocker) ImageExists(context.Context, string) (bool, error) { return h.pulls > 0, nil }
func (h *helperDocker) PullImage(context.Context, string, *docker.RegistryAuth) error {
	h.pulls++
	return nil
}

func (h *helperDocker) RunOneShot(ctx context.Context, spec docker.RunSpec) (int, string, error) {
	_, has := ctx.Deadline()
	h.deadlines = append(h.deadlines, has)
	if h.names[spec.Name] {
		return -1, "", errors.New(`Conflict. The container name "/` + spec.Name + `" is already in use`)
	}
	h.names[spec.Name] = true
	return 0, h.out, nil
}

func newHelperService(h *helperDocker) (*Service, *models.Volume) {
	v := &models.Volume{ServerID: 1, DockerName: "mb-vol-21-guestbook-data"}
	v.ID = 66
	return &Service{clients: fakeNodes{1: h}}, v
}

func TestListFilesHelperNamesDoNotCollide(t *testing.T) {
	// The old fixed name, as a helper from a hung listing would leave it on the node.
	h := &helperDocker{names: map[string]bool{"mb-vls-66": true}, out: "directory|0|1797759873|./uploads\n"}
	s, v := newHelperService(h)
	for i := 0; i < 2; i++ {
		files, err := s.ListFiles(context.Background(), v)
		if err != nil {
			t.Fatalf("listing %d: %v", i+1, err)
		}
		if len(files) != 1 || files[0].Path != "uploads" || !files[0].IsDir {
			t.Fatalf("listing %d: got %+v", i+1, files)
		}
	}
	for i, has := range h.deadlines {
		if !has {
			t.Errorf("run %d had no deadline", i+1)
		}
	}
	if h.pulls != 1 {
		t.Errorf("pulled the helper image %d times, want once", h.pulls)
	}
}

func TestListFilesReportsTheDockerError(t *testing.T) {
	s, v := newHelperService(&helperDocker{names: map[string]bool{}})
	s.clients = fakeNodes{1: failingRun{&helperDocker{}}}
	_, err := s.ListFiles(context.Background(), v)
	if err == nil || !strings.Contains(err.Error(), "daemon unreachable") {
		t.Fatalf("got %v, want the daemon's error in the message", err)
	}
}

type failingRun struct{ *helperDocker }

func (failingRun) RunOneShot(context.Context, docker.RunSpec) (int, string, error) {
	return -1, "", errors.New("daemon unreachable")
}
