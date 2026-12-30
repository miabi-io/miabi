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

// Package dockerimport adopts unmanaged Docker resources in place, without tearing down what is running.
package dockerimport

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/miabi-io/miabi/internal/services/placement"

	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/application"
	"github.com/miabi-io/miabi/internal/services/secpolicy"
	"github.com/miabi-io/miabi/internal/services/stack"
	"github.com/miabi-io/miabi/internal/slug"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/gorm"
)

// Clients resolves a node's Docker client (local or remote agent).
type Clients interface {
	For(serverID uint) (docker.Client, error)
	LocalID() uint
	// SelfContainerID is Miabi's own container on the node, or "" when unknown; see platformComposeProject.
	SelfContainerID(serverID uint) string
}

// Service implements discovery + import of pre-existing Docker resources.
type Service struct {
	clients      Clients
	apps         *application.Service
	stacks       *stack.Service
	appRepo      *repositories.ApplicationRepository
	releases     *repositories.ReleaseRepository
	deployments  *repositories.DeploymentRepository
	volumes      *repositories.VolumeRepository
	networks     *repositories.NetworkRepository
	stackRepo    *repositories.StackRepository
	portBindings *repositories.PortBindingRepository
	portPolicy   PortsPolicy
	placer       Placer
	now          func() time.Time
}

type Placer interface {
	Place(req placement.Request) (placement.Result, error)
}

// SetPlacer wires the location check (nil-safe; nil imports into any workspace, as before locations existed).
func (s *Service) SetPlacer(p Placer) { s.placer = p }

type PortsPolicy interface {
	PortsView(workspaceID uint) secpolicy.PortsPolicyView
}

// SetPortPolicy wires the host-port policy, used only to warn: admin import is exempt.
func (s *Service) SetPortPolicy(p PortsPolicy) { s.portPolicy = p }

func NewService(
	clients Clients,
	apps *application.Service,
	stacks *stack.Service,
	appRepo *repositories.ApplicationRepository,
	releases *repositories.ReleaseRepository,
	deployments *repositories.DeploymentRepository,
	volumes *repositories.VolumeRepository,
	networks *repositories.NetworkRepository,
	stackRepo *repositories.StackRepository,
	portBindings *repositories.PortBindingRepository,
) *Service {
	return &Service{
		clients: clients, apps: apps, stacks: stacks, appRepo: appRepo,
		releases: releases, deployments: deployments, volumes: volumes,
		networks: networks, stackRepo: stackRepo, portBindings: portBindings, now: time.Now,
	}
}

// systemNetworks are Docker's built-in networks, never importable.
var systemNetworks = map[string]bool{"bridge": true, "host": true, "none": true}

// Importable is a node's set of adoptable (unmanaged) resources.
type Importable struct {
	Containers []ImportableContainer `json:"containers"`
	Volumes    []ImportableVolume    `json:"volumes"`
	Networks   []ImportableNetwork   `json:"networks"`
}

type ImportableContainer struct {
	ID              string               `json:"id"`
	Name            string               `json:"name"`
	Image           string               `json:"image"`
	Tag             string               `json:"tag"`
	State           string               `json:"state"`
	Ports           []docker.PortMapping `json:"ports,omitempty"`
	EnvCount        int                  `json:"env_count"`
	SecretEnvKeys   []string             `json:"secret_env_keys,omitempty"`
	Volumes         []string             `json:"volumes,omitempty"` // referenced Docker volume names
	SkippedMounts   []string             `json:"skipped_mounts,omitempty"`
	Networks        []string             `json:"networks,omitempty"` // attached network names (non-system)
	RestartPolicy   string               `json:"restart_policy"`
	MemoryBytes     int64                `json:"memory_bytes"`
	NanoCPUs        int64                `json:"nano_cpus"`
	Command         []string             `json:"command,omitempty"`
	Entrypoint      []string             `json:"entrypoint,omitempty"`
	ComposeProject  string               `json:"compose_project,omitempty"`
	ComposeService  string               `json:"compose_service,omitempty"`
	SuggestedName   string               `json:"suggested_name"`
	AlreadyImported bool                 `json:"already_imported"`
}

type ImportableVolume struct {
	Name            string   `json:"name"`
	Driver          string   `json:"driver"`
	UsedBy          []string `json:"used_by,omitempty"`
	AlreadyImported bool     `json:"already_imported"`
}

type ImportableNetwork struct {
	Name            string   `json:"name"`
	Driver          string   `json:"driver"`
	UsedBy          []string `json:"used_by,omitempty"`
	AlreadyImported bool     `json:"already_imported"`
}

func (s *Service) Discover(ctx context.Context, serverID uint) (*Importable, error) {
	dc, err := s.clients.For(serverID)
	if err != nil {
		return nil, err
	}
	containers, err := dc.ListContainers(ctx, true)
	if err != nil {
		return nil, fmt.Errorf("list containers: %w", err)
	}
	dockerVolumes, err := dc.ListVolumes(ctx)
	if err != nil {
		return nil, fmt.Errorf("list volumes: %w", err)
	}
	dockerNetworks, err := dc.ListNetworks(ctx)
	if err != nil {
		return nil, fmt.Errorf("list networks: %w", err)
	}

	out := &Importable{Containers: []ImportableContainer{}, Volumes: []ImportableVolume{}, Networks: []ImportableNetwork{}}
	// volume name -> unmanaged containers using it; same for networks.
	volUsedBy := map[string][]string{}
	netUsedBy := map[string][]string{}

	// Shields an unlabeled platform stack; Compose stamps the project on containers, volumes and networks alike.
	project := s.platformComposeProject(ctx, serverID, dc)

	for i := range containers {
		c := containers[i]
		// The platform stack predates labels, so a managed-label check alone offered it for import.
		if notImportable(c.Labels, containerName(c)) || inPlatformProject(c.Labels, project) {
			continue
		}
		cfg, ierr := dc.InspectContainerConfig(ctx, c.ID)
		if ierr != nil {
			continue // skip containers that vanished mid-scan
		}
		cfg.Env = ownEnv(ctx, dc, cfg)
		ic := s.toImportableContainer(cfg)
		for _, vn := range ic.Volumes {
			volUsedBy[vn] = append(volUsedBy[vn], ic.Name)
		}
		for _, nn := range ic.Networks {
			netUsedBy[nn] = append(netUsedBy[nn], ic.Name)
		}
		out.Containers = append(out.Containers, ic)
	}

	for i := range dockerVolumes {
		v := dockerVolumes[i]
		if notImportable(v.Labels, v.Name) || inPlatformProject(v.Labels, project) {
			continue
		}
		out.Volumes = append(out.Volumes, ImportableVolume{
			Name: v.Name, Driver: v.Driver, UsedBy: volUsedBy[v.Name],
			AlreadyImported: s.volumeImported(v.Name),
		})
	}

	for i := range dockerNetworks {
		n := dockerNetworks[i]
		if systemNetworks[n.Name] || notImportable(n.Labels, n.Name) || inPlatformProject(n.Labels, project) {
			continue
		}
		out.Networks = append(out.Networks, ImportableNetwork{
			Name: n.Name, Driver: n.Driver, UsedBy: netUsedBy[n.Name],
			AlreadyImported: s.networkImported(n.Name),
		})
	}
	return out, nil
}

func (s *Service) toImportableContainer(cfg docker.ContainerConfig) ImportableContainer {
	image, tag := splitImageTag(cfg.Image)
	ic := ImportableContainer{
		ID: cfg.ID, Name: cfg.Name, Image: image, Tag: tag, State: cfg.State,
		Ports: cfg.Ports, EnvCount: len(cfg.Env), RestartPolicy: cfg.RestartPolicy,
		MemoryBytes: cfg.MemoryBytes, NanoCPUs: cfg.NanoCPUs, Command: cfg.Command, Entrypoint: cfg.Entrypoint,
		ComposeProject:  cfg.Labels[composeProjectLabel],
		ComposeService:  cfg.Labels[composeServiceLabel],
		AlreadyImported: s.containerImported(cfg.ID),
	}
	for _, e := range cfg.Env {
		if k, _, ok := strings.Cut(e, "="); ok && isSecretKey(k) {
			ic.SecretEnvKeys = append(ic.SecretEnvKeys, k)
		}
	}
	for _, m := range cfg.Mounts {
		if m.Type == "volume" && m.Name != "" {
			ic.Volumes = append(ic.Volumes, m.Name)
		}
	}
	ic.SkippedMounts = skippedMounts(cfg.Mounts)
	for _, nn := range cfg.Networks {
		if !systemNetworks[nn] && !isMiabiName(nn) {
			ic.Networks = append(ic.Networks, nn)
		}
	}
	ic.SuggestedName = firstNonEmpty(ic.ComposeService, sanitizeName(ic.Name))
	return ic
}

// ImportMode selects how a container is adopted.
type ImportMode string

const (
	// ModeAdopt tracks the live container as-is (zero downtime) and converges on the next deploy.
	ModeAdopt ImportMode = "adopt"
	// ModeReconcile adopts, then enqueues a native deploy that recreates the container under Miabi conventions.
	ModeReconcile ImportMode = "reconcile"
)

// ImportRequest is a selection of resources to import into a workspace.
type ImportRequest struct {
	WorkspaceID uint
	// Fallback for items without their own StackName, which takes precedence.
	StackName string
	Items     []ImportItem
}

// ImportItem is one resource to import.
type ImportItem struct {
	Kind    string     // "container" | "volume" | "network"
	Ref     string     // container ID or volume/network name
	AppName string     // optional app name for containers
	Mode    ImportMode // containers only; default adopt
	// Typically the compose project, so each project becomes its own stack; empty falls back to the request StackName.
	StackName string
}

// ItemResult reports the outcome of importing one item.
type ItemResult struct {
	Kind    string `json:"kind"`
	Ref     string `json:"ref"`
	Status  string `json:"status"` // imported | skipped | failed
	Message string `json:"message,omitempty"`
	AppID   uint   `json:"app_id,omitempty"`
}

// ImportResult is the aggregate outcome of an import batch.
type ImportResult struct {
	StackIDs map[string]uint `json:"stack_ids,omitempty"`
	Items    []ItemResult    `json:"items"`
}

const (
	statusImported = "imported"
	statusSkipped  = "skipped"
	statusFailed   = "failed"
)

// Import reports each item's outcome independently; one failure never aborts the batch.
func (s *Service) Import(ctx context.Context, actorID, serverID uint, req ImportRequest) (*ImportResult, error) {
	if _, err := s.clients.For(serverID); err != nil {
		return nil, err
	}
	if s.placer != nil {
		// Must not hand a workspace resources in a location its org does not own; cordoned is fine since nothing starts.
		if _, err := s.placer.Place(placement.Request{WorkspaceID: req.WorkspaceID, Colocate: serverID, Admin: true}); err != nil {
			return nil, err
		}
	}
	res := &ImportResult{}

	stackCache := map[string]uint{}
	resolveStack := func(name string) (*uint, error) {
		name = strings.TrimSpace(name)
		if name == "" {
			return nil, nil
		}
		if id, ok := stackCache[name]; ok {
			return &id, nil
		}
		if st, err := s.stackRepo.FindByName(req.WorkspaceID, name); err == nil {
			stackCache[name] = st.ID
			return &st.ID, nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		st, err := s.stacks.Create(ctx, req.WorkspaceID, stack.Input{Name: name, Description: "Imported from existing Docker resources", ClusterID: s.apps.ClusterOfServer(serverID)})
		if err != nil {
			return nil, fmt.Errorf("create stack %q: %w", name, err)
		}
		stackCache[name] = st.ID
		return &st.ID, nil
	}

	// Networks, then volumes, then containers, so dependencies have records before containers attach them.
	order := map[string]int{"network": 0, "volume": 1, "container": 2}
	items := append([]ImportItem(nil), req.Items...)
	sort.SliceStable(items, func(i, j int) bool { return order[items[i].Kind] < order[items[j].Kind] })

	for _, it := range items {
		switch it.Kind {
		case "network":
			res.Items = append(res.Items, s.importNetwork(ctx, req.WorkspaceID, serverID, it.Ref))
		case "volume":
			res.Items = append(res.Items, s.importVolume(ctx, req.WorkspaceID, serverID, it.Ref))
		case "container":
			stackID, serr := resolveStack(firstNonEmpty(it.StackName, req.StackName))
			if serr != nil {
				res.Items = append(res.Items, ItemResult{Kind: it.Kind, Ref: it.Ref, Status: statusFailed, Message: serr.Error()})
				continue
			}
			res.Items = append(res.Items, s.importContainer(ctx, actorID, req.WorkspaceID, serverID, stackID, it))
		default:
			res.Items = append(res.Items, ItemResult{Kind: it.Kind, Ref: it.Ref, Status: statusFailed, Message: "unknown kind"})
		}
	}
	if len(stackCache) > 0 {
		res.StackIDs = stackCache
	}
	return res, nil
}

func (s *Service) importVolume(ctx context.Context, wsID, serverID uint, name string) ItemResult {
	r := ItemResult{Kind: "volume", Ref: name}
	if _, err := s.ensureVolume(ctx, wsID, serverID, name); err != nil {
		if errors.Is(err, errAlreadyImported) {
			r.Status, r.Message = statusSkipped, "already imported"
			return r
		}
		r.Status, r.Message = statusFailed, err.Error()
		return r
	}
	r.Status = statusImported
	return r
}

func (s *Service) importNetwork(ctx context.Context, wsID, serverID uint, name string) ItemResult {
	r := ItemResult{Kind: "network", Ref: name}
	dc, err := s.clients.For(serverID)
	if err != nil {
		r.Status, r.Message = statusFailed, err.Error()
		return r
	}
	// Re-check request names: importing the platform's private network would put tenants on the control-plane fabric.
	driver := "bridge"
	if nets, lerr := dc.ListNetworks(ctx); lerr == nil {
		for _, n := range nets {
			if !docker.NetworkRefMatches(n, name) {
				continue
			}
			if docker.IsPlatformNetwork(n.Labels) || isMiabiName(n.Name) {
				r.Status, r.Message = statusFailed, "this network belongs to Miabi itself and cannot be imported into a workspace"
				return r
			}
			if n.Driver != "" {
				driver = n.Driver
			}
		}
	}
	if _, err := s.ensureNetwork(wsID, name, driver); err != nil {
		if errors.Is(err, errAlreadyImported) {
			r.Status, r.Message = statusSkipped, "already imported"
			return r
		}
		r.Status, r.Message = statusFailed, err.Error()
		return r
	}
	r.Status = statusImported
	return r
}

func (s *Service) importContainer(ctx context.Context, actorID, wsID, serverID uint, stackID *uint, it ImportItem) ItemResult {
	r := ItemResult{Kind: "container", Ref: it.Ref}
	dc, err := s.clients.For(serverID)
	if err != nil {
		r.Status, r.Message = statusFailed, err.Error()
		return r
	}
	cfg, err := dc.InspectContainerConfig(ctx, it.Ref)
	if err != nil {
		r.Status, r.Message = statusFailed, "inspect: "+err.Error()
		return r
	}
	// Re-check rather than trust the request: a stale or hand-made one must not import the platform's own database.
	if notImportable(cfg.Labels, strings.TrimPrefix(cfg.Name, "/")) ||
		inPlatformProject(cfg.Labels, s.platformComposeProject(ctx, serverID, dc)) {
		r.Status, r.Message = statusFailed, "this container is part of the Miabi platform and cannot be imported"
		return r
	}
	if s.containerImported(cfg.ID) {
		r.Status, r.Message = statusSkipped, "already imported"
		return r
	}

	name := firstNonEmpty(strings.TrimSpace(it.AppName), cfg.Labels[composeServiceLabel], sanitizeName(cfg.Name))

	var specs []application.PortSpec
	seenPort := map[string]bool{}
	for _, p := range cfg.Ports {
		key := fmt.Sprintf("%d/%s", p.ContainerPort, p.Protocol)
		if p.ContainerPort <= 0 || seenPort[key] {
			continue
		}
		seenPort[key] = true
		specs = append(specs, application.PortSpec{ContainerPort: p.ContainerPort, Protocol: p.Protocol})
	}

	// Adopt referenced networks (best-effort) and collect their record IDs.
	var networkIDs []uint
	for _, nn := range cfg.Networks {
		if systemNetworks[nn] || isMiabiName(nn) {
			continue
		}
		net, nerr := s.ensureNetwork(wsID, nn, "bridge")
		if nerr != nil && !errors.Is(nerr, errAlreadyImported) {
			continue
		}
		if net == nil {
			net, _ = s.networks.FindByDockerName(nn)
		}
		if net != nil && net.WorkspaceID == wsID {
			networkIDs = append(networkIDs, net.ID)
		}
	}

	app, err := s.apps.Create(wsID, application.CreateInput{
		DisplayName:   name,
		Handle:        name,
		ServerID:      serverID,
		SourceType:    models.AppSourceImage,
		Image:         cfg.Image,
		Command:       cfg.Command,
		Entrypoint:    cfg.Entrypoint,
		MemoryBytes:   cfg.MemoryBytes,
		NanoCPUs:      cfg.NanoCPUs,
		RestartPolicy: models.RestartPolicy(cfg.RestartPolicy),
		// Keep the adopted user so a redeploy doesn't silently switch to the image default; restricted profiles reject root here.
		RunAsUser:  cfg.User,
		Ports:      specs,
		NetworkIDs: networkIDs,
		StackID:    stackID,
		// Create strips platform and Compose keys, so only genuine user labels survive.
		ContainerLabels: cfg.Labels,
		Metadata:        composeMetadata(cfg.Labels),
	})
	if err != nil {
		r.Status, r.Message = statusFailed, "create app: "+err.Error()
		return r
	}
	app.Imported = true
	if err := s.appRepo.Update(app); err != nil {
		r.Status, r.Message = statusFailed, err.Error()
		return r
	}

	// Secret-looking keys are surfaced at discovery.
	for _, e := range ownEnv(ctx, dc, cfg) {
		k, v, ok := strings.Cut(e, "=")
		if !ok || k == "" {
			continue
		}
		_ = s.apps.SetEnvVar(app.ID, k, v, false)
	}

	// Volumes: ensure a record exists for each referenced volume and attach it.
	for _, m := range cfg.Mounts {
		if m.Type != "volume" || m.Name == "" {
			continue
		}
		vol, verr := s.ensureVolume(ctx, wsID, serverID, m.Name)
		if vol == nil && errors.Is(verr, errAlreadyImported) {
			vol, _ = s.volumes.FindByDockerName(m.Name)
		}
		if vol != nil && vol.WorkspaceID == wsID {
			_ = s.apps.AttachVolumeAs(app, vol.ID, m.Destination, m.ReadOnly)
		}
	}

	// Published ports already serve traffic, so they are recorded as approved, not pending.
	adoptedPorts := 0
	for _, p := range cfg.Ports {
		if p.HostPort <= 0 {
			continue
		}
		adoptedPorts++
		reviewer := actorID
		_ = s.portBindings.Create(&models.PortBinding{
			WorkspaceID: wsID, ApplicationID: app.ID,
			ContainerPort: p.ContainerPort, Protocol: p.Protocol, HostPort: p.HostPort,
			Status: models.PortBindingApproved, RequestedBy: actorID, ReviewedBy: &reviewer,
			ReviewNote: "imported (already published)", AdminAdopted: true,
		})
	}

	// A synthetic deployment and adopted release let status/logs/stats/stop/restart resolve immediately.
	now := s.now()
	image := app.ImageRef("")
	dep := &models.Deployment{
		ApplicationID: app.ID, Status: models.DeploymentSucceeded, Image: image,
		Trigger: "import", Strategy: models.DeployRolling, ContainerID: cfg.ID,
		StartedAt: &now, FinishedAt: &now,
	}
	if err := s.deployments.Create(dep); err != nil {
		r.Status, r.Message = statusFailed, "record deployment: "+err.Error()
		r.AppID = app.ID
		return r
	}
	version, _ := s.releases.NextVersion(app.ID)
	rel := &models.Release{
		ApplicationID: app.ID, DeploymentID: dep.ID, Version: version, Image: image,
		ContainerID: cfg.ID, Active: true, Adopted: true, RuntimeKind: models.RuntimeContainer,
	}
	if err := s.releases.Create(rel); err != nil {
		r.Status, r.Message = statusFailed, "record release: "+err.Error()
		r.AppID = app.ID
		return r
	}
	if err := s.appRepo.SetCurrentRelease(app.ID, rel.ID, models.AppStatusRunning); err != nil {
		r.Status, r.Message = statusFailed, err.Error()
		r.AppID = app.ID
		return r
	}

	r.Status, r.AppID = statusImported, app.ID
	r.Message = "adopted (running)"
	warning := ""
	if adoptedPorts > 0 && s.portPolicy != nil {
		if v := s.portPolicy.PortsView(wsID); !v.RequestsAllowed {
			warning = fmt.Sprintf(" — warning: %d host port(s) adopted although the platform policy would deny them (%s)", adoptedPorts, v.Reason)
		}
	}
	if skipped := skippedMounts(cfg.Mounts); len(skipped) > 0 {
		warning += fmt.Sprintf(" — warning: %d mount(s) not imported, missing from the next deploy on: %s", len(skipped), strings.Join(skipped, ", "))
	}

	if it.Mode == ModeReconcile {
		if _, derr := s.apps.Deploy(app, nil, "", models.DeployRolling); derr != nil {
			r.Message = "adopted; reconcile deploy failed to enqueue: " + derr.Error()
		} else {
			r.Message = "adopted; reconcile deploy enqueued"
		}
	}
	r.Message += warning
	return r
}

// ownEnv leaves out the image's own variables: stored on the app, they would override a newer image's.
func ownEnv(ctx context.Context, dc docker.Client, cfg docker.ContainerConfig) []string {
	img, err := dc.InspectImage(ctx, firstNonEmpty(cfg.ImageID, cfg.Image))
	if err != nil {
		return cfg.Env
	}
	return slices.DeleteFunc(slices.Clone(cfg.Env), func(e string) bool { return slices.Contains(img.Env, e) })
}

func skippedMounts(mounts []docker.ContainerMount) []string {
	var out []string
	for _, m := range mounts {
		switch {
		case m.Type == "volume" && m.Name != "":
		case m.Source != "":
			out = append(out, m.Source+":"+m.Destination)
		default:
			out = append(out, m.Destination+" ("+m.Type+")")
		}
	}
	return out
}

func composeMetadata(labels map[string]string) models.Metadata {
	service := labels[composeServiceLabel]
	if service == "" {
		return nil
	}
	return models.SetBuiltin(nil, models.MetaComposeService, service)
}

var errAlreadyImported = errors.New("already imported")

// ensureVolume returns errAlreadyImported with a nil volume when a record already exists.
func (s *Service) ensureVolume(ctx context.Context, wsID, serverID uint, dockerName string) (*models.Volume, error) {
	if existing, err := s.volumes.FindByDockerName(dockerName); err == nil {
		_ = existing
		return nil, errAlreadyImported
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	volName, err := slug.Unique(dockerName, "vol", func(c string) (bool, error) {
		return s.volumes.ExistsByName(wsID, c)
	})
	if err != nil {
		return nil, err
	}
	var mountpoint string
	if dc, derr := s.clients.For(serverID); derr == nil {
		if dv, ierr := dc.InspectVolume(ctx, dockerName); ierr == nil {
			mountpoint = dv.Mountpoint
		}
	}
	v := &models.Volume{
		WorkspaceID: wsID, Name: volName, DisplayName: dockerName, ServerID: serverID,
		DockerName: dockerName, Mountpoint: mountpoint, Imported: true,
	}
	if err := s.volumes.Create(v); err != nil {
		return nil, err
	}
	return v, nil
}

func (s *Service) ensureNetwork(wsID uint, dockerName, driver string) (*models.Network, error) {
	if _, err := s.networks.FindByDockerName(dockerName); err == nil {
		return nil, errAlreadyImported
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	name, err := slug.Unique(dockerName, "net", func(c string) (bool, error) {
		return s.networks.ExistsByName(wsID, c)
	})
	if err != nil {
		return nil, err
	}
	if driver == "" {
		driver = "bridge"
	}
	n := &models.Network{
		WorkspaceID: wsID, Name: name, DockerName: dockerName, Driver: driver, Imported: true,
	}
	if err := s.networks.Create(n); err != nil {
		return nil, err
	}
	return n, nil
}

func (s *Service) containerImported(containerID string) bool {
	_, err := s.releases.FindByContainerID(containerID)
	return err == nil
}

func (s *Service) volumeImported(dockerName string) bool {
	_, err := s.volumes.FindByDockerName(dockerName)
	return err == nil
}

func (s *Service) networkImported(dockerName string) bool {
	_, err := s.networks.FindByDockerName(dockerName)
	return err == nil
}

func isManaged(labels map[string]string) bool {
	return docker.IsManaged(labels)
}

// The compose-deployed platform stack may carry no io.miabi.* label, so names are checked too.
func notImportable(labels map[string]string, name string) bool {
	return isManaged(labels) || docker.IsPlatformStack(labels) || isMiabiName(name)
}

const (
	composeProjectLabel = "com.docker.compose.project"
	composeServiceLabel = "com.docker.compose.service"
)

// Can't match by name since the project is the install directory, but siblings of Miabi's own container share it.
func (s *Service) platformComposeProject(ctx context.Context, serverID uint, dc docker.Client) string {
	self := s.clients.SelfContainerID(serverID)
	if self == "" {
		return ""
	}
	cfg, err := dc.InspectContainerConfig(ctx, self)
	if err != nil {
		return ""
	}
	return cfg.Labels[composeProjectLabel]
}

// An empty project disables the check.
func inPlatformProject(labels map[string]string, project string) bool {
	if project == "" {
		return false
	}
	return labels[composeProjectLabel] == project
}

func containerName(c docker.Container) string {
	if len(c.Names) == 0 {
		return ""
	}
	return strings.TrimPrefix(c.Names[0], "/")
}

// Compose prefixes volume and network names with the project, hence the miabi_ prefix too.
func isMiabiName(name string) bool {
	name = strings.TrimPrefix(name, "/") // container names arrive as "/miabi-postgres"
	switch name {
	case "miabi", "miabi-postgres", "miabi-redis", "miabi-gateway", "miabi-agent":
		return true
	}
	return strings.HasPrefix(name, "mb-") || strings.HasPrefix(name, "miabi_")
}

// isSecretKey flags env keys that look sensitive, for the discovery preview.
func isSecretKey(key string) bool {
	k := strings.ToUpper(key)
	for _, suf := range []string{"PASSWORD", "PASSWD", "SECRET", "TOKEN", "APIKEY", "API_KEY", "PRIVATE_KEY", "ACCESS_KEY"} {
		if strings.Contains(k, suf) {
			return true
		}
	}
	return strings.HasSuffix(k, "_KEY") || k == "KEY"
}

// A ":" after the last "/" is the tag; digests and untagged refs get an empty tag.
func splitImageTag(ref string) (string, string) {
	if strings.Contains(ref, "@") { // digest-pinned
		return ref, ""
	}
	slashIdx := strings.LastIndex(ref, "/")
	colonIdx := strings.LastIndex(ref, ":")
	if colonIdx > slashIdx && colonIdx != -1 {
		return ref[:colonIdx], ref[colonIdx+1:]
	}
	return ref, ""
}

func sanitizeName(name string) string {
	return strings.TrimSpace(strings.TrimPrefix(name, "/"))
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
