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

package declarative

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"

	"github.com/miabi-io/miabi/internal/models"
)

var errNoCertificate = errors.New("no PEM CERTIFICATE block")

// CertificateFingerprint hashes the DER of every CERTIFICATE block in order, so PEM whitespace is not a change; "" when none parses.
func CertificateFingerprint(pemText string) string {
	h := sha256.New()
	rest := []byte(pemText)
	found := false
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		found = true
		h.Write(block.Bytes)
	}
	if !found {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

func leafOf(pemText string) (*x509.Certificate, error) {
	block, _ := pem.Decode([]byte(pemText))
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errNoCertificate
	}
	return x509.ParseCertificate(block.Bytes)
}

// Every block must be a parseable certificate, so a pasted private key is refused rather than stored in a manifest.
func checkCertificateChain(pemText string) error {
	rest := []byte(strings.TrimSpace(pemText))
	n := 0
	for len(strings.TrimSpace(string(rest))) > 0 {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			return fmt.Errorf("import.certificate holds text that is not a PEM block")
		}
		if strings.Contains(block.Type, "PRIVATE KEY") {
			return fmt.Errorf("import.certificate holds a private key; put the key in a Secret or SealedSecret and name it in import.keySecretRef")
		}
		if block.Type != "CERTIFICATE" {
			return fmt.Errorf("import.certificate holds a %s block; only CERTIFICATE blocks are accepted", block.Type)
		}
		if _, err := x509.ParseCertificate(block.Bytes); err != nil {
			return fmt.Errorf("import.certificate block %d is not a valid X.509 certificate: %v", n+1, err)
		}
		n++
	}
	if n == 0 {
		return fmt.Errorf("import.certificate needs at least one PEM CERTIFICATE block")
	}
	return nil
}

func (r *Resource) validateCertificate() error {
	c, name := r.Certificate, r.Metadata.Name
	if c == nil || (c.ACME == nil) == (c.Import == nil) {
		return fmt.Errorf("certificate %q: set exactly one of acme (issued by Miabi) and import (a certificate you bring)", name)
	}
	if a := c.ACME; a != nil {
		if !hostnameRe.MatchString(a.Domain) {
			return fmt.Errorf("certificate %q: acme.domain %q must be a valid hostname", name, a.Domain)
		}
		return nil
	}
	im := c.Import
	if err := checkCertificateChain(im.Certificate); err != nil {
		return fmt.Errorf("certificate %q: %v", name, err)
	}
	switch {
	case im.KeySecretRef == "":
		return fmt.Errorf("certificate %q: import.keySecretRef is required: the Secret or SealedSecret holding the private key", name)
	case !nameRe.MatchString(im.KeySecretRef):
		return fmt.Errorf("certificate %q: import.keySecretRef %q must be a resource name matching %s", name, im.KeySecretRef, nameRe)
	}
	return nil
}

func (c *CertificateSpec) normalize() {
	if c.ACME != nil {
		c.ACME.Domain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(c.ACME.Domain)), ".")
	}
	if c.Import != nil {
		c.Import.KeySecretRef = strings.TrimSpace(c.Import.KeySecretRef)
		c.CertFP = CertificateFingerprint(c.Import.Certificate)
	}
}

// Live and desired carry the same fields, so a certificate never drifts on what only one side can know.
func certificateFields(c *CertificateSpec, f map[string]string) {
	f["source"] = c.Source()
	if a := c.ACME; a != nil {
		f["acme.domain"] = a.Domain
		f["acme.wildcard"] = fmt.Sprintf("%t", a.Wildcard)
		f["acme.autoRenew"] = fmt.Sprintf("%t", a.AutoRenewOn())
		return
	}
	if c.CertFP != "" {
		f["certificate"] = "sha256:" + c.CertFP[:min(16, len(c.CertFP))]
	}
}

// Computed only from what the set declares: a route whose hosts reach outside it is left alone.
func noteDomainCertificates(plan *Plan, desired *ResourceSet) {
	domains := desired.ByKind(KindDomain)
	if len(domains) == 0 {
		return
	}
	for _, r := range desired.ByKind(KindRoute) {
		rt := r.Route
		if rt == nil || rt.TLSMode() != "acme" || rt.TLSProvider() != "" || len(rt.Hosts) == 0 {
			continue
		}
		certs := map[string]bool{}
		known := true
		for _, h := range rt.Hosts {
			d := matchDomain(h, domains)
			if d == "" {
				known = false
				break
			}
			dr, _ := desired.Get(string(KindDomain) + "/" + d)
			certs[dr.Domain.TLSCertificate()] = true
		}
		if !known || (len(certs) == 1 && certs[""]) {
			continue
		}
		if len(certs) > 1 {
			plan.Warnings = append(plan.Warnings, fmt.Sprintf(
				"route %q: its hosts are under domains with different certificates, so it serves a gateway ACME certificate instead", r.Metadata.Name))
			continue
		}
		var certName string
		for n := range certs {
			certName = n
		}
		cr, ok := desired.Get(string(KindCertificate) + "/" + certName)
		if !ok || cr.Certificate == nil {
			continue
		}
		names := cr.Certificate.Names()
		for _, h := range rt.Hosts {
			if !models.NamesCover(names, h) {
				plan.Warnings = append(plan.Warnings, fmt.Sprintf(
					"route %q: certificate %q does not cover host %s, so the route serves a gateway ACME certificate instead", r.Metadata.Name, certName, h))
				break
			}
		}
	}
}
