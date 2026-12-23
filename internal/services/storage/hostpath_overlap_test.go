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
	"errors"
	"testing"

	"github.com/miabi-io/miabi/internal/models"
)

type managedClasses struct{ *fakeClasses }

func (managedClasses) ListManaged() ([]models.StorageClass, error) {
	return []models.StorageClass{{Name: "shared", Path: "/mnt/shared"}, {Name: "ssd", Path: "/mnt/ssd1/miabi"}}, nil
}

type oneWorkspace struct{ ws models.Workspace }

func (o oneWorkspace) FindByID(uint) (*models.Workspace, error) { return &o.ws, nil }

func TestHostPathMayNotOverlapStorageClasses(t *testing.T) {
	s := &Service{classes: managedClasses{&fakeClasses{}}, workspaces: oneWorkspace{models.Workspace{ID: 2, Privileged: true}}}
	for _, p := range []string{"/mnt/shared", "/mnt/shared/mb-vol-3-db", "/mnt/ssd1", "/mnt/ssd1/miabi/x"} {
		if err := s.checkHostPathOverlap(2, p); !errors.Is(err, ErrHostPathOverlapsStorage) {
			t.Errorf("%s: got %v, want ErrHostPathOverlapsStorage", p, err)
		}
	}
	for _, p := range []string{"/mnt/nas/app", "/mnt/sharedx", "/mnt/ssd1-other"} {
		if err := s.checkHostPathOverlap(2, p); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
	system := &Service{classes: managedClasses{&fakeClasses{}}, workspaces: oneWorkspace{models.Workspace{ID: 1, System: true, Privileged: true}}}
	if err := system.checkHostPathOverlap(1, "/mnt/shared"); err != nil {
		t.Errorf("system workspace: %v", err)
	}
}
