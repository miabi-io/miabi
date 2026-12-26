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

package replicaset

import (
	"fmt"
	"strings"
)

type constraint struct {
	key    string
	value  string
	negate bool
}

func parseConstraint(s string) (constraint, error) {
	i := strings.IndexAny(s, "=!")
	if i <= 0 || i+1 >= len(s) || s[i+1] != '=' {
		return constraint{}, fmt.Errorf("constraint %q must read <attribute>==<value> or <attribute>!=<value>", s)
	}
	c := constraint{key: strings.TrimSpace(s[:i]), value: strings.TrimSpace(s[i+2:]), negate: s[i] == '!'}
	if c.key == "" || c.value == "" {
		return constraint{}, fmt.Errorf("constraint %q must read <attribute>==<value> or <attribute>!=<value>", s)
	}
	return c, nil
}

func (c constraint) String() string {
	op := "=="
	if c.negate {
		op = "!="
	}
	return c.key + op + c.value
}

// Swarm compares values without case and lets a missing label satisfy !=, so a spec places alike on both runtimes.
func (c constraint) matches(n *Node) (bool, error) {
	actual, err := n.attribute(c.key)
	if err != nil {
		return false, err
	}
	want := c.value
	if strings.EqualFold(c.key, "node.platform.arch") {
		actual, want = normalizeArch(actual), normalizeArch(want)
	}
	return strings.EqualFold(actual, want) != c.negate, nil
}

func (n *Node) attribute(key string) (string, error) {
	switch strings.ToLower(key) {
	case "node.id":
		return n.SwarmID, nil
	case "node.hostname":
		return n.Hostname, nil
	case "node.role":
		return n.Role, nil
	case "node.platform.os":
		return n.OS, nil
	case "node.platform.arch":
		return n.Arch, nil
	}
	const labels = "node.labels."
	if len(key) > len(labels) && strings.EqualFold(key[:len(labels)], labels) {
		return n.Labels[key[len(labels):]], nil
	}
	return "", fmt.Errorf("constraint attribute %q is not supported for container replicas", key)
}

func normalizeArch(arch string) string {
	switch strings.ToLower(arch) {
	case "x86_64":
		return "amd64"
	case "aarch64":
		return "arm64"
	}
	return arch
}
