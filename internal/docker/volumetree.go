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
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

const treeMount = "/dpvol"

func (e *engineClient) createVolumeHelper(ctx context.Context, volumeName, image, mode string) (string, func(), error) {
	cfg := &container.Config{Image: image, Labels: map[string]string{ManagedLabel: "true"}}
	hostCfg := &container.HostConfig{Binds: []string{volumeName + ":" + treeMount + mode}}
	created, err := e.cli.ContainerCreate(ctx, client.ContainerCreateOptions{Config: cfg, HostConfig: hostCfg})
	if err != nil {
		return "", nil, err
	}
	return created.ID, func() {
		_, _ = e.cli.ContainerRemove(context.Background(), created.ID, client.ContainerRemoveOptions{Force: true})
	}, nil
}

func (e *engineClient) CopyTreeToVolume(ctx context.Context, volumeName, image string, write func(*tar.Writer, LstatFunc) error) error {
	target, removeTarget, err := e.createVolumeHelper(ctx, volumeName, image, "")
	if err != nil {
		return err
	}
	defer removeTarget()
	// Docker locks a container for the whole extraction, so a stat on the target itself would deadlock.
	statter, removeStatter, err := e.createVolumeHelper(ctx, volumeName, image, ":ro")
	if err != nil {
		return err
	}
	defer removeStatter()

	lstat := func(rel string) (fs.FileMode, error) {
		res, err := e.cli.ContainerStatPath(ctx, statter, client.ContainerStatPathOptions{Path: treeMount + "/" + rel})
		if err != nil {
			return 0, wrapNotFound(err)
		}
		return res.Stat.Mode, nil
	}

	pr, pw := io.Pipe()
	written := make(chan error, 1)
	go func() {
		tw := tar.NewWriter(pw)
		werr := write(tw, lstat)
		if werr == nil {
			werr = tw.Close()
		}
		_ = pw.CloseWithError(werr)
		written <- werr
	}()
	_, copyErr := e.cli.CopyToContainer(ctx, target, client.CopyToContainerOptions{DestinationPath: treeMount, Content: pr})
	_ = pr.CloseWithError(io.ErrClosedPipe)
	if werr := <-written; werr != nil && !errors.Is(werr, io.ErrClosedPipe) {
		return werr
	}
	if copyErr != nil {
		return fmt.Errorf("copy to volume: %w", copyErr)
	}
	return nil
}

func (e *engineClient) CopyTreeFromVolume(ctx context.Context, volumeName, image, dir string) (io.ReadCloser, error) {
	id, remove, err := e.createVolumeHelper(ctx, volumeName, image, ":ro")
	if err != nil {
		return nil, err
	}
	src := treeMount
	if dir != "" {
		src += "/" + dir
	}
	res, err := e.cli.CopyFromContainer(ctx, id, client.CopyFromContainerOptions{SourcePath: src})
	if err != nil {
		remove()
		return nil, wrapNotFound(err)
	}
	if !res.Stat.Mode.IsDir() {
		_ = res.Content.Close()
		remove()
		return nil, ErrNotDirectory
	}
	return &treeReader{ReadCloser: res.Content, remove: remove}, nil
}

type treeReader struct {
	io.ReadCloser
	remove func()
}

func (r *treeReader) Close() error {
	err := r.ReadCloser.Close()
	r.remove()
	return err
}
