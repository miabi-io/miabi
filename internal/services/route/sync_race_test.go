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

package route

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/proxy"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type pausingProxy struct {
	*proxy.Goma
	reached chan struct{}
	resume  chan struct{}
	writes  chan int
}

func (p *pausingProxy) SyncWorkspace(ctx context.Context, ws uint, routes []proxy.RenderedRoute, mws []proxy.RenderedMiddleware) error {
	if len(routes) == 2 {
		close(p.reached)
		<-p.resume
	}
	err := p.Goma.SyncWorkspace(ctx, ws, routes, mws)
	p.writes <- len(routes)
	return err
}

func TestSyncWorkspaceProxyKeepsTheNewestState(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	// The uid default is Postgres-only.
	if err := db.Callback().Raw().Before("gorm:raw").Register("test:drop_uuid_default", func(tx *gorm.DB) {
		if sql := tx.Statement.SQL.String(); strings.Contains(sql, "gen_random_uuid()") {
			tx.Statement.SQL.Reset()
			tx.Statement.SQL.WriteString(strings.ReplaceAll(sql, " DEFAULT gen_random_uuid()", ""))
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Application{}, &models.AppEnvVar{}, &models.AppPort{}, &models.Release{}, &models.Route{}, &models.Middleware{}, &models.Server{}); err != nil {
		t.Fatal(err)
	}
	release := uint(1)
	for _, name := range []string{"kept", "deleted"} {
		app := models.Application{WorkspaceID: 3, Name: name, CurrentReleaseID: &release}
		if err := db.Create(&app).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&models.Route{WorkspaceID: 3, ApplicationID: app.ID, Name: name, Hosts: []string{name + ".example.com"}, Enabled: true}).Error; err != nil {
			t.Fatal(err)
		}
	}

	dir := t.TempDir()
	p := &pausingProxy{Goma: proxy.NewGoma(dir), reached: make(chan struct{}), resume: make(chan struct{}), writes: make(chan int, 2)}
	newService := func() *Service {
		return NewService(repositories.NewRouteRepository(db), repositories.NewMiddlewareRepository(db), repositories.NewApplicationRepository(db), repositories.NewReleaseRepository(db), repositories.NewServerRepository(db), p)
	}
	errs := make(chan error, 2)
	run := func() { errs <- newService().SyncWorkspaceProxy(context.Background(), 3) }

	go run()
	select {
	case <-p.reached:
	case err := <-errs:
		t.Fatalf("the first sync did not render both routes (error: %v)", err)
	}
	if err := db.Where("name = ?", "deleted").Delete(&models.Route{}).Error; err != nil {
		t.Fatal(err)
	}
	go run()
	// Without the lock the newer sync writes here, and the paused one then overwrites it.
	select {
	case <-p.writes:
	case <-time.After(300 * time.Millisecond):
	}
	close(p.resume)
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}

	body, err := os.ReadFile(filepath.Join(dir, "mb-ws3.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "kept.example.com") || strings.Contains(string(body), "deleted.example.com") {
		t.Fatalf("gateway file does not match the database:\n%s", body)
	}
}
