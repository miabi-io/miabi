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

package docker

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestImageOperationsReportStreamErrors(t *testing.T) {
	const progress = `{"status":"Downloading","progressDetail":{"current":1,"total":2},"id":"abc"}` + "\n"
	cases := []struct {
		name, stream, wantErr string
	}{
		{"success", progress + `{"status":"Status: Downloaded newer image"}` + "\n", ""},
		{"both fields", progress + `{"errorDetail":{"message":"failed to extract layer"},"error":"failed to extract layer"}`, "failed to extract layer"},
		{"errorDetail only", progress + `{"errorDetail":{"message":"failed to extract layer"}}`, "failed to extract layer"},
		{"error only", progress + `{"error":"failed to extract layer"}`, "failed to extract layer"},
		{"truncated stream", progress + `{"status":"Extr`, "unexpected EOF"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Api-Version", "1.51")
				if r.Method == http.MethodPost {
					_, _ = w.Write([]byte(tc.stream))
				}
			}))
			defer srv.Close()
			cl, err := NewRemote(func(ctx context.Context) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "tcp", srv.Listener.Addr().String())
			})
			if err != nil {
				t.Fatalf("NewRemote: %v", err)
			}
			defer func() { _ = cl.Close() }()

			for op, got := range map[string]error{
				"pull":  cl.PullImage(context.Background(), "example.com/app:1", nil),
				"push":  cl.PushImage(context.Background(), "example.com/app:1", nil),
				"build": cl.BuildImage(context.Background(), t.TempDir(), "", "app:1", nil),
			} {
				if tc.wantErr == "" {
					if got != nil {
						t.Errorf("%s: unexpected error %v", op, got)
					}
				} else if got == nil || !strings.Contains(got.Error(), tc.wantErr) {
					t.Errorf("%s: error = %v, want %q", op, got, tc.wantErr)
				}
			}
		})
	}
}

func TestBuildImageStreamsOutputBeforeError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Api-Version", "1.51")
		if r.Method == http.MethodPost {
			_, _ = w.Write([]byte(`{"stream":"Step 1/2 : FROM alpine\n"}{"stream":"\n"}{"errorDetail":{"message":"exit code 1"}}`))
		}
	}))
	defer srv.Close()
	cl, err := NewRemote(func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", srv.Listener.Addr().String())
	})
	if err != nil {
		t.Fatalf("NewRemote: %v", err)
	}
	defer func() { _ = cl.Close() }()

	var lines []string
	err = cl.BuildImage(context.Background(), t.TempDir(), "", "app:1", func(l LogLine) error {
		lines = append(lines, l.Text)
		return nil
	})
	if err == nil || err.Error() != "build failed: exit code 1" {
		t.Errorf("error = %v, want %q", err, "build failed: exit code 1")
	}
	if len(lines) != 1 || lines[0] != "Step 1/2 : FROM alpine" {
		t.Errorf("lines = %q", lines)
	}
}
