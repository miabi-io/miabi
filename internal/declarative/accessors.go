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

package declarative

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Location is the location the app names, or "" when it names none.
func (a *ApplicationSpec) Location() string {
	if a == nil || a.Placement == nil {
		return ""
	}
	return a.Placement.Location
}

func (a *ApplicationSpec) NodeName() string {
	if a == nil || a.Placement == nil {
		return ""
	}
	return strings.TrimSpace(a.Placement.Node)
}

// Constraints are the app's Swarm placement constraints; nil when unstated, empty when cleared.
func (a *ApplicationSpec) Constraints() []string {
	if a == nil || a.Placement == nil {
		return nil
	}
	return a.Placement.Constraints
}

// Runtime is the runtime the app names, else service when it asks for a service-only setting, else "".
func (a *ApplicationSpec) Runtime() string {
	if a == nil {
		return ""
	}
	if a.Deployment != nil && a.Deployment.Runtime != "" {
		return a.Deployment.Runtime
	}
	if a.ImpliedServiceBy() != "" {
		return "service"
	}
	return ""
}

// ImpliedServiceBy names the setting that makes an app without a stated runtime a service, or "" when none does.
func (a *ApplicationSpec) ImpliedServiceBy() string {
	switch {
	case a == nil || (a.Deployment != nil && a.Deployment.Runtime != ""):
		return ""
	case a.Replicas() > 1:
		return "deployment.replicas: " + strconv.Itoa(a.Replicas())
	case a.Update() != nil:
		return "deployment.update"
	case len(a.Constraints()) > 0:
		return "placement.constraints"
	}
	return ""
}

// Replicas is the replica count the app names, or 0 when it names none.
func (a *ApplicationSpec) Replicas() int {
	if a == nil || a.Deployment == nil {
		return 0
	}
	return a.Deployment.Replicas
}

// Strategy is the rollout strategy the app names, or "" when it names none.
func (a *ApplicationSpec) Strategy() string {
	if a == nil || a.Deployment == nil {
		return ""
	}
	return a.Deployment.Strategy
}

// Update is the service rollout tuning, or nil when unstated.
func (a *ApplicationSpec) Update() *UpdateSpec {
	if a == nil || a.Deployment == nil {
		return nil
	}
	return a.Deployment.Update
}

// RunAsUser is the account the container runs as, or "" for the image's own.
func (a *ApplicationSpec) RunAsUser() string {
	if a == nil || a.Security == nil {
		return ""
	}
	return a.Security.RunAsUser
}

// ReadOnlyRootFilesystem reports whether the container's root filesystem is read-only.
func (a *ApplicationSpec) ReadOnlyRootFilesystem() bool {
	return a != nil && a.Security != nil && a.Security.ReadOnlyRootFilesystem
}

// NoNewPrivileges reports whether the app asks for no-new-privileges.
func (a *ApplicationSpec) NoNewPrivileges() bool {
	return a != nil && a.Security != nil && a.Security.NoNewPrivileges != nil && *a.Security.NoNewPrivileges
}

// AddCapabilities are the capabilities the app is granted.
func (a *ApplicationSpec) AddCapabilities() []string {
	if a == nil || a.Security == nil || a.Security.Capabilities == nil {
		return nil
	}
	return a.Security.Capabilities.Add
}

// DropCapabilities are the capabilities the app drops.
func (a *ApplicationSpec) DropCapabilities() []string {
	if a == nil || a.Security == nil || a.Security.Capabilities == nil {
		return nil
	}
	return a.Security.Capabilities.Drop
}

// Devices are the host devices exposed to the app.
func (a *ApplicationSpec) Devices() []string {
	if a == nil || a.Security == nil {
		return nil
	}
	return a.Security.Devices
}

// Location is the location the stack names, or "".
func (s *StackSpec) Location() string {
	if s == nil || s.Placement == nil {
		return ""
	}
	return s.Placement.Location
}

// Location is the location the database names, or "".
func (d *DatabaseSpec) Location() string {
	if d == nil || d.Placement == nil {
		return ""
	}
	return d.Placement.Location
}

// Location is the location the database instance names, or "".
func (d *DatabaseInstanceSpec) Location() string {
	if d == nil || d.Placement == nil {
		return ""
	}
	return d.Placement.Location
}

func (d *DatabaseInstanceSpec) NodeName() string {
	if d == nil || d.Placement == nil {
		return ""
	}
	return strings.TrimSpace(d.Placement.Node)
}

func (d *DatabaseSpec) NodeName() string {
	if d == nil || d.Placement == nil {
		return ""
	}
	return strings.TrimSpace(d.Placement.Node)
}

// UnmarshalYAML reads {type, name}, or the bare auto|dedicated|shared string the field held before it became one.
func (i *DatabaseInstanceRef) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		*i = DatabaseInstanceRef{Type: n.Value}
		return nil
	}
	type plain DatabaseInstanceRef
	return decodeSpec(n, (*plain)(i))
}

// MarshalYAML writes the string form when no instance is named, so existing manifests round-trip unchanged.
func (i DatabaseInstanceRef) MarshalYAML() (any, error) {
	if i.Name == "" {
		return i.Type, nil
	}
	type plain DatabaseInstanceRef
	return plain(i), nil
}

func (i DatabaseInstanceRef) MarshalJSON() ([]byte, error) {
	if i.Name == "" {
		return json.Marshal(i.Type)
	}
	type plain DatabaseInstanceRef
	return json.Marshal(plain(i))
}

func (i *DatabaseInstanceRef) UnmarshalJSON(b []byte) error {
	var mode string
	if err := json.Unmarshal(b, &mode); err == nil {
		*i = DatabaseInstanceRef{Type: mode}
		return nil
	}
	type plain DatabaseInstanceRef
	return json.Unmarshal(b, (*plain)(i))
}

func (i DatabaseInstanceRef) IsZero() bool { return i == DatabaseInstanceRef{} }

// On reports whether the block declares a schedule; enabled: false and an absent block both read false.
func (b *BackupScheduleSpec) On() bool { return b != nil && (b.Enabled == nil || *b.Enabled) }

// On reports whether the block declares a schedule; enabled: false and an absent block both read false.
func (r *RecoveryPointsSpec) On() bool { return r != nil && (r.Enabled == nil || *r.Enabled) }

// ScheduleOrDefault is the declared schedule, daily when the block names none.
func ScheduleOrDefault(s string) string {
	if s == "" {
		return SchedulePresetDaily
	}
	return s
}

func (r *RetentionSpec) KeepOr0() int {
	if r == nil {
		return 0
	}
	return r.Keep
}

func (r *RetentionSpec) DaysOr0() int {
	if r == nil {
		return 0
	}
	return r.Days
}

// Location is the location the volume names, or "".
func (v *VolumeSpec) Location() string {
	if v == nil || v.Placement == nil {
		return ""
	}
	return v.Placement.Location
}

func (v *VolumeSpec) NodeName() string {
	if v == nil || v.Placement == nil {
		return ""
	}
	return strings.TrimSpace(v.Placement.Node)
}

// MemoryBytes parses the memory limit into bytes; empty or "0" is unlimited.
func (r *DatabaseResourcesSpec) MemoryBytes() (int64, error) {
	return (&ResourceSpec{Memory: r.Memory}).MemoryBytes()
}

// NanoCPUs parses the CPU limit into nano-CPUs; empty or "0" is unlimited.
func (r *DatabaseResourcesSpec) NanoCPUs() (int64, error) {
	return (&ResourceSpec{CPU: r.CPU}).NanoCPUs()
}

// UnmarshalYAML reads the block, or the bare string the field held before it became one.
func (p *DatabasePlacementSpec) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		p.legacyInstance = n.Value
		return nil
	}
	type plain DatabasePlacementSpec
	return decodeSpec(n, (*plain)(p))
}

// UnmarshalYAML reads the block, or the bare acme|custom|off string the field held before it became one.
func (t *RouteTLSSpec) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		t.legacyMode = n.Value
		return nil
	}
	type plain RouteTLSSpec
	return decodeSpec(n, (*plain)(t))
}

// UnmarshalYAML reads the block, or the bare acme|custom string the field held before it became one.
func (t *DomainTLSSpec) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		t.Mode = n.Value
		return nil
	}
	type plain DomainTLSSpec
	return decodeSpec(n, (*plain)(t))
}

// TLSMode is acme or custom; a certificate implies custom.
func (d *DomainSpec) TLSMode() string {
	if d.TLS != nil && d.TLS.Mode != "" {
		return d.TLS.Mode
	}
	if d.TLSCertificate() != "" {
		return "custom"
	}
	return "acme"
}

func (d *DomainSpec) TLSCertificate() string {
	if d == nil || d.TLS == nil {
		return ""
	}
	return d.TLS.Certificate
}

// DomainTLSOf builds the block a stored domain exports as; acme, the default, exports as none.
func DomainTLSOf(mode, certificate string) *DomainTLSSpec {
	if certificate != "" {
		return &DomainTLSSpec{Certificate: certificate}
	}
	if mode == "" || mode == "acme" {
		return nil
	}
	return &DomainTLSSpec{Mode: mode}
}

// AutoRenew defaults to true.
func (a *CertificateACMESpec) AutoRenewOn() bool {
	return a.AutoRenew == nil || *a.AutoRenew
}

// Source is acme or import.
func (c *CertificateSpec) Source() string {
	if c != nil && c.ACME != nil {
		return "acme"
	}
	return "import"
}

// Names are what the certificate is for: the ACME names it requests, or the imported leaf's CN and SANs.
func (c *CertificateSpec) Names() []string {
	switch {
	case c == nil:
		return nil
	case c.ACME != nil:
		return ACMENames(c.ACME.Domain, c.ACME.Wildcard)
	case c.Import != nil:
		leaf, err := leafOf(c.Import.Certificate)
		if err != nil {
			return nil
		}
		return append([]string{leaf.Subject.CommonName}, leaf.DNSNames...)
	}
	return nil
}

// ACMENames matches what managed issuance requests, so both sides of a diff agree.
func ACMENames(domain string, wildcard bool) []string {
	names := []string{domain}
	if wildcard {
		names = append(names, "*."+domain)
	}
	return names
}

// TLSMode is acme, custom or off, read from the block or its old string form.
func (r *RouteSpec) TLSMode() string {
	if r.TLS != nil {
		if r.TLS.Enabled != nil && !*r.TLS.Enabled {
			return "off"
		}
		if r.TLS.legacyMode != "" {
			return r.TLS.legacyMode
		}
	}
	if r.TLSCertificate() != "" {
		return "custom"
	}
	return "acme"
}

// TLSCertificate is the imported certificate the route serves, or "".
func (r *RouteSpec) TLSCertificate() string {
	if r.TLS != nil && r.TLS.Certificate != "" {
		return r.TLS.Certificate
	}
	return r.DeprecatedCertificate
}

// TLSProvider is the gateway certificate provider for an ACME route, or "" for the default.
func (r *RouteSpec) TLSProvider() string {
	if r.TLS != nil && r.TLS.Provider != "" {
		return r.TLS.Provider
	}
	return r.DeprecatedTLSProvider
}

// IsZero lets omitempty drop an unset port.
func (p RoutePort) IsZero() bool { return p.Number == 0 && p.Name == "" }

func (p RoutePort) String() string {
	if p.Name != "" {
		return p.Name
	}
	return strconv.Itoa(p.Number)
}

func (p *RoutePort) set(v string) {
	// A quoted number is still a number, so "8080" never becomes a port name.
	if n, err := strconv.Atoi(v); err == nil {
		p.Number, p.Name = n, ""
		return
	}
	p.Number, p.Name = 0, v
}

func (p *RoutePort) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode {
		return fmt.Errorf("line %d: port must be a number or a port name", n.Line)
	}
	p.set(n.Value)
	return nil
}

func (p RoutePort) MarshalYAML() (any, error) {
	if p.Name != "" {
		return p.Name, nil
	}
	return p.Number, nil
}

func (p *RoutePort) UnmarshalJSON(b []byte) error {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	switch x := v.(type) {
	case float64:
		p.Number, p.Name = int(x), ""
	case string:
		p.set(x)
	case nil:
		*p = RoutePort{}
	default:
		return fmt.Errorf("port must be a number or a port name")
	}
	return nil
}

func (p RoutePort) MarshalJSON() ([]byte, error) {
	if p.Name != "" {
		return json.Marshal(p.Name)
	}
	return json.Marshal(p.Number)
}

// RouteTLSOf builds the block a stored route exports as, from its acme|custom|off mode.
func RouteTLSOf(mode, provider, certificate string) *RouteTLSSpec {
	switch mode {
	case "off":
		off := false
		return &RouteTLSSpec{Enabled: &off}
	case "custom":
		if certificate == "" {
			// Keeps the live mode visible to the plan when the certificate was deleted.
			return &RouteTLSSpec{legacyMode: "custom"}
		}
		return &RouteTLSSpec{Certificate: certificate}
	}
	if provider != "" {
		return &RouteTLSSpec{Provider: provider}
	}
	return nil
}

// ValidPortName refuses a digit-only name, which a Route would read as a port number.
func ValidPortName(name string) bool {
	return len(name) <= 63 && portNameRe.MatchString(name) && !isDigits(name)
}

// BuildMethod is "" for auto.
func (s *SourceSpec) BuildMethod() string {
	if s == nil || s.Build == nil {
		return ""
	}
	return s.Build.Method
}

func (s *SourceSpec) dockerfile() *DockerfileBuildSpec {
	if s == nil || s.Build == nil || s.Build.Dockerfile == nil {
		return &DockerfileBuildSpec{}
	}
	return s.Build.Dockerfile
}

func (s *SourceSpec) buildpack() *BuildpackBuildSpec {
	if s == nil || s.Build == nil || s.Build.Buildpack == nil {
		return &BuildpackBuildSpec{}
	}
	return s.Build.Buildpack
}

func (s *SourceSpec) DockerfileFile() string       { return s.dockerfile().File }
func (s *SourceSpec) BuildTarget() string          { return s.dockerfile().Target }
func (s *SourceSpec) BuildArgs() map[string]string { return s.dockerfile().Args }
func (s *SourceSpec) Builder() string              { return s.buildpack().Builder }
func (s *SourceSpec) Buildpacks() []string         { return s.buildpack().Buildpacks }
func (s *SourceSpec) BuildpackEnv() map[string]string {
	return s.buildpack().Env
}
