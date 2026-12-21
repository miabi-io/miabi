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

package marketplace

import (
	"errors"
	"sort"
	"time"

	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/marketplace/manifest"
)

var ErrInsightsUnavailable = errors.New("install history is not available")

type InsightCounts struct {
	Active     int64 `json:"active"`
	Orphaned   int64 `json:"orphaned"`
	Outdated   int64 `json:"outdated"`
	Installs   int64 `json:"installs"`
	Uninstalls int64 `json:"uninstalls"`
	Upgrades   int64 `json:"upgrades"`
	Failures   int64 `json:"failures"`
}

type TemplateInsight struct {
	Name            string     `json:"name"`
	DisplayName     string     `json:"display_name"`
	Source          string     `json:"source"`
	Category        string     `json:"category,omitempty"`
	Icon            string     `json:"icon,omitempty"`
	Version         string     `json:"version,omitempty"`
	Verified        bool       `json:"verified,omitempty"`
	Deprecated      bool       `json:"deprecated,omitempty"`
	InCatalog       bool       `json:"in_catalog"`
	GlobalInstalls  int64      `json:"global_installs,omitempty"`
	GlobalActive    int64      `json:"global_active,omitempty"`
	LastInstalledAt *time.Time `json:"last_installed_at,omitempty"`
	InsightCounts
}

type InsightsSummary struct {
	Since     time.Time `json:"since"`
	Templates int       `json:"templates"`
	InUse     int       `json:"in_use"`
	InsightCounts
}

type Insights struct {
	Summary   InsightsSummary   `json:"summary"`
	Templates []TemplateInsight `json:"templates"`
}

type InstallStatus string

const (
	InstallLive     InstallStatus = "live"
	InstallOrphaned InstallStatus = "orphaned"
)

type InstallRow struct {
	ID            uint          `json:"id"`
	WorkspaceID   uint          `json:"workspace_id"`
	WorkspaceName string        `json:"workspace_name"`
	DisplayName   string        `json:"display_name,omitempty"`
	Source        string        `json:"source"`
	Version       string        `json:"version"`
	Outdated      bool          `json:"outdated"`
	Status        InstallStatus `json:"status"`
	InstalledAt   time.Time     `json:"installed_at"`
}

type VersionShare struct {
	Version string `json:"version"`
	Active  int64  `json:"active"`
}

type DayPoint struct {
	Day        string `json:"day"`
	Installs   int64  `json:"installs"`
	Uninstalls int64  `json:"uninstalls"`
	Upgrades   int64  `json:"upgrades"`
	Failures   int64  `json:"failures"`
}

type TemplateInsightDetail struct {
	Template TemplateInsight `json:"template"`
	Versions []VersionShare  `json:"versions"`
	Daily    []DayPoint      `json:"daily"`
	Installs []InstallRow    `json:"installs"`
}

// An install is orphaned once every app and database it created is gone, i.e. it was removed outside Uninstall.
func installStatus(in models.TemplateInstall, apps, dbs map[uint]bool) InstallStatus {
	if len(in.AppIDs) == 0 && len(in.DatabaseIDs) == 0 {
		return InstallLive
	}
	for _, id := range in.AppIDs {
		if apps[id] {
			return InstallLive
		}
	}
	for _, id := range in.DatabaseIDs {
		if dbs[id] {
			return InstallLive
		}
	}
	return InstallOrphaned
}

func (s *Service) catalogByName() map[string]CatalogEntry {
	out := map[string]CatalogEntry{}
	for _, e := range s.ListPublic() {
		out[e.Name] = e
	}
	return out
}

func isOutdated(in models.TemplateInstall, catalog map[string]CatalogEntry) bool {
	if in.Source == SourceCustom {
		return false
	}
	e, ok := catalog[in.TemplateName]
	return ok && manifest.CompareVersions(in.Version, e.Version) < 0
}

func (c *InsightCounts) addEvent(a models.TemplateInstallAction, n int64) {
	switch a {
	case models.TemplateInstalled:
		c.Installs += n
	case models.TemplateUninstalled:
		c.Uninstalls += n
	case models.TemplateUpgraded:
		c.Upgrades += n
	case models.TemplateInstallFailed, models.TemplateUpgradeFailed:
		c.Failures += n
	}
}

func insightFromEntry(e CatalogEntry) TemplateInsight {
	return TemplateInsight{Name: e.Name, DisplayName: e.DisplayName, Source: e.Source, Category: e.Category, Icon: e.Icon,
		Version: e.Version, Verified: e.Verified, Deprecated: e.Deprecated, InCatalog: true,
		GlobalInstalls: e.Installs, GlobalActive: e.Active}
}

// Insights lists every catalog template, plus any installed one the catalog no longer has, with this platform's usage.
func (s *Service) Insights(since time.Time) (*Insights, error) {
	if s.installs == nil {
		return nil, ErrInsightsUnavailable
	}
	installs, err := s.installs.ListAll()
	if err != nil {
		return nil, err
	}
	counts, err := s.installs.EventCountsSince(since)
	if err != nil {
		return nil, err
	}
	apps, dbs, err := s.installs.LiveResourceIDs()
	if err != nil {
		return nil, err
	}
	catalog := s.catalogByName()

	rows := map[string]*TemplateInsight{}
	for name, e := range catalog {
		ti := insightFromEntry(e)
		rows[name] = &ti
	}
	row := func(name, source, display string) *TemplateInsight {
		if r, ok := rows[name]; ok {
			return r
		}
		r := &TemplateInsight{Name: name, Source: source, DisplayName: display}
		rows[name] = r
		return r
	}
	for _, in := range installs {
		r := row(in.TemplateName, in.Source, in.TemplateDisplayName)
		if installStatus(in, apps, dbs) == InstallOrphaned {
			r.Orphaned++
			continue
		}
		r.Active++
		if isOutdated(in, catalog) {
			r.Outdated++
		}
		if r.LastInstalledAt == nil || in.CreatedAt.After(*r.LastInstalledAt) {
			at := in.CreatedAt
			r.LastInstalledAt = &at
		}
	}
	for _, c := range counts {
		row(c.TemplateName, "", c.TemplateName).addEvent(c.Action, c.N)
	}

	out := &Insights{Summary: InsightsSummary{Since: since}, Templates: make([]TemplateInsight, 0, len(rows))}
	for _, r := range rows {
		if r.DisplayName == "" {
			r.DisplayName = r.Name
		}
		sm := &out.Summary
		sm.Active += r.Active
		sm.Orphaned += r.Orphaned
		sm.Outdated += r.Outdated
		sm.Installs += r.Installs
		sm.Uninstalls += r.Uninstalls
		sm.Upgrades += r.Upgrades
		sm.Failures += r.Failures
		if r.Active > 0 {
			sm.InUse++
		}
		out.Templates = append(out.Templates, *r)
	}
	out.Summary.Templates = len(out.Templates)
	sort.Slice(out.Templates, func(i, j int) bool {
		a, b := out.Templates[i], out.Templates[j]
		if a.Active != b.Active {
			return a.Active > b.Active
		}
		return a.Name < b.Name
	})
	return out, nil
}

func (s *Service) TemplateInsightDetail(name string, since time.Time) (*TemplateInsightDetail, error) {
	if s.installs == nil {
		return nil, ErrInsightsUnavailable
	}
	installs, err := s.installs.ListByTemplate(name)
	if err != nil {
		return nil, err
	}
	events, err := s.installs.EventsForTemplate(name, since)
	if err != nil {
		return nil, err
	}
	catalog := s.catalogByName()
	e, inCatalog := catalog[name]
	if !inCatalog && len(installs) == 0 && len(events) == 0 {
		return nil, ErrTemplateNotFound
	}
	apps, dbs, err := s.installs.LiveResourceIDs()
	if err != nil {
		return nil, err
	}
	wsIDs := make([]uint, 0, len(installs))
	for _, in := range installs {
		wsIDs = append(wsIDs, in.WorkspaceID)
	}
	names, err := s.installs.WorkspaceNames(wsIDs)
	if err != nil {
		return nil, err
	}

	d := &TemplateInsightDetail{Versions: []VersionShare{}, Installs: []InstallRow{}, Daily: dailySeries(events, since)}
	if inCatalog {
		d.Template = insightFromEntry(e)
	} else {
		d.Template = TemplateInsight{Name: name, DisplayName: name}
	}
	byVersion := map[string]int64{}
	for _, in := range installs {
		st := installStatus(in, apps, dbs)
		row := InstallRow{ID: in.ID, WorkspaceID: in.WorkspaceID, WorkspaceName: names[in.WorkspaceID], DisplayName: in.DisplayName,
			Source: in.Source, Version: in.Version, Outdated: isOutdated(in, catalog), Status: st, InstalledAt: in.CreatedAt}
		d.Installs = append(d.Installs, row)
		if !inCatalog && d.Template.Source == "" {
			d.Template.Source, d.Template.DisplayName = in.Source, in.TemplateDisplayName
		}
		if st == InstallOrphaned {
			d.Template.Orphaned++
			continue
		}
		d.Template.Active++
		byVersion[in.Version]++
		if row.Outdated {
			d.Template.Outdated++
		}
		if d.Template.LastInstalledAt == nil || in.CreatedAt.After(*d.Template.LastInstalledAt) {
			at := in.CreatedAt
			d.Template.LastInstalledAt = &at
		}
	}
	for _, ev := range events {
		d.Template.addEvent(ev.Action, 1)
	}
	for v, n := range byVersion {
		d.Versions = append(d.Versions, VersionShare{Version: v, Active: n})
	}
	sort.Slice(d.Versions, func(i, j int) bool { return manifest.CompareVersions(d.Versions[i].Version, d.Versions[j].Version) > 0 })
	return d, nil
}

// dailySeries has one point per UTC day from since to today, zeros included, so a chart needs no gap filling.
func dailySeries(events []models.TemplateInstallEvent, since time.Time) []DayPoint {
	start := since.UTC().Truncate(24 * time.Hour)
	end := time.Now().UTC().Truncate(24 * time.Hour)
	idx := map[string]int{}
	var out []DayPoint
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		key := d.Format(time.DateOnly)
		idx[key] = len(out)
		out = append(out, DayPoint{Day: key})
	}
	for _, ev := range events {
		i, ok := idx[ev.OccurredAt.UTC().Format(time.DateOnly)]
		if !ok {
			continue
		}
		p := &out[i]
		switch ev.Action {
		case models.TemplateInstalled:
			p.Installs++
		case models.TemplateUninstalled:
			p.Uninstalls++
		case models.TemplateUpgraded:
			p.Upgrades++
		case models.TemplateInstallFailed, models.TemplateUpgradeFailed:
			p.Failures++
		}
	}
	return out
}

func (s *Service) TemplateEvents(name string, limit, offset int) ([]models.TemplateInstallEvent, int64, error) {
	if s.installs == nil {
		return nil, 0, ErrInsightsUnavailable
	}
	return s.installs.PageEvents(name, limit, offset)
}
