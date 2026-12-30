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
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jkaninda/logger"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

const (
	dnsRestoreTimeout = 2 * time.Minute
	renameBackTries   = 5
)

var renameBackDelay = 200 * time.Millisecond

// Leaving a swarm wipes the DNS records of every container on the daemon, and a rename is the only way to re-register them without detaching.
func (e *engineClient) restoreContainerDNS(ctx context.Context) {
	// A caller that gave up must not leave the host without DNS, or a container under its temporary name.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dnsRestoreTimeout)
	defer cancel()

	res, err := e.cli.ContainerList(ctx, client.ContainerListOptions{})
	if err != nil {
		logger.Error("left the swarm, but could not restore container DNS; restart Docker on this node", "error", err)
		return
	}
	for _, c := range res.Items {
		if !usesDockerDNS(c) {
			continue
		}
		name := strings.TrimPrefix(c.Names[0], "/")
		if err := e.renameAndBack(ctx, c.ID, name); err != nil {
			logger.Error("left the swarm, but could not restore a container's DNS; restart Docker on this node",
				"container", name, "id", c.ID, "error", err)
		}
	}
}

func (e *engineClient) renameAndBack(ctx context.Context, id, name string) error {
	if _, err := e.cli.ContainerRename(ctx, id, client.ContainerRenameOptions{NewName: name + "-" + id[:min(12, len(id))]}); err != nil {
		return err
	}
	var errs []error
	for range renameBackTries {
		_, err := e.cli.ContainerRename(ctx, id, client.ContainerRenameOptions{NewName: name})
		if err == nil {
			return nil
		}
		errs = append(errs, err)
		time.Sleep(renameBackDelay)
	}
	return errors.Join(errs...)
}

// Docker's embedded DNS serves only user-defined networks.
func usesDockerDNS(c container.Summary) bool {
	if len(c.Names) == 0 || c.NetworkSettings == nil {
		return false
	}
	for name := range c.NetworkSettings.Networks {
		if name != "bridge" && name != "host" && name != "none" {
			return true
		}
	}
	return false
}
