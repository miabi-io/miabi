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

package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jkaninda/okapi"
	"github.com/miabi-io/miabi/internal/drift"
	"github.com/miabi-io/miabi/internal/middlewares"
	"github.com/miabi-io/miabi/internal/models"
	"github.com/miabi-io/miabi/internal/services/audit"
	"github.com/miabi-io/miabi/internal/services/controlmanager"
)

const (
	notifyCooldown = 10 * time.Minute
	maxNoteLen     = 500
	historyLimit   = 15
)

type workspaceNotifier interface {
	NotifyWorkspace(workspaceID uint, minRole models.WorkspaceRole, item models.Notification) error
}

type auditRecorder interface {
	Record(e audit.Entry)
}

type auditHistory interface {
	ListByTarget(actions []string, targetType, targetID string, limit int) ([]models.AuditLog, error)
}

// Without them the page has no notify button and an empty history.
func (h *AdminControlManagerHandler) SetOwnerContact(n workspaceNotifier, a auditRecorder, history auditHistory) {
	h.notifier, h.auditor, h.history = n, a, history
}

type FindingAction struct {
	At     time.Time `json:"at"`
	Action string    `json:"action"` // restore | start | breaker_open | notify
	Actor  string    `json:"actor"`
	Detail string    `json:"detail,omitempty"`
}

var reconcileActions = []string{"restore", "start", "breaker_open", "notify"}

// The audited target the control manager signs its work on: the owning app or database, or a gateway's node.
func auditTarget(f controlmanager.Finding) (string, string, bool) {
	id := strconv.FormatUint(uint64(f.OwnerID), 10)
	switch {
	case f.Kind == "gateway":
		return "node", id, f.OwnerID != 0
	case f.OwnerKind == drift.OwnerApp && f.OwnerID != 0:
		return "application", id, true
	case f.OwnerKind == drift.OwnerDatabase && f.OwnerID != 0:
		return "database", id, true
	}
	return "", "", false
}

func (h *AdminControlManagerHandler) findingHistory(f controlmanager.Finding) []FindingAction {
	out := []FindingAction{}
	target, id, ok := auditTarget(f)
	if h.history == nil || !ok {
		return out
	}
	actions := make([]string, len(reconcileActions))
	for i, a := range reconcileActions {
		actions[i] = target + ".reconcile." + a
	}
	entries, err := h.history.ListByTarget(actions, target, id, historyLimit)
	if err != nil {
		return out
	}
	for _, e := range entries {
		a := FindingAction{At: e.CreatedAt, Action: strings.TrimPrefix(e.Action, target+".reconcile."), Actor: "control manager"}
		if v, ok := e.Metadata["actor"].(string); ok && v != "control-manager" {
			a.Actor = v
		}
		for _, k := range []string{"reason", "error", "note"} {
			if v, ok := e.Metadata[k].(string); ok && v != "" {
				a.Detail = v
				break
			}
		}
		out = append(out, a)
	}
	return out
}

func (h *AdminControlManagerHandler) lastNotified(key string) *time.Time {
	h.notifyMu.Lock()
	defer h.notifyMu.Unlock()
	if at, ok := h.notifiedAt[key]; ok {
		return &at
	}
	return nil
}

type NotifyFindingRequest struct {
	Key  string `path:"key" description:"Finding key from the report, e.g. app:18"`
	Body struct {
		Note string `json:"note" maxLength:"500" description:"Optional message from the platform admin, shown as written"`
	} `json:"body"`
}

type NotifyFindingResponse struct {
	NotifiedAt time.Time `json:"notified_at"`
}

// Tells the workspace's owner and admins in their inbox; the admin is not a member, so this is how they reach them.
func (h *AdminControlManagerHandler) Notify(c *okapi.Context, req *NotifyFindingRequest) error {
	if h.notifier == nil {
		return c.AbortWithError(http.StatusServiceUnavailable, fmt.Errorf("workspace notifications are not available on this control plane"))
	}
	note := strings.TrimSpace(req.Body.Note)
	if len([]rune(note)) > maxNoteLen {
		return c.AbortBadRequest(fmt.Sprintf("the note is limited to %d characters", maxNoteLen))
	}
	d, err := h.svc.Detail(c.Request().Context(), req.Key)
	switch {
	case errors.Is(err, controlmanager.ErrFindingGone):
		return c.AbortNotFound(err.Error())
	case errors.Is(err, controlmanager.ErrNoSweep):
		return c.AbortWithError(http.StatusConflict, err)
	case err != nil:
		return c.AbortInternalServerError("failed to read the finding", err)
	}
	if d.WorkspaceID == 0 {
		return c.AbortBadRequest("this is platform infrastructure, so there is no workspace to notify")
	}

	h.notifyMu.Lock()
	if at, ok := h.notifiedAt[d.Key]; ok && time.Since(at) < notifyCooldown {
		h.notifyMu.Unlock()
		return c.AbortWithError(http.StatusTooManyRequests,
			fmt.Errorf("the workspace was notified about this %s ago; wait before sending again", time.Since(at).Round(time.Minute)))
	}
	if h.notifiedAt == nil {
		h.notifiedAt = map[string]time.Time{}
	}
	now := time.Now()
	h.notifiedAt[d.Key] = now
	h.notifyMu.Unlock()

	if err := h.notifier.NotifyWorkspace(d.WorkspaceID, models.WorkspaceRoleAdmin, ownerNotice(d, note)); err != nil {
		h.notifyMu.Lock()
		delete(h.notifiedAt, d.Key)
		h.notifyMu.Unlock()
		return c.AbortInternalServerError("failed to notify the workspace", err)
	}
	h.recordNotify(c, d.Finding, note)
	return ok(c, NotifyFindingResponse{NotifiedAt: now})
}

func ownerNotice(d controlmanager.FindingDetail, note string) models.Notification {
	n := models.Notification{
		Kind:       models.NotificationKindInfo,
		Category:   models.CategoryRuntime,
		Severity:   models.AlertWarning,
		ActionText: "Open",
	}
	what := d.Name
	switch d.OwnerKind {
	case drift.OwnerApp:
		n.SubjectLink = fmt.Sprintf("/apps/%d", d.OwnerID)
	case drift.OwnerDatabase:
		n.SubjectLink = fmt.Sprintf("/databases/%d", d.OwnerID)
	}
	var body string
	switch {
	case d.Kind == "volume":
		n.Category = models.CategoryStorage
		n.Title = "A data volume is gone: " + what
		body = "The volume holding " + what + "'s data is no longer on its node. Miabi never restores data by itself: choose the backup to restore, then start it again."
	case d.Class == drift.ClassStopped:
		n.Title = what + " was stopped outside Miabi"
		body = what + " was stopped without going through Miabi"
		if d.StoppedAt != "" {
			if t, err := time.Parse(time.RFC3339Nano, d.StoppedAt); err == nil {
				body += " on " + t.UTC().Format("2 Jan 2006 at 15:04 UTC")
			}
		}
		if d.ExitCode != nil {
			body += fmt.Sprintf(" (exit code %d)", *d.ExitCode)
		}
		body += ". Start it again from its page if it should be running."
	case d.Class == drift.ClassStartFailed:
		n.Title = what + " is down: it could not rejoin its network"
		body = what + "'s container went down and could not rejoin its network, so Docker stopped trying to restart it. Its data is not affected. Start it again from its page if Miabi has not brought it back."
	default:
		n.Title = what + " is not running"
		body = what + "'s workload is no longer on its node. Redeploy it from its page if Miabi has not brought it back."
	}
	body += " The platform administrator noticed this while checking the platform."
	if note != "" {
		body += "\n\nMessage from the platform administrator: " + note
	}
	n.Body = body
	return n
}

func (h *AdminControlManagerHandler) recordNotify(c *okapi.Context, f controlmanager.Finding, note string) {
	target, id, ok := auditTarget(f)
	if h.auditor == nil || !ok {
		return
	}
	actor := middlewares.UserID(c)
	name := "a platform admin"
	if u, err := h.users.FindByID(actor); err == nil && u.Username != "" {
		name = u.Username
	}
	meta := map[string]any{"actor": name, "finding": f.Key, "trigger": controlmanager.TriggerManual}
	if note != "" {
		meta["note"] = note
	}
	ws := f.WorkspaceID
	h.auditor.Record(audit.Entry{
		ActorID: &actor, WorkspaceID: &ws, Action: target + ".reconcile.notify",
		TargetType: target, TargetID: id, IP: c.RealIP(), Metadata: meta,
	})
}
