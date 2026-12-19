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

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/listsort"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/stack"
)

// statusRank puts trouble first when a list is sorted by status: that is what someone sorting by it looks for.
func statusRank(status string) int {
	switch status {
	case "failed", "error", "exited", "unhealthy", "no_container", "degraded", "offline":
		return 0
	case "deploying", "provisioning", "pending", "running_job", "starting", "restarting", "stopping", "deleting", "building", "upgrading", "restoring":
		return 1
	case "stopped", "created", "canceled", "skipped", "unknown", "":
		return 2
	}
	return 3
}

func labelOr(display, name string) string {
	if display != "" {
		return display
	}
	return name
}

// sortList applies a validated sort; Okapi's enum already refused anything else, so an error here is a mismatch to fix.
func sortList[T any](c *okapi.Context, items []T, spec string, fields listsort.Fields[T]) bool {
	err := listsort.Apply(items, spec, fields)
	if err == nil {
		return true
	}
	var unknown *listsort.UnknownFieldError
	if errors.As(err, &unknown) {
		_ = c.AbortBadRequest(err.Error())
	} else {
		_ = c.AbortInternalServerError("failed to sort the list", err)
	}
	return false
}

// The observed status wins when the list was asked for it, so the order matches what the page shows.
var appSortFields = listsort.Fields[AppListItem]{
	"name": func(a AppListItem) any { return labelOr(a.DisplayName, a.Name) },
	"status": func(a AppListItem) any {
		if a.Live != nil && a.Live.Status != "" && a.Live.Status != "unknown" {
			return statusRank(a.Live.Status)
		}
		return statusRank(string(a.Status))
	},
	"last_deployed_at": func(a AppListItem) any { return a.LastDeployedAt },
	"created_at":       func(a AppListItem) any { return a.CreatedAt },
	"node":             func(a AppListItem) any { return a.ServerName },
}

var databaseSortFields = listsort.Fields[models.DatabaseInstance]{
	"name":       func(d models.DatabaseInstance) any { return labelOr(d.DisplayName, d.Name) },
	"engine":     func(d models.DatabaseInstance) any { return string(d.Engine) },
	"status":     func(d models.DatabaseInstance) any { return statusRank(string(d.Status)) },
	"size":       func(d models.DatabaseInstance) any { return d.SizeBytes },
	"created_at": func(d models.DatabaseInstance) any { return d.CreatedAt },
}

var volumeSortFields = listsort.Fields[models.Volume]{
	"name":       func(v models.Volume) any { return labelOr(v.DisplayName, v.Name) },
	"size":       func(v models.Volume) any { return v.SizeBytes },
	"node":       func(v models.Volume) any { return v.ServerName },
	"created_at": func(v models.Volume) any { return v.CreatedAt },
}

var jobSortFields = listsort.Fields[models.Job]{
	"name":        func(j models.Job) any { return j.Name },
	"status":      func(j models.Job) any { return statusRank(string(j.Status)) },
	"started_at":  func(j models.Job) any { return j.StartedAt },
	"finished_at": func(j models.Job) any { return j.FinishedAt },
	"created_at":  func(j models.Job) any { return j.CreatedAt },
}

var stackSortFields = listsort.Fields[StackListItem]{
	"name":       func(s StackListItem) any { return labelOr(s.DisplayName, s.Name) },
	"apps":       func(s StackListItem) any { return s.AppCount },
	"status":     func(s StackListItem) any { return stackStatusRank(s.Status) },
	"created_at": func(s StackListItem) any { return s.CreatedAt },
}

func stackStatusRank(c stack.StatusCounts) int {
	switch {
	case c.Failed > 0:
		return 0
	case c.Other > 0:
		return 1
	case c.Running == 0:
		return 2
	}
	return 3
}

var domainSortFields = listsort.Fields[DomainView]{
	"name":       func(d DomainView) any { return d.Name },
	"verified":   func(d DomainView) any { return d.Verified },
	"created_at": func(d DomainView) any { return d.CreatedAt },
}

var secretSortColumns = []string{"name", "created_at", "updated_at"}
