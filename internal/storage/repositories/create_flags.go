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
package repositories

import "gorm.io/gorm"

type BoolColumn struct {
	Name  string
	Value *bool
}

func Flag(name string, v *bool) BoolColumn { return BoolColumn{Name: name, Value: v} }

// CreateKeepingFalse inserts row and then writes its false flags, which GORM leaves out of the insert so a column default of true would win.
func CreateKeepingFalse(db *gorm.DB, row any, flags ...BoolColumn) error {
	want := make([]bool, len(flags))
	for i, f := range flags {
		want[i] = *f.Value
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(row).Error; err != nil {
			return err
		}
		falses := map[string]any{}
		for i, f := range flags {
			*f.Value = want[i]
			if !want[i] {
				falses[f.Name] = false
			}
		}
		if len(falses) == 0 {
			return nil
		}
		return tx.Model(row).UpdateColumns(falses).Error
	})
}
