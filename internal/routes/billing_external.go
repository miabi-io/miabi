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
	"context"
	"errors"
	"fmt"

	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/billing"
	"github.com/miabi-io/miabi/internal/services/certificate"
	"github.com/miabi-io/miabi/internal/services/cluster"
	"github.com/miabi-io/miabi/internal/services/domain"
	"github.com/miabi-io/miabi/internal/services/managedcert"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/gorm"
)

func externalDeps(clusters *cluster.Service, workspaces *repositories.WorkspaceRepository, domains *domain.Service,
	domainRepo *repositories.DomainRepository, certs *repositories.CertificateRepository, managed *managedcert.Service) billing.ExternalDeps {
	def := func() (*models.Cluster, error) { return clusters.Cluster(models.DefaultClusterID) }
	return billing.ExternalDeps{
		SystemWorkspace: func() (uint, error) {
			ws, err := workspaces.FindSystem()
			if err != nil {
				return 0, err
			}
			return ws.ID, nil
		},
		Cluster: def,
		SetDomain: func(name string) error {
			c, err := def()
			if err != nil || c.ExternalBaseDomain == name {
				return err
			}
			// The old domain's certificate cannot serve the new one, and the cluster refuses a change that strands it.
			none := uint(0)
			_, err = clusters.UpdateCluster(c.ID, cluster.ClusterPatch{ExternalBaseDomain: &name, ExternalCertificateID: &none})
			switch {
			case errors.Is(err, cluster.ErrExternalAccessPinned):
				return fmt.Errorf("%w: %v", billing.ErrClusterExternalPinned, err)
			case errors.Is(err, cluster.ErrExternalDomainTaken):
				return fmt.Errorf("%w: %v", billing.ErrClusterExternalTaken, err)
			}
			return err
		},
		SetCertificate: func(certID uint) error {
			c, err := def()
			if err != nil {
				return err
			}
			_, err = clusters.UpdateCluster(c.ID, cluster.ClusterPatch{ExternalCertificateID: &certID})
			return err
		},
		Domains:      externalDomains{svc: domains, repo: domainRepo},
		Certificates: externalCertificates{repo: certs, managed: managed},
	}
}

type externalDomains struct {
	svc  *domain.Service
	repo *repositories.DomainRepository
}

func (d externalDomains) FindByName(workspaceID uint, name string) (*models.Domain, error) {
	list, err := d.repo.ListByWorkspace(workspaceID)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].Name == name {
			return &list[i], nil
		}
	}
	return nil, nil
}

func (d externalDomains) Create(workspaceID uint, name string) (*models.Domain, error) {
	return d.svc.Create(workspaceID, domain.Input{Name: name})
}

func (d externalDomains) ConnectToProvider(workspaceID uint, p *models.DNSProvider) (int, error) {
	return d.svc.ConnectToProvider(workspaceID, p)
}

func (d externalDomains) Verify(ctx context.Context, workspaceID, id uint) (*models.Domain, error) {
	return d.svc.Verify(ctx, workspaceID, id)
}

type externalCertificates struct {
	repo    *repositories.CertificateRepository
	managed *managedcert.Service
}

func (c externalCertificates) FindByName(workspaceID uint, name string) (*models.Certificate, error) {
	cert, err := c.repo.FindByName(workspaceID, name)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return cert, err
}

func (c externalCertificates) Request(workspaceID, domainID uint, name string) (*models.Certificate, error) {
	return c.managed.RequestPlatform(workspaceID, domainID, name)
}

func (c externalCertificates) Reissue(workspaceID, certID uint) (*models.Certificate, error) {
	cert, err := c.managed.ReissuePlatform(workspaceID, certID)
	if errors.Is(err, certificate.ErrIssuing) {
		return nil, fmt.Errorf("%w: %v", billing.ErrCertificateIssuing, err)
	}
	return cert, err
}
