package endpoint

import (
	"testing"
	"time"

	"github.com/ojuny-project/nix-connect/internal/info"
)

func TestResolverPreferenceFallbackAndLocalOnly(t *testing.T) {
	local := map[string]struct {
		address string
		payload info.Payload
	}{
		"device-1": {address: "192.168.1.20", payload: info.Payload{ID: "device-1", Hostname: "local"}},
		"device-2": {address: "192.168.1.21", payload: info.Payload{ID: "device-2", Hostname: "local-only"}},
	}
	server := map[string]struct {
		address string
		payload info.Payload
	}{
		"device-1": {address: "10.250.0.2", payload: info.Payload{ID: "device-1", Hostname: "vpn"}},
		"device-3": {address: "10.250.0.3", payload: info.Payload{ID: "device-3", Hostname: "server-only"}},
	}
	connected := true
	resolver := &Resolver{
		Local: func(id string) (string, info.Payload, bool) {
			value, ok := local[id]
			return value.address, value.payload, ok
		},
		Server: func(id string) (string, info.Payload, bool) {
			value, ok := server[id]
			return value.address, value.payload, ok
		},
		Connected: func() bool { return connected },
	}
	result, ok := resolver.Resolve("device-1")
	if !ok || result.Address != "10.250.0.2" || result.Source != SourceServer || !result.ServerDiscovered {
		t.Fatalf("expected VPN preference: %+v", result)
	}
	resolver.MarkFailure("device-1", "10.250.0.2")
	result, ok = resolver.Resolve("device-1")
	if !ok || result.Address != "192.168.1.20" || result.Source != SourceLocal || !result.Fallback {
		t.Fatalf("expected local fallback: %+v", result)
	}
	resolver.HealthTTL = time.Nanosecond
	time.Sleep(time.Millisecond)
	result, _ = resolver.Resolve("device-1")
	if result.Address != "10.250.0.2" {
		t.Fatalf("failure cache did not expire: %+v", result)
	}
	result, ok = resolver.Resolve("device-2")
	if !ok || result.Address != "192.168.1.21" || result.Source != SourceLocal || result.ServerDiscovered {
		t.Fatalf("expected local-only direct use: %+v", result)
	}
	result, ok = resolver.Resolve("device-3")
	if !ok || result.Address != "10.250.0.3" || result.Source != SourceServer {
		t.Fatalf("expected server-only device: %+v", result)
	}
	connected = false
	if _, ok := resolver.Resolve("device-3"); ok {
		t.Fatal("server-only device should not resolve while disconnected")
	}
	result, ok = resolver.Resolve("device-1")
	if !ok || result.Address != "192.168.1.20" || result.Source != SourceLocal {
		t.Fatalf("expected local when disconnected: %+v", result)
	}
}
