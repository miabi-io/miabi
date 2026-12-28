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

package proxyguard

import (
	"errors"

	"github.com/miabi-io/miabi/internal/models"
)

type workspaceFinder interface {
	FindByID(id uint) (*models.Workspace, error)
}

type serverLister interface {
	List() ([]models.Server, error)
}

// Policy decides which apps may be on an isolated node's proxy network.
type Policy struct {
	servers    serverLister
	workspaces workspaceFinder
}

func NewPolicy(servers serverLister, workspaces workspaceFinder) *Policy {
	return &Policy{servers: servers, workspaces: workspaces}
}

// CheckRouted refuses NET_RAW and NET_ADMIN on isolated nodes: either one can redirect the gateway's traffic.
func (p *Policy) CheckRouted(app *models.Application) error {
	capability := models.NetworkForgingCapability(app.AddCapabilities)
	// A service app is reached over the ingress overlay, which the filter does not cover.
	if capability == "" || app.RuntimeKind == models.RuntimeService {
		return nil
	}
	servers, err := p.servers.List()
	if err != nil {
		return err
	}
	for i := range servers {
		if servers[i].ProxyIsolationEnabled && mayRunOn(app, &servers[i]) {
			return p.refuse(app, capability)
		}
	}
	return nil
}

func (p *Policy) refuse(app *models.Application, capability string) error {
	ws, err := p.workspaces.FindByID(app.WorkspaceID)
	if err != nil {
		return errors.Join(errors.New("check the app's workspace"), err)
	}
	// The system workspace's members are platform admins, who control the host anyway.
	if ws.System {
		return nil
	}
	return &models.RoutedCapabilityError{Capability: capability}
}

// The scheduler can place a replicated app on any node of its cluster.
func mayRunOn(app *models.Application, srv *models.Server) bool {
	if app.ServerID == srv.ID || (app.ServerID == 0 && srv.IsLocal) {
		return true
	}
	return app.Replicated() && app.ClusterID == srv.ClusterID
}
