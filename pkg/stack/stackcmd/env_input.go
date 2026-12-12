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
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/miabi-io/miabi/pkg/stack"
)

// EnvInput is the environment a setup or upgrade brings: files in order, then --env, a later value winning.
type EnvInput struct {
	Files      []string
	Assign     []string
	GatewayEnv []string
	// Allow admits names the control plane reads that this build does not know, such as a newer release's.
	Allow []string
}

func (in EnvInput) Empty() bool {
	return len(in.Files) == 0 && len(in.Assign) == 0 && len(in.GatewayEnv) == 0
}

// Resolve reads the files and assignments; nothing is validated until it meets a manifest.
func (in EnvInput) Resolve() (server, gateway map[string]string, err error) {
	server = map[string]string{}
	for _, f := range in.Files {
		vals, ferr := ReadEnvFile(f)
		if ferr != nil {
			return nil, nil, ferr
		}
		for k, v := range vals {
			server[k] = v
		}
	}
	if err := parseAssignments(in.Assign, server); err != nil {
		return nil, nil, err
	}
	gateway = map[string]string{}
	if err := parseAssignments(in.GatewayEnv, gateway); err != nil {
		return nil, nil, err
	}
	return server, gateway, nil
}

func parseAssignments(list []string, into map[string]string) error {
	for _, a := range list {
		key, value, ok := strings.Cut(a, "=")
		if !ok {
			return fmt.Errorf("%q is not KEY=VALUE", a)
		}
		if key = strings.TrimSpace(key); key == "" {
			return fmt.Errorf("%q has an empty variable name", a)
		}
		into[key] = value
	}
	return nil
}

func ReadEnvFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("env file: %w", err)
	}
	defer func() { _ = f.Close() }()
	vals, err := ParseEnvFile(f)
	if err != nil {
		return nil, fmt.Errorf("env file %s: %w", path, err)
	}
	return vals, nil
}

// ParseEnvFile reads KEY=value lines as a shell would assign them, without ever running the file.
func ParseEnvFile(r io.Reader) (map[string]string, error) {
	out := map[string]string{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, raw, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !ok || key == "" || strings.ContainsAny(key, " \t") {
			return nil, fmt.Errorf("line %d is not KEY=VALUE", n)
		}
		val, err := unquoteEnvValue(raw)
		if err != nil {
			return nil, fmt.Errorf("line %d (%s): %w", n, key, err)
		}
		out[key] = val
	}
	return out, sc.Err()
}

// Handles 'single' (with the '\'' escape), "double" and bare values; nothing is expanded.
func unquoteEnvValue(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	var b strings.Builder
	for len(raw) > 0 {
		switch raw[0] {
		case '\'':
			end := strings.IndexByte(raw[1:], '\'')
			if end < 0 {
				return "", errors.New("unterminated single quote")
			}
			b.WriteString(raw[1 : 1+end])
			raw = raw[2+end:]
		case '"':
			s, rest, err := cutDoubleQuoted(raw)
			if err != nil {
				return "", err
			}
			b.WriteString(s)
			raw = rest
		case '\\':
			if len(raw) < 2 {
				return "", errors.New("trailing backslash")
			}
			b.WriteByte(raw[1])
			raw = raw[2:]
		case ' ', '\t':
			if rest := strings.TrimSpace(raw); rest == "" || strings.HasPrefix(rest, "#") {
				return b.String(), nil
			}
			return "", errors.New("unquoted whitespace in the value; quote it")
		default:
			b.WriteByte(raw[0])
			raw = raw[1:]
		}
	}
	return b.String(), nil
}

func cutDoubleQuoted(raw string) (string, string, error) {
	for i := 1; i < len(raw); i++ {
		switch raw[i] {
		case '\\':
			i++
		case '"':
			s, err := strconv.Unquote(raw[:i+1])
			if err != nil {
				return "", "", fmt.Errorf("double-quoted value: %w", err)
			}
			return s, raw[i+1:], nil
		}
	}
	return "", "", errors.New("unterminated double quote")
}

// Read by install.sh itself; an env file shared with it may carry them, and setup has nothing to do with them.
var installScriptEnv = map[string]bool{
	"MIABI_VERSION": true, "GOMA_VERSION": true, "RUNNER_VERSION": true, "MIABI_CLI_VERSION": true,
	"MIABI_NON_ROOT": true, "MIABI_SKIP_DOCKER_INSTALL": true, "MIABI_FORCE_STACK": true,
	"MIABI_ETC": true, "MIABI_BIN_DIR": true, "MIABI_ADMIN_PASSWORD_FILE": true, "MIABI_INSTALL_ARGS": true,
}

// TakeInstallerEnv moves the keys setup models as flags out of env; a flag already given wins. It returns MIABI_VERSION.
func TakeInstallerEnv(env map[string]string, o *SetupOptions) string {
	str := func(key string, dst *string) {
		if v, ok := env[key]; ok {
			if *dst == "" {
				*dst = strings.TrimSpace(v)
			}
			delete(env, key)
		}
	}
	flag := func(key string, dst *bool) {
		if v, ok := env[key]; ok {
			if b, err := strconv.ParseBool(strings.TrimSpace(v)); err == nil && b {
				*dst = true
			}
			delete(env, key)
		}
	}
	version := strings.TrimSpace(env["MIABI_VERSION"])
	str("MIABI_DOMAIN", &o.Domain)
	str("MIABI_ADMIN_EMAIL", &o.AdminEmail)
	str("MIABI_ACME_EMAIL", &o.ACMEEmail)
	str("MIABI_CONTROL_URL", &o.ControlURL)
	str("MIABI_REGISTRY_HOST", &o.RegistryHost)
	str("MIABI_SUBNET", &o.Subnet)
	str("MIABI_INTERNAL_SUBNET", &o.InternalSubnet)
	str("MIABI_ADMIN_PASSWORD", &o.AdminPassword)
	str("MIABI_LICENSE", &o.License)
	str("MIABI_REGISTRY_STORAGE", &o.RegistryStorage)
	str("MIABI_REGISTRY_PLATFORM_TOKEN", &o.RegistryPlatformToken)
	flag("MIABI_REGISTRY_ENABLED", &o.Registry)
	flag("MIABI_NO_HOST_PROC", &o.NoHostProc)
	flag("MIABI_NETWORK_IPV6", &o.IPv6)
	for k := range env {
		if installScriptEnv[k] {
			delete(env, k)
		}
	}
	return version
}

// applyEnv validates every name before writing any, so a typo leaves the manifest untouched.
func applyEnv(m *stack.Manifest, server, gateway map[string]string, allow []string) error {
	var errs []error
	for _, k := range sortedNames(server) {
		if err := stack.CheckServerEnvKey(k, allow); err != nil {
			errs = append(errs, err)
		}
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	if len(server) > 0 && m.Env == nil {
		m.Env = map[string]string{}
	}
	for k, v := range server {
		m.Env[k] = v
	}
	if len(gateway) > 0 && m.Gateway.Env == nil {
		m.Gateway.Env = map[string]string{}
	}
	for k, v := range gateway {
		m.Gateway.Env[k] = v
	}
	return nil
}

func sortedNames(env map[string]string) []string {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// MaskEnv is how an env value is printed: a credential shows only that it is set.
func MaskEnv(key, value string) string {
	if value != "" && stack.SecretEnv(key) {
		return "********"
	}
	return value
}

// TakeUpgradeEnv drops what only a fresh install uses, returning the license and the names it ignored.
func TakeUpgradeEnv(env map[string]string) (license string, ignored []string) {
	before := sortedNames(env)
	var o SetupOptions
	TakeInstallerEnv(env, &o)
	for _, k := range before {
		if _, kept := env[k]; !kept && k != "MIABI_LICENSE" && !installScriptEnv[k] {
			ignored = append(ignored, k)
		}
	}
	return o.License, ignored
}
