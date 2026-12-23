// Copyright (c) 2026 Jonas Kaninda.
//
// This file is part of Miabi.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     https://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//
// SPDX-License-Identifier: Apache-2.0

package stack

import (
	"crypto/rand"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"
)

const EnvIPv6Prefix = "MIABI_NETWORK_IPV6_ULA_PREFIX"

// The derivation reuses IPv4 octets 2 and 3, so smaller subnets than this would share a /64.
const maxIPv6SubnetPrefix = 24

// GenerateIPv6Prefix returns a random RFC 4193 ULA /48, so two installs (or an install and a LAN) never share one.
func GenerateIPv6Prefix() (string, error) {
	var b [16]byte
	b[0] = 0xfd
	if _, err := rand.Read(b[1:6]); err != nil {
		return "", fmt.Errorf("generate IPv6 prefix: %w", err)
	}
	return netip.PrefixFrom(netip.AddrFrom16(b), 48).String(), nil
}

// ValidateIPv6Prefix accepts an IPv6 prefix of /48 or shorter; an empty one is valid and means "Docker chooses".
func ValidateIPv6Prefix(prefix string) error {
	_, err := parseIPv6Prefix(prefix)
	return err
}

func parseIPv6Prefix(prefix string) (netip.Prefix, error) {
	prefix = strings.TrimSpace(prefix)
	if prefix == "" {
		return netip.Prefix{}, nil
	}
	p, err := netip.ParsePrefix(prefix)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("invalid IPv6 prefix %q: %w", prefix, err)
	}
	if !p.Addr().Is6() || p.Addr().Is4In6() {
		return netip.Prefix{}, fmt.Errorf("IPv6 prefix %q is not an IPv6 prefix", prefix)
	}
	// A /48 leaves exactly the 16 subnet-id bits the derivation needs; anything longer cannot hold them.
	if p.Bits() > 48 {
		return netip.Prefix{}, fmt.Errorf("IPv6 prefix %q must be /48 or shorter to carry a /64 per network", prefix)
	}
	return p.Masked(), nil
}

// DeriveIPv6 maps an IPv4 subnet to a stable /64 under the prefix; an empty prefix returns "" (Docker chooses).
func DeriveIPv6(prefix, ipv4Subnet string) (string, error) {
	base, err := parseIPv6Prefix(prefix)
	if err != nil || !base.IsValid() {
		return "", err
	}
	v4, err := netip.ParsePrefix(strings.TrimSpace(ipv4Subnet))
	if err != nil {
		return "", fmt.Errorf("invalid IPv4 subnet %q: %w", ipv4Subnet, err)
	}
	if !v4.Addr().Is4() {
		return "", fmt.Errorf("subnet %q is not IPv4", ipv4Subnet)
	}
	octets := v4.Addr().As4()
	addr := base.Addr().As16()
	addr[6], addr[7] = octets[1], octets[2]
	return netip.PrefixFrom(netip.AddrFrom16(addr), 64).String(), nil
}

// CheckIPv6Layout refuses a layout in which two networks would derive the same /64, which Docker rejects as an overlap.
func CheckIPv6Layout(prefix, poolCIDR string, subnetPrefix int, platform map[string]string) error {
	if strings.TrimSpace(prefix) == "" {
		return nil
	}
	if err := ValidateIPv6Prefix(prefix); err != nil {
		return err
	}
	if subnetPrefix > maxIPv6SubnetPrefix {
		return fmt.Errorf("with IPv6 on, MIABI_NETWORK_SUBNET_PREFIX must be /%d or larger (got /%d): "+
			"%s derives each network's /64 from the IPv4 subnet's 2nd and 3rd octets, "+
			"so two smaller subnets inside one /24 would get the same /64",
			maxIPv6SubnetPrefix, subnetPrefix, EnvIPv6Prefix)
	}
	var pool netip.Prefix
	if s := strings.TrimSpace(poolCIDR); s != "" {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return fmt.Errorf("invalid network pool %q: %w", poolCIDR, err)
		}
		pool = p.Masked()
	}
	ids := map[[2]byte]string{}
	for _, name := range slices.Sorted(maps.Keys(platform)) {
		v4, err := netip.ParsePrefix(strings.TrimSpace(platform[name]))
		if err != nil || !v4.Addr().Is4() {
			continue
		}
		o := v4.Addr().As4()
		id := [2]byte{o[1], o[2]}
		if other, dup := ids[id]; dup {
			return fmt.Errorf("%s (%s) and %s (%s) would derive the same IPv6 /64; "+
				"they must differ in their 2nd or 3rd octet", other, platform[other], name, platform[name])
		}
		ids[id] = name
		if pool.IsValid() && poolShadows(pool, id) {
			return fmt.Errorf("%s (%s) would derive the same IPv6 /64 as a workspace network carved from %s; "+
				"move it outside the pool's 2nd and 3rd octets", name, platform[name], pool)
		}
	}
	return nil
}

// A pool subnet takes the platform network's /64 when some address in the pool shares its 2nd and 3rd octets.
func poolShadows(pool netip.Prefix, id [2]byte) bool {
	if pool.Bits() < 8 {
		return true
	}
	first := pool.Addr().As4()
	return pool.Contains(netip.AddrFrom4([4]byte{first[0], id[0], id[1], 0}))
}
