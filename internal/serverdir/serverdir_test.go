package serverdir

import (
	"testing"
	"time"

	"github.com/ojuny-project/nix-connect/internal/identity"
	"github.com/ojuny-project/nix-connect/internal/info"
)

func TestSnapshotSignVerifyAndEntry(t *testing.T) {
	server, err := identity.LoadOrCreate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	device, err := identity.LoadOrCreate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	payload := info.Payload{
		ID:          device.Fingerprint(),
		Version:     info.Version,
		Hostname:    "laptop",
		Addresses:   []string{"10.250.0.2"},
		SSHPort:     22,
		ControlPort: 5061,
		PublicKey:   device.Public,
	}
	raw, err := payload.Encode(device.Private)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := Snapshot{
		Version:   Version,
		ServerID:  server.Fingerprint(),
		Timestamp: time.Now().Unix(),
		Entries: []Entry{{
			ID:       device.Fingerprint(),
			Address:  "10.250.0.2",
			Info:     string(raw),
			LastSeen: time.Now().UTC(),
		}},
	}
	if err := SignSnapshot(&snapshot, server.Private); err != nil {
		t.Fatal(err)
	}
	if err := VerifySnapshot(snapshot, server.Public); err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeEntry(snapshot.Entries[0]); err != nil {
		t.Fatal(err)
	}
	tampered := snapshot
	tampered.Entries = append([]Entry(nil), snapshot.Entries...)
	tampered.Entries[0].Address = "10.250.0.99"
	if err := VerifySnapshot(tampered, server.Public); err == nil {
		t.Fatal("expected tampered snapshot rejection")
	}
	if err := VerifySnapshot(snapshot, device.Public); err == nil {
		t.Fatal("expected wrong key rejection")
	}
}

func TestStorePruneAndSource(t *testing.T) {
	store := New()
	payload := info.Payload{ID: "device-1", Hostname: "laptop"}
	store.UpsertRaw("server-1", payload, "info-text", "10.250.0.2", time.Now().Add(-3*time.Hour))
	store.UpsertRaw("server-1", info.Payload{ID: "device-2"}, "info-2", "10.250.0.3", time.Now())
	if _, ok := store.Get("server-1", "device-1"); !ok {
		t.Fatal("missing observation")
	}
	store.Prune(time.Hour)
	if _, ok := store.Get("server-1", "device-1"); ok {
		t.Fatal("stale observation was not pruned")
	}
	if observation, ok := store.GetAny("device-2"); !ok || observation.Info != "info-2" {
		t.Fatalf("unexpected observation: %+v %t", observation, ok)
	}
	store.ClearSource("server-1")
	if len(store.ListAll()) != 0 {
		t.Fatal("source was not cleared")
	}
}
