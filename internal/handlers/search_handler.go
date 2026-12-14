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

package handlers

import (
	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/services/search"
)

type SearchHandler struct {
	svc *search.Service
}

func NewSearchHandler(svc *search.Service) *SearchHandler {
	return &SearchHandler{svc: svc}
}

type SearchRequest struct {
	Q     string `query:"q" description:"Search text, at least 2 characters; a kind prefix such as app: narrows to one resource kind"`
	Limit int    `query:"limit" default:"20" description:"Maximum results; values outside 1-50 fall back to 20"`
}

func (h *SearchHandler) Search(c *okapi.Context, req *SearchRequest) error {
	res, err := h.svc.Search(middlewares.WorkspaceID(c), req.Q, req.Limit)
	if err != nil {
		return c.AbortInternalServerError("search failed", err)
	}
	return ok(c, res)
}
