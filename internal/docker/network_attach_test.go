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

import "testing"

func TestNetworkAttachFailures(t *testing.T) {
	const prefix = "failed to set up container networking: "
	for _, tc := range []struct {
		message            string
		failed, unanswered bool
	}{
		{prefix + "Could not attach to network d3ctsc9iqw2jva8g4ib24rz8d: context deadline exceeded", true, true},
		{prefix + "Could not attach to network b05e: rpc error: code = NotFound desc = network b05e not found", true, false},
		{prefix + "could not find a network matching network mode mb-ws1: network mb-ws1 not found", true, false},
		{prefix + "driver failed programming external connectivity on endpoint x: Bind for 127.0.0.1:18999 failed: port is already allocated", false, false},
		{"exec: \"/app\": stat /app: no such file or directory", false, false},
		{"", false, false},
	} {
		if got := NetworkAttachFailed(tc.message); got != tc.failed {
			t.Errorf("NetworkAttachFailed(%q) = %v", tc.message, got)
		}
		if got := NetworkUnanswered(tc.message); got != tc.unanswered {
			t.Errorf("NetworkUnanswered(%q) = %v", tc.message, got)
		}
	}
}
