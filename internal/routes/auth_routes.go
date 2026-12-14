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
	"github.com/miabi-io/miabi/internal/handlers"
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/models"
)

func (r *Router) authRoutes() []okapi.RouteDefinition {
	auth := r.v1.Group("/auth").WithTagInfo(okapi.GroupTag{Name: "Auth", Description: "Registration, login, sessions, and password reset."})
	protected := []okapi.Middleware{r.authenticate}
	// An API key that could change 2FA or sessions could make itself permanent; see middlewares.RequireSession.
	sessionOnly := []okapi.Middleware{r.authenticate, middlewares.RequireSession()}
	// Throttle unauthenticated, abuse-prone endpoints (per IP + path).
	limited := []okapi.Middleware{r.authRateLimit}

	return []okapi.RouteDefinition{
		{
			Method:   http.MethodGet,
			Path:     "/status",
			Group:    auth,
			Handler:  r.h.auth.Status,
			Summary:  "Auth feature status",
			Response: &dto.Response[handlers.AuthStatus]{},
		},
		{
			Method:  http.MethodGet,
			Path:    "/branding/{slot}",
			Group:   auth,
			Handler: okapi.H(r.h.adminBranding.ServeAsset),
			Summary: "Serve an uploaded brand image: logo, logo_dark or favicon",
			Request: &handlers.BrandingAssetRequest{},
			Options: []okapi.RouteOption{
				okapi.DocResponseDescription(200, "The image bytes, with the stored content type"),
				okapi.DocResponseDescription(304, "Not modified: If-None-Match matches the image ETag"),
			},
		},
		{
			Method: http.MethodPost,
			Path:   "/register",
			Group:  auth,
			// Sign-up is the endpoint that creates rows, so it is the one worth flooding.
			Middlewares: limited,
			Handler:     okapi.H(r.h.register.Register),
			Summary:     "Create an account (when self-service registration is open)",
			Request:     &handlers.RegisterRequest{},
			Response:    &dto.Response[handlers.RegisterResponse]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/invitations/preview",
			Group:       auth,
			Middlewares: limited,
			Handler:     okapi.H(r.h.register.PreviewInvitation),
			Summary:     "Describe a workspace invitation to the holder of its token",
			Request:     &handlers.InvitationTokenRequest{},
			Response:    &dto.Response[handlers.InvitationPreviewResponse]{},
		},
		{
			Method:        http.MethodPost,
			Path:          "/register/invitation",
			Group:         auth,
			Middlewares:   limited,
			Handler:       okapi.H(r.h.register.RegisterFromInvitation),
			Summary:       "Create an account from a workspace invitation and join the workspace",
			Request:       &handlers.RegisterFromInvitationRequest{},
			Response:      &dto.Response[handlers.RegisterFromInvitationResponse]{},
			DefaultStatus: http.StatusCreated,
		},
		{
			Method:      http.MethodPost,
			Path:        "/verify-email",
			Group:       auth,
			Middlewares: limited,
			Handler:     okapi.H(r.h.register.VerifyEmail),
			Summary:     "Confirm an email address from a verification link",
			Request:     &handlers.VerifyEmailRequest{},
			Response:    &dto.Response[handlers.RegisterResponse]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/login",
			Group:       auth,
			Middlewares: limited,
			Handler:     okapi.H(r.h.auth.Login),
			Summary:     "Log in",
			Request:     &handlers.LoginRequest{},
			Response:    &dto.Response[handlers.AuthResponse]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/passkey/login/begin",
			Group:       auth,
			Middlewares: limited,
			Handler:     r.h.auth.PasskeyLoginBegin,
			Summary:     "Start a passkey sign-in (returns WebAuthn request options)",
			Response:    &dto.Response[handlers.PasskeyBegin]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/passkey/login",
			Group:       auth,
			Middlewares: limited,
			Handler:     okapi.H(r.h.auth.PasskeyLogin),
			Summary:     "Finish a passkey sign-in",
			Request:     &handlers.PasskeyLoginRequest{},
			Response:    &dto.Response[handlers.AuthResponse]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/login-token",
			Group:       auth,
			Middlewares: limited,
			Handler:     okapi.H(r.h.auth.LoginToken),
			Summary:     "Re-authenticate and mint a short-lived CLI API token",
			Request:     &handlers.LoginTokenRequest{},
			Response:    &dto.Response[handlers.LoginTokenResponse]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/cli/authorize",
			Group:       auth,
			Middlewares: sessionOnly,
			Handler:     okapi.H(r.h.auth.AuthorizeCLI),
			Summary:     "Sign the CLI in with the current browser session (loopback flow)",
			Request:     &handlers.AuthorizeCLIRequest{},
			Response:    &dto.Response[handlers.LoginTokenResponse]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/login-token/claim",
			Group:       auth,
			Middlewares: limited,
			Handler:     okapi.H(r.h.auth.ClaimLoginToken),
			Summary:     "Claim a login token minted by the SSO flow (single-use hand-off)",
			Request:     &handlers.ClaimLoginTokenRequest{},
			Response:    &dto.Response[handlers.LoginTokenResponse]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/forgot-password",
			Group:       auth,
			Middlewares: limited,
			Handler:     okapi.H(r.h.auth.ForgotPassword),
			Summary:     "Request a password reset",
			Request:     &handlers.ForgotPasswordRequest{},
			Response:    &dto.Response[dto.MessageData]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/reset-password",
			Group:       auth,
			Middlewares: limited,
			Handler:     okapi.H(r.h.auth.ResetPassword),
			Summary:     "Reset password with a token",
			Request:     &handlers.ResetPasswordRequest{},
			Response:    &dto.Response[dto.MessageData]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/complete-password-reset",
			Group:       auth,
			Middlewares: limited,
			Handler:     okapi.H(r.h.auth.CompletePasswordReset),
			Summary:     "Finish a forced password change (exchanges a reset-session token for a session)",
			Request:     &handlers.CompletePasswordResetRequest{},
			Response:    &dto.Response[handlers.AuthResponse]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/change-password",
			Group:       auth,
			Middlewares: protected,
			Handler:     okapi.H(r.h.auth.ChangePassword),
			Summary:     "Change password (authenticated)",
			Request:     &handlers.ChangePasswordRequest{},
			Response:    &dto.Response[dto.MessageData]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/logout",
			Group:       auth,
			Middlewares: protected,
			Handler:     r.h.auth.Logout,
			Summary:     "Log out (revoke session)",
			Response:    &dto.Response[dto.MessageData]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/2fa/setup",
			Group:       auth,
			Middlewares: sessionOnly,
			Handler:     r.h.auth.Setup2FA,
			Summary:     "Begin two-factor (TOTP) setup",
			Response:    &dto.Response[handlers.Setup2FAResponse]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/2fa/verify",
			Group:       auth,
			Middlewares: sessionOnly,
			Handler:     okapi.H(r.h.auth.Verify2FA),
			Summary:     "Confirm and enable two-factor",
			Request:     &handlers.Verify2FARequest{},
			Response:    &dto.Response[dto.MessageData]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/2fa/disable",
			Group:       auth,
			Middlewares: sessionOnly,
			Handler:     okapi.H(r.h.auth.Disable2FA),
			Summary:     "Disable two-factor",
			Request:     &handlers.Disable2FARequest{},
			Response:    &dto.Response[dto.MessageData]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/2fa/recovery-codes",
			Group:       auth,
			Middlewares: sessionOnly,
			Handler:     okapi.H(r.h.auth.RegenerateRecoveryCodes),
			Summary:     "Regenerate recovery codes",
			Request:     &handlers.RegenerateCodesRequest{},
			Response:    &dto.Response[handlers.RecoveryCodesResponse]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/passkeys",
			Group:       auth,
			Middlewares: sessionOnly,
			Handler:     r.h.auth.ListPasskeys,
			Summary:     "List your passkeys",
			Response:    &dto.Response[[]models.Passkey]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/passkeys/register/begin",
			Group:       auth,
			Middlewares: sessionOnly,
			Handler:     okapi.H(r.h.auth.PasskeyRegisterBegin),
			Summary:     "Start adding a passkey (re-confirms the password and 2FA; returns WebAuthn creation options)",
			Request:     &handlers.PasskeyRegisterBeginRequest{},
			Response:    &dto.Response[handlers.PasskeyBegin]{},
		},
		{
			Method:        http.MethodPost,
			Path:          "/passkeys",
			Group:         auth,
			Middlewares:   sessionOnly,
			Handler:       okapi.H(r.h.auth.PasskeyRegister),
			Summary:       "Save the passkey the browser created",
			Request:       &handlers.PasskeyRegisterRequest{},
			Response:      &dto.Response[models.Passkey]{},
			DefaultStatus: http.StatusCreated,
		},
		{
			Method:      http.MethodPatch,
			Path:        "/passkeys/{id}",
			Group:       auth,
			Middlewares: sessionOnly,
			Handler:     okapi.H(r.h.auth.RenamePasskey),
			Summary:     "Rename a passkey",
			Request:     &handlers.PasskeyRenameRequest{},
			Response:    &dto.Response[dto.MessageData]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        "/passkeys/{id}",
			Group:       auth,
			Middlewares: sessionOnly,
			Handler:     okapi.H(r.h.auth.DeletePasskey),
			Summary:     "Remove a passkey (re-confirms the password)",
			Request:     &handlers.PasskeyRemoveRequest{},
			Response:    &dto.Response[dto.MessageData]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/me",
			Group:       r.v1,
			Middlewares: protected,
			Handler:     r.h.auth.Me,
			Tags:        []string{"Auth"},
			Summary:     "Current user profile",
			Response:    &dto.Response[handlers.UserProfile]{},
		},
		{
			Method:      http.MethodPut,
			Path:        "/me",
			Group:       r.v1,
			Middlewares: protected,
			Handler:     okapi.H(r.h.auth.UpdateProfile),
			Tags:        []string{"Auth"},
			Summary:     "Update current user profile",
			Request:     &handlers.UpdateProfileRequest{},
			Response:    &dto.Response[handlers.UserProfile]{},
		},
		{
			Method:      http.MethodPatch,
			Path:        "/me/preferences",
			Group:       r.v1,
			Middlewares: protected,
			Handler:     okapi.H(r.h.auth.UpdatePreferences),
			Tags:        []string{"Auth"},
			Summary:     "Update console preferences",
			Request:     &handlers.UpdatePreferencesRequest{},
			Response:    &dto.Response[models.UserSetting]{},
		},
		{
			Method:      http.MethodPut,
			Path:        "/me/default-workspace",
			Group:       r.v1,
			Middlewares: protected,
			Handler:     okapi.H(r.h.auth.SetDefaultWorkspace),
			Tags:        []string{"Auth"},
			Summary:     "Set the workspace a session lands on",
			Request:     &handlers.SetDefaultWorkspaceRequest{},
			Response:    &dto.Response[handlers.DefaultWorkspaceResponse]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/me/onboarding/dismiss",
			Group:       r.v1,
			Middlewares: protected,
			Handler:     r.h.auth.DismissOnboarding,
			Tags:        []string{"Auth"},
			Summary:     "Dismiss the getting-started checklist",
			Response:    &dto.Response[handlers.UserProfile]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/me/sessions",
			Group:       r.v1,
			Middlewares: protected,
			Handler:     r.h.auth.ListSessions,
			Tags:        []string{"Auth"},
			Summary:     "List active sessions",
			Response:    &dto.Response[[]handlers.SessionInfo]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        "/me/sessions/{id}",
			Group:       r.v1,
			Middlewares: sessionOnly,
			Handler:     r.h.auth.RevokeSession,
			Tags:        []string{"Auth"},
			Summary:     "Revoke a session",
			Response:    &dto.Response[dto.MessageData]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/me/sessions/revoke-others",
			Group:       r.v1,
			Middlewares: sessionOnly,
			Handler:     r.h.auth.RevokeOtherSessions,
			Tags:        []string{"Auth"},
			Summary:     "Revoke all other sessions",
			Response:    &dto.Response[handlers.RevokeOthersResult]{},
		},
	}
}

func (r *Router) apiKeyRoutes() []okapi.RouteDefinition {
	keys := r.v1.Group("/api-keys").WithTagInfo(okapi.GroupTag{Name: "API Keys", Description: "Long-lived programmatic access tokens."})
	protected := []okapi.Middleware{r.authenticate}
	// Minting needs a session so a stolen key cannot make itself permanent; listing and revoking stay open to keys.
	sessionOnly := []okapi.Middleware{r.authenticate, middlewares.RequireSession()}

	return []okapi.RouteDefinition{
		{
			Method:        http.MethodPost,
			Path:          "",
			Group:         keys,
			Middlewares:   sessionOnly,
			Handler:       okapi.H(r.h.apiKey.Create),
			Summary:       "Create an API key",
			Request:       &handlers.CreateAPIKeyRequest{},
			Response:      &dto.Response[handlers.APIKeyCreated]{},
			DefaultStatus: http.StatusCreated,
		},
		{
			Method:      http.MethodGet,
			Path:        "",
			Group:       keys,
			Middlewares: protected,
			Handler:     r.h.apiKey.List,
			Summary:     "List API keys",
			Response:    &dto.Response[[]models.APIKey]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/{id}",
			Group:       keys,
			Middlewares: protected,
			Handler:     r.h.apiKey.Get,
			Summary:     "Get an API key",
			Response:    &dto.Response[models.APIKey]{},
		},
		{
			Method:      http.MethodPost,
			Path:        "/{id}/revoke",
			Group:       keys,
			Middlewares: protected,
			Handler:     r.h.apiKey.Revoke,
			Summary:     "Revoke an API key",
			Response:    &dto.Response[dto.MessageData]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        "/{id}",
			Group:       keys,
			Middlewares: protected,
			Handler:     r.h.apiKey.Delete,
			Summary:     "Delete a revoked or expired API key",
			Response:    &dto.Response[dto.MessageData]{},
		},
	}
}
