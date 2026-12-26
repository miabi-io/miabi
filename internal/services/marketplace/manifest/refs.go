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

package manifest

import (
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Same syntax as the config and secret resolvers, which expand these at deploy time.
var refRe = regexp.MustCompile(`\$\{\{\s*(secrets|env)\.([A-Za-z0-9_.\-]+)\s*\}\}`)

// Mirrors the secret service's name rule, so a chosen name always resolves.
var secretNameRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,62}$`)

func SecretRef(name string) string { return "${{ secrets." + name + " }}" }

func ValidSecretName(name string) bool { return secretNameRe.MatchString(name) }

// maskRefs swaps references for placeholders text/template leaves alone; NUL never occurs in a manifest value.
func maskRefs(s string) (string, []string) {
	var refs []string
	out := refRe.ReplaceAllStringFunc(s, func(m string) string {
		refs = append(refs, m)
		return "\x00ref" + strconv.Itoa(len(refs)-1) + "\x00"
	})
	return out, refs
}

func unmaskRefs(s string, refs []string) string {
	for i, r := range refs {
		s = strings.Replace(s, "\x00ref"+strconv.Itoa(i)+"\x00", r, 1)
	}
	return s
}

func refsOf(s, kind string) []string {
	var out []string
	for _, m := range refRe.FindAllStringSubmatch(s, -1) {
		if m[1] == kind {
			out = append(out, m[2])
		}
	}
	return out
}

// SecretRefs lists the workspace secrets the template names literally, sorted and unique.
func (m *Manifest) SecretRefs() []string {
	seen := map[string]bool{}
	add := func(values map[string]string) {
		for _, v := range values {
			for _, n := range refsOf(v, "secrets") {
				seen[n] = true
			}
		}
	}
	if m.Stack != nil {
		add(m.Stack.Env)
	}
	for _, a := range m.Applications {
		add(a.Env)
	}
	for _, j := range m.Jobs {
		add(j.Env)
	}
	for _, c := range m.Configs {
		add(c.Files)
	}
	out := make([]string, 0, len(seen))
	for n := range seen {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func (m *Manifest) RenderInputs(values map[string]string) map[string]string {
	out := make(map[string]string, len(values))
	for k, v := range values {
		out[k] = v
	}
	for _, in := range m.Inputs {
		if in.Type == InputSecret && out[in.Key] != "" {
			out[in.Key] = SecretRef(out[in.Key])
		}
	}
	return out
}

// SecretNames lists every workspace secret an install would reference: literal ones and secret-input answers.
func (m *Manifest) SecretNames(values map[string]string) []string {
	names := m.SecretRefs()
	for _, in := range m.Inputs {
		if v := values[in.Key]; in.Type == InputSecret && v != "" && !slices.Contains(names, v) {
			names = append(names, v)
		}
	}
	sort.Strings(names)
	return names
}
