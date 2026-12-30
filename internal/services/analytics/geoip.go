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
	"encoding/json"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	GeoIPCreditRequired    = "required"
	GeoIPCreditNotRequired = "not_required"
	GeoIPCreditUnknown     = "unknown"
)

type GeoIPDatabase struct {
	Type    string `json:"type"`
	BuiltAt int64  `json:"built_at"`
}

// GeoIPSource reads which database the gateway resolved countries with; gateways before 1.2.8 do not say.
type GeoIPSource struct {
	rdb *redis.Client
	key string
}

func NewGeoIPSource(rdb *redis.Client, stream string) *GeoIPSource {
	return &GeoIPSource{rdb: rdb, key: stream + ":geoip"}
}

func (s *GeoIPSource) Database(ctx context.Context) *GeoIPDatabase {
	if s == nil || s.rdb == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	b, err := s.rdb.Get(ctx, s.key).Bytes()
	if err != nil {
		return nil
	}
	var db GeoIPDatabase
	if json.Unmarshal(b, &db) != nil || db.Type == "" {
		return nil
	}
	return &db
}

// GeoIPCreditFor maps a database's own type name to whether its licence asks for a credit, and which.
func GeoIPCreditFor(databaseType string) (string, *GeoIPCredit) {
	t := strings.ToLower(databaseType)
	lite := strings.Contains(t, "lite")
	switch {
	case strings.HasPrefix(t, "geolite"):
		return GeoIPCreditRequired, &GeoIPCredit{Origin: "GeoLite Data created by MaxMind", URL: "https://www.maxmind.com"}
	case strings.HasPrefix(t, "dbip") && lite:
		return GeoIPCreditRequired, &GeoIPCredit{Origin: "IP Geolocation by DB-IP", URL: "https://db-ip.com"}
	case strings.HasPrefix(t, "ip2") && lite:
		return GeoIPCreditRequired, &GeoIPCredit{Origin: "IP2Location LITE", URL: "https://lite.ip2location.com"}
	case strings.HasPrefix(t, "geoip2"), strings.HasPrefix(t, "dbip"):
		return GeoIPCreditNotRequired, nil
	}
	return GeoIPCreditUnknown, nil
}
