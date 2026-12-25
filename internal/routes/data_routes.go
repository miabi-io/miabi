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

package routes

import (
	"net/http"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/dto"
	"github.com/miabi-io/miabi/internal/handlers"
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/database"
	"github.com/miabi-io/miabi/internal/services/portforward"
	"github.com/miabi-io/miabi/internal/services/storage"
)

func (r *Router) databaseRoutes() []okapi.RouteDefinition {
	g := r.v1.Group("/workspaces").WithTagInfo(okapi.GroupTag{Name: "Databases", Description: "Managed databases (PostgreSQL, MySQL, MariaDB, Redis, MongoDB, libSQL)."})
	scoped := func(min models.WorkspaceRole) []okapi.Middleware {
		return []okapi.Middleware{r.authenticate, r.scope, middlewares.RequireRole(min)}
	}
	const base = "/{workspace}/databases"

	return []okapi.RouteDefinition{
		// Resolved engine defaults (image/version from the deployment-config catalog).
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/database-engines",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.database.Engines,
			Summary:     "List engine default images/versions",
			Response:    &dto.Response[[]database.EngineDefault]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/database-sizes",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.database.Sizes,
			Summary:     "List the database sizes the workspace may pick from",
			Response:    &dto.Response[database.SizeOffer]{},
		},

		{
			Method:      http.MethodGet,
			Path:        base,
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     okapi.H(r.h.database.List),
			Summary:     "List database instances",
			Request:     &handlers.ListDatabasesRequest{},
			Response:    &dto.Response[[]models.DatabaseInstance]{},
		},
		{
			Method:        http.MethodPost,
			Path:          base,
			Group:         g,
			Middlewares:   scoped(models.WorkspaceRoleDeveloper),
			Handler:       okapi.H(r.h.database.Create),
			Summary:       "Provision a database instance",
			Request:       &handlers.CreateDatabaseRequest{},
			Response:      &dto.Response[models.DatabaseInstance]{},
			DefaultStatus: http.StatusCreated,
		},
		// Static segment registered before "/{databaseID}" so it isn't captured as an id.
		{
			Method:      http.MethodGet,
			Path:        base + "/events",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.database.WorkspaceEvents,
			Summary:     "Stream live status of all instances in the workspace (SSE)",
			Options: []okapi.RouteOption{
				okapi.DocResponseDescription(200, "Server-sent events stream: live status of every instance in the workspace"),
			},
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{databaseID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.database.Get,
			Summary:     "Get a database instance",
			Response:    &dto.Response[models.DatabaseInstance]{},
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{databaseID}/status",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.database.Status,
			Summary:     "Get live instance status (one-shot)",
			Response:    &dto.Response[database.LiveStatus]{},
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{databaseID}/events",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.database.Events,
			Summary:     "Stream live instance status: provisioning/upgrade/start-stop (SSE)",
			Options: []okapi.RouteOption{
				okapi.DocResponseDescription(200, "Server-sent events stream: live instance status"),
			},
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{databaseID}/credentials",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleAdmin),
			Handler:     r.h.database.Credentials,
			Summary:     "Reveal the instance admin connection (admin)",
			Response:    &dto.Response[database.ConnectionInfo]{},
		},

		{
			Method:      http.MethodGet,
			Path:        base + "/{databaseID}/forward",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleAdmin),
			Handler:     r.h.database.ListForwards,
			Summary:     "List live forward sessions (admin)",
			Response:    &dto.Response[[]portforward.Session]{},
		},
		{
			Method:        http.MethodPost,
			Path:          base + "/{databaseID}/forward",
			Group:         g,
			Middlewares:   scoped(models.WorkspaceRoleAdmin),
			Handler:       r.h.database.OpenForward,
			Summary:       "Open an external port-forward (admin)",
			Response:      &dto.Response[portforward.Session]{},
			DefaultStatus: http.StatusCreated,
		},
		{
			Method:      http.MethodDelete,
			Path:        base + "/{databaseID}/forward/{sessionID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleAdmin),
			Handler:     r.h.database.CloseForward,
			Summary:     "Close a port-forward session (admin)",
			Response:    &dto.Response[dto.MessageData]{},
		},
		{
			Method:      http.MethodPost,
			Path:        base + "/{databaseID}/start",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.database.Start,
			Summary:     "Start the database instance",
			Response:    &dto.Response[dto.MessageData]{},
		},
		{
			Method:      http.MethodPost,
			Path:        base + "/{databaseID}/stop",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.database.Stop,
			Summary:     "Stop the database instance",
			Response:    &dto.Response[dto.MessageData]{},
		},
		{
			Method:      http.MethodPost,
			Path:        base + "/{databaseID}/restart",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.database.Restart,
			Summary:     "Restart the database instance",
			Response:    &dto.Response[dto.MessageData]{},
		},
		{
			Method:      http.MethodPost,
			Path:        base + "/{databaseID}/redeploy",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.database.Redeploy,
			Summary:     "Recreate the database instance's container on its existing data volume",
			Response:    &dto.Response[dto.MessageData]{},
		},
		{
			Method:      http.MethodPut,
			Path:        base + "/{databaseID}/resources",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.database.Resize),
			Summary:     "Set the database instance's CPU and memory limits",
			Request:     &handlers.ResizeDatabaseRequest{},
			Response:    &dto.Response[models.DatabaseInstance]{},
		},
		{
			Method:      http.MethodPut,
			Path:        base + "/{databaseID}/placement",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleAdmin),
			Handler:     okapi.H(r.h.database.SetPlacement),
			Summary:     "Mark the database instance dedicated or open for sharing (admin)",
			Request:     &handlers.SetDatabasePlacementRequest{},
			Response:    &dto.Response[models.DatabaseInstance]{},
		},
		{
			Method:      http.MethodPost,
			Path:        base + "/{databaseID}/sync-sizes",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.database.SyncSizes,
			Summary:     "Refresh database size info",
			Response:    &dto.Response[models.DatabaseInstance]{},
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{databaseID}/logs",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     okapi.H(r.h.database.Logs),
			Summary:     "Stream database container logs (SSE)",
			Request:     &handlers.DatabaseLogsRequest{},
			Options: []okapi.RouteOption{
				okapi.DocResponseDescription(200, "Server-sent events stream: container log lines"),
			},
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{databaseID}/upgrade",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.database.UpgradeOptions),
			Summary:     "Upgrade options + plan preview (use ?version= to preview a target)",
			Request:     &handlers.DatabaseUpgradeOptionsRequest{},
			Response:    &dto.Response[database.UpgradeOptions]{},
			Options: []okapi.RouteOption{
				okapi.DocResponseDescription(200, "The upgrade options; with ?version= the upgrade plan (database.UpgradePlan) instead"),
			},
		},
		{
			Method:      http.MethodPost,
			Path:        base + "/{databaseID}/upgrade",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.database.Upgrade),
			Summary:     "Upgrade the database engine version",
			Request:     &handlers.UpgradeDatabaseRequest{},
			Response:    &dto.Response[models.DatabaseInstance]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        base + "/{databaseID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.database.Delete,
			Summary:     "Delete a database instance",
			Response:    &dto.Response[dto.MessageData]{},
		},

		// Networks the instance is attached to (the default is always attached).
		{
			Method:      http.MethodPost,
			Path:        base + "/{databaseID}/networks/{networkID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.database.AttachNetwork,
			Summary:     "Attach a network to a database",
			Response:    &dto.Response[models.DatabaseInstance]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        base + "/{databaseID}/networks/{networkID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.database.DetachNetwork,
			Summary:     "Detach a network from a database",
			Response:    &dto.Response[models.DatabaseInstance]{},
		},

		// Named "timeline" because /{databaseID}/events is already the live status stream.
		{
			Method:      http.MethodGet,
			Path:        base + "/{databaseID}/timeline",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     okapi.H(r.h.events.DatabaseList),
			Summary:     "List database instance timeline events",
			Request:     &handlers.ListEventsRequest{},
			Response:    &dto.Response[[]models.AppEvent]{},
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{databaseID}/timeline/stream",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.events.DatabaseStream,
			Summary:     "Stream database instance timeline events (SSE)",
			Options: []okapi.RouteOption{
				okapi.DocResponseDescription(200, "Server-sent events stream: database instance timeline events as they happen"),
			},
		},
		// Logical databases hosted on an instance (SQL engines).
		{
			Method:      http.MethodGet,
			Path:        base + "/{databaseID}/databases",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.database.ListDatabases,
			Summary:     "List databases on an instance",
			Response:    &dto.Response[[]models.Database]{},
		},
		{
			Method:        http.MethodPost,
			Path:          base + "/{databaseID}/databases",
			Group:         g,
			Middlewares:   scoped(models.WorkspaceRoleDeveloper),
			Handler:       okapi.H(r.h.database.CreateDatabase),
			Summary:       "Create a database (optionally attach to an app)",
			Request:       &handlers.CreateLogicalDatabaseRequest{},
			Response:      &dto.Response[handlers.LogicalDatabaseCreated]{},
			DefaultStatus: http.StatusCreated,
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{databaseID}/databases/{dbID}/connection",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleAdmin),
			Handler:     r.h.database.DatabaseConnection,
			Summary:     "Reveal a database connection (admin)",
			Response:    &dto.Response[database.ConnectionInfo]{},
		},
		{
			Method:      http.MethodPost,
			Path:        base + "/{databaseID}/databases/{dbID}/readonly-user",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleAdmin),
			Handler:     r.h.database.EnableReadOnlyUser,
			Summary:     "Add a read-only user (PostgreSQL)",
			Description: "SELECT on every table, now and future. Its credentials are revealed with the connection. Idempotent.",
			Response:    &dto.Response[models.Database]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        base + "/{databaseID}/databases/{dbID}/readonly-user",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleAdmin),
			Handler:     r.h.database.DisableReadOnlyUser,
			Summary:     "Remove the read-only user",
			Response:    &dto.Response[models.Database]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        base + "/{databaseID}/databases/{dbID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.database.DeleteDatabase,
			Summary:     "Delete a database",
			Response:    &dto.Response[dto.MessageData]{},
		},
	}
}

func (r *Router) volumeRoutes() []okapi.RouteDefinition {
	g := r.v1.Group("/workspaces").WithTagInfo(okapi.GroupTag{Name: "Volumes", Description: "Persistent storage volumes."})
	scoped := func(min models.WorkspaceRole) []okapi.Middleware {
		return []okapi.Middleware{r.authenticate, r.scope, middlewares.RequireRole(min)}
	}
	const base = "/{workspace}/volumes"

	return []okapi.RouteDefinition{
		{
			Method:      http.MethodGet,
			Path:        base,
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     okapi.H(r.h.volume.List),
			Summary:     "List volumes",
			Request:     &handlers.ListVolumesRequest{},
			Response:    &dto.Response[[]models.Volume]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/storage",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.volume.Storage,
			Summary:     "Workspace storage summary (declared vs measured usage)",
			Response:    &dto.Response[storage.WorkspaceStorage]{},
		},
		{
			Method:      http.MethodGet,
			Path:        "/{workspace}/storage-classes",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     okapi.H(r.h.volume.StorageClasses),
			Summary:     "List the storage classes this workspace may create volumes on",
			Request:     &handlers.StorageClassesRequest{},
			Response:    &dto.Response[[]handlers.StorageClassOption]{},
		},
		{
			Method:        http.MethodPost,
			Path:          base,
			Group:         g,
			Middlewares:   scoped(models.WorkspaceRoleDeveloper),
			Handler:       okapi.H(r.h.volume.Create),
			Summary:       "Create a volume",
			Request:       &handlers.VolumeCreateRequest{},
			Response:      &dto.Response[models.Volume]{},
			DefaultStatus: http.StatusCreated,
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{volumeID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.volume.Get,
			Summary:     "Get a volume (with usage)",
			Response:    &dto.Response[storage.VolumeDetail]{},
		},
		{
			Method:      http.MethodDelete,
			Path:        base + "/{volumeID}",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.volume.Delete,
			Summary:     "Delete a volume",
			Response:    &dto.Response[dto.MessageData]{},
		},
		{
			Method:      http.MethodPost,
			Path:        base + "/{volumeID}/expand",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.volume.Expand),
			Summary:     "Expand a volume's declared capacity",
			Request:     &handlers.VolumeExpandRequest{},
			Response:    &dto.Response[models.Volume]{},
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{volumeID}/files",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     r.h.volume.ListFiles,
			Summary:     "List files in a volume",
			Response:    &dto.Response[[]storage.VolumeFile]{},
		},
		{
			Method:        http.MethodPost,
			Path:          base + "/{volumeID}/files",
			Group:         g,
			Middlewares:   scoped(models.WorkspaceRoleDeveloper),
			Handler:       r.h.volume.UploadFile,
			Summary:       "Upload a file into a volume (multipart: file, path)",
			Response:      &dto.Response[handlers.VolumeFileUploaded]{},
			DefaultStatus: http.StatusCreated,
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{volumeID}/files/download",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     okapi.H(r.h.volume.DownloadFile),
			Summary:     "Download a file from a volume",
			Request:     &handlers.VolumeFilePathRequest{},
			Options: []okapi.RouteOption{
				okapi.DocResponseDescription(200, "The file contents as an application/octet-stream attachment"),
			},
		},
		{
			Method:      http.MethodGet,
			Path:        base + "/{volumeID}/files/archive",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleViewer),
			Handler:     okapi.H(r.h.volume.DownloadArchive),
			Summary:     "Download a folder from a volume as a tar archive",
			Request:     &handlers.VolumeFilePathRequest{},
			Options: []okapi.RouteOption{
				okapi.DocResponseDescription(200, "An uncompressed tar whose entries are relative to the folder"),
			},
		},
		{
			Method:      http.MethodPut,
			Path:        base + "/{volumeID}/files/archive",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     r.h.volume.UploadArchive,
			Summary:     "Extract a tar archive into a volume folder, merging with what is there",
			Response:    &dto.Response[storage.ArchiveResult]{},
			Options: []okapi.RouteOption{
				okapi.DocQueryParam("path", "string", "Destination folder inside the volume; empty is the volume root", false),
				okapi.DocQueryParam("owner", "string", "Numeric uid[:gid] owning what is written; root by default", false),
				okapi.DocRequestContentType("application/x-tar"),
			},
		},
		{
			Method:      http.MethodDelete,
			Path:        base + "/{volumeID}/files",
			Group:       g,
			Middlewares: scoped(models.WorkspaceRoleDeveloper),
			Handler:     okapi.H(r.h.volume.DeleteFile),
			Summary:     "Delete a file from a volume",
			Request:     &handlers.VolumeFilePathRequest{},
			Response:    &dto.Response[dto.MessageData]{},
		},
	}
}
