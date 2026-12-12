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

package registryserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// image is a manifest made of blobs; tags point at images by name.
type image map[string]int64

// nsRegistry serves ws_7 with images shared across repositories, as base layers are in practice.
func nsRegistry(t *testing.T, repos map[string]map[string]string, images map[string]image) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/v2/")
		if path == "_catalog" {
			names := []string{}
			for repo := range repos {
				names = append(names, "ws_7/"+repo)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"repositories": names})
			return
		}
		for repo, tags := range repos {
			base := "ws_7/" + repo + "/"
			if !strings.HasPrefix(path, base) {
				continue
			}
			rest := strings.TrimPrefix(path, base)
			if rest == "tags/list" {
				list := []string{}
				for tag := range tags {
					list = append(list, tag)
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"tags": list})
				return
			}
			ref := strings.TrimPrefix(rest, "manifests/")
			name := tags[ref]
			if name == "" {
				name = strings.TrimPrefix(ref, "sha256:")
			}
			img, ok := images[name]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			layers := []map[string]any{}
			for d, sz := range img {
				layers = append(layers, map[string]any{"digest": d, "size": sz})
			}
			w.Header().Set("Docker-Content-Digest", "sha256:"+name)
			_ = json.NewEncoder(w).Encode(map[string]any{"layers": layers})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func usageSvc(t *testing.T) *Service {
	t.Helper()
	srv := nsRegistry(t,
		map[string]map[string]string{
			"web": {"latest": "web2", "v2": "web2", "v1": "web1"},
			"api": {"v1": "api1"},
		},
		map[string]image{
			"web1": {"base": 1000, "web-v1": 200},
			"web2": {"base": 1000, "web-v2": 300},
			"api1": {"base": 1000, "api": 50},
		})
	return &Service{reg: NewClient(srv.URL, nil), usage: newUsageCache()}
}

func TestUsageDedupesAcrossRepositories(t *testing.T) {
	u, err := usageSvc(t).Usage(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if u.TotalBytes != 1000+200+300+50 {
		t.Fatalf("total = %d; the shared base layer counts once", u.TotalBytes)
	}
	byName := map[string]RepoUsage{}
	for _, r := range u.Repositories {
		byName[r.Name] = r
	}
	web, api := byName["web"], byName["api"]
	if web.Bytes != 1500 || web.ExclusiveBytes != 500 || web.Tags != 3 {
		t.Errorf("web = %+v; base is shared with api, so it is not web's alone", web)
	}
	if api.Bytes != 1050 || api.ExclusiveBytes != 50 {
		t.Errorf("api = %+v", api)
	}
	if u.Repositories[0].Name != "web" {
		t.Errorf("largest first, got %s", u.Repositories[0].Name)
	}
}

func TestFreedBytesCountsOnlyWhatNothingElseUses(t *testing.T) {
	svc := usageSvc(t)
	idx, err := svc.rebuildIndex(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if got := idx.freedBy("web", map[string]bool{"sha256:web1": true}); got != 200 {
		t.Errorf("freed = %d; base stays for web2 and api1", got)
	}
	if got := idx.freedBy("web", map[string]bool{"sha256:web1": true, "sha256:web2": true}); got != 500 {
		t.Errorf("freed = %d; base stays for api1", got)
	}
}

func TestQuotaReadsTheIndex(t *testing.T) {
	svc := usageSvc(t)
	now := time.Now()
	svc.usage.nowFn = func() time.Time { return now }
	svc.usage.quotaMB, svc.usage.quotaAt = 1, now
	svc.usage.index[7] = &usageIndex{
		tags:  map[string]map[string]string{"web": {"v1": "sha256:big"}},
		blobs: map[string]map[string]int64{"sha256:big": {"layer": 2 << 20}},
		at:    now,
	}
	want := "registry storage quota exceeded (2.0 MB of 1.0 MB, platform quota): delete tags or run retention"
	if got := svc.PushRefusal(7); got != want {
		t.Fatalf("2 MiB against a 1 MiB quota: refusal = %q, want %q", got, want)
	}
	svc.markDirty(7)
	svc.usage.refresh[7] = true
	if svc.PushRefusal(7) == "" {
		t.Fatal("a push in progress must not switch the quota off")
	}
	svc.usage.index[7].at = now.Add(-usageTTL)
	if got := svc.PushRefusal(7); got != "" {
		t.Fatalf("an expired index fails open, so a push never waits on a walk; got %q", got)
	}
}

func TestWorkspaceQuotaResolution(t *testing.T) {
	now := time.Now()
	idx := func() *usageIndex {
		return &usageIndex{
			tags:  map[string]map[string]string{"web": {"v1": "sha256:big"}},
			blobs: map[string]map[string]int64{"sha256:big": {"layer": 2 << 20}},
			at:    now,
		}
	}
	type resolved struct {
		mb           int
		source, plan string
		ok           bool
	}
	cases := []struct {
		name       string
		platformMB int
		resolver   *resolved
		wantMB     int
		wantSource string
		refusal    string
	}{
		{"no quota anywhere", 0, nil, -1, "platform", ""},
		{"platform quota", 1, nil, 1, "platform", "registry storage quota exceeded (2.0 MB of 1.0 MB, platform quota): delete tags or run retention"},
		{"plan inherits the platform", 1, &resolved{ok: false}, 1, "platform", "registry storage quota exceeded (2.0 MB of 1.0 MB, platform quota): delete tags or run retention"},
		{"plan raises it", 1, &resolved{10, "plan", "Pro", true}, 10, "plan", ""},
		{"plan lowers it", 100, &resolved{1, "plan", "Free", true}, 1, "plan", "registry storage quota exceeded (2.0 MB of 1.0 MB, plan Free): delete tags or run retention"},
		{"plan unlimited over a platform quota", 1, &resolved{-1, "plan", "Unlimited", true}, -1, "plan", ""},
		{"plan without pushes", 0, &resolved{0, "plan", "Free", true}, 0, "plan", "registry pushes are not included in plan Free"},
		{"override without pushes", 0, &resolved{0, "override", "Pro", true}, 0, "override", "registry pushes are disabled for this workspace"},
		{"override lowers it", 100, &resolved{1, "override", "Pro", true}, 1, "override", "registry storage quota exceeded (2.0 MB of 1.0 MB, workspace quota): delete tags or run retention"},
	}
	for _, c := range cases {
		svc := usageSvc(t)
		svc.usage.nowFn = func() time.Time { return now }
		svc.usage.quotaMB, svc.usage.quotaAt = c.platformMB, now
		svc.usage.index[7] = idx()
		if c.resolver != nil {
			r := *c.resolver
			svc.SetQuotaResolver(func(uint) (int, string, string, bool) { return r.mb, r.source, r.plan, r.ok })
		}
		q := svc.WorkspaceQuota(7)
		if q.MB != c.wantMB || q.Source != c.wantSource {
			t.Errorf("%s: quota = %+v, want %d from %s", c.name, q, c.wantMB, c.wantSource)
		}
		if got := svc.PushRefusal(7); got != c.refusal {
			t.Errorf("%s: refusal = %q, want %q", c.name, got, c.refusal)
		}
		u := &Usage{}
		q.ApplyTo(u)
		if u.PushDisabled != (c.wantMB == 0) || (c.wantMB > 0) != (u.QuotaBytes > 0) {
			t.Errorf("%s: usage quota = %+v", c.name, u)
		}
	}
}

func TestForgetQuotasRereadsTheResolver(t *testing.T) {
	svc := usageSvc(t)
	mb := 5
	svc.SetQuotaResolver(func(uint) (int, string, string, bool) { return mb, "plan", "Pro", true })
	if q := svc.WorkspaceQuota(7); q.MB != 5 {
		t.Fatalf("quota = %d", q.MB)
	}
	mb = 9
	if q := svc.WorkspaceQuota(7); q.MB != 5 {
		t.Fatalf("cached quota = %d, want 5 until it expires", q.MB)
	}
	svc.ForgetQuotas()
	if q := svc.WorkspaceQuota(7); q.MB != 9 {
		t.Fatalf("quota after ForgetQuotas = %d, want 9", q.MB)
	}
}

func TestIndexState(t *testing.T) {
	built := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name                string
		changed, now        time.Time
		wantStale, wantWalk bool
	}{
		{"fresh", time.Time{}, built.Add(time.Minute), false, false},
		{"pushed inside the debounce", built.Add(time.Second), built.Add(2 * time.Second), true, false},
		{"pushed, debounce over", built.Add(time.Second), built.Add(usageDebounce), true, true},
		{"expired", time.Time{}, built.Add(usageTTL), true, true},
	}
	for _, c := range cases {
		stale, walk := indexState(built, c.changed, c.now)
		if stale != c.wantStale || walk != c.wantWalk {
			t.Errorf("%s: stale %v walk %v, want %v %v", c.name, stale, walk, c.wantStale, c.wantWalk)
		}
	}
}

func TestDeleteDryRunReportsFreedBytes(t *testing.T) {
	svc := usageSvc(t)
	res, err := svc.DeleteTags(context.Background(), 7, "web", []string{"v1"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if res.FreedBytes != 200 {
		t.Fatalf("freed = %d, want 200", res.FreedBytes)
	}
}
