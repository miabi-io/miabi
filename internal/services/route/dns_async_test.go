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

package route

import (
	"context"
	"sync"
	"testing"

	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/storage/repositories"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type blockingAddresser struct {
	mu      sync.Mutex
	calls   []uint
	started chan struct{}
	release chan struct{}
}

func (b *blockingAddresser) ReconcileAppAddresses(_ context.Context, workspaceID, _ uint, hosts []string, _ models.PublicAddress) error {
	b.mu.Lock()
	b.calls = append(b.calls, workspaceID)
	first := len(b.calls) == 1
	b.mu.Unlock()
	if first {
		close(b.started)
		<-b.release
	}
	if hosts != nil {
		panic("a deleted app must lose all its records")
	}
	return nil
}

func TestScheduleAppDNSCoalesces(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	fake := &blockingAddresser{started: make(chan struct{}), release: make(chan struct{})}
	s := &Service{apps: repositories.NewApplicationRepository(db), routes: repositories.NewRouteRepository(db)}
	s.SetDNSAddresser(fake)

	s.scheduleAppDNS(7, 42)
	<-fake.started
	for range 3 {
		s.scheduleAppDNS(7, 42)
	}
	close(fake.release)
	s.waitAppDNS()

	if len(fake.calls) != 2 || fake.calls[0] != 7 || fake.calls[1] != 7 {
		t.Fatalf("requests made during a run must fold into one rerun: %v", fake.calls)
	}
	s.scheduleAppDNS(7, 42)
	s.waitAppDNS()
	if len(fake.calls) != 3 {
		t.Fatalf("a request after the runs finished was dropped: %v", fake.calls)
	}
}
