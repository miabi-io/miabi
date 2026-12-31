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

// Package nodeguard deploys the per-node helper containers that load host nftables rules.
package nodeguard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/platformimage"
)

const (
	// OpTimeout bounds the work on one node.
	OpTimeout = 2 * time.Minute

	defaultImage  = "busybox:1.36"
	concurrency   = 8
	statusTimeout = 10 * time.Second
	// clusterWait keeps a slow node from holding a request; the work carries on after it.
	clusterWait = 20 * time.Second
)

// NodeDocker resolves the Docker client for a node id.
type NodeDocker interface {
	For(serverID uint) (docker.Client, error)
}

// ImageResolver resolves a deployment-config catalog key to an image ref.
type ImageResolver interface {
	Ref(key string) string
}

// Servers lists the nodes to guard.
type Servers interface {
	List() ([]models.Server, error)
}

// Image is the helper image, from the catalog when it names one.
func Image(images ImageResolver) string {
	if images != nil {
		if r := images.Ref(platformimage.KeyHelper); r != "" {
			return r
		}
	}
	return defaultImage
}

// Helper describes one guard container; the host's own binaries are reached through chroot /host.
type Helper struct {
	Name   string
	Role   string
	Image  string
	Script string
	Env    []string
	// CapAdd is granted on top of the NET_ADMIN and SYS_CHROOT every guard needs.
	CapAdd      []string
	MemoryBytes int64
}

func hostSpec(name, image, script string, capAdd []string) docker.RunSpec {
	return docker.RunSpec{
		Name:        name,
		Image:       image,
		Entrypoint:  []string{"/bin/sh", "-c"},
		Cmd:         []string{script},
		NetworkMode: "host",
		CapDrop:     []string{"ALL"},
		CapAdd:      append([]string{"NET_ADMIN", "SYS_CHROOT"}, capAdd...),
		Binds:       []docker.BindMount{{Source: "/", Target: "/host", ReadOnly: true}},
		// SELinux otherwise keeps the helper off the engine's socket and other containers' network namespaces.
		DisableSELinuxLabel: true,
	}
}

// Spec is the helper's container, stamped with a hash of everything that would require recreating it.
func (h Helper) Spec() docker.RunSpec {
	spec := hostSpec(h.Name, h.Image, h.Script, h.CapAdd)
	spec.Env = h.Env
	spec.RestartPolicy = "always"
	spec.MemoryBytes = h.MemoryBytes
	spec.Labels = map[string]string{docker.LabelRole: h.Role}
	spec.Labels[docker.LabelSpecHash] = specHash(spec)
	return spec
}

func specHash(spec docker.RunSpec) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%s\x00%q\x00%q\x00%q\x00%q\x00%v\x00%t", spec.Image, spec.Entrypoint, spec.Cmd, spec.Env, spec.CapAdd, spec.Binds, spec.DisableSELinuxLabel)
	return hex.EncodeToString(h.Sum(nil))[:24]
}

// Ensure makes the node's helper match want and reports whether it was (re)deployed.
func Ensure(ctx context.Context, dc docker.Client, want docker.RunSpec) (bool, error) {
	if cur, err := dc.InspectContainer(ctx, want.Name); err == nil &&
		cur.Labels[docker.LabelSpecHash] == want.Labels[docker.LabelSpecHash] && cur.State == "running" {
		return false, nil
	}
	if present, err := dc.ImageExists(ctx, want.Image); err != nil || !present {
		if err := dc.PullImage(ctx, want.Image, nil); err != nil {
			return false, fmt.Errorf("pull %s: %w", want.Image, err)
		}
	}
	_ = dc.RemoveContainer(ctx, want.Name, true)
	if _, err := dc.RunContainer(ctx, want); err != nil {
		return false, fmt.Errorf("run %s: %w", want.Name, err)
	}
	return true, nil
}

// Remove takes a helper off a node and runs its cleanup; stopping the helper alone deliberately leaves the rules in place.
func Remove(ctx context.Context, dc docker.Client, name, image, cleanup string, capAdd ...string) (bool, error) {
	if _, err := dc.InspectContainer(ctx, name); err != nil {
		return false, nil
	}
	if err := dc.RemoveContainer(ctx, name, true); err != nil {
		return false, err
	}
	return true, CleanUp(ctx, dc, name, image, cleanup, capAdd...)
}

// DropTable is the cleanup of a guard with one table on the host; a table that is already gone is not an error.
func DropTable(table string) string {
	return "chroot /host nft delete table " + table + " 2>/dev/null; true"
}

// CleanUp runs a guard's cleanup script on the node.
func CleanUp(ctx context.Context, dc docker.Client, name, image, script string, capAdd ...string) error {
	off := hostSpec(fmt.Sprintf("%s-off-%d", name, time.Now().UnixNano()), image, script, capAdd)
	exit, out, err := dc.RunOneShot(ctx, off)
	if err != nil {
		return err
	}
	if exit != 0 {
		return fmt.Errorf("clean up after %s: exited %d: %s", name, exit, out)
	}
	return nil
}

// EachNode runs fn on every reachable node, the manager included.
func EachNode(ctx context.Context, servers Servers, clients NodeDocker, fn func(ctx context.Context, srv *models.Server, dc docker.Client)) error {
	list, err := servers.List()
	if err != nil {
		return err
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, concurrency)
	for i := range list {
		srv := list[i]
		if !srv.IsLocal && srv.Status == models.ServerStatusOffline {
			continue
		}
		dc, err := clients.For(srv.ID)
		if err != nil {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			octx, cancel := context.WithTimeout(ctx, OpTimeout)
			defer cancel()
			fn(octx, &srv, dc)
		}()
	}
	wg.Wait()
	return nil
}

// OnNodes runs fn on the given nodes at once; it stops waiting for slow ones but lets them finish.
func OnNodes(ctx context.Context, nodes []models.Server, fn func(ctx context.Context, srv *models.Server)) {
	var wg sync.WaitGroup
	for i := range nodes {
		srv := nodes[i]
		wg.Add(1)
		go func() {
			defer wg.Done()
			nctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), OpTimeout)
			defer cancel()
			fn(nctx, &srv)
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(clusterWait):
	}
}

// Query runs a shell command in a node's helper and returns its output.
func Query(ctx context.Context, dc docker.Client, name, command string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	// A TTY gives one plain stream; without it Docker multiplexes stdout and stderr.
	stream, err := dc.Exec(ctx, name, docker.ExecOptions{Cmd: []string{"/bin/sh", "-c", command}, Tty: true})
	if err != nil {
		return "", err
	}
	stop := context.AfterFunc(ctx, func() { _ = stream.Close() })
	defer func() {
		if stop() {
			_ = stream.Close()
		}
	}()
	out, err := io.ReadAll(io.LimitReader(stream, 64<<10))
	return string(out), err
}
