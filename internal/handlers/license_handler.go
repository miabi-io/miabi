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
	"strings"
	"time"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/enterprise"
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/services/audit"
)

const nearingExpiryWindow = 30 * 24 * time.Hour

// In Community the injected EE is the deny-all stub, so install returns 402.
type LicenseHandler struct {
	ee        enterprise.EE
	planCount func() int64
	installID string // this deployment's stable Install ID ("Your Install ID")
	audit     *audit.Logger
}

func NewLicenseHandler(ee enterprise.EE, planCount func() int64, installID string, auditLog *audit.Logger) *LicenseHandler {
	return &LicenseHandler{ee: ee, planCount: planCount, installID: installID, audit: auditLog}
}

// PlanUsage reports the plan-catalog size against the edition cap (-1 = unlimited).
type PlanUsage struct {
	Used  int64 `json:"used"`
	Limit int   `json:"limit"`
}

// NodeAllowanceUsage is the licence's soft node allowance; Limit -1 means the licence sets none.
type NodeAllowanceUsage struct {
	Used         int        `json:"used"`
	Limit        int        `json:"limit"`
	OverSince    *time.Time `json:"over_since,omitempty"`
	ReadOnlyFrom *time.Time `json:"read_only_from,omitempty"`
}

type LicenseView struct {
	enterprise.Entitlements
	// Distinct from Entitlements.InstallID, which is the id a license is bound to.
	InstanceInstallID string             `json:"instance_install_id"`
	PlanUsage         PlanUsage          `json:"plan_usage"`
	NodeAllowance     NodeAllowanceUsage `json:"node_allowance"`
	Warnings          []string           `json:"warnings"`
}

type InstallLicenseRequest struct {
	Body InstallLicenseRequestBody `json:"body"`
}

type InstallLicenseRequestBody struct {
	Token string `json:"token" required:"true"`
}

func (h *LicenseHandler) view() LicenseView {
	ent := h.ee.Entitlements()
	plans := int64(0)
	if h.planCount != nil {
		plans = h.planCount()
	}
	return LicenseView{
		Entitlements:      ent,
		InstanceInstallID: h.installID,
		PlanUsage:         PlanUsage{Used: plans, Limit: ent.PlanLimit()},
		NodeAllowance:     nodeAllowance(ent),
		Warnings:          warnings(ent),
	}
}

func nodeAllowance(ent enterprise.Entitlements) NodeAllowanceUsage {
	out := NodeAllowanceUsage{Limit: ent.NodeAllowance()}
	if ent.NodeUsage == nil {
		return out
	}
	out.Used = ent.NodeUsage.Count
	if ent.NodeUsage.Over(out.Limit) {
		out.OverSince, out.ReadOnlyFrom = ent.NodeUsage.OverSince, ent.NodeUsage.ReadOnlyFrom()
	}
	return out
}

func warnings(ent enterprise.Entitlements) []string {
	out := []string{}
	if ent.NodeUsage != nil && ent.NodeUsage.Over(ent.NodeAllowance()) && ent.DegradedReason != enterprise.DegradedNodeAllowance {
		out = append(out, "over_node_allowance")
	}
	switch ent.State {
	case "grace":
		out = append(out, "license_grace")
	case "degraded":
		if ent.DegradedReason == enterprise.DegradedNodeAllowance {
			out = append(out, "node_allowance_read_only")
			break
		}
		out = append(out, "license_expired")
	case "valid":
		if ent.NotAfter != nil && time.Until(*ent.NotAfter) < nearingExpiryWindow {
			out = append(out, "nearing_expiry")
		}
	}
	return out
}

// Get returns the current license, entitlements, plan usage, and warnings.
func (h *LicenseHandler) Get(c *okapi.Context) error {
	return ok(c, h.view())
}

type LicenseEntitlements struct {
	Edition string          `json:"edition"`
	Tier    string          `json:"tier,omitempty"`
	State   string          `json:"state"`
	Flags   map[string]bool `json:"flags"`
}

func (h *LicenseHandler) Entitlements(c *okapi.Context) error {
	ent := h.ee.Entitlements()
	return ok(c, LicenseEntitlements{Edition: ent.Edition, Tier: ent.Tier, State: ent.State, Flags: ent.Flags})
}

type LicenseHealth struct {
	State         string             `json:"state"`
	Edition       string             `json:"edition"`
	NodeAllowance NodeAllowanceUsage `json:"node_allowance"`
	Warnings      []string           `json:"warnings"`
}

// Health returns just the warnings list (drives the global UI banner).
func (h *LicenseHandler) Health(c *okapi.Context) error {
	ent := h.ee.Entitlements()
	return ok(c, LicenseHealth{State: ent.State, Edition: ent.Edition, NodeAllowance: nodeAllowance(ent), Warnings: warnings(ent)})
}

func (h *LicenseHandler) Install(c *okapi.Context, req *InstallLicenseRequest) error {
	token := strings.TrimSpace(req.Body.Token)
	if token == "" {
		return c.AbortBadRequest("license token is required")
	}
	ent, err := h.ee.Install(c.Request().Context(), token, requestHost(c))
	if err != nil {
		if resp := entitlementAbort(c, err); resp != nil {
			return resp
		}
		return c.AbortBadRequest("invalid license token", err)
	}
	actor := middlewares.UserID(c)
	h.audit.Record(audit.Entry{
		ActorID: &actor, Action: "admin.license.install", TargetType: "license", TargetID: ent.LicenseID,
		IP: c.RealIP(), Metadata: map[string]any{"edition": ent.Edition, "customer": ent.Customer},
	})
	return h.Get(c)
}

// Honors X-Forwarded-Host (first value); normalization to a bare hostname happens downstream.
func requestHost(c *okapi.Context) string {
	r := c.Request()
	host := r.Host
	if fwd := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); fwd != "" {
		host = fwd
	}
	if i := strings.IndexByte(host, ','); i >= 0 {
		host = strings.TrimSpace(host[:i])
	}
	return host
}

// Delete removes the installed license, reverting to Community.
func (h *LicenseHandler) Delete(c *okapi.Context) error {
	prev := h.ee.Entitlements()
	if err := h.ee.Remove(c.Request().Context()); err != nil {
		if resp := entitlementAbort(c, err); resp != nil {
			return resp
		}
		return c.AbortInternalServerError("failed to remove license", err)
	}
	actor := middlewares.UserID(c)
	h.audit.Record(audit.Entry{
		ActorID: &actor, Action: "admin.license.remove", TargetType: "license", TargetID: prev.LicenseID,
		IP: c.RealIP(), Metadata: map[string]any{"edition": prev.Edition},
	})
	return message(c, "license removed")
}
