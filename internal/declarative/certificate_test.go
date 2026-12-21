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

package declarative_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"strings"
	"testing"
	"time"

	d "github.com/miabi-io/miabi/internal/declarative"
)

func selfSigned(t *testing.T, cn string, sans ...string) (certPEM, keyPEM string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: cn}, DNSNames: sans,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(90 * 24 * time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kder, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder}))
}

func indent(s string) string {
	return "      " + strings.ReplaceAll(strings.TrimSpace(s), "\n", "\n      ")
}

func importedCert(name, certPEM string) string {
	return `
apiVersion: miabi.io/v1
kind: Certificate
metadata: { name: ` + name + ` }
spec:
  import:
    keySecretRef: ` + name + `-key
    certificate: |
` + indent(certPEM) + "\n"
}

const acmeCert = `
apiVersion: miabi.io/v1
kind: Certificate
metadata: { name: shop-wildcard }
spec:
  acme: { domain: Shop.Example.com, wildcard: true }
`

func TestCertificateParses(t *testing.T) {
	certPEM, _ := selfSigned(t, "partner.example.com", "partner.example.com")
	set, err := d.Parse([]byte(acmeCert + "---" + importedCert("partner", certPEM)))
	if err != nil {
		t.Fatal(err)
	}
	a, _ := set.Get("Certificate/shop-wildcard")
	if a.Certificate.ACME.Domain != "shop.example.com" || !a.Certificate.ACME.AutoRenewOn() || a.Certificate.Source() != "acme" {
		t.Errorf("acme = %+v", a.Certificate.ACME)
	}
	im, _ := set.Get("Certificate/partner")
	if im.Certificate.CertFP == "" || im.Certificate.CertFP != d.CertificateFingerprint(certPEM) {
		t.Errorf("fingerprint not stamped: %q", im.Certificate.CertFP)
	}
	if got := im.Certificate.Names(); len(got) < 1 || got[0] != "partner.example.com" {
		t.Errorf("names = %v", got)
	}
	out, err := d.Marshal(set)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "CertFP") || strings.Contains(string(out), "certFP") {
		t.Errorf("fingerprint serialized:\n%s", out)
	}
	again, err := d.Parse(out)
	if err != nil {
		t.Fatalf("round trip: %v\n%s", err, out)
	}
	if r, _ := again.Get("Certificate/partner"); r.Certificate.CertFP != im.Certificate.CertFP {
		t.Error("round trip changed the fingerprint")
	}
}

func TestCertificateFingerprintIgnoresWhitespace(t *testing.T) {
	certPEM, _ := selfSigned(t, "a.example.com")
	if d.CertificateFingerprint(certPEM) != d.CertificateFingerprint("\n\n"+certPEM+"\n\n") {
		t.Error("whitespace changed the fingerprint")
	}
	other, _ := selfSigned(t, "a.example.com")
	if d.CertificateFingerprint(certPEM) == d.CertificateFingerprint(other) {
		t.Error("two certificates share a fingerprint")
	}
	if d.CertificateFingerprint("nothing here") != "" {
		t.Error("non-PEM text has a fingerprint")
	}
}

func TestCertificateValidation(t *testing.T) {
	certPEM, keyPEM := selfSigned(t, "a.example.com")
	cases := []struct{ name, doc, want string }{
		{"neither source", "kind: Certificate\nmetadata: { name: c }\nspec: {}", "exactly one of acme"},
		{"both sources", "kind: Certificate\nmetadata: { name: c }\nspec:\n  acme: { domain: a.example.com }\n  import: { certificate: x, keySecretRef: k }", "exactly one of acme"},
		{"bad acme domain", "kind: Certificate\nmetadata: { name: c }\nspec:\n  acme: { domain: 'not a host' }", "valid hostname"},
		{"name not a slug", "kind: Certificate\nmetadata: { name: shop.example.com }\nspec:\n  acme: { domain: shop.example.com }", "must match"},
		{"pasted key", "kind: Certificate\nmetadata: { name: c }\nspec:\n  import:\n    keySecretRef: k\n    certificate: |\n" + indent(certPEM+keyPEM), "holds a private key"},
		{"garbage", "kind: Certificate\nmetadata: { name: c }\nspec:\n  import: { certificate: hello, keySecretRef: k }", "not a PEM block"},
		{"no key ref", "kind: Certificate\nmetadata: { name: c }\nspec:\n  import:\n    certificate: |\n" + indent(certPEM), "keySecretRef is required"},
		{"bad key ref", "kind: Certificate\nmetadata: { name: c }\nspec:\n  import:\n    keySecretRef: Bad_Ref\n    certificate: |\n" + indent(certPEM), "must be a resource name"},
		{"unknown field", "kind: Certificate\nmetadata: { name: c }\nspec:\n  acme: { domain: a.example.com, names: [b.example.com] }", "field names not found"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := d.Parse([]byte("apiVersion: miabi.io/v1\n" + tc.doc + "\n"))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

func liveCert(name string, spec d.CertificateSpec) d.Resource {
	return d.Resource{APIVersion: d.APIVersion, Kind: d.KindCertificate, Metadata: d.Meta{Name: name}, Certificate: &spec}
}

func TestCertificatePlan(t *testing.T) {
	certPEM, _ := selfSigned(t, "partner.example.com")
	rotated, _ := selfSigned(t, "partner.example.com")
	desired, err := d.Parse([]byte(acmeCert + "---" + importedCert("partner", certPEM)))
	if err != nil {
		t.Fatal(err)
	}
	on := true
	inSync := func() *d.ResourceSet {
		a := d.NewResourceSet()
		a.Add(liveCert("shop-wildcard", d.CertificateSpec{ACME: &d.CertificateACMESpec{Domain: "shop.example.com", Wildcard: true, AutoRenew: &on}}))
		a.Add(liveCert("partner", d.CertificateSpec{Import: &d.CertificateImportSpec{}, CertFP: d.CertificateFingerprint(certPEM)}))
		return a
	}

	if p := d.BuildPlan(desired, d.NewResourceSet(), d.PlanOptions{}); func() bool { c, _, _, _ := p.Counts(); return c != 2 }() {
		t.Errorf("first apply should create both: %+v", p.Changes)
	}
	if p := d.BuildPlan(desired, inSync(), d.PlanOptions{}); p.HasChanges() {
		t.Errorf("in sync should be a noop: %+v", p.Changes)
	}

	live := inSync()
	live.Add(liveCert("partner", d.CertificateSpec{Import: &d.CertificateImportSpec{}, CertFP: d.CertificateFingerprint(rotated)}))
	p := d.BuildPlan(desired, live, d.PlanOptions{})
	if len(p.Changes) != 1 || p.Changes[0].Name != "partner" || p.Changes[0].Fields[0].Field != "certificate" {
		t.Fatalf("rotation should be one certificate update: %+v", p.Changes)
	}
	if strings.Contains(p.Changes[0].Fields[0].To, "BEGIN") {
		t.Error("PEM leaked into the plan")
	}

	live = inSync()
	live.Add(liveCert("shop-wildcard", d.CertificateSpec{ACME: &d.CertificateACMESpec{Domain: "shop.example.com"}}))
	p = d.BuildPlan(desired, live, d.PlanOptions{})
	if len(p.Changes) != 1 || len(p.Changes[0].Fields) != 1 || p.Changes[0].Fields[0].Field != "acme.wildcard" {
		t.Fatalf("wildcard change: %+v", p.Changes)
	}

	live = inSync()
	live.Add(liveCert("shop-wildcard", d.CertificateSpec{Import: &d.CertificateImportSpec{}, CertFP: "abc"}))
	p = d.BuildPlan(desired, live, d.PlanOptions{})
	found := false
	for _, f := range p.Changes[0].Fields {
		found = found || (f.Field == "source" && f.From == "import" && f.To == "acme")
	}
	if !found {
		t.Errorf("source change must surface as a source field for the immutability refusal: %+v", p.Changes)
	}
}

func TestCertificateApplyRank(t *testing.T) {
	set, err := d.Parse([]byte(`
apiVersion: miabi.io/v1
kind: Application
metadata: { name: web }
spec: { image: nginx }
---
apiVersion: miabi.io/v1
kind: Route
metadata: { name: web }
spec: { hosts: [shop.example.com], app: web, tls: { certificate: shop-wildcard } }
---
apiVersion: miabi.io/v1
kind: Domain
metadata: { name: shop.example.com }
---
apiVersion: miabi.io/v1
kind: Secret
metadata: { name: k }
spec: { generate: true }
` + "---" + acmeCert))
	if err != nil {
		t.Fatal(err)
	}
	p := d.BuildPlan(set, d.NewResourceSet(), d.PlanOptions{})
	var order []string
	for _, c := range p.Changes {
		order = append(order, string(c.Kind))
	}
	idx := func(k string) int {
		for i, o := range order {
			if o == k {
				return i
			}
		}
		return -1
	}
	if !(idx("Domain") < idx("Certificate") && idx("Secret") < idx("Certificate") && idx("Certificate") < idx("Route")) {
		t.Errorf("order = %v", order)
	}
}

func TestCertificateEdges(t *testing.T) {
	certPEM, _ := selfSigned(t, "partner.example.com")
	set, err := d.Parse([]byte(acmeCert + "---" + importedCert("partner", certPEM) + `---
apiVersion: miabi.io/v1
kind: Secret
metadata: { name: partner-key }
spec: { generate: true }
---
apiVersion: miabi.io/v1
kind: Domain
metadata: { name: shop.example.com }
spec: { tls: { certificate: shop-wildcard } }
---
apiVersion: miabi.io/v1
kind: Application
metadata: { name: web }
spec: { image: nginx }
---
apiVersion: miabi.io/v1
kind: Route
metadata: { name: web }
spec: { hosts: [partner.example.com], app: web, tls: { certificate: partner } }
`))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{
		"Certificate/shop-wildcard->Domain/shop.example.com": true,
		"Certificate/partner->Secret/partner-key":            true,
		"Domain/shop.example.com->Certificate/shop-wildcard": true,
		"Route/web->Certificate/partner":                     true,
	}
	for _, e := range d.Edges(set) {
		delete(want, e.From+"->"+e.To)
	}
	if len(want) > 0 {
		t.Errorf("missing edges: %v", want)
	}
}

func shopDomain(spec string) string {
	return "apiVersion: miabi.io/v1\nkind: Domain\nmetadata: { name: shop.example.com }\n" + spec + "\n"
}

func TestDomainCertificate(t *testing.T) {
	set, err := d.Parse([]byte(shopDomain("spec: { tls: { certificate: shop-wildcard } }")))
	if err != nil {
		t.Fatal(err)
	}
	r, _ := set.Get("Domain/shop.example.com")
	if r.Domain.TLSMode() != "custom" || r.Domain.TLSCertificate() != "shop-wildcard" {
		t.Errorf("mode = %q, certificate = %q", r.Domain.TLSMode(), r.Domain.TLSCertificate())
	}
	if _, err := d.Parse([]byte(shopDomain("spec: { tls: custom }"))); err != nil {
		t.Errorf("custom without a certificate stays valid: %v", err)
	}
	for _, tc := range []struct{ spec, want string }{
		{"spec: { tls: { mode: acme, certificate: c } }", "applies to mode custom"},
		{"spec: { tls: { certificate: Not_A_Name } }", "must be a resource name"},
	} {
		if _, err := d.Parse([]byte(shopDomain(tc.spec))); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error = %v, want %q", tc.spec, err, tc.want)
		}
	}

	live := d.NewResourceSet()
	live.Add(d.Resource{APIVersion: d.APIVersion, Kind: d.KindDomain, Metadata: d.Meta{Name: "shop.example.com"},
		Domain: &d.DomainSpec{TLS: d.DomainTLSOf("custom", "shop-wildcard")}})
	if p := d.BuildPlan(set, live, d.PlanOptions{}); p.HasChanges() {
		t.Errorf("in sync should be a noop: %+v", p.Changes)
	}
	dropped, _ := d.Parse([]byte(shopDomain("spec: { tls: custom }")))
	p := d.BuildPlan(dropped, live, d.PlanOptions{})
	if len(p.Changes) != 1 || p.Changes[0].Fields[0].Field != "certificate" || p.Changes[0].Fields[0].To != "" {
		t.Errorf("dropping the certificate should detach it: %+v", p.Changes)
	}
}

func TestDomainCertificateWarnings(t *testing.T) {
	base := `
apiVersion: miabi.io/v1
kind: Application
metadata: { name: web }
spec: { image: nginx }
---
apiVersion: miabi.io/v1
kind: Domain
metadata: { name: shop.example.com }
spec: { tls: { certificate: shop-wildcard } }
---
apiVersion: miabi.io/v1
kind: Domain
metadata: { name: other.example.com }
---` + acmeCert
	route := func(name, spec string) string {
		return "---\napiVersion: miabi.io/v1\nkind: Route\nmetadata: { name: " + name + " }\nspec: { app: web, " + spec + " }\n"
	}
	cases := []struct {
		name, route, want string
	}{
		{"covered", route("r", "hosts: [shop.example.com, api.shop.example.com]"), ""},
		{"two levels deep", route("r", "hosts: [a.b.shop.example.com]"), "does not cover host a.b.shop.example.com"},
		{"spans domains", route("r", "hosts: [api.shop.example.com, other.example.com]"), "different certificates"},
		{"own provider", route("r", "hosts: [a.b.shop.example.com], tls: { provider: internal }"), ""},
		{"tls off", route("r", "hosts: [a.b.shop.example.com], tls: { enabled: false }"), ""},
		{"outside the set", route("r", "hosts: [a.b.shop.example.com, x.elsewhere.io]"), ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			set, err := d.Parse([]byte(base + tc.route))
			if err != nil {
				t.Fatal(err)
			}
			w := strings.Join(d.BuildPlan(set, d.NewResourceSet(), d.PlanOptions{}).Warnings, "\n")
			if (tc.want == "") != (w == "") || (tc.want != "" && !strings.Contains(w, tc.want)) {
				t.Errorf("warnings = %q, want %q", w, tc.want)
			}
		})
	}
}
