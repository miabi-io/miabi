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
package billing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"github.com/jkaninda/logger"
	"github.com/miabi-io/miabi/internal/models"
)

// Outside connectionKeys on purpose: a disconnect must not let the same code enrol again on the next boot.
const SettingEnrolCodeHash = "billing.enrol_code_hash"

// BootEnrolment is the outcome of EnrollAtBoot, for the caller to audit or report.
type BootEnrolment struct {
	Connection *Connection
	Skipped    string
}

func codeHash(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// EnrollAtBoot uses an enrolment code from the environment once; a used code, or an existing connection, is a no-op.
func (s *Service) EnrollAtBoot(ctx context.Context, raw string) (*BootEnrolment, error) {
	if raw == "" {
		return &BootEnrolment{Skipped: "no code"}, nil
	}
	hash := codeHash(raw)
	if st, err := s.settings.Get(SettingEnrolCodeHash); err == nil && st.Value == hash {
		return &BootEnrolment{Skipped: "code already used"}, nil
	}
	cur, err := s.Connection()
	if err != nil {
		return nil, err
	}
	if cur.Connected {
		return &BootEnrolment{Skipped: "already connected to " + cur.ConsoleURL}, s.rememberCode(hash)
	}
	conn, err := s.Enroll(ctx, raw, 0)
	if err != nil {
		return nil, err
	}
	return &BootEnrolment{Connection: conn}, s.rememberCode(hash)
}

func (s *Service) rememberCode(hash string) error {
	return s.settings.BulkUpsert([]models.Setting{{Key: SettingEnrolCodeHash, Value: hash, Type: models.SettingTypeString}})
}

// bootRetryDelays covers a console or DNS that is not reachable yet when a fresh install first boots.
var bootRetryDelays = []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute, 15 * time.Minute, 30 * time.Minute, time.Hour}

// EnrollAtBootWithRetry keeps trying through transient failures; a refusal by the console is final.
func (s *Service) EnrollAtBootWithRetry(ctx context.Context, raw string, done func(*BootEnrolment, error)) {
	for attempt := 0; ; attempt++ {
		res, err := s.EnrollAtBoot(ctx, raw)
		var ce *CodedError
		final := err == nil || !errors.As(err, &ce) || ce.code != "BILLING_CONSOLE_UNREACHABLE" || attempt >= len(bootRetryDelays)
		if final {
			done(res, err)
			return
		}
		logger.Warn("billing: console not reachable for the boot enrolment, retrying", "in", bootRetryDelays[attempt].String(), "error", err)
		select {
		case <-ctx.Done():
			done(nil, ctx.Err())
			return
		case <-time.After(bootRetryDelays[attempt]):
		}
	}
}
