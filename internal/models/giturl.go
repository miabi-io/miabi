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

package models

import (
	"net/url"
	"regexp"
	"strings"
)

var gitDefaultPorts = map[string]string{"https": "443", "http": "80", "ssh": "22", "git": "9418"}

// scp-like `user@host:path`, which url.Parse cannot read.
var gitSCPRe = regexp.MustCompile(`^(?:[^@/]+@)?([^:/]+):([^/].*)$`)

// GitURLKey keeps https and ssh forms apart: they authenticate differently, so they are different repositories.
func GitURLKey(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	scheme, host, path := splitGitURL(s)
	if host == "" {
		return strings.ToLower(trimGitPath(s))
	}
	return scheme + "://" + host + trimGitPath(path)
}

func splitGitURL(s string) (scheme, host, path string) {
	if !strings.Contains(s, "://") {
		if m := gitSCPRe.FindStringSubmatch(s); m != nil {
			return "ssh", strings.ToLower(m[1]), "/" + m[2]
		}
		return "", "", s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", "", s
	}
	scheme = strings.ToLower(u.Scheme)
	host = strings.ToLower(u.Hostname())
	if p := u.Port(); p != "" && p != gitDefaultPorts[scheme] {
		host += ":" + p
	}
	return scheme, host, u.Path
}

func trimGitPath(p string) string {
	p = strings.TrimRight(p, "/")
	if strings.HasSuffix(strings.ToLower(p), ".git") {
		p = p[:len(p)-4]
	}
	return strings.TrimRight(p, "/")
}

// GitURLName suggests a repository handle, `<owner>-<repo>`; the caller slugifies it and resolves clashes.
func GitURLName(raw string) string {
	_, _, path := splitGitURL(strings.TrimSpace(raw))
	parts := strings.FieldsFunc(trimGitPath(path), func(r rune) bool { return r == '/' })
	switch len(parts) {
	case 0:
		return "repository"
	case 1:
		return parts[0]
	default:
		return parts[len(parts)-2] + "-" + parts[len(parts)-1]
	}
}

// GitURLDisplayName is `owner/repo`, how people refer to a repository.
func GitURLDisplayName(raw string) string {
	_, _, path := splitGitURL(strings.TrimSpace(raw))
	parts := strings.FieldsFunc(trimGitPath(path), func(r rune) bool { return r == '/' })
	switch len(parts) {
	case 0:
		return strings.TrimSpace(raw)
	case 1:
		return parts[0]
	default:
		return parts[len(parts)-2] + "/" + parts[len(parts)-1]
	}
}

// StripGitCredentials splits `https://user:token@host/…` so the token can be stored encrypted instead of in the URL.
func StripGitCredentials(raw string) (clean, user, password string) {
	s := strings.TrimSpace(raw)
	u, err := url.Parse(s)
	if err != nil || u.User == nil || (u.Scheme != "https" && u.Scheme != "http") {
		return s, "", ""
	}
	user = u.User.Username()
	password, _ = u.User.Password()
	u.User = nil
	return u.String(), user, password
}
