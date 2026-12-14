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
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jkaninda/logger"
	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/services/audit"
	"github.com/miabi-io/miabi/internal/services/registryserver"
	"github.com/miabi-io/miabi/internal/storage/repositories"
)

type RegistryServerHandler struct {
	svc        *registryserver.Service
	workspaces *repositories.WorkspaceRepository
	audit      *audit.Logger
}

func NewRegistryServerHandler(svc *registryserver.Service, workspaces *repositories.WorkspaceRepository, auditLog *audit.Logger) *RegistryServerHandler {
	return &RegistryServerHandler{svc: svc, workspaces: workspaces, audit: auditLog}
}

// 2xx allows, 401 challenges, 403 denies; unauthenticated by design since only the gateway can reach it.
func (h *RegistryServerHandler) Authenticate(c *okapi.Context) error {
	res := h.svc.Authorize(registryserver.AuthInput{
		Authorization: c.Header("Authorization"),
		Method:        firstNonEmpty(c.Header("X-Forwarded-Method"), c.Request().Method),
		URI:           firstNonEmpty(c.Header("X-Forwarded-Uri"), c.Request().URL.RequestURI()),
	})
	hasAuth := c.Header("Authorization") != ""
	switch {
	case res.Status == http.StatusForbidden:
		// The gateway returns a bare 403 to docker, so the reason is only visible in this log.
		logger.Warn("registry auth denied",
			"fwd_method", c.Header("X-Forwarded-Method"),
			"fwd_uri", c.Header("X-Forwarded-Uri"),
			"has_authorization", hasAuth,
			"reason", res.Reason,
		)
	case res.Status == http.StatusUnauthorized && hasAuth:
		// A 401 with credentials is a rejected token, unlike docker's credential-less first challenge.
		logger.Warn("registry auth rejected credentials",
			"fwd_method", c.Header("X-Forwarded-Method"),
			"fwd_uri", c.Header("X-Forwarded-Uri"),
			"reason", res.Reason,
		)
	default:
		logger.Debug("registry auth",
			"fwd_method", c.Header("X-Forwarded-Method"),
			"fwd_uri", c.Header("X-Forwarded-Uri"),
			"has_authorization", hasAuth,
			"status", res.Status,
			"reason", res.Reason,
		)
	}
	if res.Challenge {
		c.SetHeader("WWW-Authenticate", registryserver.Realm)
	}
	if res.Allowed() {
		// The gateway rewrites the namespace to ws_<id>, so storage keys off the immutable id (rename-safe).
		c.SetHeader("X-Miabi-Registry-Namespace", res.Namespace)
		c.SetHeader("X-Miabi-Workspace", res.Workspace)
		c.SetHeader("X-Miabi-Workspace-Id", strconv.FormatUint(uint64(res.WorkspaceID), 10))
		c.SetHeader("X-Miabi-User-Id", strconv.FormatUint(uint64(res.UserID), 10))
	}
	switch res.Status {
	case http.StatusOK:
		return c.String(http.StatusOK, "ok")
	case http.StatusUnauthorized:
		return c.AbortUnauthorized(orDefault(res.Reason, "authentication required"))
	default:
		return c.AbortForbidden(orDefault(res.Reason, "forbidden"))
	}
}

// RegistryInfo is the docker-login / push guidance for a workspace.
type RegistryInfo struct {
	Enabled      bool   `json:"enabled"`
	Host         string `json:"host"`
	Namespace    string `json:"namespace"`     // the workspace name
	ImagePrefix  string `json:"image_prefix"`  // <host>/<namespace>
	LoginExample string `json:"login_example"` // docker login snippet
	// The role check alone isn't enough to know whether deletion is possible.
	DeleteEnabled bool `json:"delete_enabled"`
}

// Membership is enforced by WorkspaceScope.
func (h *RegistryServerHandler) Info(c *okapi.Context) error {
	ws, err := h.workspaces.FindByID(middlewares.WorkspaceID(c))
	if err != nil {
		return c.AbortNotFound("workspace not found")
	}
	st, err := h.svc.Get()
	if err != nil {
		return c.AbortInternalServerError("failed to load registry settings", err)
	}
	host := h.svc.HostFor(st)
	info := RegistryInfo{
		Enabled:       st.Enabled && host != "",
		Host:          host,
		Namespace:     ws.Name,
		DeleteEnabled: st.DeleteEnabled,
	}
	if host != "" {
		info.ImagePrefix = fmt.Sprintf("%s/%s", host, ws.Name)
		info.LoginExample = fmt.Sprintf("docker login %s -u %s -p <api-token>", host, ws.Name)
	}
	return ok(c, info)
}

type RegistryRepositoriesRequest struct {
	Q        string `query:"q" description:"Case-insensitive substring match on the repository name"`
	TagLimit int    `query:"tag_limit" default:"4" description:"Tags previewed per repository; values outside 1-25 fall back to 4"`
	Page     int    `query:"page" default:"0" description:"Zero-based page index"`
	Size     int    `query:"size" default:"20" description:"Page size; values outside 1-100 fall back to 20"`
}

// Only the page's repositories have tags read, so cost is bounded by page size.
func (h *RegistryServerHandler) Repositories(c *okapi.Context, req *RegistryRepositoriesRequest) error {
	page, size, offset := normalizePageParams(req.Page, req.Size)
	repos, total, err := h.svc.ListRepositoriesPage(
		c.Request().Context(), middlewares.WorkspaceID(c),
		req.Q, offset, size, req.TagLimit,
	)
	if err != nil {
		return c.AbortInternalServerError("failed to list repositories", err)
	}
	return paginated(c, repos, int64(total), page, size)
}

// A query param because an image name may contain slashes ("team/api").
type RegistryRepositoryRequest struct {
	Name string `query:"name" required:"true" description:"Repository name within the workspace, e.g. team/api"`
}

func repoParam(name string) (string, bool) {
	name = strings.TrimSpace(name)
	return name, name != ""
}

type RegistryRepositoryTagsRequest struct {
	Name string `query:"name" required:"true" description:"Repository name within the workspace, e.g. team/api"`
	Q    string `query:"q" description:"Case-insensitive substring match on the tag"`
	Page int    `query:"page" default:"0" description:"Zero-based page index"`
	Size int    `query:"size" default:"20" description:"Page size; values outside 1-100 fall back to 20"`
}

func (h *RegistryServerHandler) RepositoryOverview(c *okapi.Context, req *RegistryRepositoryRequest) error {
	name, okName := repoParam(req.Name)
	if !okName {
		return c.AbortBadRequest("a repository name is required")
	}
	ov, err := h.svc.Overview(c.Request().Context(), middlewares.WorkspaceID(c), name)
	if err != nil {
		if errors.Is(err, registryserver.ErrInvalidRepository) {
			return c.AbortBadRequest(err.Error())
		}
		if errors.Is(err, registryserver.ErrNotFound) {
			return c.AbortNotFound("repository not found")
		}
		return c.AbortInternalServerError("failed to load the repository", err)
	}
	return ok(c, ov)
}

func (h *RegistryServerHandler) RepositoryTags(c *okapi.Context, req *RegistryRepositoryTagsRequest) error {
	name, okName := repoParam(req.Name)
	if !okName {
		return c.AbortBadRequest("a repository name is required")
	}
	page, size, offset := normalizePageParams(req.Page, req.Size)
	tags, total, err := h.svc.ListTagsPage(
		c.Request().Context(), middlewares.WorkspaceID(c), name, req.Q, offset, size,
	)
	if err != nil {
		if errors.Is(err, registryserver.ErrInvalidRepository) {
			return c.AbortBadRequest(err.Error())
		}
		if errors.Is(err, registryserver.ErrNotFound) {
			return c.AbortNotFound("repository not found")
		}
		return c.AbortInternalServerError("failed to list tags", err)
	}
	return paginated(c, tags, int64(total), page, size)
}

func (h *RegistryServerHandler) Usage(c *okapi.Context) error {
	u, err := h.svc.Usage(c.Request().Context(), middlewares.WorkspaceID(c))
	if err != nil {
		return c.AbortInternalServerError("failed to compute registry usage", err)
	}
	return ok(c, u)
}

type DeleteTagResponse struct {
	Message string `json:"message"`
	// Removed includes every tag that pointed at the same image, which the registry deletes with it.
	Removed []string `json:"removed"`
}

func (h *RegistryServerHandler) DeleteTag(c *okapi.Context) error {
	image := c.Param("repo")
	tag := c.Param("tag")
	if image == "" || tag == "" {
		return c.AbortBadRequest("repository and tag are required")
	}
	wsID := middlewares.WorkspaceID(c)
	removed, err := h.svc.DeleteTag(c.Request().Context(), wsID, image, tag)
	if err != nil {
		return h.deleteErr(c, err)
	}
	h.recordDelete(c, wsID, image, []string{tag}, removed)
	return ok(c, DeleteTagResponse{Message: "tag deleted", Removed: removed})
}

type DeleteTagsRequest struct {
	Body DeleteTagsRequestBody `json:"body"`
}

type DeleteTagsRequestBody struct {
	Repository string   `json:"repository" required:"true"`
	Tags       []string `json:"tags" required:"true"`
	// DryRun reports what would go, siblings included, without deleting anything.
	DryRun bool `json:"dry_run"`
}

// A partial success is still a 200: each tag carries its own outcome.
func (h *RegistryServerHandler) DeleteTags(c *okapi.Context, req *DeleteTagsRequest) error {
	wsID := middlewares.WorkspaceID(c)
	repo := strings.TrimSpace(req.Body.Repository)
	res, err := h.svc.DeleteTags(c.Request().Context(), wsID, repo, req.Body.Tags, req.Body.DryRun)
	if err != nil {
		return h.deleteErr(c, err)
	}
	if !res.DryRun {
		h.recordDelete(c, wsID, repo, req.Body.Tags, res.Removed)
	}
	return ok(c, res)
}

type SelectTagsRequest struct {
	Body SelectTagsRequestBody `json:"body"`
}

type SelectTagsRequestBody struct {
	Repository string `json:"repository" required:"true"`
	// KeepNewest keeps this many of the newest images; their tags are never picked.
	KeepNewest int `json:"keep_newest" min:"0"`
	// OlderThanDays picks images created more than this many days ago.
	OlderThanDays int `json:"older_than_days" min:"0"`
}

// SelectTags only picks; deleting is a separate, previewed request.
func (h *RegistryServerHandler) SelectTags(c *okapi.Context, req *SelectTagsRequest) error {
	sel, err := h.svc.SelectTags(c.Request().Context(), middlewares.WorkspaceID(c), strings.TrimSpace(req.Body.Repository),
		registryserver.SelectRule{KeepNewest: req.Body.KeepNewest, OlderThanDays: req.Body.OlderThanDays}, time.Now())
	switch {
	case err == nil:
		return ok(c, sel)
	case errors.Is(err, registryserver.ErrNoRule), errors.Is(err, registryserver.ErrBadRule),
		errors.Is(err, registryserver.ErrInvalidRepository):
		return c.AbortBadRequest(err.Error())
	case errors.Is(err, registryserver.ErrNotFound):
		return c.AbortNotFound("repository not found")
	default:
		return c.AbortInternalServerError("failed to select tags", err)
	}
}

// DeleteRepository is all or nothing: one image in use keeps every tag.
func (h *RegistryServerHandler) DeleteRepository(c *okapi.Context, req *RegistryRepositoryRequest) error {
	name, okName := repoParam(req.Name)
	if !okName {
		return c.AbortBadRequest("a repository name is required")
	}
	wsID := middlewares.WorkspaceID(c)
	res, err := h.svc.DeleteRepository(c.Request().Context(), wsID, name)
	if err != nil {
		var inUse *registryserver.InUseError
		if errors.As(err, &inUse) {
			return c.AbortWithError(http.StatusConflict, err)
		}
		return h.deleteErr(c, err)
	}
	if h.audit != nil {
		actor := middlewares.UserID(c)
		h.audit.Record(audit.Entry{
			ActorID: &actor, WorkspaceID: &wsID, Action: "registry.repository_delete",
			TargetType: "registry_repository", TargetID: name, IP: c.RealIP(),
			Metadata: map[string]any{"removed": res.Removed, "freed_bytes": res.FreedBytes},
		})
	}
	return ok(c, res)
}

func (h *RegistryServerHandler) deleteErr(c *okapi.Context, err error) error {
	switch {
	case errors.Is(err, registryserver.ErrDeleteDisabled), errors.Is(err, registryserver.ErrTagInUse):
		return c.AbortWithError(http.StatusConflict, err)
	case errors.Is(err, registryserver.ErrInvalidRepository), errors.Is(err, registryserver.ErrInvalidTag),
		errors.Is(err, registryserver.ErrNoTags), errors.Is(err, registryserver.ErrTooManyTags):
		return c.AbortBadRequest(err.Error())
	case errors.Is(err, registryserver.ErrNotFound):
		return c.AbortNotFound("tag not found")
	default:
		return c.AbortInternalServerError("failed to delete tags", err)
	}
}

func (h *RegistryServerHandler) recordDelete(c *okapi.Context, wsID uint, repo string, requested, removed []string) {
	if h.audit == nil || len(removed) == 0 {
		return
	}
	actor := middlewares.UserID(c)
	h.audit.Record(audit.Entry{
		ActorID: &actor, WorkspaceID: &wsID, Action: "registry.tags_delete",
		TargetType: "registry_repository", TargetID: repo, IP: c.RealIP(),
		Metadata: map[string]any{"requested": requested, "removed": removed},
	})
}

func firstNonEmpty(vs ...string) string {
	for _, v := range vs {
		if v != "" {
			return v
		}
	}
	return ""
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
