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

// Package listsort orders an already-fetched list by a client-chosen field from an allow-list.
package listsort

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
)

// Fields maps each sortable field name to the value it sorts by: a string, an integer, a time.Time or a *time.Time.
type Fields[T any] map[string]func(T) any

// UnknownFieldError names the allowed fields, so a client can correct the request without reading docs.
type UnknownFieldError struct {
	Field   string
	Allowed []string
}

func (e *UnknownFieldError) Error() string {
	return fmt.Sprintf("cannot sort by %q; use one of: %s (prefix with - for descending)", e.Field, strings.Join(e.Allowed, ", "))
}

// Parse splits "-name" into ("name", true); an empty spec is ("", false).
func Parse(spec string) (field string, desc bool) {
	spec = strings.TrimSpace(spec)
	if strings.HasPrefix(spec, "-") {
		return spec[1:], true
	}
	return strings.TrimPrefix(spec, "+"), false
}

// Check validates spec against the allowed names without sorting, for lists ordered in SQL.
func Check(spec string, allowed []string) (field string, desc bool, err error) {
	field, desc = Parse(spec)
	if field == "" || slices.Contains(allowed, field) {
		return field, desc, nil
	}
	sorted := slices.Clone(allowed)
	slices.Sort(sorted)
	return "", false, &UnknownFieldError{Field: field, Allowed: sorted}
}

// Apply sorts items in place; an empty spec keeps the order the list arrived in.
func Apply[T any](items []T, spec string, fields Fields[T]) error {
	names := make([]string, 0, len(fields))
	for n := range fields {
		names = append(names, n)
	}
	field, desc, err := Check(spec, names)
	if err != nil || field == "" {
		return err
	}
	key := fields[field]
	sort.SliceStable(items, func(i, j int) bool {
		return Less(key(items[i]), key(items[j]), desc)
	})
	return nil
}

// Less orders empty values last in both directions, so "never deployed" never leads a list.
func Less(a, b any, desc bool) bool {
	ea, eb := empty(a), empty(b)
	if ea || eb {
		return !ea && eb
	}
	c := compare(a, b)
	if desc {
		return c > 0
	}
	return c < 0
}

func empty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case time.Time:
		return x.IsZero()
	case *time.Time:
		return x == nil || x.IsZero()
	}
	return false
}

func compare(a, b any) int {
	switch x := a.(type) {
	case string:
		return Natural(x, b.(string))
	case time.Time:
		return x.Compare(b.(time.Time))
	case *time.Time:
		return x.Compare(*b.(*time.Time))
	}
	fa, fb := number(a), number(b)
	switch {
	case fa < fb:
		return -1
	case fa > fb:
		return 1
	}
	return 0
}

func number(v any) float64 {
	switch x := v.(type) {
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case uint:
		return float64(x)
	case uint64:
		return float64(x)
	case float64:
		return x
	case bool:
		if x {
			return 1
		}
	}
	return 0
}

// Natural compares case-insensitively with digit runs read as numbers, so app-2 comes before app-10.
func Natural(a, b string) int {
	ra, rb := []rune(strings.ToLower(a)), []rune(strings.ToLower(b))
	i, j := 0, 0
	for i < len(ra) && j < len(rb) {
		if unicode.IsDigit(ra[i]) && unicode.IsDigit(rb[j]) {
			si, sj := i, j
			for i < len(ra) && unicode.IsDigit(ra[i]) {
				i++
			}
			for j < len(rb) && unicode.IsDigit(rb[j]) {
				j++
			}
			na := strings.TrimLeft(string(ra[si:i]), "0")
			nb := strings.TrimLeft(string(rb[sj:j]), "0")
			if len(na) != len(nb) {
				return len(na) - len(nb)
			}
			if c := strings.Compare(na, nb); c != 0 {
				return c
			}
			continue
		}
		if ra[i] != rb[j] {
			if ra[i] < rb[j] {
				return -1
			}
			return 1
		}
		i++
		j++
	}
	return (len(ra) - i) - (len(rb) - j)
}
