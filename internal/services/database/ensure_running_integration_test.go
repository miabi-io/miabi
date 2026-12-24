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

//go:build integration

package database

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/crypto"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func (l localEngine) LocalID() uint { return 1 }

// Bare columns because sqlite cannot parse the models' gen_random_uuid() defaults.
func sqliteTables(t *testing.T, db *gorm.DB, list ...any) {
	t.Helper()
	for _, m := range list {
		sch, err := schema.Parse(m, &sync.Map{}, db.NamingStrategy)
		if err != nil {
			t.Fatal(err)
		}
		var cols []string
		for _, f := range sch.Fields {
			if f.DBName == "" {
				continue
			}
			col := `"` + f.DBName + `"`
			if f.DBName == "id" {
				col += " integer primary key"
			}
			if f.DataType == schema.Time {
				col += " datetime"
			}
			cols = append(cols, col)
		}
		if err := db.Exec(fmt.Sprintf("CREATE TABLE %q (%s)", sch.Table, strings.Join(cols, ","))).Error; err != nil {
			t.Fatal(err)
		}
		for _, rel := range sch.Relationships.Many2Many {
			var jc []string
			for _, f := range rel.JoinTable.Fields {
				if f.DBName != "" {
					jc = append(jc, `"`+f.DBName+`"`)
				}
			}
			if err := db.Exec(fmt.Sprintf("CREATE TABLE IF NOT EXISTS %q (%s)", rel.JoinTable.Table, strings.Join(jc, ","))).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestEnsureRunningBringsAStoppedMySQLUpAndStopsItAgain(t *testing.T) {
	dc, err := docker.New()
	if err != nil {
		t.Skip(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	id := fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000)
	host, net, vol := "mb-it-stopped-"+id, "mb-it-stopped-net-"+id, "mb-it-stopped-vol-"+id
	if _, err := dc.CreateNetwork(ctx, net, "bridge", false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dc.RemoveNetwork(context.Background(), net) })
	if _, err := dc.CreateVolume(ctx, vol, nil, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dc.RemoveVolume(context.Background(), vol, true) })
	const image, pass = "mysql:8.4", "adminpw123"
	if err := dc.PullImage(ctx, image, nil); err != nil {
		t.Skip(err)
	}
	cid, err := dc.RunContainer(ctx, docker.RunSpec{Name: host, Image: image, Env: []string{"MYSQL_ROOT_PASSWORD=" + pass},
		Networks: []string{net}, NetworkAliases: []string{host}, Mounts: map[string]string{vol: "/var/lib/mysql"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dc.RemoveContainer(context.Background(), cid, true) })

	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqliteTables(t, db, &models.DatabaseInstance{}, &models.Database{}, &models.Network{}, &models.Server{})
	crypto.Init("integration-secret-integration-secret")
	enc, err := crypto.Encrypt(pass)
	if err != nil {
		t.Fatal(err)
	}
	repo := repositories.NewDatabaseRepository(db)
	inst := &models.DatabaseInstance{WorkspaceID: 1, ServerID: 1, Name: "mysql", Engine: models.DBEngineMySQL, Image: image, Version: "8.4",
		Host: host, Port: 3306, AdminUser: "root", AdminPasswordEnc: enc, NetworkName: net, VolumeName: vol, ContainerID: cid, Status: models.DBStatusRunning}
	if err := repo.Create(inst); err != nil {
		t.Fatal(err)
	}
	s := NewService(repo, localEngine{dc}, nil)
	if err := s.waitReady(ctx, inst); err != nil {
		t.Fatal(err)
	}
	if err := s.execDDL(ctx, inst, []string{"CREATE DATABASE shop", "CREATE TABLE shop.items (id int)", "INSERT INTO shop.items VALUES (1),(2),(3)"}); err != nil {
		t.Fatal(err)
	}
	if started, _, err := s.EnsureRunning(ctx, inst); err != nil || started {
		t.Fatalf("running server: started = %v, err = %v; want it left alone", started, err)
	}
	if err := s.Stop(ctx, inst); err != nil {
		t.Fatal(err)
	}

	started, release, err := s.EnsureRunning(ctx, inst)
	if err != nil || !started {
		t.Fatalf("stopped server: started = %v, err = %v", started, err)
	}
	out, err := s.execQuery(ctx, inst, "SELECT count(*) FROM shop.items")
	if err != nil || !strings.Contains(out, "3") {
		t.Fatalf("rows = %q, err = %v; want the 3 written before the stop", out, err)
	}

	release()
	after, err := repo.FindInWorkspace(1, inst.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != models.DBStatusStopped || s.LiveStatus(ctx, after).Running {
		t.Fatalf("status = %q; want it stopped again", after.Status)
	}
}
