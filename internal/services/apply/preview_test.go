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

package apply

import (
	"testing"

	"github.com/miabi-io/miabi/internal/declarative"
)

func TestMaskDatabaseViewsDropsEveryCredential(t *testing.T) {
	got := maskDatabaseViews(map[string]declarative.ConnView{
		"rw": {Host: "h", User: "u", Password: "p", URI: "postgres://u:p@h/d", PasswordSecret: "S"},
		"ro": {Password: "p", URI: "x", ReadOnlyUser: "r", ReadOnlyPassword: "p2", ReadOnlyURI: "postgres://r:p2@h/d"},
	})
	rw := declarative.ConnView{Host: "h", User: "u", Password: previewCredential, URI: previewCredential, PasswordSecret: "S"}
	if got["rw"] != rw {
		t.Errorf("rw = %+v", got["rw"])
	}
	if ro := got["ro"]; ro.ReadOnlyPassword != previewCredential || ro.ReadOnlyURI != previewCredential || ro.ReadOnlyUser != "r" {
		t.Errorf("ro = %+v", ro)
	}
}
