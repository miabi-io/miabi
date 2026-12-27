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
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jkaninda/logger"
	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/node"
	"github.com/miabi-io/miabi/internal/storage/repositories"
)

var ErrReplicaHostPorts = errors.New("published host ports need a single replica: every replica would claim the same port")

// NodePicker chooses the node of one replica. Satisfied by replicaset.Planner.
type NodePicker interface {
	Pick(ctx context.Context, app *models.Application, image string, avoid ...uint) (uint, error)
}

// SetReplicas is left unset on a worker without node tunnels, which hands replicated deploys to one that has them.
func (h *DeployHandler) SetReplicas(repo *repositories.AppReplicaRepository, picker NodePicker) {
	h.replicas, h.picker = repo, picker
}

func replicaName(app *models.Application, rep *models.AppReplica) string {
	name := fmt.Sprintf("%s-r%d", node.AppAlias(app), rep.ID)
	if rep.Canary {
		// Analytics and the canary guard tell the two releases apart by this suffix.
		name += models.CanaryAliasSuffix
	}
	return name
}

// replicaPull fetches the image on the replica's own node: the deploy's pull reached only one.
func (h *DeployHandler) replicaPull(ctx context.Context, app *models.Application, dep *models.Deployment, image string) error {
	if h.distributor != nil && h.distributor.IsBuildRef(image) {
		if h.imagePresent(ctx, app, image) && reuseDistributedImage(app, image) {
			return nil
		}
		return h.eng(app).PullImage(ctx, image, h.distributor.PushAuth())
	}
	auth, err := h.resolveRegistryAuth(app, dep)
	if err != nil {
		return err
	}
	present := h.imagePresent(ctx, app, image)
	if present && mayReuseCachedImage(image, false, auth) {
		return nil
	}
	if app.ImagePullPolicy == models.PullNever {
		if present {
			return fmt.Errorf("%s: %w", image, ErrCachedImageUnauthorized)
		}
		return fmt.Errorf("image %s is not on this node and the pull policy is 'never'", image)
	}
	return h.eng(app).PullImage(ctx, image, auth)
}

// sharedVolumesOnNode creates the app's shared volumes where the replica runs; Docker would otherwise mount an empty local one.
func (h *DeployHandler) sharedVolumesOnNode(ctx context.Context, app *models.Application) error {
	for _, m := range app.Mounts {
		if m.VolumeID == 0 || m.HostPreset != "" || m.HostPath != "" || h.volumes == nil {
			continue
		}
		v, err := h.volumes.FindInWorkspace(app.WorkspaceID, m.VolumeID)
		if err != nil {
			return fmt.Errorf("volume %d: %w", m.VolumeID, err)
		}
		if v.ServerID == app.ServerID {
			continue
		}
		if _, err := h.eng(app).InspectVolume(ctx, m.DockerName); err == nil {
			continue
		} else if !errors.Is(err, docker.ErrNotFound) {
			return fmt.Errorf("inspect volume %q: %w", v.Name, err)
		}
		driver := h.sharedMountDriver(app.WorkspaceID, m.VolumeID)
		if driver == nil {
			return fmt.Errorf("volume %q cannot be mounted on another node", v.Name)
		}
		if _, err := h.eng(app).CreateVolumeWith(ctx, docker.VolumeSpec{
			Name: m.DockerName, Driver: driver.Name, DriverOpts: driver.Options,
			Labels: map[string]string{docker.LabelWorkspace: fmt.Sprint(app.WorkspaceID)},
		}); err != nil {
			return fmt.Errorf("create volume %q: %w", v.Name, err)
		}
	}
	return nil
}

func (h *DeployHandler) replicaState(rep *models.AppReplica, state models.ReplicaState, message string) {
	rep.State, rep.Message = state, message
	if err := h.replicas.Set(rep.ID, map[string]any{"state": state, "message": message}); err != nil {
		logger.Warn("could not record a replica's state", "replica", rep.ID, "state", state, "error", err)
	}
}

// launchReplica places rep and brings it up healthy; on failure no container is left and rep says why.
func (h *DeployHandler) launchReplica(ctx context.Context, app *models.Application, dep *models.Deployment, rep *models.AppReplica, run replicaRun, avoid ...uint) error {
	placing := *app
	placing.ReplicaDeploymentID = dep.ID
	if rep.ServerID != nil {
		// Its old placement would count against the very node it left empty.
		if err := h.replicas.Set(rep.ID, map[string]any{"server_id": nil}); err != nil {
			return fmt.Errorf("clear the replica's node: %w", err)
		}
		rep.ServerID = nil
	}
	serverID, err := h.picker.Pick(ctx, &placing, run.image, avoid...)
	if err != nil {
		h.replicaState(rep, models.ReplicaPending, err.Error())
		return err
	}
	placing.ServerID = serverID
	rep.ServerID, rep.Alias = &serverID, replicaName(app, rep)
	if err := h.replicas.Set(rep.ID, map[string]any{
		"server_id": serverID, "alias": rep.Alias, "state": models.ReplicaAssigned, "message": "", "unreachable_since": nil,
	}); err != nil {
		return fmt.Errorf("record the replica's node: %w", err)
	}
	fail := func(err error) error {
		h.replicaState(rep, models.ReplicaFailed, err.Error())
		return err
	}
	if err := h.replicaPull(ctx, &placing, dep, run.image); err != nil {
		return fail(fmt.Errorf("pull image: %w", err))
	}
	if err := h.sharedVolumesOnNode(ctx, &placing); err != nil {
		return fail(err)
	}
	run.serverID, run.uid, run.alias, run.slot = serverID, rep.UID, rep.Alias, rep.Slot+1
	p, err := h.prepareReplica(ctx, &placing, dep, run)
	if err != nil {
		return fail(err)
	}
	if len(p.ports) > 0 {
		return fail(ErrReplicaHostPorts)
	}
	h.replicaState(rep, models.ReplicaStarting, "")
	id, err := h.runReplica(ctx, dep, p)
	if err != nil {
		return fail(err)
	}
	rep.ContainerID = id
	if err := h.replicas.Set(rep.ID, map[string]any{"container_id": id}); err != nil {
		h.removeReplica(p, id)
		return fail(fmt.Errorf("record the replica's container: %w", err))
	}
	if h.deletedMeanwhile(app.ID) {
		h.removeReplica(p, id)
		return fail(errAppDeleting)
	}
	if err := h.awaitReplica(ctx, dep, p, id); err != nil {
		_ = h.replicas.Set(rep.ID, map[string]any{"container_id": ""})
		return fail(err)
	}
	h.replicaState(rep, models.ReplicaRunning, "")
	return nil
}

func (h *DeployHandler) syncRoutes(appID uint) {
	if h.routes == nil {
		return
	}
	if err := h.routes.SyncRoute(context.Background(), appID); err != nil {
		logger.Warn("route sync after a replica change failed", "app", appID, "error", err)
	}
}

// RetireReplicas takes replicas out of the gateway, lets requests in flight finish, then removes them.
func (h *DeployHandler) RetireReplicas(app *models.Application, reps []models.AppReplica) {
	if len(reps) == 0 {
		return
	}
	serving := false
	for i := range reps {
		serving = serving || reps[i].Serving()
		if err := h.replicas.Set(reps[i].ID, map[string]any{"desired_state": models.ReplicaDesiredShutdown}); err != nil {
			logger.Warn("could not mark a replica for shutdown", "replica", reps[i].ID, "error", err)
		}
	}
	if serving {
		h.syncRoutes(app.ID)
		time.Sleep(routeDrainDelay)
	}
	for i := range reps {
		h.removeReplicaRow(app, &reps[i])
	}
}

// removeReplicaRow keeps the row while its node is away, so the container is removed once the node is back.
func (h *DeployHandler) removeReplicaRow(app *models.Application, rep *models.AppReplica) {
	if rep.ContainerID != "" && rep.ServerID != nil {
		placed := *app
		placed.ServerID = *rep.ServerID
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		_ = h.eng(&placed).StopContainer(ctx, rep.ContainerID, 10)
		if err := h.eng(&placed).RemoveContainer(ctx, rep.ContainerID, true); err != nil && !errors.Is(err, docker.ErrNotFound) {
			logger.Warn("could not remove a replica's container; it is retried", "replica", rep.ID, "error", err)
			return
		}
	}
	if err := h.replicas.Delete(rep.ID); err != nil {
		logger.Warn("could not delete a replica's row", "replica", rep.ID, "error", err)
	}
}

// StartReplica runs a new container for one slot of an existing release, outside any deploy.
func (h *DeployHandler) StartReplica(ctx context.Context, app *models.Application, rel *models.Release, rep *models.AppReplica, avoid ...uint) error {
	dep, err := h.deployments.FindByID(rel.DeploymentID)
	if err != nil {
		return fmt.Errorf("deployment %d: %w", rel.DeploymentID, err)
	}
	dep.Quiet = true
	method := models.AppBuildMethod("")
	if app.SourceType == models.AppSourceGit {
		method = app.BuildMethod
	}
	return h.launchReplica(ctx, app, dep, rep, replicaRun{
		image: rel.Image, buildMethod: method, canary: rep.Canary, release: rel.Version,
	}, avoid...)
}

func rolloutBatch(app *models.Application) (size int, delay time.Duration) {
	size = 1
	if c := app.UpdateConfig; c != nil {
		size = max(1, c.Parallelism)
		delay = time.Duration(max(0, c.DelaySeconds)) * time.Second
	}
	return size, delay
}

// deployReplicated replaces replicas batch by batch, new before old, and stops at the first one that does not come up.
func (h *DeployHandler) deployReplicated(ctx context.Context, app *models.Application, dep *models.Deployment, image string, method models.AppBuildMethod) {
	canary := dep.Strategy == models.DeployCanary
	want := app.Replicas
	if canary {
		scaled := *app
		scaled.CanaryWeight = canaryInitialWeight(app)
		want = scaled.CanaryReplicas()
	}
	h.log(dep, fmt.Sprintf("starting %d container replica(s)", want))
	dep.Status = models.DeploymentDeploying
	_ = h.deployments.Update(dep)
	h.publishStatus(dep, models.DeploymentDeploying)

	// A retried task finds the rows of the attempt a restart interrupted.
	if stale, err := h.replicas.ListByDeployment(dep.ID); err == nil {
		h.RetireReplicas(app, stale)
	}

	prev, _ := h.releases.FindActive(app.ID)
	var old []models.AppReplica
	if prev != nil && prev.Replicated && !canary {
		old, _ = h.replicas.ListByDeployment(prev.DeploymentID)
	}
	oldTotal := len(old)
	restorable := true
	if dep.Strategy == models.DeployRecreate && prev != nil {
		h.log(dep, "recreate: stopping current release v"+fmt.Sprint(prev.Version))
		// Miabi restores a replicated release from its rows, while a single container is gone for good.
		restorable = prev.Replicated
		h.retireRelease(context.Background(), app, prev)
		old = nil
	}

	release := h.releaseVersion(app.ID, dep)
	batch, delay := rolloutBatch(app)
	started := make([]models.AppReplica, 0, want)
	abort := func(cause error) {
		h.RetireReplicas(app, started)
		if len(old) > 0 || (prev != nil && prev.Replicated && !canary) {
			h.log(dep, fmt.Sprintf("rolling back: release v%d keeps serving and its removed replicas are started again", prev.Version))
		}
		if restorable {
			_ = h.failBeforeSwap(dep, cause)
			return
		}
		_ = h.fail(dep, cause)
	}

	for slot := 0; slot < want; {
		var fresh []models.AppReplica
		for ; slot < want && len(fresh) < batch; slot++ {
			rep := models.AppReplica{
				WorkspaceID: app.WorkspaceID, ApplicationID: app.ID, DeploymentID: dep.ID, Slot: slot, Canary: canary,
				DesiredState: models.ReplicaDesiredRunning, State: models.ReplicaPending,
			}
			if err := h.replicas.Create(&rep); err != nil {
				started = append(started, fresh...)
				abort(fmt.Errorf("record replica %d: %w", slot+1, err))
				return
			}
			err := h.launchReplica(ctx, app, dep, &rep, replicaRun{image: image, buildMethod: method, canary: canary, release: release})
			fresh = append(fresh, rep)
			if err != nil {
				started = append(started, fresh...)
				abort(fmt.Errorf("replica %d of %d: %w", slot+1, want, err))
				return
			}
			h.log(dep, fmt.Sprintf("replica %d of %d is running on %s", slot+1, want, h.serverName(*rep.ServerID)))
		}
		started = append(started, fresh...)
		if len(old) > 0 {
			n := min(len(fresh), len(old))
			// The last batch also takes whatever a scale-down left over.
			if slot >= want {
				n = len(old)
			}
			h.syncRoutes(app.ID)
			if slices.ContainsFunc(old[:n], func(r models.AppReplica) bool { return r.Serving() }) {
				h.log(dep, fmt.Sprintf("draining %d replica(s) of previous release v%d for %s", n, prev.Version, routeDrainDelay))
			}
			h.RetireReplicas(app, old[:n])
			old = old[n:]
			h.log(dep, fmt.Sprintf("retired %d of %d replica(s) of previous release v%d", oldTotal-len(old), oldTotal, prev.Version))
		}
		if slot < want && delay > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(delay):
			}
		}
	}
	if canary {
		h.releaseCanary(app, dep, image, "", models.RuntimeContainer)
		return
	}
	h.swapAndRelease(app, dep, image, "")
}

func (h *DeployHandler) serverName(id uint) string {
	if h.replicaNode != nil {
		if name := h.replicaNode(id); name != "" {
			return name
		}
	}
	return fmt.Sprintf("node %d", id)
}

// SetReplicaNodeNames resolves node names for the deploy log.
func (h *DeployHandler) SetReplicaNodeNames(f func(serverID uint) string) { h.replicaNode = f }

// replicasFailing is true when none of the release's replicas runs and at least one was tried.
func (h *DeployHandler) replicasFailing(rel *models.Release) bool {
	reps, err := h.replicas.ListByDeployment(rel.DeploymentID)
	if err != nil {
		return false
	}
	failed := false
	for i := range reps {
		switch reps[i].State {
		case models.ReplicaRunning, models.ReplicaStarting, models.ReplicaAssigned:
			return false
		case models.ReplicaFailed, models.ReplicaUnhealthy:
			failed = true
		}
	}
	return failed
}

func (h *DeployHandler) logReplicas(app *models.Application, rel *models.Release) {
	reps, err := h.replicas.ListByDeployment(rel.DeploymentID)
	if err != nil {
		return
	}
	for i := range reps {
		if reps[i].ServerID == nil || reps[i].ContainerID == "" {
			continue
		}
		placed := *app
		placed.ServerID = *reps[i].ServerID
		h.logContainerOutput(&placed, rel.DeploymentID, reps[i].ContainerID)
	}
}
