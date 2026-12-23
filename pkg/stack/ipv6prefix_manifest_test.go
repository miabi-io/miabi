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
	"context"
	"path/filepath"
	"slices"
	"testing"
)

const testPrefix = "fd42:6d69:6162::/48"

func dualStackManifest() *Manifest {
	m := Defaults("miabi/miabi:test")
	m.Domain = "miabi.example.com"
	on := true
	m.Network.IPv6, m.InternalNetwork.IPv6 = &on, &on
	m.Install.Pool.IPv6ULAPrefix = testPrefix
	return m
}

// Turning IPv6 on later must find the prefix already fixed, so it is generated even with IPv6 off.
func TestThePrefixIsGeneratedOnceAndSurvivesASave(t *testing.T) {
	m := Defaults("miabi/miabi:test")
	m.Domain = "miabi.example.com"
	if err := m.Normalize(); err != nil {
		t.Fatal(err)
	}
	first := m.IPv6Prefix()
	if err := ValidateIPv6Prefix(first); err != nil || first == "" {
		t.Fatalf("prefix = %q (%v), want a generated /48", first, err)
	}
	path := filepath.Join(t.TempDir(), "miabi.yaml")
	if err := Save(path, m); err != nil {
		t.Fatal(err)
	}
	back, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := back.Normalize(); err != nil {
		t.Fatal(err)
	}
	if back.IPv6Prefix() != first {
		t.Fatalf("prefix changed across save and load: %s -> %s", first, back.IPv6Prefix())
	}
	if !slices.Contains(controlPlaneEnv(back), EnvIPv6Prefix+"="+first) {
		t.Errorf("the control plane does not receive %s", EnvIPv6Prefix)
	}
}

func TestAPrefixPassedAsEnvMovesIntoThePool(t *testing.T) {
	m := Defaults("miabi/miabi:test")
	m.Domain = "miabi.example.com"
	m.Env = map[string]string{EnvIPv6Prefix: testPrefix}
	if err := m.Normalize(); err != nil {
		t.Fatal(err)
	}
	if m.Install.Pool.IPv6ULAPrefix != testPrefix {
		t.Errorf("pool prefix = %q, want %s", m.Install.Pool.IPv6ULAPrefix, testPrefix)
	}
	if _, ok := m.Env[EnvIPv6Prefix]; ok {
		t.Errorf("%s stayed in server.env; the pool block is its one home", EnvIPv6Prefix)
	}
}

func TestTwoDifferentPrefixesAreRefused(t *testing.T) {
	m := Defaults("miabi/miabi:test")
	m.Domain = "miabi.example.com"
	m.Install.Pool.IPv6ULAPrefix = testPrefix
	m.Env = map[string]string{EnvIPv6Prefix: "fd11:2233:4455::/48"}
	if err := m.Normalize(); err == nil {
		t.Fatal("a prefix in both the pool and server.env was accepted")
	}
}

func TestAFlatManifestKeepsThePrefixInEnv(t *testing.T) {
	m := Defaults("miabi/miabi:test")
	m.Domain = "miabi.example.com"
	m.kinded = false
	if err := m.Normalize(); err != nil {
		t.Fatal(err)
	}
	got := m.Env[EnvIPv6Prefix]
	if got == "" || got != m.IPv6Prefix() {
		t.Fatalf("env %s = %q, want the generated prefix", EnvIPv6Prefix, got)
	}
	if err := m.Normalize(); err != nil || m.Env[EnvIPv6Prefix] != got {
		t.Fatalf("a second normalize changed the prefix to %q (%v)", m.Env[EnvIPv6Prefix], err)
	}
}

func TestACollidingLayoutIsRefusedOnlyWithIPv6(t *testing.T) {
	m := Defaults("miabi/miabi:test")
	m.Domain = "miabi.example.com"
	m.Install.Pool.SubnetPrefix = 26
	if err := m.Normalize(); err != nil {
		t.Fatalf("an IPv4-only install with /26 subnets was refused: %v", err)
	}
	m = dualStackManifest()
	m.Install.Pool.SubnetPrefix = 26
	if err := m.Normalize(); err == nil {
		t.Fatal("IPv6 with /26 workspace subnets was accepted")
	}
}

func TestPlatformNetworksAreCreatedOnTheirDerivedSubnets(t *testing.T) {
	m := dualStackManifest()
	if err := m.Normalize(); err != nil {
		t.Fatal(err)
	}
	e := newNetEngine()
	if err := New(e, nil, "").ensureNetwork(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		m.Network.Name:         "fd42:6d69:6162:3f00::/64",
		m.InternalNetwork.Name: "fd42:6d69:6162:3e00::/64",
	}
	for name, v6 := range want {
		if e.v6subnets[name] != v6 {
			t.Errorf("%s got %q, want %s", name, e.v6subnets[name], v6)
		}
	}
	if got := m.Install.ServerTrustedProxies; !slices.Equal(got, []string{DefaultInternalSubnet, want[m.InternalNetwork.Name]}) {
		t.Errorf("server.trustedProxies = %q, want the internal /64 only", got)
	}
}

// Docker keeps an existing network's subnet, so the upgrade trusts the one it has, not the derived one.
func TestTheOldULATrustBecomesTheRealInternalSubnet(t *testing.T) {
	m := dualStackManifest()
	m.Install.ServerTrustedProxies = []string{DefaultInternalSubnet, legacyIPv6Trust}
	if err := m.Normalize(); err != nil {
		t.Fatal(err)
	}
	e := newNetEngine()
	e.networks[m.InternalNetwork.Name] = true
	e.v6subnets[m.InternalNetwork.Name] = "fd99:1:2:3::/64"
	if err := New(e, nil, "").ensureNetwork(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if got := m.Install.ServerTrustedProxies; !slices.Equal(got, []string{DefaultInternalSubnet, "fd99:1:2:3::/64"}) {
		t.Errorf("server.trustedProxies = %q, want fc00::/7 replaced by the network's own /64", got)
	}
}

func TestTrustIsLeftAloneWhenTheSubnetIsUnknownOrTheOperatorsOwn(t *testing.T) {
	for name, tc := range map[string]struct {
		trust  []string
		actual string
	}{
		"an old client that cannot read the subnet": {[]string{DefaultInternalSubnet, legacyIPv6Trust}, ""},
		"an operator's own list":                    {[]string{DefaultInternalSubnet, "fd00:abcd::/64"}, "fd99:1:2:3::/64"},
	} {
		t.Run(name, func(t *testing.T) {
			m := dualStackManifest()
			m.Install.ServerTrustedProxies = slices.Clone(tc.trust)
			if err := m.Normalize(); err != nil {
				t.Fatal(err)
			}
			e := newNetEngine()
			e.networks[m.InternalNetwork.Name] = true
			e.v6subnets[m.InternalNetwork.Name] = tc.actual
			if err := New(e, nil, "").ensureNetwork(context.Background(), m); err != nil {
				t.Fatal(err)
			}
			if got := m.Install.ServerTrustedProxies; !slices.Equal(got, tc.trust) {
				t.Errorf("server.trustedProxies = %q, want it unchanged: %q", got, tc.trust)
			}
		})
	}
}

func TestRenumberMovesPlatformNetworksOntoTheirDerivedSubnets(t *testing.T) {
	m := dualStackManifest()
	if err := m.Normalize(); err != nil {
		t.Fatal(err)
	}
	e := newNetEngine()
	for _, n := range []string{m.Network.Name, m.InternalNetwork.Name} {
		e.networks[n] = true
		e.v6subnets[n] = "fd99:" + n[len(n)-2:] + "::/64"
	}
	e.attached["gateway"] = map[string][]string{m.Network.Name: {"miabi-gateway"}, m.InternalNetwork.Name: nil}

	s := New(e, nil, "")
	if err := s.ensureNetwork(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if e.v6subnets[m.Network.Name] == "fd42:6d69:6162:3f00::/64" {
		t.Fatal("a converge without the renumber option moved an existing network")
	}

	got, err := s.IPv6Renumbers(context.Background(), m)
	if err != nil || len(got) != 2 {
		t.Fatalf("IPv6Renumbers = %v, %v; want both platform networks", got, err)
	}
	s.AllowNetworkRecreate()
	s.AllowIPv6Renumber()
	if err := s.ensureNetwork(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if e.v6subnets[m.Network.Name] != "fd42:6d69:6162:3f00::/64" || e.v6subnets[m.InternalNetwork.Name] != "fd42:6d69:6162:3e00::/64" {
		t.Fatalf("subnets after renumber = %v", e.v6subnets)
	}
	if _, ok := e.attached["gateway"][m.Network.Name]; !ok {
		t.Fatal("the gateway was not reattached after the renumber")
	}
	if got, _ := s.IPv6Renumbers(context.Background(), m); len(got) != 0 {
		t.Fatalf("networks still reported for renumber: %v", got)
	}
}
