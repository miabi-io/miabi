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

package route

import (
	"context"
	"sync"

	"github.com/jkaninda/logger"
	"github.com/miabi-io/miabi/internal/models"
)

// maxDNSRuns bounds concurrent reconciles: a cluster-wide resync must not burst a rate-limited provider API.
const maxDNSRuns = 4

// appDNSRuns keeps one background DNS reconcile per app; a request made while one runs is folded into a rerun.
type appDNSRuns struct {
	mu      sync.Mutex
	running map[uint]bool
	again   map[uint]bool
	slots   chan struct{}
	wg      sync.WaitGroup
}

// scheduleAppDNS runs off the request path: provider APIs are slow and the gateway must not wait on them.
func (s *Service) scheduleAppDNS(workspaceID, appID uint) {
	if s.dnsAddr == nil || appID == 0 {
		return
	}
	r := &s.dnsRuns
	r.mu.Lock()
	if r.running == nil {
		r.running, r.again, r.slots = map[uint]bool{}, map[uint]bool{}, make(chan struct{}, maxDNSRuns)
	}
	if r.running[appID] {
		r.again[appID] = true
		r.mu.Unlock()
		return
	}
	r.running[appID] = true
	slots := r.slots
	r.wg.Add(1)
	r.mu.Unlock()
	go func() {
		defer r.wg.Done()
		for {
			slots <- struct{}{}
			s.reconcileAppDNSNow(context.Background(), workspaceID, appID)
			<-slots
			r.mu.Lock()
			if r.again[appID] {
				delete(r.again, appID)
				r.mu.Unlock()
				continue
			}
			delete(r.running, appID)
			r.mu.Unlock()
			return
		}
	}()
}

func (s *Service) waitAppDNS() { s.dnsRuns.wg.Wait() }

// reconcileAppDNSNow reads the app's routes at run time, so a run never applies a superseded set; a deleted app loses its records.
func (s *Service) reconcileAppDNSNow(ctx context.Context, workspaceID, appID uint) {
	var (
		hosts  []string
		target models.PublicAddress
	)
	if app, err := s.apps.FindByID(appID); err == nil {
		workspaceID = app.WorkspaceID
		if routes, err := s.routes.ListByApp(appID); err == nil {
			hosts, target = routedHosts(routes), s.dnsTarget(app)
		} else {
			logger.Warn("dns app-address: list routes failed", "app", appID, "error", err)
			return
		}
	}
	if err := s.dnsAddr.ReconcileAppAddresses(ctx, workspaceID, appID, hosts, target); err != nil {
		logger.Warn("dns app-address reconcile failed", "app", appID, "error", err)
	}
}
