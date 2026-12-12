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

	"github.com/jkaninda/logger"
	"github.com/miabi-io/miabi/internal/config"
	"github.com/miabi-io/miabi/internal/enterprise"
	"github.com/miabi-io/miabi/internal/handlers"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/alerting"
	"github.com/miabi-io/miabi/internal/services/audit"
	"github.com/miabi-io/miabi/internal/services/billing"
)

// In the background: the console may not answer yet while a fresh install first boots, and boot must not wait.
func startBootEnrolment(cfg *config.Config, ee enterprise.EE, svc *billing.Service, auditLogger *audit.Logger, notify *alerting.AdminNotifier) {
	if state := handlers.BillingAPIState(cfg.BillingAPIEnabled, ee); state != handlers.BillingAPIOn {
		logger.Warn("billing: MIABI_BILLING_ENROLMENT_CODE is set but the Billing API is not usable, so it is ignored", "billing_api", state)
		return
	}
	go svc.EnrollAtBootWithRetry(context.Background(), cfg.BillingEnrolmentCode, func(res *billing.BootEnrolment, err error) {
		if err != nil {
			logger.Error("billing: boot enrolment failed", "error", err)
			_ = notify.NotifyAdmins(models.Notification{
				Kind: models.NotificationKindInfo, Severity: models.AlertWarning,
				Title:       "Billing console enrolment failed",
				Body:        "MIABI_BILLING_ENROLMENT_CODE could not connect this install to the console: " + err.Error() + ". Connect it from Admin → Billing with a new code.",
				SubjectLink: "/admin/billing",
			})
			return
		}
		if res.Connection == nil {
			logger.Info("billing: boot enrolment skipped", "reason", res.Skipped)
			return
		}
		logger.Info("billing: enrolled to the console at boot", "console_url", res.Connection.ConsoleURL)
		auditLogger.Record(audit.Entry{Action: "admin.billing.connect", TargetType: "billing", TargetID: res.Connection.ConsoleInstanceID,
			Metadata: map[string]any{"console_url": res.Connection.ConsoleURL, "key_prefix": res.Connection.KeyPrefix, "source": "MIABI_BILLING_ENROLMENT_CODE"}})
	})
}
