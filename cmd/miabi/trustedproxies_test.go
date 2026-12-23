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
	"slices"
	"testing"

	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/pkg/stack"
)

func TestTrustedProxiesFromInternalNetwork(t *testing.T) {
	nets := []docker.Network{
		{Name: "miabi-proxy", Subnet: "10.63.0.0/16"},
		{Name: "stack-internal", Subnet: "172.20.0.0/16", IPv6Subnet: "fd00:1::/64", Labels: map[string]string{docker.LabelRole: docker.RolePlatformInternal}},
	}
	got, found := trustedProxiesFrom(nets, "")
	want := []string{"127.0.0.1/32", "::1/128", "172.20.0.0/16", "fd00:1::/64"}
	if !found || !slices.Equal(got, want) {
		t.Fatalf("got %v %v, want %v", got, found, want)
	}
	if got, _ := trustedProxiesFrom(nets, "stack-internal"); !slices.Contains(got, "172.20.0.0/16") {
		t.Fatalf("named network not used: %v", got)
	}
}

func TestTrustedProxiesFallBackToTheDefaultSubnet(t *testing.T) {
	got, found := trustedProxiesFrom([]docker.Network{{Name: "miabi-proxy", Subnet: "10.63.0.0/16"}}, "miabi-internal")
	want := []string{"127.0.0.1/32", "::1/128", stack.DefaultInternalSubnet}
	if found || !slices.Equal(got, want) {
		t.Fatalf("got %v %v, want %v", got, found, want)
	}
	if slices.Contains(got, "10.63.0.0/16") {
		t.Fatal("the proxy network holds tenant apps and must never be trusted")
	}
}
