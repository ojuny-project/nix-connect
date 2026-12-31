package netfw

import (
	"context"
	"fmt"
	"net"

	"github.com/ojuny-project/nix-connect/internal/remote"
)

func nftPortSet(ports []int) string {
	return "{ " + joinPorts(ports) + " }"
}

func (m *Manager) applyNFTables(ctx context.Context, peer net.IP) error {
	m.runIgnored(ctx, "nft", "delete", "table", "inet", "nixconnect_session")
	commands := [][]string{
		{"add", "table", "inet", "nixconnect_session"},
		{"add", "chain", "inet", "nixconnect_session", "input", "{", "type", "filter", "hook", "input", "priority", "filter", "-", "10", ";", "policy", "accept", ";", "}"},
		{"add", "rule", "inet", "nixconnect_session", "input", "iif", "lo", "accept"},
	}
	source := "ip"
	if requireIPv6(peer) {
		source = "ip6"
	}
	commands = append(commands,
		[]string{"add", "rule", "inet", "nixconnect_session", "input", source, "saddr", peer.String(), "tcp", "dport", nftPortSet(remote.StreamTCP), "accept"},
		[]string{"add", "rule", "inet", "nixconnect_session", "input", source, "saddr", peer.String(), "udp", "dport", nftPortSet(remote.StreamUDP), "accept"},
		[]string{"add", "rule", "inet", "nixconnect_session", "input", "tcp", "dport", nftPortSet(remote.TCPPorts), "drop"},
		[]string{"add", "rule", "inet", "nixconnect_session", "input", "udp", "dport", nftPortSet(remote.UDPPorts), "drop"},
	)
	for _, args := range commands {
		if err := m.run(ctx, "nft", args...); err != nil {
			return fmt.Errorf("netfw: nftables rule failed: %w", err)
		}
	}
	return nil
}
