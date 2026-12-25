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

package alerting

import (
	"fmt"
	"time"

	"github.com/miabi-io/miabi/internal/models"
)

type intentKind int

const (
	fire intentKind = iota
	// N dies in a window is one alert, not N.
	countFire
	// resolve closes the active alert for DedupKey, if any (auto-resolve).
	resolve
	// resolveSubject closes every active alert about SubjectRef, for a subject that no longer exists.
	resolveSubject
)

// intent is one rule outcome for a signal. Pure data — the engine executes it.
type intent struct {
	kind        intentKind
	ruleKey     string
	dedupKey    string
	category    models.AlertCategory
	severity    models.AlertSeverity
	subjectType string
	subjectRef  string
	subjectLink string
	minRole     models.WorkspaceRole
	title       string
	body        string
	platform    bool

	// countFire only.
	threshold int
	window    time.Duration
}

func appSubject(appID uint) (typ, ref, link string) {
	return "app", fmt.Sprintf("app:%d", appID), fmt.Sprintf("/apps/%d", appID)
}

func databaseSubject(dbID uint) (typ, ref, link string) {
	return "database", fmt.Sprintf("database:%d", dbID), fmt.Sprintf("/databases/%d", dbID)
}

// Pure: no I/O or state; the engine handles counting, persistence and fan-out.
func evaluate(e *models.AppEvent, name string) []intent {
	if subject, id := e.Subject(); subject == models.SubjectDatabase {
		return evaluateDatabase(e, id, name)
	}
	return evaluateApp(e, name)
}

// Backup outcomes are absent: the backup service raises them via Signal, and firing here would duplicate the alert.
func evaluateDatabase(e *models.AppEvent, dbID uint, name string) []intent {
	if dbID == 0 {
		return nil
	}
	typ, ref, link := databaseSubject(dbID)
	base := intent{
		category:    models.CategoryDatabase,
		subjectType: typ,
		subjectRef:  ref,
		subjectLink: link,
		minRole:     models.WorkspaceRoleDeveloper,
	}
	crashKey := fmt.Sprintf("crashloop:database:%d", dbID)
	oomKey := fmt.Sprintf("oom:database:%d", dbID)
	unhealthyKey := fmt.Sprintf("unhealthy:database:%d", dbID)
	provisionKey := fmt.Sprintf("provision:database:%d", dbID)
	upgradeKey := fmt.Sprintf("upgrade:database:%d", dbID)
	dataKey := fmt.Sprintf("datavolume:database:%d", dbID)
	driftKey := fmt.Sprintf("drift:database:%d", dbID)
	breakerKey := fmt.Sprintf("reconcile:database:%d", dbID)

	switch e.Type {
	case models.EventDriftDetected:
		i := base
		if e.Metadata["class"] == "start_failed" {
			i.kind, i.ruleKey, i.dedupKey = fire, "workload_start_failed", driftKey
			i.severity = models.AlertCritical
			i.title = fmt.Sprintf("Down, network unreachable — %s", name)
			i.body = orDefault(e.Message, "The database container could not rejoin its network, so Docker stopped trying to restart it.")
			return []intent{i}
		}
		i.kind, i.ruleKey, i.dedupKey = fire, "data_volume_lost", dataKey
		i.category, i.severity = models.CategoryStorage, models.AlertCritical
		i.title = fmt.Sprintf("Data volume lost — %s", name)
		i.body = orDefault(e.Message, "The volume holding this instance's data is gone. Restore it from a recovery point: Miabi will not recreate the volume, and starting the instance on an empty one would initialize a new, empty database.")
		return []intent{i}

	case models.EventDriftResolved:
		if e.Metadata["kind"] == "container" {
			return resolves(driftKey, breakerKey)
		}
		return resolves(dataKey)

	case models.EventReconcileBreakerOpen:
		i := base
		i.kind, i.ruleKey, i.dedupKey = fire, "reconcile_breaker_open", breakerKey
		i.severity = models.AlertCritical
		i.title = fmt.Sprintf("Cannot be brought back — %s", name)
		i.body = orDefault(e.Message, "The control manager stopped trying to start this instance after repeated failures.")
		return []intent{i}

	case models.EventContainerOOM:
		i := base
		i.kind, i.ruleKey, i.dedupKey = fire, "database_oom", oomKey
		i.severity = models.AlertCritical
		i.title = fmt.Sprintf("Out of memory — %s", name)
		i.body = orDefault(e.Message, "The database container was OOM-killed. Consider raising its memory limit.")
		return []intent{i}

	case models.EventContainerDied:
		i := base
		i.kind, i.ruleKey, i.dedupKey = countFire, "database_crash_loop", crashKey
		i.severity = models.AlertCritical
		i.threshold, i.window = 5, 3*time.Minute
		i.title = fmt.Sprintf("Crash-looping — %s", name)
		i.body = orDefault(e.Message, "The database container keeps exiting and restarting.")
		return []intent{i}

	case models.EventContainerHealth:
		if e.Severity == models.SeverityWarning {
			i := base
			i.kind, i.ruleKey, i.dedupKey = fire, "database_unhealthy", unhealthyKey
			i.severity = models.AlertWarning
			i.title = fmt.Sprintf("Unhealthy — %s", name)
			i.body = orDefault(e.Message, "The database container's health check is failing.")
			return []intent{i}
		}
		return resolves(unhealthyKey, crashKey, oomKey)

	case models.EventDatabaseProvisionFailed:
		i := base
		i.kind, i.ruleKey, i.dedupKey = fire, "database_provision_failed", provisionKey
		i.severity = models.AlertCritical
		i.title = fmt.Sprintf("Provisioning failed — %s", name)
		i.body = orDefault(e.Message, "The database instance did not finish provisioning.")
		return []intent{i}

	case models.EventDatabaseProvisioned:
		return resolves(provisionKey)

	case models.EventDatabaseUpgradeFailed:
		i := base
		i.kind, i.ruleKey, i.dedupKey = fire, "database_upgrade_failed", upgradeKey
		i.severity = models.AlertCritical
		i.title = fmt.Sprintf("Upgrade failed — %s", name)
		i.body = orDefault(e.Message, "The database upgrade did not complete.")
		return []intent{i}

	case models.EventDatabaseUpgraded:
		return resolves(upgradeKey)

	case models.EventDatabaseStarted:
		return resolves(crashKey, oomKey, unhealthyKey)
	}
	return nil
}

func evaluateApp(e *models.AppEvent, appName string) []intent {
	if e.ApplicationID == 0 {
		return nil
	}
	typ, ref, link := appSubject(e.ApplicationID)
	base := intent{
		category:    models.CategoryRuntime,
		subjectType: typ,
		subjectRef:  ref,
		subjectLink: link,
		minRole:     models.WorkspaceRoleDeveloper,
	}
	deployKey := fmt.Sprintf("deploy:app:%d", e.ApplicationID)
	crashKey := fmt.Sprintf("crashloop:app:%d", e.ApplicationID)
	oomKey := fmt.Sprintf("oom:app:%d", e.ApplicationID)
	unhealthyKey := fmt.Sprintf("unhealthy:app:%d", e.ApplicationID)
	driftKey := fmt.Sprintf("drift:app:%d", e.ApplicationID)
	dataKey := fmt.Sprintf("datavolume:app:%d", e.ApplicationID)
	breakerKey := fmt.Sprintf("reconcile:app:%d", e.ApplicationID)

	switch e.Type {
	case models.EventAppDeleted:
		return []intent{{kind: resolveSubject, subjectRef: base.subjectRef, body: "The application was deleted."}}
	case models.EventDriftDetected:
		i := base
		i.kind = fire
		if e.Metadata["kind"] == "volume" {
			// The app's data is gone; a redeploy would start it on an empty volume.
			i.ruleKey, i.dedupKey = "data_volume_lost", dataKey
			i.category, i.severity = models.CategoryStorage, models.AlertCritical
			i.title = fmt.Sprintf("Data volume lost — %s", appName)
			i.body = orDefault(e.Message, "The volume holding this app's data is gone. Restore it from a backup: Miabi will not recreate the volume, and redeploying would start the app on an empty one.")
			return []intent{i}
		}
		if e.Metadata["class"] == "stopped" {
			i.ruleKey, i.dedupKey = "workload_stopped", driftKey
			i.severity = models.AlertWarning
			i.title = fmt.Sprintf("Stopped outside Miabi — %s", appName)
			i.body = orDefault(e.Message, "The app's container was stopped outside Miabi, so it is serving nothing.")
			return []intent{i}
		}
		if e.Metadata["class"] == "start_failed" {
			i.ruleKey, i.dedupKey = "workload_start_failed", driftKey
			i.severity = models.AlertCritical
			i.title = fmt.Sprintf("Down, network unreachable — %s", appName)
			i.body = orDefault(e.Message, "The app's container could not rejoin its network, so Docker stopped trying to restart it.")
			return []intent{i}
		}
		i.ruleKey, i.dedupKey = "workload_missing", driftKey
		i.severity = models.AlertWarning
		i.title = fmt.Sprintf("Workload missing — %s", appName)
		i.body = orDefault(e.Message, "The app's workload disappeared from its node or cluster.")
		return []intent{i}

	case models.EventReconcileBreakerOpen:
		i := base
		i.kind, i.ruleKey, i.dedupKey = fire, "reconcile_breaker_open", breakerKey
		i.severity = models.AlertCritical
		i.title = fmt.Sprintf("Cannot be brought back — %s", appName)
		i.body = orDefault(e.Message, "The control manager stopped trying to redeploy this app after repeated failures.")
		return []intent{i}

	case models.EventDriftResolved:
		if e.Metadata["kind"] == "volume" {
			return resolves(dataKey)
		}
		// The workload is back, so both the drift and the giving-up alert are over.
		return resolves(driftKey, breakerKey)

	case models.EventDeployFailed:
		i := base
		i.kind, i.ruleKey, i.dedupKey = fire, "deploy_failed", deployKey
		i.category, i.severity = models.CategoryDeploy, models.AlertCritical
		i.title = fmt.Sprintf("Deploy failed — %s", appName)
		i.body = orDefault(e.Message, "The latest deploy did not complete.")
		return []intent{i}

	case models.EventDeploySucceeded:
		// A good deploy clears the prior deploy failure and any runtime condition.
		return resolves(deployKey, crashKey, oomKey)

	case models.EventContainerOOM:
		i := base
		i.kind, i.ruleKey, i.dedupKey = fire, "app_oom", oomKey
		i.severity = models.AlertCritical
		i.title = fmt.Sprintf("Out of memory — %s", appName)
		i.body = orDefault(e.Message, "The container was OOM-killed. Consider raising its memory limit.")
		return []intent{i}

	case models.EventContainerDied:
		i := base
		i.kind, i.ruleKey, i.dedupKey = countFire, "crash_loop", crashKey
		i.severity = models.AlertCritical
		i.threshold, i.window = 5, 3*time.Minute
		i.title = fmt.Sprintf("Crash-looping — %s", appName)
		i.body = orDefault(e.Message, "The container keeps exiting and restarting.")
		return []intent{i}

	case models.EventContainerHealth:
		if e.Severity == models.SeverityWarning { // "Container is unhealthy"
			i := base
			i.kind, i.ruleKey, i.dedupKey = fire, "app_unhealthy", unhealthyKey
			i.severity = models.AlertWarning
			i.title = fmt.Sprintf("Unhealthy — %s", appName)
			i.body = orDefault(e.Message, "The container's health check is failing.")
			return []intent{i}
		}
		// Healthy again → resolve unhealthy + any crash-loop / OOM condition.
		return resolves(unhealthyKey, crashKey, oomKey)
	}
	return nil
}

func resolves(keys ...string) []intent {
	out := make([]intent, 0, len(keys))
	for _, k := range keys {
		out = append(out, intent{kind: resolve, dedupKey: k})
	}
	return out
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
