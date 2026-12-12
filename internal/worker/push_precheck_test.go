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

import "testing"

type refusal string

func (r refusal) PushRefusal(uint) string { return string(r) }

func TestPushPrecheck(t *testing.T) {
	if err := pushPrecheck(nil, 1); err != nil {
		t.Errorf("no gate: %v", err)
	}
	if err := pushPrecheck(refusal(""), 1); err != nil {
		t.Errorf("room left: %v", err)
	}
	err := pushPrecheck(refusal("registry pushes are not included in plan Free"), 1)
	if err == nil || err.Error() != "not building: registry pushes are not included in plan Free" {
		t.Errorf("refused push: %v", err)
	}
}
