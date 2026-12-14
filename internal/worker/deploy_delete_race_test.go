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

package worker

import (
	"testing"

	"github.com/miabi-io/miabi/internal/models"
)

func TestDeletedMeanwhile(t *testing.T) {
	h, _, db := newSwapHarness(t)
	app := &models.Application{WorkspaceID: 1, Name: "web", Status: models.AppStatusDeploying}
	if err := db.Create(app).Error; err != nil {
		t.Fatal(err)
	}
	if h.deletedMeanwhile(app.ID) {
		t.Fatal("a deploying app is not being deleted")
	}
	if err := db.Model(app).Update("status", models.AppStatusDeleting).Error; err != nil {
		t.Fatal(err)
	}
	if !h.deletedMeanwhile(app.ID) {
		t.Fatal("an app marked deleting must stop the deploy")
	}
	if err := db.Delete(app).Error; err != nil {
		t.Fatal(err)
	}
	if !h.deletedMeanwhile(app.ID) {
		t.Fatal("a removed app must stop the deploy")
	}
}
