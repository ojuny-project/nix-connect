package trust

import (
	"testing"
	"time"
)

func TestPruneLiveTargetsUsesTheUnreachableWindow(t *testing.T) {
	now := time.Now().UTC()
	store := New()
	store.AddTarget(Target{Fingerprint: "live-fresh", Kind: "live", LastSeen: now.Add(-time.Minute)})
	store.AddTarget(Target{Fingerprint: "live-stale", Kind: "live", LastSeen: now.Add(-6 * time.Minute)})
	store.AddTarget(Target{Fingerprint: "live-never", Kind: "live"})
	store.AddTarget(Target{Fingerprint: "installed-stale", Kind: "installed", LastSeen: now.Add(-time.Hour)})
	if !store.PruneLiveTargets(now, 5*time.Minute) {
		t.Fatal("pruning reported no change")
	}
	if !store.HasTarget("live-fresh") {
		t.Fatal("a live target inside the window was pruned")
	}
	if store.HasTarget("live-stale") {
		t.Fatal("a live target outside the window was kept")
	}
	if store.HasTarget("live-never") {
		t.Fatal("a live target that was never seen was kept")
	}
	if !store.HasTarget("installed-stale") {
		t.Fatal("an installed target was pruned")
	}

	store.AddTarget(Target{Fingerprint: "live-touch", Kind: "live", LastSeen: now.Add(-time.Hour)})
	store.MarkLiveSeen("live-touch", now)
	if store.PruneLiveTargets(now, 5*time.Minute) {
		t.Fatal("pruning reported a change after the target was refreshed")
	}
	if !store.HasTarget("live-touch") {
		t.Fatal("a refreshed live target was pruned")
	}
}

// INVENTORY: trust.2.1
// INVENTORY: trust.3.1
// INVENTORY: trust.3.3
// INVENTORY: trust.3.4
// INVENTORY: trust.4.1
// INVENTORY: trust.5.1
func TestStoreSeparatesManagersAndTargets(t *testing.T) {
	store := New()
	if store.HasManager("one") || store.HasTarget("one") {
		t.Fatal("new store contains a record")
	}
	store.AddManager(Manager{Fingerprint: "two", PublicKey: "ssh-ed25519 BBBB"})
	store.AddManager(Manager{Fingerprint: "one", PublicKey: "ssh-ed25519 AAAA"})
	store.AddTarget(Target{Fingerprint: "peer", Hostname: "peer"})
	store.AddTarget(Target{Fingerprint: "other", Hostname: "other"})
	if !store.HasManager("one") || !store.HasManager("two") {
		t.Fatal("manager records were not added")
	}
	if store.HasTarget("one") || !store.HasTarget("peer") {
		t.Fatal("manager records leaked into the target list")
	}
	manager, ok := store.Manager("one")
	if !ok || manager.PublicKey != "ssh-ed25519 AAAA" {
		t.Fatalf("unexpected manager: %+v", manager)
	}
	managers := store.ListManagers()
	if len(managers) != 2 || managers[0].Fingerprint != "one" || managers[1].Fingerprint != "two" {
		t.Fatalf("unexpected order: %+v", managers)
	}
	store.RemoveManager("one")
	if store.HasManager("one") || !store.HasManager("two") {
		t.Fatal("remove did not remove")
	}
	store.RemoveTarget("peer")
	if store.HasTarget("peer") || !store.HasTarget("other") {
		t.Fatal("remove target did not remove only the addressed fingerprint")
	}
	snapshot := store.Snapshot()
	if snapshot.Version != Version || len(snapshot.Managers) != 1 || snapshot.Managers["two"].Fingerprint != "two" {
		t.Fatalf("unexpected snapshot: %+v", snapshot)
	}
}

func TestSetManagersReplacesTheSet(t *testing.T) {
	store := New()
	store.AddManager(Manager{Fingerprint: "old", PublicKey: "ssh-ed25519 OLD"})
	store.SetManagers([]Manager{{Fingerprint: "new", PublicKey: "ssh-ed25519 NEW"}})
	if store.HasManager("old") || !store.HasManager("new") {
		t.Fatal("set did not replace the manager set")
	}
	store.SetManagers(nil)
	if len(store.ListManagers()) != 0 {
		t.Fatal("panic did not clear the manager set")
	}
}

// INVENTORY: trust.2.2
func TestAddedAtIsSetAndPreserved(t *testing.T) {
	store := New()
	record := store.AddManager(Manager{Fingerprint: "one"})
	if record.AddedAt.IsZero() {
		t.Fatal("AddedAt was not set")
	}
	if time.Since(record.AddedAt) > time.Minute {
		t.Fatalf("AddedAt is not recent: %v", record.AddedAt)
	}
	again := store.AddManager(Manager{Fingerprint: "one", PublicKey: "ssh-ed25519 ONE"})
	if !again.AddedAt.Equal(record.AddedAt) {
		t.Fatal("AddedAt was not preserved")
	}
	target := store.AddTarget(Target{Fingerprint: "peer"})
	if target.AddedAt.IsZero() {
		t.Fatal("target AddedAt was not set")
	}
}

// INVENTORY: trust.6.3
func TestReplaceRestoresBothDirections(t *testing.T) {
	store := New()
	store.AddManager(Manager{Fingerprint: "manager"})
	store.AddTarget(Target{Fingerprint: "target"})
	snapshot := store.Snapshot()
	other := New()
	other.Replace(snapshot)
	if !other.HasManager("manager") || !other.HasTarget("target") {
		t.Fatal("replace did not restore the snapshot")
	}
	other.RemoveTarget("target")
	if store.HasTarget("target") == false {
		t.Fatal("replace shared state with the source store")
	}
}
