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
	"fmt"
	"io"
	"math"
	"path"
	"strconv"
	"strings"

	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/models"
)

const (
	maxArchiveBytes   = 2 << 30
	maxArchiveEntries = 100_000
)

var ErrArchiveTooLarge = fmt.Errorf("the folder exceeds the limit of %d GiB or %d entries", maxArchiveBytes>>30, maxArchiveEntries)

// ArchiveError marks a fault in what the client sent, as opposed to a node or Docker failure.
type ArchiveError struct{ msg string }

func (e *ArchiveError) Error() string { return e.msg }

func archiveErrorf(format string, args ...any) error {
	return &ArchiveError{msg: fmt.Sprintf(format, args...)}
}

type ArchiveResult struct {
	Path  string `json:"path"`
	Files int    `json:"files"`
	Bytes int64  `json:"bytes"`
}

type Owner struct{ UID, GID int }

// ParseOwner reads "uid[:gid]"; the gid defaults to the uid and an empty string is root.
func ParseOwner(s string) (Owner, error) {
	if s == "" {
		return Owner{}, nil
	}
	u, g, ok := strings.Cut(s, ":")
	if !ok {
		g = u
	}
	uid, uerr := strconv.ParseUint(u, 10, 32)
	gid, gerr := strconv.ParseUint(g, 10, 32)
	// Linux reserves the all-ones id as "unchanged".
	if uerr != nil || gerr != nil || uid == math.MaxUint32 || gid == math.MaxUint32 {
		return Owner{}, fmt.Errorf("owner %q must be a numeric uid or uid:gid", s)
	}
	return Owner{UID: int(uid), GID: int(gid)}, nil
}

// UploadArchive merges a tar into dir; an error part-way leaves the entries already extracted.
func (s *Service) UploadArchive(ctx context.Context, v *models.Volume, dir string, owner Owner, content io.Reader) (*ArchiveResult, error) {
	dest, err := cleanRelPath(dir)
	if err != nil {
		return nil, archiveErrorf("invalid destination path")
	}
	dc, err := s.clients.For(v.ServerID)
	if err != nil {
		return nil, err
	}
	image, err := s.ensureHelperImage(ctx, dc)
	if err != nil {
		return nil, err
	}
	res := &ArchiveResult{Path: dest}
	err = dc.CopyTreeToVolume(ctx, v.DockerName, image, func(tw *tar.Writer, lstat docker.LstatFunc) error {
		w := &treeWriter{tw: tw, lstat: lstat, owner: owner, dirs: map[string]bool{"": true}}
		return w.copy(content, dest, res)
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

type treeWriter struct {
	tw    *tar.Writer
	lstat docker.LstatFunc
	owner Owner
	// dirs maps each handled directory to whether the volume already had it.
	dirs map[string]bool
}

func (w *treeWriter) copy(content io.Reader, dest string, res *ArchiveResult) error {
	if err := w.ensureDir(dest, 0o755); err != nil {
		return err
	}
	end := &endTracker{r: content}
	tr := tar.NewReader(end)
	for entries := 0; ; entries++ {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			if !end.complete() {
				return archiveErrorf("the archive is incomplete")
			}
			return nil
		}
		if err != nil {
			return archiveErrorf("unreadable archive: %v", err)
		}
		if entries >= maxArchiveEntries {
			return ErrArchiveTooLarge
		}
		name, err := entryName(hdr.Name)
		if err != nil {
			return err
		}
		target := path.Join(dest, name)
		mode := hdr.Mode & 0o777
		if hdr.Typeflag == tar.TypeDir {
			if err := w.ensureDir(target, mode); err != nil {
				return err
			}
			continue
		}
		if name == "" {
			return archiveErrorf("the archive root must be a directory")
		}
		out := &tar.Header{Name: target, Mode: mode, ModTime: hdr.ModTime, Typeflag: hdr.Typeflag, Uid: w.owner.UID, Gid: w.owner.GID}
		switch hdr.Typeflag {
		case tar.TypeReg:
			if hdr.Size > maxArchiveBytes-res.Bytes {
				return ErrArchiveTooLarge
			}
			out.Size = hdr.Size
			res.Bytes += hdr.Size
		case tar.TypeSymlink:
			if escapes(name, hdr.Linkname) {
				return archiveErrorf("%s links to %s, outside the copied folder", name, hdr.Linkname)
			}
			out.Linkname = hdr.Linkname
		default:
			return archiveErrorf("%s is not a file, directory or symbolic link", name)
		}
		if err := w.ensureDir(parentOf(target), 0o755); err != nil {
			return err
		}
		if err := w.tw.WriteHeader(out); err != nil {
			return err
		}
		if out.Size > 0 {
			if _, err := io.Copy(w.tw, tr); err != nil {
				return err
			}
		}
		res.Files++
	}
}

// ensureDir emits only missing directories: an entry for an existing one would reset its owner and mode.
func (w *treeWriter) ensureDir(dir string, mode int64) error {
	if _, done := w.dirs[dir]; done {
		return nil
	}
	parent := parentOf(dir)
	if err := w.ensureDir(parent, 0o755); err != nil {
		return err
	}
	if w.dirs[parent] {
		m, err := w.lstat(dir)
		switch {
		case err == nil && m.IsDir():
			w.dirs[dir] = true
			return nil
		case err == nil:
			// Writing through a link could land outside the volume and be lost with the helper.
			return archiveErrorf("%s already exists in the volume and is not a directory", dir)
		case !errors.Is(err, docker.ErrNotFound):
			return err
		}
	}
	w.dirs[dir] = false
	return w.tw.WriteHeader(&tar.Header{Name: dir + "/", Mode: mode, Typeflag: tar.TypeDir, Uid: w.owner.UID, Gid: w.owner.GID})
}

func parentOf(p string) string {
	if d := path.Dir(p); d != "." {
		return d
	}
	return ""
}

func entryName(raw string) (string, error) {
	clean := path.Clean(raw)
	if path.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, "../") || strings.ContainsRune(clean, 0) {
		return "", archiveErrorf("invalid path %q in the archive", raw)
	}
	if clean == "." {
		return "", nil
	}
	return clean, nil
}

func escapes(name, link string) bool {
	if path.IsAbs(link) {
		return true
	}
	to := path.Join(path.Dir(name), link)
	return to == ".." || strings.HasPrefix(to, "../")
}

// OpenFolder returns Docker's raw tar of a folder, for WriteFolderArchive.
func (s *Service) OpenFolder(ctx context.Context, v *models.Volume, rel string) (io.ReadCloser, error) {
	clean, err := cleanRelPath(rel)
	if err != nil {
		return nil, ErrFileNotFound
	}
	dc, err := s.clients.For(v.ServerID)
	if err != nil {
		return nil, err
	}
	image, err := s.ensureHelperImage(ctx, dc)
	if err != nil {
		return nil, err
	}
	rc, err := dc.CopyTreeFromVolume(ctx, v.DockerName, image, clean)
	if errors.Is(err, docker.ErrNotFound) {
		return nil, ErrFileNotFound
	}
	return rc, err
}

// WriteFolderArchive re-roots Docker's tar at the folder and drops sockets, pipes and devices.
func WriteFolderArchive(dst io.Writer, src io.Reader) error {
	end := &endTracker{r: src}
	tr, tw := tar.NewReader(end), tar.NewWriter(dst)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			if !end.complete() {
				return io.ErrUnexpectedEOF
			}
			return tw.Close()
		}
		if err != nil {
			return err
		}
		name := stripRoot(hdr.Name)
		if name == "" {
			continue
		}
		out := &tar.Header{Name: name, Mode: hdr.Mode, ModTime: hdr.ModTime, Typeflag: hdr.Typeflag, Uid: hdr.Uid, Gid: hdr.Gid}
		switch hdr.Typeflag {
		case tar.TypeDir:
			out.Name += "/"
		case tar.TypeReg:
			out.Size = hdr.Size
		case tar.TypeSymlink:
			out.Linkname = hdr.Linkname
		case tar.TypeLink:
			out.Linkname = stripRoot(hdr.Linkname)
		default:
			continue
		}
		if err := tw.WriteHeader(out); err != nil {
			return err
		}
		if _, err := io.Copy(tw, tr); err != nil {
			return err
		}
	}
}

// endTracker spots a cut-off tar, which tar.Reader reports as a plain io.EOF.
type endTracker struct {
	r     io.Reader
	zeros int
}

func (t *endTracker) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	if tail := len(p[:n]) - len(bytes.TrimRight(p[:n], "\x00")); tail == n {
		t.zeros += n
	} else {
		t.zeros = tail
	}
	return n, err
}

// A tar ends with two zero blocks.
func (t *endTracker) complete() bool { return t.zeros >= 1024 }

func stripRoot(name string) string {
	_, rest, _ := strings.Cut(strings.Trim(path.Clean(name), "/"), "/")
	return rest
}
