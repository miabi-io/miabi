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
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func historyService(t *testing.T) (*Service, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.TemplateInstallEvent{}); err != nil {
		t.Fatal(err)
	}
	return NewService(nil, nil, nil, nil, repositories.NewTemplateInstallRepository(db), nil), db
}

func TestUserErrorsAreNotFailures(t *testing.T) {
	if !isUserError(fmt.Errorf("%w: site_url", ErrMissingInput)) {
		t.Error("a missing input is the user's mistake")
	}
	if isUserError(errors.New("create application \"web\": no space left")) {
		t.Error("a runtime error is a real failure")
	}
}

func TestRecordFailureLogsAResolvedTemplate(t *testing.T) {
	s, db := historyService(t)
	s.recordFailure(7, InstallInput{Name: "postgresql"}, errors.New(strings.Repeat("x", 2*maxEventError)))
	s.recordFailure(7, InstallInput{Name: "no-such-template"}, errors.New("boom"))

	var events []models.TemplateInstallEvent
	if err := db.Find(&events).Error; err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 {
		t.Fatalf("only a resolvable template is recorded, got %+v", events)
	}
	e := events[0]
	if e.Action != models.TemplateInstallFailed || e.TemplateName != "postgresql" || e.WorkspaceID != 7 || e.Version == "" {
		t.Errorf("unexpected event %+v", e)
	}
	if len(e.Error) != maxEventError {
		t.Errorf("error should be capped at %d, got %d", maxEventError, len(e.Error))
	}
}

func TestPublicUsageReportsOnlyPublicTemplates(t *testing.T) {
	s, db := historyService(t)
	if err := db.AutoMigrate(&models.TemplateInstall{}); err != nil {
		t.Fatal(err)
	}
	for _, in := range []models.TemplateInstall{
		{WorkspaceID: 1, Source: SourceOfficial, TemplateName: "postgresql", Version: "1.0.0"},
		{WorkspaceID: 1, Source: SourceCustom, TemplateName: "postgresql", Version: "1.0.0"},
		{WorkspaceID: 2, Source: SourceCommunity, TemplateName: "acme-internal-crm", Version: "1.0.0"},
	} {
		if err := db.Create(&in).Error; err != nil {
			t.Fatal(err)
		}
		s.logEvent(models.TemplateInstallEvent{InstallID: in.ID, WorkspaceID: in.WorkspaceID, TemplateName: in.TemplateName,
			Source: in.Source, Version: in.Version, Action: models.TemplateInstalled})
	}
	s.logEvent(models.TemplateInstallEvent{WorkspaceID: 1, TemplateName: "postgresql", Source: SourceOfficial, Action: models.TemplateInstalled})

	usage, err := s.PublicUsage()
	if err != nil {
		t.Fatal(err)
	}
	if len(usage) != 1 || usage[0].Name != "postgresql" || usage[0].Active != 1 || usage[0].Installs != 2 {
		t.Fatalf("custom installs and names outside the public catalog must not be reported: %+v", usage)
	}
}

func TestInsightsSeparatesLiveOrphanedAndOutdated(t *testing.T) {
	s, db := historyService(t)
	if err := db.AutoMigrate(&models.TemplateInstall{}); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		"CREATE TABLE applications (id INTEGER PRIMARY KEY, deleted_at DATETIME)",
		"CREATE TABLE databases (id INTEGER PRIMARY KEY, deleted_at DATETIME)",
		"CREATE TABLE workspaces (id INTEGER PRIMARY KEY, name TEXT, deleted_at DATETIME)",
		"INSERT INTO applications (id) VALUES (10)",
		"INSERT INTO workspaces (id, name) VALUES (1, 'shop')",
	} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	latest, ok := GetEntry("postgresql")
	if !ok {
		t.Fatal("postgresql should be in the embedded catalog")
	}
	for _, in := range []models.TemplateInstall{
		{WorkspaceID: 1, Source: SourceOfficial, TemplateName: "postgresql", Version: "0.0.1", AppIDs: []uint{10}},
		{WorkspaceID: 1, Source: SourceOfficial, TemplateName: "postgresql", Version: latest.Version, AppIDs: []uint{11}},
	} {
		if err := db.Create(&in).Error; err != nil {
			t.Fatal(err)
		}
	}
	s.logEvent(models.TemplateInstallEvent{WorkspaceID: 1, TemplateName: "postgresql", Source: SourceOfficial, Action: models.TemplateInstalled})
	s.logEvent(models.TemplateInstallEvent{WorkspaceID: 1, TemplateName: "postgresql", Source: SourceOfficial, Action: models.TemplateUninstalled})
	s.logEvent(models.TemplateInstallEvent{WorkspaceID: 1, TemplateName: "postgresql", Source: SourceOfficial, Action: models.TemplateInstalled,
		OccurredAt: time.Now().AddDate(0, -2, 0)})

	out, err := s.Insights(time.Now().AddDate(0, 0, -30))
	if err != nil {
		t.Fatal(err)
	}
	var pg TemplateInsight
	for _, ti := range out.Templates {
		if ti.Name == "postgresql" {
			pg = ti
		}
	}
	want := InsightCounts{Active: 1, Orphaned: 1, Outdated: 1, Installs: 1, Uninstalls: 1}
	if pg.InsightCounts != want || !pg.InCatalog {
		t.Fatalf("postgresql insight = %+v, want %+v", pg, want)
	}
	if out.Summary.InUse != 1 || out.Summary.Active != 1 {
		t.Errorf("summary = %+v", out.Summary)
	}

	d, err := s.TemplateInsightDetail("postgresql", time.Now().AddDate(0, 0, -30))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Installs) != 2 || d.Installs[0].WorkspaceName != "shop" || len(d.Versions) != 1 || d.Versions[0].Version != "0.0.1" {
		t.Errorf("detail = %+v", d)
	}
	if len(d.Daily) < 30 || d.Daily[len(d.Daily)-1].Installs != 1 {
		t.Errorf("daily series should end today with one install: %+v", d.Daily[len(d.Daily)-1])
	}
}
