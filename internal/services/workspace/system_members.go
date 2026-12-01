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
	"slices"
	"strconv"

	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/audit"
	"gorm.io/gorm"
)

// ManagedByPlatformAdmin marks a system workspace membership that the platform admin role grants.
const ManagedByPlatformAdmin = "platform-admin"

var (
	ErrSystemMembership  = errors.New("members of the system workspace are the platform admins: change the user's platform role in Admin → Users instead")
	ErrSystemRoleFloor   = errors.New("admin is the lowest role in the system workspace")
	ErrSystemNoSuccessor = errors.New("no other platform admin can take over the system workspace")
)

type AuditRecorder interface {
	Record(e audit.Entry)
}

func (s *Service) SetAudit(a AuditRecorder) { s.audit = a }

func (s *Service) isSystem(workspaceID uint) bool {
	ok, err := s.repo.IsSystem(workspaceID)
	return err == nil && ok
}

// isHuman treats an unknown user as a person, so the system workspace guards fail closed.
func (s *Service) isHuman(userID uint) bool {
	u, err := s.users.FindByID(userID)
	return err != nil || !u.IsService()
}

func wantsSystem(u *models.User) bool {
	return u != nil && u.IsAdmin() && u.ScheduledDeletionAt == nil
}

// SyncSystemMember aligns one user's system workspace membership with their platform role.
func (s *Service) SyncSystemMember(userID uint) error {
	ws, err := s.repo.FindSystem()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.syncSystemMember(ws, userID)
}

// SyncSystemMembers aligns every platform admin and every current member of the system workspace.
func (s *Service) SyncSystemMembers() error {
	ws, err := s.repo.FindSystem()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	admins, err := s.users.ListAdminIDs()
	if err != nil {
		return err
	}
	members, err := s.repo.ListMembers(ws.ID)
	if err != nil {
		return err
	}
	slices.Sort(admins)
	// Admins first, so a departing owner always finds a successor already in place.
	ids := slices.Clone(admins)
	for _, m := range members {
		if !slices.Contains(ids, m.UserID) {
			ids = append(ids, m.UserID)
		}
	}
	var errs []error
	for _, id := range ids {
		if err := s.syncSystemMember(ws, id); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (s *Service) syncSystemMember(ws *models.Workspace, userID uint) error {
	u, err := s.users.FindByID(userID)
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		u = nil
	case err != nil:
		return err
	case u.IsService():
		return nil
	}
	member, err := s.repo.FindMember(ws.ID, userID)
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		member = nil
	case err != nil:
		return err
	}

	if wantsSystem(u) {
		if member == nil {
			if err := s.repo.AddMember(&models.WorkspaceMember{WorkspaceID: ws.ID, UserID: userID,
				Role: models.WorkspaceRoleAdmin, ManagedBy: ManagedByPlatformAdmin}); err != nil {
				return err
			}
			s.recordSystem(ws.ID, userID, "workspace.member_add", map[string]any{"role": models.WorkspaceRoleAdmin})
			return nil
		}
		if !member.Role.AtLeast(models.WorkspaceRoleAdmin) || member.CustomRoleID != nil {
			role := models.WorkspaceRoleAdmin
			if member.Role == models.WorkspaceRoleOwner {
				role = models.WorkspaceRoleOwner
			}
			if err := s.repo.UpdateMemberRole(ws.ID, userID, role); err != nil {
				return err
			}
			s.recordSystem(ws.ID, userID, "workspace.member_role_update", map[string]any{"role": role, "previous": member.Role})
		}
		if member.ManagedBy != ManagedByPlatformAdmin {
			return s.repo.SetMemberManagedBy(ws.ID, userID, ManagedByPlatformAdmin)
		}
		return nil
	}

	if member == nil {
		return nil
	}
	if member.Role == models.WorkspaceRoleOwner || ws.OwnerID == userID {
		if err := s.handOverSystem(ws, userID); err != nil {
			return err
		}
	}
	if err := s.repo.RemoveMember(ws.ID, userID); err != nil {
		return err
	}
	s.recordSystem(ws.ID, userID, "workspace.member_remove", map[string]any{"previous": member.Role})
	return nil
}

// handOverSystem gives the system workspace to another owner, else the longest-standing platform admin.
func (s *Service) handOverSystem(ws *models.Workspace, leaving uint) error {
	admins, err := s.users.ListAdminIDs()
	if err != nil {
		return err
	}
	slices.Sort(admins)
	var successor *models.WorkspaceMember
	next := uint(0)
	for _, id := range admins {
		if id == leaving {
			continue
		}
		u, err := s.users.FindByID(id)
		if err != nil || !wantsSystem(u) {
			continue
		}
		m, err := s.repo.FindMember(ws.ID, id)
		if err == nil && m.Role == models.WorkspaceRoleOwner {
			successor, next = m, id
			break
		}
		if next == 0 {
			next = id
			if err == nil {
				successor = m
			}
		}
	}
	if next == 0 {
		return ErrSystemNoSuccessor
	}
	if successor == nil {
		if err := s.repo.AddMember(&models.WorkspaceMember{WorkspaceID: ws.ID, UserID: next,
			Role: models.WorkspaceRoleOwner, ManagedBy: ManagedByPlatformAdmin}); err != nil {
			return err
		}
	} else if successor.Role != models.WorkspaceRoleOwner {
		if err := s.repo.UpdateMemberRole(ws.ID, next, models.WorkspaceRoleOwner); err != nil {
			return err
		}
	}
	if ws.OwnerID == leaving {
		if err := s.repo.SetOwner(ws.ID, next); err != nil {
			return err
		}
		ws.OwnerID = next
	}
	s.recordSystem(ws.ID, next, "workspace.owner_transfer", map[string]any{"from_user_id": leaving})
	return nil
}

func (s *Service) recordSystem(workspaceID, userID uint, action string, meta map[string]any) {
	if s.audit == nil {
		return
	}
	meta["reason"] = "platform-admin-sync"
	s.audit.Record(audit.Entry{WorkspaceID: &workspaceID, Action: action, TargetType: "user",
		TargetID: strconv.FormatUint(uint64(userID), 10), Metadata: meta})
}
