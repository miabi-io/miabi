//go:build enterprise

// Copyright (c) 2026 Jonas Kaninda. All rights reserved.
//
// This file is part of Miabi Enterprise Edition.
//
// This file is licensed under the Miabi Enterprise License, not the GNU Affero
// General Public License. You may use it only with a valid Miabi Enterprise
// subscription and under the terms in internal/enterprise/LICENSE.md.
//
// SPDX-License-Identifier: LicenseRef-Miabi-Enterprise

package scim

import (
	"testing"

	"github.com/miabi-io/miabi/internal/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestManagedSkipsAdminsLocalUsersAndOtherOrgs(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.User{}); err != nil {
		t.Fatal(err)
	}
	org1, org2 := uint(1), uint(2)
	users := []models.User{
		{Email: "admin@x.io", Role: models.SystemRoleAdmin, AuthSource: models.AuthSourceSAML, OrganizationID: &org1},
		{Email: "local@x.io", Role: models.SystemRoleUser, AuthSource: models.AuthSourceLocal, OrganizationID: &org1},
		{Email: "scim1@x.io", Role: models.SystemRoleUser, AuthSource: models.AuthSourceSCIM, OrganizationID: &org1},
		{Email: "sso2@x.io", Role: models.SystemRoleUser, AuthSource: models.AuthSourceOAuth, OrganizationID: &org2},
	}
	for i := range users {
		if err := db.Create(&users[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	p := &Provider{db: db}
	emails := func(tok *models.SCIMToken) map[string]bool {
		var got []models.User
		p.managed(tok).Find(&got)
		out := map[string]bool{}
		for _, u := range got {
			out[u.Email] = true
		}
		return out
	}
	unbound := emails(&models.SCIMToken{})
	if unbound["admin@x.io"] || unbound["local@x.io"] {
		t.Errorf("unbound token reaches %v; platform admins and local logins must be out of reach", unbound)
	}
	if !unbound["scim1@x.io"] || !unbound["sso2@x.io"] {
		t.Errorf("unbound token reaches %v, want both identity-provider users", unbound)
	}
	bound := emails(&models.SCIMToken{OrganizationID: &org1})
	if len(bound) != 1 || !bound["scim1@x.io"] {
		t.Errorf("org-1 token reaches %v, want only scim1@x.io", bound)
	}
}
