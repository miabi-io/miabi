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
	"fmt"
	"strconv"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/appref"
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/application"
	"github.com/miabi-io/miabi/internal/services/audit"
	"github.com/miabi-io/miabi/internal/services/placement"
	"github.com/miabi-io/miabi/internal/services/stack"
)

type StackHandler struct {
	svc    *stack.Service
	audit  *audit.Logger
	placer *Placer
}

func NewStackHandler(svc *stack.Service, auditLog *audit.Logger) *StackHandler {
	return &StackHandler{svc: svc, audit: auditLog}
}

// SetPlacer wires location placement for stack creates.
func (h *StackHandler) SetPlacer(p *Placer) { h.placer = p }

type CreateStackRequest struct {
	Body CreateStackRequestBody `json:"body"`
}

type CreateStackRequestBody struct {
	Name        string `json:"name" required:"true"` // desired unique slug handle
	DisplayName string `json:"display_name"`         // free-text label (defaults to name)
	Description string `json:"description"`
	// Location is where the stack's members run; empty uses the workspace's default location.
	Location string `json:"location"`
}

type UpdateStackRequest struct {
	Body UpdateStackRequestBody `json:"body"`
}

type UpdateStackRequestBody struct {
	// Accepted so whole-object PATCHes keep working; a different name is refused with 409, not ignored.
	Name        *string `json:"name"`
	DisplayName *string `json:"display_name"`
	Description *string `json:"description"`
}

type SetStackEnvVarRequest struct {
	Body SetStackEnvVarRequestBody `json:"body"`
}

type SetStackEnvVarRequestBody struct {
	Key      string `json:"key" required:"true"`
	Value    string `json:"value"`
	IsSecret bool   `json:"is_secret"`
}

type ImportStackRequest struct {
	Body ImportStackRequestBody `json:"body"`
}

type ImportStackRequestBody struct {
	Name    string `json:"name" required:"true"`
	Compose string `json:"compose" required:"true"`
	// Env is the .env beside the Compose file: it fills ${VAR} references and env_file: .env.
	Env string `json:"env"`
	// Location is where the stack and everything it imports run; empty uses the workspace's default.
	Location string `json:"location"`
}

type StackListItem struct {
	models.Stack
	AppCount int64              `json:"app_count"`
	Status   stack.StatusCounts `json:"status"`
}

func (h *StackHandler) Create(c *okapi.Context, req *CreateStackRequest) error {
	wsID := middlewares.WorkspaceID(c)
	placed, err := h.placer.place(c, placement.Request{Location: req.Body.Location, Service: true})
	if err != nil {
		if a := placementAbort(c, err); a != nil {
			return a
		}
		return c.AbortInternalServerError("failed to place the stack", err)
	}
	st, err := h.svc.Create(c.Request().Context(), wsID, stack.Input{
		Name: req.Body.Name, DisplayName: req.Body.DisplayName, Description: req.Body.Description, ClusterID: placed.ClusterID,
	})
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "stack.create", st.ID)
	return created(c, st)
}

type ListStacksRequest struct {
	Sort string `query:"sort" enum:"name,-name,apps,-apps,status,-status,created_at,-created_at" description:"Order by this field, - prefixed for descending; absent keeps newest first"`
}

func (h *StackHandler) List(c *okapi.Context, req *ListStacksRequest) error {
	wsID := middlewares.WorkspaceID(c)
	stacks, err := h.svc.List(wsID)
	if err != nil {
		return c.AbortInternalServerError("failed to list stacks", err)
	}
	items := make([]StackListItem, 0, len(stacks))
	for i := range stacks {
		count, _ := h.svc.AppCount(stacks[i].ID)
		status, _ := h.svc.AggregateStatus(stacks[i].ID)
		items = append(items, StackListItem{Stack: stacks[i], AppCount: count, Status: status})
	}
	if !sortList(c, items, req.Sort, stackSortFields) {
		return nil
	}
	return ok(c, items)
}

func (h *StackHandler) Get(c *okapi.Context) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid stack id")
	}
	st, err := h.svc.Get(middlewares.WorkspaceID(c), id)
	if err != nil {
		return h.mapErr(c, err)
	}
	return ok(c, st)
}

func (h *StackHandler) Update(c *okapi.Context, req *UpdateStackRequest) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid stack id")
	}
	wsID := middlewares.WorkspaceID(c)
	st, err := h.svc.Update(wsID, id, stack.UpdateInput{
		Name:        req.Body.Name,
		DisplayName: req.Body.DisplayName,
		Description: req.Body.Description,
	})
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "stack.update", st.ID)
	return ok(c, st)
}

type StackDeleteRequest struct {
	WithApps bool `query:"with_apps" description:"Also delete the stack's applications; by default they are detached and kept"`
}

type StackRestartRequest struct {
	Rolling bool `query:"rolling" description:"Restart one application at a time, waiting for each to become ready"`
}

type StackImportEnvVarsResponse struct {
	Imported            int `json:"imported"`
	AppsPendingRedeploy int `json:"apps_pending_redeploy"`
}

func (h *StackHandler) Delete(c *okapi.Context, req *StackDeleteRequest) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid stack id")
	}
	wsID := middlewares.WorkspaceID(c)
	withApps := req.WithApps
	if err := h.svc.Delete(c.Request().Context(), wsID, id, withApps); err != nil {
		return h.mapErr(c, err)
	}
	action := "stack.delete"
	if withApps {
		action = "stack.delete_with_apps"
	}
	h.record(c, wsID, action, id)
	return message(c, "stack deleted")
}

func (h *StackHandler) AddApp(c *okapi.Context) error {
	stackID, appID, err := h.stackAppIDs(c)
	if err != nil {
		return c.AbortBadRequest(err.Error())
	}
	wsID := middlewares.WorkspaceID(c)
	st, err := h.svc.AddApp(wsID, stackID, appID)
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "stack.app_add", stackID)
	return ok(c, st)
}

func (h *StackHandler) RemoveApp(c *okapi.Context) error {
	stackID, appID, err := h.stackAppIDs(c)
	if err != nil {
		return c.AbortBadRequest(err.Error())
	}
	wsID := middlewares.WorkspaceID(c)
	st, err := h.svc.RemoveApp(wsID, stackID, appID)
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "stack.app_remove", stackID)
	return ok(c, st)
}

func (h *StackHandler) Start(c *okapi.Context) error { return h.lifecycle(c, stack.ActionStart, false) }
func (h *StackHandler) Stop(c *okapi.Context) error  { return h.lifecycle(c, stack.ActionStop, false) }
func (h *StackHandler) Restart(c *okapi.Context, req *StackRestartRequest) error {
	return h.lifecycle(c, stack.ActionRestart, req.Rolling)
}

func (h *StackHandler) lifecycle(c *okapi.Context, action stack.Action, rolling bool) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid stack id")
	}
	wsID := middlewares.WorkspaceID(c)
	results, err := h.svc.Lifecycle(c.Request().Context(), wsID, id, action, rolling)
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "stack."+string(action), id)
	return ok(c, results)
}

// DeployAll enqueues a deploy for every app in the stack.
func (h *StackHandler) DeployAll(c *okapi.Context) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid stack id")
	}
	wsID := middlewares.WorkspaceID(c)
	results, err := h.svc.DeployAll(wsID, id)
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "stack.deploy", id)
	return ok(c, results)
}

func (h *StackHandler) DeployOutdated(c *okapi.Context) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid stack id")
	}
	wsID := middlewares.WorkspaceID(c)
	results, err := h.svc.DeployOutdated(wsID, id)
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "stack.deploy_outdated", id)
	return ok(c, results)
}

// A shared env var is only live once each member application is redeployed.
func staleMsg(base string, apps int) string {
	switch apps {
	case 0:
		return base
	case 1:
		return base + " — 1 app needs a redeploy"
	default:
		return fmt.Sprintf("%s — %d apps need a redeploy", base, apps)
	}
}

// Events returns the stack's combined application activity feed.
func (h *StackHandler) Events(c *okapi.Context) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid stack id")
	}
	events, err := h.svc.Events(middlewares.WorkspaceID(c), id, 30)
	if err != nil {
		return h.mapErr(c, err)
	}
	return ok(c, events)
}

// ListEnvVars returns the stack's shared environment variables.
func (h *StackHandler) ListEnvVars(c *okapi.Context) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid stack id")
	}
	vars, err := h.svc.ListEnvVars(middlewares.WorkspaceID(c), id)
	if err != nil {
		return h.mapErr(c, err)
	}
	return ok(c, vars)
}

// SetEnvVar upserts a shared environment variable on the stack.
func (h *StackHandler) SetEnvVar(c *okapi.Context, req *SetStackEnvVarRequest) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid stack id")
	}
	wsID := middlewares.WorkspaceID(c)
	if err := appref.ValidateFields(req.Body.Value); err != nil {
		return c.AbortBadRequest(err.Error())
	}
	stale, err := h.svc.SetEnvVar(wsID, id, req.Body.Key, req.Body.Value, req.Body.IsSecret)
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "stack.env_set", id)
	return message(c, staleMsg("environment variable set", stale))
}

// ImportEnvVars bulk-upserts the stack's shared env vars from a .env block.
func (h *StackHandler) ImportEnvVars(c *okapi.Context, req *ImportEnvVarsRequest) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid stack id")
	}
	wsID := middlewares.WorkspaceID(c)
	if err := appref.ValidateFields(req.Body.Content); err != nil {
		return c.AbortBadRequest(err.Error())
	}
	n, stale, err := h.svc.ImportEnvVars(wsID, id, req.Body.Content, req.Body.IsSecret)
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "stack.env_import", id)
	return ok(c, StackImportEnvVarsResponse{Imported: n, AppsPendingRedeploy: stale})
}

// Admin-only and audited: a secret that can never be read back is write-only storage, not a secret store.
func (h *StackHandler) RevealEnvVar(c *okapi.Context) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid stack id")
	}
	wsID := middlewares.WorkspaceID(c)
	key := c.Param("key")
	val, err := h.svc.RevealEnvVar(wsID, id, key)
	if err != nil {
		if errors.Is(err, stack.ErrEnvVarNotFound) {
			return c.AbortNotFound("environment variable not found")
		}
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "stack.env_reveal", id)
	return ok(c, RevealedEnvVar{Key: key, Value: val})
}

// DeleteEnvVar removes a shared environment variable from the stack.
func (h *StackHandler) DeleteEnvVar(c *okapi.Context) error {
	id, err := h.id(c)
	if err != nil {
		return c.AbortBadRequest("invalid stack id")
	}
	wsID := middlewares.WorkspaceID(c)
	stale, err := h.svc.DeleteEnvVar(wsID, id, c.Param("key"))
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "stack.env_delete", id)
	return message(c, staleMsg("environment variable removed", stale))
}

// Import creates a stack and its apps from a docker-compose file.
func (h *StackHandler) Import(c *okapi.Context, req *ImportStackRequest) error {
	wsID := middlewares.WorkspaceID(c)
	placed, err := h.placer.place(c, placement.Request{Location: req.Body.Location})
	if err != nil {
		if a := placementAbort(c, err); a != nil {
			return a
		}
		return c.AbortInternalServerError("failed to place the stack", err)
	}
	result, err := h.svc.ImportCompose(c.Request().Context(), wsID, middlewares.UserID(c), req.Body.Name, req.Body.Compose, req.Body.Env,
		stack.ImportPlacement{ClusterID: placed.ClusterID, ServerID: placed.ServerID})
	if err != nil {
		return h.mapErr(c, err)
	}
	h.record(c, wsID, "stack.import", result.Stack.ID)
	return created(c, result)
}

func (h *StackHandler) id(c *okapi.Context) (uint, error) {
	id, err := resolveID(c.Param("stackID"), h.svc.IDByUID)
	if err != nil {
		return 0, errors.New("invalid stack id")
	}
	return id, nil
}

func (h *StackHandler) stackAppIDs(c *okapi.Context) (uint, uint, error) {
	stackID, err := h.id(c)
	if err != nil {
		return 0, 0, err
	}
	appID, err := appParamInt(c)
	if err != nil || appID <= 0 {
		return 0, 0, errors.New("invalid app id")
	}
	return stackID, uint(appID), nil
}

func (h *StackHandler) record(c *okapi.Context, wsID uint, action string, id uint) {
	actor := middlewares.UserID(c)
	h.audit.Record(audit.Entry{ActorID: &actor, WorkspaceID: &wsID, Action: action, TargetType: "stack", TargetID: strconv.Itoa(int(id)), IP: c.RealIP()})
}

func (h *StackHandler) mapErr(c *okapi.Context, err error) error {
	switch {
	case errors.Is(err, stack.ErrNameTaken), errors.Is(err, stack.ErrAppInOtherStack),
		errors.Is(err, stack.ErrNameImmutable), errors.Is(err, stack.ErrAppsRunning), errors.Is(err, application.ErrAppRunning):
		return c.AbortWithError(409, err)
	case errors.Is(err, stack.ErrNameRequired), errors.Is(err, stack.ErrKeyRequired), errors.Is(err, stack.ErrComposeInvalid):
		return c.AbortBadRequest(err.Error())
	case errors.Is(err, stack.ErrNotFound):
		return c.AbortNotFound("stack not found")
	case errors.Is(err, stack.ErrAppNotFound):
		return c.AbortNotFound("application not found")
	default:
		return c.AbortInternalServerError("stack operation failed", err)
	}
}
