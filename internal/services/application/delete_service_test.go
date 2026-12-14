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

package application

import (
	"context"
	"sort"
	"strings"
	"testing"

	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/node"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type removeFake struct {
	docker.Client
	removed *[]string
	err     error
}

func (f removeFake) ServiceRemove(_ context.Context, name string) error {
	*f.removed = append(*f.removed, name)
	return f.err
}

type removeClients struct {
	NodeDocker
	c docker.Client
}

func (r removeClients) For(uint) (docker.Client, error) { return r.c, nil }

func TestRemoveServiceUsesTheAliasEvenWithoutARelease(t *testing.T) {
	var removed []string
	s := &Service{clients: removeClients{c: removeFake{removed: &removed}}}
	app := &models.Application{ID: 72, Name: "crash-svc", RuntimeKind: models.RuntimeService}

	s.removeService(context.Background(), app)

	if len(removed) != 1 || removed[0] != node.AppAlias(app) {
		t.Fatalf("removed %v, want [%s]", removed, node.AppAlias(app))
	}
}

func TestRemoveServiceToleratesAnAlreadyRemovedService(t *testing.T) {
	var removed []string
	s := &Service{clients: removeClients{c: removeFake{removed: &removed, err: docker.ErrNotFound}}}
	s.removeService(context.Background(), &models.Application{ID: 1, RuntimeKind: models.RuntimeService})
	if len(removed) != 1 {
		t.Fatalf("removed %v", removed)
	}
}

type sweepFake struct {
	docker.Client
	list    []docker.Container
	removed *[]string
}

func (f sweepFake) ListContainers(context.Context, bool) ([]docker.Container, error) {
	return f.list, nil
}
func (f sweepFake) StopContainer(context.Context, string, int) error { return nil }
func (f sweepFake) RemoveContainer(_ context.Context, id string, _ bool) error {
	*f.removed = append(*f.removed, id)
	return nil
}

// A deploy still in flight when the delete starts has a container no release points at yet.
func TestRemoveAppContainersSweepsUnreleasedContainers(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Release{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.Release{ApplicationID: 7, Active: true, ContainerID: "active"}).Error; err != nil {
		t.Fatal(err)
	}
	var removed []string
	fake := sweepFake{removed: &removed, list: []docker.Container{
		{ID: "active", Labels: map[string]string{docker.LabelApp: "7"}},
		{ID: "inflight", Labels: map[string]string{docker.LabelApp: "7"}},
		{ID: "other-app", Labels: map[string]string{docker.LabelApp: "70"}},
		{ID: "unlabelled"},
	}}
	s := &Service{clients: removeClients{c: fake}, releases: repositories.NewReleaseRepository(db)}

	s.removeAppContainers(context.Background(), &models.Application{ID: 7, Name: "web"})

	sort.Strings(removed)
	if strings.Join(removed, ",") != "active,inflight" {
		t.Fatalf("removed %v, want [active inflight]", removed)
	}
}
