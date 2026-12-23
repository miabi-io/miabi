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

package backupsettings

import (
	"context"
	"errors"
	"testing"

	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/storage/blob"
)

func TestCheckEndpointBlocksInternalHosts(t *testing.T) {
	blob.ConfigureGuard(false)
	for _, ep := range []string{"127.0.0.1:9000", "http://localhost:9000", "169.254.169.254", "10.0.0.5:9000", "https://[::1]:9000"} {
		if err := checkEndpoint(context.Background(), ep, false); !errors.Is(err, ErrEndpointBlocked) {
			t.Errorf("endpoint %q: got %v, want ErrEndpointBlocked", ep, err)
		}
	}
	if err := checkEndpoint(context.Background(), "", true); err != nil {
		t.Errorf("AWS default endpoint: %v", err)
	}
	if err := checkEndpoint(context.Background(), "1.2.3.4:9000", false); err != nil {
		t.Errorf("public endpoint: %v", err)
	}
}

func TestCheckEndpointPrivateSwitch(t *testing.T) {
	blob.ConfigureGuard(true)
	defer blob.ConfigureGuard(false)
	if err := checkEndpoint(context.Background(), "192.168.1.20:9000", false); err != nil {
		t.Errorf("LAN MinIO with private targets allowed: %v", err)
	}
	if err := checkEndpoint(context.Background(), "127.0.0.1:9000", false); !errors.Is(err, ErrEndpointBlocked) {
		t.Errorf("loopback must stay blocked: %v", err)
	}
}

func TestEndpointChangedNeedsStoredSecret(t *testing.T) {
	stored := &models.WorkspaceBackupSettings{S3Endpoint: "s3.example.com", S3UseSSL: true, S3SecretKeyEnc: "enc"}
	if !endpointChanged(stored, "attacker.example", true) {
		t.Error("a new host must count as a change")
	}
	if endpointChanged(stored, "https://s3.example.com/", true) {
		t.Error("the same host written differently is not a change")
	}
	if endpointChanged(&models.WorkspaceBackupSettings{S3Endpoint: "s3.example.com"}, "other.example", true) {
		t.Error("with no stored secret there is nothing to leak")
	}
}
