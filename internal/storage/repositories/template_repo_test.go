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

package repositories

import (
	"testing"

	"github.com/miabi-io/miabi/internal/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestDeleteCustomAllowsReimport(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.TemplateSource{}, &models.Template{}); err != nil {
		t.Fatal(err)
	}
	repo := NewTemplateRepository(db)
	src, err := repo.EnsureCustomSource(7)
	if err != nil {
		t.Fatal(err)
	}
	importV1 := func() error {
		return repo.UpsertTemplate(&models.Template{SourceID: src.ID, Name: "temporal", Version: "1.0.0", RawYAML: "kind: Template"})
	}
	if err := importV1(); err != nil {
		t.Fatal(err)
	}

	n, err := repo.DeleteCustom(7, "temporal")
	if err != nil || n != 1 {
		t.Fatalf("delete = %d, %v; want 1, nil", n, err)
	}
	var left int64
	db.Unscoped().Model(&models.Template{}).Count(&left)
	if left != 0 {
		t.Fatalf("%d template rows left after delete, want 0", left)
	}

	if err := importV1(); err != nil {
		t.Fatalf("re-import after delete: %v", err)
	}
	got, err := repo.FindCustom(7, "temporal", "1.0.0")
	if err != nil || got == nil {
		t.Fatalf("find after re-import = %v, %v", got, err)
	}
}
