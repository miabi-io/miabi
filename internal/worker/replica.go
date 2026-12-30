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

package worker

import (
	"context"
	"fmt"

	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/node"
	"github.com/miabi-io/miabi/internal/services/secpolicy"
)

type replicaRun struct {
	serverID    uint
	image       string
	buildMethod models.AppBuildMethod
	canary      bool
	// The rest is set for a replica of a replicated app only.
	uid     string
	alias   string
	slot    int
	release int
}

type preparedReplica struct {
	replicaRun
	app        *models.Application
	name       string
	alias      string
	entrypoint []string
	cmd        []string
	rc         RuntimeContext
	ports      map[string]string
	portIPs    map[string]string
}

// prepareReplica resolves what a replica needs without starting or stopping anything, so a failure leaves the current release serving.
func (h *DeployHandler) prepareReplica(ctx context.Context, app *models.Application, dep *models.Deployment, run replicaRun) (*preparedReplica, error) {
	// Networks, GPUs, managed env and the Docker client are all chosen from app.ServerID.
	placed := *app
	placed.ServerID = run.serverID
	app = &placed

	p := &preparedReplica{
		replicaRun: run,
		app:        app,
		// Routing uses the alias, not the container name.
		name:       fmt.Sprintf("%s-%d", node.AppAlias(app), dep.ID),
		alias:      node.AppAlias(app),
		entrypoint: app.Entrypoint,
		cmd:        app.Command,
	}
	// The canary answers its own alias so the proxy can split weighted traffic between it and the stable release.
	if run.canary {
		p.alias = node.CanaryAlias(app)
	}
	if run.alias != "" {
		p.name, p.alias = run.alias, run.alias
		app.ReplicaDeploymentID = dep.ID
	}
	// The same builder a one-off Job uses, so they can't drift.
	managed := h.deployRun(ctx, app, dep, run.image)
	managed.slot = run.slot
	if run.release != 0 {
		managed.release = run.release
	}
	rc, err := h.buildRuntimeContext(ctx, h.eng(app), app, managed)
	if err != nil {
		return nil, fmt.Errorf("prepare the container: %w", err)
	}
	// Buildpack images run the CNB launcher and read $PORT, so the command is never overridden.
	switch run.buildMethod {
	case models.BuildBuildpack:
		p.cmd, p.entrypoint = nil, nil
		rc.Env = ensurePortEnv(rc.Env, app.Port)
	case models.BuildAuto:
		// The runner resolved auto to either method; injecting $PORT is required by buildpacks and harmless to Dockerfiles.
		rc.Env = ensurePortEnv(rc.Env, app.Port)
	}
	p.rc = rc
	p.ports, p.portIPs = h.replicaPorts(app, dep, run.canary)
	return p, nil
}

func (h *DeployHandler) replicaPorts(app *models.Application, dep *models.Deployment, canary bool) (ports, bindIPs map[string]string) {
	ports, bindIPs = map[string]string{}, map[string]string{}
	// A canary shares the host with the stable container, so it must not re-publish the same host ports.
	if h.portBindings == nil || canary {
		return ports, bindIPs
	}
	approved, err := h.portBindings.ListApprovedByApp(app.ID)
	if err != nil {
		return ports, bindIPs
	}
	for _, b := range approved {
		key := fmt.Sprintf("%d/%s", b.ContainerPort, b.Protocol)
		if h.portPolicy != nil {
			d := h.portPolicy.CheckPortPublish(secpolicy.PortPublish{
				WorkspaceID: app.WorkspaceID, Binding: b,
				Resource: fmt.Sprintf("app:%d %d/%s", app.ID, b.HostPort, b.Protocol),
			})
			if !d.Allowed {
				h.log(dep, d.Reason)
				continue
			}
			if d.BindAddress != "" {
				bindIPs[key] = d.BindAddress
			}
		}
		ports[key] = fmt.Sprintf("%d", b.HostPort)
	}
	return ports, bindIPs
}

// The app's hostname is shared on its own networks only: on the proxy network the gateway addresses each replica.
func (p *preparedReplica) nameAliases() map[string][]string {
	out := nameAliasesByNetwork(p.app, p.canary)
	host := node.AppAlias(p.app)
	if p.canary || p.alias == host {
		return out
	}
	for n := range out {
		out[n] = appendUniqueAlias(out[n], host)
	}
	return out
}

// runReplica starts the container and returns its ID; a container that failed to start is removed.
func (h *DeployHandler) runReplica(ctx context.Context, dep *models.Deployment, p *preparedReplica) (string, error) {
	app := p.app
	// Managed volumes are chowned to the run-as user so the container can still write to them.
	sec, err := h.workloadSecurity(app, app.RunAsUser)
	if err != nil {
		return "", err
	}
	if sec.HasUser() {
		if sec.Restricted {
			h.log(dep, "security profile: restricted (running as "+sec.User+")")
		} else {
			h.log(dep, "running as "+sec.User)
		}
		if err := h.prepareVolumeOwnership(ctx, h.eng(app), sec, p.image, p.rc.Mounts); err != nil {
			return "", fmt.Errorf("prepare volumes: %w", err)
		}
	}

	// Device passthrough is privileged, so it cannot coexist with the restricted profile; refuse rather than drop either.
	var gpuReqs []docker.GPURequest
	releaseGPUs := func() {}
	if app.GPUCount > 0 && h.gpu != nil {
		if sec.Restricted {
			return "", ErrGPUWithRestrictedProfile
		}
		reqs, release, err := h.gpu.ResolveDevices(ctx, app, h.eng(app))
		if err != nil {
			return "", err
		}
		gpuReqs, releaseGPUs = reqs, release
		defer releaseGPUs()
		h.log(dep, fmt.Sprintf("attaching %d GPU(s)", app.GPUCount))
	}
	spec := docker.RunSpec{
		Name:           p.name,
		Image:          p.image,
		Hostname:       p.alias,
		Env:            p.rc.Env,
		Entrypoint:     p.entrypoint,
		Cmd:            p.cmd,
		Mounts:         p.rc.Mounts,
		ReadOnlyMounts: p.rc.ReadOnlyMounts,
		Files:          p.rc.Files,
		// Volumes are already chowned to the pinned user; copy-up would re-apply the image's ownership and undo it.
		NoCopyVolumes:  sec.HasUser(),
		Binds:          p.rc.Binds,
		Networks:       p.rc.Networks,
		Ports:          p.ports,
		PortBindIPs:    p.portIPs,
		NetworkAliases: []string{p.alias},
		// A Job never registers these: it must not impersonate the service.
		AliasesByNetwork:  p.nameAliases(),
		PreferredNetworks: preferredNetworks(app),
		MemoryBytes:       p.rc.MemoryBytes,
		NanoCPUs:          p.rc.NanoCPUs,
		GPUs:              gpuReqs,
		RestartPolicy:     string(app.RestartPolicy),
		Healthcheck:       buildHealthcheck(app),
		Labels:            containerLabels(app, dep.ID),
	}
	if p.uid != "" {
		spec.Labels[docker.LabelReplica] = p.uid
	}
	if spec.Healthcheck != nil && app.HealthcheckType == models.HealthcheckHTTP {
		if info, err := h.eng(app).Info(ctx); err == nil {
			spec.Files = withBinaryHTTPProbe(app, spec.Healthcheck, spec.Files, info.Arch, sec.ReadOnlyRootfs)
		}
	}
	if len(gpuReqs) > 0 {
		spec.Labels[docker.LabelGPUs] = gpuLabel(gpuReqs)
	}
	sec.applyTo(&spec)
	containerID, err := h.eng(app).RunContainer(ctx, spec)
	releaseGPUs()
	if err != nil {
		// A failed start leaves a created container; remove it so a port conflict doesn't leave an orphan.
		if containerID != "" {
			h.removeReplica(p, containerID)
		}
		return "", fmt.Errorf("run container: %w", err)
	}
	return containerID, nil
}

// awaitReplica removes the container when it does not come up, after copying its output to the deployment log.
func (h *DeployHandler) awaitReplica(ctx context.Context, dep *models.Deployment, p *preparedReplica, containerID string) error {
	gated := p.app.HealthcheckType.GatesDeploy()
	if gated {
		h.log(dep, "waiting for container to become healthy")
	}
	if err := h.healthGate(ctx, p.app, containerID); err != nil {
		if !dep.Quiet {
			h.logContainerOutput(p.app, dep.ID, containerID)
		}
		h.removeReplica(p, containerID)
		return err
	}
	if gated {
		h.log(dep, "container is healthy")
	}
	return nil
}

// The deploy's context may already be cancelled, and the container must still go.
func (h *DeployHandler) removeReplica(p *preparedReplica, containerID string) {
	_ = h.eng(p.app).RemoveContainer(context.Background(), containerID, true)
}
