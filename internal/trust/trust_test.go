package trust

import (
	"testing"
	"time"
)

func TestStoreSeparatesManagersAndTargets(t *testing.T) {
	store := New()
	if store.HasManager("one") || store.HasTarget("one") {
		t.Fatal("new store contains a record")
	}
	store.AddManager(Manager{Fingerprint: "two", PublicKey: "ssh-ed25519 BBBB"})
	store.AddManager(Manager{Fingerprint: "one", PublicKey: "ssh-ed25519 AAAA"})
	store.AddTarget(Target{Fingerprint: "peer", Hostname: "peer"})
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
