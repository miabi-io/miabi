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

package workspace

import (
	"errors"
	"testing"

	"github.com/miabi-io/miabi/internal/models"
)

const roleOwnersPlus uint = 7

func holdRole(t *testing.T, s *Service, users ...uint) {
	t.Helper()
	for _, u := range users {
		m, err := s.repo.FindMember(1, u)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.repo.SetMemberCustomRole(1, u, roleOwnersPlus, m.Role); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRebaseCustomRoleRefusesAdminDemotingOwners(t *testing.T) {
	s := fullWorkspace(t)
	holdRole(t, s, uOwner)
	called := false
	err := s.RebaseCustomRole(1, models.WorkspaceRoleAdmin, roleOwnersPlus, models.WorkspaceRoleViewer, func() error { called = true; return nil })
	if !errors.Is(err, ErrOutranked) {
		t.Fatalf("admin rebasing an owner-held role: got %v, want ErrOutranked", err)
	}
	if called {
		t.Error("the role was updated despite the refusal")
	}
}

func TestRebaseCustomRoleKeepsAnOwner(t *testing.T) {
	s := fullWorkspace(t)
	holdRole(t, s, uOwner, uOwner2)
	err := s.RebaseCustomRole(1, models.WorkspaceRoleOwner, roleOwnersPlus, models.WorkspaceRoleAdmin, func() error { return nil })
	if !errors.Is(err, ErrLastOwner) {
		t.Fatalf("rebasing the role every owner holds: got %v, want ErrLastOwner", err)
	}
}

func TestRebaseCustomRoleSyncsHolders(t *testing.T) {
	s := fullWorkspace(t)
	holdRole(t, s, uOwner)
	if err := s.RebaseCustomRole(1, models.WorkspaceRoleOwner, roleOwnersPlus, models.WorkspaceRoleAdmin, func() error { return nil }); err != nil {
		t.Fatalf("owner rebasing with another owner left: %v", err)
	}
	m, err := s.repo.FindMember(1, uOwner)
	if err != nil {
		t.Fatal(err)
	}
	if m.Role != models.WorkspaceRoleAdmin {
		t.Errorf("holder's stored role = %q, want admin so rank guards see the new base", m.Role)
	}
	owners, _ := s.repo.CountOwners(1)
	if owners != 1 {
		t.Errorf("owners = %d, want 1", owners)
	}
}
