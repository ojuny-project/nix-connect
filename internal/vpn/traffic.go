package vpn

import (
	"fmt"

	"github.com/ojuny-project/nix-connect/internal/remote"
)

// DefaultTraffic returns the nix-connect allowlist: daemon ports, SSH and the
// remote control/remote casting ports declared by the remote package.
func DefaultTraffic(infoPort, controlPort, sshPort int, extra []TrafficPort) ([]TrafficPort, error) {
	entries := []TrafficPort{
		{Port: infoPort, Protocol: "tcp"},
		{Port: controlPort, Protocol: "tcp"},
		{Port: sshPort, Protocol: "tcp"},
	}
	for _, port := range remote.TCPPorts {
		entries = append(entries, TrafficPort{Port: port, Protocol: "tcp"})
	}
	for _, port := range remote.UDPPorts {
		entries = append(entries, TrafficPort{Port: port, Protocol: "udp"})
	}
	entries = append(entries, extra...)
	return ValidateTrafficPorts(entries)
}

// PortsByProtocol splits a traffic list into TCP and UDP port slices.
func PortsByProtocol(ports []TrafficPort) (tcp []int, udp []int) {
	for _, entry := range ports {
		switch entry.Protocol {
		case "tcp":
			tcp = append(tcp, entry.Port)
		case "udp":
			udp = append(udp, entry.Port)
		}
	}
	return tcp, udp
}

// TrafficText returns a compact textual description used in descriptors.
func TrafficText(ports []TrafficPort) string {
	tcp, udp := PortsByProtocol(ports)
	return fmt.Sprintf("tcp:%v udp:%v", tcp, udp)
}
