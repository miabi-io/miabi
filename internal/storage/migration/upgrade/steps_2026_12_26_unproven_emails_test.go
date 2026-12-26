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
	"time"

	"github.com/miabi-io/miabi/internal/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestUnprovenEmailsStep(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.User{}, &models.AuditLog{}); err != nil {
		t.Fatal(err)
	}
	created := time.Now().Add(-time.Hour)
	stamped, confirmed := created.Add(-time.Millisecond), created.Add(time.Minute)
	for name, tc := range map[string]struct {
		source, auth string
		verified     *time.Time
		registered   bool
		want         bool
	}{
		"self-stamped":     {source: "self", verified: &stamped, want: true},
		"self-pending":     {source: "self", want: true},
		"self-confirmed":   {source: "self", verified: &confirmed},
		"old-registered":   {verified: &stamped, registered: true, want: true},
		"old-confirmed":    {verified: &confirmed, registered: true},
		"old-unknown":      {verified: &stamped},
		"admin-created":    {source: "admin", verified: &stamped},
		"invited":          {source: "invitation", verified: &stamped, registered: true},
		"oauth-unverified": {source: "oauth", auth: models.AuthSourceOAuth},
	} {
		auth := tc.auth
		if auth == "" {
			auth = models.AuthSourceLocal
		}
		u := &models.User{Email: name + "@x.io", Username: name, PasswordHash: "x", SignupSource: tc.source, AuthSource: auth, EmailVerifiedAt: tc.verified, CreatedAt: created}
		if err := db.Create(u).Error; err != nil {
			t.Fatal(err)
		}
		if tc.registered {
			if err := db.Create(&models.AuditLog{ActorID: &u.ID, Action: "auth.register"}).Error; err != nil {
				t.Fatal(err)
			}
		}
		if err := unprovenEmailsStep(context.Background(), db); err != nil {
			t.Fatal(err)
		}
		var got models.User
		if err := db.First(&got, u.ID).Error; err != nil {
			t.Fatal(err)
		}
		if got.EmailUnproven != tc.want {
			t.Errorf("%s: unproven = %v, want %v", name, got.EmailUnproven, tc.want)
		}
	}
}
