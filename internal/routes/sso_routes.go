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
	"net/http"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/dto"
	"github.com/miabi-io/miabi/internal/enterprise"
	"github.com/miabi-io/miabi/internal/handlers"
	"github.com/miabi-io/miabi/internal/models"
)

// SAML routes are gated on sso_saml inside the handler (402 when unlicensed).
func (r *Router) ssoAdminRoutes() []okapi.RouteDefinition {
	g := r.v1.Group("/admin").WithTagInfo(okapi.GroupTag{Name: "SSO", Description: "Identity realm: enforced SSO and SAML 2.0 connections."})
	admin := []okapi.Middleware{r.authenticate, r.systemAdmin}

	return []okapi.RouteDefinition{
		{
			Method:      http.MethodGet,
			Path:        "/organization",
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.ssoAdmin.GetOrganization,
			Summary:     "Get the default organization",
			Response:    &dto.Response[models.Organization]{},
		},
		{
			Method:      http.MethodPut,
			Path:        "/organization",
			Group:       g,
			Middlewares: admin,
			Handler:     okapi.H(r.h.ssoAdmin.UpdateOrganization),
			Summary:     "Update the organization (enforced SSO)",
			Request:     &handlers.UpdateOrganizationRequest{},
			Response:    &dto.Response[models.Organization]{},
		},

		{
			Method:      http.MethodGet,
			Path:        "/sso/saml",
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.ssoAdmin.ListSAML,
			Summary:     "List SAML connections",
			Response:    &dto.Response[[]models.SAMLConfig]{},
		},
		{
			Method:        http.MethodPost,
			Path:          "/sso/saml",
			Group:         g,
			Middlewares:   admin,
			Handler:       okapi.H(r.h.ssoAdmin.CreateSAML),
			Summary:       "Create a SAML connection",
			Request:       &handlers.SAMLConfigRequest{},
			Response:      &dto.Response[models.SAMLConfig]{},
			DefaultStatus: http.StatusCreated,
		},
		{
			Method:      http.MethodPut,
			Path:        "/sso/saml/{id}",
			Group:       g,
			Middlewares: admin,
			Handler:     okapi.H(r.h.ssoAdmin.UpdateSAML),
			Summary:     "Update a SAML connection",
			Request:     &handlers.SAMLConfigRequest{},
			Response:    &dto.Response[models.SAMLConfig]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        "/sso/saml/{id}",
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.ssoAdmin.DeleteSAML,
			Summary:     "Delete a SAML connection",
			Response:    &dto.Response[dto.MessageData]{},
		},

		{
			Method:      http.MethodGet,
			Path:        "/sso/ldap",
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.ldapAdmin.List,
			Summary:     "List LDAP/AD connections",
			Response:    &dto.Response[[]models.LDAPConfig]{},
		},
		{
			Method:        http.MethodPost,
			Path:          "/sso/ldap",
			Group:         g,
			Middlewares:   admin,
			Handler:       okapi.H(r.h.ldapAdmin.Create),
			Summary:       "Create an LDAP/AD connection",
			Request:       &handlers.LDAPConfigRequest{},
			Response:      &dto.Response[models.LDAPConfig]{},
			DefaultStatus: http.StatusCreated,
		},
		{
			Method:      http.MethodPut,
			Path:        "/sso/ldap/{id}",
			Group:       g,
			Middlewares: admin,
			Handler:     okapi.H(r.h.ldapAdmin.Update),
			Summary:     "Update an LDAP/AD connection",
			Request:     &handlers.LDAPConfigRequest{},
			Response:    &dto.Response[models.LDAPConfig]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        "/sso/ldap/{id}",
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.ldapAdmin.Delete,
			Summary:     "Delete an LDAP/AD connection",
			Response:    &dto.Response[dto.MessageData]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/sso/ldap/{id}/test",
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.ldapAdmin.TestConnection,
			Summary:     "Test an LDAP/AD connection",
			Response:    &dto.Response[enterprise.LDAPTestResult]{},
		},
		{
			Method:        http.MethodPost,
			Path:          "/sso/ldap/{id}/mappings",
			Group:         g,
			Middlewares:   admin,
			Handler:       okapi.H(r.h.ldapAdmin.CreateMapping),
			Summary:       "Add an LDAP group→access mapping",
			Request:       &handlers.LDAPMappingRequest{},
			Response:      &dto.Response[models.LDAPGroupMapping]{},
			DefaultStatus: http.StatusCreated,
		},
		{
			Method:      http.MethodDelete,
			Path:        "/sso/ldap/{id}/mappings/{mappingID}",
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.ldapAdmin.DeleteMapping,
			Summary:     "Delete an LDAP group→access mapping",
			Response:    &dto.Response[dto.MessageData]{},
		},

		{
			Method:      http.MethodGet,
			Path:        "/scim/tokens",
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.ssoAdmin.ListSCIMTokens,
			Summary:     "List SCIM tokens",
			Response:    &dto.Response[[]models.SCIMToken]{},
		},
		{
			Method:        http.MethodPost,
			Path:          "/scim/tokens",
			Group:         g,
			Middlewares:   admin,
			Handler:       okapi.H(r.h.ssoAdmin.CreateSCIMToken),
			Summary:       "Mint a SCIM token",
			Request:       &handlers.CreateSCIMTokenRequest{},
			Response:      &dto.Response[handlers.SCIMTokenCreated]{},
			DefaultStatus: http.StatusCreated,
		},
		{
			Method:      http.MethodDelete,
			Path:        "/scim/tokens/{id}",
			Group:       g,
			Middlewares: admin,
			Handler:     r.h.ssoAdmin.DeleteSCIMToken,
			Summary:     "Revoke a SCIM token",
			Response:    &dto.Response[dto.MessageData]{},
		},
	}
}

// Outside /api/v1 at the well-known SCIM base; bearer auth is checked in the handler; 402 in Community.
func (r *Router) scimRoutes() []okapi.RouteDefinition {
	g := r.app.Group("/scim/v2").WithTagInfo(okapi.GroupTag{Name: "SCIM", Description: "SCIM 2.0 user provisioning (Enterprise)."})
	return []okapi.RouteDefinition{
		{
			Method:  http.MethodGet,
			Path:    "/Users",
			Group:   g,
			Handler: r.scimUsers,
			Summary: "List/search users",
			Request: &handlers.SCIMUsersListRequest{},
			Options: []okapi.RouteOption{okapi.DocResponseDescription(200, "SCIM ListResponse of User resources (application/json)")},
		},
		{
			Method:  http.MethodPost,
			Path:    "/Users",
			Group:   g,
			Handler: r.scimUsers,
			Summary: "Provision a user",
			Options: []okapi.RouteOption{okapi.DocResponseDescription(201, "SCIM User resource of the provisioned user"), okapi.DocResponseDescription(200, "SCIM User resource when a user with that email already exists")},
		},
		{
			Method:  http.MethodGet,
			Path:    "/Users/{id}",
			Group:   g,
			Handler: r.scimUsers,
			Summary: "Get a user",
			Options: []okapi.RouteOption{okapi.DocResponseDescription(200, "SCIM User resource")},
		},
		{
			Method:  http.MethodPut,
			Path:    "/Users/{id}",
			Group:   g,
			Handler: r.scimUsers,
			Summary: "Replace a user",
			Options: []okapi.RouteOption{okapi.DocResponseDescription(200, "SCIM User resource after the replace")},
		},
		{
			Method:  http.MethodPatch,
			Path:    "/Users/{id}",
			Group:   g,
			Handler: r.scimUsers,
			Summary: "Patch a user (deprovision)",
			Options: []okapi.RouteOption{okapi.DocResponseDescription(200, "SCIM User resource after the patch")},
		},
		{
			Method:  http.MethodDelete,
			Path:    "/Users/{id}",
			Group:   g,
			Handler: r.scimUsers,
			Summary: "Deprovision a user",
			Options: []okapi.RouteOption{okapi.DocResponseDescription(204, "User deprovisioned")},
		},
		{
			Method:  http.MethodGet,
			Path:    "/Groups",
			Group:   g,
			Handler: r.scimGroups,
			Summary: "List groups",
			Options: []okapi.RouteOption{okapi.DocResponseDescription(200, "SCIM ListResponse (always empty: groups are not provisioned)")},
		},
		{
			Method:  http.MethodGet,
			Path:    "/Groups/{id}",
			Group:   g,
			Handler: r.scimGroups,
			Summary: "Get a group",
			Options: []okapi.RouteOption{okapi.DocResponseDescription(200, "SCIM ListResponse (always empty: groups are not provisioned)")},
		},
	}
}

func (r *Router) scimProvider() enterprise.SCIMProvider {
	if r.ee == nil {
		return nil
	}
	return r.ee.SCIM()
}

func (r *Router) scimUsers(c *okapi.Context) error {
	sp := r.scimProvider()
	if sp == nil {
		return c.AbortWithError(402, enterprise.ErrLicenseRequired)
	}
	return sp.Users(c)
}

func (r *Router) scimGroups(c *okapi.Context) error {
	sp := r.scimProvider()
	if sp == nil {
		return c.AbortWithError(402, enterprise.ErrLicenseRequired)
	}
	return sp.Groups(c)
}

// Present in every build; without sso_saml the seam is nil and the wrappers return 402.
func (r *Router) samlPublicRoutes() []okapi.RouteDefinition {
	g := r.v1.Group("/auth/saml").WithTagInfo(okapi.GroupTag{Name: "SAML", Description: "SAML 2.0 service-provider login flow (Enterprise)."})
	return []okapi.RouteDefinition{
		{
			Method:  http.MethodGet,
			Path:    "/{slug}/metadata",
			Group:   g,
			Handler: r.samlMetadata,
			Summary: "SP metadata XML",
			Options: []okapi.RouteOption{okapi.DocResponseDescription(200, "Service-provider metadata (application/samlmetadata+xml)")},
		},
		{
			Method:  http.MethodGet,
			Path:    "/{slug}/login",
			Group:   g,
			Handler: r.samlLogin,
			Summary: "Begin SAML SSO",
			Options: []okapi.RouteOption{okapi.DocResponseDescription(302, "Redirect to the identity provider with a SAML AuthnRequest")},
		},
		{
			Method:  http.MethodPost,
			Path:    "/{slug}/acs",
			Group:   g,
			Handler: r.samlACS,
			Summary: "SAML assertion consumer service",
			Options: []okapi.RouteOption{okapi.DocResponseDescription(302, "Redirect into the app after the assertion is accepted")},
		},
	}
}

func (r *Router) samlProvider() enterprise.SAMLProvider {
	if r.ee == nil {
		return nil
	}
	return r.ee.SAML()
}

func (r *Router) samlMetadata(c *okapi.Context) error {
	sp := r.samlProvider()
	if sp == nil {
		return c.AbortWithError(402, enterprise.ErrLicenseRequired)
	}
	return sp.Metadata(c)
}

func (r *Router) samlLogin(c *okapi.Context) error {
	sp := r.samlProvider()
	if sp == nil {
		return c.AbortWithError(402, enterprise.ErrLicenseRequired)
	}
	return sp.Login(c)
}

func (r *Router) samlACS(c *okapi.Context) error {
	sp := r.samlProvider()
	if sp == nil {
		return c.AbortWithError(402, enterprise.ErrLicenseRequired)
	}
	return sp.ACS(c)
}
