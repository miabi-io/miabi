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
	"net/netip"
	"testing"
)

func TestDeriveIPv6(t *testing.T) {
	const ula = "fd42:6d69:6162::/48"

	cases := map[string]string{
		"10.64.5.0/24":   "fd42:6d69:6162:4005::/64",
		"10.64.0.0/24":   "fd42:6d69:6162:4000::/64",
		"10.79.255.0/24": "fd42:6d69:6162:4fff::/64",
		"172.20.3.0/24":  "fd42:6d69:6162:1403::/64",
	}
	for v4, want := range cases {
		got, err := DeriveIPv6(ula, v4)
		if err != nil {
			t.Fatalf("%s: %v", v4, err)
		}
		if got != want {
			t.Errorf("DeriveIPv6(%s) = %s, want %s", v4, got, want)
		}
	}
}

// Each default-pool subnet must map to a distinct /64, or the second network create would fail.
func TestDeriveIPv6IsUniqueAcrossTheDefaultPool(t *testing.T) {
	const ula = "fd42:6d69:6162::/48"
	seen := map[string]string{}
	// 10.64.0.0/12 carved into /24s: second octet 64-79, third octet 0-255.
	for b := 64; b < 80; b++ {
		for c := 0; c < 256; c++ {
			v4 := netPrefix(b, c)
			got, err := DeriveIPv6(ula, v4)
			if err != nil {
				t.Fatalf("%s: %v", v4, err)
			}
			if prev, dup := seen[got]; dup {
				t.Fatalf("%s and %s both map to %s", prev, v4, got)
			}
			seen[got] = v4
		}
	}
	if len(seen) != 4096 {
		t.Fatalf("mapped %d subnets, want 4096 (the pool's size)", len(seen))
	}
}

func netPrefix(b, c int) string {
	return "10." + itoa(b) + "." + itoa(c) + ".0/24"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var out []byte
	for n > 0 {
		out = append([]byte{byte('0' + n%10)}, out...)
		n /= 10
	}
	return string(out)
}

// An empty prefix means "let the daemon assign a ULA", not an error.
func TestDeriveIPv6EmptyPrefixMeansAuto(t *testing.T) {
	got, err := DeriveIPv6("", "10.64.5.0/24")
	if err != nil || got != "" {
		t.Fatalf("got (%q, %v), want an empty subnet and no error", got, err)
	}
}

func TestDeriveIPv6RejectsBadInput(t *testing.T) {
	cases := []struct{ name, ula, v4 string }{
		{"not a prefix", "nonsense", "10.64.5.0/24"},
		{"v4 prefix as ULA", "10.0.0.0/8", "10.64.5.0/24"},
		// Longer than /48 leaves no room for the 16-bit subnet id.
		{"prefix too long", "fd42:6d69:6162:1::/64", "10.64.5.0/24"},
		{"bad subnet", "fd42:6d69:6162::/48", "not-a-subnet"},
		{"v6 given as the v4 subnet", "fd42:6d69:6162::/48", "fd00::/64"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := DeriveIPv6(c.ula, c.v4); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestAGeneratedPrefixIsARandomULA48(t *testing.T) {
	seen := map[string]bool{}
	for range 64 {
		p, err := GenerateIPv6Prefix()
		if err != nil {
			t.Fatal(err)
		}
		pfx, err := netip.ParsePrefix(p)
		if err != nil {
			t.Fatalf("%q does not parse: %v", p, err)
		}
		if pfx.Bits() != 48 || pfx.Addr().As16()[0] != 0xfd || pfx.Masked() != pfx {
			t.Fatalf("%s is not an fd00::/8 /48", p)
		}
		if err := ValidateIPv6Prefix(p); err != nil {
			t.Fatalf("generated %s fails validation: %v", p, err)
		}
		seen[p] = true
	}
	// 40 random bits: a repeat in 64 draws means the randomness is gone, not bad luck.
	if len(seen) != 64 {
		t.Fatalf("got %d distinct prefixes in 64 draws", len(seen))
	}
}

func TestTheDefaultLayoutDerivesDistinctPlatformSubnets(t *testing.T) {
	const prefix = "fd42:6d69:6162::/48"
	err := CheckIPv6Layout(prefix, DefaultPoolCIDR, DefaultSubnetPrefix, map[string]string{
		"proxy": DefaultSubnet, "internal": DefaultInternalSubnet,
	})
	if err != nil {
		t.Fatal(err)
	}
	for v4, want := range map[string]string{
		DefaultInternalSubnet: "fd42:6d69:6162:3e00::/64",
		DefaultSubnet:         "fd42:6d69:6162:3f00::/64",
	} {
		if got, _ := DeriveIPv6(prefix, v4); got != want {
			t.Errorf("%s derives %s, want %s", v4, got, want)
		}
	}
}

func TestIPv6LayoutCollisionsAreRefused(t *testing.T) {
	const prefix = "fd42:6d69:6162::/48"
	cases := []struct {
		name, prefix, pool string
		size               int
		platform           map[string]string
	}{
		{"subnets smaller than a /24 share a /64", prefix, DefaultPoolCIDR, 26, nil},
		{"platform networks that differ only in the first octet", prefix, DefaultPoolCIDR, 24,
			map[string]string{"proxy": "10.63.0.0/16", "internal": "172.63.0.0/16"}},
		{"a platform network inside the pool's octets", prefix, DefaultPoolCIDR, 24,
			map[string]string{"proxy": "192.70.3.0/24"}},
		{"a prefix too long to carry a subnet id", "fd42:6d69:6162:1::/64", DefaultPoolCIDR, 24, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := CheckIPv6Layout(c.prefix, c.pool, c.size, c.platform); err == nil {
				t.Fatal("expected the layout to be refused")
			}
		})
	}
}

func TestNoPrefixMeansNoLayoutCheck(t *testing.T) {
	if err := CheckIPv6Layout("", DefaultPoolCIDR, 28, nil); err != nil {
		t.Fatalf("an empty prefix leaves addressing to Docker, so nothing can collide: %v", err)
	}
}
