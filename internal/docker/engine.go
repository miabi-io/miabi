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
	"context"
	"strings"
	"time"

	"github.com/moby/moby/client"
)

// Container engines Miabi tells apart.
const (
	EngineDocker = "docker"
	EnginePodman = "podman"
)

const healthInspectTimeout = 5 * time.Second

func (e *engineClient) Engine(ctx context.Context) (string, error) {
	if name, ok := e.engine.Load().(string); ok {
		return name, nil
	}
	v, err := e.cli.ServerVersion(ctx, client.ServerVersionOptions{})
	if err != nil {
		return "", err
	}
	components := make([]string, len(v.Components))
	for i, c := range v.Components {
		components[i] = c.Name
	}
	name := engineFromComponents(components)
	e.engine.Store(name)
	return name, nil
}

func engineFromComponents(components []string) string {
	for _, c := range components {
		if strings.HasPrefix(c, "Podman") {
			return EnginePodman
		}
	}
	return EngineDocker
}

// eventTranslator rewrites Podman's container events in Docker's terms; Docker's own pass through unchanged.
type eventTranslator struct {
	health     map[string]string
	readHealth func(containerID string) (string, error)
}

func newEventTranslator(readHealth func(string) (string, error)) *eventTranslator {
	return &eventTranslator{health: map[string]string{}, readHealth: readHealth}
}

func (t *eventTranslator) translate(ev EngineEvent) []EngineEvent {
	switch ev.Action {
	case "remove":
		ev.Action = "destroy"
		delete(t.health, ev.ContainerID)
	case "start":
		// Known but without a status yet, so the first result after a start counts as a change.
		t.health[ev.ContainerID] = ""
	case "destroy":
		delete(t.health, ev.ContainerID)
	case "die":
		if ev.Attributes["oomKilled"] == "true" {
			oom := ev
			oom.Action = "oom"
			return []EngineEvent{oom, ev}
		}
	case "health_status":
		return t.healthChange(ev)
	}
	return []EngineEvent{ev}
}

// Podman reports every check, not every change, and names the result in a field the SDK drops.
func (t *eventTranslator) healthChange(ev EngineEvent) []EngineEvent {
	status, err := t.readHealth(ev.ContainerID)
	if err != nil || (status != "healthy" && status != "unhealthy") {
		return nil
	}
	last, known := t.health[ev.ContainerID]
	t.health[ev.ContainerID] = status
	// A container first seen after a reconnect only sets the baseline, as Docker would not repeat its status.
	if !known || last == status {
		return nil
	}
	ev.Action = "health_status: " + status
	return []EngineEvent{ev}
}

func (e *engineClient) containerHealth(ctx context.Context, id string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, healthInspectTimeout)
	defer cancel()
	res, err := e.cli.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return "", err
	}
	if res.Container.State == nil || res.Container.State.Health == nil {
		return "", nil
	}
	return string(res.Container.State.Health.Status), nil
}
