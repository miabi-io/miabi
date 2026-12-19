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

package registryserver

import (
	"reflect"
	"testing"
)

// A repository with no tag goes, even with the orphaned children of a deleted multi-platform image; a nested one with a tag stays.
func TestEmptyS3Repositories(t *testing.T) {
	const p = s3RepositoriesPrefix
	keys := []string{
		p + "ws_1/web/_layers/sha256/aa/link",
		p + "ws_1/web/_manifests/tags/1.0.0/current/link",
		p + "ws_1/old/_layers/sha256/bb/link",
		p + "ws_1/old/_manifests/revisions/",
		p + "ws_1/old/_uploads/x/startedat",
		p + "ws_1/old/_manifests/x",
		p + "ws_1/orphans/_manifests/revisions/sha256/cc/link",
		p + "ws_1/marker/_manifests/tags/",
		p + "ws_1/old/sub/_manifests/tags/v1/current/link",
		"docker/registry/v2/blobs/sha256/aa/aa/data",
	}
	got := emptyS3Repositories(p, keys)
	if want := []string{"ws_1/marker", "ws_1/old", "ws_1/orphans"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("empty = %v, want %v", got, want)
	}
}
