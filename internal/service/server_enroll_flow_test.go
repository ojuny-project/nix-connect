package service

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/info"
	"github.com/ojuny-project/nix-connect/internal/registry"
	"github.com/ojuny-project/nix-connect/internal/vpn"
)

func TestJoinDiscoveredServersEnrollsManagerDevice(t *testing.T) {
	server, serverStore := newTestService(t)
	server.Store.Config.Server.Enable = true
	server.Store.Config.Server.DirectoryPort = 5062
	server.InitServerMode()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	vpnSocket := t.TempDir() + "/vpn.sock"
	vpnServer, err := vpn.NewServer(vpn.ServerConfig{
		StateDir:      t.TempDir(),
		Socket:        vpnSocket,
		PublicHost:    "vpn.example",
		InfoPort:      serverStore.Config.InfoPort,
		ControlPort:   serverStore.Config.ControlPort,
		SSHPort:       serverStore.Config.SSHPort,
		DirectoryPort: 5062,
		Runner:        serverNoopRunner{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := vpnServer.Start(ctx); err != nil {
		t.Fatal(err)
	}
	server.VPNServer = vpn.NewClient(vpnSocket)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	certificate, err := serverStore.Identity.TLSCertificate()
	if err != nil {
		t.Fatal(err)
	}
	controlServer := httpapi.NewServer(server, nil)
	go func() {
		_ = controlServer.ServeTLSListener(ctx, listener, certificate, nil)
	}()
	port := listener.Addr().(*net.TCPAddr).Port

	client, clientStore := newTestService(t)
	clientStore.Config.Server.ClientEnable = true
	serverPrivate, ok := serverStore.SelectedKey()
	if !ok {
		t.Fatal("server key missing")
	}
	if _, err := clientStore.AddManagementKey(serverPrivate, true); err != nil {
		t.Fatal(err)
	}
	client.InitServerMode()
	client.ClientVPN.Runner = serverNoopRunner{}
	client.Registry.Upsert(info.Payload{
		ID:           serverStore.Identity.Fingerprint(),
		Version:      info.Version,
		Hostname:     "server",
		Kind:         "installed",
		Addresses:    []string{"127.0.0.1"},
		SSHPort:      serverStore.Config.SSHPort,
		ControlPort:  port,
		Capabilities: []string{"server"},
		PublicKey:    serverStore.Identity.Public,
	}, "127.0.0.1")
	server.Registry.Upsert(info.Payload{
		ID:          clientStore.Identity.Fingerprint(),
		Version:     info.Version,
		Hostname:    "manager",
		Model:       "ThinkPad",
		Kind:        "installed",
		Addresses:   []string{"127.0.0.1"},
		SSHPort:     22,
		ControlPort: 5061,
		PublicKey:   clientStore.Identity.Public,
	}, "127.0.0.1")

	if err := client.JoinDiscoveredServers(ctx); err != nil {
		t.Fatal(err)
	}
	if clientStore.ServerAssociation.ServerID != serverStore.Identity.Fingerprint() {
		t.Fatalf("association not saved: %+v", clientStore.ServerAssociation)
	}
	client.MaintainServer(ctx)
	if clientStore.ServerAssociation.ServerID == "" {
		t.Fatal("manager association was cleared by maintenance")
	}
	peers, err := server.VPNServer.ListPeers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(peers) != 1 || peers[0].ID != clientStore.Identity.Fingerprint() {
		t.Fatalf("client peer not enrolled: %+v", peers)
	}
	deadline := time.Now().Add(time.Second)
	for !client.ClientVPN.Applied() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !client.ClientVPN.Applied() {
		t.Fatal("client VPN was not applied")
	}
	if !serverStore.IsManagerDevice(clientStore.Identity.Fingerprint()) {
		t.Fatal("server did not remember the manager device")
	}
	enrolledAddress := peers[0].Address
	listedVPNAddress := false
	for _, device := range server.Devices(ctx) {
		if device.ID != clientStore.Identity.Fingerprint() {
			continue
		}
		if device.VPNAddress != enrolledAddress {
			t.Fatalf("device vpn address %q, want %q", device.VPNAddress, enrolledAddress)
		}
		listedVPNAddress = true
	}
	if !listedVPNAddress {
		t.Fatal("enrolled manager device missing from device list")
	}
	server.Registry = registry.New()
	found := false
	for _, device := range server.Devices(ctx) {
		if device.ID != clientStore.Identity.Fingerprint() {
			continue
		}
		found = true
		if !device.Manager || device.Managed || device.Hostname != "manager" || device.LocalAddress != "127.0.0.1" {
			t.Fatalf("unexpected remembered manager device: %+v", device)
		}
	}
	if !found {
		t.Fatal("remembered manager device is missing from the device list")
	}
}
