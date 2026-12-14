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

package apply

import (
	"errors"
	"strings"
	"testing"

	"github.com/miabi-io/miabi/internal/declarative"
	"github.com/miabi-io/miabi/internal/models"
)

func TestRefuseImmutableStorageClass(t *testing.T) {
	// Converging would recreate the volume and destroy tenant data from a git push.
	ch := declarative.Change{
		Action: declarative.ActionUpdate, Kind: declarative.KindVolume, Name: "pgdata",
		Fields: []declarative.FieldDiff{{Field: "storage.class", From: "ssd-fast", To: "bulk"}},
	}
	err := refuseImmutable(ch)
	if !errors.Is(err, ErrInvalidManifest) {
		t.Fatalf("expected ErrInvalidManifest, got %v", err)
	}
	if !strings.Contains(err.Error(), "ssd-fast") || !strings.Contains(err.Error(), "bulk") {
		t.Fatalf("the error should name both classes, got %q", err)
	}
}

func TestRefuseImmutableStillRefusesAMove(t *testing.T) {
	ch := declarative.Change{
		Action: declarative.ActionUpdate, Kind: declarative.KindVolume, Name: "pgdata",
		Fields: []declarative.FieldDiff{{Field: "placement.location", From: "dc1", To: "dc2"}},
	}
	if err := refuseImmutable(ch); !errors.Is(err, ErrInvalidManifest) {
		t.Fatalf("expected ErrInvalidManifest, got %v", err)
	}
}

// Size is a quota number, so changing it moves no data.
func TestRefuseImmutableAllowsAResize(t *testing.T) {
	ch := declarative.Change{
		Action: declarative.ActionUpdate, Kind: declarative.KindVolume, Name: "pgdata",
		Fields: []declarative.FieldDiff{{Field: "size", From: "5Gi", To: "10Gi"}},
	}
	if err := refuseImmutable(ch); err != nil {
		t.Fatalf("a resize must be allowed, got %v", err)
	}
}

// Plans carry sizes as quantities, so the resize must parse "32Mi", not a byte count.
func TestResizeVolumeParsesThePlanQuantity(t *testing.T) {
	s := &Service{}
	ch := declarative.Change{
		Action: declarative.ActionUpdate, Kind: declarative.KindVolume, Name: "git-data",
		Fields: []declarative.FieldDiff{{Field: "size", From: "64Mi", To: "32Mi"}},
	}
	if err := s.resizeVolume(1, ch); err == nil || strings.Contains(err.Error(), "invalid size") {
		t.Fatalf("32Mi must parse and reach the volume lookup, got %v", err)
	}
	ch.Fields[0].To = "lots"
	if err := s.resizeVolume(1, ch); !errors.Is(err, ErrInvalidManifest) {
		t.Fatalf("an unparsable size must be refused, got %v", err)
	}
}

func TestRefuseImmutableRefusesANodeMove(t *testing.T) {
	ch := declarative.Change{
		Action: declarative.ActionUpdate, Kind: declarative.KindVolume, Name: "pgdata",
		Fields: []declarative.FieldDiff{{Field: "placement.node", From: "safari-01", To: "safari-02"}},
	}
	err := refuseImmutable(ch)
	if !errors.Is(err, ErrInvalidManifest) || !strings.Contains(err.Error(), `"safari-01"`) || !strings.Contains(err.Error(), `"safari-02"`) {
		t.Fatalf("a node move must be refused naming both nodes, got %v", err)
	}
}

func TestVolumePlacementReportsTheNodeOfNodeLocalVolumesOnly(t *testing.T) {
	local := &models.Volume{Driver: models.VolumeDriverLocal, AccessMode: models.AccessRWO, Node: "safari-02"}
	if p := volumePlacement("safari", local); p == nil || p.Node != "safari-02" || p.Location != "safari" {
		t.Errorf("node-local volume placement = %+v", p)
	}
	shared := &models.Volume{Driver: models.VolumeDriverLocal, AccessMode: models.AccessRWX, Node: "safari-02"}
	if p := volumePlacement("safari", shared); p == nil || p.Node != "" {
		t.Errorf("a shared volume must not report a node, got %+v", p)
	}
}

// An app's pin is applied through the app service, which owns the move rules.
func TestRefuseImmutableLeavesAnAppNodeChangeToTheAppService(t *testing.T) {
	ch := declarative.Change{
		Action: declarative.ActionUpdate, Kind: declarative.KindApplication, Name: "api",
		Fields: []declarative.FieldDiff{{Field: "placement.node", From: "", To: "safari-02"}},
	}
	if err := refuseImmutable(ch); err != nil {
		t.Fatalf("an app node change must reach the app service, got %v", err)
	}
}

func TestRefuseImmutableRefusesADatabaseNodeMove(t *testing.T) {
	for _, kind := range []declarative.Kind{declarative.KindDatabase, declarative.KindDatabaseInstance} {
		ch := declarative.Change{
			Action: declarative.ActionUpdate, Kind: kind, Name: "pg",
			Fields: []declarative.FieldDiff{{Field: "placement.node", From: "safari-01", To: "safari-02"}},
		}
		if err := refuseImmutable(ch); !errors.Is(err, ErrInvalidManifest) {
			t.Errorf("%s node move err = %v, want a refusal", kind, err)
		}
	}
}
