package routing

import (
	"bufio"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kunrex/homelab/agents/src/models"
	"github.com/kunrex/homelab/agents/src/runtime"
	"github.com/kunrex/homelab/agents/src/transports"
)

func TestObserverPublicationNotifications(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		old, next               runtime.DestinationSnapshot
		stale, canceled, failed bool
		want                    int
	}{
		{name: "first observer", next: runtime.DestinationSnapshot{ObserverClientIDs: []string{"a"}}, want: 1},
		{name: "addition", old: runtime.DestinationSnapshot{ObserverClientIDs: []string{"a"}}, next: runtime.DestinationSnapshot{ObserverClientIDs: []string{"b", "a"}}, want: 1},
		{name: "unchanged", old: runtime.DestinationSnapshot{ObserverClientIDs: []string{"a"}}, next: runtime.DestinationSnapshot{ObserverClientIDs: []string{"a"}}},
		{name: "reordered and role changed", old: runtime.DestinationSnapshot{ObserverClientIDs: []string{"a", "b"}}, next: runtime.DestinationSnapshot{NotificationClientID: "b", ActionClientID: "a", ObserverClientIDs: []string{"b", "a"}}},
		{name: "removal", old: runtime.DestinationSnapshot{ObserverClientIDs: []string{"a", "b"}}, next: runtime.DestinationSnapshot{ObserverClientIDs: []string{"b"}}},
		{name: "stale success", stale: true, next: runtime.DestinationSnapshot{ObserverClientIDs: []string{"a"}}},
		{name: "stale failure", stale: true, failed: true, old: runtime.DestinationSnapshot{ObserverClientIDs: []string{"a"}}},
		{name: "failure", failed: true, old: runtime.DestinationSnapshot{ObserverClientIDs: []string{"a"}}, next: runtime.DestinationSnapshot{ObserverClientIDs: []string{"b"}}},
		{name: "expired success", canceled: true, next: runtime.DestinationSnapshot{ObserverClientIDs: []string{"a"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			destinations := &runtime.ClientDestinations{}
			destinations.Replace(tc.old)
			selector := NewClientSelector(nil, nil, nil, destinations)
			selector.generation = 2
			calls := 0
			selector.SetObserversAddedHandler(func() {
				calls++
				if got := destinations.Current(); !reflect.DeepEqual(got, tc.next) {
					t.Errorf("callback saw %+v; want %+v", got, tc.next)
				}
			})
			generation := uint64(2)
			if tc.stale {
				generation = 1
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.canceled {
				cancel()
			}
			var queryErr error
			if tc.failed {
				queryErr = errors.New("query failed")
			}
			_ = selector.finishRefresh(ctx, generation, tc.next, queryErr)
			if calls != tc.want {
				t.Fatalf("callbacks = %d; want %d", calls, tc.want)
			}
			want := tc.next
			if tc.stale {
				want = tc.old
			} else if tc.failed || tc.canceled {
				want = runtime.DestinationSnapshot{}
			}
			if got := destinations.Current(); !reflect.DeepEqual(got, want) {
				t.Fatalf("publication = %+v; want %+v", got, want)
			}
		})
	}
}

func TestObserverPublicationCallbackCanReenter(t *testing.T) {
	destinations := &runtime.ClientDestinations{}
	selector := NewClientSelector(nil, nil, nil, destinations)
	selector.generation = 1
	selector.SetObserversAddedHandler(func() {
		select {
		case selector.gate <- struct{}{}:
			<-selector.gate
		default:
			t.Error("callback holds database gate")
		}
		if len(destinations.Current().ObserverClientIDs) != 1 {
			t.Error("callback preceded publication")
		}
		// Also exercise the synchronized setter and refresh generation mutex.
		selector.SetObserversAddedHandler(nil)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := selector.Refresh(ctx); !errors.Is(err, context.Canceled) {
			t.Errorf("reentrant Refresh = %v", err)
		}
	})
	done := make(chan error, 1)
	go func() {
		done <- selector.finishRefresh(context.Background(), 1, runtime.DestinationSnapshot{ObserverClientIDs: []string{"history"}}, nil)
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("observer callback deadlocked")
	}
}

func TestObserverPublicationSupersededInitialSnapshot(t *testing.T) {
	for _, revoked := range []bool{false, true} {
		t.Run(map[bool]string{false: "newest supplies inventory", true: "no stale auth capability fallback"}[revoked], func(t *testing.T) {
			frontends := transports.NewClientManager()
			defer frontends.Close()
			destinations := &runtime.ClientDestinations{}
			selector := NewClientSelector(nil, nil, frontends, destinations)
			views := NewSessionViews(runtime.NewSessionRegistry(), runtime.NewHostRegistry(), destinations, frontends)
			selector.SetObserversAddedHandler(views.Publish)
			sub, err := frontends.Subscribe("history")
			if err != nil {
				t.Fatal(err)
			}
			defer sub.Close()
			selector.generation = 2 // Availability/admin B has superseded subscribe/grant A.
			stale := runtime.DestinationSnapshot{ObserverClientIDs: []string{"history"}}
			if err := selector.finishRefresh(context.Background(), 1, stale, nil); err != nil {
				t.Fatal(err)
			}
			views.Publish() // Existing controller publish sees the old observer set.
			caps := models.CanShowHistory
			if revoked {
				caps = 0
			}
			latest := runtime.SelectClientDestinations([]runtime.DestinationCandidate{{ClientID: "history", Connected: true, Capabilities: caps}})
			if err := selector.finishRefresh(context.Background(), 2, latest, nil); err != nil {
				t.Fatal(err)
			}
			// Marker bounds the queue, proving no stale inventory was enqueued.
			if err := frontends.Send("history", "marker", nil); err != nil {
				t.Fatal(err)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _ = sub.Serve(r.Context(), w) }))
			defer server.Close()
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			scanner := bufio.NewScanner(res.Body)
			var events []string
			for scanner.Scan() {
				if strings.HasPrefix(scanner.Text(), "event: ") {
					events = append(events, strings.TrimPrefix(scanner.Text(), "event: "))
					if events[len(events)-1] == "marker" {
						break
					}
				}
			}
			want := []string{"connected", "sessions_snapshot", "marker"}
			if revoked {
				want = []string{"connected", "marker"}
			}
			if !reflect.DeepEqual(events, want) {
				t.Fatalf("events = %v; want %v (scan error %v)", events, want, scanner.Err())
			}
		})
	}
}
