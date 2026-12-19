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

package registryserver

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/miabi-io/miabi/internal/config"
	"github.com/miabi-io/miabi/internal/models"
)

type fakeKeys struct {
	key *models.APIKey
	err error
}

func (f fakeKeys) Verify(string) (*models.APIKey, error) { return f.key, f.err }

type fakeWS struct {
	byID    map[uint]*models.Workspace
	byName  map[string]*models.Workspace
	members map[string]*models.WorkspaceMember // "<wsID>:<userID>"
}

func (f fakeWS) FindByID(id uint) (*models.Workspace, error) {
	if w, ok := f.byID[id]; ok {
		return w, nil
	}
	return nil, errors.New("not found")
}

func (f fakeWS) FindByName(name string) (*models.Workspace, error) {
	if w, ok := f.byName[name]; ok {
		return w, nil
	}
	return nil, errors.New("not found")
}

func (f fakeWS) FindMember(workspaceID, userID uint) (*models.WorkspaceMember, error) {
	if m, ok := f.members[fmt.Sprintf("%d:%d", workspaceID, userID)]; ok {
		return m, nil
	}
	return nil, errors.New("not a member")
}

func wsFixture() fakeWS {
	acme := &models.Workspace{ID: 7, Name: "acme"}
	other := &models.Workspace{ID: 8, Name: "other"}
	return fakeWS{
		byID:   map[uint]*models.Workspace{7: acme, 8: other},
		byName: map[string]*models.Workspace{"acme": acme, "other": other},
		members: map[string]*models.WorkspaceMember{
			"7:1":  {WorkspaceID: 7, UserID: 1, Role: models.WorkspaceRoleDeveloper},
			"7:42": {WorkspaceID: 7, UserID: 42, Role: models.WorkspaceRoleDeveloper},
			"7:99": {WorkspaceID: 7, UserID: 99, Role: models.WorkspaceRoleViewer},
		},
	}
}

func wsToken(scopes []string) *Service {
	id := uint(7)
	return &Service{keys: fakeKeys{key: &models.APIKey{WorkspaceID: &id, UserID: 1, Scopes: scopes}}, ws: wsFixture()}
}

func userToken(userID uint, scopes []string) *Service {
	return &Service{keys: fakeKeys{key: &models.APIKey{UserID: userID, Scopes: scopes}}, ws: wsFixture()}
}

func basic(user, pass string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
}

func TestAuthorize(t *testing.T) {
	rw := []string{models.ScopeRead, models.ScopeWrite}

	cases := []struct {
		name       string
		svc        *Service
		in         AuthInput
		wantStatus int
		challenge  bool
	}{
		{"no credentials challenges", wsToken(rw), AuthInput{Method: "GET", URI: "/v2/"}, http.StatusUnauthorized, true},
		{"malformed basic challenges", wsToken(rw), AuthInput{Authorization: "Basic !!!", Method: "GET", URI: "/v2/"}, http.StatusUnauthorized, true},
		{
			"invalid token challenges",
			&Service{keys: fakeKeys{err: errors.New("nope")}, ws: wsFixture()},
			AuthInput{Authorization: basic("acme", "bad"), Method: "GET", URI: "/v2/acme/web/manifests/1"},
			http.StatusUnauthorized, true,
		},
		{"base v2 allowed for any valid token", wsToken(rw), AuthInput{Authorization: basic("x", "t"), Method: "GET", URI: "/v2/"}, http.StatusOK, false},
		{"catalog forbidden", wsToken(rw), AuthInput{Authorization: basic("x", "t"), Method: "GET", URI: "/v2/_catalog"}, http.StatusForbidden, false},
		{"unknown namespace forbidden", wsToken(rw), AuthInput{Authorization: basic("x", "t"), Method: "GET", URI: "/v2/ghost/web/manifests/1"}, http.StatusForbidden, false},

		{"ws token pulls own ns", wsToken([]string{models.ScopeRead}), AuthInput{Authorization: basic("acme", "t"), Method: "GET", URI: "/v2/acme/web/manifests/1"}, http.StatusOK, false},
		{"ws token pushes own ns", wsToken(rw), AuthInput{Authorization: basic("acme", "t"), Method: "PUT", URI: "/v2/acme/web/blobs/uploads/x"}, http.StatusOK, false},
		{"ws token rejected on other ns", wsToken(rw), AuthInput{Authorization: basic("acme", "t"), Method: "GET", URI: "/v2/other/web/manifests/1"}, http.StatusForbidden, false},
		{"ws token replay via ws_7 id form", wsToken(rw), AuthInput{Authorization: basic("acme", "t"), Method: "PUT", URI: "/v2/ws_7/web/blobs/uploads/x?_state=y"}, http.StatusOK, false},
		{"ws token rejected on ws_8 id form", wsToken(rw), AuthInput{Authorization: basic("acme", "t"), Method: "GET", URI: "/v2/ws_8/web/manifests/1"}, http.StatusForbidden, false},
		{"read-only ws token cannot push", wsToken([]string{models.ScopeRead}), AuthInput{Authorization: basic("acme", "t"), Method: "POST", URI: "/v2/acme/web/blobs/uploads/"}, http.StatusForbidden, false},

		{"user (developer) pulls a member workspace", userToken(42, rw), AuthInput{Authorization: basic("jane", "t"), Method: "GET", URI: "/v2/acme/web/manifests/1"}, http.StatusOK, false},
		{"user (developer) pushes a member workspace", userToken(42, rw), AuthInput{Authorization: basic("jane", "t"), Method: "PUT", URI: "/v2/acme/web/manifests/1"}, http.StatusOK, false},
		{"user (viewer) pulls a member workspace", userToken(99, []string{models.ScopeRead}), AuthInput{Authorization: basic("vic", "t"), Method: "GET", URI: "/v2/acme/web/manifests/1"}, http.StatusOK, false},
		{"user (viewer) cannot push", userToken(99, rw), AuthInput{Authorization: basic("vic", "t"), Method: "PUT", URI: "/v2/acme/web/manifests/1"}, http.StatusForbidden, false},
		{"user non-member forbidden", userToken(42, rw), AuthInput{Authorization: basic("jane", "t"), Method: "GET", URI: "/v2/other/web/manifests/1"}, http.StatusForbidden, false},
		{"user with read-only scope cannot push", userToken(42, []string{models.ScopeRead}), AuthInput{Authorization: basic("jane", "t"), Method: "PUT", URI: "/v2/acme/web/manifests/1"}, http.StatusForbidden, false},
		{"user via ws_7 id form pushes", userToken(42, rw), AuthInput{Authorization: basic("jane", "t"), Method: "PUT", URI: "/v2/ws_7/web/blobs/uploads/x"}, http.StatusOK, false},

		{"registry_write pushes", wsToken([]string{models.ScopeRegistryWrite}), AuthInput{Authorization: basic("acme", "t"), Method: "PUT", URI: "/v2/acme/web/manifests/1"}, http.StatusOK, false},
		{"registry_read pulls", wsToken([]string{models.ScopeRegistryRead}), AuthInput{Authorization: basic("acme", "t"), Method: "GET", URI: "/v2/acme/web/manifests/1"}, http.StatusOK, false},
		{"registry_write pulls, as a push checks layers first", wsToken([]string{models.ScopeRegistryWrite}), AuthInput{Authorization: basic("acme", "t"), Method: "HEAD", URI: "/v2/acme/web/blobs/sha256:00"}, http.StatusOK, false},
		{"registry_read cannot push", wsToken([]string{models.ScopeRegistryRead}), AuthInput{Authorization: basic("acme", "t"), Method: "PUT", URI: "/v2/acme/web/manifests/1"}, http.StatusForbidden, false},
		{"registry_write cannot delete", wsToken([]string{models.ScopeRegistryWrite}), AuthInput{Authorization: basic("acme", "t"), Method: "DELETE", URI: "/v2/acme/web/manifests/sha256:00"}, http.StatusForbidden, false},
		{"registry_delete deletes", wsToken([]string{models.ScopeRegistryDelete}), AuthInput{Authorization: basic("acme", "t"), Method: "DELETE", URI: "/v2/acme/web/manifests/sha256:00"}, http.StatusOK, false},
		{"registry_delete pushes and pulls", wsToken([]string{models.ScopeRegistryDelete}), AuthInput{Authorization: basic("acme", "t"), Method: "PUT", URI: "/v2/acme/web/manifests/1"}, http.StatusOK, false},
		{"deploy pushes but cannot delete", wsToken([]string{models.ScopeDeploy}), AuthInput{Authorization: basic("acme", "t"), Method: "DELETE", URI: "/v2/acme/web/manifests/sha256:00"}, http.StatusForbidden, false},
		{"write deletes", wsToken([]string{models.ScopeWrite}), AuthInput{Authorization: basic("acme", "t"), Method: "DELETE", URI: "/v2/acme/web/manifests/sha256:00"}, http.StatusOK, false},
		{"viewer with registry_delete cannot delete", userToken(99, []string{models.ScopeRegistryDelete}), AuthInput{Authorization: basic("vic", "t"), Method: "DELETE", URI: "/v2/acme/web/manifests/sha256:00"}, http.StatusForbidden, false},
		{"user registry_write pushes a member workspace", userToken(42, []string{models.ScopeRegistryWrite}), AuthInput{Authorization: basic("jane", "t"), Method: "PUT", URI: "/v2/acme/web/manifests/1"}, http.StatusOK, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.svc.Authorize(tc.in)
			if got.Status != tc.wantStatus {
				t.Fatalf("status = %d (%s), want %d", got.Status, got.Reason, tc.wantStatus)
			}
			if got.Challenge != tc.challenge {
				t.Errorf("challenge = %v, want %v", got.Challenge, tc.challenge)
			}
			// On an allow for a real repo, the rewrite target must point at acme/ws_7.
			if tc.wantStatus == http.StatusOK && got.WorkspaceID != 0 {
				if got.Workspace != "acme" || got.Namespace != "ws_7" || got.WorkspaceID != 7 {
					t.Errorf("target = (%q,%q,%d), want (acme,ws_7,7)", got.Workspace, got.Namespace, got.WorkspaceID)
				}
			}
		})
	}
}

func TestAuthorizePlatformToken(t *testing.T) {
	// Keys are never consulted: Verify would fail here, proving the short-circuit.
	svc := &Service{cfg: config.RegistryConfig{PlatformToken: "plat-secret"}, ws: wsFixture(), keys: fakeKeys{err: errors.New("nope")}}

	cases := []struct {
		name       string
		in         AuthInput
		wantStatus int
		wantNs     string
	}{
		{"push to acme", AuthInput{Authorization: basic("_miabi", "plat-secret"), Method: "PUT", URI: "/v2/acme/app-5/manifests/9"}, http.StatusOK, "ws_7"},
		{"push to other (any namespace)", AuthInput{Authorization: basic("_miabi", "plat-secret"), Method: "PUT", URI: "/v2/other/app-1/blobs/uploads/"}, http.StatusOK, "ws_8"},
		{"pull via ws_8 id form", AuthInput{Authorization: basic("_miabi", "plat-secret"), Method: "GET", URI: "/v2/ws_8/app-1/manifests/9"}, http.StatusOK, "ws_8"},
		{"base v2", AuthInput{Authorization: basic("_miabi", "plat-secret"), Method: "GET", URI: "/v2/"}, http.StatusOK, ""},
		{"catalog forbidden", AuthInput{Authorization: basic("_miabi", "plat-secret"), Method: "GET", URI: "/v2/_catalog"}, http.StatusForbidden, ""},
		{"unknown namespace", AuthInput{Authorization: basic("_miabi", "plat-secret"), Method: "PUT", URI: "/v2/ghost/app-1/manifests/9"}, http.StatusForbidden, ""},
		{"wrong token falls through to key path", AuthInput{Authorization: basic("_miabi", "wrong"), Method: "GET", URI: "/v2/acme/app-1/manifests/9"}, http.StatusUnauthorized, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := svc.Authorize(tc.in)
			if got.Status != tc.wantStatus {
				t.Fatalf("status = %d (%s), want %d", got.Status, got.Reason, tc.wantStatus)
			}
			if tc.wantNs != "" && got.Namespace != tc.wantNs {
				t.Errorf("namespace = %q, want %q", got.Namespace, tc.wantNs)
			}
		})
	}
}

// The mount source sits in the query string the gateway rewrite never touches; without a check layers leak across tenants.
func TestAuthorizeBlobMount(t *testing.T) {
	rw := []string{models.ScopeRead, models.ScopeWrite}
	const uploads = "/v2/acme/web/blobs/uploads/"

	cases := []struct {
		name       string
		svc        *Service
		uri        string
		wantStatus int
	}{
		{"mount within the workspace is allowed", wsToken(rw), uploads + "?mount=sha256:abc&from=acme/api", http.StatusOK},
		{"mount within the workspace by id form", wsToken(rw), uploads + "?mount=sha256:abc&from=ws_7/api", http.StatusOK},
		{"mount from another workspace is refused", wsToken(rw), uploads + "?mount=sha256:abc&from=other/api", http.StatusForbidden},
		{"mount from another workspace by id form", wsToken(rw), uploads + "?mount=sha256:abc&from=ws_8/api", http.StatusForbidden},
		{"mount from an unknown namespace", wsToken(rw), uploads + "?mount=sha256:abc&from=ghost/api", http.StatusForbidden},
		{"plain upload is unaffected", wsToken(rw), uploads, http.StatusOK},
		{"upload state param is not a mount", wsToken(rw), uploads + "uuid?_state=abc", http.StatusOK},
		{"mount with no source is not a cross-repo mount", wsToken(rw), uploads + "?mount=sha256:abc", http.StatusOK},
		// Membership of the target workspace says nothing about the source one.
		{"user token cannot mount across workspaces", userToken(42, rw), uploads + "?mount=sha256:abc&from=other/api", http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.svc.Authorize(AuthInput{Authorization: basic("acme", "t"), Method: "POST", URI: tc.uri})
			if got.Status != tc.wantStatus {
				t.Fatalf("status = %d (%s), want %d", got.Status, got.Reason, tc.wantStatus)
			}
		})
	}
}

// A build only mounts inside the namespace it pushes to, so the same rule applies.
func TestAuthorizePlatformTokenBlobMount(t *testing.T) {
	svc := &Service{cfg: config.RegistryConfig{PlatformToken: "plat-secret"}, ws: wsFixture(), keys: fakeKeys{err: errors.New("nope")}}
	auth := basic("_miabi", "plat-secret")

	got := svc.Authorize(AuthInput{Authorization: auth, Method: "POST", URI: "/v2/acme/web/blobs/uploads/?mount=sha256:abc&from=acme/api"})
	if got.Status != http.StatusOK {
		t.Errorf("same-namespace mount = %d (%s), want 200", got.Status, got.Reason)
	}
	got = svc.Authorize(AuthInput{Authorization: auth, Method: "POST", URI: "/v2/acme/web/blobs/uploads/?mount=sha256:abc&from=other/api"})
	if got.Status != http.StatusForbidden {
		t.Errorf("cross-namespace mount = %d (%s), want 403", got.Status, got.Reason)
	}
}

func TestParseRepo(t *testing.T) {
	cases := []struct {
		uri     string
		repo    string
		base    bool
		catalog bool
	}{
		{"/v2/", "", true, false},
		{"/v2/_catalog", "", false, true},
		{"/v2/acme/web/manifests/1.0", "acme/web", false, false},
		{"/v2/acme/web/blobs/uploads/uuid", "acme/web", false, false},
		{"/v2/acme/team/web/tags/list", "acme/team/web", false, false},
		{"/v2/acme/web/manifests/sha256:abc?foo=bar", "acme/web", false, false},
		{"https://registry.example.com/v2/acme/web/manifests/1", "acme/web", false, false},
	}
	for _, tc := range cases {
		repo, base, catalog := parseRepo(tc.uri)
		if repo != tc.repo || base != tc.base || catalog != tc.catalog {
			t.Errorf("parseRepo(%q) = (%q,%v,%v), want (%q,%v,%v)", tc.uri, repo, base, catalog, tc.repo, tc.base, tc.catalog)
		}
	}
}

func TestFirstSegmentAndIDNamespace(t *testing.T) {
	if firstSegment("acme/team/web") != "acme" {
		t.Errorf("firstSegment wrong")
	}
	if id, ok := parseIDNamespace("ws_42"); !ok || id != 42 {
		t.Errorf("parseIDNamespace(ws_42) = (%d,%v), want (42,true)", id, ok)
	}
	for _, ns := range []string{"acme", "ws_", "ws_x", "ws-5", "wsabc"} {
		if _, ok := parseIDNamespace(ns); ok {
			t.Errorf("parseIDNamespace(%q) should be false", ns)
		}
	}
}

// The gateway normalizes proxied paths, so authorizing the raw form would approve "a" and serve "b".
func TestParseRepoNormalizesTraversal(t *testing.T) {
	cases := []struct {
		uri  string
		want string
	}{
		{"/v2/tenant-a/../tenant-b/app/blobs/uploads/", "tenant-b/app"},
		{"/v2/tenant-a/%2e%2e/tenant-b/app/blobs/uploads/", "tenant-b/app"},
		{"/v2/tenant-a/app/../../tenant-b/app/manifests/latest", "tenant-b/app"},
		{"/v2//tenant-b/app/blobs/uploads/", "tenant-b/app"},
		// Ordinary requests are untouched.
		{"/v2/tenant-a/app/blobs/uploads/", "tenant-a/app"},
		{"/v2/ws_2/app/manifests/latest", "ws_2/app"},
		{"/v2/tenant-a/nested/app/blobs/uploads/", "tenant-a/nested/app"},
	}
	for _, tc := range cases {
		got, _, _ := parseRepo(tc.uri)
		if got != tc.want {
			t.Errorf("parseRepo(%q) = %q, want %q", tc.uri, got, tc.want)
		}
	}
}

func TestParseRepoRefusesEscapingPath(t *testing.T) {
	for _, uri := range []string{"/v2/../../etc/passwd", "/v2/%2e%2e/%2e%2e/etc"} {
		repo, isBase, isCatalog := parseRepo(uri)
		if isBase || isCatalog {
			t.Errorf("parseRepo(%q) classified as base/catalog", uri)
		}
		if repo == "" || !strings.Contains(repo, "\x00") {
			t.Errorf("parseRepo(%q) = %q, want an unresolvable namespace", uri, repo)
		}
	}
}

// The mount source rides in the query string, where the same trick applies.
func TestMountSourceTraversalIsRefused(t *testing.T) {
	svc := &Service{ws: wsFixture()}
	// A source that cleans to another tenant must not pass by naming tenant-a first.
	if reason := svc.authorizeMountSource(
		"/v2/tenant-a/app/blobs/uploads/?mount=sha256:x&from=tenant-a/../tenant-b/app", 1); reason == "" {
		t.Error("a traversing blob mount source was accepted")
	}
}

// fakeApps resolves application ids to rows for the app-bound credential check.
type fakeApps map[uint]*models.Application

func (f fakeApps) FindByID(id uint) (*models.Application, error) {
	if a, ok := f[id]; ok {
		return a, nil
	}
	return nil, errors.New("application not found")
}

// An app-bound pipeline token could push over any repo in its workspace and replace another app's image.
func TestAuthorizeHoldsAppBoundTokenToItsRepository(t *testing.T) {
	ws := uint(7)
	app := uint(3)
	svc := &Service{
		keys: fakeKeys{key: &models.APIKey{
			WorkspaceID: &ws, ApplicationID: &app, UserID: 1, Ephemeral: true,
			Scopes: []string{models.ScopeRegistryWrite, models.ScopeRegistryRead},
		}},
		ws:   wsFixture(),
		apps: fakeApps{3: {ID: 3, WorkspaceID: 7, Name: "billing"}},
	}

	// Its own repository: allowed.
	got := svc.Authorize(AuthInput{Authorization: basic("x", "tok"), URI: "/v2/acme/billing/blobs/uploads/", Method: "POST"})
	if got.Status != http.StatusOK {
		t.Fatalf("own repository refused: %d %s", got.Status, got.Reason)
	}

	// Another application in the same workspace: refused.
	got = svc.Authorize(AuthInput{Authorization: basic("x", "tok"), URI: "/v2/acme/payments/blobs/uploads/", Method: "POST"})
	if got.Status != http.StatusForbidden {
		t.Fatalf("push to another app's repository = %d %s, want 403", got.Status, got.Reason)
	}

	// Pulls are confined too: the token has no business reading another app's images.
	got = svc.Authorize(AuthInput{Authorization: basic("x", "tok"), URI: "/v2/acme/payments/manifests/latest", Method: "GET"})
	if got.Status != http.StatusForbidden {
		t.Fatalf("pull from another app's repository = %d %s, want 403", got.Status, got.Reason)
	}
}

// Without a resolver the binding cannot be checked, so an app-bound key is refused.
func TestAuthorizeRefusesAppBoundTokenWithoutResolver(t *testing.T) {
	ws := uint(7)
	app := uint(3)
	svc := &Service{
		keys: fakeKeys{key: &models.APIKey{
			WorkspaceID: &ws, ApplicationID: &app, UserID: 1,
			Scopes: []string{models.ScopeRegistryWrite, models.ScopeRegistryRead},
		}},
		ws: wsFixture(),
	}
	got := svc.Authorize(AuthInput{Authorization: basic("x", "tok"), URI: "/v2/acme/billing/blobs/uploads/", Method: "POST"})
	if got.Status != http.StatusForbidden {
		t.Fatalf("unresolvable binding = %d %s, want 403", got.Status, got.Reason)
	}
}

// An ordinary user token is unaffected: it is not app-bound.
func TestAuthorizeLeavesUnboundTokensAlone(t *testing.T) {
	svc := wsToken([]string{models.ScopeRegistryWrite, models.ScopeRegistryRead})
	got := svc.Authorize(AuthInput{Authorization: basic("x", "tok"), URI: "/v2/acme/anything/blobs/uploads/", Method: "POST"})
	if got.Status != http.StatusOK {
		t.Fatalf("unbound workspace token refused: %d %s", got.Status, got.Reason)
	}
}

func TestAuthorizeWorkspaceTokenFollowsMembership(t *testing.T) {
	ws := uint(7)
	cases := []struct {
		name   string
		user   uint
		scopes []string
		act    action
		want   string
	}{
		{"member pulls", 1, []string{models.ScopeRead}, actionPull, ""},
		{"removed member", 5, []string{models.ScopeWrite}, actionPull, "you are not a member of this workspace"},
		{"viewer cannot push", 99, []string{models.ScopeWrite}, actionPush, "your role does not permit pushing to this workspace"},
		{"admin scope pushes", 1, []string{models.ScopeAdmin}, actionPush, ""},
		{"admin scope pulls", 1, []string{models.ScopeAdmin}, actionPull, ""},
		{"deploy scope pushes", 1, []string{models.ScopeDeploy}, actionPush, ""},
		{"deploy scope cannot delete", 1, []string{models.ScopeDeploy}, actionDelete, "delete requires a registry delete or write scope"},
		{"read scope cannot push", 1, []string{models.ScopeRead}, actionPush, "push requires a registry push, write or deploy scope"},
	}
	for _, c := range cases {
		s := &Service{ws: wsFixture()}
		key := &models.APIKey{WorkspaceID: &ws, UserID: c.user, Scopes: c.scopes}
		if got := s.authorizePrincipal(key, 7, "acme/api", c.act); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	// Machine job credentials keep working without a member subject.
	app := uint(3)
	job := &models.APIKey{WorkspaceID: &ws, UserID: 0, Ephemeral: true, ApplicationID: &app, Scopes: []string{models.ScopeRegistryWrite}}
	s := &Service{ws: wsFixture(), apps: fakeApps{3: {ID: 3, WorkspaceID: 7, Name: "api"}}}
	if got := s.authorizePrincipal(job, 7, "acme/api", actionPush); got != "" {
		t.Errorf("job credential: %q", got)
	}
}
