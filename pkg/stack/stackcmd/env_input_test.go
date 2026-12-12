// Copyright (c) 2026 Jonas Kaninda.
//
// This file is part of Miabi.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     https://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//
// SPDX-License-Identifier: Apache-2.0

package stackcmd

import (
	"strings"
	"testing"

	"github.com/miabi-io/miabi/pkg/stack"
)

func TestParseEnvFile(t *testing.T) {
	in := `# from the console
MIABI_DOMAIN='miabi.example.com'
export MIABI_ADMIN_PASSWORD='it'\''s long enough'
MIABI_SMTP_FROM="Miabi <no-reply@example.com>"
MIABI_PLAN_ENFORCEMENT=true # trailing comment
EMPTY=
`
	got, err := ParseEnvFile(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"MIABI_DOMAIN":           "miabi.example.com",
		"MIABI_ADMIN_PASSWORD":   "it's long enough",
		"MIABI_SMTP_FROM":        "Miabi <no-reply@example.com>",
		"MIABI_PLAN_ENFORCEMENT": "true",
		"EMPTY":                  "",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	for _, bad := range []string{"NOEQUALS\n", "A='open\n", "A=two words\n", "A=$(rm -rf /) x\n"} {
		if _, err := ParseEnvFile(strings.NewReader(bad)); err == nil {
			t.Errorf("%q: expected an error", bad)
		}
	}
}

func TestParseEnvFileNeverExpands(t *testing.T) {
	got, err := ParseEnvFile(strings.NewReader("A=$(id)\nB=\"$HOME\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got["A"] != "$(id)" || got["B"] != "$HOME" {
		t.Fatalf("expanded: %v", got)
	}
}

func TestTakeInstallerEnvFlagsWin(t *testing.T) {
	env := map[string]string{
		"MIABI_DOMAIN": "from-env.example.com", "MIABI_LICENSE": " tok ", "MIABI_REGISTRY_ENABLED": "true",
		"MIABI_VERSION": "v1.2.3", "MIABI_NON_ROOT": "1", "MIABI_PLAN_ENFORCEMENT": "false",
	}
	o := SetupOptions{Domain: "flag.example.com"}
	if v := TakeInstallerEnv(env, &o); v != "v1.2.3" {
		t.Errorf("version %q", v)
	}
	if o.Domain != "flag.example.com" || o.License != "tok" || !o.Registry {
		t.Errorf("options %+v", o)
	}
	if len(env) != 1 || env["MIABI_PLAN_ENFORCEMENT"] != "false" {
		t.Errorf("left %v, want only the server variable", env)
	}
}

func TestTakeUpgradeEnv(t *testing.T) {
	env := map[string]string{"MIABI_DOMAIN": "x", "MIABI_LICENSE": "tok", "MIABI_VERSION": "1", "MIABI_BILLING_API_ENABLED": "true"}
	lic, ignored := TakeUpgradeEnv(env)
	if lic != "tok" || len(ignored) != 1 || ignored[0] != "MIABI_DOMAIN" {
		t.Errorf("license %q ignored %v", lic, ignored)
	}
	if len(env) != 1 {
		t.Errorf("left %v", env)
	}
}

func TestApplyEnvRefusesUnknownBeforeWriting(t *testing.T) {
	m := stack.Defaults("miabi/miabi:1.0.0")
	err := applyEnv(m, map[string]string{"MIABI_PLAN_ENFORCEMENT": "false", "MIABI_BILING_API_ENABLED": "true"}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "MIABI_BILLING_API_ENABLED") {
		t.Fatalf("err = %v", err)
	}
	if _, ok := m.Env["MIABI_PLAN_ENFORCEMENT"]; ok {
		t.Error("a refused batch must write nothing")
	}
	if err := applyEnv(m, map[string]string{"FOO": "1"}, nil, []string{"FOO"}); err != nil || m.Env["FOO"] != "1" {
		t.Errorf("allowed: %v %v", err, m.Env)
	}
}

func TestMaskEnv(t *testing.T) {
	if MaskEnv("MIABI_LICENSE", "x") != "********" || MaskEnv("MIABI_PLAN_ENFORCEMENT", "true") != "true" {
		t.Error("mask")
	}
}
