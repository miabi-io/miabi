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

package main

import (
	"github.com/miabi-io/miabi/internal/services/certificate"
	"github.com/miabi-io/miabi/internal/services/cluster"
	"github.com/miabi-io/miabi/internal/services/route"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/gorm"
)

// A deploy rewrites the workspace's whole gateway file, so without this it drops every certificate the API had rendered.
func wireDeployCertificates(routes *route.Service, clusters *cluster.Service, db *gorm.DB) {
	certs := certificate.NewService(repositories.NewCertificateRepository(db))
	certs.SetSystemWorkspace(repositories.NewWorkspaceRepository(db))
	routes.SetCertResolver(certs)
	clusters.SetExternalCertificates(certs)
	routes.SetExternalCertificates(clusters)
}
