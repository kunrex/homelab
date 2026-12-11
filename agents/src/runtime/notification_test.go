package runtime

import (
	"reflect"
	"testing"
	"time"

	"github.com/kunrex/homelab/agents/src/models"
)

func TestSelectNotificationClient(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	selected := func(id string) NotificationSelection {
		return NotificationSelection{Outcome: NotificationSelected, ClientID: id}
	}
	view := func(id, session string, available bool, expiry time.Time) models.Presence {
		return models.Presence{ClientID: id, ViewingSessionID: session, Available: available, ExpiresAt: expiry}
	}

	tests := []struct {
		name  string
		order []string
		views []models.Presence
		setup func(map[string]models.Client, map[string]models.Presence)
		want  NotificationSelection
	}{
		{name: "preference order", order: []string{"tmux", "notch", "ntfy"}, want: selected("tmux")},
		{name: "reordered preference", order: []string{"ntfy", "tmux"}, want: selected("ntfy")},
		{name: "unavailable falls through", order: []string{"tmux", "notch"}, setup: func(_ map[string]models.Client, p map[string]models.Presence) {
			p["tmux"] = models.Presence{ClientID: "tmux", ExpiresAt: now.Add(time.Minute)}
		}, want: selected("notch")},
		{name: "expired and boundary fall through", order: []string{"tmux", "notch", "ntfy"}, setup: func(_ map[string]models.Client, p map[string]models.Presence) {
			p["tmux"] = view("tmux", "", true, now.Add(-time.Second))
			p["notch"] = view("notch", "", true, now)
		}, want: selected("ntfy")},
		{name: "missing client and presence", order: []string{"unknown", "tmux", "ntfy"}, setup: func(_ map[string]models.Client, p map[string]models.Presence) {
			delete(p, "tmux")
		}, want: selected("ntfy")},
		{name: "history and action flags do not imply notify", order: []string{"web", "ntfy"}, want: selected("ntfy")},
		{name: "notify alone is sufficient", order: []string{"ntfy"}, want: selected("ntfy")},
		{name: "empty order", want: NotificationSelection{Outcome: NotificationUnavailable}},
		{name: "no eligible destination", order: []string{"unknown", "web"}, want: NotificationSelection{Outcome: NotificationUnavailable}},
		{name: "active non-notifying web suppresses", order: []string{"tmux"}, views: []models.Presence{view("web", "session-a", true, now.Add(time.Minute))}, want: NotificationSelection{Outcome: NotificationSuppressed}},
		{name: "focused tmux suppresses despite preference", order: []string{"ntfy", "tmux"}, views: []models.Presence{view("tmux", "session-a", true, now.Add(time.Minute))}, want: NotificationSelection{Outcome: NotificationSuppressed}},
		{name: "focused tmux on other session does not override preference", order: []string{"ntfy", "tmux"}, views: []models.Presence{view("tmux", "session-b", true, now.Add(time.Minute))}, want: selected("ntfy")},
		{name: "suppression without notification order", views: []models.Presence{view("web", "session-a", true, now.Add(time.Minute))}, want: NotificationSelection{Outcome: NotificationSuppressed}},
		{name: "other session does not suppress", order: []string{"tmux"}, views: []models.Presence{view("web", "session-b", true, now.Add(time.Minute))}, want: selected("tmux")},
		{name: "expired views do not suppress", order: []string{"tmux"}, views: []models.Presence{view("web", "session-a", true, now.Add(-time.Second)), view("web", "session-a", true, now)}, want: selected("tmux")},
		{name: "unavailable view does not suppress", order: []string{"tmux"}, views: []models.Presence{view("web", "session-a", false, now.Add(time.Minute))}, want: selected("tmux")},
		{name: "unregistered view does not suppress", order: []string{"tmux"}, views: []models.Presence{view("unknown", "session-a", true, now.Add(time.Minute))}, want: selected("tmux")},
		{name: "one active tab suffices", order: []string{"tmux"}, views: []models.Presence{view("web", "session-b", true, now.Add(time.Minute)), view("web", "session-a", false, now.Add(time.Minute)), view("web", "session-a", true, now.Add(time.Minute))}, want: NotificationSelection{Outcome: NotificationSuppressed}},
		{name: "aggregated viewing field does not suppress", order: []string{"tmux"}, setup: func(_ map[string]models.Client, p map[string]models.Presence) {
			p["web"] = view("web", "session-a", true, now.Add(time.Minute))
		}, want: selected("tmux")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clients := map[string]models.Client{
				"tmux":  {ID: "tmux", Capabilities: models.CanNotify | models.CanGiveAction},
				"notch": {ID: "notch", Capabilities: models.CanNotify | models.CanShowHistory},
				"ntfy":  {ID: "ntfy", Capabilities: models.CanNotify},
				"web":   {ID: "web", Capabilities: models.CanShowHistory | models.CanGiveAction},
			}
			presence := make(map[string]models.Presence)
			for id := range clients {
				presence[id] = view(id, "", true, now.Add(time.Minute))
			}
			if tt.setup != nil {
				tt.setup(clients, presence)
			}
			// Snapshot inputs to ensure selection does not rewrite preference or presence.
			orderBefore := append([]string(nil), tt.order...)
			presenceBefore := make(map[string]models.Presence)
			for id, p := range presence {
				presenceBefore[id] = p
			}
			got := SelectNotificationClient("session-a", tt.order, clients, presence, tt.views, now)
			if got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
			if !reflect.DeepEqual(tt.order, orderBefore) || !reflect.DeepEqual(presence, presenceBefore) {
				t.Fatal("selection mutated preference or presence")
			}
		})
	}
}
