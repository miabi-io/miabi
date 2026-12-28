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
	"sync"
	"time"

	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/platformimage"
)

const (
	// OpTimeout bounds the work on one node.
	OpTimeout = 2 * time.Minute

	defaultImage = "busybox:1.36"
	concurrency  = 8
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
	_, _ = fmt.Fprintf(h, "%s\x00%q\x00%q\x00%q\x00%q\x00%v", spec.Image, spec.Entrypoint, spec.Cmd, spec.Env, spec.CapAdd, spec.Binds)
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

// Remove takes a helper off a node and deletes its table; stopping the helper alone deliberately leaves the rules in place.
func Remove(ctx context.Context, dc docker.Client, name, image, table string) (bool, error) {
	if _, err := dc.InspectContainer(ctx, name); err != nil {
		return false, nil
	}
	if err := dc.RemoveContainer(ctx, name, true); err != nil {
		return false, err
	}
	return true, DeleteTable(ctx, dc, name, image, table)
}

// DeleteTable deletes a guard's table; a table that is already gone is not an error.
func DeleteTable(ctx context.Context, dc docker.Client, name, image, table string) error {
	off := hostSpec(fmt.Sprintf("%s-off-%d", name, time.Now().UnixNano()), image,
		"chroot /host nft delete table "+table+" 2>/dev/null; true", nil)
	exit, out, err := dc.RunOneShot(ctx, off)
	if err != nil {
		return err
	}
	if exit != 0 {
		return fmt.Errorf("remove table %s: exited %d: %s", table, exit, out)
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
