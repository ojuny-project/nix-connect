package vpn

import (
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
)

const (
	DefaultInterface     = "nixconnect0"
	DefaultPort          = 51820
	DefaultCIDR          = "10.250.0.0/24"
	DefaultDirectoryPort = 5062
	DefaultKeepalive     = 25
)

// TrafficPort is one protocol-aware port in the nix-connect traffic allowlist.
type TrafficPort struct {
	Port     int    `json:"port"`
	Protocol string `json:"protocol"`
}

// Peer is one server-side overlay peer.
type Peer struct {
	ID            string    `json:"id"`
	Address       string    `json:"address"`
	PublicKey     string    `json:"publicKey"`
	Endpoint      string    `json:"endpoint,omitempty"`
	LastHandshake time.Time `json:"lastHandshake,omitempty"`
	Connected     bool      `json:"connected"`
}

// Status is the server-side VPN status.
type Status struct {
	Enabled       bool          `json:"enabled"`
	Interface     string        `json:"interface"`
	ListenPort    int           `json:"listenPort"`
	PublicHost    string        `json:"publicHost,omitempty"`
	PublicPort    int           `json:"publicPort,omitempty"`
	CIDR          string        `json:"cidr"`
	ServerAddress string        `json:"serverAddress"`
	PublicKey     string        `json:"publicKey"`
	Peers         []Peer        `json:"peers,omitempty"`
	Traffic       []TrafficPort `json:"traffic,omitempty"`
}

// Descriptor is the signed-server identity and VPN connection description.
type Descriptor struct {
	ServerID              string        `json:"serverId"`
	ServerIdentityKey     string        `json:"serverIdentityKey"`
	PrimaryKeyFingerprint string        `json:"primaryKeyFingerprint"`
	VPNPublicKey          string        `json:"vpnPublicKey"`
	EndpointHost          string        `json:"endpointHost"`
	EndpointPort          int           `json:"endpointPort"`
	CIDR                  string        `json:"cidr"`
	ServerAddress         string        `json:"serverAddress"`
	DirectoryPort         int           `json:"directoryPort"`
	InfoPort              int           `json:"infoPort"`
	ControlPort           int           `json:"controlPort"`
	SSHPort               int           `json:"sshPort"`
	Traffic               []TrafficPort `json:"traffic,omitempty"`
}

// JoinRequest is sent by the server to a managed LAN client.
type JoinRequest struct {
	Descriptor Descriptor `json:"descriptor"`
	Address    string     `json:"address"`
}

// JoinResponse is returned by the client after accepting a join request.
type JoinResponse struct {
	Accepted  bool   `json:"accepted"`
	PublicKey string `json:"publicKey,omitempty"`
	Error     string `json:"error,omitempty"`
}

// RevokeRequest asks a client to leave the VPN.
type RevokeRequest struct {
	ServerID string `json:"serverId"`
	Reason   string `json:"reason,omitempty"`
}

// EnrollRequest lets a device holding the server primary management key enroll
// itself as a VPN peer without being a managed target.
type EnrollRequest struct {
	ManagerKey   string `json:"managerKey"`
	VPNPublicKey string `json:"vpnPublicKey"`
	Timestamp    int64  `json:"timestamp"`
	Signature    string `json:"signature"`
}

// EnrollResponse carries the server descriptor and assigned overlay address.
type EnrollResponse struct {
	Descriptor Descriptor `json:"descriptor"`
	Address    string     `json:"address"`
}

// EnrollPayload returns the canonical bytes signed by a manager device.
func EnrollPayload(deviceID, vpnPublicKey string, timestamp int64) []byte {
	return []byte(fmt.Sprintf("nix-connect-server-enroll-v1\n%s\n%s\n%d", deviceID, vpnPublicKey, timestamp))
}

// AddPeerRequest is the local VPN API request to add or replace a peer.
type AddPeerRequest struct {
	ID        string `json:"id"`
	Address   string `json:"address"`
	PublicKey string `json:"publicKey"`
}

// ValidateTrafficPorts validates and normalizes one traffic list.
func ValidateTrafficPorts(ports []TrafficPort) ([]TrafficPort, error) {
	seen := make(map[string]bool)
	result := make([]TrafficPort, 0, len(ports))
	for _, entry := range ports {
		protocol := strings.ToLower(strings.TrimSpace(entry.Protocol))
		if protocol != "tcp" && protocol != "udp" {
			return nil, fmt.Errorf("vpn: invalid protocol %q", entry.Protocol)
		}
		if entry.Port <= 0 || entry.Port > 65535 {
			return nil, fmt.Errorf("vpn: invalid port %d", entry.Port)
		}
		key := fmt.Sprintf("%s/%d", protocol, entry.Port)
		if seen[key] {
			continue
		}
		seen[key] = true
		result = append(result, TrafficPort{Port: entry.Port, Protocol: protocol})
	}
	return result, nil
}

// ValidateInterface checks the Linux interface name rules used by ip-link.
func ValidateInterface(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("vpn: an interface name is required")
	}
	if len(name) > 15 {
		return errors.New("vpn: the interface name is too long")
	}
	for _, character := range name {
		if (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') ||
			(character >= '0' && character <= '9') || character == '-' || character == '_' || character == '.' {
			continue
		}
		return fmt.Errorf("vpn: invalid interface name %q", name)
	}
	return nil
}

// ValidatePort checks a TCP or UDP port.
func ValidatePort(port int) error {
	if port <= 0 || port > 65535 {
		return fmt.Errorf("vpn: invalid port %d", port)
	}
	return nil
}

// ValidateDescriptor checks the fields a client must authenticate before use.
func ValidateDescriptor(descriptor Descriptor) error {
	if strings.TrimSpace(descriptor.ServerID) == "" {
		return errors.New("vpn: server descriptor has no server id")
	}
	if strings.TrimSpace(descriptor.PrimaryKeyFingerprint) == "" {
		return errors.New("vpn: server descriptor has no primary key")
	}
	if _, err := decodeKey(descriptor.VPNPublicKey); err != nil {
		return fmt.Errorf("vpn: invalid server public key: %w", err)
	}
	if strings.TrimSpace(descriptor.EndpointHost) == "" {
		return errors.New("vpn: server descriptor has no endpoint host")
	}
	if err := ValidatePort(descriptor.EndpointPort); err != nil {
		return err
	}
	if _, err := ParseCIDR(descriptor.CIDR); err != nil {
		return err
	}
	if net.ParseIP(descriptor.ServerAddress) == nil {
		return fmt.Errorf("vpn: invalid server address %q", descriptor.ServerAddress)
	}
	if descriptor.DirectoryPort != 0 {
		if err := ValidatePort(descriptor.DirectoryPort); err != nil {
			return err
		}
	}
	return nil
}
