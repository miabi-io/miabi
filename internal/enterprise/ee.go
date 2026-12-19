// Copyright (c) 2026 Jonas Kaninda. All rights reserved.
//
// This file is part of Miabi Enterprise Edition.
//
// This file is licensed under the Miabi Enterprise License, not the GNU Affero
// General Public License. You may use it only with a valid Miabi Enterprise
// subscription and under the terms in internal/enterprise/LICENSE.md.
//
// SPDX-License-Identifier: LicenseRef-Miabi-Enterprise

// Package enterprise gates licensed features behind EE; Community links a deny-all stub and returns 402.
package enterprise

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jkaninda/okapi"
)

const (
	EditionCommunity  = "community"
	EditionEnterprise = "enterprise"
)

// Flags are stable strings, so a paid feature is a constant plus Require, never a license format change.
const (
	FlagMultiSSO                     = "multi_sso"           // more than one OAuth/OIDC provider
	FlagSSOHiddenProvider            = "sso_hidden_provider" // hide a provider from the public login page
	FlagSSOSAML                      = "sso_saml"            // SAML 2.0 + enforced SSO
	FlagSCIM                         = "scim"                // SCIM 2.0 provisioning
	FlagCustomRoles                  = "custom_roles"        // data-driven RBAC roles
	FlagResourcePolicies             = "resource_policies"   // per-resource permission grants
	FlagQuotaOverride                = "quota_override"      // per-workspace plan quota overrides
	FlagPlacementPolicy              = "placement_policy"    // bind plans to locations and node pools
	FlagAuditLog                     = "audit_log"           // view the audit log
	FlagAuditExport                  = "audit_export"        // audit log export + retention
	FlagSIEMStream                   = "siem_stream"         // live audit streaming to a SIEM
	FlagHA                           = "ha"                  // HA control plane
	FlagDR                           = "dr"                  // cross-region DR
	FlagPlatformBackup               = "platform_backup"     // admin platform (control-plane) backup & restore
	FlagWhiteLabel                   = "white_label"         // full white-label branding
	FlagPrivateRegistry              = "private_registry"
	FlagSecurityProfile              = "security_profile"     // restricted (force non-root UID) profile
	FlagRegistryS3                   = "registry_s3"          // S3/MinIO storage for the built-in registry
	FlagPlatformRunners              = "platform_runners"     // bind plans and workspaces to named platform runners
	FlagUserWorkspaceLimit           = "user_workspace_limit" // per-user workspace-count override
	FlagUserWorkspaceMembershipLimit = "user_workspace_membership_limit"
	FlagSSOLDAP                      = "sso_ldap"          // LDAP / Active Directory authentication
	FlagSSOGroupMapping              = "sso_group_mapping" // workspace roles from OIDC group claims
	FlagAnalyticsExport              = "analytics_export"  // workspace analytics export (CSV)
	FlagAdvancedCanary               = "advanced_canary"   // retired, grants nothing; kept because flag order is signed into tokens
	FlagAnnouncements                = "announcements"     // platform-wide announcements to user inboxes
	FlagDatabaseSizes                = "database_sizes"
	FlagStorageClasses               = "storage_classes"   // retired, grants nothing; kept because flag order is signed into tokens
	FlagRecoveryPoints               = "recovery_points"   // recovery points over a database instance or a volume
	FlagOrganizations                = "organizations"     // more than one organization (tenant realm)
	FlagSecurityPolicies             = "security_policies" // Security Center: scoped, audited platform security policies
	FlagBilling                      = "billing"           // Billing API for an external billing platform
	FlagLiveMigration                = "live_migration"    // move an app, its volumes and databases to another location
	FlagEEFeatures                   = "ee_features"       // Enterprise-tier baseline; older tokens meant every paid tier, see withTierBaselines
	FlagProFeatures                  = "pro_features"      // baseline of every paid tier
	FlagBusinessFeatures             = "business_features" // baseline of the Business and Enterprise tiers
)

// LicenseSource is the operator-supplied license installed at boot when the database holds none.
type LicenseSource struct {
	File  string
	Token string
}

// FlagInfo describes one entitlement flag for tooling and documentation.
type FlagInfo struct {
	Name string
	Desc string
}

var AllFlags = []FlagInfo{
	{FlagMultiSSO, "more than one OAuth/OIDC provider"},
	{FlagSSOHiddenProvider, "hide a provider from the public login page"},
	{FlagSSOSAML, "SAML 2.0 + enforced SSO"},
	{FlagSCIM, "SCIM 2.0 provisioning"},
	{FlagCustomRoles, "data-driven RBAC roles"},
	{FlagResourcePolicies, "per-resource permission grants"},
	{FlagQuotaOverride, "per-workspace plan quota overrides"},
	{FlagPlacementPolicy, "bind plans to locations and node pools"},
	{FlagAuditLog, "view the audit log"},
	{FlagAuditExport, "audit log export + retention"},
	{FlagSIEMStream, "live audit streaming to a SIEM"},
	{FlagHA, "HA control plane"},
	{FlagDR, "cross-region DR"},
	{FlagPlatformBackup, "admin platform (control-plane) backup & restore"},
	{FlagWhiteLabel, "full white-label branding"},
	{FlagPrivateRegistry, "private registries: custom marketplace URL + platform image registry mirror"},
	{FlagSecurityProfile, "restricted (force non-root UID) profile"},
	{FlagRegistryS3, "S3/MinIO storage for the built-in registry"},
	{FlagPlatformRunners, "bind plans and workspace overrides to named platform runners"},
	{FlagUserWorkspaceLimit, "per-user workspace-count override"},
	{FlagUserWorkspaceMembershipLimit, "per-user workspace-membership override"},
	{FlagSSOLDAP, "LDAP / Active Directory authentication"},
	{FlagSSOGroupMapping, "workspace roles from OIDC group claims"},
	{FlagAnalyticsExport, "workspace analytics export (CSV)"},
	{FlagAdvancedCanary, "retired: manual canary control and canary routing are available in every edition"},
	{FlagAnnouncements, "platform announcements broadcast to user inboxes"},
	{FlagDatabaseSizes, "named database sizes (CPU and memory), offered per plan"},
	{FlagStorageClasses, "retired: storage classes are available in every edition"},
	{FlagRecoveryPoints, "recovery points: back up, schedule and verify a database instance or a volume as one sealed set"},
	{FlagOrganizations, "organizations: tenant realms owning workspaces, with their own limits and clusters"},
	{FlagSecurityPolicies, "Security Center: platform security policies with audit mode, scoped overrides and a decision log"},
	{FlagBilling, "Billing API: an external billing platform drives plans, quotas and restrictions"},
	{FlagLiveMigration, "live location migration: move an application with its volumes and databases to another location"},
	{FlagEEFeatures, "baseline features of the Enterprise tier"},
	{FlagProFeatures, "baseline features of every paid tier"},
	{FlagBusinessFeatures, "baseline features of the Business and Enterprise tiers"},
}

// AddOnFlags are in no tier preset; a license carries one only when granted explicitly.
var AddOnFlags = []string{FlagBilling}

// IsAddOn reports whether flag is an add-on.
func IsAddOn(flag string) bool { return slices.Contains(AddOnFlags, flag) }

// includedFlags is every flag but the add-ons, in catalog order: what Enterprise grants.
func includedFlags() []string {
	var out []string
	for _, f := range AllFlags {
		if !IsAddOn(f.Name) {
			out = append(out, f.Name)
		}
	}
	return out
}

const (
	TierProfessional = "professional"
	TierBusiness     = "business"
	TierEnterprise   = "enterprise"
)

// Tier is a commercial plan preset: the flags it unlocks and the limits it sets.
type Tier struct {
	Name   string
	Desc   string
	Flags  []string
	Limits map[string]int
}

// Tiers mirrors the customer portal's pkg/tiers; keep both in lockstep.
var Tiers = []Tier{
	{
		Name: TierProfessional,
		Desc: "Operators running Miabi for themselves and their clients",
		Flags: []string{
			FlagMultiSSO, FlagSSOHiddenProvider,
			FlagAuditLog, FlagAuditExport, FlagPlatformBackup, FlagRecoveryPoints,
			FlagRegistryS3, FlagPlatformRunners,
			FlagAnalyticsExport, FlagSecurityProfile, FlagProFeatures,
		},
		Limits: map[string]int{
			LimitPlanLimit:     5,
			LimitNodeAllowance: 5,
		},
	},
	{
		Name: TierBusiness,
		Desc: "Teams that need directory sign-in, roles and per-plan controls",
		Flags: []string{
			FlagMultiSSO, FlagSSOHiddenProvider,
			FlagAuditLog, FlagAuditExport, FlagPlatformBackup, FlagRecoveryPoints, FlagAnnouncements,
			FlagRegistryS3, FlagPrivateRegistry, FlagPlatformRunners,
			FlagLiveMigration, FlagAnalyticsExport, FlagSecurityProfile, FlagProFeatures,
			FlagSSOSAML, FlagSSOLDAP, FlagSSOGroupMapping, FlagSCIM,
			FlagCustomRoles, FlagResourcePolicies,
			FlagDatabaseSizes, FlagQuotaOverride, FlagUserWorkspaceLimit, FlagUserWorkspaceMembershipLimit,
			FlagPlacementPolicy, FlagSecurityPolicies, FlagBusinessFeatures,
		},
		Limits: map[string]int{
			LimitPlanLimit:     15,
			LimitNodeAllowance: 10,
		},
	},
	{
		Name:  TierEnterprise,
		Desc:  "Multi-tenancy, resilience and compliance, priced for your organization",
		Flags: includedFlags(),
		Limits: map[string]int{
			LimitPlanLimit:     -1,
			LimitNodeAllowance: -1,
		},
	},
}

// TierByName returns the preset for a tier name (case-insensitive).
func TierByName(name string) (Tier, bool) {
	n := strings.ToLower(strings.TrimSpace(name))
	for _, t := range Tiers {
		if t.Name == n {
			return t, true
		}
	}
	return Tier{}, false
}

// FlagNames returns just the flag identifiers from AllFlags, in canonical order.
func FlagNames() []string {
	out := make([]string, len(AllFlags))
	for i, f := range AllFlags {
		out[i] = f.Name
	}
	return out
}

// IsKnownFlag reports whether name is a defined entitlement flag.
func IsKnownFlag(name string) bool {
	for _, f := range AllFlags {
		if f.Name == name {
			return true
		}
	}
	return false
}

// LimitPlanLimit is the entitlement limit key bounding the platform plan catalog.
const LimitPlanLimit = "plan_limit"

const LimitAnalyticsRetentionDays = "analytics_retention_days"

// LimitNodeAllowance is a soft node count; never node_limit, which older tokens carry as a hard cap nobody priced.
const LimitNodeAllowance = "node_allowance"

const CommunityPlanLimit = 3

// State is one of "valid" | "grace" | "degraded" | "none" (community).
type Entitlements struct {
	Edition      string `json:"edition"`
	Tier         string `json:"tier,omitempty"` // commercial plan label (professional|business|enterprise)
	InstallID    string `json:"install_id,omitempty"`
	URL          string `json:"url,omitempty"`
	Console      string `json:"console,omitempty"`
	BindingError string `json:"binding_error,omitempty"`
	// SigningKey names the untrusted key when State is StateUnknownSigningKey.
	SigningKey string          `json:"signing_key,omitempty"`
	State      string          `json:"state"`
	Customer   string          `json:"customer,omitempty"`
	LicenseID  string          `json:"license_id,omitempty"`
	Flags      map[string]bool `json:"flags"`
	Limits     map[string]int  `json:"limits"`
	NotAfter   *time.Time      `json:"not_after,omitempty"`
	GraceEnds  *time.Time      `json:"grace_ends,omitempty"`
	// DegradedReason is set when the state is degraded for a reason other than expiry.
	DegradedReason string     `json:"degraded_reason,omitempty"`
	NodeUsage      *NodeUsage `json:"node_usage,omitempty"`
}

func (e Entitlements) PlanLimit() int {
	if e.State == StateBindingMismatch || e.BindingError == BindingConsolePending {
		return CommunityPlanLimit
	}
	if e.Limits != nil {
		if v, ok := e.Limits[LimitPlanLimit]; ok {
			return v
		}
	}
	if e.Edition == "" || e.Edition == EditionCommunity {
		return CommunityPlanLimit
	}
	return -1
}

func (e Entitlements) AnalyticsRetentionDays() int {
	if e.Limits != nil {
		if v, ok := e.Limits[LimitAnalyticsRetentionDays]; ok {
			return v
		}
	}
	return -1
}

func ClampAnalyticsRetention(configured, capDays int) int {
	if capDays < 0 {
		return configured
	}
	if configured <= 0 || configured > capDays {
		return capDays
	}
	return configured
}

// EE gates licensed features. All methods are safe to call on the CE stub.
type EE interface {
	// Resolved against time.Now(), so the grace/degrade transition needs no restart.
	Entitlements() Entitlements
	// Has is true in valid, grace and degraded states for an entitled flag; always false in CE.
	Has(flag string) bool
	// Mutable is false once degraded, so paid config goes read-only on expiry.
	Mutable(flag string) bool
	Require(flag string) error
	// RequireMutable returns ErrLicenseExpired when entitled but degraded past grace.
	RequireMutable(flag string) error
	// A URL-bound license must match requestHost or the instance URL, even when the instance URL is unset.
	Install(ctx context.Context, token string, requestHost string) (Entitlements, error)
	// Remove deletes the installed license, reverting to community.
	Remove(ctx context.Context) error

	InitSSO(deps SSODeps)
	// Routes return 402 when SAML is nil.
	SAML() SAMLProvider
	// SCIM returns the SCIM 2.0 provisioning handler set, or nil in Community.
	SCIM() SCIMProvider
	// LDAP is a fall-through after local password, so local accounts and the bootstrap admin work with LDAP down.
	LDAP() LDAPAuthenticator
}

// LDAPIdentity is plain data so the enterprise package never touches core auth, user or session code.
type LDAPIdentity struct {
	Email    string
	Name     string
	Username string   // directory uid: sAMAccountName / uid
	Groups   []string // group DNs (or CNs) the user is a member of
	Provider string   // the matched LDAPConfig name/slug
}

type LDAPAuthenticator interface {
	Authenticate(ctx context.Context, username, password string) (LDAPIdentity, error)
	TestConnection(ctx context.Context, configID uint) (LDAPTestResult, error)
}

type LDAPTestResult struct {
	OK      bool   `json:"ok"`
	Message string `json:"message,omitempty"`
	Error   string `json:"error,omitempty"`
}

// ErrLDAPNoMatch makes login fall through to the local result; it is never surfaced to the client.
var ErrLDAPNoMatch = errors.New("no matching LDAP configuration")

// SSOIdentity is an authenticated assertion the core turns into a session.
type SSOIdentity struct {
	Email    string
	Name     string
	Provider string // SAML config slug
}

// SSODeps are closures so the enterprise package never imports auth/session/user code.
type SSODeps struct {
	DB        any    // *gorm.DB, type-asserted by the enterprise build
	BaseURL   string // public base URL for SP entity/ACS/metadata URLs
	SPKeyPEM  string // SP signing key (PEM); generated in-memory if empty
	SPCertPEM string // SP certificate (PEM); generated in-memory if empty
	Login     func(ctx context.Context, ident SSOIdentity) (redirectURL string, err error)
	// Passed as a closure so the enterprise package never imports the crypto service.
	Decrypt func(stored string) (string, error)
}

type SAMLProvider interface {
	Metadata(c *okapi.Context) error // SP metadata XML
	Login(c *okapi.Context) error    // initiate (redirect to IdP)
	ACS(c *okapi.Context) error      // assertion consumer service (callback)
}

// SCIMProvider is the SCIM 2.0 provisioning handler set.
type SCIMProvider interface {
	Users(c *okapi.Context) error
	Groups(c *okapi.Context) error
}

// Code() feeds the API error envelope; Status() drives entitlementAbort in handlers.
type gateError struct {
	code   string
	msg    string
	status int
}

func (e *gateError) Error() string { return e.msg }
func (e *gateError) Code() string  { return e.code }
func (e *gateError) Status() int   { return e.status }

// Package-level pointers so errors.Is matches by identity.
var (
	ErrLicenseRequired        = &gateError{code: "LICENSE_REQUIRED", msg: "this feature requires an Enterprise license", status: 402}
	ErrEntitlementDenied      = &gateError{code: "ENTITLEMENT_DENIED", msg: "your license does not include this feature", status: 403}
	ErrLicenseExpired         = &gateError{code: "LICENSE_EXPIRED", msg: "your license has expired; this feature is read-only", status: 402}
	ErrCommunityEdition       = &gateError{code: "COMMUNITY_EDITION", msg: "license management requires the Enterprise build", status: 402}
	ErrPlanLimitReached       = &gateError{code: "PLAN_LIMIT_REACHED", msg: "the plan-catalog limit for your edition has been reached; upgrade your license to add more plans", status: 402}
	ErrLicenseBindingMismatch = &gateError{code: "LICENSE_BINDING_MISMATCH", msg: "this license is bound to a different deployment (Install ID or URL)", status: 402}
	ErrLicenseConsolePending  = &gateError{code: "LICENSE_CONSOLE_PENDING", msg: "this license unlocks Enterprise features once this install is enrolled to its Miabi Console (Admin → Billing)", status: 402}
	ErrNodeAllowanceExceeded  = &gateError{code: "NODE_ALLOWANCE_EXCEEDED", msg: "this install has been over its licensed node allowance for more than 30 days; licensed features are read-only until nodes are removed or drained, or a licence with more nodes is installed", status: 402}
	ErrLicenseUnknownKey      = &gateError{code: "LICENSE_UNKNOWN_KEY", msg: "this license is signed by a key this version of Miabi does not trust; upgrade Miabi or download the license again", status: 402}
)

// StateUnknownSigningKey grants nothing until Miabi is upgraded with the signing key.
const StateUnknownSigningKey = "unknown_signing_key"

// StateBindingMismatch grants nothing and is surfaced with BindingError so admins see why.
const StateBindingMismatch = "binding_mismatch"

// Binding-error reasons (Entitlements.BindingError).
const (
	BindingErrorInstallID = "install_id"
	BindingErrorURL       = "url"
	// BindingErrorConsole: enrolled to another console. BindingConsolePending: not enrolled yet, so only billing is granted.
	BindingErrorConsole   = "console"
	BindingConsolePending = "console_pending"
)
