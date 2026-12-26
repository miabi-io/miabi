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
	"errors"
	"strconv"
	"time"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/docker"
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/application"
	"github.com/miabi-io/miabi/internal/services/database"
	"github.com/miabi-io/miabi/internal/services/eventbus"
	"github.com/miabi-io/miabi/internal/services/events"
	"github.com/miabi-io/miabi/internal/services/monitoring"
)

// SSE endpoints accept a query-token.
type EventsHandler struct {
	events     *events.Service
	bus        *eventbus.Bus
	apps       *application.Service
	databases  *database.Service
	monitoring *monitoring.Service
}

func NewEventsHandler(ev *events.Service, bus *eventbus.Bus, apps *application.Service, dbs *database.Service, mon *monitoring.Service) *EventsHandler {
	return &EventsHandler{events: ev, bus: bus, apps: apps, databases: dbs, monitoring: mon}
}

type ListEventsRequest struct {
	Limit  int  `query:"limit" default:"50" description:"Events to return, 1 to 200; other values give 50"`
	Before uint `query:"before" description:"Cursor: return events older than this event id"`
}

// List returns an application's events (newest first, cursor via ?before=).
func (h *EventsHandler) List(c *okapi.Context, req *ListEventsRequest) error {
	app, err := h.load(c)
	if err != nil {
		return c.AbortNotFound("application not found")
	}
	list, err := h.events.List(app.ID, req.Limit, req.Before)
	if err != nil {
		return c.AbortInternalServerError("failed to list events", err)
	}
	return ok(c, list)
}

// DatabaseList returns a database instance's events (newest first, cursor via ?before=).
func (h *EventsHandler) DatabaseList(c *okapi.Context, req *ListEventsRequest) error {
	inst, err := h.loadDatabase(c)
	if err != nil {
		return c.AbortNotFound("database instance not found")
	}
	list, err := h.events.ListByDatabase(inst.ID, req.Limit, req.Before)
	if err != nil {
		return c.AbortInternalServerError("failed to list events", err)
	}
	for i := range list {
		list[i].DatabaseName = inst.Name
	}
	return ok(c, list)
}

// DatabaseStream pushes live events for a database instance over SSE.
func (h *EventsHandler) DatabaseStream(c *okapi.Context) error {
	inst, err := h.loadDatabase(c)
	if err != nil {
		return c.AbortNotFound("database instance not found")
	}
	ch, unsubscribe := h.bus.Subscribe(events.DatabaseTopic(inst.ID))
	defer unsubscribe()

	ctx := c.Request().Context()
	for {
		select {
		case <-ctx.Done():
			return nil
		case e, ok := <-ch:
			if !ok {
				return nil
			}
			_ = c.SSESendJSON(e)
		}
	}
}

// Database events name the subject through AppEvent.DatabaseName instead.
type WorkspaceEvent struct {
	models.AppEvent
	AppName        string `json:"app_name"`         // unique slug handle
	AppDisplayName string `json:"app_display_name"` // free-text label
}

type WorkspaceEventsRequest struct {
	Page     int    `query:"page" default:"0" description:"Zero-based page index"`
	Size     int    `query:"size" default:"20" description:"Page size; values outside 1-100 fall back to 20"`
	Order    string `query:"order" default:"desc" description:"Sort by event id: asc, or anything else for desc"`
	Severity string `query:"severity" description:"Only events of this severity (info, warning, error); empty for all"`
}

func (h *EventsHandler) WorkspaceList(c *okapi.Context, req *WorkspaceEventsRequest) error {
	wsID := middlewares.WorkspaceID(c)
	page, size, offset := normalizePageParams(req.Page, req.Size)
	list, total, err := h.events.ListByWorkspace(wsID, req.Order, req.Severity, size, offset)
	if err != nil {
		return c.AbortInternalServerError("failed to list events", err)
	}
	appNames := map[uint]models.Application{}
	if apps, err := h.apps.List(wsID); err == nil {
		for _, a := range apps {
			appNames[a.ID] = a
		}
	}
	dbNames := map[uint]string{}
	if insts, err := h.databases.List(wsID); err == nil {
		for _, d := range insts {
			dbNames[d.ID] = d.Name
		}
	}
	out := make([]WorkspaceEvent, 0, len(list))
	for _, e := range list {
		we := WorkspaceEvent{AppEvent: e}
		switch subject, id := e.Subject(); subject {
		case models.SubjectDatabase:
			we.DatabaseName = dbNames[id]
		default:
			if a, ok := appNames[id]; ok {
				we.AppName, we.AppDisplayName = a.Name, a.DisplayName
			}
		}
		out = append(out, we)
	}
	return paginated(c, out, total, page, size)
}

// Headers flush immediately so EventSource fires onopen; a periodic ":ping" holds idle connections.
func (h *EventsHandler) WorkspaceStream(c *okapi.Context) error {
	wsID := middlewares.WorkspaceID(c)
	ch, unsubscribe := h.bus.Subscribe(events.WorkspaceTopic(wsID))
	defer unsubscribe()

	ctx := c.Request().Context()
	// Empty Event field plus JSON serializer reproduces the wire format the dashboard parses.
	msgs := make(chan okapi.Message)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case e, ok := <-ch:
				if !ok {
					return
				}
				select {
				case msgs <- okapi.Message{Data: e, Serializer: okapi.JSONSerializer{}}:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return c.SSEStreamWithOptions(ctx, msgs, &okapi.StreamOptions{PingInterval: 15 * time.Second})
}

// Stream pushes live events for an application over SSE.
func (h *EventsHandler) Stream(c *okapi.Context) error {
	app, err := h.load(c)
	if err != nil {
		return c.AbortNotFound("application not found")
	}
	ch, unsubscribe := h.bus.Subscribe(events.Topic(app.ID))
	defer unsubscribe()

	ctx := c.Request().Context()
	for {
		select {
		case <-ctx.Done():
			return nil
		case e, ok := <-ch:
			if !ok {
				return nil
			}
			_ = c.SSESendJSON(e)
		}
	}
}

type LogsStreamRequest struct {
	Follow  bool   `query:"follow" default:"true" description:"Keep the stream open for new lines"`
	Tail    string `query:"tail" default:"200" description:"Lines of history to send first: a number or all"`
	Replica uint   `query:"replica" description:"Only this replica's log, by replica id; by default all running replicas are merged"`
}

// LogsStream streams the active container's runtime logs over SSE.
func (h *EventsHandler) LogsStream(c *okapi.Context, req *LogsStreamRequest) error {
	app, err := h.load(c)
	if err != nil {
		return c.AbortNotFound("application not found")
	}
	err = h.monitoring.StreamAppLogs(c.Request().Context(), app.WorkspaceID, app.ID, req.Replica, req.Follow, req.Tail, func(l docker.LogLine) error {
		return c.SSESendJSON(l)
	})
	if errors.Is(err, monitoring.ErrNoActiveContainer) {
		return c.AbortWithError(409, err)
	}
	return err
}

func (h *EventsHandler) loadDatabase(c *okapi.Context) (*models.DatabaseInstance, error) {
	id, err := strconv.Atoi(c.Param("databaseID"))
	if err != nil || id <= 0 {
		return nil, errors.New("invalid database id")
	}
	return h.databases.Get(middlewares.WorkspaceID(c), uint(id))
}

func (h *EventsHandler) load(c *okapi.Context) (*models.Application, error) {
	appID, err := appParamInt(c)
	if err != nil || appID <= 0 {
		return nil, errors.New("invalid app id")
	}
	return h.apps.Get(middlewares.WorkspaceID(c), uint(appID))
}
