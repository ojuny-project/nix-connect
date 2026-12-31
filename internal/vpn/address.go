package vpn

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
)

// ParseCIDR parses and validates an IPv4 overlay CIDR.
func ParseCIDR(value string) (netip.Prefix, error) {
	prefix, err := netip.ParsePrefix(strings.TrimSpace(value))
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("vpn: invalid CIDR %q: %w", value, err)
	}
	if !prefix.Addr().Is4() {
		return netip.Prefix{}, fmt.Errorf("vpn: only IPv4 overlay CIDRs are supported: %q", value)
	}
	prefix = prefix.Masked()
	if prefix.Bits() > 30 {
		return netip.Prefix{}, fmt.Errorf("vpn: overlay CIDR %q is too small", value)
	}
	return prefix, nil
}

// ServerAddress returns the first usable overlay address for a CIDR.
func ServerAddress(cidr string) (string, error) {
	prefix, err := ParseCIDR(cidr)
	if err != nil {
		return "", err
	}
	return prefix.Addr().Next().String(), nil
}

// AllocateAddress returns the next unused overlay host address.
func AllocateAddress(cidr string, used []string) (string, error) {
	prefix, err := ParseCIDR(cidr)
	if err != nil {
		return "", err
	}
	occupied := make(map[string]bool, len(used)+2)
	occupied[prefix.Addr().String()] = true
	occupied[prefix.Addr().Next().String()] = true
	last := lastAddress(prefix)
	occupied[last.String()] = true
	for _, value := range used {
		address, err := netip.ParseAddr(strings.TrimSpace(value))
		if err != nil {
			continue
		}
		occupied[address.String()] = true
	}
	address := prefix.Addr().Next().Next()
	for address.IsValid() && prefix.Contains(address) && address != last {
		if !occupied[address.String()] {
			return address.String(), nil
		}
		address = address.Next()
	}
	return "", errors.New("vpn: the overlay CIDR has no free addresses")
}

// ValidateOverlayAddress checks that address is a usable host in cidr.
func ValidateOverlayAddress(cidr, address string) error {
	prefix, err := ParseCIDR(cidr)
	if err != nil {
		return err
	}
	parsed, err := netip.ParseAddr(strings.TrimSpace(address))
	if err != nil || !parsed.Is4() {
		return fmt.Errorf("vpn: invalid overlay address %q", address)
	}
	if !prefix.Contains(parsed) {
		return fmt.Errorf("vpn: overlay address %q is outside %s", address, cidr)
	}
	if parsed == prefix.Addr() || parsed == lastAddress(prefix) {
		return fmt.Errorf("vpn: overlay address %q is not a host address", address)
	}
	return nil
}

func lastAddress(prefix netip.Prefix) netip.Addr {
	bits := prefix.Bits()
	if bits == 0 || bits > 32 {
		return netip.Addr{}
	}
	raw := prefix.Addr().As4()
	value := uint32(raw[0])<<24 | uint32(raw[1])<<16 | uint32(raw[2])<<8 | uint32(raw[3])
	hostBits := 32 - bits
	mask := uint32(0xffffffff) << hostBits
	value = (value & mask) | ^mask
	return netip.AddrFrom4([4]byte{byte(value >> 24), byte(value >> 16), byte(value >> 8), byte(value)})
}

// CIDROverlaps reports whether cidr overlaps any local interface prefix.
func CIDROverlaps(cidr string) (bool, error) {
	prefix, err := ParseCIDR(cidr)
	if err != nil {
		return false, err
	}
	interfaces, err := net.Interfaces()
	if err != nil {
		return false, nil
	}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, address := range addresses {
			ip, network, err := net.ParseCIDR(address.String())
			if err != nil || ip.To4() == nil {
				continue
			}
			ones, _ := network.Mask.Size()
			local := netip.PrefixFrom(netip.AddrFrom4([4]byte{ip.To4()[0], ip.To4()[1], ip.To4()[2], ip.To4()[3]}), ones).Masked()
			if local.Overlaps(prefix) {
				return true, nil
			}
		}
	}
	return false, nil
}
