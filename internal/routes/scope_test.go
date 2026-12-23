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

package routes

import (
	"testing"

	"github.com/miabi-io/miabi/internal/models"
)

// A GET returning a credential, key or shell must not fall through to `read` just because it is a GET.
func TestScopeFor_SensitiveRoutes(t *testing.T) {
	for _, tc := range []struct{ method, path string }{
		{"GET", "/api/v1/workspaces/{workspace}/apps/{appID}/exec"},
		{"GET", "/api/v1/workspaces/{workspace}/apps/{appID}/env/{key}/reveal"},
		{"GET", "/api/v1/workspaces/{workspace}/secrets/{secretID}/reveal"},
		{"GET", "/api/v1/workspaces/{workspace}/configs/{configID}/reveal"},
		{"GET", "/api/v1/workspaces/{workspace}/databases/{databaseID}/credentials"},
		{"GET", "/api/v1/workspaces/{workspace}/apps/{appID}/databases/{dbID}/connection"},
		{"GET", "/api/v1/workspaces/{workspace}/databases/{databaseID}/databases/{dbID}/connection"},
		{"GET", "/api/v1/workspaces/{workspace}/gitops/{pipelineID}/webhook-info"},
		{"GET", "/api/v1/workspaces/{workspace}/backups/sets/{setID}/recovery-kit"},
		// Platform and account administration.
		{"GET", "/api/v1/admin/users"},
		{"POST", "/api/v1/admin/organizations"},
		{"GET", "/api/v1/admin/platform-backup/backups/{id}/download"},
		{"GET", "/api/v1/api-keys"},
		{"POST", "/api/v1/api-keys"},
		{"POST", "/api/v1/auth/2fa/disable"},
		{"GET", "/api/v1/me/sessions"},
		// Who may act in a workspace, and what it recorded.
		{"GET", "/api/v1/workspaces/{workspace}/members"},
		{"POST", "/api/v1/workspaces/{workspace}/invitations"},
		{"POST", "/api/v1/workspaces/{workspace}/roles"},
		{"GET", "/api/v1/workspaces/{workspace}/audit-logs"},
		{"GET", "/api/v1/workspaces/{workspace}/audit/export"},
		{"POST", "/api/v1/workspaces/{workspace}/apps/{appID}/policies"},
		// Destroying or replacing a whole workspace.
		{"DELETE", "/api/v1/workspaces/{workspace}"},
		{"POST", "/api/v1/workspaces/{workspace}/portable-backup/restore"},
		{"PUT", "/api/v1/workspaces/{workspace}/backup-settings"},
		{"POST", "/api/v1/workspaces/{workspace}/encryption/rotate"},
		// Reconfiguring what builds code or what the platform calls out to.
		{"POST", "/api/v1/workspaces/{workspace}/runners"},
		{"DELETE", "/api/v1/workspaces/{workspace}/webhooks/{id}"},
		// A backup artifact is the workspace's data in one file.
		{"GET", "/api/v1/workspaces/{workspace}/databases/{databaseID}/databases/{dbID}/backups/{backupID}/download"},
	} {
		if got := scopeFor(tc.method, tc.path); got != models.ScopeAdmin {
			t.Errorf("scopeFor(%s %s) = %q, want %q", tc.method, tc.path, got, models.ScopeAdmin)
		}
	}
}

func TestScopeFor_Defaults(t *testing.T) {
	for _, tc := range []struct{ method, path, want string }{
		// Ordinary reads.
		{"GET", "/api/v1/workspaces/{workspace}/apps", models.ScopeRead},
		{"GET", "/api/v1/workspaces/{workspace}/sealing-key", models.ScopeRead},
		{"GET", "/api/v1/workspaces/{workspace}/apps/{appID}", models.ScopeRead},
		{"GET", "/api/v1/workspaces", models.ScopeRead},
		{"GET", "/api/v1/me", models.ScopeRead},
		{"GET", "/api/v1/permissions", models.ScopeRead},
		{"HEAD", "/api/v1/workspaces/{workspace}/apps", models.ScopeRead},
		// Reading a runner or a webhook is ordinary; writing one is not.
		{"GET", "/api/v1/workspaces/{workspace}/runners", models.ScopeRead},
		{"GET", "/api/v1/workspaces/{workspace}/webhooks", models.ScopeRead},
		// A trace only computes an answer, so a read-only key may run it.
		{"POST", "/api/v1/workspaces/{workspace}/routes/{routeID}/flow/trace", models.ScopeRead},
		{"POST", "/api/v1/workspaces/{workspace}/apply/topology", models.ScopeRead},
		{"POST", "/api/v1/workspaces/{workspace}/apply", models.ScopeWrite},
		{"POST", "/api/v1/workspaces/{workspace}/routes/{routeID}/middlewares", models.ScopeWrite},
		// Deployment lifecycle.
		{"POST", "/api/v1/workspaces/{workspace}/apps/{appID}/deploy", models.ScopeDeploy},
		{"POST", "/api/v1/workspaces/{workspace}/apps/{appID}/restart", models.ScopeDeploy},
		{"POST", "/api/v1/workspaces/{workspace}/apps/{appID}/stop", models.ScopeDeploy},
		{"POST", "/api/v1/workspaces/{workspace}/apps/{appID}/scale", models.ScopeDeploy},
		{"POST", "/api/v1/workspaces/{workspace}/apps/{appID}/rollback", models.ScopeDeploy},
		{"POST", "/api/v1/workspaces/{workspace}/apps/{appID}/canary/promote", models.ScopeDeploy},
		{"POST", "/api/v1/workspaces/{workspace}/gitops/{id}/sync", models.ScopeDeploy},
		{"POST", "/api/v1/workspaces/{workspace}/pipelines/{id}/trigger", models.ScopeDeploy},
		{"POST", "/api/v1/workspaces/{workspace}/pipelines/runs/{id}/rerun", models.ScopeDeploy},
		// Ordinary mutations.
		{"POST", "/api/v1/workspaces/{workspace}/apps", models.ScopeWrite},
		{"PUT", "/api/v1/workspaces/{workspace}/apps/{appID}", models.ScopeWrite},
		{"DELETE", "/api/v1/workspaces/{workspace}/apps/{appID}", models.ScopeWrite},
		{"POST", "/api/v1/workspaces/{workspace}/secrets", models.ScopeWrite},
		{"PATCH", "/api/v1/workspaces/{workspace}/networks/{id}", models.ScopeWrite},
		// A log download is not a backup download.
		{"GET", "/api/v1/workspaces/{workspace}/apps/{appID}/deployments/{deploymentID}/logs/download", models.ScopeRead},
		{"GET", "/api/v1/workspaces/{workspace}/apps/jobs/{jobID}/logs/download", models.ScopeRead},
	} {
		if got := scopeFor(tc.method, tc.path); got != tc.want {
			t.Errorf("scopeFor(%s %s) = %q, want %q", tc.method, tc.path, got, tc.want)
		}
	}
}

// The DELETE rule keys on the exact collection shape, so deeper paths must not match it.
func TestScopeFor_WorkspaceDeleteIsExact(t *testing.T) {
	if got := scopeFor("POST", "/api/v1/workspaces"); got != models.ScopeWrite {
		t.Errorf("creating a workspace = %q, want %q", got, models.ScopeWrite)
	}
	if got := scopeFor("DELETE", "/api/v1/workspaces/{workspace}/networks/{id}"); got != models.ScopeWrite {
		t.Errorf("deleting a network = %q, want %q", got, models.ScopeWrite)
	}
}

// Tenant-chosen segment names may raise a route's scope but must never lower it.
func TestScopeFor_TenantNamesNeverLower(t *testing.T) {
	// The sensitive suffix survives a tenant-chosen segment earlier in the path.
	if got := scopeFor("GET", "/api/v1/workspaces/read/secrets/{secretID}/reveal"); got != models.ScopeAdmin {
		t.Errorf("reveal under a workspace named `read` = %q, want %q", got, models.ScopeAdmin)
	}
	// And a tenant-chosen name that collides with an admin segment only raises the bar.
	if got := scopeFor("GET", "/api/v1/workspaces/members/apps"); got != models.ScopeAdmin {
		t.Errorf("workspace named `members` = %q, want %q (raising is the safe direction)", got, models.ScopeAdmin)
	}
}

func TestScopeFor_Billing(t *testing.T) {
	for _, tc := range []struct{ method, path string }{
		{"GET", "/api/v1/billing/plans"},
		{"PUT", "/api/v1/billing/accounts/cus_1/subscription"},
	} {
		if got := scopeFor(tc.method, tc.path); got != models.ScopeBilling {
			t.Errorf("scopeFor(%s %s) = %q, want billing", tc.method, tc.path, got)
		}
	}
	if got := scopeFor("GET", "/api/v1/billingish"); got == models.ScopeBilling {
		t.Error("a path merely starting with billing is classified as billing")
	}
}

// The source tree answers only migration keys, whatever the method.
func TestScopeFor_MigrationTree(t *testing.T) {
	for _, m := range []string{"GET", "POST", "DELETE"} {
		if got := scopeFor(m, "/api/v1/migration/workspaces/{workspace}/exports"); got != models.ScopeMigration {
			t.Errorf("%s migration tree scope = %q", m, got)
		}
	}
	if got := scopeFor("POST", "/api/v1/migrations"); got == models.ScopeMigration {
		t.Error("the import endpoint must not take a migration key")
	}
}

// A migration code hands the whole workspace to another install, so a deploy key must not start one.
func TestScopeFor_WorkspaceMigrationIsAdmin(t *testing.T) {
	for _, tc := range []struct{ method, path string }{
		{"POST", "/api/v1/workspaces/{workspace}/migration/start"},
		{"GET", "/api/v1/workspaces/{workspace}/migration"},
		{"DELETE", "/api/v1/workspaces/{workspace}/migration"},
		{"POST", "/api/v1/workspaces/{workspace}/migration/unfreeze"},
	} {
		if got := scopeFor(tc.method, tc.path); got != models.ScopeAdmin {
			t.Errorf("scopeFor(%s %s) = %q, want admin", tc.method, tc.path, got)
		}
	}
}

// Registry-only keys reach these routes, so each asks for the registry scope its action needs.
func TestScopeFor_WorkspaceRegistry(t *testing.T) {
	ws := "/api/v1/workspaces/{workspace}/registry"
	for _, tc := range []struct{ method, path, want string }{
		{"GET", ws, models.ScopeRegistryRead},
		{"GET", ws + "/repository/tags", models.ScopeRegistryRead},
		{"POST", ws + "/repository/tags/select", models.ScopeRegistryRead},
		{"POST", ws + "/repository/tags/delete", models.ScopeRegistryDelete},
		{"DELETE", ws + "/repositories/{repo}/tags/{tag}", models.ScopeRegistryDelete},
		{"DELETE", ws + "/repository", models.ScopeRegistryDelete},
		{"POST", ws + "/retention/run", models.ScopeRegistryDelete},
		{"PUT", ws + "/retention", models.ScopeWrite},
		{"PUT", "/api/v1/admin/registry/settings", models.ScopeAdmin},
	} {
		if got := scopeFor(tc.method, tc.path); got != tc.want {
			t.Errorf("%s %s = %q, want %q", tc.method, tc.path, got, tc.want)
		}
	}
	for _, s := range []string{models.ScopeWrite, models.ScopeAdmin, models.ScopeAll, models.ScopeRegistryDelete} {
		if !models.ScopeSatisfies([]string{s}, models.ScopeRegistryDelete) {
			t.Errorf("%s should satisfy registry_delete", s)
		}
	}
	for _, s := range []string{models.ScopeRead, models.ScopeDeploy, models.ScopeRegistryWrite} {
		if models.ScopeSatisfies([]string{s}, models.ScopeRegistryDelete) {
			t.Errorf("%s must not satisfy registry_delete", s)
		}
	}
}
