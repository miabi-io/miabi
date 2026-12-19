// Copyright (c) 2026 Jonas Kaninda. All rights reserved.
//
// This file is part of Miabi Enterprise Edition.
//
// This file is licensed under the Miabi Enterprise License, not the GNU Affero
// General Public License. You may use it only with a valid Miabi Enterprise
// subscription and under the terms in internal/enterprise/LICENSE.md.
//
// SPDX-License-Identifier: LicenseRef-Miabi-Enterprise

package enterprise

import (
	"encoding/json"
	"time"

	"github.com/miabi-io/miabi/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// NodeAllowanceGrace is how long an install may run over its node allowance before licensed features go read-only.
const NodeAllowanceGrace = 30 * 24 * time.Hour

// Kept in settings, not memory, so a restart does not reset the grace period.
const settingNodeUsage = "license.node_usage"

// DegradedNodeAllowance is the degraded_reason when licensed features are read-only for being over the allowance.
const DegradedNodeAllowance = "node_allowance"

type NodeUsage struct {
	Count     int        `json:"count"`
	OverSince *time.Time `json:"over_since,omitempty"`
}

// NodeAllowance is -1 (unlimited) when the licence carries none, which is every licence issued before tiers had one.
func (e Entitlements) NodeAllowance() int {
	if v, ok := e.Limits[LimitNodeAllowance]; ok {
		return v
	}
	return -1
}

func (u NodeUsage) Over(allowance int) bool { return allowance >= 0 && u.Count > allowance }

func (u NodeUsage) ReadOnlyFrom() *time.Time {
	if u.OverSince == nil {
		return nil
	}
	t := u.OverSince.Add(NodeAllowanceGrace)
	return &t
}

func (u NodeUsage) Locked(allowance int, now time.Time) bool {
	from := u.ReadOnlyFrom()
	return u.Over(allowance) && from != nil && !now.Before(*from)
}

func LoadNodeUsage(db *gorm.DB) NodeUsage {
	var u NodeUsage
	if db == nil {
		return u
	}
	var raw []string
	db.Model(&models.Setting{}).Where("key = ?", settingNodeUsage).Limit(1).Pluck("value", &raw)
	if len(raw) > 0 {
		_ = json.Unmarshal([]byte(raw[0]), &u)
	}
	return u
}

// RecordNodeUsage keeps the first time the count went over, and clears it once back within the allowance.
func RecordNodeUsage(db *gorm.DB, count, allowance int, now time.Time) (NodeUsage, error) {
	prev := LoadNodeUsage(db)
	next := NodeUsage{Count: count}
	if next.Over(allowance) {
		next.OverSince = prev.OverSince
		if next.OverSince == nil {
			t := now.UTC()
			next.OverSince = &t
		}
	}
	if prev.Count == next.Count && sameTime(prev.OverSince, next.OverSince) {
		return next, nil
	}
	b, err := json.Marshal(next)
	if err != nil {
		return next, err
	}
	row := models.Setting{Key: settingNodeUsage, Value: string(b), Type: models.SettingTypeJSON}
	return next, db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value", "updated_at"}),
	}).Create(&row).Error
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}
