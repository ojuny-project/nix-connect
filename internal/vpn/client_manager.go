package vpn

import (
	"context"
	"os"
	"path/filepath"
	"sync"

	"github.com/ojuny-project/nix-connect/internal/deploy"
)

// ClientConfig describes one client-side overlay association.
type ClientConfig struct {
	Interface       string
	StateDir        string
	PrivateKey      string
	Address         string
	CIDR            string
	ServerPublicKey string
	EndpointHost    string
	EndpointPort    int
	Traffic         []TrafficPort
}

// ClientManager applies and removes the client WireGuard interface.
type ClientManager struct {
	Interface string
	StateDir  string
	Runner    deploy.Runner

	mutex   sync.Mutex
	applied *ClientConfig
}

func (m *ClientManager) runner() deploy.Runner {
	if m.Runner != nil {
		return m.Runner
	}
	return deploy.ExecRunner{}
}

// Apply installs the requested client config if it differs from the applied one.
func (m *ClientManager) Apply(ctx context.Context, config ClientConfig) error {
	if config.Interface == "" {
		config.Interface = m.Interface
	}
	if config.Interface == "" {
		config.Interface = DefaultInterface
	}
	if config.CIDR == "" {
		config.CIDR = DefaultCIDR
	}
	if err := ValidateInterface(config.Interface); err != nil {
		return err
	}
	if err := ValidateKey(config.PrivateKey); err != nil {
		return err
	}
	if err := os.MkdirAll(config.StateDir, 0o700); err != nil {
		return err
	}
	m.mutex.Lock()
	defer m.mutex.Unlock()
	if m.applied != nil && clientConfigEqual(*m.applied, config) {
		return nil
	}
	keyPath := filepath.Join(config.StateDir, "vpn-client.key")
	if err := os.WriteFile(keyPath, []byte(config.PrivateKey+"\n"), 0o600); err != nil {
		return err
	}
	wire := &WireGuard{Runner: m.runner(), Interface: config.Interface}
	if err := wire.ApplyClient(ctx, keyPath, config.Address, config.CIDR, config.ServerPublicKey, config.EndpointHost, config.EndpointPort); err != nil {
		return err
	}
	firewall := &Firewall{Runner: m.runner(), Interface: config.Interface, CIDR: config.CIDR, Traffic: config.Traffic}
	if err := firewall.Apply(ctx); err != nil {
		_ = wire.RemoveLink(ctx)
		return err
	}
	copy := config
	m.applied = &copy
	return nil
}

// Remove tears down the client interface and firewall if applied.
func (m *ClientManager) Remove(ctx context.Context) error {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	if m.applied == nil {
		return nil
	}
	config := *m.applied
	wire := &WireGuard{Runner: m.runner(), Interface: config.Interface}
	_ = wire.RemoveLink(ctx)
	firewall := &Firewall{Runner: m.runner(), Interface: config.Interface, CIDR: config.CIDR}
	_ = firewall.Remove(ctx)
	_ = os.Remove(filepath.Join(config.StateDir, "vpn-client.key"))
	m.applied = nil
	return nil
}

func clientConfigEqual(left, right ClientConfig) bool {
	if left.Interface != right.Interface || left.StateDir != right.StateDir ||
		left.PrivateKey != right.PrivateKey || left.Address != right.Address ||
		left.CIDR != right.CIDR || left.ServerPublicKey != right.ServerPublicKey ||
		left.EndpointHost != right.EndpointHost || left.EndpointPort != right.EndpointPort ||
		len(left.Traffic) != len(right.Traffic) {
		return false
	}
	for index := range left.Traffic {
		if left.Traffic[index] != right.Traffic[index] {
			return false
		}
	}
	return true
}

// Applied reports whether a client interface is currently applied.
func (m *ClientManager) Applied() bool {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	return m.applied != nil
}
