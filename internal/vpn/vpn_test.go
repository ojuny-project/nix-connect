package vpn

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type recordingRunner struct {
	calls   [][]string
	outputs map[string]string
	fail    map[string]error
}

func (r *recordingRunner) Run(ctx context.Context, dir string, env []string, name string, args ...string) (string, error) {
	call := append([]string{name}, args...)
	r.calls = append(r.calls, call)
	key := strings.Join(call, " ")
	if r.fail != nil {
		if err, ok := r.fail[key]; ok {
			return "", err
		}
	}
	if r.outputs != nil {
		if output, ok := r.outputs[key]; ok {
			return output, nil
		}
	}
	if name == "ip" && len(args) >= 3 && args[0] == "link" && args[1] == "show" {
		return "", errors.New("no device")
	}
	return "", nil
}

func TestGenerateKeyAndPublic(t *testing.T) {
	private, public, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateKey(private); err != nil {
		t.Fatal(err)
	}
	derived, err := PublicFromPrivate(private)
	if err != nil {
		t.Fatal(err)
	}
	if derived != public {
		t.Fatalf("derived %q != %q", derived, public)
	}
}

func TestAddressAllocation(t *testing.T) {
	server, err := ServerAddress(DefaultCIDR)
	if err != nil || server != "10.250.0.1" {
		t.Fatalf("server address %q err %v", server, err)
	}
	first, err := AllocateAddress(DefaultCIDR, nil)
	if err != nil || first != "10.250.0.2" {
		t.Fatalf("first allocation %q err %v", first, err)
	}
	second, err := AllocateAddress(DefaultCIDR, []string{first})
	if err != nil || second != "10.250.0.3" {
		t.Fatalf("second allocation %q err %v", second, err)
	}
	if _, err := ParseCIDR("fd00::/64"); err == nil {
		t.Fatal("expected IPv6 rejection")
	}
}

func TestDefaultTrafficIncludesRemotePorts(t *testing.T) {
	traffic, err := DefaultTraffic(5060, 5061, 22, []TrafficPort{{Port: 51821, Protocol: "udp"}})
	if err != nil {
		t.Fatal(err)
	}
	tcp, udp := PortsByProtocol(traffic)
	if !contains(tcp, 5060) || !contains(tcp, 22) || !contains(tcp, 47989) {
		t.Fatalf("missing tcp ports: %v", tcp)
	}
	if !contains(udp, 47998) || !contains(udp, 51821) {
		t.Fatalf("missing udp ports: %v", udp)
	}
	if _, err := ValidateTrafficPorts([]TrafficPort{{Port: 70000, Protocol: "tcp"}}); err == nil {
		t.Fatal("expected invalid port rejection")
	}
}

func TestApplyClientRejectsDefaultRoute(t *testing.T) {
	_, public, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	runner := &recordingRunner{}
	wg := &WireGuard{Runner: runner, Interface: "nixconnect0"}
	err = wg.ApplyClient(context.Background(), "/tmp/key", "10.0.0.2", "0.0.0.0/0", public, "vpn.example", 51820)
	if err == nil {
		t.Fatal("expected default route rejection")
	}
	for _, call := range runner.calls {
		joined := strings.Join(call, " ")
		if strings.Contains(joined, "route") && strings.Contains(joined, "0.0.0.0/0") {
			t.Fatalf("default route command was issued: %s", joined)
		}
	}
}

func TestApplyClientRoutesOnlyOverlay(t *testing.T) {
	private, public, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	_ = private
	runner := &recordingRunner{}
	// Fake ip link show so ensureLink sees an existing interface.
	runner.outputs = map[string]string{"ip link show dev nixconnect0": ""}
	wg := &WireGuard{Runner: runner, Interface: "nixconnect0"}
	keyPath := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(keyPath, []byte("key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := wg.ApplyClient(context.Background(), keyPath, "10.250.0.2", DefaultCIDR, public, "vpn.example", 51820); err != nil {
		t.Fatal(err)
	}
	joined := ""
	for _, call := range runner.calls {
		joined += strings.Join(call, " ") + "\n"
	}
	if !strings.Contains(joined, "ip route replace 10.250.0.0/24 dev nixconnect0") {
		t.Fatalf("missing overlay route in:\n%s", joined)
	}
	if strings.Contains(joined, "0.0.0.0/0") || strings.Contains(joined, "resolv") {
		t.Fatalf("unexpected default route or DNS command:\n%s", joined)
	}
}

func TestParseDumpAndConnection(t *testing.T) {
	now := time.Now().UTC()
	output := "interface\tserver\n" +
		"pubkey\t(none)\t1.2.3.4:51820\t10.250.0.2/32\t" + formatUnix(now.Add(-10*time.Second)) + "\t0\t0\t25\n" +
		"stale\t(none)\t1.2.3.4:51821\t10.250.0.3/32\t0\t0\t0\toff\n"
	peers := ParseDump(output)
	if len(peers) != 2 {
		t.Fatalf("got %d peers", len(peers))
	}
	if !PeerConnected(peers[0], now) || PeerConnected(peers[1], now) {
		t.Fatalf("unexpected connection state: %+v", peers)
	}
	if FirstAllowedAddress("10.250.0.2/32") != "10.250.0.2" {
		t.Fatal("unexpected allowed address")
	}
}

func formatUnix(value time.Time) string {
	return strconv.FormatInt(value.Unix(), 10)
}

func contains(values []int, target int) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func TestFirewallAllowsPeerToPeerTraffic(t *testing.T) {
	runner := &recordingRunner{}
	fw := &Firewall{Runner: runner, Interface: "nixconnect0", CIDR: DefaultCIDR, Traffic: []TrafficPort{{Port: 47989, Protocol: "tcp"}, {Port: 47998, Protocol: "udp"}}}
	if err := fw.Apply(context.Background()); err != nil {
		t.Fatal(err)
	}
	joined := ""
	for _, call := range runner.calls {
		joined += strings.Join(call, " ") + "\n"
	}
	if !strings.Contains(joined, "forward iifname nixconnect0 oifname nixconnect0 tcp dport { 47989 } accept") {
		t.Fatalf("missing tcp peer-to-peer rule:\n%s", joined)
	}
	if !strings.Contains(joined, "forward iifname nixconnect0 oifname nixconnect0 udp dport { 47998 } accept") {
		t.Fatalf("missing udp peer-to-peer rule:\n%s", joined)
	}
	if strings.Contains(joined, "masquerade") || strings.Contains(joined, "nat") {
		t.Fatalf("unexpected NAT rules:\n%s", joined)
	}
}

func TestServerPersistsPeer(t *testing.T) {
	if _, err := NewServer(ServerConfig{StateDir: t.TempDir()}); err == nil {
		t.Fatal("expected missing public host error")
	}
	runner := &recordingRunner{}
	server, err := NewServer(ServerConfig{
		StateDir:    t.TempDir(),
		Socket:      filepath.Join(t.TempDir(), "vpn.sock"),
		PublicHost:  "vpn.example",
		InfoPort:    5060,
		ControlPort: 5061,
		SSHPort:     22,
		Runner:      runner,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, public, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	address, err := AllocateAddress(server.Config.CIDR, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := server.AddPeer(context.Background(), AddPeerRequest{ID: "device-1", Address: address, PublicKey: public}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(server.Config.StateDir, "peers.json"))
	if err != nil || !strings.Contains(string(data), "device-1") {
		t.Fatalf("peer not persisted: %v %s", err, string(data))
	}
	if err := server.RemovePeer(context.Background(), "device-1"); err != nil {
		t.Fatal(err)
	}
}
