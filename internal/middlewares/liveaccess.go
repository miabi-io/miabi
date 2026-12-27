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

package middlewares

import (
	"context"
	"errors"
	"time"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/session"
	"github.com/miabi-io/miabi/internal/storage/repositories"
)

var ErrAccessRevoked = errors.New("access was revoked while the connection was open")

// LiveAccess re-checks requests that stay open (shells, event and log streams) so a removal ends them.
type LiveAccess struct {
	Users    *repositories.UserRepository
	Sessions *session.Store
	Keys     *repositories.APIKeyRepository
	Every    time.Duration
}

type roleResolver func(workspaceID, userID uint) (models.WorkspaceRole, error)

type liveGrant struct {
	workspaceID, userID, keyID uint
	jti                        string
	rank                       int
}

// still reports whether the grant the request started with holds; a lower rank counts as revoked.
func (l *LiveAccess) still(ctx context.Context, roleOf roleResolver, g liveGrant) error {
	role, err := roleOf(g.workspaceID, g.userID)
	if err != nil || role.Rank() < g.rank {
		return ErrAccessRevoked
	}
	if l.Users != nil {
		if u, err := l.Users.FindByID(g.userID); err != nil || !u.Active {
			return ErrAccessRevoked
		}
	}
	return l.credentialStill(ctx, g)
}

func (l *LiveAccess) stillAdmin(ctx context.Context, g liveGrant) error {
	if u, err := l.Users.FindByID(g.userID); err != nil || !u.Active || !u.IsAdmin() {
		return ErrAccessRevoked
	}
	return l.credentialStill(ctx, g)
}

func (l *LiveAccess) credentialStill(ctx context.Context, g liveGrant) error {
	if g.jti != "" && l.Sessions != nil && l.Sessions.IsRevoked(ctx, g.jti) {
		return ErrAccessRevoked
	}
	if g.keyID != 0 && l.Keys != nil {
		if k, err := l.Keys.FindByID(g.keyID); err != nil || !k.IsValid() {
			return ErrAccessRevoked
		}
	}
	return nil
}

// watch cancels the request's context once the grant lapses; the returned stop ends the watch.
func (l *LiveAccess) watch(c *okapi.Context, roleOf roleResolver, role models.WorkspaceRole) func() {
	g := liveGrant{
		workspaceID: WorkspaceID(c), userID: UserID(c), keyID: APIKeyID(c),
		jti: SessionJTI(c), rank: role.Rank(),
	}
	return l.poll(c, func(ctx context.Context) error { return l.still(ctx, roleOf, g) })
}

// watchAdmin is watch for platform admin routes, which have no workspace role to compare.
func (l *LiveAccess) watchAdmin(c *okapi.Context) func() {
	g := liveGrant{userID: UserID(c), keyID: APIKeyID(c), jti: SessionJTI(c)}
	return l.poll(c, func(ctx context.Context) error { return l.stillAdmin(ctx, g) })
}

func (l *LiveAccess) poll(c *okapi.Context, check func(context.Context) error) func() {
	every := l.Every
	if every <= 0 {
		every = 30 * time.Second
	}
	req := c.Request()
	ctx, cancel := context.WithCancelCause(req.Context())
	// okapi has no request setter; swapping in place reaches every handler that reads c.Request().Context().
	*req = *req.WithContext(ctx)
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-t.C:
				if err := check(ctx); err != nil {
					cancel(err)
					return
				}
			}
		}
	}()
	return func() {
		close(done)
		cancel(nil)
	}
}
