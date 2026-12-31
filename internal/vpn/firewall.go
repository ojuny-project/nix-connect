package vpn

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/ojuny-project/nix-connect/internal/deploy"
)

const firewallTable = "nixconnect_vpn"

type Firewall struct {
	Runner    deploy.Runner
	Interface string
	CIDR      string
	Traffic   []TrafficPort
}

func (f *Firewall) runner() deploy.Runner {
	if f.Runner != nil {
		return f.Runner
	}
	return deploy.ExecRunner{}
}

func (f *Firewall) run(ctx context.Context, args ...string) error {
	_, err := f.runner().Run(ctx, "", nil, "nft", args...)
	return err
}

func (f *Firewall) cleanup(ctx context.Context) {
	_, _ = f.runner().Run(ctx, "", nil, "nft", "delete", "table", "inet", firewallTable)
}

func portSet(ports []int) string {
	parts := make([]string, len(ports))
	for index, port := range ports {
		parts[index] = strconv.Itoa(port)
	}
	return "{ " + strings.Join(parts, ", ") + " }"
}

// Apply installs the overlay input and peer-to-peer forward allowlist.
// The table only filters the VPN interface. It adds no NAT and no LAN route.
func (f *Firewall) Apply(ctx context.Context) error {
	if err := ValidateInterface(f.Interface); err != nil {
		return err
	}
	if _, err := ParseCIDR(f.CIDR); err != nil {
		return err
	}
	tcp, udp := PortsByProtocol(f.Traffic)
	f.cleanup(ctx)
	commands := [][]string{
		{"add", "table", "inet", firewallTable},
		{"add", "chain", "inet", firewallTable, "forward", "{", "type", "filter", "hook", "forward", "priority", "filter", "-", "10", ";", "policy", "accept", ";", "}"},
		{"add", "chain", "inet", firewallTable, "input", "{", "type", "filter", "hook", "input", "priority", "filter", "-", "10", ";", "policy", "accept", ";", "}"},
		{"add", "rule", "inet", firewallTable, "forward", "iifname", f.Interface, "oifname", f.Interface, "ct", "state", "established,related", "accept"},
		{"add", "rule", "inet", firewallTable, "input", "iifname", f.Interface, "ct", "state", "established,related", "accept"},
	}
	if len(tcp) > 0 {
		commands = append(commands,
			[]string{"add", "rule", "inet", firewallTable, "forward", "iifname", f.Interface, "oifname", f.Interface, "tcp", "dport", portSet(tcp), "accept"},
			[]string{"add", "rule", "inet", firewallTable, "input", "iifname", f.Interface, "tcp", "dport", portSet(tcp), "accept"},
		)
	}
	if len(udp) > 0 {
		commands = append(commands,
			[]string{"add", "rule", "inet", firewallTable, "forward", "iifname", f.Interface, "oifname", f.Interface, "udp", "dport", portSet(udp), "accept"},
			[]string{"add", "rule", "inet", firewallTable, "input", "iifname", f.Interface, "udp", "dport", portSet(udp), "accept"},
		)
	}
	commands = append(commands,
		[]string{"add", "rule", "inet", firewallTable, "forward", "iifname", f.Interface, "oifname", f.Interface, "drop"},
		[]string{"add", "rule", "inet", firewallTable, "input", "iifname", f.Interface, "drop"},
	)
	for _, args := range commands {
		if err := f.run(ctx, args...); err != nil {
			return fmt.Errorf("vpn: firewall rule failed: %w", err)
		}
	}
	return nil
}

// Remove deletes the overlay table.
func (f *Firewall) Remove(ctx context.Context) error {
	f.cleanup(ctx)
	return nil
}
