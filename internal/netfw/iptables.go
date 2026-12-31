package netfw

import (
	"context"
	"net"

	"github.com/ojuny-project/nix-connect/internal/remote"
)

func iptablesBinary(peer net.IP) string {
	if requireIPv6(peer) {
		return "ip6tables"
	}
	return "iptables"
}

func jumpArgs(protocol string, ports []int) []string {
	return []string{"-w", "-p", protocol, "-m", "multiport", "--dports", joinPorts(ports),
		"-m", "comment", "--comment", Comment, "-j", ChainName}
}

func (m *Manager) applyIPTables(ctx context.Context, peer net.IP) error {
	binary := iptablesBinary(peer)
	removeIPTablesChain(ctx, m, binary)
	commands := [][]string{
		{"-w", "-N", ChainName},
		{"-w", "-A", ChainName, "-i", "lo", "-m", "comment", "--comment", Comment, "-j", "ACCEPT"},
		{"-w", "-A", ChainName, "-s", peer.String(), "-p", "tcp", "-m", "multiport", "--dports", joinPorts(remote.StreamTCP), "-j", "ACCEPT"},
		{"-w", "-A", ChainName, "-s", peer.String(), "-p", "udp", "-m", "multiport", "--dports", joinPorts(remote.StreamUDP), "-j", "ACCEPT"},
		{"-w", "-A", ChainName, "-m", "comment", "--comment", Comment, "-j", "DROP"},
		append([]string{"-w", "-I", "INPUT", "1"}, jumpArgs("tcp", remote.TCPPorts)...),
		append([]string{"-w", "-I", "INPUT", "1"}, jumpArgs("udp", remote.UDPPorts)...),
	}
	for _, args := range commands {
		if err := m.run(ctx, binary, args...); err != nil {
			return err
		}
	}
	return nil
}

func removeIPTablesChain(ctx context.Context, m *Manager, binary string) {
	for _, protocol := range []string{"tcp", "udp"} {
		ports := remote.TCPPorts
		if protocol == "udp" {
			ports = remote.UDPPorts
		}
		for attempts := 0; attempts < 4; attempts++ {
			args := append([]string{"-w", "-D", "INPUT"}, jumpArgs(protocol, ports)...)
			if _, err := m.Runner.Run(ctx, "", nil, binary, args...); err != nil {
				break
			}
		}
	}
	m.runIgnored(ctx, binary, "-w", "-F", ChainName)
	m.runIgnored(ctx, binary, "-w", "-X", ChainName)
}
