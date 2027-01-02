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

package docker

import (
	"archive/tar"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/go-archive"
	"github.com/moby/go-archive/compression"
	"github.com/moby/moby/api/pkg/authconfig"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/registry"
	"github.com/moby/moby/client"

	stackdocker "github.com/miabi-io/miabi/pkg/stack/docker"
)

type engineClient struct {
	cli    *client.Client
	engine atomic.Value
}

func New() (Client, error) {
	cli, err := client.New(client.FromEnv)
	if err != nil {
		return nil, err
	}
	return &engineClient{cli: cli}, nil
}

func (e *engineClient) Close() error { return e.cli.Close() }

func (e *engineClient) Ping(ctx context.Context) error {
	_, err := e.cli.Ping(ctx, client.PingOptions{})
	return err
}

func (e *engineClient) Info(ctx context.Context) (Info, error) {
	res, err := e.cli.Info(ctx, client.InfoOptions{})
	if err != nil {
		return Info{}, err
	}
	info := res.Info
	ping, _ := e.cli.Ping(ctx, client.PingOptions{})
	runtimes := make([]string, 0, len(info.Runtimes))
	for name := range info.Runtimes {
		runtimes = append(runtimes, name)
	}
	engine, _ := e.Engine(ctx)
	return Info{
		Name:          info.Name,
		Engine:        engine,
		Version:       info.ServerVersion,
		APIVersion:    ping.APIVersion,
		OS:            info.OperatingSystem,
		Arch:          info.Architecture,
		DataRoot:      info.DockerRootDir,
		Containers:    info.Containers,
		ContainersRun: info.ContainersRunning,
		Images:        info.Images,
		CPUs:          info.NCPU,
		MemTotal:      info.MemTotal,
		Runtimes:      runtimes,
	}, nil
}

// Maps the SDK's too-old-daemon error to ErrEngineTooOld for a clear message.
func (e *engineClient) Capabilities(ctx context.Context) (Capabilities, error) {
	ping, err := e.cli.Ping(ctx, client.PingOptions{NegotiateAPIVersion: true})
	if err != nil {
		if cerrdefs.IsInvalidArgument(err) {
			return Capabilities{}, fmt.Errorf("%w: Miabi requires Docker Engine >= %s: %v",
				ErrEngineTooOld, MinEngineVersion, err)
		}
		return Capabilities{}, err
	}
	info, err := e.cli.Info(ctx, client.InfoOptions{})
	if err != nil {
		return Capabilities{}, err
	}
	caps := Capabilities{
		APIVersion:    ping.APIVersion,
		EngineVersion: info.Info.ServerVersion,
		OS:            info.Info.OSType,
		Arch:          info.Info.Architecture,
	}
	sw := info.Info.Swarm
	caps.SwarmActive = string(sw.LocalNodeState) == "active"
	caps.SwarmManager = sw.ControlAvailable
	return caps, nil
}

// The only place internal/docker builds engine filters, so a Filters API change touches one function.
func selectorFilters(pairs ...string) client.Filters {
	f := client.Filters{}
	for i := 0; i+1 < len(pairs); i += 2 {
		f.Add(pairs[i], pairs[i+1])
	}
	return f
}

// Paths are allow-listed before they reach here; this does no policy.
func toDeviceMappings(paths []string) []container.DeviceMapping {
	if len(paths) == 0 {
		return nil
	}
	out := make([]container.DeviceMapping, 0, len(paths))
	for _, p := range paths {
		out = append(out, container.DeviceMapping{
			PathOnHost:        p,
			PathInContainer:   p,
			CgroupPermissions: "rwm",
		})
	}
	return out
}

// A nil DeviceIDs means Count-of-any (-1 = all); an empty capability set defaults to [["gpu"]].
func toDeviceRequests(gpus []GPURequest) []container.DeviceRequest {
	if len(gpus) == 0 {
		return nil
	}
	out := make([]container.DeviceRequest, 0, len(gpus))
	for _, g := range gpus {
		dr := container.DeviceRequest{Driver: "nvidia", Capabilities: g.Capabilities}
		if len(dr.Capabilities) == 0 {
			dr.Capabilities = [][]string{{"gpu"}}
		}
		if len(g.DeviceIDs) > 0 {
			dr.DeviceIDs = g.DeviceIDs
		} else {
			dr.Count = g.Count
		}
		out = append(out, dr)
	}
	return out
}

func (e *engineClient) ListContainers(ctx context.Context, all bool) ([]Container, error) {
	res, err := e.cli.ContainerList(ctx, client.ContainerListOptions{All: all})
	if err != nil {
		return nil, err
	}
	out := make([]Container, 0, len(res.Items))
	for _, c := range res.Items {
		ports := make([]Port, 0, len(c.Ports))
		for _, p := range c.Ports {
			ports = append(ports, Port{PrivatePort: p.PrivatePort, PublicPort: p.PublicPort, Protocol: p.Type})
		}
		out = append(out, Container{
			ID: c.ID, Names: c.Names, Image: c.Image, State: string(c.State),
			Status: c.Status, Created: c.Created, Ports: ports, Labels: c.Labels,
		})
	}
	return out, nil
}

func (e *engineClient) ContainersOnNetwork(ctx context.Context, network string) ([]string, error) {
	res, err := e.cli.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: client.Filters{}.Add("network", network)})
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(res.Items))
	for _, c := range res.Items {
		name := c.ID
		if len(c.Names) > 0 {
			name = strings.TrimPrefix(c.Names[0], "/")
		}
		out = append(out, name)
	}
	return out, nil
}

func (e *engineClient) InspectContainer(ctx context.Context, id string) (Container, error) {
	res, err := e.cli.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return Container{}, wrapNotFound(err)
	}
	c := res.Container
	health := ""
	if c.State.Health != nil {
		health = string(c.State.Health.Status)
	}
	var nets []ContainerNetwork
	if c.NetworkSettings != nil {
		for name, ep := range c.NetworkSettings.Networks {
			if ep == nil || !ep.IPAddress.IsValid() {
				continue
			}
			gateway := ""
			if ep.Gateway.IsValid() {
				gateway = ep.Gateway.String()
			}
			ipv6 := ""
			if ep.GlobalIPv6Address.IsValid() {
				ipv6 = ep.GlobalIPv6Address.String()
			}
			nets = append(nets, ContainerNetwork{
				Name: name, IPAddress: ep.IPAddress.String(), IPv6Address: ipv6,
				Gateway: gateway, Aliases: ep.Aliases,
			})
		}
	}
	return Container{
		ID:           c.ID,
		Names:        []string{strings.TrimPrefix(c.Name, "/")},
		Image:        c.Config.Image,
		State:        string(c.State.Status),
		Status:       string(c.State.Status),
		Health:       health,
		Restarting:   c.State.Restarting,
		RestartCount: c.RestartCount,
		ExitCode:     c.State.ExitCode,
		StartError:   c.State.Error,
		StartedAt:    c.State.StartedAt,
		FinishedAt:   c.State.FinishedAt,
		Labels:       c.Config.Labels,
		Networks:     nets,
	}, nil
}

func (e *engineClient) InspectContainerConfig(ctx context.Context, id string) (ContainerConfig, error) {
	res, err := e.cli.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return ContainerConfig{}, wrapNotFound(err)
	}
	c := res.Container
	cfg := ContainerConfig{
		ID:      c.ID,
		Name:    strings.TrimPrefix(c.Name, "/"),
		State:   string(c.State.Status),
		ImageID: c.Image,
	}
	if c.Config != nil {
		cfg.Image = c.Config.Image
		cfg.Command = c.Config.Cmd
		cfg.Entrypoint = c.Config.Entrypoint
		cfg.Env = c.Config.Env
		cfg.User = c.Config.User
		cfg.Labels = c.Config.Labels
	}
	if c.HostConfig != nil {
		cfg.MemoryBytes = c.HostConfig.Memory
		cfg.NanoCPUs = c.HostConfig.NanoCPUs
		cfg.RestartPolicy = restartPolicyString(c.HostConfig.RestartPolicy)
		for p, binds := range c.HostConfig.PortBindings {
			pm := PortMapping{ContainerPort: int(p.Num()), Protocol: string(p.Proto())}
			for _, b := range binds {
				if hp, perr := strconv.Atoi(b.HostPort); perr == nil && hp > 0 {
					pm.HostPort = hp
					break
				}
			}
			cfg.Ports = append(cfg.Ports, pm)
		}
	}
	for _, m := range c.Mounts {
		cfg.Mounts = append(cfg.Mounts, ContainerMount{
			Type: string(m.Type), Name: m.Name, Source: m.Source,
			Destination: m.Destination, ReadOnly: !m.RW,
		})
	}
	if c.NetworkSettings != nil {
		for name := range c.NetworkSettings.Networks {
			cfg.Networks = append(cfg.Networks, name)
		}
	}
	return cfg, nil
}

func restartPolicyString(p container.RestartPolicy) string {
	switch p.Name {
	case container.RestartPolicyAlways:
		return string(container.RestartPolicyAlways)
	case container.RestartPolicyUnlessStopped:
		return string(container.RestartPolicyUnlessStopped)
	case container.RestartPolicyOnFailure:
		if p.MaximumRetryCount > 0 {
			return string(container.RestartPolicyOnFailure) + ":" + strconv.Itoa(p.MaximumRetryCount)
		}
		return string(container.RestartPolicyOnFailure)
	default:
		return string(container.RestartPolicyDisabled) // "no"
	}
}

// hostBinds renders privileged host bind mounts as Docker "source:target[:ro]" strings.
func hostBinds(mounts []BindMount) []string {
	out := make([]string, 0, len(mounts))
	for _, m := range mounts {
		if m.NoCreate {
			continue // carried as a mount.Mount instead; see hostBindMounts
		}
		b := m.Source + ":" + m.Target
		if m.ReadOnly {
			b += ":ro"
		}
		out = append(out, b)
	}
	return out
}

// The Mount API refuses a missing source, so an unmounted storage-class disk fails instead of filling the root fs.
func hostBindMounts(mounts []BindMount) []mount.Mount {
	var out []mount.Mount
	for _, m := range mounts {
		if !m.NoCreate {
			continue
		}
		out = append(out, mount.Mount{
			Type: mount.TypeBind, Source: m.Source, Target: m.Target, ReadOnly: m.ReadOnly,
			BindOptions: &mount.BindOptions{CreateMountpoint: false},
		})
	}
	return out
}

// NoCopy keeps copy-up from undoing the restricted-profile chown.
func containerVolumeMounts(spec RunSpec) ([]string, []mount.Mount) {
	binds := make([]string, 0, len(spec.Mounts)+len(spec.Binds))
	var volMounts []mount.Mount
	readOnly := make(map[string]bool, len(spec.ReadOnlyMounts))
	for _, vol := range spec.ReadOnlyMounts {
		readOnly[vol] = true
	}
	for vol, path := range spec.Mounts {
		if spec.NoCopyVolumes {
			volMounts = append(volMounts, mount.Mount{
				Type: mount.TypeVolume, Source: vol, Target: path, ReadOnly: readOnly[vol],
				VolumeOptions: &mount.VolumeOptions{NoCopy: true},
			})
			continue
		}
		b := vol + ":" + path
		if readOnly[vol] {
			b += ":ro"
		}
		binds = append(binds, b)
	}
	binds = append(binds, hostBinds(spec.Binds)...)
	volMounts = append(volMounts, hostBindMounts(spec.Binds)...)
	return binds, volMounts
}

func (e *engineClient) RunContainer(ctx context.Context, spec RunSpec) (string, error) {
	exposed := network.PortSet{}
	bindings := network.PortMap{}
	for cp, hp := range spec.Ports {
		p, perr := network.ParsePort(cp) // cp is "containerPort/proto", e.g. "80/tcp"
		if perr != nil {
			continue
		}
		exposed[p] = struct{}{}
		hostIP := netip.IPv4Unspecified() // 0.0.0.0 — all interfaces
		if ip := spec.PortBindIPs[cp]; ip != "" {
			if addr, aerr := netip.ParseAddr(ip); aerr == nil {
				hostIP = addr // publish on a specific interface (e.g. the node's private IP)
			}
		}
		bindings[p] = []network.PortBinding{{HostIP: hostIP, HostPort: hp}}
	}

	binds, volMounts := containerVolumeMounts(spec)

	labels := spec.Labels
	if labels == nil {
		labels = map[string]string{}
	}
	labels[ManagedLabel] = "true"

	cfg := &container.Config{
		Image:        spec.Image,
		Hostname:     spec.Hostname,
		Env:          spec.Env,
		Entrypoint:   imageEntrypoint(spec.Entrypoint),
		Cmd:          spec.Cmd,
		WorkingDir:   spec.WorkingDir,
		Labels:       labels,
		ExposedPorts: exposed,
	}
	if hc := spec.Healthcheck; hc != nil && len(hc.Test) > 0 {
		cfg.Healthcheck = &container.HealthConfig{
			Test:        hc.Test,
			Interval:    hc.Interval,
			Timeout:     hc.Timeout,
			Retries:     hc.Retries,
			StartPeriod: hc.StartPeriod,
		}
	}
	hostCfg := &container.HostConfig{
		PortBindings: bindings,
		Binds:        binds,
		Mounts:       volMounts,
		Resources: container.Resources{
			Memory:         spec.MemoryBytes,
			NanoCPUs:       spec.NanoCPUs,
			DeviceRequests: toDeviceRequests(spec.GPUs),
		},
		RestartPolicy: restartPolicy(spec.RestartPolicy),
		NetworkMode:   container.NetworkMode(spec.NetworkMode),
	}
	applyContainerSecurity(cfg, hostCfg, spec)

	var netCfg *network.NetworkingConfig
	if len(spec.Networks) > 0 && spec.NetworkMode != "host" {
		endpoints := map[string]*network.EndpointSettings{}
		for _, n := range spec.Networks {
			aliases := spec.NetworkAliases
			if extra := spec.AliasesByNetwork[n]; len(extra) > 0 {
				aliases = append(append([]string{}, spec.NetworkAliases...), extra...)
			}
			endpoints[n] = &network.EndpointSettings{Aliases: aliases}
			if slices.Contains(spec.PreferredNetworks, n) {
				endpoints[n].GwPriority = 1
			}
		}
		netCfg = &network.NetworkingConfig{EndpointsConfig: endpoints}
	}

	created, err := e.cli.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config: cfg, HostConfig: hostCfg, NetworkingConfig: netCfg, Name: spec.Name,
	})
	if err != nil {
		return "", err
	}
	// Files land between create and start so the app never sees a half-written config.
	if err := e.copyFiles(ctx, created.ID, spec); err != nil {
		return created.ID, err
	}
	if _, err := e.cli.ContainerStart(ctx, created.ID, client.ContainerStartOptions{}); err != nil {
		return created.ID, err
	}
	return created.ID, nil
}

// imageEntrypoint sends nil for an empty list, which Docker would take as "clear the image's ENTRYPOINT but keep its CMD".
func imageEntrypoint(ep []string) []string {
	if len(ep) == 0 {
		return nil
	}
	return ep
}

func (e *engineClient) copyFiles(ctx context.Context, id string, spec RunSpec) error {
	if len(spec.Files) == 0 {
		return nil
	}
	engine, err := e.Engine(ctx)
	if err != nil {
		return err
	}
	var mounts []string
	if engine == EnginePodman {
		// Podman extracts underneath a mount that lies below the destination, where the container cannot see the file.
		for _, target := range spec.Mounts {
			mounts = append(mounts, target)
		}
		for _, b := range spec.Binds {
			mounts = append(mounts, b.Target)
		}
	}
	groups := filesByMount(spec.Files, mounts)
	for volume, target := range spec.Mounts {
		if _, ok := groups[path.Clean(target)]; !ok {
			continue
		}
		if err := e.settleVolume(ctx, volume, spec.Image); err != nil {
			return err
		}
	}
	for dest, files := range groups {
		exists := func(dir string) bool {
			_, err := e.cli.ContainerStatPath(ctx, id, client.ContainerStatPathOptions{Path: path.Join(dest, dir)})
			return err == nil
		}
		buf, err := filesTar(files, exists)
		if err != nil {
			return err
		}
		if _, err := e.cli.CopyToContainer(ctx, id, client.CopyToContainerOptions{DestinationPath: dest, Content: buf}); err != nil {
			return fmt.Errorf("copy config files: %w", err)
		}
	}
	return nil
}

// filesByMount groups files by the innermost mount that holds them, "/" for none, with paths relative to it.
func filesByMount(files []FileEntry, mounts []string) map[string][]FileEntry {
	out := map[string][]FileEntry{}
	for _, f := range files {
		dest := "/"
		for _, m := range mounts {
			m = path.Clean(m)
			if len(m) > len(dest) && strings.HasPrefix(f.Path, m+"/") {
				dest = m
			}
		}
		if dest != "/" {
			f.Path = strings.TrimPrefix(f.Path, dest)
		}
		out[dest] = append(out[dest], f)
	}
	return out
}

// An entry for an existing directory would reset its owner and mode, undoing a volume's chown to the app user.
func filesTar(files []FileEntry, exists func(dir string) bool) (*bytes.Buffer, error) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	seen := map[string]bool{}
	for _, f := range files {
		rel := strings.TrimPrefix(f.Path, "/")
		if rel == "" || strings.HasSuffix(rel, "/") {
			return nil, fmt.Errorf("config file path %q is not a file", f.Path)
		}
		if dir := path.Dir(rel); dir != "." {
			var built string
			for _, seg := range strings.Split(dir, "/") {
				built = path.Join(built, seg)
				if seen[built] {
					continue
				}
				seen[built] = true
				if exists(built) {
					continue
				}
				if err := tw.WriteHeader(&tar.Header{Name: built + "/", Mode: 0o755, Typeflag: tar.TypeDir}); err != nil {
					return nil, fmt.Errorf("tar dir %s: %w", built, err)
				}
			}
		}
		mode := int64(0o644)
		if f.Mode != "" {
			if v, perr := strconv.ParseInt(f.Mode, 8, 32); perr == nil {
				mode = v & 0o777
			}
		}
		if err := tw.WriteHeader(&tar.Header{Name: rel, Mode: mode, Size: int64(len(f.Content))}); err != nil {
			return nil, fmt.Errorf("tar header for %s: %w", f.Path, err)
		}
		if _, err := tw.Write([]byte(f.Content)); err != nil {
			return nil, fmt.Errorf("tar body for %s: %w", f.Path, err)
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	return &buf, nil
}

// Empty or unrecognized falls back to "unless-stopped", the platform's historical default.
func restartPolicy(p string) container.RestartPolicy {
	switch {
	case p == string(container.RestartPolicyDisabled): // "no"
		return container.RestartPolicy{Name: container.RestartPolicyDisabled}
	case p == string(container.RestartPolicyAlways):
		return container.RestartPolicy{Name: container.RestartPolicyAlways}
	case p == string(container.RestartPolicyOnFailure) || strings.HasPrefix(p, string(container.RestartPolicyOnFailure)+":"):
		rp := container.RestartPolicy{Name: container.RestartPolicyOnFailure}
		if _, rest, ok := strings.Cut(p, ":"); ok {
			if n, err := strconv.Atoi(rest); err == nil {
				rp.MaximumRetryCount = n
			}
		}
		return rp
	default:
		return container.RestartPolicy{Name: container.RestartPolicyUnlessStopped}
	}
}

func (e *engineClient) StartContainer(ctx context.Context, id string) error {
	_, err := e.cli.ContainerStart(ctx, id, client.ContainerStartOptions{})
	return wrapNotFound(err)
}

func (e *engineClient) StopContainer(ctx context.Context, id string, timeoutSeconds int) error {
	t := timeoutSeconds
	_, err := e.cli.ContainerStop(ctx, id, client.ContainerStopOptions{Timeout: &t})
	return wrapNotFound(err)
}

func (e *engineClient) RestartContainer(ctx context.Context, id string, timeoutSeconds int) error {
	t := timeoutSeconds
	_, err := e.cli.ContainerRestart(ctx, id, client.ContainerRestartOptions{Timeout: &t})
	return wrapNotFound(err)
}

func (e *engineClient) RemoveContainer(ctx context.Context, id string, force bool) error {
	_, err := e.cli.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: force})
	return wrapNotFound(err)
}

func applyContainerSecurity(cfg *container.Config, hostCfg *container.HostConfig, spec RunSpec) {
	cfg.User = spec.User // "" = image default; "uid:0" under the restricted profile
	hostCfg.CapDrop = spec.CapDrop
	hostCfg.CapAdd = spec.CapAdd
	hostCfg.GroupAdd = spec.GroupAdd
	hostCfg.ReadonlyRootfs = spec.ReadOnlyRootfs
	hostCfg.Resources.Devices = toDeviceMappings(spec.Devices)
	if spec.NoNewPrivileges {
		hostCfg.SecurityOpt = append(hostCfg.SecurityOpt, "no-new-privileges")
	}
	if spec.DisableSELinuxLabel {
		hostCfg.SecurityOpt = append(hostCfg.SecurityOpt, "label=disable")
	}
}

func (e *engineClient) createOneShot(ctx context.Context, spec RunSpec, tweaks ...func(*container.Config)) (string, error) {
	labels := spec.Labels
	if labels == nil {
		labels = map[string]string{}
	}
	labels[ManagedLabel] = "true"

	binds, volMounts := containerVolumeMounts(spec)

	cfg := &container.Config{Image: spec.Image, Env: spec.Env, Entrypoint: imageEntrypoint(spec.Entrypoint), Cmd: spec.Cmd, WorkingDir: spec.WorkingDir, Labels: labels}
	hostCfg := &container.HostConfig{
		Binds:  binds,
		Mounts: volMounts,
		Resources: container.Resources{
			Memory:         spec.MemoryBytes,
			NanoCPUs:       spec.NanoCPUs,
			DeviceRequests: toDeviceRequests(spec.GPUs), // used by the GPU inventory probe
		},
		NetworkMode: container.NetworkMode(spec.NetworkMode),
	}
	applyContainerSecurity(cfg, hostCfg, spec)
	for _, t := range tweaks {
		t(cfg)
	}

	var netCfg *network.NetworkingConfig
	if len(spec.Networks) > 0 && spec.NetworkMode != "host" {
		endpoints := map[string]*network.EndpointSettings{}
		for _, n := range spec.Networks {
			aliases := spec.NetworkAliases
			if extra := spec.AliasesByNetwork[n]; len(extra) > 0 {
				aliases = append(append([]string{}, spec.NetworkAliases...), extra...)
			}
			endpoints[n] = &network.EndpointSettings{Aliases: aliases}
			if slices.Contains(spec.PreferredNetworks, n) {
				endpoints[n].GwPriority = 1
			}
		}
		netCfg = &network.NetworkingConfig{EndpointsConfig: endpoints}
	}

	created, err := e.cli.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config: cfg, HostConfig: hostCfg, NetworkingConfig: netCfg, Name: spec.Name,
	})
	if err != nil {
		return "", err
	}
	return created.ID, nil
}

func (e *engineClient) RunOneShot(ctx context.Context, spec RunSpec) (int, string, error) {
	id, err := e.createOneShot(ctx, spec)
	if err != nil {
		return -1, "", err
	}
	defer func() {
		_, _ = e.cli.ContainerRemove(context.Background(), id, client.ContainerRemoveOptions{Force: true})
	}()

	if _, err := e.cli.ContainerStart(ctx, id, client.ContainerStartOptions{}); err != nil {
		return -1, "", err
	}
	if spec.OnStarted != nil {
		spec.OnStarted()
	}

	wait := e.cli.ContainerWait(ctx, id, client.ContainerWaitOptions{Condition: container.WaitConditionNotRunning})
	var exitCode int
	select {
	case err := <-wait.Error:
		if err != nil {
			return -1, e.collectLogs(id), err
		}
	case st := <-wait.Result:
		exitCode = int(st.StatusCode)
	case <-ctx.Done():
		return -1, e.collectLogs(id), ctx.Err()
	}
	return exitCode, e.collectLogs(id), nil
}

func (e *engineClient) RunOneShotStream(ctx context.Context, spec RunSpec, sink func(LogLine) error) (int, error) {
	id, err := e.createOneShot(ctx, spec)
	if err != nil {
		return -1, err
	}
	defer func() {
		_, _ = e.cli.ContainerRemove(context.Background(), id, client.ContainerRemoveOptions{Force: true})
	}()

	// Wait must be set up before start so a fast-exiting container's status isn't missed.
	wait := e.cli.ContainerWait(ctx, id, client.ContainerWaitOptions{Condition: container.WaitConditionNotRunning})
	if _, err := e.cli.ContainerStart(ctx, id, client.ContainerStartOptions{}); err != nil {
		return -1, err
	}
	if spec.OnStarted != nil {
		spec.OnStarted()
	}

	rc, lerr := e.cli.ContainerLogs(ctx, id, client.ContainerLogsOptions{
		ShowStdout: true, ShowStderr: true, Follow: true,
	})
	if lerr == nil {
		w := &lineWriter{stream: "build", sink: sink}
		_, _ = stdcopy.StdCopy(w, w, rc)
		_ = rc.Close()
	}

	select {
	case err := <-wait.Error:
		if err != nil {
			return -1, err
		}
	case st := <-wait.Result:
		return int(st.StatusCode), nil
	case <-ctx.Done():
		return -1, ctx.Err()
	}
	return -1, nil
}

func (e *engineClient) CopyToVolume(ctx context.Context, volumeName, image, name string, content io.Reader, size int64) error {
	if err := e.settleVolume(ctx, volumeName, image); err != nil {
		return err
	}
	cfg := &container.Config{Image: image, Labels: map[string]string{ManagedLabel: "true"}}
	hostCfg := &container.HostConfig{Binds: []string{volumeName + ":" + treeMount}}
	created, err := e.cli.ContainerCreate(ctx, client.ContainerCreateOptions{Config: cfg, HostConfig: hostCfg})
	if err != nil {
		return err
	}
	defer func() {
		_, _ = e.cli.ContainerRemove(context.Background(), created.ID, client.ContainerRemoveOptions{Force: true})
	}()

	// Stream a single-file tar so large dumps don't buffer in memory.
	pr, pw := io.Pipe()
	go func() {
		tw := tar.NewWriter(pw)
		hdr := &tar.Header{Name: name, Mode: 0o644, Size: size, Typeflag: tar.TypeReg, ModTime: time.Now()}
		if err := tw.WriteHeader(hdr); err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		if _, err := io.Copy(tw, content); err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		_ = tw.Close()
		_ = pw.Close()
	}()
	if _, err := e.cli.CopyToContainer(ctx, created.ID, client.CopyToContainerOptions{DestinationPath: treeMount, Content: pr}); err != nil {
		return fmt.Errorf("copy to volume: %w", err)
	}
	return nil
}

func (e *engineClient) ReadContainerFile(ctx context.Context, containerID, path string) ([]byte, error) {
	res, err := e.cli.CopyFromContainer(ctx, containerID, client.CopyFromContainerOptions{SourcePath: path})
	if err != nil {
		return nil, wrapNotFound(err)
	}
	defer func() { _ = res.Content.Close() }()
	tr := tar.NewReader(res.Content)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		const maxSize = 5 << 20 // 5 MiB — config files are tiny
		return io.ReadAll(io.LimitReader(tr, maxSize))
	}
}

func (e *engineClient) CopyFileFromVolume(ctx context.Context, volumeName, image, file string) (io.ReadCloser, int64, error) {
	cfg := &container.Config{Image: image, Labels: map[string]string{ManagedLabel: "true"}}
	hostCfg := &container.HostConfig{Binds: []string{volumeName + ":/backup:ro"}}
	created, err := e.cli.ContainerCreate(ctx, client.ContainerCreateOptions{Config: cfg, HostConfig: hostCfg})
	if err != nil {
		return nil, 0, err
	}
	cleanup := func() {
		_, _ = e.cli.ContainerRemove(context.Background(), created.ID, client.ContainerRemoveOptions{Force: true})
	}

	res, err := e.cli.CopyFromContainer(ctx, created.ID, client.CopyFromContainerOptions{SourcePath: "/backup/" + file})
	if err != nil {
		cleanup()
		return nil, 0, wrapNotFound(err)
	}
	tr := tar.NewReader(res.Content)
	hdr, err := tr.Next()
	if err != nil {
		_ = res.Content.Close()
		cleanup()
		if errors.Is(err, io.EOF) {
			return nil, 0, ErrNotFound
		}
		return nil, 0, err
	}
	if hdr.Typeflag != tar.TypeReg {
		_ = res.Content.Close()
		cleanup()
		if hdr.Typeflag == tar.TypeDir {
			return nil, 0, ErrIsDirectory
		}
		return nil, 0, ErrNotRegularFile
	}
	return &volumeFileReader{tr: tr, closer: res.Content, cleanup: cleanup}, hdr.Size, nil
}

type volumeFileReader struct {
	tr      *tar.Reader
	closer  io.Closer
	cleanup func()
	once    sync.Once
}

func (r *volumeFileReader) Read(p []byte) (int, error) { return r.tr.Read(p) }

func (r *volumeFileReader) Close() error {
	r.once.Do(func() {
		_ = r.closer.Close()
		r.cleanup()
	})
	return nil
}

func (e *engineClient) collectLogs(id string) string {
	rc, err := e.cli.ContainerLogs(context.Background(), id, client.ContainerLogsOptions{
		ShowStdout: true, ShowStderr: true, Tail: "all",
	})
	if err != nil {
		return ""
	}
	defer func() { _ = rc.Close() }()
	var buf bytes.Buffer
	_, _ = stdcopy.StdCopy(&buf, &buf, rc)
	return buf.String()
}

func (e *engineClient) StreamEvents(ctx context.Context, sink func(EngineEvent) error) error {
	// Filtered in Go: the subscriber cheaply ignores events without an io.miabi.app label.
	evs := e.cli.Events(ctx, client.EventsListOptions{Filters: selectorFilters("type", "container")})
	tr := newEventTranslator(func(id string) (string, error) { return e.containerHealth(ctx, id) })
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-evs.Err:
			return err
		case m := <-evs.Messages:
			for _, ev := range tr.translate(EngineEvent{
				Action:      string(m.Action),
				ContainerID: m.Actor.ID,
				Attributes:  m.Actor.Attributes,
			}) {
				if err := sink(ev); err != nil {
					return err
				}
			}
		}
	}
}

func (e *engineClient) PullImage(ctx context.Context, ref string, auth *RegistryAuth) error {
	opts := client.ImagePullOptions{}
	if enc, err := encodeRegistryAuth(auth); err != nil {
		return fmt.Errorf("encode registry auth: %w", err)
	} else if enc != "" {
		opts.RegistryAuth = enc
	}
	rc, err := e.cli.ImagePull(ctx, ref, opts)
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()
	return readImageProgress(rc, nil)
}

type progressMessage struct {
	Stream      string `json:"stream"`
	Error       string `json:"error"`
	ErrorDetail struct {
		Message string `json:"message"`
	} `json:"errorDetail"`
}

// Docker answers 200 before the work starts, so a failed pull, push or build is only reported inside the stream.
func readImageProgress(r io.Reader, onMessage func(progressMessage)) error {
	dec := json.NewDecoder(r)
	for {
		var msg progressMessage
		if err := dec.Decode(&msg); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if text := cmp.Or(msg.ErrorDetail.Message, msg.Error); text != "" {
			return errors.New(text)
		}
		if onMessage != nil {
			onMessage(msg)
		}
	}
}

func (e *engineClient) TagImage(ctx context.Context, source, target string) error {
	_, err := e.cli.ImageTag(ctx, client.ImageTagOptions{Source: source, Target: target})
	return err
}

func (e *engineClient) PushImage(ctx context.Context, ref string, auth *RegistryAuth) error {
	opts := client.ImagePushOptions{}
	if enc, err := encodeRegistryAuth(auth); err != nil {
		return fmt.Errorf("encode registry auth: %w", err)
	} else if enc != "" {
		opts.RegistryAuth = enc
	}
	rc, err := e.cli.ImagePush(ctx, ref, opts)
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()
	if err := readImageProgress(rc, nil); err != nil {
		return fmt.Errorf("push %s: %w", ref, err)
	}
	return nil
}

func (e *engineClient) BuildImage(ctx context.Context, contextDir, dockerfile, tag string, sink func(LogLine) error) error {
	if dockerfile == "" {
		dockerfile = "Dockerfile"
	}
	tarball, err := archive.Tar(contextDir, compression.None)
	if err != nil {
		return fmt.Errorf("tar build context: %w", err)
	}
	defer func() { _ = tarball.Close() }()

	resp, err := e.cli.ImageBuild(ctx, tarball, client.ImageBuildOptions{
		Tags:       []string{tag},
		Dockerfile: dockerfile,
		Remove:     true,
	})
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	err = readImageProgress(resp.Body, func(msg progressMessage) {
		if line := strings.TrimRight(msg.Stream, "\n"); line != "" && sink != nil {
			_ = sink(LogLine{Stream: "build", Text: line})
		}
	})
	if err != nil {
		return fmt.Errorf("build failed: %w", err)
	}
	return nil
}

func (e *engineClient) InspectImage(ctx context.Context, ref string) (ImageInspect, error) {
	insp, err := e.cli.ImageInspect(ctx, ref)
	if err != nil {
		return ImageInspect{}, wrapNotFound(err)
	}
	digest, fromRepo := insp.ID, false
	// Prefer the repo digest so provenance survives a registry round-trip; a local build only has its ID.
	if len(insp.RepoDigests) > 0 {
		if _, d, ok := strings.Cut(insp.RepoDigests[0], "@"); ok && d != "" {
			digest, fromRepo = d, true
		}
	}
	out := ImageInspect{ID: insp.ID, Digest: digest, RepoDigest: fromRepo, Size: insp.Size}
	if insp.Config != nil {
		out.Env = insp.Config.Env
	}
	return out, nil
}

func (e *engineClient) ImageExists(ctx context.Context, ref string) (bool, error) {
	_, err := e.cli.ImageInspect(ctx, ref)
	if err != nil {
		if cerrdefs.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// A not-found image is success, so GC can prune a row a prior sweep already removed.
func (e *engineClient) RemoveImage(ctx context.Context, ref string, force bool) error {
	_, err := e.cli.ImageRemove(ctx, ref, client.ImageRemoveOptions{Force: force, PruneChildren: true})
	if err != nil && cerrdefs.IsNotFound(err) {
		return nil
	}
	return err
}

// Bounds replay on connect so "all" on a chatty container can't flood the client or pin memory.
const maxLogTail = 5000

func sanitizeTail(tail string) string {
	switch tail {
	case "":
		return "100"
	case "all":
		return strconv.Itoa(maxLogTail)
	}
	n, err := strconv.Atoi(tail)
	if err != nil || n <= 0 {
		return "100"
	}
	if n > maxLogTail {
		return strconv.Itoa(maxLogTail)
	}
	return strconv.Itoa(n)
}

func (e *engineClient) StreamLogs(ctx context.Context, id string, follow bool, tail string, sink func(LogLine) error) error {
	tail = sanitizeTail(tail)
	rc, err := e.cli.ContainerLogs(ctx, id, client.ContainerLogsOptions{
		ShowStdout: true, ShowStderr: true, Follow: follow, Tail: tail,
	})
	if err != nil {
		return wrapNotFound(err)
	}
	defer func() { _ = rc.Close() }()

	stdout := &lineWriter{stream: "stdout", sink: sink}
	stderr := &lineWriter{stream: "stderr", sink: sink}
	_, err = stdcopy.StdCopy(stdout, stderr, rc)
	if errors.Is(err, errSinkStop) || errors.Is(ctx.Err(), context.Canceled) {
		return nil
	}
	return err
}

func (e *engineClient) StreamStats(ctx context.Context, id string, sink func(StatsSample) error) error {
	res, err := e.cli.ContainerStats(ctx, id, client.ContainerStatsOptions{Stream: true})
	if err != nil {
		return wrapNotFound(err)
	}
	defer func() { _ = res.Body.Close() }()

	dec := json.NewDecoder(res.Body)
	for {
		if ctx.Err() != nil {
			return nil
		}
		var s container.StatsResponse
		if err := dec.Decode(&s); err != nil {
			if errors.Is(err, io.EOF) || ctx.Err() != nil {
				return nil
			}
			return err
		}
		if err := sink(sampleFromStats(s)); err != nil {
			return nil
		}
	}
}

func (e *engineClient) StatsOnce(ctx context.Context, id string) (StatsSample, error) {
	// IncludePreviousSample populates PreCPUStats so the CPU delta is non-zero on a single read.
	res, err := e.cli.ContainerStats(ctx, id, client.ContainerStatsOptions{IncludePreviousSample: true})
	if err != nil {
		return StatsSample{}, wrapNotFound(err)
	}
	defer func() { _ = res.Body.Close() }()
	var s container.StatsResponse
	if err := json.NewDecoder(res.Body).Decode(&s); err != nil {
		return StatsSample{}, err
	}
	return sampleFromStats(s), nil
}

func (e *engineClient) EnsureNetwork(ctx context.Context, name string) (string, error) {
	return e.EnsureNetworkSpec(ctx, NetworkSpec{Name: name})
}

func (e *engineClient) CreateNetwork(ctx context.Context, name, driver string, internal bool) (string, error) {
	return e.CreateNetworkSpec(ctx, NetworkSpec{Name: name, Driver: driver, Internal: internal})
}

func createNetworkOptions(spec NetworkSpec) client.NetworkCreateOptions {
	driver := spec.Driver
	if driver == "" {
		driver = "bridge"
	}
	labels := map[string]string{ManagedLabel: "true"}
	for k, v := range spec.Labels {
		labels[k] = v
	}
	opts := client.NetworkCreateOptions{
		Driver:     driver,
		Internal:   spec.Internal,
		Attachable: spec.Attachable,
		Labels:     labels,
		EnableIPv6: spec.EnableIPv6, // nil = daemon default; see NetworkSpec
	}
	if spec.Encrypted {
		opts.Options = map[string]string{"encrypted": ""}
	}
	if spec.Subnet != "" {
		if prefix, perr := netip.ParsePrefix(spec.Subnet); perr == nil {
			cfg := network.IPAMConfig{Subnet: prefix}
			if spec.Gateway != "" {
				if gw, gerr := netip.ParseAddr(spec.Gateway); gerr == nil {
					cfg.Gateway = gw
				}
			}
			opts.IPAM = &network.IPAM{Config: []network.IPAMConfig{cfg}}
		}
	}
	// Empty leaves it to the daemon, which assigns a ULA /64 when EnableIPv6 is set.
	if spec.IPv6Subnet != "" {
		if prefix, perr := netip.ParsePrefix(spec.IPv6Subnet); perr == nil {
			if opts.IPAM == nil {
				opts.IPAM = &network.IPAM{}
			}
			opts.IPAM.Config = append(opts.IPAM.Config, network.IPAMConfig{Subnet: prefix})
		}
	}
	return opts
}

// CreateNetworkSpec always creates the network (errors if the name exists).
func (e *engineClient) CreateNetworkSpec(ctx context.Context, spec NetworkSpec) (string, error) {
	created, err := e.cli.NetworkCreate(ctx, spec.Name, createNetworkOptions(spec))
	if err != nil {
		return "", err
	}
	return created.ID, nil
}

func (e *engineClient) EnsureNetworkSpec(ctx context.Context, spec NetworkSpec) (string, error) {
	if existing, err := e.cli.NetworkInspect(ctx, spec.Name, client.NetworkInspectOptions{}); err == nil {
		return existing.Network.ID, nil
	}
	return e.CreateNetworkSpec(ctx, spec)
}

func (e *engineClient) RemoveNetwork(ctx context.Context, name string) error {
	_, err := e.cli.NetworkRemove(ctx, name, client.NetworkRemoveOptions{})
	if cerrdefs.IsNotFound(err) {
		return nil
	}
	return err
}

func (e *engineClient) NetworkConnect(ctx context.Context, name, containerID string, aliases []string) error {
	_, err := e.cli.NetworkConnect(ctx, name, client.NetworkConnectOptions{
		Container:      containerID,
		EndpointConfig: &network.EndpointSettings{Aliases: aliases},
	})
	// Already attached: treat as success so reconciles are idempotent.
	// Engine 29 says "is already attached to network" where older engines said "already exists".
	if msg := strings.ToLower(fmt.Sprint(err)); err != nil && (strings.Contains(msg, "already exists") || strings.Contains(msg, "already attached")) {
		return nil
	}
	return err
}

func (e *engineClient) NetworkDisconnect(ctx context.Context, name, containerID string, force bool) error {
	_, err := e.cli.NetworkDisconnect(ctx, name, client.NetworkDisconnectOptions{Container: containerID, Force: force})
	// Not attached (or the network/container is gone): nothing to do.
	if cerrdefs.IsNotFound(err) || (err != nil && strings.Contains(strings.ToLower(err.Error()), "is not connected")) {
		return nil
	}
	return err
}

func (e *engineClient) InspectNetwork(ctx context.Context, name string) (NetworkState, error) {
	res, err := e.cli.NetworkInspect(ctx, name, client.NetworkInspectOptions{})
	if cerrdefs.IsNotFound(err) {
		return NetworkState{}, ErrNotFound
	}
	if err != nil {
		return NetworkState{}, err
	}
	st := NetworkState{ID: res.Network.ID, EnableIPv6: res.Network.EnableIPv6}
	for _, cfg := range res.Network.IPAM.Config {
		if cfg.Subnet.IsValid() && cfg.Subnet.Addr().Is6() {
			st.IPv6Subnet = cfg.Subnet.String()
			break
		}
	}
	return st, nil
}

func (e *engineClient) Rootless(ctx context.Context) (bool, error) {
	res, err := e.cli.Info(ctx, client.InfoOptions{})
	if err != nil {
		return false, err
	}
	return stackdocker.IsRootless(res.Info.SecurityOptions), nil
}

func (e *engineClient) ListNetworks(ctx context.Context) ([]Network, error) {
	res, err := e.cli.NetworkList(ctx, client.NetworkListOptions{})
	if err != nil {
		return nil, err
	}
	out := make([]Network, 0, len(res.Items))
	for _, n := range res.Items {
		net := Network{ID: n.ID, Name: n.Name, Driver: n.Driver, Scope: n.Scope, Labels: n.Labels}
		net.EnableIPv6 = n.EnableIPv6
		// Dual-stack IPAM entries come in no guaranteed order, so classify each by family.
		for _, cfg := range n.IPAM.Config {
			if !cfg.Subnet.IsValid() {
				continue
			}
			if cfg.Subnet.Addr().Is4() {
				if net.Subnet == "" {
					net.Subnet, net.Gateway = cfg.Subnet.String(), gatewayString(cfg.Gateway)
				}
				continue
			}
			if net.IPv6Subnet == "" {
				net.IPv6Subnet, net.IPv6Gateway = cfg.Subnet.String(), gatewayString(cfg.Gateway)
			}
		}
		out = append(out, net)
	}
	return out, nil
}

// gatewayString renders an IPAM gateway, which is optional and often unset.
func gatewayString(gw netip.Addr) string {
	if !gw.IsValid() {
		return ""
	}
	return gw.String()
}

func (e *engineClient) CreateVolume(ctx context.Context, name string, labels map[string]string, sizeBytes int64) (Volume, error) {
	return e.CreateVolumeWith(ctx, VolumeSpec{Name: name, Labels: labels, SizeBytes: sizeBytes})
}

func (e *engineClient) CreateVolumeWith(ctx context.Context, spec VolumeSpec) (Volume, error) {
	labels := spec.Labels
	if labels == nil {
		labels = map[string]string{}
	}
	labels[ManagedLabel] = "true"
	// The label is a soft size record; a hard cap needs a sized backing volume layered on separately.
	if spec.SizeBytes > 0 {
		labels[LabelSizeBytes] = strconv.FormatInt(spec.SizeBytes, 10)
	}
	opts := client.VolumeCreateOptions{Name: spec.Name, Labels: labels}
	// NFS/CIFS use the built-in local driver with mount options, so no external plugin is needed.
	if spec.Driver != "" {
		opts.Driver = spec.Driver
	}
	if len(spec.DriverOpts) > 0 {
		opts.DriverOpts = spec.DriverOpts
	}
	// Docker only fails on a missing directory at mount time, so the caller creates it first (storageclass.EnsureDir).
	if p := strings.TrimSpace(spec.DevicePath); p != "" {
		if opts.DriverOpts == nil {
			opts.DriverOpts = map[string]string{}
		}
		opts.DriverOpts["type"] = "none"
		opts.DriverOpts["o"] = "bind"
		opts.DriverOpts["device"] = p
	}
	res, err := e.cli.VolumeCreate(ctx, opts)
	if err != nil {
		return Volume{}, err
	}
	v := res.Volume
	return Volume{Name: v.Name, Driver: v.Driver, Mountpoint: v.Mountpoint, CreatedAt: v.CreatedAt}, nil
}

func (e *engineClient) ListVolumes(ctx context.Context) ([]Volume, error) {
	res, err := e.cli.VolumeList(ctx, client.VolumeListOptions{})
	if err != nil {
		return nil, err
	}
	out := make([]Volume, 0, len(res.Items))
	for _, v := range res.Items {
		out = append(out, Volume{Name: v.Name, Driver: v.Driver, Mountpoint: v.Mountpoint, CreatedAt: v.CreatedAt, Labels: v.Labels})
	}
	return out, nil
}

func (e *engineClient) InspectVolume(ctx context.Context, name string) (Volume, error) {
	res, err := e.cli.VolumeInspect(ctx, name, client.VolumeInspectOptions{})
	if err != nil {
		return Volume{}, wrapNotFound(err)
	}
	v := res.Volume
	return Volume{Name: v.Name, Driver: v.Driver, Mountpoint: v.Mountpoint, CreatedAt: v.CreatedAt, Labels: v.Labels}, nil
}

func (e *engineClient) RemoveVolume(ctx context.Context, name string, force bool) error {
	_, err := e.cli.VolumeRemove(ctx, name, client.VolumeRemoveOptions{Force: force})
	return wrapNotFound(err)
}

func encodeRegistryAuth(auth *RegistryAuth) (string, error) {
	if auth == nil || (auth.Username == "" && auth.Password == "") {
		return "", nil
	}
	return authconfig.Encode(registry.AuthConfig{
		Username:      auth.Username,
		Password:      auth.Password,
		ServerAddress: auth.Server,
	})
}

func wrapNotFound(err error) error {
	if err != nil && cerrdefs.IsNotFound(err) {
		return ErrNotFound
	}
	return err
}

func sampleFromStats(s container.StatsResponse) StatsSample {
	var sample StatsSample

	cpuDelta := float64(s.CPUStats.CPUUsage.TotalUsage) - float64(s.PreCPUStats.CPUUsage.TotalUsage)
	sysDelta := float64(s.CPUStats.SystemUsage) - float64(s.PreCPUStats.SystemUsage)
	cpus := float64(s.CPUStats.OnlineCPUs)
	if cpus == 0 {
		cpus = float64(len(s.CPUStats.CPUUsage.PercpuUsage))
	}
	if sysDelta > 0 && cpuDelta > 0 {
		sample.CPUPercent = (cpuDelta / sysDelta) * cpus * 100.0
	}

	usage := s.MemoryStats.Usage
	if inactive, ok := s.MemoryStats.Stats["inactive_file"]; ok && inactive < usage {
		usage -= inactive
	}
	sample.MemoryUsage = usage
	sample.MemoryLimit = s.MemoryStats.Limit
	if s.MemoryStats.Limit > 0 {
		sample.MemoryPercent = float64(usage) / float64(s.MemoryStats.Limit) * 100.0
	}

	for _, n := range s.Networks {
		sample.NetworkRxBytes += n.RxBytes
		sample.NetworkTxBytes += n.TxBytes
	}
	return sample
}

// errSinkStop signals the log sink asked to stop streaming.
var errSinkStop = errors.New("sink stop")

// lineWriter splits writes into lines and forwards them to a sink.
type lineWriter struct {
	stream string
	sink   func(LogLine) error
	buf    []byte
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		line := string(w.buf[:i])
		w.buf = w.buf[i+1:]
		if err := w.sink(LogLine{Stream: w.stream, Text: line}); err != nil {
			return len(p), errSinkStop
		}
	}
	return len(p), nil
}
