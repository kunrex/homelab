package runtime

import (
	"time"

	"github.com/kunrex/homelab/agents/src/models"
)

type NotificationOutcome string

const (
	NotificationSelected    NotificationOutcome = "selected"
	NotificationSuppressed  NotificationOutcome = "suppressed"
	NotificationUnavailable NotificationOutcome = "unavailable"
)

type NotificationSelection struct {
	Outcome  NotificationOutcome
	ClientID string // Set only when selected.
}

// SelectNotificationClient selects an attempted destination, not confirmed delivery.
// Active views are individual connection reports, separate from client availability.
func SelectNotificationClient(sessionID string, order []string, clients map[string]models.Client, presence map[string]models.Presence, activeViews []models.Presence, now time.Time) NotificationSelection {
	// An active view of this session suppresses an extra notification; it does not select the viewer.
	for _, p := range activeViews {
		_, registered := clients[p.ClientID]
		if registered && p.Available && now.Before(p.ExpiresAt) && p.ViewingSessionID == sessionID {
			return NotificationSelection{Outcome: NotificationSuppressed}
		}
	}

	// Otherwise, select the first eligible client in preference order.
	for _, id := range order {
		c, exists := clients[id]
		p, reported := presence[id]
		if exists && reported && c.Capabilities.Has(models.CanNotify) && p.Available && now.Before(p.ExpiresAt) {
			return NotificationSelection{Outcome: NotificationSelected, ClientID: id}
		}
	}

	return NotificationSelection{Outcome: NotificationUnavailable}
}
