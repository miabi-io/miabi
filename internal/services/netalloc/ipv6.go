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

package netalloc

import (
	"github.com/jkaninda/logger"
	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/pkg/stack"
)

func (s *Service) SetIPv6(enabled bool, ulaPrefix string) {
	s.ipv6Enabled = enabled
	s.ipv6ULAPrefix = ulaPrefix
}

// Set explicitly either way: inheriting the daemon default is how IPv6 ended up latent before.
func (s *Service) applyIPv6(spec *docker.NetworkSpec) {
	enabled := s.ipv6Enabled
	spec.EnableIPv6 = &enabled
	if !enabled || spec.Subnet == "" {
		return
	}
	v6, err := stack.DeriveIPv6(s.ipv6ULAPrefix, spec.Subnet)
	if err != nil {
		// A bad prefix is a configuration mistake, not a reason to stop deploying.
		logger.Warn("could not derive an IPv6 subnet; letting the daemon assign one",
			"network", spec.Name, "ipv4", spec.Subnet, "error", err)
		return
	}
	spec.IPv6Subnet = v6
}
