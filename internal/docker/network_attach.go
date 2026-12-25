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

import "strings"

// NetworkAttachFailed reports a start that failed on joining a network; Docker's restart policy gives up after one.
func NetworkAttachFailed(message string) bool {
	m := strings.ToLower(message)
	if strings.Contains(m, "could not attach to network") {
		return true
	}
	// A port conflict carries the same prefix, so the prefix alone proves nothing.
	return strings.Contains(m, "set up container networking") && strings.Contains(m, "network ") && strings.HasSuffix(m, "not found")
}

// NetworkUnanswered is an attach nobody answered, as with an unreachable swarm manager; a NotFound is an answer.
func NetworkUnanswered(message string) bool {
	m := strings.ToLower(message)
	return strings.Contains(m, "could not attach to network") && !strings.Contains(m, "not found")
}
