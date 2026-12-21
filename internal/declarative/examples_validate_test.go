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
	"os"
	"path/filepath"
	"testing"

	d "github.com/miabi-io/miabi/internal/declarative"
	"github.com/miabi-io/miabi/internal/services/pipeline"
)

const examplesDir = "../../examples"

func TestExamplesParse(t *testing.T) {
	if _, err := os.Stat(examplesDir); err != nil {
		t.Skip("examples directory not present; skipping example validation")
	}
	// Project bundle via Parse.
	data, err := os.ReadFile(filepath.Join(examplesDir, "apply", "project.yaml"))
	if err != nil {
		t.Fatalf("read project.yaml: %v", err)
	}
	set, err := d.Parse(data)
	if err != nil {
		t.Fatalf("parse apply/project.yaml: %v", err)
	}
	for _, k := range []d.Kind{d.KindApplication, d.KindDatabase, d.KindVolume, d.KindSecret, d.KindRoute} {
		if len(set.ByKind(k)) == 0 {
			t.Errorf("project.yaml missing a %s", k)
		}
	}

	// Parse also runs cross-reference validation, so each Route must target the included app.
	if dom, derr := os.ReadFile(filepath.Join(examplesDir, "apply", "domain.yaml")); derr != nil {
		t.Fatalf("read domain.yaml: %v", derr)
	} else if domSet, perr := d.Parse(dom); perr != nil {
		t.Fatalf("parse apply/domain.yaml: %v", perr)
	} else {
		for _, k := range []d.Kind{d.KindDomain, d.KindRoute} {
			if len(domSet.ByKind(k)) == 0 {
				t.Errorf("domain.yaml should declare at least one %s", k)
			}
		}
	}

	// App port-exposure bundle.
	if cb, derr := os.ReadFile(filepath.Join(examplesDir, "apply", "certificate.yaml")); derr != nil {
		t.Fatalf("read certificate.yaml: %v", derr)
	} else if certSet, perr := d.Parse(cb); perr != nil {
		t.Fatalf("parse apply/certificate.yaml: %v", perr)
	} else if len(certSet.ByKind(d.KindCertificate)) != 2 {
		t.Error("certificate.yaml should declare an issued and an imported Certificate")
	}

	if pb, derr := os.ReadFile(filepath.Join(examplesDir, "apply", "app-ports.yaml")); derr != nil {
		t.Fatalf("read app-ports.yaml: %v", derr)
	} else if _, perr := d.Parse(pb); perr != nil {
		t.Fatalf("parse apply/app-ports.yaml: %v", perr)
	}

	// The fronted app must carry the proxy's discovery labels and share a stack network with its peer.
	if cl, derr := os.ReadFile(filepath.Join(examplesDir, "apply", "container-labels.yaml")); derr != nil {
		t.Fatalf("read container-labels.yaml: %v", derr)
	} else if clSet, perr := d.Parse([]byte(cl)); perr != nil {
		t.Fatalf("parse apply/container-labels.yaml: %v", perr)
	} else {
		labelled := 0
		for _, a := range clSet.ByKind(d.KindApplication) {
			if a.Application.Stack == "" {
				t.Errorf("application %q should join the stack it is routed on", a.Metadata.Name)
			}
			if len(a.Application.ContainerLabels) > 0 {
				labelled++
			}
		}
		if labelled == 0 {
			t.Error("container-labels.yaml should set containerLabels on the fronted app")
		}
	}

	// spec.registry must name the declared credential so the example can't drift from the schema.
	if pr, derr := os.ReadFile(filepath.Join(examplesDir, "apply", "private-registry.yaml")); derr != nil {
		t.Fatalf("read private-registry.yaml: %v", derr)
	} else if prSet, perr := d.Parse(pr); perr != nil {
		t.Fatalf("parse apply/private-registry.yaml: %v", perr)
	} else {
		regs := prSet.ByKind(d.KindRegistry)
		if len(regs) == 0 {
			t.Fatal("private-registry.yaml should declare a Registry")
		}
		apps := prSet.ByKind(d.KindApplication)
		if len(apps) == 0 || apps[0].Application.Registry != regs[0].Metadata.Name {
			t.Errorf("private-registry.yaml app should reference registry %q", regs[0].Metadata.Name)
		}
	}

	if gs, derr := os.ReadFile(filepath.Join(examplesDir, "apply", "gitsources.yaml")); derr != nil {
		t.Fatalf("read gitsources.yaml: %v", derr)
	} else if gsSet, perr := d.Parse(gs); perr != nil {
		t.Fatalf("parse apply/gitsources.yaml: %v", perr)
	} else if len(gsSet.ByKind(d.KindGitSource)) < 2 {
		t.Error("gitsources.yaml should declare its GitSources")
	}

	// The example must keep demonstrating both projection forms: whole set under a dir and a single pinned key.
	if cb, derr := os.ReadFile(filepath.Join(examplesDir, "apply", "config.yaml")); derr != nil {
		t.Fatalf("read config.yaml: %v", derr)
	} else if cbSet, perr := d.Parse(cb); perr != nil {
		t.Fatalf("parse apply/config.yaml: %v", perr)
	} else {
		if len(cbSet.ByKind(d.KindConfig)) == 0 {
			t.Fatal("config.yaml should declare at least one Config")
		}
		var dirMount, keyMount bool
		for _, a := range cbSet.ByKind(d.KindApplication) {
			for _, mt := range a.Application.Mounts {
				switch {
				case mt.Config == "":
				case mt.Key == "":
					dirMount = true
				default:
					keyMount = true
				}
			}
		}
		if !dirMount || !keyMount {
			t.Errorf("config.yaml should mount a config both as a directory and by key (dir=%v key=%v)", dirMount, keyMount)
		}
	}

	// Job examples: every policy shown, and every schedule/job bound to a declared app.
	for f, kinds := range map[string]d.Kind{"cronjob.yaml": d.KindCronJob, "job.yaml": d.KindJob} {
		b, err := os.ReadFile(filepath.Join(examplesDir, "apply", f))
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		set, err := d.Parse(b)
		if err != nil {
			t.Fatalf("parse apply/%s: %v", f, err)
		}
		if len(set.ByKind(kinds)) == 0 {
			t.Errorf("%s should declare a %s", f, kinds)
		}
		if err := d.CheckReferences(set.References(), d.KnownNames{"applications": appNames(set)}); err != nil {
			t.Errorf("%s: %v", f, err)
		}
		if kinds == d.KindJob {
			policies := map[string]bool{}
			for _, j := range set.ByKind(d.KindJob) {
				policies[j.Job.Policy()] = true
			}
			if len(policies) != 3 {
				t.Errorf("job.yaml should show all three run policies, shows %v", policies)
			}
		}
	}

	// GitOps env folders via ParseFS.
	for _, env := range []string{"dev", "prod"} {
		dir := filepath.Join(examplesDir, "gitops", "envs", env)
		if _, err := d.ParseFS(os.DirFS(dir), "."); err != nil {
			t.Errorf("parse gitops/envs/%s: %v", env, err)
		}
	}

	// GitOps single-app example (mirrors the okapi-example marketplace template).
	if _, err := d.ParseFS(os.DirFS(filepath.Join(examplesDir, "gitops", "okapi-example")), "."); err != nil {
		t.Errorf("parse gitops/okapi-example: %v", err)
	}

	// Pipeline specs.
	for _, f := range []string{"pipeline.yaml", "pipeline-multistage.yaml"} {
		b, err := os.ReadFile(filepath.Join(examplesDir, "pipeline", f))
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		if _, err := pipeline.ParseSpec(b); err != nil {
			t.Errorf("parse pipeline/%s: %v", f, err)
		}
	}
}

func appNames(set *d.ResourceSet) map[string]bool {
	out := map[string]bool{}
	for _, a := range set.ByKind(d.KindApplication) {
		out[a.Metadata.Name] = true
	}
	return out
}
