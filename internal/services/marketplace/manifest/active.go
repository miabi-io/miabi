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

import "strings"

// Active drops the applications and jobs whose condition the inputs fail, with everything only those applications use.
func (m *Manifest) Active(inputs map[string]string) *Manifest {
	off := map[string]bool{}
	for _, a := range m.Applications {
		if !a.When.Met(inputs) {
			off[a.Name] = true
		}
	}
	var jobs []JobSpec
	for _, j := range m.Jobs {
		if !off[j.App] && j.When.Met(inputs) {
			jobs = append(jobs, j)
		}
	}
	if len(off) == 0 && len(jobs) == len(m.Jobs) {
		return m
	}
	out := *m
	out.Jobs = jobs
	out.Applications = nil
	for _, a := range m.Applications {
		if !off[a.Name] {
			out.Applications = append(out.Applications, a)
		}
	}

	usedVol, usedCfg := map[string]bool{}, map[string]bool{}
	mountedVol, mountedCfg := map[string]bool{}, map[string]bool{}
	for _, a := range m.Applications {
		for _, mt := range a.Mounts {
			if mt.Volume != "" {
				mountedVol[mt.Volume] = true
				usedVol[mt.Volume] = usedVol[mt.Volume] || !off[a.Name]
			}
			if mt.Config != "" {
				mountedCfg[mt.Config] = true
				usedCfg[mt.Config] = usedCfg[mt.Config] || !off[a.Name]
			}
		}
	}
	out.Volumes = nil
	for _, v := range m.Volumes {
		if usedVol[v.Name] || !mountedVol[v.Name] {
			out.Volumes = append(out.Volumes, v)
		}
	}
	out.Configs = nil
	for _, c := range m.Configs {
		if usedCfg[c.Name] || !mountedCfg[c.Name] {
			out.Configs = append(out.Configs, c)
		}
	}

	out.Databases = nil
	for _, d := range m.Databases {
		token := ".databases." + d.Name + "."
		if m.usesDatabase(token, off, jobs, usedCfg, mountedCfg) {
			out.Databases = append(out.Databases, d)
		}
	}

	out.Routes = nil
	for _, r := range m.Routes {
		if !off[r.App] {
			out.Routes = append(out.Routes, r)
		}
	}
	return &out
}

// usesDatabase keeps a database that nothing references, so only one used solely by disabled apps is dropped.
func (m *Manifest) usesDatabase(token string, off map[string]bool, jobs []JobSpec, usedCfg, mountedCfg map[string]bool) bool {
	referenced, live := false, false
	note := func(values map[string]string, enabled bool) {
		for _, v := range values {
			if strings.Contains(v, token) {
				referenced = true
				live = live || enabled
			}
		}
	}
	if m.Stack != nil {
		note(m.Stack.Env, true)
	}
	for _, a := range m.Applications {
		note(a.Env, !off[a.Name])
	}
	for _, j := range m.Jobs {
		note(j.Env, false)
	}
	for _, j := range jobs {
		note(j.Env, true)
	}
	for _, c := range m.Configs {
		note(c.Files, usedCfg[c.Name] || !mountedCfg[c.Name])
	}
	for _, r := range m.Routes {
		note(map[string]string{"host": r.Host}, !off[r.App])
	}
	return live || !referenced
}
