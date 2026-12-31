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
	"errors"
	"slices"
	"testing"
)

func TestEngineFromComponents(t *testing.T) {
	for want, components := range map[string][]string{
		EnginePodman: {"Podman Engine", "Conmon", "OCI Runtime (crun)", "Engine"},
		EngineDocker: {"Engine", "containerd", "runc", "docker-init"},
	} {
		if got := engineFromComponents(components); got != want {
			t.Errorf("%v = %q, want %q", components, got, want)
		}
	}
	if got := engineFromComponents(nil); got != EngineDocker {
		t.Errorf("no components = %q", got)
	}
}

func TestEventTranslator(t *testing.T) {
	health := map[string]string{}
	tr := newEventTranslator(func(id string) (string, error) {
		if s, ok := health[id]; ok {
			return s, nil
		}
		return "", errors.New("no such container")
	})
	send := func(id, action string, attrs map[string]string) []string {
		var out []string
		for _, ev := range tr.translate(EngineEvent{Action: action, ContainerID: id, Attributes: attrs}) {
			if ev.ContainerID != id {
				t.Errorf("%s lost its container id", action)
			}
			out = append(out, ev.Action)
		}
		return out
	}
	check := func(what string, got []string, want ...string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("%s = %v, want %v", what, got, want)
		}
	}

	check("start", send("a", "start", nil), "start")
	health["a"] = "starting"
	check("first check, still starting", send("a", "health_status", nil))
	health["a"] = "healthy"
	check("becomes healthy", send("a", "health_status", nil), "health_status: healthy")
	check("still healthy", send("a", "health_status", nil))
	health["a"] = "unhealthy"
	check("becomes unhealthy", send("a", "health_status", nil), "health_status: unhealthy")
	check("still unhealthy", send("a", "health_status", nil))
	check("restarted", send("a", "start", nil), "start")
	check("unhealthy again after a restart", send("a", "health_status", nil), "health_status: unhealthy")
	check("removed", send("a", "remove", nil), "destroy")
	delete(health, "a")
	check("check on a removed container", send("a", "health_status", nil))

	health["b"] = "unhealthy"
	check("first seen after a reconnect", send("b", "health_status", nil))
	health["b"] = "healthy"
	check("then recovers", send("b", "health_status", nil), "health_status: healthy")

	check("oom kill", send("c", "die", map[string]string{"oomKilled": "true", "exitCode": "137"}), "oom", "die")
	check("plain exit", send("c", "die", map[string]string{"oomKilled": "false", "exitCode": "1"}), "die")

	for _, action := range []string{"destroy", "oom", "die", "health_status: healthy", "health_status: unhealthy"} {
		check("Docker's "+action, send("d", action, nil), action)
	}
}
