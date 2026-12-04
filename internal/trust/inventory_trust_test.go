package trust

import (
	"encoding/json"
	"testing"
	"time"
)

// INVENTORY: trust.1.1
func TestTargetRecordCarriesEveryField(t *testing.T) {
	paired := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	record := Target{
		Fingerprint: "fingerprint",
		PublicKey:   "ssh-ed25519 KEY",
		Hostname:    "host",
		Address:     "10.0.0.1",
		AddedAt:     paired,
	}
	if record.Fingerprint != "fingerprint" || record.PublicKey != "ssh-ed25519 KEY" {
		t.Fatalf("unexpected identity fields: %+v", record)
	}
	if record.Hostname != "host" || record.Address != "10.0.0.1" || !record.AddedAt.Equal(paired) {
		t.Fatalf("unexpected connection fields: %+v", record)
	}
}

// INVENTORY: trust.1.2
func TestTargetJSONOmitsEmptyHostnameAndAddress(t *testing.T) {
	data, err := json.Marshal(Target{Fingerprint: "a"})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"hostname", "address"} {
		if _, found := fields[name]; found {
			t.Fatalf("%s was emitted: %s", name, data)
		}
	}
}

// INVENTORY: trust.1.3
func TestTargetJSONRoundTrip(t *testing.T) {
	original := Target{
		Fingerprint: "fingerprint",
		PublicKey:   "ssh-ed25519 KEY",
		Hostname:    "host",
		Model:       "model",
		Address:     "10.0.0.1",
		Kind:        "live",
		AddedAt:     time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		LastSeen:    time.Date(2026, 1, 2, 3, 5, 5, 0, time.UTC),
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Target
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded != original {
		t.Fatalf("round trip changed the record: %+v", decoded)
	}
}

// INVENTORY: trust.1.4
func TestFingerprintIsBothKeyAndField(t *testing.T) {
	store := New()
	store.AddTarget(Target{Fingerprint: "a", Hostname: "host"})
	snapshot := store.Snapshot()
	record, found := snapshot.Targets["a"]
	if !found || record.Fingerprint != "a" {
		t.Fatalf("unexpected snapshot: %+v", snapshot.Targets)
	}
}

// INVENTORY: trust.2.3
func TestAddTargetKeepsASetPairedTime(t *testing.T) {
	fixed := time.Date(2025, 6, 7, 8, 9, 10, 0, time.UTC)
	store := New()
	record := store.AddTarget(Target{Fingerprint: "a", AddedAt: fixed})
	if !record.AddedAt.Equal(fixed) {
		t.Fatalf("paired time was overwritten: %v", record.AddedAt)
	}
}

// INVENTORY: trust.2.4
func TestAddingTheSameTargetReplacesIt(t *testing.T) {
	store := New()
	store.AddTarget(Target{Fingerprint: "a", Hostname: "h1"})
	store.AddTarget(Target{Fingerprint: "a", Hostname: "h2"})
	record, _ := store.Target("a")
	if record.Hostname != "h2" {
		t.Fatalf("record was not replaced: %+v", record)
	}
}

// INVENTORY: trust.3.2
func TestRemoveUnknownTargetIsANoOp(t *testing.T) {
	store := New()
	store.AddTarget(Target{Fingerprint: "a"})
	store.RemoveTarget("missing")
	if !store.HasTarget("a") {
		t.Fatal("removing an unknown fingerprint changed the store")
	}
}

// INVENTORY: trust.4.2
func TestGetUnknownTargetReturnsZero(t *testing.T) {
	store := New()
	store.AddTarget(Target{Fingerprint: "a"})
	record, ok := store.Target("b")
	if ok || record.Fingerprint != "" || record.Hostname != "" {
		t.Fatalf("unknown target was returned: %+v", record)
	}
}

// INVENTORY: trust.4.3
func TestHasTargetMatchesGet(t *testing.T) {
	store := New()
	store.AddTarget(Target{Fingerprint: "a"})
	for _, fingerprint := range []string{"a", "b", ""} {
		record, ok := store.Target(fingerprint)
		if store.HasTarget(fingerprint) != ok {
			t.Fatalf("HasTarget disagrees with Target for %q", fingerprint)
		}
		if ok && record.Fingerprint != fingerprint {
			t.Fatalf("unexpected record for %q: %+v", fingerprint, record)
		}
	}
}

// INVENTORY: trust.4.4
func TestEmptyFingerprintIsUnknown(t *testing.T) {
	store := New()
	store.AddTarget(Target{Fingerprint: "a"})
	if _, ok := store.Target(""); ok {
		t.Fatal("empty fingerprint returned a record")
	}
}

// INVENTORY: trust.5.2
func TestEmptyStoreListIsNonNil(t *testing.T) {
	records := New().ListTargets()
	if records == nil || len(records) != 0 {
		t.Fatalf("unexpected list: %#v", records)
	}
}

// INVENTORY: trust.5.3
func TestListTargetsReturnsCopies(t *testing.T) {
	store := New()
	store.AddTarget(Target{Fingerprint: "a", Hostname: "host"})
	records := store.ListTargets()
	records[0].Hostname = "changed"
	stored, _ := store.Target("a")
	if stored.Hostname != "host" {
		t.Fatalf("stored record was mutated: %+v", stored)
	}
}

// INVENTORY: trust.5.4
func TestTwoStoresListInTheSameOrder(t *testing.T) {
	first := New()
	second := New()
	for _, record := range []Target{
		{Fingerprint: "c"},
		{Fingerprint: "a"},
		{Fingerprint: "b"},
	} {
		first.AddTarget(record)
		second.AddTarget(record)
	}
	left := first.ListTargets()
	right := second.ListTargets()
	if len(left) != len(right) {
		t.Fatalf("different lengths: %d %d", len(left), len(right))
	}
	for index := range left {
		if left[index].Fingerprint != right[index].Fingerprint {
			t.Fatalf("order differs at %d: %q %q", index, left[index].Fingerprint, right[index].Fingerprint)
		}
	}
}

// INVENTORY: trust.6.1
func TestSnapshotReturnsEveryTargetByFingerprint(t *testing.T) {
	store := New()
	store.AddTarget(Target{Fingerprint: "a"})
	store.AddTarget(Target{Fingerprint: "b"})
	snapshot := store.Snapshot()
	if len(snapshot.Targets) != 2 {
		t.Fatalf("unexpected snapshot: %+v", snapshot.Targets)
	}
	for _, key := range []string{"a", "b"} {
		if snapshot.Targets[key].Fingerprint != key {
			t.Fatalf("missing key %q: %+v", key, snapshot.Targets)
		}
	}
}

// INVENTORY: trust.6.2
func TestMutatingTheSnapshotDoesNotChangeTheStore(t *testing.T) {
	store := New()
	store.AddTarget(Target{Fingerprint: "a", Hostname: "host"})
	snapshot := store.Snapshot()
	snapshot.Targets["a"] = Target{Fingerprint: "changed", Hostname: "changed"}
	delete(snapshot.Targets, "a")
	stored, ok := store.Target("a")
	if !ok || stored.Hostname != "host" {
		t.Fatalf("store changed through the snapshot: %+v", stored)
	}
}

// INVENTORY: trust.6.4
func TestReplaceWithAnEmptyMapClearsTheStore(t *testing.T) {
	store := New()
	store.AddTarget(Target{Fingerprint: "a"})
	store.Replace(Snapshot{Version: Version, Managers: map[string]Manager{}, Targets: map[string]Target{}})
	if len(store.Snapshot().Targets) != 0 {
		t.Fatalf("records survived: %+v", store.Snapshot().Targets)
	}
}

// INVENTORY: trust.6.5
func TestSnapshotReplaceRoundTrip(t *testing.T) {
	source := New()
	source.AddTarget(Target{Fingerprint: "b", Hostname: "b"})
	source.AddTarget(Target{Fingerprint: "a", Hostname: "a"})
	other := New()
	other.Replace(source.Snapshot())
	left := source.ListTargets()
	right := other.ListTargets()
	if len(left) != len(right) {
		t.Fatalf("different lengths: %d %d", len(left), len(right))
	}
	for index := range left {
		if left[index] != right[index] {
			t.Fatalf("record differs at %d: %+v %+v", index, left[index], right[index])
		}
	}
}
