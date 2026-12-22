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

// Package bundled names provisioned component versions, set by release builds via -ldflags -X.
package bundled

import "strings"

// fallbackGatewayVersion is the Goma Gateway a build without -X provisions.
const fallbackGatewayVersion = "1.2.5"

// A var because -X cannot set a constant.
var gatewayVersion = fallbackGatewayVersion

// An empty -X value falls back rather than producing an image reference with no tag.
func GatewayVersion() string {
	if v := strings.TrimPrefix(strings.TrimSpace(gatewayVersion), "v"); v != "" {
		return v
	}
	return fallbackGatewayVersion
}

// GatewayImage is the Goma Gateway image this build provisions.
func GatewayImage() string { return "jkaninda/goma-gateway:" + GatewayVersion() }

var runnerVersion = ""

// RunnerVersion is empty on a build without -X, so an upgrade leaves the runner enrollment image as it is.
func RunnerVersion() string { return strings.TrimPrefix(strings.TrimSpace(runnerVersion), "v") }

const (
	PostgresVersion = "17-alpine"
	RedisVersion    = "7-alpine"

	PostgresImage = "postgres:" + PostgresVersion
	RedisImage    = "redis:" + RedisVersion
)
