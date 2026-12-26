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
	"fmt"
	"regexp"
	"slices"
	"strings"
)

func (m *Manifest) validateSecretInput(in Input) error {
	if in.Type != InputSecret {
		return nil
	}
	switch {
	case in.Generate:
		return fmt.Errorf("input %q: a secret input names an existing secret and cannot be generated", in.Key)
	case in.Pattern != "" || len(in.Options) > 0:
		return fmt.Errorf("input %q: a secret input takes no pattern or options", in.Key)
	case in.Default != "" && !ValidSecretName(in.Default):
		return fmt.Errorf("input %q: default %q is not a valid secret name", in.Key, in.Default)
	}
	return nil
}

func (m *Manifest) validateConditions() error {
	inputs := map[string]Input{}
	for _, in := range m.Inputs {
		inputs[in.Key] = in
	}
	primary, _ := m.PrimaryApp()
	for _, a := range m.Applications {
		if a.When == nil {
			continue
		}
		where := fmt.Sprintf("application %q: when", a.Name)
		if a.Name == primary.Name {
			return fmt.Errorf("%s: the primary application is always installed", where)
		}
		if err := a.When.validate(where, inputs); err != nil {
			return err
		}
	}
	for _, j := range m.Jobs {
		if err := j.When.validate(fmt.Sprintf("job %q: when", j.Name), inputs); err != nil {
			return err
		}
	}
	return nil
}

func (c *Condition) validate(where string, inputs map[string]Input) error {
	if c == nil {
		return nil
	}
	in, ok := inputs[c.Input]
	if !ok {
		return fmt.Errorf("%s: unknown input %q", where, c.Input)
	}
	if c.Equals != "" && len(c.In) > 0 {
		return fmt.Errorf("%s: set equals or in, not both", where)
	}
	values := c.In
	if c.Equals != "" {
		values = []string{c.Equals}
	}
	switch in.Type {
	case InputBool:
		for _, v := range values {
			if v != "true" && v != "false" {
				return fmt.Errorf("%s: input %q is a bool; compare with true or false", where, c.Input)
			}
		}
	case InputSelect:
		if len(values) == 0 {
			return fmt.Errorf("%s: input %q is a select; set equals or in", where, c.Input)
		}
		for _, v := range values {
			if !slices.Contains(in.Options, v) {
				return fmt.Errorf("%s: %q is not an option of input %q", where, v, c.Input)
			}
		}
	case InputPassword, InputSecret:
		return fmt.Errorf("%s: input %q is a %s and cannot drive a condition", where, c.Input, in.Type)
	default:
		if len(values) == 0 {
			return fmt.Errorf("%s: input %q is not a bool; set equals or in", where, c.Input)
		}
	}
	return nil
}

func (m *Manifest) validateRefs() error {
	checkEnv := func(where string, env map[string]string) error {
		for k, v := range env {
			if len(refsOf(v, "env")) > 0 {
				return fmt.Errorf("%s env %s: ${{ env.* }} is only resolved in config files; use the value itself", where, k)
			}
			for _, n := range refsOf(v, "secrets") {
				if !ValidSecretName(n) {
					return fmt.Errorf("%s env %s: %q is not a valid secret name", where, k, n)
				}
			}
		}
		return nil
	}
	if m.Stack != nil {
		if err := checkEnv("stack", m.Stack.Env); err != nil {
			return err
		}
	}
	for _, a := range m.Applications {
		if err := checkEnv(fmt.Sprintf("application %q", a.Name), a.Env); err != nil {
			return err
		}
	}
	for _, j := range m.Jobs {
		if err := checkEnv(fmt.Sprintf("job %q", j.Name), j.Env); err != nil {
			return err
		}
	}

	for _, in := range m.Inputs {
		if in.Type != InputSecret {
			continue
		}
		for _, r := range m.Routes {
			if usesInput(r.Host, in.Key) {
				return fmt.Errorf("route for %q: host cannot come from secret input %q", r.App, in.Key)
			}
		}
	}

	for _, c := range m.Configs {
		var envRefs []string
		for file, content := range c.Files {
			for _, n := range refsOf(content, "secrets") {
				if !ValidSecretName(n) {
					return fmt.Errorf("config %q file %s: %q is not a valid secret name", c.Name, file, n)
				}
			}
			envRefs = append(envRefs, refsOf(content, "env")...)
		}
		for _, a := range m.Applications {
			if !mountsConfig(a, c.Name) {
				continue
			}
			for _, n := range envRefs {
				// MIABI_* variables are injected at deploy, so no template declares them.
				if _, ok := a.Env[n]; ok || strings.HasPrefix(n, "MIABI_") {
					continue
				}
				if m.Stack != nil {
					if _, ok := m.Stack.Env[n]; ok {
						continue
					}
				}
				return fmt.Errorf("config %q references ${{ env.%s }}, which application %q does not define", c.Name, n, a.Name)
			}
		}
	}
	return nil
}

func mountsConfig(a AppSpec, config string) bool {
	return slices.ContainsFunc(a.Mounts, func(mt Mount) bool { return mt.Config == config })
}

func usesInput(s, key string) bool {
	return regexp.MustCompile(`\.inputs\.` + regexp.QuoteMeta(key) + `\b`).MatchString(s)
}
