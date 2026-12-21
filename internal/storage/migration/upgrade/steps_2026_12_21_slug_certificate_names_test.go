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

package upgrade

import (
	"context"
	"testing"

	"github.com/miabi-io/miabi/internal/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestSlugCertificateNamesStep(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Certificate{}); err != nil {
		t.Fatal(err)
	}
	seed := []models.Certificate{
		{WorkspaceID: 1, Name: "shop-example-com"},
		{WorkspaceID: 1, Name: "shop.example.com"},
		{WorkspaceID: 1, Name: "Shop.Example.com"},
		{WorkspaceID: 2, Name: "shop.example.com"},
		{WorkspaceID: 2, Name: "already-fine"},
	}
	for i := range seed {
		if err := db.Create(&seed[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := slugCertificateNamesStep(context.Background(), db); err != nil {
			t.Fatal(err)
		}
	}
	want := map[uint]string{
		seed[0].ID: "shop-example-com",
		seed[1].ID: "shop-example-com-2",
		seed[2].ID: "shop-example-com-3",
		seed[3].ID: "shop-example-com",
		seed[4].ID: "already-fine",
	}
	for id, name := range want {
		var c models.Certificate
		if err := db.First(&c, id).Error; err != nil {
			t.Fatal(err)
		}
		if c.Name != name {
			t.Errorf("certificate %d = %q, want %q", id, c.Name, name)
		}
	}
}
