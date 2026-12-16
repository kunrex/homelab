// Package routing orchestrates persistent configuration and runtime/transport
// snapshots. Runtime remains database-free and transports remain policy-free.
package routing

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/kunrex/homelab/agents/src/persistance"
	"github.com/kunrex/homelab/agents/src/runtime"
	"github.com/kunrex/homelab/agents/src/transports"
)

// ClientSelector serializes database work with a cancellable gate. Only the
// latest refresh invocation may publish; no publish/registry/transport lock is
// held during database I/O.
type ClientSelector struct {
	publishMu      sync.Mutex
	observersAdded func()
	generation     uint64
	gate           chan struct{}
	store          *persistance.DeviceStore
	clients        *runtime.ClientRegistry
	frontends      *transports.ClientManager
	destinations   *runtime.ClientDestinations
}

func NewClientSelector(store *persistance.DeviceStore, clients *runtime.ClientRegistry, frontends *transports.ClientManager, destinations *runtime.ClientDestinations) *ClientSelector {
	return &ClientSelector{gate: make(chan struct{}, 1), store: store, clients: clients, frontends: frontends, destinations: destinations}
}

// Refresh bounds gate waiting and database work together to five seconds (or a
// shorter caller deadline). A superseded attempt never publishes, even on error;
// it still returns its own error, or nil if its work succeeded.
func (s *ClientSelector) Refresh(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	s.publishMu.Lock()
	s.generation++
	generation := s.generation
	s.publishMu.Unlock()

	snapshot, err := s.selectSnapshot(ctx)

	return s.finishRefresh(ctx, generation, snapshot, err)
}

// selectSnapshot releases the database gate before publication and callbacks.
func (s *ClientSelector) selectSnapshot(ctx context.Context) (runtime.DestinationSnapshot, error) {
	select {
	case s.gate <- struct{}{}:
		defer func() { <-s.gate }()
	case <-ctx.Done():
		return runtime.DestinationSnapshot{}, ctx.Err()
	}
	// A ready gate and an already canceled context may both win the select.
	if err := ctx.Err(); err != nil {
		return runtime.DestinationSnapshot{}, err
	}
	ordered, err := s.store.ListClientPriorities(ctx)
	if err != nil {
		return runtime.DestinationSnapshot{}, err
	}
	clients := s.clients.Snapshot()
	connected := s.frontends.ConnectedClientIDs()
	candidates := make([]runtime.DestinationCandidate, 0, len(ordered))
	for _, device := range ordered {
		client, exists := clients[device.DeviceID]
		if !exists {
			continue
		}
		candidates = append(candidates, runtime.DestinationCandidate{ClientID: client.ClientID, Capabilities: device.Capabilities, Available: client.Available, Connected: connected[client.ClientID]})
	}

	return runtime.SelectClientDestinations(candidates), nil
}

// finishRefresh atomically checks invocation order and publishes success or a
// fail-closed pair. In particular, an old query cannot undo a newer wait timeout.
func (s *ClientSelector) finishRefresh(ctx context.Context, generation uint64, snapshot runtime.DestinationSnapshot, err error) error {
	s.publishMu.Lock()
	var added func()
	if err == nil {
		err = ctx.Err()
	}
	if generation == s.generation {
		if err != nil {
			snapshot = runtime.DestinationSnapshot{}
		}
		if err == nil && s.observersAdded != nil {
			previous := make(map[string]bool)
			for _, id := range s.destinations.Current().ObserverClientIDs {
				previous[id] = true
			}
			for _, id := range snapshot.ObserverClientIDs {
				if !previous[id] {
					added = s.observersAdded
					break
				}
			}
		}
		s.destinations.Replace(snapshot)
	}
	s.publishMu.Unlock()
	// Publish may evict a subscription and synchronously re-enter Refresh.
	// Neither publishMu nor the database gate may be held here.
	if added != nil {
		added()
	}

	return err
}

// SetObserversAddedHandler installs the snapshot publication hook. The handler
// runs after a latest successful publication adds observer IDs, outside locks
// and the refresh gate; it should consume the current published destinations.
func (s *ClientSelector) SetObserversAddedHandler(handler func()) {
	s.publishMu.Lock()
	s.observersAdded = handler
	s.publishMu.Unlock()
}

// LifecycleChanged is installed once during setup. Transport calls it only after
// unlocking; lifecycle work is independent of an HTTP stream's context.
func (s *ClientSelector) LifecycleChanged() {
	if err := s.Refresh(context.Background()); err != nil {
		log.Printf("client destinations refresh unavailable")
	}
}
