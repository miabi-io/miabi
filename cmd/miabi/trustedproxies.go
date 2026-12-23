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

package main

import (
	"context"
	"time"

	"github.com/jkaninda/logger"
	"github.com/miabi-io/miabi/internal/config"
	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/pkg/stack"
)

var loopbackProxies = []string{"127.0.0.1/32", "::1/128"}

// An empty list makes okapi believe the leftmost X-Forwarded-For from any peer, so unset never means "trust all".
func defaultTrustedProxies(cfg *config.Config) {
	if len(cfg.TrustedProxies) > 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var nets []docker.Network
	if dc, err := docker.New(); err == nil {
		nets, _ = dc.ListNetworks(ctx)
		_ = dc.Close()
	}
	proxies, found := trustedProxiesFrom(nets, cfg.InternalNetwork)
	cfg.TrustedProxies = proxies
	if !found {
		logger.Warn("MIABI_TRUSTED_PROXIES is unset and Miabi's private network was not found; trusting the default private subnet", "proxies", proxies)
		return
	}
	logger.Info("MIABI_TRUSTED_PROXIES defaulted to Miabi's private network", "proxies", proxies)
}

// Never the proxy network: tenant app containers share it and could forge their address.
func trustedProxiesFrom(nets []docker.Network, name string) ([]string, bool) {
	proxies := append([]string{}, loopbackProxies...)
	for _, n := range nets {
		if !isInternalNetwork(n, name) {
			continue
		}
		for _, subnet := range []string{n.Subnet, n.IPv6Subnet} {
			if subnet != "" {
				proxies = append(proxies, subnet)
			}
		}
		if len(proxies) > len(loopbackProxies) {
			return proxies, true
		}
	}
	return append(proxies, stack.DefaultInternalSubnet), false
}

func isInternalNetwork(n docker.Network, name string) bool {
	if name != "" && n.Name == name {
		return true
	}
	role, _ := docker.LabelValue(n.Labels, docker.LabelRole)
	return role == docker.RolePlatformInternal
}
