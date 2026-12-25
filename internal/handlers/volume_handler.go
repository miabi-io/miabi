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

package handlers

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/jkaninda/logger"
	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/hostmount"
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/nodes"
	"github.com/miabi-io/miabi/internal/services/audit"
	"github.com/miabi-io/miabi/internal/services/node"
	"github.com/miabi-io/miabi/internal/services/placement"
	"github.com/miabi-io/miabi/internal/services/quota"
	"github.com/miabi-io/miabi/internal/services/storage"
	"github.com/miabi-io/miabi/internal/services/storageclass"
	"github.com/miabi-io/miabi/internal/storage/repositories"
)

type VolumeHandler struct {
	svc     *storage.Service
	users   *repositories.UserRepository
	audit   *audit.Logger
	placer  *Placer
	classes *storageclass.Service
	quota   *quota.Service
}

// SetPlacer wires location placement for volume creates.
func (h *VolumeHandler) SetPlacer(p *Placer) { h.placer = p }

// SetStorageClasses wires the storage-class catalog used by the create form.
func (h *VolumeHandler) SetStorageClasses(s *storageclass.Service, q *quota.Service) {
	h.classes, h.quota = s, q
}

func NewVolumeHandler(svc *storage.Service, users *repositories.UserRepository, auditLog *audit.Logger) *VolumeHandler {
	return &VolumeHandler{svc: svc, users: users, audit: auditLog}
}

// VolumeCreateRequest is the body for creating a managed volume.
type VolumeCreateRequest struct {
	Body VolumeCreateRequestBody `json:"body"`
}

type VolumeCreateRequestBody struct {
	Name string `json:"name" required:"true"`
	// Location is where the volume lives; empty uses the workspace's default location.
	Location string `json:"location"`
	// ServerID pins a node; platform admins only.
	ServerID uint `json:"server_id"`
	// Node pins a node by its fixed name; fixed once created.
	Node   string `json:"node"`
	SizeMB int    `json:"size_mb"` // declared capacity in MB (0 = unspecified)
	// "host" is privileged-only; DriverOpts are encrypted at rest and never returned.
	Driver     string            `json:"driver" enum:"local,nfs,cifs,host"`
	DriverOpts map[string]string `json:"driver_opts"`
	// Empty takes the workspace plan's default, then the node's.
	StorageClass string `json:"storage_class"`
}

func (h *VolumeHandler) Create(c *okapi.Context, req *VolumeCreateRequest) error {
	wsID := middlewares.WorkspaceID(c)
	var sizeBytes int64
	if req.Body.SizeMB > 0 {
		sizeBytes = int64(req.Body.SizeMB) * 1024 * 1024
	}
	if strings.TrimSpace(req.Body.Node) != "" {
		if err := h.svc.NodeApplies(wsID, req.Body.Driver, req.Body.StorageClass); err != nil {
			return c.AbortBadRequest(err.Error())
		}
	}
	placed, err := h.placer.place(c, placement.Request{Location: req.Body.Location, ServerID: req.Body.ServerID, Node: req.Body.Node})
	if err != nil {
		if a := placementAbort(c, err); a != nil {
			return a
		}
		return c.AbortInternalServerError("failed to place the volume", err)
	}
	v, err := h.svc.CreateOn(c.Request().Context(), wsID, placed.ServerID, storage.CreateInput{
		Name:         req.Body.Name,
		SizeBytes:    sizeBytes,
		Driver:       req.Body.Driver,
		DriverOpts:   req.Body.DriverOpts,
		StorageClass: req.Body.StorageClass,
		Meta:         selfOwnerMeta(h.users, c),
	})
	if err != nil {
		if a := quotaAbort(c, err); a != nil {
			return a
		}
		if errors.Is(err, storage.ErrInvalidDriver) || errors.Is(err, storage.ErrDriverDeviceRequired) || errors.Is(err, storage.ErrHostPathRequired) || errors.Is(err, storage.ErrHostPathOverlapsStorage) || errors.Is(err, hostmount.ErrInvalidHostPath) {
			return c.AbortBadRequest(err.Error())
		}
		if errors.Is(err, storageclass.ErrNotFound) || errors.Is(err, storageclass.ErrDisabled) || errors.Is(err, storageclass.ErrNotOnNode) {
			return c.AbortBadRequest(err.Error())
		}
		if errors.Is(err, storageclass.ErrPathMissing) {
			return c.AbortWithError(409, err)
		}
		if errors.Is(err, storage.ErrHostMountNotPrivileged) {
			return c.AbortForbidden(err.Error())
		}
		if errors.Is(err, nodes.ErrNodeOffline) || errors.Is(err, node.ErrNodeCordoned) || errors.Is(err, node.ErrNodeNotFound) {
			return c.AbortWithError(409, err)
		}
		return c.AbortInternalServerError("failed to create volume", err)
	}
	h.record(c, wsID, "volume.create", v.ID)
	return created(c, v)
}

type ListVolumesRequest struct {
	Sort string `query:"sort" enum:"name,-name,size,-size,node,-node,created_at,-created_at" description:"Order by this field, - prefixed for descending; absent keeps newest first"`
}

func (h *VolumeHandler) List(c *okapi.Context, req *ListVolumesRequest) error {
	vols, err := h.svc.List(middlewares.WorkspaceID(c))
	if err != nil {
		return c.AbortInternalServerError("failed to list volumes", err)
	}
	if !sortList(c, vols, req.Sort, volumeSortFields) {
		return nil
	}
	return ok(c, vols)
}

// Reads cached columns only, no live disk walk.
func (h *VolumeHandler) Storage(c *okapi.Context) error {
	sum, err := h.svc.WorkspaceStorage(middlewares.WorkspaceID(c))
	if err != nil {
		return c.AbortInternalServerError("failed to read storage usage", err)
	}
	return ok(c, sum)
}

// Get returns a volume with its live Docker info and the apps that mount it.
func (h *VolumeHandler) Get(c *okapi.Context) error {
	id, err := strconv.Atoi(c.Param("volumeID"))
	if err != nil || id <= 0 {
		return c.AbortBadRequest("invalid volume id")
	}
	detail, err := h.svc.Detail(c.Request().Context(), middlewares.WorkspaceID(c), uint(id))
	if err != nil {
		return c.AbortNotFound("volume not found")
	}
	return ok(c, detail)
}

func (h *VolumeHandler) Delete(c *okapi.Context) error {
	v, err := h.load(c)
	if err != nil {
		return c.AbortNotFound("volume not found")
	}
	if err := h.svc.Delete(c.Request().Context(), v); err != nil {
		return c.AbortWithError(409, err) // likely in use
	}
	h.record(c, v.WorkspaceID, "volume.delete", v.ID)
	return message(c, "volume deleted")
}

// VolumeExpandRequest raises a volume's declared capacity.
type VolumeExpandRequest struct {
	Body VolumeExpandRequestBody `json:"body"`
}

type VolumeExpandRequestBody struct {
	SizeMB int `json:"size_mb" required:"true" min:"1"`
}

// A volume without a size is uncapped; giving it one would be a limit, not an expansion.
func (h *VolumeHandler) Expand(c *okapi.Context, req *VolumeExpandRequest) error {
	v, err := h.load(c)
	if err != nil {
		return c.AbortNotFound("volume not found")
	}
	if v.SizeBytes <= 0 {
		return c.AbortBadRequest("this volume has no declared capacity to expand")
	}
	sizeBytes := int64(req.Body.SizeMB) * 1024 * 1024
	if sizeBytes <= v.SizeBytes {
		return c.AbortBadRequest("the new capacity must be larger than the current one")
	}
	if err := h.svc.Resize(v.WorkspaceID, v.ID, sizeBytes); err != nil {
		if a := quotaAbort(c, err); a != nil {
			return a
		}
		return c.AbortInternalServerError("failed to expand volume", err)
	}
	h.record(c, v.WorkspaceID, "volume.expand", v.ID)
	updated, err := h.svc.Get(v.WorkspaceID, v.ID)
	if err != nil {
		return c.AbortInternalServerError("failed to load volume", err)
	}
	return ok(c, updated)
}

const maxVolumeUploadBytes = 512 << 20 // 512 MiB

// ListFiles returns the files stored in a volume.
func (h *VolumeHandler) ListFiles(c *okapi.Context) error {
	v, err := h.load(c)
	if err != nil {
		return c.AbortNotFound("volume not found")
	}
	files, err := h.svc.ListFiles(c.Request().Context(), v)
	if err != nil {
		return c.AbortInternalServerError("failed to list volume files", err)
	}
	return ok(c, files)
}

type VolumeFileUploaded struct {
	Path string `json:"path"`
}

// UploadFile lands an uploaded file into a volume (multipart: file, path).
func (h *VolumeHandler) UploadFile(c *okapi.Context) error {
	v, err := h.load(c)
	if err != nil {
		return c.AbortNotFound("volume not found")
	}
	file, header, err := c.Request().FormFile("file")
	if err != nil {
		return c.AbortBadRequest("a file is required (field 'file')")
	}
	defer func() { _ = file.Close() }()
	if header.Size > maxVolumeUploadBytes {
		return c.AbortBadRequest("file exceeds the maximum upload size")
	}
	subdir := c.Request().FormValue("path")
	dest, err := h.svc.UploadFile(c.Request().Context(), v, subdir, header.Filename, file, header.Size)
	if err != nil {
		return c.AbortInternalServerError("failed to upload file", err)
	}
	h.record(c, v.WorkspaceID, "volume.upload_file", v.ID)
	return created(c, VolumeFileUploaded{Path: dest})
}

type VolumeFilePathRequest struct {
	Path string `query:"path" description:"File path inside the volume"`
}

// DownloadFile streams a single file out of a volume.
func (h *VolumeHandler) DownloadFile(c *okapi.Context, req *VolumeFilePathRequest) error {
	v, err := h.load(c)
	if err != nil {
		return c.AbortNotFound("volume not found")
	}
	rel := req.Path
	rc, size, err := h.svc.DownloadFile(c.Request().Context(), v, rel)
	if err != nil {
		if errors.Is(err, storage.ErrFileNotFound) {
			return c.AbortNotFound("file not found")
		}
		if errors.Is(err, docker.ErrIsDirectory) {
			return c.AbortWithError(http.StatusBadRequest, errVolumePathIsDirectory)
		}
		if errors.Is(err, docker.ErrNotRegularFile) {
			return c.AbortBadRequest("path is a symbolic link or special file, not a regular file")
		}
		return c.AbortInternalServerError("failed to download file", err)
	}
	defer func() { _ = rc.Close() }()
	c.SetHeader("Content-Type", "application/octet-stream")
	c.SetHeader("Content-Disposition", `attachment; filename="`+filepath.Base(rel)+`"`)
	if size > 0 {
		c.SetHeader("Content-Length", strconv.FormatInt(size, 10))
	}
	_, _ = io.Copy(c.Response(), rc)
	return nil
}

var (
	errVolumePathIsDirectory  = &codedError{code: "VOLUME_PATH_IS_DIRECTORY", msg: "path is a directory; download it as an archive"}
	errVolumePathNotDirectory = &codedError{code: "VOLUME_PATH_NOT_DIRECTORY", msg: "path is not a directory"}
	// Coded so a client can tell a missing folder from a server without this route.
	errVolumePathNotFound = &codedError{code: "VOLUME_PATH_NOT_FOUND", msg: "folder not found in volume"}
)

func (h *VolumeHandler) DownloadArchive(c *okapi.Context, req *VolumeFilePathRequest) error {
	v, err := h.load(c)
	if err != nil {
		return c.AbortNotFound("volume not found")
	}
	rc, err := h.svc.OpenFolder(c.Request().Context(), v, req.Path)
	if err != nil {
		switch {
		case errors.Is(err, storage.ErrFileNotFound):
			return c.AbortWithError(http.StatusNotFound, errVolumePathNotFound)
		case errors.Is(err, docker.ErrNotDirectory):
			return c.AbortWithError(http.StatusBadRequest, errVolumePathNotDirectory)
		}
		return c.AbortInternalServerError("failed to download folder", err)
	}
	defer func() { _ = rc.Close() }()
	name := path.Base(path.Clean("/" + req.Path))
	if name == "/" {
		name = v.Name
	}
	c.SetHeader("Content-Type", "application/x-tar")
	c.SetHeader("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name + ".tar"}))
	if err := storage.WriteFolderArchive(c.Response(), rc); err != nil {
		logger.Warn("volume folder download interrupted", "volume", v.ID, "error", err)
		// The 200 is already sent: only a broken connection tells the client the archive is incomplete.
		panic(http.ErrAbortHandler)
	}
	return nil
}

func (h *VolumeHandler) UploadArchive(c *okapi.Context) error {
	v, err := h.load(c)
	if err != nil {
		return c.AbortNotFound("volume not found")
	}
	q := c.Request().URL.Query()
	owner, err := storage.ParseOwner(q.Get("owner"))
	if err != nil {
		return c.AbortBadRequest(err.Error())
	}
	res, err := h.svc.UploadArchive(c.Request().Context(), v, q.Get("path"), owner, c.Request().Body)
	if err != nil {
		var invalid *storage.ArchiveError
		switch {
		case errors.Is(err, storage.ErrArchiveTooLarge):
			return c.AbortWithError(http.StatusRequestEntityTooLarge, &codedError{code: "VOLUME_ARCHIVE_TOO_LARGE", msg: err.Error()})
		case errors.As(err, &invalid):
			return c.AbortWithError(http.StatusBadRequest, &codedError{code: "VOLUME_ARCHIVE_INVALID", msg: err.Error()})
		}
		return c.AbortInternalServerError("failed to upload folder", err)
	}
	h.record(c, v.WorkspaceID, "volume.upload_folder", v.ID)
	return ok(c, res)
}

// DeleteFile removes a file or directory from a volume.
func (h *VolumeHandler) DeleteFile(c *okapi.Context, req *VolumeFilePathRequest) error {
	v, err := h.load(c)
	if err != nil {
		return c.AbortNotFound("volume not found")
	}
	if err := h.svc.DeleteFile(c.Request().Context(), v, req.Path); err != nil {
		if errors.Is(err, storage.ErrFileNotFound) {
			return c.AbortNotFound("file not found")
		}
		return c.AbortInternalServerError("failed to delete file", err)
	}
	h.record(c, v.WorkspaceID, "volume.delete_file", v.ID)
	return message(c, "file deleted")
}

func (h *VolumeHandler) load(c *okapi.Context) (*models.Volume, error) {
	id, err := resolveID(c.Param("volumeID"), h.svc.IDByUID)
	if err != nil {
		return nil, errors.New("invalid volume id")
	}
	return h.svc.Get(middlewares.WorkspaceID(c), id)
}

func (h *VolumeHandler) record(c *okapi.Context, wsID uint, action string, id uint) {
	actor := middlewares.UserID(c)
	h.audit.Record(audit.Entry{ActorID: &actor, WorkspaceID: &wsID, Action: action, TargetType: "volume", TargetID: strconv.Itoa(int(id)), IP: c.RealIP()})
}

// Never exposes the operator's host path.
type StorageClassOption struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	Description string `json:"description,omitempty"`
	IsDefault   bool   `json:"is_default"`
	Shared      bool   `json:"shared"`
}

type StorageClassesRequest struct {
	Location string `query:"location" description:"Location to list classes for; empty means where a create naming none would land"`
}

func (h *VolumeHandler) StorageClasses(c *okapi.Context, req *StorageClassesRequest) error {
	if h.classes == nil {
		return ok(c, []StorageClassOption{})
	}
	wsID := middlewares.WorkspaceID(c)
	placed, err := h.placer.place(c, placement.Request{Location: req.Location})
	if err != nil {
		if a := placementAbort(c, err); a != nil {
			return a
		}
		return c.AbortInternalServerError("failed to resolve the location", err)
	}
	classes, err := h.classes.ListForNode(placed.ServerID)
	if err != nil {
		return c.AbortInternalServerError("failed to list storage classes", err)
	}
	binding := h.quota.EffectiveStorageClasses(wsID)
	out := []StorageClassOption{}
	for i := range classes {
		sc := classes[i]
		if !sc.Enabled || !binding.Allows(sc.Name) {
			continue
		}
		isDefault := sc.IsDefault
		if binding.Default != "" {
			isDefault = sc.Name == binding.Default
		}
		out = append(out, StorageClassOption{
			Name: sc.Name, DisplayName: sc.DisplayName, Description: sc.Description,
			IsDefault: isDefault, Shared: sc.Shared,
		})
	}
	return ok(c, out)
}
