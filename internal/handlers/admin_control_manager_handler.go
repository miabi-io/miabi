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
	"net/http"
	"sync"
	"time"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/controlmanager"
)

type userFinder interface {
	FindByID(id uint) (*models.User, error)
}

type workspaceFinder interface {
	FindByID(id uint) (*models.Workspace, error)
}

type serverFinder interface {
	FindByID(id uint) (*models.Server, error)
}

type clusterFinder interface {
	FindByID(id uint) (*models.Cluster, error)
}

// AdminControlManagerHandler reports what the control manager found.
type AdminControlManagerHandler struct {
	svc        *controlmanager.Service
	users      userFinder
	workspaces workspaceFinder
	servers    serverFinder
	clusters   clusterFinder

	notifier workspaceNotifier
	auditor  auditRecorder
	history  auditHistory
	// Per finding key, so one button press per workload reaches the inbox rather than a burst.
	notifyMu   sync.Mutex
	notifiedAt map[string]time.Time
}

func NewAdminControlManagerHandler(svc *controlmanager.Service, users userFinder, workspaces workspaceFinder, servers serverFinder, clusters clusterFinder) *AdminControlManagerHandler {
	return &AdminControlManagerHandler{svc: svc, users: users, workspaces: workspaces, servers: servers, clusters: clusters}
}

type FindingWorkspace struct {
	ID          uint   `json:"id"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name,omitempty"`
	OwnerName   string `json:"owner_name,omitempty"`
}

type FindingPlace struct {
	ID   uint   `json:"id"`
	Name string `json:"name"`
}

// Names only: the platform admin is not a workspace member, so nothing from inside the workload is shown.
type FindingDetailResponse struct {
	controlmanager.FindingDetail
	Workspace *FindingWorkspace `json:"workspace,omitempty"`
	Node      *FindingPlace     `json:"node,omitempty"`
	Cluster   *FindingPlace     `json:"cluster,omitempty"`
	History   []FindingAction   `json:"history"`
	// NotifiedAt is the last time the workspace was told about this finding from this page.
	NotifiedAt *time.Time `json:"notified_at,omitempty"`
}

type FindingDetailRequest struct {
	Key string `path:"key" description:"Finding key from the report, e.g. app:18"`
}

func (h *AdminControlManagerHandler) Detail(c *okapi.Context, req *FindingDetailRequest) error {
	d, err := h.svc.Detail(c.Request().Context(), req.Key)
	switch {
	case errors.Is(err, controlmanager.ErrFindingGone):
		return c.AbortNotFound(err.Error())
	case errors.Is(err, controlmanager.ErrNoSweep):
		return c.AbortWithError(http.StatusConflict, err)
	case err != nil:
		return c.AbortInternalServerError("failed to read the finding", err)
	}
	out := FindingDetailResponse{FindingDetail: d}
	if d.WorkspaceID != 0 {
		if ws, err := h.workspaces.FindByID(d.WorkspaceID); err == nil {
			out.Workspace = &FindingWorkspace{ID: ws.ID, Name: ws.Name, DisplayName: ws.DisplayName}
			if u, err := h.users.FindByID(ws.OwnerID); err == nil {
				out.Workspace.OwnerName = u.Name
				if u.Name == "" {
					out.Workspace.OwnerName = u.Username
				}
			}
		}
	}
	out.History = h.findingHistory(d.Finding)
	out.NotifiedAt = h.lastNotified(d.Key)
	if d.Kind == "service" && d.ClusterID != 0 {
		if cl, err := h.clusters.FindByID(d.ClusterID); err == nil {
			out.Cluster = &FindingPlace{ID: cl.ID, Name: cl.Label()}
		}
	} else if d.ServerID != 0 {
		if srv, err := h.servers.FindByID(d.ServerID); err == nil {
			out.Node = &FindingPlace{ID: srv.ID, Name: srv.Label()}
		}
	}
	return ok(c, out)
}

type RestoreFindingsRequest struct {
	Body struct {
		Keys []string `json:"keys" description:"Finding keys from the report; empty restores every confirmed finding with a recommended action"`
	} `json:"body"`
}

type RestoreFindingsResponse struct {
	Results []controlmanager.ManualResult `json:"results"`
}

func (h *AdminControlManagerHandler) Restore(c *okapi.Context, req *RestoreFindingsRequest) error {
	by := controlmanager.Actor{UserID: middlewares.UserID(c), Name: "a platform admin"}
	if u, err := h.users.FindByID(by.UserID); err == nil && u.Username != "" {
		by.Name = u.Username
	}
	res, err := h.svc.Restore(c.Request().Context(), req.Body.Keys, by)
	if errors.Is(err, controlmanager.ErrNoSweep) {
		return c.AbortWithError(http.StatusConflict, err)
	}
	if err != nil {
		return c.AbortInternalServerError("failed to restore workloads", err)
	}
	return ok(c, RestoreFindingsResponse{Results: res})
}

// A standby control plane never sweeps, so it reports no sweep.
func (h *AdminControlManagerHandler) Status(c *okapi.Context) error {
	return ok(c, h.svc.Status())
}
