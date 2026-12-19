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

package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jkaninda/okapi/okapicli"
	"github.com/miabi-io/miabi/internal/config"
	"github.com/miabi-io/miabi/internal/enterprise"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/alerting"
	"github.com/miabi-io/miabi/internal/services/audit"
	"github.com/miabi-io/miabi/internal/services/maintenance"
	"github.com/miabi-io/miabi/internal/storage/repositories"
)

const maintenanceUsage = `usage: miabi maintenance <status|start|end|cancel> [flags]

Hold the platform in maintenance from inside the control-plane container, without signing in:

  docker exec miabi miabi maintenance start --level full --pause-work --ends-in 30m
  docker exec miabi miabi maintenance start --level read_only --starts-at 2026-12-20T02:00:00Z --ends-in 1h --notice 24h
  docker exec miabi miabi maintenance end`

// maintenanceDone is the last line of a successful run; miabi upgrade reads it back through docker exec, which reports no exit code.
const maintenanceDone = "maintenance-ok"

func registerMaintenanceCommands(cli *okapicli.CLI) {
	cli.Command("maintenance", "Start, schedule, end or show platform maintenance: status | start | end | cancel (run inside the control-plane container)", runMaintenance).
		String("level", "l", "full", "start: read_only or full").
		String("message", "m", "", "start: the message users see").
		String("reason", "", "", "start: an internal note for admins").
		String("ends-in", "", "", "start: expected duration, e.g. 30m (empty is open-ended)").
		String("starts-at", "", "", "start: schedule it instead, at an RFC 3339 time or after a duration, e.g. 2h").
		String("notice", "", "", "start: with --starts-at, warn users this long before, e.g. 1h").
		Bool("pause-work", "", false, "start: hold deploys, pipelines and scheduled jobs until it ends").
		String("id", "", "", "cancel: the scheduled window to cancel").
		String("source", "", "cli", "cli or upgrade; end --source upgrade ends only a window an upgrade started")
}

func runMaintenance(cmd *okapicli.Command) error {
	args := cmd.Args()
	if len(args) != 1 {
		fmt.Println(maintenanceUsage)
		return errors.New("name one action")
	}
	cfg := config.New()
	_ = cfg.InitWorker()
	cfg.InitStorage()
	db := cfg.Database.DB
	defer func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
		if cfg.Redis.Client != nil {
			_ = cfg.Redis.Client.Close()
		}
	}()
	svc := maintenance.NewService(repositories.NewMaintenanceRepository(db), models.MaintenanceLevel(cfg.MaintenanceMode))
	svc.SetAudit(audit.NewLogger(repositories.NewAuditLogRepository(db), nil))
	svc.SetNotifier(alerting.NewAdminNotifier(repositories.NewUserRepository(db), repositories.NewNotificationInboxRepository(db), nil))
	if cfg.Redis.Client != nil {
		svc.SetQueues(asynq.NewInspectorFromRedisClient(cfg.Redis.Client))
	}
	ee := enterprise.New(db, enterprise.LicenseSource{}, cfg.DeploymentURL(), installIDOf(db))
	svc.SetSchedulingGate(func() error { return ee.RequireMutable(enterprise.FlagMaintenanceScheduling) })
	source := models.MaintenanceSource(strings.TrimSpace(cmd.GetString("source")))
	actor := maintenance.Actor{Name: "miabi upgrade"}
	if source != models.MaintenanceSourceUpgrade {
		source = models.MaintenanceSourceCLI
		actor.Name = "CLI"
	}
	ctx := context.Background()

	switch args[0] {
	case "status":
		printMaintenance(svc.Current())
	case "start":
		in := maintenance.Input{
			Level:     models.MaintenanceLevel(strings.TrimSpace(cmd.GetString("level"))),
			Message:   cmd.GetString("message"),
			Reason:    cmd.GetString("reason"),
			PauseWork: cmd.GetBool("pause-work"),
			Source:    source,
		}
		start := time.Now()
		if v := strings.TrimSpace(cmd.GetString("starts-at")); v != "" {
			at, err := parseWhen(v)
			if err != nil {
				return fmt.Errorf("--starts-at: %w", err)
			}
			start, in.StartsAt = at, &at
			if n := strings.TrimSpace(cmd.GetString("notice")); n != "" {
				d, err := time.ParseDuration(n)
				if err != nil || d < 0 {
					return fmt.Errorf("--notice takes a duration like 1h, not %q", n)
				}
				in.NoticeMinutes = int(d.Minutes())
			}
		}
		if v := strings.TrimSpace(cmd.GetString("ends-in")); v != "" {
			d, err := time.ParseDuration(v)
			if err != nil || d <= 0 {
				return fmt.Errorf("--ends-in takes a duration like 30m or 2h, not %q", v)
			}
			end := start.Add(d)
			in.EndsAt = &end
		}
		w, err := svc.Start(ctx, in, actor)
		if err != nil {
			return err
		}
		if w.Status == models.MaintenanceUpcoming {
			fmt.Printf("Maintenance scheduled for %s (%s, window %d).\n", w.StartsAt.Local().Format(time.RFC1123), w.Level, w.ID)
		} else {
			fmt.Printf("Maintenance started (%s, window %d).\n", w.Level, w.ID)
		}
	case "cancel":
		id, err := strconv.ParseUint(strings.TrimSpace(cmd.GetString("id")), 10, 64)
		if err != nil || id == 0 {
			return errors.New("cancel needs --id, the scheduled window's id from status")
		}
		if _, err := svc.End(ctx, uint(id), actor); err != nil {
			return err
		}
		fmt.Println("Scheduled maintenance cancelled.")
	case "end":
		a := svc.Active()
		if a == nil {
			fmt.Println("No maintenance window is active.")
			break
		}
		if source == models.MaintenanceSourceUpgrade && a.Source != models.MaintenanceSourceUpgrade {
			fmt.Println("The active window was not started by an upgrade; leaving it open.")
			break
		}
		if _, err := svc.EndActive(ctx, actor); err != nil {
			return err
		}
		fmt.Println("Maintenance ended.")
	default:
		fmt.Println(maintenanceUsage)
		return fmt.Errorf("unknown action %q", args[0])
	}
	fmt.Println(maintenanceDone)
	return nil
}

func printMaintenance(st maintenance.State) {
	if st.Active == nil {
		fmt.Println("Maintenance: off")
	} else {
		a := st.Active
		fmt.Printf("Maintenance: %s since %s", a.Level, a.StartsAt.Local().Format(time.RFC1123))
		if a.EndsAt != nil {
			fmt.Printf(", expected to end %s", a.EndsAt.Local().Format(time.RFC1123))
		}
		fmt.Println()
		if st.Pinned {
			fmt.Println("  Pinned by MIABI_MAINTENANCE_MODE.")
		}
		if a.PauseWork {
			fmt.Println("  Deploys, pipelines and scheduled jobs are held.")
		}
	}
	for _, w := range st.Upcoming {
		fmt.Printf("Scheduled: %s from %s (window %d)\n", w.Level, w.StartsAt.Local().Format(time.RFC1123), w.ID)
	}
}

func parseWhen(v string) (time.Time, error) {
	if d, err := time.ParseDuration(v); err == nil {
		if d <= 0 {
			return time.Time{}, errors.New("the duration must be positive")
		}
		return time.Now().Add(d), nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return time.Time{}, fmt.Errorf("%q is neither a duration like 2h nor an RFC 3339 time", v)
	}
	return t, nil
}
