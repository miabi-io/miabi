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

import "testing"

func TestGitURLKey(t *testing.T) {
	same := [][]string{
		{"https://github.com/miabi-io/guestbook", "https://GitHub.com/miabi-io/guestbook.git", "https://github.com:443/miabi-io/guestbook/", " https://github.com/miabi-io/guestbook.git/ "},
		{"git@github.com:miabi-io/guestbook.git", "ssh://git@github.com/miabi-io/guestbook", "ssh://git@github.com:22/miabi-io/guestbook.git"},
		{"https://user:tok@gitea.example.com:3300/a/b", "https://gitea.example.com:3300/a/b.git"},
	}
	for _, group := range same {
		for _, u := range group[1:] {
			if GitURLKey(u) != GitURLKey(group[0]) {
				t.Errorf("GitURLKey(%q) = %q, want %q", u, GitURLKey(u), GitURLKey(group[0]))
			}
		}
	}
	different := [][2]string{
		{"https://github.com/miabi-io/guestbook", "git@github.com:miabi-io/guestbook.git"},
		{"https://github.com/miabi-io/guestbook", "https://github.com/miabi-io/Guestbook"},
		{"https://github.com/miabi-io/guestbook", "https://github.com/miabi-io/guestbook-api"},
		{"https://gitea.example.com/a/b", "https://gitea.example.com:3300/a/b"},
	}
	for _, d := range different {
		if GitURLKey(d[0]) == GitURLKey(d[1]) {
			t.Errorf("GitURLKey(%q) == GitURLKey(%q) = %q", d[0], d[1], GitURLKey(d[0]))
		}
	}
	if GitURLKey("") != "" {
		t.Error("empty URL must have an empty key")
	}
}

func TestGitURLName(t *testing.T) {
	for in, want := range map[string]string{
		"https://github.com/miabi-io/guestbook.git": "miabi-io-guestbook",
		"git@github.com:miabi-io/guestbook.git":     "miabi-io-guestbook",
		"https://gitlab.com/group/sub/project":      "sub-project",
		"https://git.example.com/solo":              "solo",
		"https://git.example.com/":                  "repository",
	} {
		if got := GitURLName(in); got != want {
			t.Errorf("GitURLName(%q) = %q, want %q", in, got, want)
		}
	}
	if got := GitURLDisplayName("https://github.com/miabi-io/guestbook.git"); got != "miabi-io/guestbook" {
		t.Errorf("DisplayName = %q", got)
	}
}

func TestStripGitCredentials(t *testing.T) {
	clean, user, pass := StripGitCredentials("https://bot:ghp_abc@github.com/miabi-io/private.git")
	if clean != "https://github.com/miabi-io/private.git" || user != "bot" || pass != "ghp_abc" {
		t.Errorf("got %q %q %q", clean, user, pass)
	}
	clean, user, pass = StripGitCredentials("git@github.com:miabi-io/private.git")
	if clean != "git@github.com:miabi-io/private.git" || user != "" || pass != "" {
		t.Errorf("ssh form changed: %q %q %q", clean, user, pass)
	}
}
