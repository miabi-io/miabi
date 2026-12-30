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
	"fmt"
	"slices"
	"strings"
)

// serverEnvNames is every MIABI_* variable the control plane reads; a test in internal/config keeps it complete.
var serverEnvNames = []string{
	"MIABI_ACME_DIRECTORY_URL",
	"MIABI_ACME_EMAIL",
	"MIABI_ADMIN_EMAIL",
	"MIABI_ADMIN_PASSWORD",
	"MIABI_ADMIN_UNLOCK",
	"MIABI_ALLOWED_SIGNUP_DOMAINS",
	"MIABI_ALLOW_DOWNGRADE",
	"MIABI_ANALYTICS_ENABLED",
	"MIABI_ANALYTICS_FLUSH_SECONDS",
	"MIABI_ANALYTICS_LIVE_WINDOW_SECONDS",
	"MIABI_ANALYTICS_RETENTION_DAYS",
	"MIABI_ANALYTICS_STREAM",
	"MIABI_API_URL",
	"MIABI_APP_NAME",
	"MIABI_BACKUP_ALLOW_PRIVATE_TARGETS",
	"MIABI_BILLING_API_ENABLED",
	"MIABI_BILLING_CONNECTION_LOCKED",
	"MIABI_BILLING_ENROLMENT_CODE",
	"MIABI_BILLING_HARD_AFTER_DAYS",
	"MIABI_BUILD_TIMEOUT_MINUTES",
	"MIABI_CERT_RENEW_DAYS",
	"MIABI_CONTAINER_GRANTS_ENABLED",
	"MIABI_CONTROL_MANAGER_MODE",
	"MIABI_CONTROL_URL",
	"MIABI_CORS_ORIGINS",
	"MIABI_DATABASE_SIZE_CRON",
	"MIABI_DB_HOST",
	"MIABI_DB_NAME",
	"MIABI_DB_PASSWORD",
	"MIABI_DB_PORT",
	"MIABI_DB_SSL_MODE",
	"MIABI_DB_URL",
	"MIABI_DB_USER",
	"MIABI_DELETION_GRACE_DAYS",
	"MIABI_DEV_MODE",
	"MIABI_DNS_RECONCILE_MINUTES",
	"MIABI_ENCRYPTION_KEY",
	"MIABI_ENV",
	"MIABI_EXTERNAL_BASE_DOMAIN",
	"MIABI_EXTERNAL_BASE_PROVIDER",
	"MIABI_EXTERNAL_REGISTRY_ALLOW_PRIVATE_TARGETS",
	"MIABI_FORCE_NON_ROOT_USER",
	"MIABI_FORWARD_ADVERTISE_HOST",
	"MIABI_FORWARD_BIND_ADDR",
	"MIABI_FORWARD_RELAY_IMAGE",
	"MIABI_FORWARD_TTL_MINUTES",
	"MIABI_GIT_ALLOW_PRIVATE_TARGETS",
	"MIABI_GOMA_NETWORK",
	"MIABI_GOMA_PROVIDER_DIR",
	"MIABI_GPU_ENABLED",
	"MIABI_GPU_INVENTORY_MINUTES",
	"MIABI_GPU_PROBE_IMAGE",
	"MIABI_GPU_SAMPLE_SECONDS",
	"MIABI_HOST_PORT_MAX",
	"MIABI_HOST_PORT_MIN",
	"MIABI_HOST_PROC",
	"MIABI_INTERNAL_NETWORK",
	"MIABI_INVITATION_SIGNUP_ENABLED",
	"MIABI_JOB_API_TOKEN_ENABLED",
	"MIABI_JWT_SECRET",
	"MIABI_KEY_AUTO_ROTATE",
	"MIABI_KEY_ROTATE_MONTHS",
	"MIABI_LICENSE",
	"MIABI_LICENSE_FILE",
	"MIABI_LOGIN_TOKEN_MAX_TTL_HOURS",
	"MIABI_LOGIN_TOKEN_TTL_HOURS",
	"MIABI_LOG_BACKEND",
	"MIABI_LOG_COMPRESSION",
	"MIABI_LOG_DIR",
	"MIABI_LOG_LEVEL",
	"MIABI_LOG_MAX_BYTES",
	"MIABI_LOG_RETENTION_DAYS",
	"MIABI_LOG_TAIL_BYTES",
	"MIABI_MAINTENANCE_MODE",
	"MIABI_MARKETPLACE_ENABLED",
	"MIABI_MARKETPLACE_URL",
	"MIABI_METADATA_GUARD",
	"MIABI_METRICS_ENABLED",
	"MIABI_METRICS_RETENTION_HOURS",
	"MIABI_METRICS_SCRAPE_SECONDS",
	"MIABI_MIGRATION_ENABLED",
	"MIABI_NETWORK_IPV6",
	"MIABI_NETWORK_IPV6_ULA_PREFIX",
	"MIABI_NETWORK_POOL_CIDR",
	"MIABI_NETWORK_SUBNET_PREFIX",
	"MIABI_NODE_GATEWAY_IMAGE",
	"MIABI_NODE_PINNING",
	"MIABI_NODE_STATS_AGENT",
	"MIABI_NVIDIA_RUNTIME",
	"MIABI_OPENAPI_DOCS",
	"MIABI_PASSKEYS_ENABLED",
	"MIABI_PASSKEY_ORIGINS",
	"MIABI_PASSKEY_RP_ID",
	"MIABI_PASSWORD_RESET_ENABLED",
	"MIABI_PLAN_ENFORCEMENT",
	"MIABI_PLATFORM_BACKUP_DATABASE_PATH",
	"MIABI_PLATFORM_BACKUP_ENCRYPT",
	"MIABI_PLATFORM_BACKUP_INCLUDE_IDENTITY",
	"MIABI_PLATFORM_BACKUP_INCLUDE_TENANT_DATA",
	"MIABI_PLATFORM_BACKUP_MAX",
	"MIABI_PLATFORM_BACKUP_PASSPHRASE",
	"MIABI_PLATFORM_BACKUP_PATH",
	"MIABI_PLATFORM_BACKUP_RETENTION_DAYS",
	"MIABI_PLATFORM_BACKUP_S3_ACCESS_KEY",
	"MIABI_PLATFORM_BACKUP_S3_BUCKET",
	"MIABI_PLATFORM_BACKUP_S3_ENDPOINT",
	"MIABI_PLATFORM_BACKUP_S3_FORCE_PATH_STYLE",
	"MIABI_PLATFORM_BACKUP_S3_REGION",
	"MIABI_PLATFORM_BACKUP_S3_SECRET_KEY",
	"MIABI_PLATFORM_BACKUP_S3_USE_SSL",
	"MIABI_PLATFORM_BACKUP_SCHEDULE",
	"MIABI_PLATFORM_BACKUP_VOLUME_PATH",
	"MIABI_PORT",
	"MIABI_PROXY_NETWORK",
	"MIABI_PROXY_SUBNET",
	"MIABI_QUOTA_CPU_OVERCOMMIT",
	"MIABI_REDIS_ADDR",
	"MIABI_REDIS_DB",
	"MIABI_REDIS_PASSWORD",
	"MIABI_REGISTRATION_ENABLED",
	"MIABI_REGISTRY_AUTH_URL",
	"MIABI_REGISTRY_ENABLED",
	"MIABI_REGISTRY_HOST",
	"MIABI_REGISTRY_HTTPS_REDIRECT",
	"MIABI_REGISTRY_IMAGE",
	"MIABI_REGISTRY_PLATFORM_TOKEN",
	"MIABI_REGISTRY_S3_ACCESS_KEY",
	"MIABI_REGISTRY_S3_BUCKET",
	"MIABI_REGISTRY_S3_ENDPOINT",
	"MIABI_REGISTRY_S3_FORCE_PATH_STYLE",
	"MIABI_REGISTRY_S3_REGION",
	"MIABI_REGISTRY_S3_SECRET_KEY",
	"MIABI_REGISTRY_STORAGE",
	"MIABI_REGISTRY_STORAGE_CLASS",
	"MIABI_REQUIRE_EMAIL_VERIFICATION",
	"MIABI_RESTORE_MAX_MB",
	"MIABI_RESTRICTED_UID",
	"MIABI_RUNNER_IMAGE",
	"MIABI_RUNNER_WAIT_TIMEOUT_MINUTES",
	"MIABI_SECURITY_ENFORCEMENT",
	"MIABI_SECURITY_INIT_IMAGE",
	"MIABI_SECURITY_POLICIES",
	"MIABI_SMTP_ENCRYPTION",
	"MIABI_SMTP_FROM",
	"MIABI_SMTP_HOST",
	"MIABI_SMTP_PASSWORD",
	"MIABI_SMTP_PORT",
	"MIABI_SMTP_USERNAME",
	"MIABI_STORAGE_USAGE_ENABLED",
	"MIABI_STORAGE_USAGE_MINUTES",
	"MIABI_TELEMETRY",
	"MIABI_TRUSTED_PROXIES",
	"MIABI_UPDATE_CHECK",
	"MIABI_WEBHOOK_ALLOW_PRIVATE_TARGETS",
	"MIABI_WEB_DIR",
	"MIABI_WEB_URL",
	"MIABI_WORKER_CONCURRENCY",
	"MIABI_WORKER_HEALTH_ENABLED",
	"MIABI_WORKER_MAX_RETRIES",
	"MIABI_WORKSPACE_CREATION",
}

// Read by the control plane or its runtime though not MIABI_-prefixed.
var passthroughEnv = []string{"TZ", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy"}

func KnownServerEnv(name string) bool {
	_, found := slices.BinarySearch(serverEnvNames, name)
	return found || slices.Contains(passthroughEnv, name)
}

// SecretEnv is a name heuristic, so a value is masked whenever it might be a credential.
func SecretEnv(name string) bool {
	n := strings.ToUpper(name)
	if n == "MIABI_LICENSE" {
		return true
	}
	for _, suffix := range []string{"PASSWORD", "SECRET", "_KEY", "TOKEN", "PASSPHRASE", "ENROLMENT_CODE"} {
		if strings.HasSuffix(n, suffix) {
			return true
		}
	}
	return false
}

// CheckServerEnvKey refuses names the control plane would silently ignore; allow lists deliberate extras.
func CheckServerEnvKey(name string, allow []string) error {
	if KnownServerEnv(name) || slices.Contains(allow, name) {
		return nil
	}
	if !strings.HasPrefix(name, "MIABI_") {
		return fmt.Errorf("%s is not a variable Miabi reads; pass --allow-env %s if the control plane needs it anyway", name, name)
	}
	if s := closestServerEnv(name); s != "" {
		return fmt.Errorf("%s is not a variable Miabi reads (did you mean %s?)", name, s)
	}
	return fmt.Errorf("%s is not a variable Miabi reads; pass --allow-env %s if this version of the CLI predates it", name, name)
}

func closestServerEnv(name string) string {
	best, bestD := "", 4
	for _, n := range serverEnvNames {
		if d := editDistance(name, n); d < bestD {
			best, bestD = n, d
		}
	}
	return best
}

func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}
