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
	"archive/tar"
	"errors"
	"io"
	"slices"
	"testing"
)

func tarEntries(t *testing.T, files []FileEntry, existing ...string) []string {
	t.Helper()
	buf, err := filesTar(files, func(dir string) bool { return slices.Contains(existing, dir) })
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	tr := tar.NewReader(buf)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return names
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, h.Name)
	}
}

func TestFilesTarCreatesMissingParents(t *testing.T) {
	got := tarEntries(t, []FileEntry{{Path: "/etc/app/conf.d/a.conf"}, {Path: "/etc/app/b.conf"}})
	want := []string{"etc/", "etc/app/", "etc/app/conf.d/", "etc/app/conf.d/a.conf", "etc/app/b.conf"}
	if !slices.Equal(got, want) {
		t.Fatalf("entries = %v, want %v", got, want)
	}
}

// A config file inside a volume must not reset the volume root, chowned to the app user, to root 0755.
func TestFilesTarSkipsExistingDirectories(t *testing.T) {
	got := tarEntries(t, []FileEntry{{Path: "/app/config/settings.yaml"}, {Path: "/app/config/sub/x.yaml"}}, "app", "app/config")
	want := []string{"app/config/settings.yaml", "app/config/sub/", "app/config/sub/x.yaml"}
	if !slices.Equal(got, want) {
		t.Fatalf("entries = %v, want %v", got, want)
	}
}

func TestFilesByMount(t *testing.T) {
	files := []FileEntry{{Path: "/etc/app.conf"}, {Path: "/data/a"}, {Path: "/data/conf/b"}, {Path: "/database/c"}}
	paths := func(mounts ...string) map[string][]string {
		out := map[string][]string{}
		for dest, group := range filesByMount(files, mounts) {
			for _, f := range group {
				out[dest] = append(out[dest], f.Path)
			}
		}
		return out
	}
	got := paths("/data/", "/data/conf")
	if len(got) != 3 || !slices.Equal(got["/"], []string{"/etc/app.conf", "/database/c"}) ||
		!slices.Equal(got["/data"], []string{"/a"}) || !slices.Equal(got["/data/conf"], []string{"/b"}) {
		t.Errorf("groups = %v", got)
	}
	if got := paths(); len(got) != 1 || len(got["/"]) != len(files) || files[1].Path != "/data/a" {
		t.Errorf("without mounts = %v, input = %v", got, files)
	}
}
