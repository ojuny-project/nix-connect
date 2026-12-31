package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/ojuny-project/nix-connect/internal/vpn"
)

type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }

func (s *stringList) Set(value string) error {
	*s = append(*s, value)
	return nil
}

type trafficList []vpn.TrafficPort

func (t *trafficList) String() string { return "" }

func (t *trafficList) Set(value string) error {
	protocol, portText, ok := strings.Cut(strings.TrimSpace(value), ":")
	if !ok {
		protocol, portText, ok = strings.Cut(strings.TrimSpace(value), "/")
	}
	if !ok {
		return fmt.Errorf("expected protocol:port, got %q", value)
	}
	port, err := strconv.Atoi(strings.TrimSpace(portText))
	if err != nil {
		return fmt.Errorf("invalid port in %q", value)
	}
	*t = append(*t, vpn.TrafficPort{Port: port, Protocol: strings.ToLower(strings.TrimSpace(protocol))})
	return nil
}

func main() {
	if err := run(); err != nil {
		slog.Error("nix-connect VPN server failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		stateDir      = flag.String("state-dir", "/var/lib/nix-connect-server/vpn", "VPN server state directory")
		socket        = flag.String("socket", "/run/nix-connect/vpn.sock", "local VPN API socket")
		interfaceName = flag.String("interface", vpn.DefaultInterface, "WireGuard interface")
		listenPort    = flag.Int("port", vpn.DefaultPort, "WireGuard UDP listen port")
		publicHost    = flag.String("public-host", "", "advertised public hostname or address")
		publicPort    = flag.Int("public-port", 0, "advertised public UDP port, defaults to --port")
		cidr          = flag.String("cidr", vpn.DefaultCIDR, "overlay IPv4 CIDR")
		serverAddress = flag.String("server-address", "", "overlay server address, defaults to first host in CIDR")
		infoPort      = flag.Int("info-port", 5060, "nix-connect info port")
		controlPort   = flag.Int("control-port", 5061, "nix-connect control port")
		sshPort       = flag.Int("ssh-port", 22, "nix-connect SSH port")
		directoryPort = flag.Int("directory-port", vpn.DefaultDirectoryPort, "nix-connect directory port")
		extra         trafficList
	)
	flag.Var(&extra, "extra-traffic", "extra allowlist entry protocol:port, repeatable")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	server, err := vpn.NewServer(vpn.ServerConfig{
		StateDir:      *stateDir,
		Socket:        *socket,
		Interface:     *interfaceName,
		ListenPort:    *listenPort,
		PublicHost:    *publicHost,
		PublicPort:    *publicPort,
		CIDR:          *cidr,
		ServerAddress: *serverAddress,
		InfoPort:      *infoPort,
		ControlPort:   *controlPort,
		SSHPort:       *sshPort,
		DirectoryPort: *directoryPort,
		ExtraTraffic:  extra,
	})
	if err != nil {
		return err
	}
	if err := server.Start(ctx); err != nil {
		return err
	}
	<-ctx.Done()
	return nil
}
