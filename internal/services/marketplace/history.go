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

package marketplace

import (
	"errors"

	"github.com/jkaninda/logger"
	"github.com/miabi-io/miabi/internal/models"
)

const maxEventError = 500

// User mistakes are refused before anything is created, so they are not counted as failed installs or upgrades.
var userErrors = []error{
	ErrTemplateNotFound, ErrMissingInput, ErrInvalidInput, ErrInvalidTemplate, ErrTemplateDeprecated,
	ErrInstallNotFound, ErrAlreadyLatest, ErrUpgradeBlocked, ErrStructuralChange,
}

func isUserError(err error) bool {
	for _, e := range userErrors {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// History is best-effort: a lost event never fails the install it describes.
func (s *Service) logEvent(e models.TemplateInstallEvent) {
	if s.installs == nil {
		return
	}
	if len(e.Error) > maxEventError {
		e.Error = e.Error[:maxEventError]
	}
	if err := s.installs.RecordEvent(&e); err != nil {
		logger.Warn("marketplace: install event not recorded", "template", e.TemplateName, "action", e.Action, "error", err)
	}
}

func (s *Service) recordFailure(workspaceID uint, in InstallInput, err error) {
	version := in.Version
	if version == "" {
		version = s.installable(workspaceID, in.Name)
	}
	m, source, ok := s.resolveManifest(workspaceID, in.Name, version)
	if !ok {
		return
	}
	s.logEvent(models.TemplateInstallEvent{WorkspaceID: workspaceID, TemplateName: m.Metadata.Name, Source: source,
		Version: m.Metadata.Version, Action: models.TemplateInstallFailed, Error: err.Error()})
}

func (s *Service) recordUpgrade(workspaceID, installID uint, res *UpgradeApplyResult, err error) {
	if s.installs == nil || (err != nil && isUserError(err)) {
		return
	}
	rec, ferr := s.installs.FindInWorkspace(workspaceID, installID)
	if ferr != nil {
		return
	}
	e := models.TemplateInstallEvent{InstallID: installID, WorkspaceID: workspaceID, TemplateName: rec.TemplateName,
		Source: rec.Source, Version: rec.Version, Action: models.TemplateUpgraded}
	if res != nil {
		e.FromVersion, e.Version = res.FromVersion, res.ToVersion
	}
	if err != nil {
		e.Action, e.Error = models.TemplateUpgradeFailed, err.Error()
	}
	s.logEvent(e)
}

type UsageCount struct {
	Name     string
	Active   int64
	Installs int64
}

type officialSyncer interface{ SyncsOfficial() bool }

// PublicUsage counts only templates the public catalog knows, so a private marketplace's or a custom import's name never leaves the platform.
func (s *Service) PublicUsage() ([]UsageCount, error) {
	if s.installs == nil {
		return nil, nil
	}
	rows, err := s.installs.UsageBySource([]string{SourceOfficial, SourceCommunity})
	if err != nil {
		return nil, err
	}
	public := map[string]bool{}
	if o, ok := s.remote.(officialSyncer); ok && o.SyncsOfficial() {
		for _, t := range s.remote.Templates() {
			public[t.Name] = true
		}
	}
	out := make([]UsageCount, 0, len(rows))
	for _, r := range rows {
		if _, builtin := GetEntry(r.TemplateName); !builtin && !public[r.TemplateName] {
			continue
		}
		out = append(out, UsageCount{Name: r.TemplateName, Active: r.Active, Installs: r.Installs})
	}
	return out, nil
}
