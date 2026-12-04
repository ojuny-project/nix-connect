package registry

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/ojuny-project/nix-connect/internal/info"
)

// INVENTORY: registry.1.1
func TestUpsertStoresPayloadAddressAndUTC(t *testing.T) {
	registry := New()
	registry.Upsert(info.Payload{ID: "a", Hostname: "h"}, "10.0.0.1")
	peer, ok := registry.Get("a")
	if !ok {
		t.Fatal("peer was not stored")
	}
	if peer.Payload.ID != "a" || peer.Payload.Hostname != "h" || peer.Address != "10.0.0.1" {
		t.Fatalf("unexpected peer: %+v", peer)
	}
	if peer.LastSeen.IsZero() || peer.LastSeen.Location() != time.UTC {
		t.Fatalf("unexpected last seen: %v", peer.LastSeen)
	}
}

// INVENTORY: registry.1.2
func TestSecondUpsertReplacesThePeer(t *testing.T) {
	registry := New()
	registry.Upsert(info.Payload{ID: "a", Hostname: "h1"}, "10.0.0.1")
	first, _ := registry.Get("a")
	time.Sleep(time.Millisecond)
	registry.Upsert(info.Payload{ID: "a", Hostname: "h2"}, "10.0.0.2")
	second, _ := registry.Get("a")
	if second.Payload.Hostname != "h2" || second.Address != "10.0.0.2" {
		t.Fatalf("peer was not replaced: %+v", second)
	}
	if !second.LastSeen.After(first.LastSeen) {
		t.Fatalf("last seen was not refreshed: %v", second.LastSeen)
	}
}

// INVENTORY: registry.1.3
func TestAddressIsStoredVerbatim(t *testing.T) {
	registry := New()
	registry.Upsert(info.Payload{ID: "a"}, "10.0.0.001")
	peer, _ := registry.Get("a")
	if peer.Address != "10.0.0.001" {
		t.Fatalf("address was normalised to %q", peer.Address)
	}
}

// INVENTORY: registry.1.4
func TestConcurrentUpsertsKeepEveryEntry(t *testing.T) {
	registry := New()
	var wait sync.WaitGroup
	for index := 0; index < 100; index++ {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			registry.Upsert(info.Payload{ID: fmt.Sprintf("peer-%d", index)}, "10.0.0.1")
		}(index)
	}
	wait.Wait()
	if registry.Count() != 100 {
		t.Fatalf("unexpected count %d", registry.Count())
	}
}

// INVENTORY: registry.2.2
func TestGetUnknownFingerprint(t *testing.T) {
	registry := New()
	registry.Upsert(info.Payload{ID: "a"}, "10.0.0.1")
	peer, ok := registry.Get("b")
	if ok || peer.Address != "" || peer.Payload.ID != "" {
		t.Fatalf("unknown peer was returned: %+v", peer)
	}
}

// INVENTORY: registry.2.3
func TestGetOnEmptyRegistry(t *testing.T) {
	if peer, ok := New().Get("x"); ok || peer.Payload.ID != "" {
		t.Fatalf("empty registry returned a peer: %+v", peer)
	}
}

// INVENTORY: registry.3.2
func TestListTiebreakByFingerprint(t *testing.T) {
	registry := New()
	registry.Upsert(info.Payload{ID: "b", Hostname: "same"}, "10.0.0.2")
	registry.Upsert(info.Payload{ID: "a", Hostname: "same"}, "10.0.0.1")
	peers := registry.List()
	if len(peers) != 2 || peers[0].Payload.ID != "a" || peers[1].Payload.ID != "b" {
		t.Fatalf("unexpected order: %+v", peers)
	}
}

// INVENTORY: registry.3.3
func TestListOnEmptyRegistryIsNonNil(t *testing.T) {
	peers := New().List()
	if peers == nil {
		t.Fatal("empty list is nil")
	}
	if len(peers) != 0 {
		t.Fatalf("unexpected length %d", len(peers))
	}
}

// INVENTORY: registry.3.4
func TestListReturnsCopies(t *testing.T) {
	registry := New()
	registry.Upsert(info.Payload{ID: "a", Hostname: "h"}, "10.0.0.1")
	peers := registry.List()
	peers[0].Payload.Hostname = "changed"
	stored, _ := registry.Get("a")
	if stored.Payload.Hostname != "h" {
		t.Fatalf("stored peer was mutated: %+v", stored)
	}
}

// INVENTORY: registry.5.2
func TestPruneKeepsPeersInsideTheWindow(t *testing.T) {
	registry := New()
	registry.UpsertAt(info.Payload{ID: "a"}, "10.0.0.1", time.Now().Add(-30*time.Second))
	registry.Prune(time.Minute)
	if _, ok := registry.Get("a"); !ok {
		t.Fatal("peer inside the window was removed")
	}
	registry.UpsertAt(info.Payload{ID: "a"}, "10.0.0.1", time.Now().Add(-2*time.Minute))
	registry.Prune(time.Minute)
	if _, ok := registry.Get("a"); ok {
		t.Fatal("peer older than the window was kept")
	}
}

// INVENTORY: registry.5.3
func TestPruneWithZeroTTLRemovesEverything(t *testing.T) {
	registry := New()
	registry.Upsert(info.Payload{ID: "a"}, "10.0.0.1")
	registry.Prune(0)
	if registry.Count() != 0 {
		t.Fatalf("unexpected count %d", registry.Count())
	}
}
