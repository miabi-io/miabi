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

package worker

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/models"
)

type chownFake struct {
	docker.Client
	oneShotImages []string
	pulled        []string
	failImage     string // RunOneShot returns exit 1 for this image (e.g. no chown binary)
	engine        string
	specs         []docker.RunSpec
}

func (f *chownFake) Engine(context.Context) (string, error)            { return f.engine, nil }
func (f *chownFake) ImageExists(context.Context, string) (bool, error) { return false, nil }

func (f *chownFake) RunOneShot(_ context.Context, spec docker.RunSpec) (int, string, error) {
	f.oneShotImages = append(f.oneShotImages, spec.Image)
	f.specs = append(f.specs, spec)
	if spec.Image == f.failImage {
		return 1, "chown: not found", nil
	}
	return 0, "", nil
}

func (f *chownFake) PullImage(_ context.Context, ref string, _ *docker.RegistryAuth) error {
	f.pulled = append(f.pulled, ref)
	return nil
}

func TestPrepareVolumeOwnership(t *testing.T) {
	b := &runtimeBuilder{securityInitImage: "busybox:latest"}
	restricted := Security{User: "100000:0", Restricted: true}
	mounts := map[string]string{"vol1": "/data"}

	// Not restricted: no chown container runs at all.
	f := &chownFake{}
	if err := b.prepareVolumeOwnership(context.Background(), f, Security{}, "wordpress:6", mounts); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(f.oneShotImages) != 0 {
		t.Errorf("no-op expected for the default profile, ran %v", f.oneShotImages)
	}

	// Restricted, app image can chown: the app image seeds + chowns; busybox unused.
	f = &chownFake{}
	if err := b.prepareVolumeOwnership(context.Background(), f, restricted, "wordpress:6", mounts); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(f.oneShotImages) != 1 || f.oneShotImages[0] != "wordpress:6" {
		t.Errorf("expected chown via the app image only, got %v", f.oneShotImages)
	}

	f = &chownFake{failImage: "distroless:app"}
	if err := b.prepareVolumeOwnership(context.Background(), f, restricted, "distroless:app", mounts); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(f.oneShotImages) != 2 || f.oneShotImages[0] != "distroless:app" || f.oneShotImages[1] != "busybox:latest" {
		t.Errorf("expected app image then busybox fallback, got %v", f.oneShotImages)
	}

	// The chown follows the pinned user, not the profile.
	f = &chownFake{}
	if err := b.prepareVolumeOwnership(context.Background(), f, Security{User: "1000:1000"}, "app:1", mounts); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(f.oneShotImages) != 1 {
		t.Errorf("a pinned user should own its volumes, ran %v", f.oneShotImages)
	}
}

func TestPodmanVolumeOwnersAreSettledOneByOne(t *testing.T) {
	b := &runtimeBuilder{securityInitImage: "busybox:latest"}
	f := &chownFake{engine: docker.EnginePodman}
	mounts := map[string]string{"vol1": "/data", "vol2": "/cache"}
	if err := b.prepareVolumeOwnership(context.Background(), f, Security{User: "1000:1000"}, "app:1", mounts); err != nil {
		t.Fatal(err)
	}
	if len(f.specs) != 3 || f.specs[0].Image != "app:1" || len(f.pulled) != 1 {
		t.Fatalf("ran %v, pulled %v; want the app image, then the init image per volume", f.oneShotImages, f.pulled)
	}
	settled := map[string]bool{}
	for _, spec := range f.specs[1:] {
		if spec.Image != "busybox:latest" || strings.Join(spec.Entrypoint, " ") != "chown 1000:1000 /root" || len(spec.Mounts) != 1 {
			t.Fatalf("settle spec = %+v", spec)
		}
		for volume, target := range spec.Mounts {
			settled[volume] = target == "/root"
		}
	}
	if !settled["vol1"] || !settled["vol2"] {
		t.Errorf("settled %v, want both volumes", settled)
	}
}

func TestSecurityApplyTo(t *testing.T) {
	// Zero value = no restriction; RunSpec stays at image defaults.
	var spec docker.RunSpec
	(Security{}).applyTo(&spec)
	if spec.User != "" || spec.NoNewPrivileges || spec.CapDrop != nil {
		t.Errorf("zero Security should leave the spec untouched, got %+v", spec)
	}
	if (Security{}).HasUser() {
		t.Error("zero Security must not report a pinned user")
	}

	// Restricted profile stamps user + hardening.
	sec := Security{User: "100000:0", NoNewPrivileges: true, CapDrop: []string{"NET_RAW"}, Restricted: true}
	sec.applyTo(&spec)
	if !sec.HasUser() {
		t.Error("Security with a user should report one")
	}
	if spec.User != "100000:0" || !spec.NoNewPrivileges || len(spec.CapDrop) != 1 {
		t.Errorf("restricted Security not applied: %+v", spec)
	}
}

func TestWithRunAsUser(t *testing.T) {
	restricted := Security{User: "100000:0", NoNewPrivileges: true, CapDrop: []string{"NET_RAW"}, Restricted: true}

	// Default profile: any account the image understands, root included.
	for _, v := range []string{"1000", "1000:1000", "node", "node:node", "0"} {
		got, err := (Security{}).withRunAsUser(v)
		if err != nil {
			t.Errorf("%q should be allowed under the default profile: %v", v, err)
		}
		if got.User != v {
			t.Errorf("user = %q, want %q", got.User, v)
		}
	}

	got, err := restricted.withRunAsUser("1000:1000")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.User != "1000:1000" || !got.Restricted || !got.NoNewPrivileges || len(got.CapDrop) != 1 {
		t.Errorf("restricted hardening not preserved: %+v", got)
	}

	// Usernames are refused because the image's /etc/passwd may map them to uid 0.
	for _, v := range []string{"0", "0:0", "root", "appuser", "1000:group"} {
		if _, err := restricted.withRunAsUser(v); !errors.Is(err, ErrRunAsUserForbidden) {
			t.Errorf("%q must be refused under the restricted profile, got %v", v, err)
		}
	}

	// A malformed value is rejected under either profile.
	if _, err := (Security{}).withRunAsUser("1000:"); !errors.Is(err, models.ErrRunAsUserInvalid) {
		t.Errorf("expected ErrRunAsUserInvalid, got %v", err)
	}

	// Blank leaves the resolved profile exactly as it was.
	if got, err := restricted.withRunAsUser("  "); err != nil || got.User != "100000:0" {
		t.Errorf("blank should keep the profile UID, got %+v (%v)", got, err)
	}
}

func TestContainerSecurityResolver(t *testing.T) {
	app := &models.Application{WorkspaceID: 7}

	// Nil resolver = no restriction (today's behavior).
	b := &runtimeBuilder{}
	if b.containerSecurity(app).Restricted {
		t.Error("nil resolver must yield no restriction")
	}

	b.SetSecurity(SecurityFunc(func(id uint, official bool) Security {
		if id == 7 && !official {
			return Security{User: "100000:0", NoNewPrivileges: true, Restricted: true}
		}
		return Security{}
	}), "busybox:latest")
	if got := b.containerSecurity(app); got.User != "100000:0" {
		t.Errorf("resolver not consulted, got %+v", got)
	}
	if got := b.containerSecurity(&models.Application{WorkspaceID: 7, OfficialTemplate: true}); got.Restricted {
		t.Errorf("official-template app should be exempt, got %+v", got)
	}
	if b.containerSecurity(&models.Application{WorkspaceID: 9}).Restricted {
		t.Error("non-restricted workspace should not be hardened")
	}
}
