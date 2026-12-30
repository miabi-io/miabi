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
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/moby/moby/client"
)

const runningContainers = `[
 {"Id":"aaaaaaaaaaaaaaaa","Names":["/miabi-postgres"],"NetworkSettings":{"Networks":{"miabi-internal":{}}}},
 {"Id":"bbbbbbbbbbbbbbbb","Names":["/plain"],"NetworkSettings":{"Networks":{"bridge":{}}}},
 {"Id":"cccccccccccccccc","Names":["/mb-app"],"NetworkSettings":{"Networks":{"bridge":{},"mb-ws-1":{}}}}
]`

func leaveSwarm(t *testing.T, leaveStatus int, failRename func(n int) bool) ([]string, error) {
	t.Helper()
	renameBackDelay = 0
	var renames []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/swarm/leave"):
			w.WriteHeader(leaveStatus)
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			_, _ = w.Write([]byte(runningContainers))
		case strings.HasSuffix(r.URL.Path, "/rename"):
			renames = append(renames, r.URL.Query().Get("name"))
			if failRename != nil && failRename(len(renames)) {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()
	cli, err := client.New(client.WithHost("tcp://" + strings.TrimPrefix(srv.URL, "http://")))
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	err = (&engineClient{cli: cli}).SwarmLeave(context.Background(), true)
	return renames, err
}

func TestSwarmLeaveRestoresContainerDNS(t *testing.T) {
	got, err := leaveSwarm(t, http.StatusOK, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"miabi-postgres-aaaaaaaaaaaa", "miabi-postgres", "mb-app-cccccccccccc", "mb-app"}
	if !slices.Equal(got, want) {
		t.Fatalf("renames = %v, want %v", got, want)
	}
}

func TestSwarmLeaveRetriesTheRenameBack(t *testing.T) {
	got, err := leaveSwarm(t, http.StatusOK, func(n int) bool { return n == 2 || n == 3 })
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"miabi-postgres-aaaaaaaaaaaa", "miabi-postgres", "miabi-postgres", "miabi-postgres", "mb-app-cccccccccccc", "mb-app"}
	if !slices.Equal(got, want) {
		t.Fatalf("renames = %v, want %v", got, want)
	}
}

func TestFailedSwarmLeaveTouchesNoContainer(t *testing.T) {
	got, err := leaveSwarm(t, http.StatusServiceUnavailable, nil)
	if err == nil {
		t.Fatal("expected the leave to fail")
	}
	if len(got) != 0 {
		t.Fatalf("renamed %v after a failed leave", got)
	}
}
