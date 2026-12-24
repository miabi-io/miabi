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

package storage

import (
	"context"
	"errors"
	"testing"

	"github.com/miabi-io/miabi/internal/docker"

	"github.com/miabi-io/miabi/internal/models"
)

type fakeClasses struct {
	byName      map[string]*models.StorageClass
	nodeDefault string
	ensured     []string
	removed     []string
	resolveEr   error
}

func (f *fakeClasses) Resolve(serverID uint, name string) (*models.StorageClass, error) {
	if f.resolveEr != nil {
		return nil, f.resolveEr
	}
	if name == "" {
		name = f.nodeDefault
	}
	c, ok := f.byName[name]
	if !ok {
		return nil, errors.New("storage class not found: " + name)
	}
	return c, nil
}

func (f *fakeClasses) EnsureDir(_ context.Context, c *models.StorageClass, dockerName string) error {
	f.ensured = append(f.ensured, c.Name+":"+dockerName)
	return nil
}

func (f *fakeClasses) RemoveDir(_ context.Context, c *models.StorageClass, dockerName string) error {
	f.removed = append(f.removed, c.Name+":"+dockerName)
	return nil
}

func (f *fakeClasses) DiskUsageAll(context.Context, *models.StorageClass) (map[string]int64, error) {
	return nil, nil
}

func (f *fakeClasses) ListManaged() ([]models.StorageClass, error) { return nil, nil }

func catalog() *fakeClasses {
	return &fakeClasses{
		byName: map[string]*models.StorageClass{
			models.DefaultStorageClassName: {Name: models.DefaultStorageClassName, Enabled: true, IsDefault: true},
			"ssd-fast":                     {Name: "ssd-fast", Path: "/mnt/ssd1/miabi", Enabled: true},
			"bulk":                         {Name: "bulk", Path: "/mnt/ssd3/miabi", Enabled: true},
		},
		nodeDefault: models.DefaultStorageClassName,
	}
}

func TestResolveClassWithoutCatalog(t *testing.T) {
	s := &Service{}
	c, err := s.resolveClass(1, 0, "ssd-fast")
	if err != nil || c != nil {
		t.Fatalf("expected no class and no error, got %+v / %v", c, err)
	}
}

func TestResolveClassNamedAndDefaulted(t *testing.T) {
	f := catalog()
	s := &Service{classes: f}

	named, err := s.resolveClass(1, 0, "ssd-fast")
	if err != nil {
		t.Fatalf("named class: %v", err)
	}
	if named.Name != "ssd-fast" {
		t.Fatalf("named class = %q, want ssd-fast", named.Name)
	}

	// Unstated: the node's default decides, so a manifest that names no class stays portable.
	implicit, err := s.resolveClass(1, 0, "")
	if err != nil {
		t.Fatalf("implicit class: %v", err)
	}
	if implicit.Name != models.DefaultStorageClassName {
		t.Fatalf("implicit class = %q, want the built-in default", implicit.Name)
	}
}

func TestPortableClassFallsBackToTheDefault(t *testing.T) {
	f := catalog()
	f.nodeDefault = "bulk"
	s := &Service{classes: f}

	if got := s.PortableClass(1, 1, "ssd-fast"); got != "ssd-fast" {
		t.Fatalf("a class this install has = %q, want it kept", got)
	}
	got := s.PortableClass(1, 1, "extra-data")
	if got != "" {
		t.Fatalf("a class this install lacks = %q, want none", got)
	}
	placed, _, err := s.PlaceVolume(context.Background(), 1, 1, got, "mb-db-x-1-data")
	if err != nil || placed != "bulk" {
		t.Fatalf("placed on %q (%v), want the node's default", placed, err)
	}
}

func TestReclaimSkipsTheBuiltinClass(t *testing.T) {
	f := catalog()
	s := &Service{classes: f}
	// The built-in class owns no directory: docker volume rm already removed everything.
	s.reclaim(context.Background(), &models.Volume{
		StorageClassName: models.DefaultStorageClassName, DockerName: "mb-vol-1-data",
	})
	if len(f.removed) != 0 {
		t.Fatalf("expected no reclaim for the built-in class, got %v", f.removed)
	}
}

func TestReclaimRemovesAManagedClassDirectory(t *testing.T) {
	f := catalog()
	s := &Service{classes: f}
	// Without this, docker volume rm would leave every byte of data on the operator's SSD.
	s.reclaim(context.Background(), &models.Volume{
		StorageClassName: "ssd-fast", DockerName: "mb-vol-1-data",
	})
	if len(f.removed) != 1 || f.removed[0] != "ssd-fast:mb-vol-1-data" {
		t.Fatalf("expected the volume directory to be reclaimed, got %v", f.removed)
	}
}

// fakeServerInfo answers the node-existence question; a node not in the set has been deleted.
type fakeServerInfo struct{ exists map[uint]bool }

func (f fakeServerInfo) Get(id uint) (*models.Server, error) {
	if f.exists[id] {
		return &models.Server{ID: id}, nil
	}
	return nil, errors.New("node not found")
}

type localOnlyClients struct{ local uint }

func (l localOnlyClients) For(uint) (docker.Client, error) { return nil, errors.New("offline") }
func (l localOnlyClients) LocalID() uint                   { return l.local }

// A volume on a deleted node used to be undeletable: there is no engine left to ask.
func TestVolumeNodeGone(t *testing.T) {
	s := &Service{
		clients:    localOnlyClients{local: 1},
		serverInfo: fakeServerInfo{exists: map[uint]bool{1: true, 2: true}},
	}

	if s.nodeGone(&models.Volume{ServerID: 2}) {
		t.Error("a node that still exists must not read as gone")
	}
	if !s.nodeGone(&models.Volume{ServerID: 9}) {
		t.Error("a deleted node must read as gone, so its volumes can be cleaned up")
	}
	if s.nodeGone(&models.Volume{ServerID: 1}) {
		t.Error("the local node must never read as gone")
	}
	// Unwired: assume the node is fine rather than drop a row on a guess.
	if (&Service{}).nodeGone(&models.Volume{ServerID: 9}) {
		t.Error("with no server lookup wired, nothing may be declared orphaned")
	}
}
