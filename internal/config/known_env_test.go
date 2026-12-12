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
package config

import (
	"os"
	"regexp"
	"testing"

	"github.com/miabi-io/miabi/pkg/stack"
)

// The installer refuses unknown names, so a variable added here but not there would be unreachable from it.
func TestInstallerKnowsEveryVariable(t *testing.T) {
	src, err := os.ReadFile("config.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range regexp.MustCompile(`"(MIABI_[A-Z0-9_]+)"`).FindAllSubmatch(src, -1) {
		if name := string(m[1]); !stack.KnownServerEnv(name) {
			t.Errorf("%s is read by config but missing from pkg/stack serverEnvNames", name)
		}
	}
}
