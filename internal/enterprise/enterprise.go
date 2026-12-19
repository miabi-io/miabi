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

package enterprise

import (
	"context"
	"errors"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/jkaninda/logger"
	"github.com/miabi-io/miabi/internal/enterprise/license"
	"github.com/miabi-io/miabi/internal/enterprise/scim"
	eldap "github.com/miabi-io/miabi/internal/enterprise/sso/ldap"
	"github.com/miabi-io/miabi/internal/enterprise/sso/saml"
	"github.com/miabi-io/miabi/internal/models"
	"gorm.io/gorm"
)

// Set at link time via -ldflags "-X github.com/miabi-io/miabi/internal/enterprise.embeddedKeyring=<base64>".
var embeddedKeyring string

// New falls back to the operator's license (token, then file); an empty instanceURL disables the URL check.
func New(db *gorm.DB, src LicenseSource, instanceURL string, installID string) EE {
	e := &impl{db: db, instanceURL: instanceURL, installID: installID}
	if ring, err := license.ParseKeyring(embeddedKeyring); err != nil || ring.Product != license.Product {
		logger.Warn("enterprise: no license keyring configured; licenses cannot be verified")
	} else {
		e.ring = &ring
	}
	if err := e.load(); err != nil {
		logger.Warn("enterprise: failed to load installed license", "error", err)
	}
	if e.claims == nil && src.Token != "" {
		if _, err := e.Install(context.Background(), src.Token, ""); err != nil {
			logger.Warn("enterprise: failed to install license from MIABI_LICENSE", "error", err)
		}
	}
	if e.claims == nil && src.File != "" {
		if err := e.installFromFile(src.File); err != nil {
			logger.Warn("enterprise: failed to install license from file", "file", src.File, "error", err)
		}
	}
	if e.claims != nil {
		logger.Info("enterprise: license active", "edition", e.claims.Edition, "customer", e.claims.Customer)
	}
	return e
}

type impl struct {
	db           *gorm.DB
	ring         *license.Keyring // nil ⇒ this build cannot verify licenses
	instanceURL  string           // this deployment's public URL (for the URL binding)
	installID    string           // this deployment's stable Install ID (for the install-id binding)
	mu           sync.RWMutex
	claims       *license.Claims // nil ⇒ community
	bindMismatch bool            // claims valid but bound to a different instance ⇒ deny
	bindReason   string          // which binding failed (BindingError*), for display
	consoleMu    sync.Mutex
	consoleRead  time.Time
	consoleHost  string
	unknownKID   string // the stored license is signed by this key, which the build does not trust
	usageMu      sync.Mutex
	usageRead    time.Time
	usage        NodeUsage
	saml         SAMLProvider      // nil until InitSSO + sso_saml entitled
	scim         SCIMProvider      // nil until InitSSO
	ldap         LDAPAuthenticator // nil until InitSSO
}

// Bindings are conjunctive; install_id is always enforced, url matches the instance URL or the request host.
func (e *impl) bindingResult(c *license.Claims, requestHost string) (ok bool, reason string) {
	if c == nil {
		return true, ""
	}
	if id := strings.TrimSpace(c.InstallID); id != "" {
		if !strings.EqualFold(id, strings.TrimSpace(e.installID)) {
			return false, BindingErrorInstallID
		}
	}
	if u := strings.TrimSpace(c.URL); u != "" {
		if !urlAllowed(u, e.instanceURL, requestHost) {
			return false, BindingErrorURL
		}
	}
	return true, ""
}

// Fails open when no candidate host is known, so a legitimate install is never bricked.
func urlAllowed(licenseURL string, candidates ...string) bool {
	want := normalizeHost(licenseURL)
	if want == "" {
		return true
	}
	known := false
	for _, cand := range candidates {
		h := normalizeHost(cand)
		if h == "" {
			continue
		}
		known = true
		if h == want {
			return true
		}
	}
	return !known // unknown host → fail open; known but unmatched → deny
}

func normalizeHost(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	if u, err := url.Parse(s); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	return s
}

// The handler re-checks the entitlement per request, so a later degrade disables it without a restart.
func (e *impl) InitSSO(deps SSODeps) {
	db, _ := deps.DB.(*gorm.DB)
	if db == nil {
		return
	}
	sp, err := saml.New(saml.Deps{
		DB:        db,
		BaseURL:   deps.BaseURL,
		SPKeyPEM:  deps.SPKeyPEM,
		SPCertPEM: deps.SPCertPEM,
		Login: func(ctx context.Context, email, name, provider string) (string, error) {
			return deps.Login(ctx, SSOIdentity{Email: email, Name: name, Provider: provider})
		},
		Entitled: func() bool { return e.Has(FlagSSOSAML) },
	})
	if err != nil {
		logger.Warn("enterprise: SAML init failed", "error", err)
	}
	scimProvider := scim.New(scim.Deps{DB: db, Entitled: func() bool { return e.Has(FlagSCIM) }})
	lp, lerr := eldap.New(eldap.Deps{
		DB:       db,
		Decrypt:  deps.Decrypt,
		Entitled: func() bool { return e.Has(FlagSSOLDAP) },
	})
	if lerr != nil {
		logger.Warn("enterprise: LDAP init failed", "error", lerr)
	}
	e.mu.Lock()
	if err == nil {
		e.saml = sp
	}
	e.scim = scimProvider
	if lerr == nil {
		e.ldap = &ldapAdapter{p: lp}
	}
	e.mu.Unlock()
}

// The provider uses its own types to avoid importing this package.
type ldapAdapter struct{ p *eldap.Provider }

func (a *ldapAdapter) Authenticate(ctx context.Context, username, password string) (LDAPIdentity, error) {
	id, err := a.p.Authenticate(ctx, username, password)
	if errors.Is(err, eldap.ErrNoMatch) {
		return LDAPIdentity{}, ErrLDAPNoMatch
	}
	if err != nil {
		return LDAPIdentity{}, err
	}
	return LDAPIdentity{
		Email: id.Email, Name: id.Name, Username: id.Username,
		Groups: id.Groups, Provider: id.Provider,
	}, nil
}

func (a *ldapAdapter) TestConnection(ctx context.Context, configID uint) (LDAPTestResult, error) {
	r, err := a.p.TestConnection(ctx, configID)
	if err != nil {
		return LDAPTestResult{}, err
	}
	return LDAPTestResult{OK: r.OK, Message: r.Message, Error: r.Error}, nil
}

func (e *impl) SAML() SAMLProvider {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.saml
}

func (e *impl) SCIM() SCIMProvider {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.scim
}

func (e *impl) LDAP() LDAPAuthenticator {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.ldap
}

// The signed token is authoritative over cached columns; an untrusted signing key is reported, not dropped.
func (e *impl) load() error {
	var row models.License
	if err := e.db.Order("id DESC").First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	if e.ring == nil {
		return nil
	}
	c, err := license.Verify(*e.ring, row.Token)
	if errors.Is(err, license.ErrUnknownKey) {
		kid := license.KeyID(row.Token)
		logger.Warn("enterprise: stored license is signed by a key this build does not trust; upgrade Miabi", "kid", kid)
		e.mu.Lock()
		e.unknownKID = kid
		e.mu.Unlock()
		return nil
	}
	if err != nil {
		logger.Warn("enterprise: stored license failed verification; reverting to community", "error", err)
		return nil
	}
	ok, reason := e.bindingResult(&c, "")
	e.mu.Lock()
	e.claims = &c
	e.bindMismatch = !ok
	e.bindReason = reason
	e.mu.Unlock()
	if !ok {
		logger.Warn("enterprise: license bound to a different deployment; features disabled",
			"reason", reason, "licensed_install_id", c.InstallID, "instance_install_id", e.installID,
			"licensed_url", c.URL, "instance_url", e.instanceURL)
	}
	return nil
}

func (e *impl) installFromFile(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	_, err = e.Install(context.Background(), string(b), "") // file/IaC install: no request host
	return err
}

func (e *impl) snapshot() license.Snapshot {
	e.mu.RLock()
	c := e.claims
	e.mu.RUnlock()
	if c == nil {
		return license.Snapshot{State: license.StateNone, Edition: EditionCommunity}
	}
	return withTierBaselines(license.Evaluate(*c, time.Now()))
}

// withTierBaselines honours tokens issued while ee_features still meant every paid tier.
func withTierBaselines(s license.Snapshot) license.Snapshot {
	if !s.Flags[FlagEEFeatures] {
		return s
	}
	s.Flags[FlagProFeatures] = true
	switch strings.ToLower(strings.TrimSpace(s.Tier)) {
	case TierProfessional:
		delete(s.Flags, FlagEEFeatures)
	case TierBusiness:
		s.Flags[FlagBusinessFeatures] = true
		delete(s.Flags, FlagEEFeatures)
	default:
		s.Flags[FlagBusinessFeatures] = true
	}
	return s
}

// nodeUsage is shared through settings because the leader records it and every replica enforces it.
func (e *impl) nodeUsage() NodeUsage {
	e.usageMu.Lock()
	defer e.usageMu.Unlock()
	if e.db == nil || time.Since(e.usageRead) < consoleTTL {
		return e.usage
	}
	e.usage, e.usageRead = LoadNodeUsage(e.db), time.Now()
	return e.usage
}

func (e *impl) overAllowance(s license.Snapshot) bool {
	allowance, ok := s.Limits[LimitNodeAllowance]
	return ok && e.nodeUsage().Locked(allowance, time.Now())
}

func (e *impl) mismatched() (bool, string) {
	e.mu.RLock()
	mm, reason, c := e.bindMismatch, e.bindReason, e.claims
	e.mu.RUnlock()
	if mm || c == nil || strings.TrimSpace(c.Console) == "" {
		return mm, reason
	}
	switch connected := e.connectedConsole(); {
	case connected == "":
		return false, BindingConsolePending
	case !strings.EqualFold(connected, normalizeHost(c.Console)):
		return true, BindingErrorConsole
	}
	return false, ""
}

// consoleTTL bounds how long an enrolment or a disconnect takes to change what a console-bound license grants.
const consoleTTL = 30 * time.Second

// Read from settings rather than the billing package, which itself depends on entitlements.
func (e *impl) connectedConsole() string {
	e.consoleMu.Lock()
	defer e.consoleMu.Unlock()
	if e.db == nil || time.Since(e.consoleRead) < consoleTTL {
		return e.consoleHost
	}
	var raw []string
	e.db.Model(&models.Setting{}).Where("key = ?", "billing.console_url").Limit(1).Pluck("value", &raw)
	e.consoleHost, e.consoleRead = "", time.Now()
	if len(raw) > 0 {
		e.consoleHost = normalizeHost(raw[0])
	}
	return e.consoleHost
}

// pendingAllows is what a console-bound license grants before enrolment: just enough to enrol.
func pendingAllows(flag string) bool { return flag == FlagBilling }

func (e *impl) Entitlements() Entitlements {
	s := e.snapshot()
	ent := Entitlements{
		Edition:   s.Edition,
		Tier:      s.Tier,
		InstallID: s.InstallID,
		URL:       s.URL,
		State:     string(s.State),
		Customer:  s.Customer,
		LicenseID: s.LicenseID,
		Flags:     s.Flags,
		Limits:    s.Limits,
	}
	if ent.Edition == "" {
		ent.Edition = EditionCommunity
	}
	if s.State != license.StateNone {
		na, ge := s.NotAfter, s.GraceEnds
		ent.NotAfter, ent.GraceEnds = &na, &ge
	}
	// Keep edition/tier/install_id/url for display but drop flags.
	e.mu.RLock()
	unknownKID := e.unknownKID
	e.mu.RUnlock()
	if unknownKID != "" {
		ent.State = StateUnknownSigningKey
		ent.SigningKey = unknownKID
	}
	ent.Console = s.Console
	if s.State != license.StateNone {
		u := e.nodeUsage()
		ent.NodeUsage = &u
		if (s.State == license.StateValid || s.State == license.StateGrace) && e.overAllowance(s) {
			ent.State = string(license.StateDegraded)
			ent.DegradedReason = DegradedNodeAllowance
		}
	}
	if mm, reason := e.mismatched(); mm {
		ent.State = StateBindingMismatch
		ent.BindingError = reason
		ent.Flags = map[string]bool{}
		ent.Limits = map[string]int{}
	} else if reason == BindingConsolePending {
		ent.BindingError = reason
		ent.Flags = map[string]bool{FlagBilling: ent.Flags[FlagBilling]}
		ent.Limits = map[string]int{}
	}
	if ent.Flags == nil {
		ent.Flags = map[string]bool{}
	}
	if ent.Limits == nil {
		ent.Limits = map[string]int{}
	}
	return ent
}

// Has stays true when degraded, which keeps features running.
func (e *impl) Has(flag string) bool {
	if mm, reason := e.mismatched(); mm || (reason == BindingConsolePending && !pendingAllows(flag)) {
		return false
	}
	s := e.snapshot()
	return s.State != license.StateNone && s.Flags[flag]
}

// Configuration of a paid feature is frozen once past grace.
func (e *impl) Mutable(flag string) bool {
	if mm, reason := e.mismatched(); mm || (reason == BindingConsolePending && !pendingAllows(flag)) {
		return false
	}
	s := e.snapshot()
	return (s.State == license.StateValid || s.State == license.StateGrace) && s.Flags[flag] && !e.overAllowance(s)
}

func (e *impl) Require(flag string) error {
	if mm, reason := e.mismatched(); mm {
		return ErrLicenseBindingMismatch
	} else if reason == BindingConsolePending && !pendingAllows(flag) {
		return ErrLicenseConsolePending
	}
	s := e.snapshot()
	if s.State == license.StateNone {
		return ErrLicenseRequired
	}
	if s.Flags[flag] {
		return nil
	}
	return ErrEntitlementDenied
}

func (e *impl) RequireMutable(flag string) error {
	if err := e.Require(flag); err != nil {
		return err
	}
	if !e.Mutable(flag) {
		if s := e.snapshot(); (s.State == license.StateValid || s.State == license.StateGrace) && e.overAllowance(s) {
			return ErrNodeAllowanceExceeded
		}
		return ErrLicenseExpired
	}
	return nil
}

func (e *impl) Install(_ context.Context, token string, requestHost string) (Entitlements, error) {
	if e.ring == nil {
		return Entitlements{}, errors.New("this build has no license keyring, so it cannot verify licenses")
	}
	c, err := license.Verify(*e.ring, strings.TrimSpace(token))
	if errors.Is(err, license.ErrUnknownKey) {
		return Entitlements{}, ErrLicenseUnknownKey
	}
	if err != nil {
		return Entitlements{}, err
	}
	// Matched against the instance URL and the request host, so another deployment's license can't be installed.
	if ok, _ := e.bindingResult(&c, requestHost); !ok {
		return Entitlements{}, ErrLicenseBindingMismatch
	}
	row := models.License{
		LicenseID: c.LicenseID, Edition: c.Edition, Token: strings.TrimSpace(token),
		Customer: c.Customer, NotBefore: c.NotBefore, NotAfter: c.NotAfter, GraceDays: c.GraceDays,
	}
	err = e.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("1 = 1").Delete(&models.License{}).Error; err != nil {
			return err
		}
		return tx.Create(&row).Error
	})
	if err != nil {
		return Entitlements{}, err
	}
	// Ongoing enforcement has no request host, so a mismatching configured URL surfaces now.
	ok, reason := e.bindingResult(&c, "")
	e.mu.Lock()
	e.claims = &c
	e.bindMismatch = !ok
	e.bindReason = reason
	e.unknownKID = ""
	e.mu.Unlock()
	return e.Entitlements(), nil
}

func (e *impl) Remove(_ context.Context) error {
	if err := e.db.Where("1 = 1").Delete(&models.License{}).Error; err != nil {
		return err
	}
	e.mu.Lock()
	e.claims = nil
	e.bindMismatch = false
	e.bindReason = ""
	e.unknownKID = ""
	e.mu.Unlock()
	return nil
}
