package service

import (
	"context"
	"testing"
	"time"

	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/identity"
	"github.com/ojuny-project/nix-connect/internal/info"
	"github.com/ojuny-project/nix-connect/internal/serverdir"
	"github.com/ojuny-project/nix-connect/internal/trust"
	"github.com/ojuny-project/nix-connect/internal/vpn"
)

type serverNoopRunner struct{}

func (serverNoopRunner) Run(ctx context.Context, dir string, env []string, name string, args ...string) (string, error) {
	return "", nil
}

func TestServerJoinAndRevoke(t *testing.T) {
	service, store := newTestService(t)
	service.InitServerMode()
	service.ClientVPN.Runner = serverNoopRunner{}
	selectedLine := selectedLine(t, store)
	primaryFingerprint, err := managementKeyFingerprint(selectedLine)
	if err != nil {
		t.Fatal(err)
	}
	store.Trust.AddManager(trust.Manager{Fingerprint: primaryFingerprint, PublicKey: selectedLine})
	serverIdentity, err := identity.LoadOrCreate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, vpnPublic, err := vpn.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	traffic, err := vpn.DefaultTraffic(store.Config.InfoPort, store.Config.ControlPort, store.Config.SSHPort, nil)
	if err != nil {
		t.Fatal(err)
	}
	address, err := vpn.AllocateAddress(vpn.DefaultCIDR, nil)
	if err != nil {
		t.Fatal(err)
	}
	descriptor := vpn.Descriptor{
		ServerID:              serverIdentity.Fingerprint(),
		ServerIdentityKey:     identity.PublicKeyText(serverIdentity.Public),
		PrimaryKeyFingerprint: primaryFingerprint,
		VPNPublicKey:          vpnPublic,
		EndpointHost:          "vpn.example",
		EndpointPort:          51820,
		CIDR:                  vpn.DefaultCIDR,
		ServerAddress:         "10.250.0.1",
		DirectoryPort:         5062,
		InfoPort:              store.Config.InfoPort,
		ControlPort:           store.Config.ControlPort,
		SSHPort:               store.Config.SSHPort,
		Traffic:               traffic,
	}
	ctx := httpapi.WithManager(httpapi.WithPeer(context.Background(), descriptor.ServerID), primaryFingerprint)
	response, err := service.ServerJoin(ctx, vpn.JoinRequest{Descriptor: descriptor, Address: address})
	if err != nil {
		t.Fatal(err)
	}
	if !response.Accepted || response.PublicKey == "" {
		t.Fatalf("unexpected join response: %+v", response)
	}
	if store.ServerAssociation.ServerID != descriptor.ServerID {
		t.Fatalf("association not persisted: %+v", store.ServerAssociation)
	}
	if _, err := vpn.PublicFromPrivate(store.ServerAssociation.ClientPrivateKey); err != nil {
		t.Fatalf("invalid stored client key: %v", err)
	}
	again, err := service.ServerJoin(ctx, vpn.JoinRequest{Descriptor: descriptor, Address: address})
	if err != nil || again.PublicKey != response.PublicKey {
		t.Fatalf("join was not idempotent: %+v %v", again, err)
	}
	if err := service.ServerRevoke(managerContext("wrong"), vpn.RevokeRequest{ServerID: descriptor.ServerID}); err == nil {
		t.Fatal("expected unauthorized revoke rejection")
	}
	if err := service.ServerRevoke(ctx, vpn.RevokeRequest{ServerID: descriptor.ServerID, Reason: "test"}); err != nil {
		t.Fatal(err)
	}
	if store.ServerAssociation.ServerID != "" {
		t.Fatal("association was not cleared by revoke")
	}
}

func TestServerJoinRejectsWrongKeyAndAddress(t *testing.T) {
	service, store := newTestService(t)
	service.InitServerMode()
	selectedLine := selectedLine(t, store)
	primaryFingerprint, _ := managementKeyFingerprint(selectedLine)
	serverIdentity, _ := identity.LoadOrCreate(t.TempDir())
	_, vpnPublic, _ := vpn.GenerateKey()
	descriptor := vpn.Descriptor{
		ServerID:              serverIdentity.Fingerprint(),
		ServerIdentityKey:     identity.PublicKeyText(serverIdentity.Public),
		PrimaryKeyFingerprint: primaryFingerprint,
		VPNPublicKey:          vpnPublic,
		EndpointHost:          "vpn.example",
		EndpointPort:          51820,
		CIDR:                  vpn.DefaultCIDR,
		ServerAddress:         "10.250.0.1",
		DirectoryPort:         5062,
		InfoPort:              store.Config.InfoPort,
		ControlPort:           store.Config.ControlPort,
		SSHPort:               store.Config.SSHPort,
	}
	ctx := httpapi.WithManager(httpapi.WithPeer(context.Background(), descriptor.ServerID), primaryFingerprint)
	if _, err := service.ServerJoin(ctx, vpn.JoinRequest{Descriptor: descriptor, Address: "10.99.0.5"}); err == nil {
		t.Fatal("expected out-of-CIDR address rejection")
	}
	if _, err := service.ServerJoin(ctx, vpn.JoinRequest{Descriptor: descriptor, Address: "10.250.0.2"}); err == nil {
		t.Fatal("expected missing manager acceptance rejection")
	}
	store.Trust.AddManager(trust.Manager{Fingerprint: primaryFingerprint, PublicKey: selectedLine})
	ctx = httpapi.WithManager(httpapi.WithPeer(context.Background(), descriptor.ServerID), "other-key")
	if _, err := service.ServerJoin(ctx, vpn.JoinRequest{Descriptor: descriptor, Address: "10.250.0.2"}); err == nil {
		t.Fatal("expected wrong manager rejection")
	}
}

func TestDevicesPreferServerEndpointAndFallback(t *testing.T) {
	service, store := newTestService(t)
	service.InitServerMode()
	service.ServerDirectory = serverdir.New()
	service.Resolver.Server = func(id string) (string, info.Payload, bool) {
		observation, ok := service.ServerDirectory.GetAny(id)
		if !ok {
			return "", info.Payload{}, false
		}
		return observation.Address, observation.Payload, true
	}
	deviceID := "peer-device"
	payload := info.Payload{
		ID:          deviceID,
		Version:     info.Version,
		Hostname:    "peer",
		Addresses:   []string{"192.168.1.50"},
		SSHPort:     22,
		ControlPort: 5061,
		PublicKey:   store.Identity.Public,
	}
	service.Registry.Upsert(payload, "192.168.1.50")
	service.ServerDirectory.UpsertRaw("server-1", payload, "signed-info", "10.250.0.5", time.Now().UTC())
	service.markServerContact(time.Now().UTC())
	devices := service.Devices(context.Background())
	var found bool
	for _, device := range devices {
		if device.ID != deviceID {
			continue
		}
		found = true
		if device.Address != "10.250.0.5" || device.AddressSource != "server" || !device.ServerDiscovered || device.LocalAddress != "192.168.1.50" || device.VPNAddress != "10.250.0.5" {
			t.Fatalf("unexpected merged device: %+v", device)
		}
	}
	if !found {
		t.Fatal("peer device missing")
	}
	service.Resolver.MarkFailure(deviceID, "10.250.0.5")
	devices = service.Devices(context.Background())
	for _, device := range devices {
		if device.ID == deviceID && (device.Address != "192.168.1.50" || !device.Fallback) {
			t.Fatalf("expected local fallback: %+v", device)
		}
	}

	localOnly := info.Payload{ID: "local-only", Version: info.Version, Hostname: "local", Addresses: []string{"192.168.1.60"}, PublicKey: store.Identity.Public}
	service.Registry.Upsert(localOnly, "192.168.1.60")
	serverOnly := info.Payload{ID: "server-only", Version: info.Version, Hostname: "remote", Addresses: []string{"10.250.0.6"}, PublicKey: store.Identity.Public}
	service.ServerDirectory.UpsertRaw("server-1", serverOnly, "signed-info", "10.250.0.6", time.Now().UTC())
	devices = service.Devices(context.Background())
	seen := map[string]httpapi.Device{}
	for _, device := range devices {
		seen[device.ID] = device
	}
	if local, ok := seen["local-only"]; !ok || local.Address != "192.168.1.60" || local.ServerDiscovered {
		t.Fatalf("local-only projection wrong: %+v", local)
	}
	if remote, ok := seen["server-only"]; !ok || remote.Address != "10.250.0.6" || remote.AddressSource != "server" || !remote.ServerDiscovered {
		t.Fatalf("server-only projection wrong: %+v", remote)
	}
	service.markServerContact(time.Time{})
	devices = service.Devices(context.Background())
	for _, device := range devices {
		if device.ID == "server-only" {
			t.Fatal("server-only device should not be listed while disconnected")
		}
	}
}
