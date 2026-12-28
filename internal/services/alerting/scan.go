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
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jkaninda/logger"
	"github.com/miabi-io/miabi/internal/models"
)

// Scan cadence and TLS thresholds.
const (
	scanInterval = 30 * time.Minute
	// At the 30-minute cadence "offline for 2 minutes" could mean up to 32.
	fastScanInterval = time.Minute
	// A node's own sweep runs every 10 minutes and must get a chance to fix things first.
	isolationScanInterval = 5 * time.Minute
	isolationGrace        = 15 * time.Minute
	certExpiryWarn        = 14 * 24 * time.Hour
	certExpiryCritical    = 3 * 24 * time.Hour
)

// CertLister is the scanner's view of certificates (the certificate repo).
type CertLister interface {
	// ListExpiringBefore returns certs whose NotAfter is before cutoff (all workspaces).
	ListExpiringBefore(cutoff time.Time) ([]models.Certificate, error)
	// ListByStatus returns certs in a given status (e.g. "failed").
	ListByStatus(status string) ([]models.Certificate, error)
}

// SetCertLister enables the TLS-expiry / issuance-failure scan.
func (e *Engine) SetCertLister(c CertLister) { e.certs = c }

// Returns when ctx is cancelled.
func (e *Engine) ScanLoop(ctx context.Context) {
	// Scan on start so a fresh control plane surfaces existing conditions immediately.
	e.scan(ctx)
	slow := time.NewTicker(scanInterval)
	defer slow.Stop()
	// Not on start: runners are briefly out of contact while redialing a just-booted control plane.
	fast := time.NewTicker(fastScanInterval)
	defer fast.Stop()
	isolation := time.NewTicker(isolationScanInterval)
	defer isolation.Stop()
	// A gap timed before this process last lost leadership may have closed since.
	e.isolationSince = nil
	for {
		select {
		case <-ctx.Done():
			return
		case <-slow.C:
			e.scan(ctx)
		case <-fast.C:
			e.fastScan(ctx)
		case <-isolation.C:
			e.scanIsolation(ctx)
		}
	}
}

func (e *Engine) scan(ctx context.Context) {
	if e.certs != nil {
		e.scanCerts(ctx)
	}
	if e.volumes != nil {
		e.scanVolumes(ctx)
	}
	if e.quota != nil {
		e.scanQuotas(ctx)
	}
}

// fastScan runs the minute-resolution scans.
func (e *Engine) fastScan(ctx context.Context) {
	if e.runners != nil {
		e.scanRunners(ctx)
	}
}

const (
	diskWarnRatio     = 0.85
	diskCriticalRatio = 0.95
)

// Usage is the last measured size (docker system df), compared to the declared capacity.
type VolumeUsageLister interface {
	ListAll() ([]models.Volume, error)
}

// SetVolumeLister enables the disk-usage scan.
func (e *Engine) SetVolumeLister(v VolumeUsageLister) { e.volumes = v }

// Resolves once usage drops below the warning threshold or capacity was raised.
func (e *Engine) scanVolumes(ctx context.Context) {
	vols, err := e.volumes.ListAll()
	if err != nil {
		logger.Warn("alerting: disk scan failed", "error", err)
		return
	}
	fired := map[string]bool{}
	for i := range vols {
		v := &vols[i]
		if v.SizeBytes <= 0 || v.UsedBytes <= 0 || v.UsedMeasuredAt == nil {
			continue // unlimited or never measured — nothing to compare
		}
		ratio := float64(v.UsedBytes) / float64(v.SizeBytes)
		if ratio < diskWarnRatio {
			continue
		}
		sev := models.AlertWarning
		if ratio >= diskCriticalRatio {
			sev = models.AlertCritical
		}
		key := signalDedup("disk_near", fmt.Sprintf("volume:%d", v.ID))
		fired[key] = true
		e.doFire(ctx, v.WorkspaceID, intent{
			kind: fire, ruleKey: "disk_near", dedupKey: key,
			category: models.CategoryStorage, severity: sev,
			subjectType: "volume", subjectRef: fmt.Sprintf("volume:%d", v.ID),
			subjectLink: fmt.Sprintf("/volumes/%d", v.ID), minRole: models.WorkspaceRoleDeveloper,
			title: fmt.Sprintf("Volume %d%% full — %s", int(ratio*100), volName(v)),
			body:  "The volume is near capacity. Resize it or prune data.",
		})
	}
	e.resolveStale(ctx, models.CategoryStorage, "disk_near:", fired)
}

func volName(v *models.Volume) string {
	if v.DisplayName != "" {
		return v.DisplayName
	}
	return v.Name
}

const (
	runnerOfflineAfter = 2 * time.Minute
	runnerStableFor    = 2 * time.Minute
)

// RunnerLister is the scanner's view of runners (the runner repo).
type RunnerLister interface {
	ListAll() ([]models.Runner, error)
}

// SetRunnerLister enables the runner-reachability scan.
func (e *Engine) SetRunnerLister(r RunnerLister) { e.runners = r }

func (e *Engine) SetSystemWorkspace(fn func() uint) { e.sysWorkspace = fn }

// Judged on LastSeenAt, not Status, which a control plane killed mid-connection leaves reading "online".
func (e *Engine) scanRunners(ctx context.Context) {
	all, err := e.runners.ListAll()
	if err != nil {
		logger.Warn("alerting: runner scan failed", "error", err)
		return
	}
	now := e.now().UTC()
	held := map[string]bool{}
	for i := range all {
		r := &all[i]
		if r.Ephemeral || !r.Enabled {
			continue
		}
		ws, platform := runnerAlertScope(r, e.systemWorkspace())
		if ws == 0 {
			// a shared runner with no system workspace to hang the alert on
			continue
		}
		ref := fmt.Sprintf("runner:%d", r.ID)
		key := signalDedup("runner_offline", ref)
		if runnerStablyBack(r, now) {
			continue
		}
		held[key] = true
		if r.LastSeenAt == nil || now.Sub(r.LastSeenAt.UTC()) < runnerOfflineAfter {
			continue
		}
		link := fmt.Sprintf("/runners/%d", r.ID)
		if platform {
			link = "/admin/runners"
		}
		e.doFire(ctx, ws, intent{
			kind: fire, ruleKey: "runner_offline", dedupKey: key,
			category: models.CategoryCI, severity: models.AlertWarning,
			subjectType: "runner", subjectRef: ref, subjectLink: link,
			minRole: models.WorkspaceRoleDeveloper, platform: platform,
			title: "Runner offline — " + runnerName(r),
			body:  "The runner has been out of contact for over 2 minutes; queued CI/build jobs may wait for it.",
		})
	}
	e.resolveStale(ctx, models.CategoryCI, "runner_offline:", held)
}

// Shared runners are platform-scoped (super-admins); workspace runners notify their own members.
func runnerAlertScope(r *models.Runner, sysWs uint) (workspaceID uint, platform bool) {
	if r.Scope == models.ScopeShared || r.WorkspaceID == nil {
		return sysWs, true
	}
	return *r.WorkspaceID, false
}

func runnerStablyBack(r *models.Runner, now time.Time) bool {
	if r.Status == models.RunnerStatusOffline || r.ConnectedSince == nil {
		return false
	}
	// The row claims a connection; the heartbeat has to agree.
	if r.LastSeenAt == nil || now.Sub(r.LastSeenAt.UTC()) >= runnerOfflineAfter {
		return false
	}
	return now.Sub(r.ConnectedSince.UTC()) >= runnerStableFor
}

func runnerName(r *models.Runner) string {
	if r.DisplayName != "" {
		return r.DisplayName
	}
	return r.Name
}

func (e *Engine) systemWorkspace() uint {
	if e.sysWorkspace == nil {
		return 0
	}
	return e.sysWorkspace()
}

// IsolationGap is a node whose tenant isolation is switched on but not in effect.
type IsolationGap struct {
	NodeID uint
	Name   string
	Reason string
	// Unreachable neither raises nor clears an alert: the offline alert covers it.
	Unreachable bool
}

type IsolationLister interface {
	IsolationGaps(ctx context.Context) ([]IsolationGap, error)
}

// SetIsolationLister enables the tenant-isolation scan.
func (e *Engine) SetIsolationLister(l IsolationLister) { e.isolation = l }

func (e *Engine) scanIsolation(ctx context.Context) {
	ws := e.systemWorkspace()
	if e.isolation == nil || ws == 0 {
		return
	}
	gaps, err := e.isolation.IsolationGaps(ctx)
	if err != nil {
		logger.Warn("alerting: isolation scan failed", "error", err)
		return
	}
	now := e.now().UTC()
	since, held := map[uint]time.Time{}, map[string]bool{}
	for _, g := range gaps {
		ref := fmt.Sprintf("node:%d", g.NodeID)
		key := signalDedup("node_isolation", ref)
		held[key] = true
		if g.Unreachable {
			continue
		}
		since[g.NodeID] = now
		if t, ok := e.isolationSince[g.NodeID]; ok {
			since[g.NodeID] = t
		}
		if now.Sub(since[g.NodeID]) < isolationGrace {
			continue
		}
		e.doFire(ctx, ws, intent{
			kind: fire, ruleKey: "node_isolation", dedupKey: key,
			category: models.CategoryNode, severity: models.AlertWarning,
			subjectType: "node", subjectRef: ref, subjectLink: fmt.Sprintf("/admin/nodes/%d", g.NodeID),
			minRole: models.WorkspaceRoleViewer, platform: true,
			title: "Tenant isolation not applied — " + g.Name,
			body:  "Isolation is on for this node but not in effect: " + g.Reason + ". Apps from different workspaces can reach each other there.",
		})
	}
	e.isolationSince = since
	e.resolveStale(ctx, models.CategoryNode, "node_isolation:", held)
}

// QuotaBreach is one workspace resource at/over the near-limit threshold.
type QuotaBreach struct {
	WorkspaceID uint
	Resource    string // human label, e.g. "apps"
	Used        int
	Limit       int
	// Unit, Hint and Link are optional; without them the breach reads as a plan count.
	Unit string
	Hint string
	Link string
}

// QuotaLister reports workspace resources at/over a usage fraction (0..1).
type QuotaLister interface {
	NearQuota(threshold float64) ([]QuotaBreach, error)
}

// SetQuotaLister enables the quota near-limit scan.
func (e *Engine) SetQuotaLister(q QuotaLister) { e.quota = q }

const quotaNearThreshold = 0.9

func (e *Engine) scanQuotas(ctx context.Context) {
	breaches, err := e.quota.NearQuota(quotaNearThreshold)
	if err != nil {
		logger.Warn("alerting: quota scan failed", "error", err)
		return
	}
	fired := map[string]bool{}
	for _, b := range breaches {
		ref := fmt.Sprintf("quota:%s", b.Resource)
		key := signalDedup("quota_near", ref)
		fired[key] = true
		e.doFire(ctx, b.WorkspaceID, intent{
			kind: fire, ruleKey: "quota_near", dedupKey: key,
			category: models.CategoryQuota, severity: models.AlertWarning,
			subjectType: "quota", subjectRef: ref, subjectLink: orDefault(b.Link, "/workspaces"),
			minRole: models.WorkspaceRoleAdmin,
			title:   fmt.Sprintf("Approaching %s quota", b.Resource),
			body:    quotaBody(b),
		})
	}
	e.resolveStale(ctx, models.CategoryQuota, "quota_near:", fired)
}

func quotaBody(b QuotaBreach) string {
	hint := orDefault(b.Hint, "Upgrade the plan or free resources.")
	if b.Unit == "" {
		return fmt.Sprintf("Using %d of %d %s. %s", b.Used, b.Limit, b.Resource, hint)
	}
	return fmt.Sprintf("Using %d %s of %d %s of %s. %s", b.Used, b.Unit, b.Limit, b.Unit, b.Resource, hint)
}

// The generic "condition no longer holds" reconciliation used by all scans.
func (e *Engine) resolveStale(ctx context.Context, category models.AlertCategory, prefix string, fired map[string]bool) {
	active, err := e.alerts.ListActiveByCategory(category)
	if err != nil {
		return
	}
	for i := range active {
		a := &active[i]
		if strings.HasPrefix(a.DedupKey, prefix) && !fired[a.DedupKey] {
			e.doResolve(ctx, a.WorkspaceID, a.DedupKey)
		}
	}
}

// Set-difference reconciliation lets a renewed cert auto-resolve without the producer tracking state.
func (e *Engine) scanCerts(ctx context.Context) {
	now := e.now().UTC()

	expiring, err := e.certs.ListExpiringBefore(now.Add(certExpiryWarn))
	if err != nil {
		logger.Warn("alerting: cert expiry scan failed", "error", err)
		return
	}
	failed, err := e.certs.ListByStatus(models.CertStatusFailed)
	if err != nil {
		logger.Warn("alerting: cert failure scan failed", "error", err)
		return
	}

	firedExpiring := map[string]bool{}
	for i := range expiring {
		c := &expiring[i]
		sev := models.AlertWarning
		if c.NotAfter.Sub(now) < certExpiryCritical {
			sev = models.AlertCritical
		}
		key := signalDedup("cert_expiring", certRef(c.ID))
		firedExpiring[key] = true
		e.doFire(ctx, c.WorkspaceID, certIntent(c, "cert_expiring", key, sev,
			fmt.Sprintf("TLS certificate expiring — %s", certName(c)),
			fmt.Sprintf("Expires %s. Check DNS and renewal.", c.NotAfter.Format("2006-01-02"))))
	}

	firedFailed := map[string]bool{}
	for i := range failed {
		c := &failed[i]
		key := signalDedup("cert_failed", certRef(c.ID))
		firedFailed[key] = true
		body := "Issuance or renewal failed."
		if c.LastError != "" {
			body = c.LastError
		}
		e.doFire(ctx, c.WorkspaceID, certIntent(c, "cert_failed", key, models.AlertCritical,
			fmt.Sprintf("Certificate issuance failed — %s", certName(c)), body))
	}

	// Auto-resolve: any active TLS alert whose condition is no longer present.
	active, err := e.alerts.ListActiveByCategory(models.CategoryTLS)
	if err != nil {
		return
	}
	for i := range active {
		a := &active[i]
		switch {
		case strings.HasPrefix(a.DedupKey, "cert_expiring:") && !firedExpiring[a.DedupKey]:
			e.doResolve(ctx, a.WorkspaceID, a.DedupKey)
		case strings.HasPrefix(a.DedupKey, "cert_failed:") && !firedFailed[a.DedupKey]:
			e.doResolve(ctx, a.WorkspaceID, a.DedupKey)
		}
	}
}

func certRef(id uint) string  { return fmt.Sprintf("cert:%d", id) }
func certLink(id uint) string { return fmt.Sprintf("/certificates/%d", id) }

func certName(c *models.Certificate) string {
	if c.DisplayName != "" {
		return c.DisplayName
	}
	if c.CommonName != "" {
		return c.CommonName
	}
	return c.Name
}

func certIntent(c *models.Certificate, ruleKey, dedupKey string, sev models.AlertSeverity, title, body string) intent {
	return intent{
		kind:        fire,
		ruleKey:     ruleKey,
		dedupKey:    dedupKey,
		category:    models.CategoryTLS,
		severity:    sev,
		subjectType: "certificate",
		subjectRef:  certRef(c.ID),
		subjectLink: certLink(c.ID),
		minRole:     models.WorkspaceRoleDeveloper,
		title:       title,
		body:        body,
	}
}
