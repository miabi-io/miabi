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

package analytics

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestGeoIPCreditFor(t *testing.T) {
	cases := []struct{ dbType, need, url string }{
		{"GeoLite2-Country", GeoIPCreditRequired, "https://www.maxmind.com"},
		{"DBIP-Country-Lite", GeoIPCreditRequired, "https://db-ip.com"},
		{"IP2LITE-Country", GeoIPCreditRequired, "https://lite.ip2location.com"},
		{"GeoIP2-Country", GeoIPCreditNotRequired, ""},
		{"DBIP-Country", GeoIPCreditNotRequired, ""},
		{"Acme-Country", GeoIPCreditUnknown, ""},
		{"", GeoIPCreditUnknown, ""},
	}
	for _, c := range cases {
		need, credit := GeoIPCreditFor(c.dbType)
		if need != c.need || (credit == nil) != (c.url == "") || (credit != nil && credit.URL != c.url) {
			t.Errorf("GeoIPCreditFor(%q) = %q, %+v", c.dbType, need, credit)
		}
	}
}

func TestGeoIPSourceDatabase(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	src := NewGeoIPSource(rdb, "goma:analytics")
	ctx := context.Background()

	if db := src.Database(ctx); db != nil {
		t.Errorf("no report: got %+v", db)
	}
	_ = mr.Set("goma:analytics:geoip", "garbage")
	if db := src.Database(ctx); db != nil {
		t.Errorf("garbage report: got %+v", db)
	}
	_ = mr.Set("goma:analytics:geoip", `{"type":"DBIP-Country-Lite","built_at":1764547200}`)
	if db := src.Database(ctx); db == nil || db.Type != "DBIP-Country-Lite" || db.BuiltAt != 1764547200 {
		t.Errorf("got %+v", db)
	}
	var none *GeoIPSource
	if none.Database(ctx) != nil {
		t.Error("a nil source reported a database")
	}
}
