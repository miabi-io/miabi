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

//go:build integration

package docker

import (
	"archive/tar"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func TestVolumeTreeRoundTrip(t *testing.T) {
	expectNoGoroutineLeak(t)
	cli := newClient(t)
	ensureImage(t, cli, imgAlpine)
	name := uniqueName("tree")
	ctx := bg(t, 60*time.Second)
	if _, err := cli.CreateVolume(ctx, name, map[string]string{LabelManaged: "true"}, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = cli.RemoveVolume(c, name, true)
	})
	sh := func(script string) string {
		t.Helper()
		code, out, err := cli.RunOneShot(ctx, RunSpec{Name: uniqueName("sh"), Image: imgAlpine, Cmd: []string{"sh", "-c", script}, Mounts: map[string]string{name: "/v"}})
		if err != nil || code != 0 {
			t.Fatalf("%s: exit %d, %v: %s", script, code, err, out)
		}
		return strings.TrimSpace(out)
	}
	engine, err := cli.Engine(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sh("chown 70:70 /v && chmod 700 /v && mkdir /v/app && chown 70:70 /v/app && ln -s app /v/link")

	err = cli.CopyTreeToVolume(ctx, name, imgAlpine, func(tw *tar.Writer, lstat LstatFunc) error {
		if m, err := lstat("app"); err != nil || !m.IsDir() {
			t.Errorf("lstat(app) = %v, %v", m, err)
		}
		if m, err := lstat("link"); engine != EnginePodman && (err != nil || m.IsDir()) { // Podman follows the link
			t.Errorf("lstat(link) = %v, %v; want the link itself", m, err)
		}
		if _, err := lstat("nope"); !errors.Is(err, ErrNotFound) {
			t.Errorf("lstat(nope) = %v, want ErrNotFound", err)
		}
		_ = tw.WriteHeader(&tar.Header{Name: "app/new/", Typeflag: tar.TypeDir, Mode: 0o750, Uid: 1000, Gid: 1001})
		_ = tw.WriteHeader(&tar.Header{Name: "app/new/f", Typeflag: tar.TypeReg, Mode: 0o640, Size: 2, Uid: 1000, Gid: 1001})
		_, err := io.WriteString(tw, "hi")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	got := sh("cat /v/app/new/f; echo; stat -c '%a %u:%g' /v /v/app /v/app/new /v/app/new/f")
	if want := "hi\n700 70:70\n755 70:70\n750 1000:1001\n640 1000:1001"; got != want {
		t.Errorf("volume state:\n%s\nwant:\n%s", got, want)
	}

	if err := cli.CopyToVolume(ctx, name, imgAlpine, "single", strings.NewReader("x"), 1); err != nil {
		t.Fatal(err)
	}
	if got := sh("stat -c '%a %u:%g' /v && cat /v/single"); got != "700 70:70\nx" {
		t.Errorf("after a single file: %q", got)
	}

	boom := errors.New("boom")
	if err := cli.CopyTreeToVolume(ctx, name, imgAlpine, func(*tar.Writer, LstatFunc) error { return boom }); !errors.Is(err, boom) {
		t.Errorf("writer error = %v, want it unwrapped", err)
	}

	for dir, want := range map[string]string{"app": "app/ app/new/ app/new/f", "": "app/new/f"} {
		rc, err := cli.CopyTreeFromVolume(ctx, name, imgAlpine, dir)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for tr := tar.NewReader(rc); ; {
			h, err := tr.Next()
			if err != nil {
				break
			}
			names = append(names, h.Name)
		}
		_ = rc.Close()
		if all := strings.Join(names, " "); !strings.Contains(all, want) {
			t.Errorf("tree of %q = %s", dir, all)
		}
	}
	if _, err := cli.CopyTreeFromVolume(ctx, name, imgAlpine, "app/new/f"); !errors.Is(err, ErrNotDirectory) {
		t.Errorf("tree of a file = %v", err)
	}
	if _, err := cli.CopyTreeFromVolume(ctx, name, imgAlpine, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("tree of nothing = %v", err)
	}
	if _, _, err := cli.CopyFileFromVolume(ctx, name, imgAlpine, "app"); !errors.Is(err, ErrIsDirectory) {
		t.Errorf("file read of a directory = %v", err)
	}
	if _, _, err := cli.CopyFileFromVolume(ctx, name, imgAlpine, "link"); engine != EnginePodman && !errors.Is(err, ErrNotRegularFile) {
		t.Errorf("file read of a link = %v", err)
	}
}

func TestConfigFilesInsideAVolume(t *testing.T) {
	cli := newClient(t)
	name := uniqueName("files")
	ctx := bg(t, 60*time.Second)
	ensureImage(t, cli, imgAlpine)
	if _, err := cli.CreateVolume(ctx, name, map[string]string{LabelManaged: "true"}, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = cli.RemoveVolume(c, name, true)
	})
	mounts := map[string]string{name: "/data"}
	if code, out, err := cli.RunOneShot(ctx, RunSpec{Image: imgAlpine, Mounts: mounts,
		Cmd: []string{"sh", "-c", "touch /data/keep && chown 1000:1000 /data && chmod 750 /data"}}); err != nil || code != 0 {
		t.Fatalf("exit %d, %v: %s", code, err, out)
	}
	id := run(t, cli, RunSpec{Image: imgAlpine, Mounts: mounts, RestartPolicy: "no",
		Files: []FileEntry{{Path: "/data/conf/a.yml", Content: "in-volume "}, {Path: "/etc/b.conf", Content: "in-image "}},
		Cmd:   []string{"sh", "-c", "cat /data/conf/a.yml /etc/b.conf; stat -c '%a %u:%g' /data; sleep 60"}})
	var lines []string
	lctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_ = cli.StreamLogs(lctx, id, true, "all", func(l LogLine) error {
		lines = append(lines, l.Text)
		return errors.New("stop")
	})
	if got := strings.Join(lines, "\n"); !strings.HasPrefix(got, "in-volume in-image 750 1000:1000") {
		t.Errorf("container saw %q", got)
	}
}
