package vpn

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/ojuny-project/nix-connect/internal/deploy"
)

const handshakeWindow = 3 * time.Minute

type WireGuard struct {
	Runner    deploy.Runner
	Interface string
}

func (w *WireGuard) runner() deploy.Runner {
	if w.Runner != nil {
		return w.Runner
	}
	return deploy.ExecRunner{}
}

func (w *WireGuard) run(ctx context.Context, name string, args ...string) (string, error) {
	if err := ValidateInterface(w.Interface); err != nil {
		return "", err
	}
	return w.runner().Run(ctx, "", nil, name, args...)
}

func (w *WireGuard) runIgnored(ctx context.Context, name string, args ...string) {
	_, _ = w.runner().Run(ctx, "", nil, name, args...)
}

// RemoveLink deletes the WireGuard interface if it exists.
func (w *WireGuard) RemoveLink(ctx context.Context) error {
	if err := ValidateInterface(w.Interface); err != nil {
		return err
	}
	w.runIgnored(ctx, "ip", "link", "del", "dev", w.Interface)
	return nil
}

func (w *WireGuard) ensureLink(ctx context.Context) error {
	if _, err := w.run(ctx, "ip", "link", "show", "dev", w.Interface); err == nil {
		return nil
	}
	_, err := w.run(ctx, "ip", "link", "add", "dev", w.Interface, "type", "wireguard")
	if err != nil {
		return fmt.Errorf("vpn: create interface %s: %w", w.Interface, err)
	}
	return nil
}

// ApplyClient creates a clean client interface with overlay-only routing.
func (w *WireGuard) ApplyClient(ctx context.Context, privateKeyPath, address, cidr, serverPublicKey, endpointHost string, endpointPort int) error {
	if err := ValidateOverlayAddress(cidr, address); err != nil {
		return err
	}
	prefix, err := ParseCIDR(cidr)
	if err != nil {
		return err
	}
	if prefix.Bits() == 0 {
		return errors.New("vpn: a default route is not allowed")
	}
	if err := ValidateKey(serverPublicKey); err != nil {
		return fmt.Errorf("vpn: invalid server public key: %w", err)
	}
	if strings.TrimSpace(endpointHost) == "" || net.ParseIP(strings.TrimSpace(endpointHost)) == nil && !validHostname(endpointHost) {
		return fmt.Errorf("vpn: invalid endpoint host %q", endpointHost)
	}
	if err := ValidatePort(endpointPort); err != nil {
		return err
	}
	if err := w.RemoveLink(ctx); err != nil {
		return err
	}
	if err := w.ensureLink(ctx); err != nil {
		return err
	}
	endpoint := net.JoinHostPort(strings.TrimSpace(endpointHost), strconv.Itoa(endpointPort))
	if _, err := w.run(ctx, "wg", "set", w.Interface,
		"private-key", privateKeyPath,
		"peer", serverPublicKey,
		"endpoint", endpoint,
		"allowed-ips", prefix.String(),
		"persistent-keepalive", strconv.Itoa(DefaultKeepalive),
	); err != nil {
		return fmt.Errorf("vpn: configure client peer: %w", err)
	}
	if _, err := w.run(ctx, "ip", "addr", "replace", address+"/32", "dev", w.Interface); err != nil {
		return fmt.Errorf("vpn: assign client address: %w", err)
	}
	if _, err := w.run(ctx, "ip", "link", "set", "dev", w.Interface, "up"); err != nil {
		return fmt.Errorf("vpn: bring client interface up: %w", err)
	}
	if _, err := w.run(ctx, "ip", "route", "replace", prefix.String(), "dev", w.Interface); err != nil {
		return fmt.Errorf("vpn: add overlay route: %w", err)
	}
	return nil
}

// ApplyServer creates a clean server interface and enables overlay forwarding.
func (w *WireGuard) ApplyServer(ctx context.Context, privateKeyPath string, listenPort int, cidr, serverAddress string) error {
	if err := ValidateOverlayAddress(cidr, serverAddress); err != nil {
		return err
	}
	prefix, err := ParseCIDR(cidr)
	if err != nil {
		return err
	}
	if err := ValidatePort(listenPort); err != nil {
		return err
	}
	if err := w.RemoveLink(ctx); err != nil {
		return err
	}
	if err := w.ensureLink(ctx); err != nil {
		return err
	}
	if _, err := w.run(ctx, "wg", "set", w.Interface,
		"private-key", privateKeyPath,
		"listen-port", strconv.Itoa(listenPort),
	); err != nil {
		return fmt.Errorf("vpn: configure server interface: %w", err)
	}
	address := fmt.Sprintf("%s/%d", serverAddress, prefix.Bits())
	if _, err := w.run(ctx, "ip", "addr", "replace", address, "dev", w.Interface); err != nil {
		return fmt.Errorf("vpn: assign server address: %w", err)
	}
	if _, err := w.run(ctx, "ip", "link", "set", "dev", w.Interface, "up"); err != nil {
		return fmt.Errorf("vpn: bring server interface up: %w", err)
	}
	if _, err := w.run(ctx, "sysctl", "-w", "net.ipv4.ip_forward=1"); err != nil {
		return fmt.Errorf("vpn: enable IPv4 forwarding: %w", err)
	}
	return nil
}

// AddPeer adds or replaces one server peer.
func (w *WireGuard) AddPeer(ctx context.Context, publicKey, address string) error {
	if err := ValidateKey(publicKey); err != nil {
		return fmt.Errorf("vpn: invalid peer public key: %w", err)
	}
	if net.ParseIP(address) == nil {
		return fmt.Errorf("vpn: invalid peer address %q", address)
	}
	_, err := w.run(ctx, "wg", "set", w.Interface, "peer", publicKey, "allowed-ips", address+"/32")
	if err != nil {
		return fmt.Errorf("vpn: add peer: %w", err)
	}
	return nil
}

// RemovePeer removes a server peer by public key.
func (w *WireGuard) RemovePeer(ctx context.Context, publicKey string) error {
	if err := ValidateKey(publicKey); err != nil {
		return fmt.Errorf("vpn: invalid peer public key: %w", err)
	}
	_, err := w.run(ctx, "wg", "set", w.Interface, "peer", publicKey, "remove")
	if err != nil {
		return fmt.Errorf("vpn: remove peer: %w", err)
	}
	return nil
}

// WireguardPeer is one parsed `wg show dump` peer row.
type WireguardPeer struct {
	PublicKey     string
	Endpoint      string
	AllowedIPs    string
	LastHandshake time.Time
}

// ListPeers parses `wg show <interface> dump`.
func (w *WireGuard) ListPeers(ctx context.Context) ([]WireguardPeer, error) {
	output, err := w.run(ctx, "wg", "show", w.Interface, "dump")
	if err != nil {
		return nil, err
	}
	return ParseDump(output), nil
}

func ParseDump(output string) []WireguardPeer {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) < 2 {
		return nil
	}
	result := make([]WireguardPeer, 0, len(lines)-1)
	for _, line := range lines[1:] {
		fields := strings.Split(strings.TrimSpace(line), "\t")
		if len(fields) < 5 {
			continue
		}
		peer := WireguardPeer{
			PublicKey:  fields[0],
			Endpoint:   fields[2],
			AllowedIPs: fields[3],
		}
		if peer.Endpoint == "(none)" {
			peer.Endpoint = ""
		}
		if handshake, err := strconv.ParseInt(fields[4], 10, 64); err == nil && handshake > 0 {
			peer.LastHandshake = time.Unix(handshake, 0).UTC()
		}
		result = append(result, peer)
	}
	return result
}

// PeerConnected reports whether a handshake is recent enough.
func PeerConnected(peer WireguardPeer, now time.Time) bool {
	if peer.LastHandshake.IsZero() {
		return false
	}
	return now.Sub(peer.LastHandshake) <= handshakeWindow
}

func FirstAllowedAddress(value string) string {
	for _, part := range strings.Split(value, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if addr, err := netip.ParseAddr(part); err == nil {
			return addr.String()
		}
		if prefix, err := netip.ParsePrefix(part); err == nil {
			return prefix.Addr().String()
		}
	}
	return ""
}

func validHostname(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 253 {
		return false
	}
	for _, character := range value {
		if (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') ||
			(character >= '0' && character <= '9') || character == '-' || character == '.' {
			continue
		}
		return false
	}
	return true
}
