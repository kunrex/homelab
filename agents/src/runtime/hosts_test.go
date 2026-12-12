package runtime

import (
	"sync"
	"testing"

	"github.com/google/uuid"
)

func TestHostRegistryIdentityAndActivity(t *testing.T) {
	registry := NewHostRegistry()
	enrollment := uuid.New()
	first := registry.ReportActivity(enrollment, "laptop", false)
	id, err := uuid.Parse(first.ID)
	if err != nil || id.Version() != 4 || first.Active || first.Name != "laptop" {
		t.Fatalf("unexpected first inactive report: %+v", first)
	}
	for _, active := range []bool{true, false, true, true} {
		host := registry.ReportActivity(enrollment, "laptop", active)
		if host.ID != first.ID || host.Active != active {
			t.Fatalf("activity changed identity or was not retained: %+v", host)
		}
	}
	// There is no clock, TTL, heartbeat, or expiry state in the registry.
	if host := registry.hosts[enrollment]; !host.Active || host.ID != first.ID {
		t.Fatalf("activity was not retained: %+v", host)
	}
	if other := registry.ReportActivity(uuid.New(), "laptop", true); other.ID == first.ID {
		t.Fatal("duplicate names shared an identity")
	}
	if restarted := NewHostRegistry().ReportActivity(enrollment, "laptop", false); restarted.ID == first.ID || restarted.Active {
		t.Fatal("a new registry retained runtime identity or activity")
	}
}

func TestHostRegistryEnsurePreservesActivity(t *testing.T) {
	registry := NewHostRegistry()
	enrollment := uuid.New()
	first := registry.EnsureHost(enrollment, "laptop")
	if first.Active || first.ID == "" {
		t.Fatalf("new host must be inactive: %+v", first)
	}
	for _, active := range []bool{true, false} {
		reported := registry.ReportActivity(enrollment, "laptop", active)
		ensured := registry.EnsureHost(enrollment, "renamed")
		if reported.ID != first.ID || ensured.ID != first.ID || ensured.Active != active || ensured.Name != "renamed" {
			t.Fatal("ensuring host changed identity or activity")
		}
	}
	if other := registry.EnsureHost(uuid.New(), "laptop"); other.ID == first.ID {
		t.Fatal("duplicate name reused host identity")
	}
}

func TestHostRegistryConcurrentReports(t *testing.T) {
	registry := NewHostRegistry()
	enrollment := uuid.New()
	var wg sync.WaitGroup
	ids := make(chan string, 100)
	for i := range 100 {
		wg.Go(func() {
			ensured := registry.EnsureHost(enrollment, "same name")
			host := registry.ReportActivity(enrollment, "same name", i%2 == 0)
			if ensured.ID != host.ID {
				t.Error("ensure and report allocated different IDs")
			}
			ids <- host.ID
			registry.ReportActivity(uuid.New(), "same name", false)
		})
	}
	wg.Wait()
	close(ids)
	var first string
	for id := range ids {
		if first != "" && id != first {
			t.Fatal("concurrent first reports allocated multiple IDs")
		}
		first = id
	}
	if len(registry.hosts) != 101 {
		t.Fatalf("got %d entries, want 101", len(registry.hosts))
	}
}
