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

package route

import (
	"context"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/mwcatalog"
	"github.com/miabi-io/miabi/internal/proxy"
)

type Flow struct {
	Route    FlowRoute        `json:"route"`
	App      FlowApp          `json:"app"`
	Hosts    []FlowHost       `json:"hosts"`
	TLS      FlowTLS          `json:"tls"`
	Gateway  FlowGateway      `json:"gateway"`
	Chain    []FlowMiddleware `json:"chain"`
	Siblings []FlowSibling    `json:"siblings"`
	Backends []FlowBackend    `json:"backends"`
	Canary   *FlowCanary      `json:"canary,omitempty"`
}

// FlowCanary is where the rollout stands and what it does next.
type FlowCanary struct {
	Mode            string     `json:"mode"`
	Weight          int        `json:"weight"`
	Paused          bool       `json:"paused"`
	PauseReason     string     `json:"pause_reason,omitempty"`
	GuardOff        bool       `json:"guard_off"`
	StepWeight      int        `json:"step_weight"`
	IntervalSeconds int        `json:"interval_seconds"`
	NextStepAt      *time.Time `json:"next_step_at,omitempty"`
	NextWeight      int        `json:"next_weight"`
	// PromotesNext says the next automatic step reaches 100% and promotes the canary to stable.
	PromotesNext bool `json:"promotes_next"`
}

type FlowRoute struct {
	ID                uint     `json:"id"`
	Name              string   `json:"name"`
	DisplayName       string   `json:"display_name,omitempty"`
	Status            string   `json:"status"`
	StatusReason      string   `json:"status_reason,omitempty"`
	Enabled           bool     `json:"enabled"`
	Generated         bool     `json:"generated"`
	Path              string   `json:"path"`
	Rewrite           string   `json:"rewrite,omitempty"`
	Methods           []string `json:"methods"`
	ExploitProtection bool     `json:"exploit_protection"`
	HasAdvancedConfig bool     `json:"has_advanced_config"`
	// Serving is whether the gateway answers for the route now; ServingReason says why not.
	Serving       bool            `json:"serving"`
	ServingReason string          `json:"serving_reason,omitempty"`
	Suspended     bool            `json:"suspended"`
	Maintenance   FlowMaintenance `json:"maintenance"`
}

type FlowMaintenance struct {
	Enabled    bool `json:"enabled"`
	StatusCode int  `json:"status_code"`
	HasMessage bool `json:"has_message"`
	HasHTML    bool `json:"has_html"`
}

type FlowApp struct {
	ID          uint   `json:"id"`
	Name        string `json:"name"`
	Status      string `json:"status"`
	RuntimeKind string `json:"runtime_kind"`
	Port        int    `json:"port"`
	Scheme      string `json:"scheme"`
	Deployed    bool   `json:"deployed"`
}

type FlowHost struct {
	Host       string `json:"host"`
	Domain     string `json:"domain,omitempty"`
	DomainID   uint   `json:"domain_id,omitempty"`
	Registered bool   `json:"registered"`
	Verified   bool   `json:"verified"`
	Banned     bool   `json:"banned"`
	// External is a generated host under the cluster's external-access domain, which no workspace domain gates.
	External bool `json:"external,omitempty"`
	// CertCovers is set only for a stored certificate: whether its names cover this host.
	CertCovers *bool `json:"cert_covers,omitempty"`
}

type FlowTLS struct {
	// Mode is acme (issued by the gateway), custom (a workspace certificate), domain (its domain's certificate), external (the cluster's generated-URL certificate) or none.
	Mode            string     `json:"mode"`
	Provider        string     `json:"provider,omitempty"`
	CertificateID   *uint      `json:"certificate_id,omitempty"`
	CertificateName string     `json:"certificate_name,omitempty"`
	NotAfter        *time.Time `json:"not_after,omitempty"`
	Domain          string     `json:"domain,omitempty"`
	// Note says why a domain certificate was not inherited.
	Note string `json:"note,omitempty"`
}

type FlowGateway struct {
	// Kind is platform (the control plane's gateway), cluster (a cluster's own gateway) or edge (a node's gateway).
	Kind       string `json:"kind"`
	ServerID   uint   `json:"server_id,omitempty"`
	ServerName string `json:"server_name,omitempty"`
	Cluster    string `json:"cluster,omitempty"`
}

type FlowMiddleware struct {
	ID          uint     `json:"id,omitempty"`
	Name        string   `json:"name"`
	Type        string   `json:"type,omitempty"`
	DisplayName string   `json:"display_name,omitempty"`
	Category    string   `json:"category,omitempty"`
	EarlyStatus []int    `json:"early_status"`
	Paths       []string `json:"paths"`
	// Missing means the route names a middleware the workspace no longer has; the gateway skips it.
	Missing bool `json:"missing,omitempty"`
}

type FlowSibling struct {
	RouteID     uint     `json:"route_id"`
	Name        string   `json:"name"`
	DisplayName string   `json:"display_name,omitempty"`
	Path        string   `json:"path"`
	AppID       uint     `json:"app_id"`
	AppName     string   `json:"app_name,omitempty"`
	SharedHosts []string `json:"shared_hosts"`
	// Relation: narrower (it wins under its longer path), broader (this route wins under its path), separate.
	Relation string `json:"relation"`
}

// FlowBackend is one release; the gateway may see it as several backends, one per container replica.
type FlowBackend struct {
	Role string `json:"role"`
	// Endpoint is empty when the gateway addresses each replica itself.
	Endpoint string `json:"endpoint"`
	// Weight is the release's share of the traffic in percent.
	Weight int `json:"weight"`
	// Balancer spreads requests over the replicas: gateway, swarm, or empty for a single container.
	Balancer  string                   `json:"balancer,omitempty"`
	Replicas  []models.ReleaseReplica  `json:"replicas,omitempty"`
	Match     []models.CanaryMatchRule `json:"match,omitempty"`
	Exclusive bool                     `json:"exclusive,omitempty"`
	Priority  int                      `json:"priority,omitempty"`
	Release   *FlowRelease             `json:"release,omitempty"`
	Health    *models.ReleaseHealth    `json:"health,omitempty"`
}

type FlowRelease struct {
	ID        uint      `json:"id"`
	Version   int       `json:"version"`
	Image     string    `json:"image"`
	ImageTag  string    `json:"image_tag,omitempty"`
	Digest    string    `json:"digest,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// ReleaseHealthReader reports a release's runtime state. Implemented by services/application.
type ReleaseHealthReader interface {
	ReleaseHealth(ctx context.Context, app *models.Application, rel *models.Release) models.ReleaseHealth
}

// SetReleaseHealth wires live replica state into Flow (nil-safe; nil = backends carry no health).
func (s *Service) SetReleaseHealth(r ReleaseHealthReader) { s.health = r }

// Flow builds from the same pieces SyncWorkspaceProxy renders, so the drawing matches what the gateway was given.
func (s *Service) Flow(ctx context.Context, workspaceID, id uint) (*Flow, error) {
	rt, err := s.routes.FindInWorkspace(workspaceID, id)
	if err != nil {
		return nil, ErrNotFound
	}
	app, err := s.apps.FindByID(rt.ApplicationID)
	if err != nil {
		return nil, err
	}
	s.loadReplicas(app)
	in := flowInput{
		rt: rt, app: app, domains: s.workspaceDomains(workspaceID), gated: s.domains != nil,
		privileged: s.privileged(workspaceID), suspended: s.suspended != nil && s.suspended(workspaceID),
		gateway: s.flowGateway(app), releases: map[uint]*models.Release{},
	}
	in.tls, in.cert = s.flowTLS(rt, app, in.domains)
	if len(rt.Middlewares) > 0 {
		if in.middlewares, err = s.middlewares.ListByWorkspace(workspaceID); err != nil {
			return nil, err
		}
	}
	if in.routes, err = s.routes.ListByWorkspace(workspaceID); err != nil {
		return nil, err
	}
	in.appNames = s.appNames(workspaceID)
	for _, relID := range []*uint{app.CurrentReleaseID, app.CanaryReleaseID} {
		if relID != nil {
			if r, err := s.releases.FindByID(*relID); err == nil {
				in.releases[r.ID] = r
			}
		}
	}
	if s.health != nil {
		in.health = func(rel *models.Release) *models.ReleaseHealth {
			h := s.health.ReleaseHealth(ctx, app, rel)
			return &h
		}
	}
	return buildFlow(in), nil
}

type flowInput struct {
	rt          *models.Route
	app         *models.Application
	domains     []models.Domain
	gated       bool
	privileged  bool
	suspended   bool
	tls         FlowTLS
	cert        *models.Certificate
	gateway     FlowGateway
	middlewares []models.Middleware
	routes      []models.Route
	appNames    map[uint]string
	releases    map[uint]*models.Release
	health      func(rel *models.Release) *models.ReleaseHealth
}

func buildFlow(in flowInput) *Flow {
	rt, app := in.rt, in.app
	port := routePort(rt, app)
	f := &Flow{
		Route: FlowRoute{
			ID: rt.ID, Name: rt.Name, DisplayName: rt.DisplayName, Status: string(rt.Status), StatusReason: rt.StatusReason,
			Enabled: rt.Enabled, Generated: rt.Generated, Path: defaultPath(rt.Path), Rewrite: rt.Rewrite,
			Methods: nonNil(rt.Methods), ExploitProtection: rt.ExploitProtection,
			HasAdvancedConfig: strings.TrimSpace(rt.AdvancedConfig) != "",
			Suspended:         in.suspended,
			Maintenance: FlowMaintenance{
				Enabled: rt.Maintenance.Enabled, StatusCode: rt.Maintenance.StatusCode,
				HasMessage: rt.Maintenance.Message != "", HasHTML: rt.Maintenance.HTML != "",
			},
		},
		App: FlowApp{
			ID: app.ID, Name: app.Name, Status: string(app.Status), RuntimeKind: string(app.RuntimeKind),
			Port: port, Scheme: portScheme(app, port), Deployed: app.CurrentReleaseID != nil,
		},
		Hosts:    []FlowHost{},
		TLS:      in.tls,
		Gateway:  in.gateway,
		Chain:    flowChain(rt.Middlewares, in.middlewares),
		Siblings: flowSiblings(rt, in.routes, in.appNames),
		Backends: flowBackends(app, port, in.releases, in.health),
	}
	f.Canary = flowCanary(app)
	if f.Route.Maintenance.Enabled && f.Route.Maintenance.StatusCode == 0 {
		f.Route.Maintenance.StatusCode = 503
	}
	serve, _, reason := routeServeState(rt, in.domains, in.gated, in.privileged)
	if serve && !f.App.Deployed {
		serve, reason = false, "app not deployed"
	}
	f.Route.Serving, f.Route.ServingReason = serve, reason

	if in.cert != nil {
		f.TLS.CertificateName = in.cert.Name
		na := in.cert.NotAfter
		f.TLS.NotAfter = &na
	}
	for _, h := range rt.Hosts {
		h = strings.ToLower(strings.TrimSpace(h))
		if h == "" {
			continue
		}
		fh := FlowHost{Host: h, External: rt.Generated}
		if d := matchDomain(h, in.domains); d != nil && !rt.Generated {
			fh.Domain, fh.DomainID, fh.Registered, fh.Verified, fh.Banned = d.Name, d.ID, true, d.Verified, d.Banned
		}
		if in.cert != nil {
			covers := in.cert.Covers(h)
			fh.CertCovers = &covers
		}
		f.Hosts = append(f.Hosts, fh)
	}
	return f
}

// Same fallbacks as the worker's ramp, which tolerates zero values on older rows.
func flowCanary(app *models.Application) *FlowCanary {
	if app.CanaryReleaseID == nil {
		return nil
	}
	step := app.CanaryStepWeight
	if step < 1 || step > 99 {
		step = 20
	}
	interval := app.CanaryStepIntervalSeconds
	if interval < 10 {
		interval = 60
	}
	next := app.CanaryWeight + step
	if next > 100 {
		next = 100
	}
	mode := string(app.CanaryMode)
	if mode == "" {
		mode = string(models.CanaryModeAuto)
	}
	return &FlowCanary{
		Mode: mode, Weight: app.CanaryWeight, Paused: app.CanaryPausedAt != nil, PauseReason: app.CanaryPauseReason,
		GuardOff: app.CanaryGuardOff, StepWeight: step, IntervalSeconds: interval,
		NextStepAt: app.CanaryNextStepAt, NextWeight: next, PromotesNext: next >= 100,
	}
}

func nonNil(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

func (s *Service) flowTLS(rt *models.Route, app *models.Application, domains []models.Domain) (FlowTLS, *models.Certificate) {
	switch {
	case rt.TLSMode == models.RouteTLSNone:
		return FlowTLS{Mode: "none"}, nil
	case rt.Generated && s.externalCerts != nil:
		if _, _, ok := s.externalCerts.ExternalCertificatePair(app.ClusterID); ok {
			return FlowTLS{Mode: "external"}, nil
		}
	}
	ch := s.resolveCert(rt, domains, certCache{})
	switch ch.source {
	case CertFromRoute:
		return FlowTLS{Mode: "custom", CertificateID: rt.CertificateID}, ch.cert
	case CertFromDomain:
		id := ch.cert.ID
		return FlowTLS{Mode: "domain", CertificateID: &id, Domain: ch.domain}, ch.cert
	}
	return FlowTLS{Mode: "acme", Provider: rt.TLSProvider, Note: ch.note}, nil
}

func (s *Service) flowGateway(app *models.Application) FlowGateway {
	if c, ok := s.clusterGateway(app.ClusterID); ok {
		g := FlowGateway{Kind: "cluster", ServerID: c.IngressNode(), Cluster: c.DisplayName}
		if g.Cluster == "" {
			g.Cluster = c.Name
		}
		if srv, err := s.servers.FindByID(g.ServerID); err == nil {
			g.ServerName = srv.Name
		}
		return g
	}
	if id, ok := s.gatewayServer(app); ok {
		g := FlowGateway{Kind: "edge", ServerID: id}
		if srv, err := s.servers.FindByID(id); err == nil {
			g.ServerName = srv.Name
		}
		return g
	}
	return FlowGateway{Kind: "platform"}
}

// Rules are read for non-secret keys only (permanent, statusCode); nothing of a rule is returned.
func flowChain(names []string, mws []models.Middleware) []FlowMiddleware {
	out := []FlowMiddleware{}
	byName := make(map[string]*models.Middleware, len(mws))
	for i := range mws {
		byName[mws[i].Name] = &mws[i]
	}
	for _, n := range names {
		m, ok := byName[n]
		if !ok {
			out = append(out, FlowMiddleware{Name: n, Missing: true, EarlyStatus: []int{}, Paths: []string{}})
			continue
		}
		fm := FlowMiddleware{ID: m.ID, Name: n, Type: m.Type, EarlyStatus: mwcatalog.EarlyStatusOf(m.Type, m.Rule), Paths: nonNil(m.Paths)}
		if d, ok := mwcatalog.Get(m.Type); ok {
			fm.DisplayName, fm.Category = d.DisplayName, string(d.Category)
		}
		if fm.EarlyStatus == nil {
			fm.EarlyStatus = []int{}
		}
		out = append(out, fm)
	}
	return out
}

func flowSiblings(rt *models.Route, routes []models.Route, appNames map[uint]string) []FlowSibling {
	out := []FlowSibling{}
	mine := map[string]bool{}
	for _, h := range rt.Hosts {
		if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
			mine[h] = true
		}
	}
	myPath := defaultPath(rt.Path)
	for i := range routes {
		o := &routes[i]
		if o.ID == rt.ID {
			continue
		}
		var shared []string
		for _, h := range o.Hosts {
			if h = strings.ToLower(strings.TrimSpace(h)); mine[h] {
				shared = append(shared, h)
			}
		}
		if len(shared) == 0 {
			continue
		}
		p := defaultPath(o.Path)
		out = append(out, FlowSibling{
			RouteID: o.ID, Name: o.Name, DisplayName: o.DisplayName, Path: p,
			AppID: o.ApplicationID, AppName: appNames[o.ApplicationID], SharedHosts: shared,
			Relation: pathRelation(myPath, p),
		})
	}
	return out
}

func (s *Service) appNames(workspaceID uint) map[uint]string {
	out := map[uint]string{}
	apps, err := s.apps.ListByWorkspace(workspaceID)
	if err != nil {
		return out
	}
	for i := range apps {
		out[apps[i].ID] = apps[i].Name
	}
	return out
}

// pathRelation says which of two routes on one host wins where; the gateway picks the longest matching prefix.
func pathRelation(mine, other string) string {
	switch {
	case len(other) > len(mine) && underPath(other, mine):
		return "narrower"
	case len(mine) > len(other) && underPath(mine, other):
		return "broader"
	}
	return "separate"
}

func underPath(p, prefix string) bool {
	prefix = path.Clean("/" + prefix)
	p = path.Clean("/" + p)
	return prefix == "/" || p == prefix || strings.HasPrefix(p, prefix+"/")
}

const (
	BalancerGateway = "gateway"
	BalancerSwarm   = "swarm"
)

func flowBackends(app *models.Application, port int, releases map[uint]*models.Release, health func(*models.Release) *models.ReleaseHealth) []FlowBackend {
	out := []FlowBackend{}
	if app.CurrentReleaseID == nil {
		return out
	}
	rendered := gatewayBackends(app, port)
	stableN := max(len(app.ReplicaAliases), 1)
	add := func(role string, weight int, relID *uint, group []proxy.Backend) {
		fb := FlowBackend{Role: role, Weight: weight}
		if role == "canary" {
			fb.Exclusive, fb.Priority = group[0].Exclusive, group[0].Priority
			for _, m := range group[0].Match {
				fb.Match = append(fb.Match, models.CanaryMatchRule{Source: m.Source, Name: m.Name, Operator: m.Operator, Value: m.Value})
			}
		}
		var rel *models.Release
		if relID != nil {
			rel = releases[*relID]
		}
		if rel != nil {
			fb.Release = &FlowRelease{ID: rel.ID, Version: rel.Version, Image: rel.Image, ImageTag: rel.ImageTag, Digest: rel.Digest, CreatedAt: rel.CreatedAt}
		}
		if health != nil {
			fb.Health = health(rel)
		}
		flowReplicas(&fb, app, group)
		out = append(out, fb)
	}
	if len(rendered) <= stableN {
		add("stable", 100, app.CurrentReleaseID, rendered)
		return out
	}
	w := min(max(app.CanaryWeight, 0), 100)
	add("stable", 100-w, app.CurrentReleaseID, rendered[:stableN])
	add("canary", w, app.CanaryReleaseID, rendered[stableN:])
	return out
}

func flowReplicas(fb *FlowBackend, app *models.Application, group []proxy.Backend) {
	if len(group) == 1 {
		fb.Endpoint = group[0].Endpoint
	}
	if fb.Health == nil || len(fb.Health.Replicas) == 0 {
		return
	}
	fb.Replicas = slices.Clone(fb.Health.Replicas)
	if app.RuntimeKind == models.RuntimeService {
		fb.Balancer = BalancerSwarm
		return
	}
	fb.Balancer = BalancerGateway
	for i := range fb.Replicas {
		r := &fb.Replicas[i]
		for _, b := range group {
			if u, err := url.Parse(b.Endpoint); err == nil && r.Alias != "" && u.Hostname() == r.Alias {
				r.Serving, r.Endpoint = true, b.Endpoint
			}
		}
	}
}
