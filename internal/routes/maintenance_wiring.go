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
	"context"
	"fmt"

	"github.com/hibiken/asynq"
	"github.com/jkaninda/logger"
	"github.com/miabi-io/miabi/internal/enterprise"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/announcement"
	"github.com/miabi-io/miabi/internal/services/maintenance"
	"github.com/miabi-io/miabi/internal/worker"
)

// maintenanceAnnouncer publishes the Enterprise advance notice; Community relies on the /info banner alone.
type maintenanceAnnouncer struct {
	svc *announcement.Service
	ee  enterprise.EE
}

func (a maintenanceAnnouncer) Announce(w *models.MaintenanceWindow) (uint, error) {
	if a.ee.Require(enterprise.FlagAnnouncements) != nil {
		return 0, nil
	}
	when := "from " + w.StartsAt.UTC().Format("Mon 2 Jan 15:04 MST")
	if w.EndsAt != nil {
		when += " until " + w.EndsAt.UTC().Format("Mon 2 Jan 15:04 MST")
	}
	what := "The platform will be unavailable"
	if w.Level == models.MaintenanceReadOnly {
		what = "The platform will be read-only"
	}
	body := fmt.Sprintf("%s %s.", what, when)
	if w.Message != "" {
		body += " " + w.Message
	}
	n := &models.Announcement{
		Title: "Scheduled maintenance", Message: body, Severity: models.AlertWarning,
		Audience: models.AudienceAll, Pinned: true, Dismissal: models.DismissOnce,
		ExpiresAt: w.EndsAt, AuthorName: "Miabi",
	}
	if err := a.svc.Create(n); err != nil {
		return 0, err
	}
	return n.ID, nil
}

func (a maintenanceAnnouncer) Retract(id uint) error { return a.svc.Retract(id) }

func maintenanceQueues(insp *asynq.Inspector) maintenance.Asynq {
	return maintenance.Asynq{Inspector: insp, Names: []string{
		worker.QueueDeploy, worker.QueueDefault, worker.QueueNode, worker.QueueLow, worker.QueueControl,
	}}
}

func replayGitOpsSync(sync func(ctx context.Context, id uint) error) func(ctx context.Context, id uint) {
	return func(ctx context.Context, id uint) {
		if err := sync(ctx, id); err != nil {
			logger.Warn("held GitOps sync failed after maintenance", "source", id, "error", err)
		}
	}
}
