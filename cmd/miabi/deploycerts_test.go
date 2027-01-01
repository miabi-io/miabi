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
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/proxy"
	"github.com/miabi-io/miabi/internal/services/cluster"
	"github.com/miabi-io/miabi/internal/services/route"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestDeploySyncKeepsCertificates(t *testing.T) {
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
	if err := db.AutoMigrate(&models.Workspace{}, &models.Cluster{}, &models.Certificate{}, &models.Domain{}, &models.Application{}, &models.AppEnvVar{}, &models.AppPort{}, &models.Release{}, &models.Route{}, &models.Middleware{}, &models.Server{}); err != nil {
		t.Fatal(err)
	}
	create := func(v any) {
		t.Helper()
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	system := models.Workspace{Name: "system", System: true}
	create(&system)
	tenant := models.Workspace{Name: "tenant"}
	create(&tenant)
	cert := func(ws uint, pem string, names ...string) *uint {
		c := models.Certificate{WorkspaceID: ws, Name: strings.ToLower(pem), CertPEM: pem, KeyEnc: "KEY", DNSNames: names, Status: models.CertStatusActive, NotAfter: time.Now().Add(time.Hour)}
		create(&c)
		return &c.ID
	}
	edge := models.Cluster{Name: "default", IsDefault: true, ExternalBaseDomain: "apps.example.com", ExternalCertificateID: cert(system.ID, "CLUSTER", "*.apps.example.com")}
	create(&edge)
	create(&models.Domain{WorkspaceID: tenant.ID, Name: "own.io", Verified: true})
	create(&models.Domain{WorkspaceID: tenant.ID, Name: "attached.io", Verified: true, CertificateID: cert(tenant.ID, "ATTACHED", "attached.io")})
	release := uint(1)
	app := models.Application{WorkspaceID: tenant.ID, Name: "web", CurrentReleaseID: &release, ClusterID: edge.ID}
	create(&app)
	for _, rt := range []models.Route{
		{Name: "own", Hosts: []string{"own.io"}, TLSMode: models.RouteTLSCustom, CertificateID: cert(tenant.ID, "OWN", "own.io")},
		{Name: "attached", Hosts: []string{"attached.io"}, TLSMode: models.RouteTLSACME},
		{Name: "generated", Hosts: []string{"web.apps.example.com"}, TLSMode: models.RouteTLSACME, Generated: true},
	} {
		rt.WorkspaceID, rt.ApplicationID, rt.Enabled = tenant.ID, app.ID, true
		create(&rt)
	}

	dir := t.TempDir()
	routes := route.NewService(repositories.NewRouteRepository(db), repositories.NewMiddlewareRepository(db), repositories.NewApplicationRepository(db), repositories.NewReleaseRepository(db), repositories.NewServerRepository(db), proxy.NewGoma(dir))
	routes.SetDomains(repositories.NewDomainRepository(db))
	clusters := cluster.NewService(nil, nil)
	clusters.SetStore(repositories.NewClusterRepository(db))
	wireDeployCertificates(routes, clusters, db)
	if err := routes.SyncWorkspaceProxy(context.Background(), tenant.ID); err != nil {
		t.Fatal(err)
	}

	files, err := filepath.Glob(filepath.Join(dir, "*.yml"))
	if err != nil || len(files) != 1 {
		t.Fatalf("gateway files = %v (%v), want one", files, err)
	}
	body, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, pem := range []string{"OWN", "ATTACHED", "CLUSTER"} {
		if !strings.Contains(string(body), "cert: "+base64.StdEncoding.EncodeToString([]byte(pem))) {
			t.Errorf("the %s certificate is missing from the gateway file:\n%s", pem, body)
		}
	}
}
