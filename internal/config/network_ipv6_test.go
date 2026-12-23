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

package config

import "testing"

func poolConfig(ipv6 bool, prefix string, subnetPrefix int) *Config {
	return &Config{
		NetworkPoolCIDR:      "10.64.0.0/12",
		NetworkSubnetPrefix:  subnetPrefix,
		NetworkIPv6:          ipv6,
		NetworkIPv6ULAPrefix: prefix,
	}
}

// Two /26s in one /24 would derive the same /64, and Docker refuses the second as an overlap.
func TestIPv6RefusesSubnetsSmallerThanA24(t *testing.T) {
	if err := poolConfig(true, "fd42:6d69:6162::/48", 26).validateNetworkPool(); err == nil {
		t.Fatal("IPv6 with /26 workspace subnets was accepted")
	}
	if err := poolConfig(false, "fd42:6d69:6162::/48", 26).validateNetworkPool(); err != nil {
		t.Fatalf("IPv4-only /26 subnets were refused: %v", err)
	}
}

func TestADefaultIPv6LayoutBoots(t *testing.T) {
	if err := poolConfig(true, "fd42:6d69:6162::/48", 24).validateNetworkPool(); err != nil {
		t.Fatal(err)
	}
}

func TestAMalformedIPv6PrefixIsRefused(t *testing.T) {
	for _, p := range []string{"nonsense", "10.0.0.0/8", "fd42:6d69:6162:1::/64"} {
		if err := poolConfig(false, p, 24).validateNetworkPool(); err == nil {
			t.Errorf("%q was accepted", p)
		}
	}
}

func TestAProxySubnetInsideThePoolOctetsIsRefused(t *testing.T) {
	c := poolConfig(true, "fd42:6d69:6162::/48", 24)
	c.ProxySubnet = "192.70.0.0/16"
	if err := c.validateNetworkPool(); err == nil {
		t.Fatal("a proxy subnet deriving a workspace /64 was accepted")
	}
}
