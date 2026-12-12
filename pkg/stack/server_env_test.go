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

package stack

import (
	"slices"
	"strings"
	"testing"
)

func TestServerEnvNamesSorted(t *testing.T) {
	if !slices.IsSorted(serverEnvNames) {
		t.Fatal("serverEnvNames must stay sorted: KnownServerEnv binary-searches it")
	}
}

func TestCheckServerEnvKey(t *testing.T) {
	for _, ok := range []string{"MIABI_BILLING_API_ENABLED", "MIABI_PLAN_ENFORCEMENT", "HTTPS_PROXY", "TZ"} {
		if err := CheckServerEnvKey(ok, nil); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	err := CheckServerEnvKey("MIABI_BILING_API_ENABLED", nil)
	if err == nil || !strings.Contains(err.Error(), "did you mean MIABI_BILLING_API_ENABLED") {
		t.Errorf("typo: %v", err)
	}
	if err := CheckServerEnvKey("FOO", nil); err == nil {
		t.Error("a non-Miabi name must be refused")
	}
	if err := CheckServerEnvKey("FOO", []string{"FOO"}); err != nil {
		t.Errorf("allowed: %v", err)
	}
}

func TestSecretEnv(t *testing.T) {
	for name, want := range map[string]bool{
		"MIABI_LICENSE":                true,
		"MIABI_LICENSE_FILE":           false,
		"MIABI_REGISTRY_S3_SECRET_KEY": true,
		"MIABI_REGISTRY_S3_ACCESS_KEY": true,
		"MIABI_SMTP_PASSWORD":          true,
		"MIABI_BILLING_ENROLMENT_CODE": true,
		"MIABI_JOB_API_TOKEN_ENABLED":  false,
		"MIABI_PLAN_ENFORCEMENT":       false,
	} {
		if SecretEnv(name) != want {
			t.Errorf("SecretEnv(%s) = %v", name, !want)
		}
	}
}
