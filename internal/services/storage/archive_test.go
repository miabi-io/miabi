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

package storage

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/miabi-io/miabi/internal/docker"
)

// treeDocker records the tar a node would extract; existing is what the volume already holds.
type treeDocker struct {
	helperDocker
	existing map[string]fs.FileMode
	stats    []string
	out      bytes.Buffer
}

func (d *treeDocker) CopyTreeToVolume(_ context.Context, _, _ string, write func(*tar.Writer, docker.LstatFunc) error) error {
	tw := tar.NewWriter(&d.out)
	err := write(tw, func(rel string) (fs.FileMode, error) {
		d.stats = append(d.stats, rel)
		if m, ok := d.existing[rel]; ok {
			return m, nil
		}
		return 0, docker.ErrNotFound
	})
	if err != nil {
		return err
	}
	return tw.Close()
}

func buildTar(t *testing.T, hdrs ...tar.Header) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, h := range hdrs {
		body := strings.Repeat("x", int(h.Size))
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(tw, body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf
}

func readTar(t *testing.T, r io.Reader) (names []string, byName map[string]*tar.Header) {
	t.Helper()
	byName = map[string]*tar.Header{}
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return names, byName
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, h.Name)
		byName[h.Name] = h
	}
}

func upload(d *treeDocker, dir string, owner Owner, content io.Reader) (*ArchiveResult, error) {
	d.names = map[string]bool{}
	s, v := newHelperService(&d.helperDocker)
	s.clients = fakeNodes{1: d}
	return s.UploadArchive(context.Background(), v, dir, owner, content)
}

func TestUploadArchiveKeepsExistingDirectories(t *testing.T) {
	d := &treeDocker{existing: map[string]fs.FileMode{"app": fs.ModeDir | 0o755, "app/site": fs.ModeDir | 0o700}}
	res, err := upload(d, "/app/site", Owner{1000, 1001}, buildTar(t,
		tar.Header{Name: "./", Typeflag: tar.TypeDir, Mode: 0o755},
		tar.Header{Name: "css/", Typeflag: tar.TypeDir, Mode: 0o750},
		tar.Header{Name: "css/a.css", Typeflag: tar.TypeReg, Mode: 0o4644, Size: 5},
		tar.Header{Name: "css/deep/b.css", Typeflag: tar.TypeReg, Mode: 0o600, Size: 2},
		tar.Header{Name: "latest", Typeflag: tar.TypeSymlink, Linkname: "css/a.css"},
	))
	if err != nil {
		t.Fatal(err)
	}
	names, by := readTar(t, &d.out)
	want := []string{"app/site/css/", "app/site/css/a.css", "app/site/css/deep/", "app/site/css/deep/b.css", "app/site/latest"}
	if !slices.Equal(names, want) {
		t.Fatalf("entries = %v, want %v", names, want)
	}
	for n, h := range by {
		if h.Uid != 1000 || h.Gid != 1001 {
			t.Errorf("%s owned by %d:%d", n, h.Uid, h.Gid)
		}
	}
	if m := by["app/site/css/a.css"].Mode; m != 0o644 {
		t.Errorf("mode = %o, want setuid dropped", m)
	}
	if res.Files != 3 || res.Bytes != 7 || res.Path != "app/site" {
		t.Errorf("result = %+v", res)
	}
	if want := []string{"app", "app/site", "app/site/css"}; !slices.Equal(d.stats, want) {
		t.Errorf("stats = %v, want none below a new directory", d.stats)
	}
}

func TestUploadArchiveRejects(t *testing.T) {
	file := func(name string) tar.Header { return tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644} }
	link := func(name, to string) tar.Header {
		return tar.Header{Name: name, Typeflag: tar.TypeSymlink, Linkname: to}
	}
	for name, tc := range map[string]struct {
		dir string
		hdr tar.Header
	}{
		"parent path":       {"", file("../evil")},
		"nested parent":     {"", file("a/../../evil")},
		"absolute path":     {"", file("/etc/passwd")},
		"absolute link":     {"", link("l", "/etc")},
		"escaping link":     {"", link("a/l", "../../x")},
		"hard link":         {"", tar.Header{Name: "l", Typeflag: tar.TypeLink, Linkname: "a"}},
		"device":            {"", tar.Header{Name: "d", Typeflag: tar.TypeChar}},
		"escaping dest":     {"../x", file("a")},
		"dest through link": {"current", file("a")},
		"dest under file":   {"conf.yml/x", file("a")},
	} {
		d := &treeDocker{existing: map[string]fs.FileMode{"current": fs.ModeSymlink | 0o777, "conf.yml": 0o644}}
		_, err := upload(d, tc.dir, Owner{}, buildTar(t, tc.hdr))
		var invalid *ArchiveError
		if !errors.As(err, &invalid) {
			t.Errorf("%s: got %v, want an ArchiveError", name, err)
		}
	}
}

func TestUploadArchiveSizeLimit(t *testing.T) {
	var buf bytes.Buffer
	if err := tar.NewWriter(&buf).WriteHeader(&tar.Header{Name: "big", Typeflag: tar.TypeReg, Size: maxArchiveBytes + 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := upload(&treeDocker{}, "", Owner{}, &buf); !errors.Is(err, ErrArchiveTooLarge) {
		t.Fatalf("got %v, want ErrArchiveTooLarge", err)
	}
}

func TestWriteFolderArchive(t *testing.T) {
	src := buildTar(t,
		tar.Header{Name: "site/", Typeflag: tar.TypeDir, Mode: 0o755},
		tar.Header{Name: "site/a", Typeflag: tar.TypeReg, Mode: 0o644, Size: 3},
		tar.Header{Name: "site/b", Typeflag: tar.TypeLink, Linkname: "site/a"},
		tar.Header{Name: "site/pipe", Typeflag: tar.TypeFifo},
	)
	var truncated bytes.Buffer
	if err := WriteFolderArchive(&truncated, bytes.NewReader(src.Bytes()[:1400])); err == nil {
		t.Error("a cut-off archive must not end cleanly")
	}
	var out bytes.Buffer
	if err := WriteFolderArchive(&out, src); err != nil {
		t.Fatal(err)
	}
	names, by := readTar(t, &out)
	if !slices.Equal(names, []string{"a", "b"}) || by["b"].Linkname != "a" {
		t.Errorf("entries = %v, link = %+v", names, by["b"])
	}
}

func TestUploadArchiveRejectsACutOffArchive(t *testing.T) {
	src := buildTar(t, tar.Header{Name: "a", Typeflag: tar.TypeReg, Size: 3}, tar.Header{Name: "b", Typeflag: tar.TypeReg, Size: 3})
	var invalid *ArchiveError
	if _, err := upload(&treeDocker{}, "", Owner{}, bytes.NewReader(src.Bytes()[:1024])); !errors.As(err, &invalid) {
		t.Fatalf("got %v, want an ArchiveError", err)
	}
}

func TestParseOwner(t *testing.T) {
	for in, want := range map[string]Owner{"": {}, "1000": {1000, 1000}, "33:0": {33, 0}} {
		if got, err := ParseOwner(in); err != nil || got != want {
			t.Errorf("ParseOwner(%q) = %v, %v", in, got, err)
		}
	}
	for _, in := range []string{"app", "1:", ":1", "-1", "1:2:3", "4294967295"} {
		if _, err := ParseOwner(in); err == nil {
			t.Errorf("ParseOwner(%q) accepted", in)
		}
	}
}

func TestShellQuote(t *testing.T) {
	if got := shellQuote("/vol/a $(id)'b"); got != `'/vol/a $(id)'\''b'` {
		t.Errorf("shellQuote = %s", got)
	}
}
