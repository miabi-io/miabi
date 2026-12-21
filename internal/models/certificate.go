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

package models

import (
	"strings"
	"time"
)

// Certificate sources.
const (
	// CertSourceImported is a bring-your-own certificate the user uploaded.
	CertSourceImported = "imported"
	CertSourceACME     = "acme"
)

// Managed-certificate (ACME) statuses.
const (
	CertStatusActive  = "active"  // issued and in use
	CertStatusIssuing = "issuing" // issuance in progress
	CertStatusFailed  = "failed"  // last issuance/renewal failed (see LastError)
)

// The PEM and key are sourced server-side at render time; KeyEnc is encrypted and never returned.
type Certificate struct {
	ID          uint `json:"id" gorm:"primaryKey"`
	WorkspaceID uint `json:"workspace_id" gorm:"index:idx_cert_workspace_name,unique;not null"`
	// Name is the unique slug handle scoped to the workspace.
	Name string `json:"name" gorm:"index:idx_cert_workspace_name,unique;not null"`
	// DisplayName is the free-text label shown in the UI; not unique.
	DisplayName string `json:"display_name"`
	CertPEM     string `json:"-" gorm:"type:text"` // leaf + intermediates (PEM)
	KeyEnc      string `json:"-" gorm:"type:text"` // private key, encrypted at rest

	// Parsed metadata (populated on import / replace / issue).
	CommonName string    `json:"common_name"`
	DNSNames   []string  `json:"dns_names" gorm:"serializer:json"` // SANs, for host auto-match
	Issuer     string    `json:"issuer"`
	NotBefore  time.Time `json:"not_before"`
	NotAfter   time.Time `json:"not_after"`
	SerialHex  string    `json:"serial_hex"`

	// Managed (ACME) fields; apply only to "acme" certs (Source defaults to "imported").
	Source        string `json:"source" gorm:"not null;default:imported"` // imported | acme
	DNSProviderID *uint  `json:"dns_provider_id,omitempty" gorm:"index"`  // provider used to issue
	// RequestedNames are what issuance asks for, so a failed request can be retried before any certificate exists.
	RequestedNames []string `json:"requested_names,omitempty" gorm:"serializer:json"`
	AutoRenew      bool     `json:"auto_renew" gorm:"not null;default:false"`
	Status         string   `json:"status" gorm:"not null;default:active"` // active | issuing | failed
	LastError      string   `json:"last_error,omitempty"`
	// IssueAttempts counts consecutive failed issuances; NextRetryAt is when a failed one is tried again by itself.
	IssueAttempts int        `json:"issue_attempts" gorm:"not null;default:0"`
	NextRetryAt   *time.Time `json:"next_retry_at,omitempty" gorm:"index"`

	// Metadata carries the managed-by and GitOps source labels a declarative prune is scoped by.
	Metadata Metadata `json:"metadata,omitempty" gorm:"serializer:json"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Covers reports whether the certificate's common name or a SAN matches host.
func (c *Certificate) Covers(host string) bool {
	return NamesCover(append([]string{c.CommonName}, c.DNSNames...), host)
}

// NamesCover matches host exactly or by a wildcard, which covers exactly one label: *.example.com covers a.example.com, not a.b.example.com.
func NamesCover(names []string, host string) bool {
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if host == "" {
		return false
	}
	for _, n := range names {
		n = strings.ToLower(strings.TrimSpace(n))
		if n == "" {
			continue
		}
		if n == host {
			return true
		}
		if rest, ok := strings.CutPrefix(n, "*."); ok {
			if i := strings.IndexByte(host, '.'); i > 0 && host[i+1:] == rest {
				return true
			}
		}
	}
	return false
}
