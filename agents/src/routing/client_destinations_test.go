package routing

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/kunrex/homelab/agents/src/runtime"
	"github.com/kunrex/homelab/agents/src/transports"
)

func TestRefreshWaitTimeoutClearsAndSupersedesInFlight(t *testing.T) {
	destinations := &runtime.ClientDestinations{}
	stale := runtime.DestinationSnapshot{NotificationClientID: "old", ActionClientID: "old", ObserverClientIDs: []string{"old-observer"}}
	destinations.Replace(stale)
	selector := NewClientSelector(nil, nil, nil, destinations)
	// Reserve the database gate and generation as an older in-flight query.
	selector.gate <- struct{}{}
	defer func() { <-selector.gate }()
	selector.generation = 1
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := selector.Refresh(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Refresh error = %v; want deadline exceeded", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("gate wait ignored caller deadline: %v", elapsed)
	}
	if got := destinations.Current(); !reflect.DeepEqual(got, runtime.DestinationSnapshot{}) {
		t.Fatalf("timeout did not clear destinations: %+v", got)
	}
	if err := selector.finishRefresh(context.Background(), 1, stale, nil); err != nil {
		t.Fatal(err)
	}
	if got := destinations.Current(); !reflect.DeepEqual(got, runtime.DestinationSnapshot{}) {
		t.Fatalf("old query republished after newer timeout: %+v", got)
	}
}

func TestRefreshCanceledBeforeDatabaseWork(t *testing.T) {
	for _, occupied := range []bool{false, true} {
		destinations := &runtime.ClientDestinations{}
		destinations.Replace(runtime.DestinationSnapshot{NotificationClientID: "old", ActionClientID: "old"})
		selector := NewClientSelector(nil, nil, nil, destinations)
		if occupied {
			selector.gate <- struct{}{}
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		// A nil store ensures an already canceled call never reaches the DB,
		// including when both the gate and context are ready.
		if err := selector.Refresh(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("Refresh error = %v; want canceled", err)
		}
		if got := destinations.Current(); !reflect.DeepEqual(got, runtime.DestinationSnapshot{}) {
			t.Fatalf("cancellation did not clear destinations: %+v", got)
		}
		if occupied {
			<-selector.gate
		}
		if len(selector.gate) != 0 {
			t.Fatal("Refresh leaked gate reservation")
		}
	}
}

func TestFinishRefreshPublicationOrder(t *testing.T) {
	destinations := &runtime.ClientDestinations{}
	selector := NewClientSelector(nil, nil, nil, destinations)
	selector.generation = 2
	latest := runtime.DestinationSnapshot{NotificationClientID: "latest", ActionClientID: "latest", ObserverClientIDs: []string{"latest-observer"}}
	if err := selector.finishRefresh(context.Background(), 2, latest, nil); err != nil {
		t.Fatal(err)
	}
	queryError := errors.New("query failed")
	for _, err := range []error{nil, queryError} {
		if got := selector.finishRefresh(context.Background(), 1, runtime.DestinationSnapshot{NotificationClientID: "obsolete"}, err); !errors.Is(got, err) {
			t.Fatalf("obsolete result error = %v; want %v", got, err)
		}
		if got := destinations.Current(); !reflect.DeepEqual(got, latest) {
			t.Fatalf("obsolete result overwrote newer success: %+v", got)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := selector.finishRefresh(ctx, 2, latest, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("expired success error = %v; want canceled", err)
	}
	if got := destinations.Current(); !reflect.DeepEqual(got, runtime.DestinationSnapshot{}) {
		t.Fatalf("expired success did not fail closed: %+v", got)
	}
	if err := selector.finishRefresh(context.Background(), 2, latest, nil); err != nil {
		t.Fatal(err)
	}
	if err := selector.finishRefresh(context.Background(), 2, latest, queryError); !errors.Is(err, queryError) {
		t.Fatalf("current query error = %v; want %v", err, queryError)
	}
	if got := destinations.Current(); !reflect.DeepEqual(got, runtime.DestinationSnapshot{}) {
		t.Fatalf("query failure did not fail closed: %+v", got)
	}
}

func TestLifecycleCallbacksBoundedWhileRefreshGateOccupied(t *testing.T) {
	for _, operation := range []string{"subscription close", "manager close", "send eviction"} {
		t.Run(operation, func(t *testing.T) {
			manager := transports.NewClientManager()
			defer manager.Close()
			subscription, err := manager.Subscribe("client")
			if err != nil {
				t.Fatal(err)
			}
			destinations := &runtime.ClientDestinations{}
			destinations.Replace(runtime.DestinationSnapshot{NotificationClientID: "client", ActionClientID: "client"})
			selector := NewClientSelector(nil, nil, manager, destinations)
			selector.gate <- struct{}{}
			defer func() { <-selector.gate }()
			defer manager.SetChangeHandler(nil)
			// Use the same Refresh path with a short caller budget, avoiding a
			// five-second default timeout in each transport callback test.
			manager.SetChangeHandler(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
				defer cancel()
				if err := selector.Refresh(ctx); !errors.Is(err, context.DeadlineExceeded) {
					t.Errorf("callback Refresh error = %v; want deadline exceeded", err)
				}
			})
			start := time.Now()
			switch operation {
			case "subscription close":
				subscription.Close()
			case "manager close":
				manager.Close()
			case "send eviction":
				for i := 0; i < 16; i++ {
					if err := manager.Send("client", "update", nil); err != nil {
						t.Fatal(err)
					}
				}
				if err := manager.Send("client", "update", nil); !errors.Is(err, transports.ErrQueueFull) {
					t.Fatalf("Send error = %v; want queue full", err)
				}
			}
			if elapsed := time.Since(start); elapsed > time.Second {
				t.Fatalf("callback blocked beyond caller deadline: %v", elapsed)
			}
			if got := destinations.Current(); !reflect.DeepEqual(got, runtime.DestinationSnapshot{}) {
				t.Fatalf("callback timeout did not clear destinations: %+v", got)
			}
		})
	}
}
