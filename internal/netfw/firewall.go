package netfw

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"

	"github.com/ojuny-project/nix-connect/internal/deploy"
	"github.com/ojuny-project/nix-connect/internal/remote"
)

const (
	BackendIPTables = "iptables"
	BackendNFTables = "nftables"
	ChainName       = "NIXCONNECT_SESSION"
	NftTable        = "inet nixconnect_session"
	Comment         = "nixconnect-session"
)

type Manager struct {
	Runner  deploy.Runner
	Backend string
	mutex   sync.Mutex
	active  bool
	peer    string
	ipv6    bool
}

func NewManager(runner deploy.Runner) *Manager {
	if runner == nil {
		runner = deploy.ExecRunner{}
	}
	return &Manager{Runner: runner}
}

func (m *Manager) run(ctx context.Context, name string, args ...string) error {
	_, err := m.Runner.Run(ctx, "", nil, name, args...)
	return err
}

func (m *Manager) runIgnored(ctx context.Context, name string, args ...string) {
	_, _ = m.Runner.Run(ctx, "", nil, name, args...)
}

func (m *Manager) Detect(ctx context.Context) string {
	if m.Backend != "" {
		return m.Backend
	}
	if _, err := m.runnerOutput(ctx, "iptables", "-w", "-n", "-L", "nixos-fw"); err == nil {
		m.Backend = BackendIPTables
		return m.Backend
	}
	if output, err := m.runnerOutput(ctx, "nft", "list", "tables"); err == nil && strings.Contains(output, "nixos-fw") {
		m.Backend = BackendNFTables
		return m.Backend
	}
	m.Backend = BackendIPTables
	return m.Backend
}

func (m *Manager) runnerOutput(ctx context.Context, name string, args ...string) (string, error) {
	return m.Runner.Run(ctx, "", nil, name, args...)
}

func (m *Manager) Apply(ctx context.Context, peerName string) error {
	peer := net.ParseIP(strings.TrimSpace(peerName))
	if peer == nil {
		return fmt.Errorf("netfw: invalid peer address %q", peerName)
	}
	m.mutex.Lock()
	defer m.mutex.Unlock()
	backend := m.Detect(ctx)
	m.cleanupLocked(ctx, backend)
	var err error
	if backend == BackendNFTables {
		err = m.applyNFTables(ctx, peer)
	} else {
		err = m.applyIPTables(ctx, peer)
	}
	if err != nil {
		m.cleanupLocked(ctx, backend)
		return err
	}
	m.active = true
	m.peer = peer.String()
	m.ipv6 = peer.To4() == nil
	return nil
}

func (m *Manager) Remove(ctx context.Context) error {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	if !m.active {
		return nil
	}
	backend := m.Backend
	if backend == "" {
		backend = BackendIPTables
	}
	m.cleanupLocked(ctx, backend)
	m.active = false
	m.peer = ""
	m.ipv6 = false
	return nil
}

func (m *Manager) Cleanup(ctx context.Context) error {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	m.cleanupLocked(ctx, BackendIPTables)
	m.cleanupLocked(ctx, BackendNFTables)
	m.active = false
	return nil
}

func (m *Manager) cleanupLocked(ctx context.Context, backend string) {
	if backend == BackendNFTables {
		m.runIgnored(ctx, "nft", "delete", "table", "inet", "nixconnect_session")
		return
	}
	for _, binary := range []string{"iptables", "ip6tables"} {
		removeIPTablesChain(ctx, m, binary)
	}
}

func joinPorts(ports []int) string {
	parts := make([]string, len(ports))
	for index, port := range ports {
		parts[index] = fmt.Sprintf("%d", port)
	}
	return strings.Join(parts, ",")
}

func requireIPv6(ip net.IP) bool { return ip.To4() == nil }

var errNoDisplay = errors.New("netfw: no display")

func (m *Manager) Active() bool {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	return m.active
}

func (m *Manager) Peer() string {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	return m.peer
}

var _ = remote.BasePort
