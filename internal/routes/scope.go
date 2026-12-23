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

package routes

import (
	"strings"

	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/models"
)

// scopeFor derives the API-key scope a route requires from its method and its full template path
func scopeFor(method, path string) string {
	if strings.HasPrefix(path, middlewares.BillingPathPrefix) {
		return models.ScopeBilling
	}
	if strings.HasPrefix(path, middlewares.MigrationPathPrefix) {
		return models.ScopeMigration
	}
	segs := segments(path)
	if middlewares.IsWorkspaceRegistryPath(path) {
		return registryScope(method, segs)
	}
	if s := adminScope(method, path, segs); s != "" {
		return s
	}
	if method == "GET" || method == "HEAD" || middlewares.ReadOnlyPost(method, path) {
		return models.ScopeRead
	}
	if isDeployAction(segs) {
		return models.ScopeDeploy
	}
	return models.ScopeWrite
}

// Registry-only keys use these routes, so they ask for a registry scope; the general scopes imply them.
func registryScope(method string, segs []string) string {
	last := segs[len(segs)-1]
	switch {
	case method == "GET" || method == "HEAD":
		return models.ScopeRegistryRead
	case method == "POST" && last == "select":
		return models.ScopeRegistryRead
	case method == "DELETE", method == "POST" && (last == "delete" || last == "run"):
		return models.ScopeRegistryDelete
	default:
		return models.ScopeWrite
	}
}

// adminPrefixes are whole route trees that administer the platform or the account itself.
var adminPrefixes = []string{
	"/api/v1/admin/",
	"/api/v1/api-keys",
	"/api/v1/auth/2fa/",
	"/api/v1/me/sessions",
	"/api/v1/scim/",
	"/api/v1/sso/",
}

var adminSegments = map[string]bool{
	"members":          true,
	"invitations":      true,
	"roles":            true,
	"policies":         true,
	"api-keys":         true,
	"service-accounts": true,
	"backup-settings":  true,
	"audit":            true,
	"audit-logs":       true,
	"portable-backup":  true,
	"encryption":       true,
	"migration":        true,
}

// GETs that return a credential, key or shell, which method-based classification would mark `read`.
var adminSuffixes = []string{
	"/exec",
	"/reveal",
	"/credentials",
	"/connection",
	"/recovery-kit",
	"/webhook-info",
}

// Reading is ordinary, but writing reconfigures how the platform builds and whom it calls out to.
var adminWriteSegments = map[string]bool{"runners": true, "webhooks": true}

// deployActions are the lifecycle verbs a `deploy` key exists to trigger.
var deployActions = map[string]bool{
	"deploy":   true,
	"start":    true,
	"stop":     true,
	"restart":  true,
	"rollback": true,
	"scale":    true,
	"trigger":  true,
	"rerun":    true,
	"sync":     true,
	"promote":  true,
	"approve":  true,
}

func adminScope(method, path string, segs []string) string {
	for _, p := range adminPrefixes {
		if strings.HasPrefix(path, p) {
			return models.ScopeAdmin
		}
	}
	for _, s := range adminSuffixes {
		if strings.HasSuffix(path, s) {
			return models.ScopeAdmin
		}
	}
	// Deleting a workspace takes its apps, data and members with it: `/api/v1/workspaces/{x}`.
	if method == "DELETE" && len(segs) == 4 && segs[2] == "workspaces" && isParam(segs[3]) {
		return models.ScopeAdmin
	}
	if isBackupDownload(segs) {
		return models.ScopeAdmin
	}
	for _, s := range segs {
		if adminSegments[s] {
			return models.ScopeAdmin
		}
		if adminWriteSegments[s] && method != "GET" && method != "HEAD" {
			return models.ScopeAdmin
		}
	}
	return ""
}

// Separates a backup artifact (the workspace's data in one file) from the ordinary /logs/download.
func isBackupDownload(segs []string) bool {
	if len(segs) == 0 || segs[len(segs)-1] != "download" {
		return false
	}
	if len(segs) >= 2 && segs[len(segs)-2] == "logs" {
		return false
	}
	for _, s := range segs {
		if s == "backups" || s == "platform-backup" {
			return true
		}
	}
	return false
}

func isDeployAction(segs []string) bool {
	for _, s := range segs {
		if deployActions[s] || s == "canary" || strings.HasPrefix(s, "canary-") {
			return true
		}
	}
	return false
}

func segments(path string) []string {
	out := strings.Split(strings.Trim(path, "/"), "/")
	if len(out) == 1 && out[0] == "" {
		return nil
	}
	return out
}

func isParam(seg string) bool {
	return strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}")
}
