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

// Package metadataguard keeps containers off the cloud metadata service on every node via a per-node nftables helper.
package metadataguard

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/jkaninda/logger"
	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/nodeguard"
)

const (
	// ContainerName is the helper's name on every node.
	ContainerName = "mb-metadata-guard"
	// Table is the nftables table the helper owns. Deleting it is the rollback.
	Table = "miabi_metadata_guard"
)

// Metadata endpoints of common clouds: link-local IMDS, Azure wireserver and Alibaba Cloud.
var blockedV4 = []string{"169.254.0.0/16", "168.63.129.16", "100.100.100.200"}

// blockedV6 is AWS's IPv6 IMDS endpoint.
var blockedV6 = []string{"fd00:ec2::254"}

// Where container traffic enters the host: default bridge, user networks' br-<id>, swarm's gateway bridge, and Podman's podman<n>.
var bridgeInterfaces = []string{"docker0", "br-*", "docker_gwbridge", "podman*"}

// Ruleset renders the table; DNS stays open because GCP and Azure resolve through these addresses.
func Ruleset() string {
	var b strings.Builder
	// Declaring then deleting makes the load an atomic replace that also works on first install.
	fmt.Fprintf(&b, "table inet %s {}\ndelete table inet %s\ntable inet %s {\n", Table, Table, Table)
	fmt.Fprintf(&b, "  set metadata4 { type ipv4_addr; flags interval; elements = { %s } }\n", strings.Join(blockedV4, ", "))
	fmt.Fprintf(&b, "  set metadata6 { type ipv6_addr; elements = { %s } }\n", strings.Join(blockedV6, ", "))
	b.WriteString("  chain forward {\n    type filter hook forward priority filter - 1; policy accept;\n")
	for _, iface := range bridgeInterfaces {
		fmt.Fprintf(&b, "    iifname %q ip daddr @metadata4 meta l4proto { tcp, udp } th dport 53 accept\n", iface)
		fmt.Fprintf(&b, "    iifname %q ip daddr @metadata4 counter drop\n", iface)
		fmt.Fprintf(&b, "    iifname %q ip6 daddr @metadata6 counter drop\n", iface)
	}
	b.WriteString("  }\n}\n")
	return b.String()
}

// Validates before applying so a bad ruleset never replaces a good one; a host without nft is reported, not restart-looped.
const guardScript = `set -u
echo "$MB_NFT_RULES" | base64 -d > /tmp/rules.nft
nft() { chroot /host nft "$@"; }
if ! nft --version >/dev/null 2>&1; then
  echo "metadata guard: nft is not installed on this host; containers can still reach the cloud metadata service" >&2
  while :; do sleep 3600; done
fi
apply() {
  if nft -c -f /dev/stdin < /tmp/rules.nft && nft -f /dev/stdin < /tmp/rules.nft; then
    echo "metadata guard: table inet ` + Table + ` applied"
  else
    echo "metadata guard: failed to apply the ruleset" >&2
  fi
}
apply
while sleep 60; do
  nft list table inet ` + Table + ` >/dev/null 2>&1 || apply
done
`

type clusters interface {
	FindByID(id uint) (*models.Cluster, error)
	UpdateColumns(id uint, cols map[string]any) error
}

// Service installs, keeps and removes the guard on nodes.
type Service struct {
	clients  nodeguard.NodeDocker
	servers  nodeguard.Servers
	clusters clusters
	images   nodeguard.ImageResolver
	forced   *bool
}

// NewService returns a guard service; a non-nil forced decides for every cluster, otherwise each has its own switch.
func NewService(clients nodeguard.NodeDocker, servers nodeguard.Servers, clusters clusters, forced *bool) *Service {
	return &Service{clients: clients, servers: servers, clusters: clusters, forced: forced}
}

// SetImageResolver wires the deployment-config resolver for the helper image.
func (s *Service) SetImageResolver(r nodeguard.ImageResolver) { s.images = r }

func (s *Service) spec() docker.RunSpec {
	return nodeguard.Helper{
		Name:        ContainerName,
		Role:        docker.RoleMetadataGuard,
		MemoryBytes: 32 << 20,
		Image:       nodeguard.Image(s.images),
		Script:      guardScript,
		Env:         []string{"MB_NFT_RULES=" + base64.StdEncoding.EncodeToString([]byte(Ruleset()))},
	}.Spec()
}

func (s *Service) wanted(clusterID uint) (bool, error) {
	if s.forced != nil {
		return *s.forced, nil
	}
	c, err := s.clusters.FindByID(clusterID)
	if err != nil {
		return false, err
	}
	return c.MetadataGuardEnabled, nil
}

// Ensure makes the node's guard match this build; a running guard with the same spec is left alone, so it is cheap to call.
func (s *Service) Ensure(ctx context.Context, srv *models.Server, dc docker.Client) error {
	enabled, err := s.wanted(srv.ClusterID)
	if err != nil {
		return err
	}
	if !enabled {
		removed, err := nodeguard.Remove(ctx, dc, ContainerName, nodeguard.Image(s.images), nodeguard.DropTable("inet "+Table))
		if removed && err == nil {
			logger.Info("metadata guard removed", "node", srv.Name)
		}
		return err
	}
	deployed, err := nodeguard.Ensure(ctx, dc, s.spec())
	if deployed {
		logger.Info("metadata guard deployed", "node", srv.Name)
	}
	return err
}

// OnConnect checks the guard as soon as an agent reconnects after a reboot, rather than at the next sweep.
func (s *Service) OnConnect(ctx context.Context, srv *models.Server, _ string, dc docker.Client) {
	ctx, cancel := context.WithTimeout(ctx, nodeguard.OpTimeout)
	defer cancel()
	s.ensureLogged(ctx, srv, dc)
}

func (s *Service) ensureLogged(ctx context.Context, srv *models.Server, dc docker.Client) {
	if err := s.Ensure(ctx, srv, dc); err != nil {
		logger.Warn("metadata guard: could not reconcile", "node", srv.Name, "error", err)
	}
}

// Sweep ensures the guard on every reachable node, the manager included.
func (s *Service) Sweep(ctx context.Context) error {
	return nodeguard.EachNode(ctx, s.servers, s.clients, s.ensureLogged)
}
