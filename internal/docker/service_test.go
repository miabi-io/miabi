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
	"slices"
	"testing"

	"github.com/moby/moby/api/types/mount"
)

// The workspace-scoped app name on the shared network would collide across workspaces.
func TestBuildSwarmServiceSpecIngressAliases(t *testing.T) {
	spec := buildSwarmServiceSpec(ServiceSpec{
		Name:           "mb-app-abc-1",
		Image:          "nginx",
		Networks:       []string{"mb-ws-1-overlay"},
		NetworkAliases: []string{"mb-app-abc-1", "web"},
		IngressNetwork: "miabi-ingress",
		IngressAlias:   "mb-app-abc-1",
	})

	nets := spec.TaskTemplate.Networks
	if len(nets) != 2 {
		t.Fatalf("expected 2 network attachments, got %d", len(nets))
	}

	byTarget := map[string][]string{}
	for _, n := range nets {
		byTarget[n.Target] = n.Aliases
	}

	ws, ok := byTarget["mb-ws-1-overlay"]
	if !ok {
		t.Fatal("workspace overlay attachment missing")
	}
	if len(ws) != 2 || ws[0] != "mb-app-abc-1" || ws[1] != "web" {
		t.Fatalf("workspace overlay should carry both aliases, got %v", ws)
	}

	ing, ok := byTarget["miabi-ingress"]
	if !ok {
		t.Fatal("ingress overlay attachment missing")
	}
	if len(ing) != 1 || ing[0] != "mb-app-abc-1" {
		t.Fatalf("ingress overlay should carry only the unique alias, got %v", ing)
	}
}

// A cluster on hosts without IPVS asks for dnsrr; anything else must keep the virtual IP.
func TestBuildSwarmServiceSpecEndpointMode(t *testing.T) {
	for mode, want := range map[string]string{"": "vip", "vip": "vip", "dnsrr": "dnsrr", "bogus": "vip"} {
		spec := buildSwarmServiceSpec(ServiceSpec{Name: "svc", Image: "nginx", EndpointMode: mode})
		if got := string(spec.EndpointSpec.Mode); got != want {
			t.Errorf("EndpointMode %q built mode %q, want %q", mode, got, want)
		}
	}
}

func TestBuildSwarmServiceSpecMountDrivers(t *testing.T) {
	spec := buildSwarmServiceSpec(ServiceSpec{
		Name:   "svc",
		Image:  "nginx",
		Mounts: map[string]string{"mb-vol-1-share": "/data", "mb-vol-1-local": "/cache"},
		MountDrivers: map[string]ServiceMountDriver{
			"mb-vol-1-share": {Name: "local", Options: map[string]string{"type": "nfs", "device": ":/exports/app", "o": "addr=10.0.0.5,rw"}},
		},
	})

	byTarget := map[string]*mount.VolumeOptions{}
	for _, m := range spec.TaskTemplate.ContainerSpec.Mounts {
		byTarget[m.Target] = m.VolumeOptions
	}

	share := byTarget["/data"]
	if share == nil || share.DriverConfig == nil {
		t.Fatal("shared mount must carry a volume driver config")
	}
	if share.DriverConfig.Name != "local" || share.DriverConfig.Options["type"] != "nfs" {
		t.Fatalf("driver config = %+v, want local/nfs", share.DriverConfig)
	}
	if vo := byTarget["/cache"]; vo != nil {
		t.Fatalf("a mount without a driver config must not get VolumeOptions, got %+v", vo)
	}
}

func TestBuildSwarmServiceSpecReadOnlyMounts(t *testing.T) {
	spec := buildSwarmServiceSpec(ServiceSpec{
		Name:           "svc",
		Image:          "nginx",
		Mounts:         map[string]string{"mb-vol-1-assets": "/assets", "mb-vol-1-data": "/data"},
		ReadOnlyMounts: []string{"mb-vol-1-assets"},
	})
	ro := map[string]bool{}
	for _, m := range spec.TaskTemplate.ContainerSpec.Mounts {
		ro[m.Target] = m.ReadOnly
	}
	if !ro["/assets"] || ro["/data"] {
		t.Fatalf("read-only by target = %v, want only /assets read-only", ro)
	}
}

// Empty credentials must yield an empty header so public images don't get a bogus auth.
func TestEncodeRegistryAuth(t *testing.T) {
	if enc, err := encodeRegistryAuth(nil); err != nil || enc != "" {
		t.Fatalf("nil auth = (%q, %v), want (\"\", nil)", enc, err)
	}
	if enc, err := encodeRegistryAuth(&RegistryAuth{Server: "registry.example.com"}); err != nil || enc != "" {
		t.Fatalf("credential-less auth = (%q, %v), want (\"\", nil)", enc, err)
	}
	enc, err := encodeRegistryAuth(&RegistryAuth{Server: "registry.example.com", Username: "_miabi", Password: "tok"})
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if enc == "" {
		t.Fatal("a real credential must produce a non-empty encoded auth token")
	}
}

func TestBuildSwarmServiceSpecNoIngress(t *testing.T) {
	spec := buildSwarmServiceSpec(ServiceSpec{
		Name:     "svc",
		Image:    "nginx",
		Networks: []string{"mb-ws-1-overlay"},
	})
	if got := len(spec.TaskTemplate.Networks); got != 1 {
		t.Fatalf("expected 1 network attachment, got %d", got)
	}
}

func TestBuildSwarmServiceSpecReservesItsLimits(t *testing.T) {
	spec := buildSwarmServiceSpec(ServiceSpec{Name: "svc", Image: "nginx", MemoryBytes: 512 << 20, NanoCPUs: 5e8})
	res := spec.TaskTemplate.Resources
	if res == nil || res.Limits == nil || res.Reservations == nil {
		t.Fatalf("resources = %+v, want limits and reservations", res)
	}
	if res.Reservations.MemoryBytes != 512<<20 || res.Reservations.NanoCPUs != 5e8 {
		t.Errorf("reservations = %+v, want the limits", res.Reservations)
	}

	if unlimited := buildSwarmServiceSpec(ServiceSpec{Name: "svc", Image: "nginx"}); unlimited.TaskTemplate.Resources != nil {
		t.Errorf("an unlimited service reserved %+v", unlimited.TaskTemplate.Resources)
	}
}

func TestBuildSwarmServiceSpecAddsCapabilities(t *testing.T) {
	spec := buildSwarmServiceSpec(ServiceSpec{Name: "svc", Image: "nginx", CapAdd: []string{"CAP_NET_ADMIN"}})
	if got := spec.TaskTemplate.ContainerSpec.CapabilityAdd; len(got) != 1 || got[0] != "CAP_NET_ADMIN" {
		t.Errorf("CapabilityAdd = %v, want [CAP_NET_ADMIN]", got)
	}
}

func TestBuildSwarmServiceSpecHardensTasks(t *testing.T) {
	cs := buildSwarmServiceSpec(ServiceSpec{
		Name: "svc", Image: "nginx", CapDrop: []string{"ALL"}, NoNewPrivileges: true, ReadOnlyRootfs: true,
	}).TaskTemplate.ContainerSpec
	if len(cs.CapabilityDrop) != 1 || !cs.ReadOnly || cs.Privileges == nil || !cs.Privileges.NoNewPrivileges {
		t.Errorf("container spec = %+v, want ALL dropped, a read-only root and no-new-privileges", cs)
	}
	plain := buildSwarmServiceSpec(ServiceSpec{Name: "svc", Image: "nginx"}).TaskTemplate.ContainerSpec
	if plain.Privileges != nil || plain.ReadOnly {
		t.Errorf("an unhardened service grew hardening: %+v", plain)
	}
}

func TestBuildSwarmServiceSpecEntrypoint(t *testing.T) {
	spec := buildSwarmServiceSpec(ServiceSpec{Name: "svc", Image: "nginx", Entrypoint: []string{"/tini", "--"}, Cmd: []string{"nginx"}})
	cs := spec.TaskTemplate.ContainerSpec
	if !slices.Equal(cs.Command, []string{"/tini", "--"}) || !slices.Equal(cs.Args, []string{"nginx"}) {
		t.Errorf("Command = %v, Args = %v", cs.Command, cs.Args)
	}
	if cs := buildSwarmServiceSpec(ServiceSpec{Name: "svc", Image: "nginx"}).TaskTemplate.ContainerSpec; cs.Command != nil {
		t.Errorf("no entrypoint must keep the image default, got %v", cs.Command)
	}
}
