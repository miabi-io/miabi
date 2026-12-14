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
	"slices"
	"strconv"
	"strings"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/enterprise"
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/audit"
	"github.com/miabi-io/miabi/internal/storage/repositories"
)

// PlanHandler manages the plan catalog and workspace assignment (platform admin).
type PlanHandler struct {
	repo       *repositories.PlanRepository
	overrides  *repositories.WorkspaceQuotaRepository
	workspaces *repositories.WorkspaceRepository
	sizes      *repositories.DatabaseSizeRepository
	runners    *repositories.RunnerRepository
	ee         enterprise.EE
	audit      *audit.Logger
	onChange   func()
}

// OnChange runs after every plan or override change, so caches of resolved limits can drop them.
func (h *PlanHandler) OnChange(f func()) { h.onChange = f }

func NewPlanHandler(repo *repositories.PlanRepository, overrides *repositories.WorkspaceQuotaRepository, workspaces *repositories.WorkspaceRepository, sizes *repositories.DatabaseSizeRepository, runners *repositories.RunnerRepository, ee enterprise.EE, auditLog *audit.Logger) *PlanHandler {
	return &PlanHandler{repo: repo, overrides: overrides, workspaces: workspaces, sizes: sizes, runners: runners, ee: ee, audit: auditLog}
}

// PlanBody carries every settable plan field. Limits use -1 = unlimited, 0 = none.
type PlanBody struct {
	Name                      string `json:"name"`
	Description               string `json:"description"`
	IsDefault                 bool   `json:"is_default"`
	IsActive                  bool   `json:"is_active"`
	MaxApps                   int    `json:"max_apps" min:"-1"`
	MaxDatabaseInstances      int    `json:"max_database_instances" min:"-1"`
	MaxCronJobs               int    `json:"max_cron_jobs" min:"-1"`
	MaxVolumes                int    `json:"max_volumes" min:"-1"`
	MaxNetworks               int    `json:"max_networks" min:"-1"`
	MaxAPIKeys                int    `json:"max_api_keys" min:"-1"`
	MaxMembers                int    `json:"max_members" min:"-1"`
	MaxDatabasesPerInstance   int    `json:"max_databases_per_instance" min:"-1"`
	MaxCPUCores               int    `json:"max_cpu_cores" min:"-1"`
	MaxMemoryMB               int    `json:"max_memory_mb" min:"-1"`
	MaxDatabaseInstanceSizeMB int    `json:"max_database_instance_size_mb" min:"-1"`
	MaxStorageMB              int    `json:"max_storage_mb" min:"-1"`
	MaxRunners                int    `json:"max_runners" min:"-1"`
	// The database budget. Omitted keeps the stored value, or unlimited on create, so older clients leave it alone.
	MaxDatabaseCPUCores *int `json:"max_database_cpu_cores" min:"-1"`
	MaxDatabaseMemoryMB *int `json:"max_database_memory_mb" min:"-1"`
	MaxGPUs             int  `json:"max_gpus" min:"-1"`
	// Null follows the platform per-workspace registry quota.
	MaxRegistryStorageMB      *int `json:"max_registry_storage_mb" min:"-1"`
	AllowCustomTLS            bool `json:"allow_custom_tls"`
	AllowPrivilegedHostMounts bool `json:"allow_privileged_host_mounts"`
	AllowShellExec            bool `json:"allow_shell_exec"`
	AllowSharedStorage        bool `json:"allow_shared_storage"`
	AllowDNSProviders         bool `json:"allow_dns_providers"`
	AllowCustomLabels         bool `json:"allow_custom_labels"`
	AllowPlatformRunners      bool `json:"allow_platform_runners"`
	AllowCustomBuilder        bool `json:"allow_custom_builder"`
	AllowGPU                  bool `json:"allow_gpu"`
	// AllowServiceRuntime omitted keeps the stored value, or allowed on create, so older clients leave it alone.
	AllowServiceRuntime *bool `json:"allow_service_runtime"`
	// Omitted keeps the stored value (none and off on create).
	DefaultCPUMillicores   *int   `json:"default_cpu_millicores" min:"0"`
	DefaultMemoryMB        *int   `json:"default_memory_mb" min:"0"`
	RequireResourceLimits  *bool  `json:"require_resource_limits"`
	SecurityProfile        string `json:"security_profile" enum:"default,restricted"`
	AllowOfficialImageUser bool   `json:"allow_official_image_user"` // exempt official-template apps from the restricted UID
	// Placement binds the plan to locations and a node pool (Enterprise placement_policy).
	Placement models.PlanPlacement `json:"placement"`
	// The first size is the default; omitted keeps the stored list.
	DatabaseSizes *[]uint `json:"database_sizes"`
	// Empty offers every class; omitted keeps the stored values.
	StorageClasses      *[]string `json:"storage_classes"`
	DefaultStorageClass *string   `json:"default_storage_class"`
	// Empty offers the whole pool; omitted keeps the stored list.
	PlatformRunners *[]string `json:"platform_runners"`
}

type CreatePlanRequest struct {
	Body CreatePlanRequestBody `json:"body"`
}

type CreatePlanRequestBody struct {
	PlanBody
	Name string `json:"name" required:"true"`
}

type UpdatePlanRequest struct {
	Body UpdatePlanRequestBody `json:"body"`
}

type UpdatePlanRequestBody struct {
	PlanBody
}

type AssignWorkspacePlanRequest struct {
	Body AssignWorkspacePlanRequestBody `json:"body"`
}

type AssignWorkspacePlanRequestBody struct {
	PlanID *uint `json:"plan_id"` // null clears the assignment (falls back to default)
}

// 409 rather than 403: the caller is authorized, but this row is not theirs to change that way.
var (
	errSystemPlanDelete  = errors.New("the platform's system plan cannot be deleted; it is pinned to the system workspace")
	errSystemPlanRename  = errors.New("the platform's system plan cannot be renamed; it is resolved by name")
	errSystemPlanDefault = errors.New("the platform's system plan cannot be the default; unassigned workspaces would get unlimited resources")
	errSystemPlanAssign  = errors.New("the platform's system plan cannot be assigned to a workspace; it grants unlimited resources and every capability")
)

// Limits stay editable; the name is how pinUnlimitedPlan finds it, and as default it would grant unlimited.
func systemPlanEdit(p *models.Plan, newName string, makeDefault bool) error {
	if p == nil || !p.System {
		return nil
	}
	if newName != "" && newName != p.Name {
		return errSystemPlanRename
	}
	if makeDefault {
		return errSystemPlanDefault
	}
	return nil
}

// Uses RequireMutable so a degraded license keeps an existing value read-only.
func (h *PlanHandler) guardSecurityProfile(securityProfile string) error {
	if models.NormalizeSecurityProfile(securityProfile) == models.SecurityProfileRestricted {
		return h.ee.RequireMutable(enterprise.FlagSecurityProfile)
	}
	return nil
}

func (b PlanBody) apply(p *models.Plan) {
	p.Name = b.Name
	p.Description = b.Description
	p.IsActive = b.IsActive
	p.MaxApps = b.MaxApps
	p.MaxDatabaseInstances = b.MaxDatabaseInstances
	p.MaxCronJobs = b.MaxCronJobs
	p.MaxVolumes = b.MaxVolumes
	p.MaxNetworks = b.MaxNetworks
	p.MaxAPIKeys = b.MaxAPIKeys
	p.MaxMembers = b.MaxMembers
	p.MaxDatabasesPerInstance = b.MaxDatabasesPerInstance
	p.MaxCPUCores = b.MaxCPUCores
	p.MaxMemoryMB = b.MaxMemoryMB
	p.MaxDatabaseInstanceSizeMB = b.MaxDatabaseInstanceSizeMB
	p.MaxStorageMB = b.MaxStorageMB
	p.MaxRunners = b.MaxRunners
	p.MaxGPUs = b.MaxGPUs
	if b.MaxDatabaseCPUCores != nil {
		p.MaxDatabaseCPUCores = *b.MaxDatabaseCPUCores
	}
	if b.MaxDatabaseMemoryMB != nil {
		p.MaxDatabaseMemoryMB = *b.MaxDatabaseMemoryMB
	}
	// The system plan never follows the platform quota, which could block the system workspace's pushes.
	if b.MaxRegistryStorageMB != nil || !p.System {
		p.MaxRegistryStorageMB = b.MaxRegistryStorageMB
	}
	p.AllowCustomTLS = b.AllowCustomTLS
	p.AllowPrivilegedHostMounts = b.AllowPrivilegedHostMounts
	p.AllowShellExec = b.AllowShellExec
	p.AllowSharedStorage = b.AllowSharedStorage
	p.AllowDNSProviders = b.AllowDNSProviders
	p.AllowCustomLabels = b.AllowCustomLabels
	p.AllowPlatformRunners = b.AllowPlatformRunners
	p.AllowCustomBuilder = b.AllowCustomBuilder
	p.AllowGPU = b.AllowGPU
	if b.AllowServiceRuntime != nil {
		p.AllowServiceRuntime = *b.AllowServiceRuntime
	}
	if b.DefaultCPUMillicores != nil {
		p.DefaultCPUMillicores = *b.DefaultCPUMillicores
	}
	if b.DefaultMemoryMB != nil {
		p.DefaultMemoryMB = *b.DefaultMemoryMB
	}
	if b.RequireResourceLimits != nil {
		p.RequireResourceLimits = *b.RequireResourceLimits
	}
	p.SecurityProfile = models.NormalizeSecurityProfile(b.SecurityProfile)
	p.AllowOfficialImageUser = b.AllowOfficialImageUser
	p.Placement = b.Placement
	if b.DatabaseSizes != nil {
		p.DatabaseSizes = *b.DatabaseSizes
	}
	if b.StorageClasses != nil {
		p.StorageClasses = *b.StorageClasses
	}
	if b.DefaultStorageClass != nil {
		p.DefaultStorageClass = strings.TrimSpace(*b.DefaultStorageClass)
	}
	if b.PlatformRunners != nil {
		p.PlatformRunners = *b.PlatformRunners
	}
}

// Docker refuses anything under 6 MB, and a few MB more is still an instant OOM kill.
const minDefaultMemoryMB = 32

// A default above the plan's own CPU or memory total could never be granted to a single app.
func resourceDefaultsError(p *models.Plan) error {
	switch {
	case p.DefaultMemoryMB > 0 && p.DefaultMemoryMB < minDefaultMemoryMB:
		return fmt.Errorf("the default memory must be at least %d MB", minDefaultMemoryMB)
	case p.DefaultMemoryMB > 0 && p.MaxMemoryMB >= 0 && p.DefaultMemoryMB > p.MaxMemoryMB:
		return fmt.Errorf("the default memory (%d MB) exceeds the plan's memory total (%d MB)", p.DefaultMemoryMB, p.MaxMemoryMB)
	case p.DefaultCPUMillicores > 0 && p.MaxCPUCores >= 0 && p.DefaultCPUMillicores > p.MaxCPUCores*1000:
		return fmt.Errorf("the default CPU (%d millicores) exceeds the plan's CPU total (%d cores)", p.DefaultCPUMillicores, p.MaxCPUCores)
	}
	return nil
}

var errUnknownDatabaseSize = errors.New("the list names a database size that does not exist")

// Clearing or resending an unchanged list is always allowed, so a lapsed license never strands one.
func (h *PlanHandler) checkDatabaseSizes(c *okapi.Context, prev []uint, next *[]uint) error {
	if next == nil || len(*next) == 0 || slices.Equal(prev, *next) {
		return nil
	}
	if err := h.ee.RequireMutable(enterprise.FlagDatabaseSizes); err != nil {
		return entitlementAbort(c, err)
	}
	for _, id := range *next {
		if _, err := h.sizes.FindByID(id); err != nil {
			return c.AbortBadRequest(errUnknownDatabaseSize.Error())
		}
	}
	return nil
}

var errUnknownPlatformRunner = errors.New("the list names a platform runner that does not exist")

// Clearing or resending an unchanged list is always allowed, so a lapsed license never strands one.
func (h *PlanHandler) checkPlatformRunners(c *okapi.Context, prev []string, next *[]string) error {
	if next == nil || len(*next) == 0 || slices.Equal(prev, *next) {
		return nil
	}
	if err := h.ee.RequireMutable(enterprise.FlagPlatformRunners); err != nil {
		return entitlementAbort(c, err)
	}
	if h.runners == nil {
		return nil
	}
	for _, name := range *next {
		// By name, and shared only: a plan offers the platform's pool, never a tenant's own runner.
		if _, err := h.runners.FindSharedByName(name); err != nil {
			return c.AbortBadRequest(errUnknownPlatformRunner.Error())
		}
	}
	return nil
}

var errInvalidPlanPool = errors.New("a pool name is lowercase letters, digits and hyphens (max 32), e.g. pro")

// Clearing or resending an unchanged binding is always allowed, so a lapsed license never strands one.
func (h *PlanHandler) checkPlacement(c *okapi.Context, prev, next models.PlanPlacement) error {
	if next.Pool != "" && !models.ValidPoolName(next.Pool) {
		return c.AbortBadRequest(errInvalidPlanPool.Error())
	}
	samePinning := (next.NodePinning == nil) == (prev.NodePinning == nil) && (next.NodePinning == nil || *next.NodePinning == *prev.NodePinning)
	if (len(next.Locations) == 0 && next.Pool == "" && next.NodePinning == nil) || (next.Pool == prev.Pool && slices.Equal(next.Locations, prev.Locations) && samePinning) {
		return nil
	}
	if err := h.ee.RequireMutable(enterprise.FlagPlacementPolicy); err != nil {
		return entitlementAbort(c, err)
	}
	return nil
}

type PlanListRequest struct {
	Search string `query:"search" description:"Matches name or description"`
	Page   int    `query:"page" default:"0" description:"Zero-based page index"`
	Size   int    `query:"size" default:"20" description:"Page size; values outside 1-100 fall back to 20"`
}

// List returns a paginated, searchable plan catalog.
func (h *PlanHandler) List(c *okapi.Context, req *PlanListRequest) error {
	page, size, offset := normalizePageParams(req.Page, req.Size)
	plans, total, err := h.repo.ListPaged(req.Search, size, offset)
	if err != nil {
		return c.AbortInternalServerError("failed to list plans", err)
	}
	return paginated(c, plans, total, page, size)
}

func (h *PlanHandler) Get(c *okapi.Context) error {
	p, err := h.repo.FindByID(h.id(c))
	if err != nil {
		return c.AbortNotFound("plan not found")
	}
	return ok(c, p)
}

func (h *PlanHandler) Create(c *okapi.Context, req *CreatePlanRequest) error {
	// System plans do not count, and an install predating a lowered cap keeps its old one; see planLimit.
	if lim := h.ee.Entitlements().PlanLimit(); lim >= 0 {
		if n, err := h.repo.Count(); err == nil && n >= int64(lim) {
			return entitlementAbort(c, enterprise.ErrPlanLimitReached)
		}
	}
	body := req.Body.PlanBody
	body.Name = req.Body.Name
	if err := h.guardSecurityProfile(body.SecurityProfile); err != nil {
		return entitlementAbort(c, err)
	}
	if a := h.checkPlacement(c, models.PlanPlacement{}, body.Placement); a != nil {
		return a
	}
	if a := h.checkDatabaseSizes(c, nil, body.DatabaseSizes); a != nil {
		return a
	}
	if a := h.checkPlatformRunners(c, nil, body.PlatformRunners); a != nil {
		return a
	}
	if body.IsDefault {
		_ = h.repo.ClearDefault(nil)
	}
	p := &models.Plan{IsDefault: body.IsDefault, MaxDatabaseCPUCores: models.Unlimited, MaxDatabaseMemoryMB: models.Unlimited,
		AllowServiceRuntime: true}
	body.apply(p)
	if err := resourceDefaultsError(p); err != nil {
		return c.AbortBadRequest(err.Error(), err)
	}
	if err := h.repo.Create(p); err != nil {
		return c.AbortInternalServerError("failed to create plan", err)
	}
	h.record(c, "plan.create", p.ID)
	return created(c, p)
}

func (h *PlanHandler) Update(c *okapi.Context, req *UpdatePlanRequest) error {
	p, err := h.repo.FindByID(h.id(c))
	if err != nil {
		return c.AbortNotFound("plan not found")
	}
	if err := h.guardSecurityProfile(req.Body.SecurityProfile); err != nil {
		return entitlementAbort(c, err)
	}
	if a := h.checkPlacement(c, p.Placement, req.Body.Placement); a != nil {
		return a
	}
	if a := h.checkDatabaseSizes(c, p.DatabaseSizes, req.Body.DatabaseSizes); a != nil {
		return a
	}
	if a := h.checkPlatformRunners(c, p.PlatformRunners, req.Body.PlatformRunners); a != nil {
		return a
	}
	if err := systemPlanEdit(p, req.Body.Name, req.Body.IsDefault); err != nil {
		return c.AbortWithError(409, err)
	}
	if req.Body.IsDefault && !p.IsDefault {
		_ = h.repo.ClearDefault(nil)
	}
	p.IsDefault = req.Body.IsDefault
	system := p.System
	before := *p
	req.Body.PlanBody.apply(p)
	// System is platform bookkeeping, not an operator's choice, and must never become a settable field.
	p.System = system
	if before.ConsoleManaged() {
		p.ManagedBy, p.ExternalKey = before.ManagedBy, before.ExternalKey
		if err := p.KeepConsoleFields(&before); err != nil {
			return c.AbortInternalServerError("failed to update plan", err)
		}
	}
	if err := resourceDefaultsError(p); err != nil {
		return c.AbortBadRequest(err.Error(), err)
	}
	if err := h.repo.Update(p); err != nil {
		return c.AbortInternalServerError("failed to update plan", err)
	}
	h.record(c, "plan.update", p.ID)
	return ok(c, p)
}

type PlanDeleteRequest struct {
	Force bool `query:"force" description:"Delete even when workspaces use the plan; they are unassigned first"`
}

func (h *PlanHandler) Delete(c *okapi.Context, req *PlanDeleteRequest) error {
	id := h.id(c)
	// pinUnlimitedPlan fails soft, so a deleted system plan would silently drop onto default limits.
	if p, err := h.repo.FindByID(id); err == nil && p.System {
		return c.AbortWithError(409, errSystemPlanDelete)
	} else if err == nil && p.ConsoleManaged() {
		return c.AbortWithError(409, errConsoleManaged)
	}
	n, _ := h.repo.CountWorkspaces(id)
	if n > 0 && !req.Force {
		return c.AbortWithError(409, fmt.Errorf("plan is assigned to %d workspace(s); pass force=true to delete", n))
	}
	if n > 0 {
		if err := h.repo.UnassignAll(id); err != nil {
			return c.AbortInternalServerError("failed to unassign plan", err)
		}
	}
	if err := h.repo.Delete(id); err != nil {
		return c.AbortInternalServerError("failed to delete plan", err)
	}
	h.record(c, "plan.delete", id)
	return message(c, "plan deleted")
}

// SetDefault marks a plan as the default (clearing any previous default).
func (h *PlanHandler) SetDefault(c *okapi.Context) error {
	p, err := h.repo.FindByID(h.id(c))
	if err != nil {
		return c.AbortNotFound("plan not found")
	}
	// The endpoint is reachable on its own, so the guard must live here too, not only in the console.
	if p.System {
		return c.AbortWithError(409, errSystemPlanDefault)
	}
	_ = h.repo.ClearDefault(nil)
	p.IsDefault = true
	if err := h.repo.Update(p); err != nil {
		return c.AbortInternalServerError("failed to set default plan", err)
	}
	h.record(c, "plan.set_default", p.ID)
	return ok(c, p)
}

// AssignWorkspace sets (or clears) a workspace's plan.
func (h *PlanHandler) AssignWorkspace(c *okapi.Context, req *AssignWorkspacePlanRequest) error {
	id, valid := h.workspaceID(c)
	if !valid {
		return c.AbortNotFound("workspace not found")
	}
	wsID := int(id)
	if _, err := h.workspaces.FindByID(id); err != nil {
		return c.AbortNotFound("workspace not found")
	}
	if req.Body.PlanID != nil {
		p, err := h.repo.FindByID(*req.Body.PlanID)
		if err != nil {
			return c.AbortNotFound("plan not found")
		}

		if p.System {
			return c.AbortWithError(409, errSystemPlanAssign)
		}
	}
	if err := h.repo.AssignToWorkspace(uint(wsID), req.Body.PlanID); err != nil {
		return c.AbortInternalServerError("failed to assign plan", err)
	}
	h.record(c, "plan.assign", uint(wsID))
	return message(c, "plan assigned")
}

// nil inherits the plan, a value overrides it.
type SetWorkspaceQuotaRequest struct {
	Body models.WorkspaceQuota `json:"body"`
}

// GetWorkspaceQuota returns a workspace's overrides (empty = all inherited).
func (h *PlanHandler) GetWorkspaceQuota(c *okapi.Context) error {
	wsID, valid := h.workspaceID(c)
	if !valid {
		return c.AbortBadRequest("invalid workspace id")
	}
	o, err := h.overrides.FindByWorkspace(wsID)
	if err != nil {
		return ok(c, &models.WorkspaceQuota{WorkspaceID: wsID})
	}
	return ok(c, o)
}

// Reading and clearing are ungated, so a lapsed license never strands an override.
func (h *PlanHandler) SetWorkspaceQuota(c *okapi.Context, req *SetWorkspaceQuotaRequest) error {
	if err := h.ee.RequireMutable(enterprise.FlagQuotaOverride); err != nil {
		return entitlementAbort(c, err)
	}
	wsID, valid := h.workspaceID(c)
	if !valid {
		return c.AbortBadRequest("invalid workspace id")
	}
	if _, err := h.workspaces.FindByID(wsID); err != nil {
		return c.AbortNotFound("workspace not found")
	}
	// Needs security_profile independently of quota_override, which only unlocks overrides at all.
	if req.Body.SecurityProfile != nil && models.NormalizeSecurityProfile(*req.Body.SecurityProfile) == models.SecurityProfileRestricted {
		if err := h.ee.RequireMutable(enterprise.FlagSecurityProfile); err != nil {
			return entitlementAbort(c, err)
		}
	}
	if req.Body.Placement != nil {
		var prev models.PlanPlacement
		if o, err := h.overrides.FindByWorkspace(wsID); err == nil && o.Placement != nil {
			prev = *o.Placement
		}
		if a := h.checkPlacement(c, prev, *req.Body.Placement); a != nil {
			return a
		}
	}
	if req.Body.DatabaseSizes != nil {
		var prev []uint
		if o, err := h.overrides.FindByWorkspace(wsID); err == nil && o.DatabaseSizes != nil {
			prev = *o.DatabaseSizes
		}
		if a := h.checkDatabaseSizes(c, prev, req.Body.DatabaseSizes); a != nil {
			return a
		}
	}
	if req.Body.PlatformRunners != nil {
		var prev []string
		if o, err := h.overrides.FindByWorkspace(wsID); err == nil && o.PlatformRunners != nil {
			prev = *o.PlatformRunners
		}
		if a := h.checkPlatformRunners(c, prev, req.Body.PlatformRunners); a != nil {
			return a
		}
	}
	if m := req.Body.DefaultMemoryMB; m != nil && *m > 0 && *m < minDefaultMemoryMB {
		return c.AbortBadRequest(fmt.Sprintf("the default memory must be at least %d MB", minDefaultMemoryMB))
	}
	q := req.Body
	q.WorkspaceID = wsID
	if err := h.overrides.Upsert(&q); err != nil {
		return c.AbortInternalServerError("failed to save overrides", err)
	}
	h.record(c, "plan.override", wsID)
	return ok(c, &q)
}

// DeleteWorkspaceQuota clears a workspace's overrides (falls back to the plan).
func (h *PlanHandler) DeleteWorkspaceQuota(c *okapi.Context) error {
	wsID, valid := h.workspaceID(c)
	if !valid {
		return c.AbortBadRequest("invalid workspace id")
	}
	if err := h.overrides.Delete(wsID); err != nil {
		return c.AbortInternalServerError("failed to clear overrides", err)
	}
	h.record(c, "plan.override.clear", wsID)
	return message(c, "overrides cleared")
}

// workspaceID resolves the {id} parameter, a numeric id or the workspace name.
func (h *PlanHandler) workspaceID(c *okapi.Context) (uint, bool) {
	if id, err := strconv.Atoi(c.Param("id")); err == nil && id > 0 {
		return uint(id), true
	}
	ws, err := h.workspaces.FindByName(strings.TrimSpace(c.Param("id")))
	if err != nil {
		return 0, false
	}
	return ws.ID, true
}

func (h *PlanHandler) id(c *okapi.Context) uint {
	id, _ := strconv.Atoi(c.Param("id"))
	return uint(id)
}

func (h *PlanHandler) record(c *okapi.Context, action string, targetID uint) {
	if h.onChange != nil {
		h.onChange()
	}
	actor := middlewares.UserID(c)
	var meta map[string]any
	if why := strings.TrimSpace(c.Header("X-Request-Reason")); why != "" {
		meta = map[string]any{"request_reason": why}
	}
	h.audit.Record(audit.Entry{
		ActorID: &actor, Action: action, TargetType: "plan",
		TargetID: strconv.Itoa(int(targetID)), IP: c.RealIP(), Metadata: meta,
	})
}
