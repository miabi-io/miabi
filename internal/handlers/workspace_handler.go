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

package handlers

import (
	"errors"
	"strconv"
	"strings"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/enterprise"
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/account"
	"github.com/miabi-io/miabi/internal/services/audit"
	"github.com/miabi-io/miabi/internal/services/eventbus"
	"github.com/miabi-io/miabi/internal/services/mailer"
	"github.com/miabi-io/miabi/internal/services/workspace"
	"github.com/miabi-io/miabi/internal/storage/repositories"
)

type WorkspaceHandler struct {
	svc     *workspace.Service
	account *account.Service
	audit   *repositories.AuditLogRepository
	users   *repositories.UserRepository
	log     *audit.Logger
	ee      enterprise.EE
	mailer  *mailer.Service
}

func NewWorkspaceHandler(svc *workspace.Service, acct *account.Service, auditRepo *repositories.AuditLogRepository, users *repositories.UserRepository, log *audit.Logger, ee enterprise.EE) *WorkspaceHandler {
	return &WorkspaceHandler{svc: svc, account: acct, audit: auditRepo, users: users, log: log, ee: ee}
}

func (h *WorkspaceHandler) SetMailer(m *mailer.Service) { h.mailer = m }

type CreateWorkspaceRequest struct {
	Body CreateWorkspaceRequestBody `json:"body"`
}

type CreateWorkspaceRequestBody struct {
	// DisplayName is the free-text label; when omitted it defaults to the handle.
	DisplayName string `json:"display_name"`
	// Auto-derived from the display name when blank.
	Name        string `json:"name"`
	Description string `json:"description"`
}

type UpdateWorkspaceRequest struct {
	Body UpdateWorkspaceRequestBody `json:"body"`
}

type UpdateWorkspaceRequestBody struct {
	// The unique handle is changed only via the rename endpoint.
	DisplayName string `json:"display_name"`
	Description string `json:"description"`
}

type UpdateWorkspaceNameRequest struct {
	Body UpdateWorkspaceNameRequestBody `json:"body"`
}

type UpdateWorkspaceNameRequestBody struct {
	Name string `json:"name" required:"true"`
}

type InviteRequest struct {
	Body InviteRequestBody `json:"body"`
}

type InviteRequestBody struct {
	Email string `json:"email" required:"true" format:"email"`
	Role  string `json:"role" required:"true" enum:"owner,admin,developer,viewer"`
}

type UpdateMemberRoleRequest struct {
	Body UpdateMemberRoleRequestBody `json:"body"`
}

type UpdateMemberRoleRequestBody struct {
	Role string `json:"role" required:"true" enum:"owner,admin,developer,viewer"`
}

type AcceptInviteRequest struct {
	Body AcceptInviteRequestBody `json:"body"`
}

type AcceptInviteRequestBody struct {
	Token string `json:"token" required:"true"`
}

type InvitationCreated struct {
	ID    uint   `json:"id"`
	Email string `json:"email"`
	Role  string `json:"role"`
	// Returned only when mail cannot be sent; otherwise the mailbox holding it proves the address.
	Token     string `json:"token,omitempty"`
	EmailSent bool   `json:"email_sent"`
}

// Create makes a new workspace owned by the caller.
func (h *WorkspaceHandler) Create(c *okapi.Context, req *CreateWorkspaceRequest) error {
	userID := middlewares.UserID(c)
	display := strings.TrimSpace(req.Body.DisplayName)
	handle := strings.TrimSpace(req.Body.Name)
	if display == "" {
		display = handle // no label given → default it to the handle
	}
	if display == "" && handle == "" {
		return c.AbortBadRequest("a workspace name is required")
	}
	ws, err := h.svc.Create(userID, display, handle, req.Body.Description)
	if err != nil {
		if errors.Is(err, workspace.ErrWorkspaceCreationNotAllowed) || errors.Is(err, workspace.ErrWorkspaceLimitReached) ||
			errors.Is(err, workspace.ErrOrgWorkspaceLimitReached) {
			return c.AbortWithError(403, err)
		}
		return c.AbortInternalServerError("failed to create workspace", err)
	}
	h.log.Record(audit.Entry{ActorID: &userID, WorkspaceID: &ws.ID, Action: "workspace.create", TargetType: "workspace", TargetID: strconv.Itoa(int(ws.ID)), IP: c.RealIP()})
	return created(c, ws)
}

// List returns workspaces the caller belongs to.
func (h *WorkspaceHandler) List(c *okapi.Context) error {
	workspaces, err := h.svc.ListForUser(middlewares.UserID(c))
	if err != nil {
		return c.AbortInternalServerError("failed to list workspaces", err)
	}
	return ok(c, workspaces)
}

// Get returns a single workspace (membership enforced by WorkspaceScope).
func (h *WorkspaceHandler) Get(c *okapi.Context) error {
	ws, err := h.svc.Get(middlewares.WorkspaceID(c))
	if err != nil {
		return c.AbortNotFound("workspace not found")
	}
	return ok(c, ws)
}

func (h *WorkspaceHandler) Update(c *okapi.Context, req *UpdateWorkspaceRequest) error {
	ws, err := h.svc.Get(middlewares.WorkspaceID(c))
	if err != nil {
		return c.AbortNotFound("workspace not found")
	}
	display := strings.TrimSpace(req.Body.DisplayName)
	// The system workspace's label is system-managed; its description may still be edited.
	if ws.System && display != "" && display != ws.DisplayName {
		return c.AbortWithError(409, errors.New("the system workspace cannot be renamed"))
	}
	if display != "" {
		ws.DisplayName = display
	}
	ws.Description = req.Body.Description
	if err := h.svc.Update(ws); err != nil {
		return c.AbortInternalServerError("failed to update workspace", err)
	}
	h.record(c, ws.ID, "workspace.update", "workspace", strconv.Itoa(int(ws.ID)))
	return ok(c, ws)
}

// Audited admin+ action, since it changes URLs and the docker login handle.
func (h *WorkspaceHandler) UpdateName(c *okapi.Context, req *UpdateWorkspaceNameRequest) error {
	ws, err := h.svc.Get(middlewares.WorkspaceID(c))
	if err != nil {
		return c.AbortNotFound("workspace not found")
	}
	newName := strings.TrimSpace(req.Body.Name)
	if err := h.svc.Rename(ws, newName); err != nil {
		switch {
		case errors.Is(err, workspace.ErrNameInvalid):
			return c.AbortBadRequest(err.Error())
		case errors.Is(err, workspace.ErrNameTaken), errors.Is(err, workspace.ErrNameReserved), errors.Is(err, workspace.ErrSystemNameLocked):
			return c.AbortWithError(409, err)
		default:
			return c.AbortInternalServerError("failed to update workspace name", err)
		}
	}
	h.record(c, ws.ID, "workspace.rename", "workspace", strconv.Itoa(int(ws.ID)))
	return ok(c, ws)
}

// Gives CLI/API callers the full teardown in one call; the UI uses streaming StartDeletion.
func (h *WorkspaceHandler) Delete(c *okapi.Context) error {
	wsID := middlewares.WorkspaceID(c)
	if err := h.account.GuardDeletion(wsID); err != nil {
		return c.AbortWithError(409, err)
	}
	if err := h.account.DeleteWorkspaceNow(c.Request().Context(), wsID); err != nil {
		if errors.Is(err, account.ErrSystemProtected) {
			return c.AbortWithError(409, err)
		}
		return c.AbortInternalServerError("failed to delete workspace", err)
	}
	h.record(c, wsID, "workspace.delete", "workspace", strconv.Itoa(int(wsID)))
	return message(c, "workspace deleted")
}

func (h *WorkspaceHandler) StartDeletion(c *okapi.Context) error {
	wsID := middlewares.WorkspaceID(c)
	if err := h.account.GuardDeletion(wsID); err != nil {
		return c.AbortWithError(409, err)
	}
	job, err := h.account.StartWorkspaceDeletion(wsID)
	if err != nil {
		if errors.Is(err, account.ErrSystemProtected) {
			return c.AbortWithError(409, err)
		}
		return c.AbortInternalServerError("failed to start workspace deletion", err)
	}
	h.record(c, wsID, "workspace.delete", "workspace", strconv.Itoa(int(wsID)))
	return ok(c, job)
}

// DeletionJob returns a one-shot snapshot of a deletion job (REST fallback).
func (h *WorkspaceHandler) DeletionJob(c *okapi.Context) error {
	snap, found := h.account.DeletionJobSnapshot(c.Param("jobID"))
	if !found {
		return c.AbortNotFound("deletion job not found")
	}
	return ok(c, snap)
}

// DeletionJobEvents streams a deletion job's live progress over SSE.
func (h *WorkspaceHandler) DeletionJobEvents(c *okapi.Context) error {
	found, err := h.account.StreamWorkspaceDeletion(c.Request().Context(), c.Param("jobID"), func(e eventbus.Event) error {
		return c.SSESendJSON(e)
	})
	if !found {
		return c.AbortNotFound("deletion job not found")
	}
	return err
}

// ListMembers returns the workspace members.
func (h *WorkspaceHandler) ListMembers(c *okapi.Context) error {
	members, err := h.svc.ListMembers(middlewares.WorkspaceID(c))
	if err != nil {
		return c.AbortInternalServerError("failed to list members", err)
	}
	return ok(c, members)
}

func (h *WorkspaceHandler) UpdateMemberRole(c *okapi.Context, req *UpdateMemberRoleRequest) error {
	wsID := middlewares.WorkspaceID(c)
	memberUserID, err := strconv.Atoi(c.Param("userID"))
	if err != nil || memberUserID <= 0 {
		return c.AbortBadRequest("invalid user id")
	}
	// After the update there is nothing left to compare against.
	oldRole := h.memberRole(wsID, uint(memberUserID))
	if err := h.svc.UpdateMemberRole(wsID, middlewares.WorkspaceRole(c), uint(memberUserID), models.WorkspaceRole(req.Body.Role)); err != nil {
		return h.mapWorkspaceErr(c, err)
	}
	h.record(c, wsID, "workspace.member_role_update", "user", strconv.Itoa(memberUserID))
	h.notifyRoleChange(c, wsID, uint(memberUserID), oldRole, req.Body.Role)
	return message(c, "member role updated")
}

// memberRole reads a member's current role, or "" when it cannot be determined.
func (h *WorkspaceHandler) memberRole(wsID, userID uint) string {
	members, err := h.svc.ListMembers(wsID)
	if err != nil {
		return ""
	}
	for i := range members {
		if members[i].UserID == userID {
			return string(members[i].Role)
		}
	}
	return ""
}

// Best-effort: a mail failure must not fail the request that already changed the role.
func (h *WorkspaceHandler) notifyRoleChange(c *okapi.Context, wsID, userID uint, oldRole, newRole string) {
	if h.mailer == nil || oldRole == newRole || newRole == "" {
		return
	}
	member, err := h.users.FindByID(userID)
	if err != nil || member.IsService() {
		return
	}
	ws, err := h.svc.Get(wsID)
	if err != nil {
		return
	}
	var actorName string
	if actor, aerr := h.users.FindByID(middlewares.UserID(c)); aerr == nil {
		actorName = actor.Name
	}
	h.mailer.SendWorkspaceRoleChanged(member.Email, member.Name, ws.DisplayName, actorName, oldRole, newRole)
}

// RemoveMember removes a member (admin+, bounded by the caller's rank).
func (h *WorkspaceHandler) RemoveMember(c *okapi.Context) error {
	wsID := middlewares.WorkspaceID(c)
	memberUserID, err := strconv.Atoi(c.Param("userID"))
	if err != nil || memberUserID <= 0 {
		return c.AbortBadRequest("invalid user id")
	}
	if err := h.svc.RemoveMember(wsID, middlewares.WorkspaceRole(c), uint(memberUserID)); err != nil {
		return h.mapWorkspaceErr(c, err)
	}
	h.record(c, wsID, "workspace.member_remove", "user", strconv.Itoa(memberUserID))
	return message(c, "member removed")
}

// Invite creates a pending invitation (admin+).
func (h *WorkspaceHandler) Invite(c *okapi.Context, req *InviteRequest) error {
	wsID := middlewares.WorkspaceID(c)
	userID := middlewares.UserID(c)
	raw, inv, err := h.svc.Invite(wsID, middlewares.WorkspaceRole(c), userID, req.Body.Email, models.WorkspaceRole(req.Body.Role))
	if err != nil {
		return h.mapWorkspaceErr(c, err)
	}
	h.record(c, wsID, "workspace.invite", "invitation", strconv.Itoa(int(inv.ID)))
	// Email the invitee an accept link (best-effort, async).
	var wsName, inviterName string
	if ws, err := h.svc.Get(wsID); err == nil {
		wsName = ws.DisplayName
	}
	if inviter, err := h.users.FindByID(userID); err == nil {
		inviterName = inviter.Name
	}
	h.mailer.SendWorkspaceInvitation(inv.Email, wsName, inviterName, string(inv.Role), raw, inv.ExpiresAt)
	out := InvitationCreated{ID: inv.ID, Email: inv.Email, Role: string(inv.Role)}
	if h.mailer != nil && h.mailer.IsConfigured() {
		out.EmailSent = true
	} else {
		out.Token = raw
	}
	return created(c, out)
}

// ListInvitations returns pending invitations (admin+).
func (h *WorkspaceHandler) ListInvitations(c *okapi.Context) error {
	invs, err := h.svc.ListInvitations(middlewares.WorkspaceID(c))
	if err != nil {
		return c.AbortInternalServerError("failed to list invitations", err)
	}
	return ok(c, invs)
}

func (h *WorkspaceHandler) RevokeInvitation(c *okapi.Context) error {
	wsID := middlewares.WorkspaceID(c)
	id, err := strconv.Atoi(c.Param("invitationID"))
	if err != nil || id <= 0 {
		return c.AbortBadRequest("invalid invitation id")
	}
	if err := h.svc.RevokeInvitation(wsID, middlewares.WorkspaceRole(c), uint(id)); err != nil {
		return h.mapWorkspaceErr(c, err)
	}
	h.record(c, wsID, "workspace.invitation_revoke", "invitation", strconv.Itoa(id))
	return message(c, "invitation revoked")
}

// AcceptInvite consumes an invitation token for the authenticated user.
func (h *WorkspaceHandler) AcceptInvite(c *okapi.Context, req *AcceptInviteRequest) error {
	userID := middlewares.UserID(c)
	ws, err := h.svc.Accept(req.Body.Token, userID)
	if err != nil {
		return h.mapWorkspaceErr(c, err)
	}
	h.log.Record(audit.Entry{ActorID: &userID, WorkspaceID: &ws.ID, Action: "workspace.invite_accept", TargetType: "workspace", TargetID: strconv.Itoa(int(ws.ID)), IP: c.RealIP()})
	return ok(c, ws)
}

func (h *WorkspaceHandler) MyInvitations(c *okapi.Context) error {
	invs, err := h.svc.ListInvitationsForEmail(c.GetString("email"))
	if err != nil {
		return c.AbortInternalServerError("failed to list invitations", err)
	}
	return ok(c, invs)
}

// No raw token needed: the invitation must be addressed to the caller's email.
func (h *WorkspaceHandler) AcceptMyInvitation(c *okapi.Context) error {
	userID := middlewares.UserID(c)
	id, err := strconv.Atoi(c.Param("invitationID"))
	if err != nil || id <= 0 {
		return c.AbortBadRequest("invalid invitation id")
	}
	ws, err := h.svc.AcceptByID(uint(id), userID)
	if err != nil {
		return h.mapWorkspaceErr(c, err)
	}
	h.log.Record(audit.Entry{ActorID: &userID, WorkspaceID: &ws.ID, Action: "workspace.invite_accept", TargetType: "workspace", TargetID: strconv.Itoa(int(ws.ID)), IP: c.RealIP()})
	return ok(c, ws)
}

type WorkspaceAuditLogRequest struct {
	Page  int    `query:"page" default:"0" description:"Zero-based page index"`
	Size  int    `query:"size" default:"20" description:"Page size; values outside 1-100 fall back to 20"`
	Order string `query:"order" default:"desc" description:"Sort by time: asc, or anything else for desc"`
	From  string `query:"from" description:"Only entries at or after this time (RFC 3339 or YYYY-MM-DD); unparseable values are ignored"`
	To    string `query:"to" description:"Only entries before this time (RFC 3339, or YYYY-MM-DD for the whole day); unparseable values are ignored"`
}

// AuditLog returns audit entries for the workspace, paginated (page/size).
func (h *WorkspaceHandler) AuditLog(c *okapi.Context, req *WorkspaceAuditLogRequest) error {
	if err := h.ee.Require(enterprise.FlagAuditLog); err != nil {
		return entitlementAbort(c, err)
	}
	wsID := middlewares.WorkspaceID(c)
	page, size, offset := normalizePageParams(req.Page, req.Size)
	from, to := parseTimeParam(req.From, false), parseTimeParam(req.To, true)
	entries, total, err := h.audit.ListByWorkspace(wsID, req.Order, from, to, size, offset)
	if err != nil {
		return c.AbortInternalServerError("failed to list audit log", err)
	}
	return paginated(c, withActors(h.users, entries), total, page, size)
}

type AuditLogDetail struct {
	models.AuditLog
	ActorName  string `json:"actor_name,omitempty"`
	ActorEmail string `json:"actor_email,omitempty"`
	// ActorKind is "service" when a service account performed the action.
	ActorKind string `json:"actor_kind,omitempty"`
}

func (h *WorkspaceHandler) GetAuditLog(c *okapi.Context) error {
	if err := h.ee.Require(enterprise.FlagAuditLog); err != nil {
		return entitlementAbort(c, err)
	}
	wsID := middlewares.WorkspaceID(c)
	id, err := strconv.Atoi(c.Param("auditID"))
	if err != nil || id <= 0 {
		return c.AbortBadRequest("invalid audit id")
	}
	entry, err := h.audit.FindByID(uint(id))
	if err != nil {
		return c.AbortNotFound("audit entry not found")
	}
	// Don't leak entries from other workspaces.
	if entry.WorkspaceID == nil || *entry.WorkspaceID != wsID {
		return c.AbortNotFound("audit entry not found")
	}
	detail := AuditLogDetail{AuditLog: *entry}
	if entry.ActorID != nil {
		if u, err := h.users.FindByID(*entry.ActorID); err == nil {
			detail.ActorName, detail.ActorEmail, detail.ActorKind = u.Name, u.Email, u.Kind
		}
	}
	return ok(c, detail)
}

func (h *WorkspaceHandler) record(c *okapi.Context, wsID uint, action, targetType, targetID string) {
	actor := middlewares.UserID(c)
	h.log.Record(audit.Entry{ActorID: &actor, WorkspaceID: &wsID, Action: action, TargetType: targetType, TargetID: targetID, IP: c.RealIP()})
}

func (h *WorkspaceHandler) mapWorkspaceErr(c *okapi.Context, err error) error {
	switch {
	case errors.Is(err, workspace.ErrLastOwner):
		return c.AbortWithError(409, err)
	case errors.Is(err, workspace.ErrWorkspaceLimitReached), errors.Is(err, workspace.ErrOrgWorkspaceLimitReached):
		return c.AbortWithError(403, err)
	case errors.Is(err, workspace.ErrAlreadyMember), errors.Is(err, workspace.ErrInvitePending):
		return c.AbortWithError(409, err)
	case errors.Is(err, workspace.ErrInvalidInvite):
		return c.AbortBadRequest("invalid or expired invitation")
	case errors.Is(err, workspace.ErrInvitationNotFound):
		return c.AbortNotFound(err.Error())
	case errors.Is(err, workspace.ErrInvalidRole):
		return c.AbortBadRequest("invalid role")
	case errors.Is(err, workspace.ErrServiceAccountOwner):
		return c.AbortBadRequest(err.Error())
	case errors.Is(err, workspace.ErrOutranked), errors.Is(err, workspace.ErrRoleAboveSelf),
		errors.Is(err, workspace.ErrSystemMembership), errors.Is(err, workspace.ErrSystemRoleFloor):
		return c.AbortForbidden(err.Error(), err)
	default:
		return c.AbortInternalServerError("workspace operation failed", err)
	}
}
