package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ojuny-project/nix-connect/internal/agent"
	"github.com/ojuny-project/nix-connect/internal/consent"
	"github.com/ojuny-project/nix-connect/internal/discovery"
	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/info"
	"github.com/ojuny-project/nix-connect/internal/jobs"
	"github.com/ojuny-project/nix-connect/internal/pairing"
	"github.com/ojuny-project/nix-connect/internal/registry"
	"github.com/ojuny-project/nix-connect/internal/service"
	"github.com/ojuny-project/nix-connect/internal/state"
	"github.com/ojuny-project/nix-connect/internal/vpn"
)

const version = "0.1.0"

type stringList []string

func (s *stringList) String() string {
	return strings.Join(*s, ",")
}

func (s *stringList) Set(value string) error {
	*s = append(*s, value)
	return nil
}

// writeConsoleBanner records the identity where the console and the login
// shell can read it without a control socket or a running daemon.
func writeConsoleBanner(stateDir, hostname, model, fingerprint, shortID string) error {
	lines := []string{
		"",
		"nix-connect deploy target",
		"  Hostname:  " + hostname,
	}
	if model != "" {
		lines = append(lines, "  Model:     "+model)
	}
	lines = append(lines,
		"  Device ID: "+shortID,
		"  Full ID:   "+fingerprint,
		"",
	)
	return os.WriteFile(filepath.Join(stateDir, "console-banner"), []byte(strings.Join(lines, "\n")+"\n"), 0o644)
}

func main() {
	if err := run(); err != nil {
		slog.Error("nix-connect failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		stateDir         = flag.String("state-dir", "/var/lib/nix-connect", "state directory")
		infoPort         = flag.Int("info-port", 0, "public info port")
		controlPort      = flag.Int("control-port", 0, "mTLS control port")
		socketPath       = flag.String("socket", "/run/nix-connect/control.sock", "local control socket")
		agentSocket      = flag.String("agent-socket", "/run/nix-connect/agent.sock", "administration ssh-agent socket")
		kind             = flag.String("kind", "", "device kind: installed or live")
		discoveryAuto    = flag.Bool("discovery-auto", true, "discover the local subnet")
		discoveryRanges  stringList
		discoveryEvery   = flag.Int("discovery-interval", 60, "discovery interval in seconds")
		discoveryTimeout = flag.Int("discovery-timeout", 2, "probe timeout in seconds")
		discoveryWorkers = flag.Int("discovery-workers", 64, "discovery worker count")
		pamService       = flag.String("pam-service", "", "PAM service name")
		account          = flag.String("account", "", "default account")
		sshUser          = flag.String("ssh-user", "", "default SSH user")
		sshPort          = flag.Int("ssh-port", 0, "default SSH port")
		webGUI           = flag.Bool("web-gui", false, "advertise an enabled nix-web-gui")
		webGUIPort       = flag.Int("web-gui-port", 0, "nix-web-gui port")
		serverWeb        = flag.Bool("server-web", false, "advertise an enabled nix-connect server web UI")
		serverWebPort    = flag.Int("server-web-port", 0, "nix-connect server web UI port")
		magicEnabled     = flag.Bool("magic-rollback", true, "enable magic rollback")
		magicMode        = flag.String("magic-mode", "", "magic rollback mode: automatic or manual")
		magicAuto        = flag.Int("magic-auto-timeout", 0, "automatic confirmation timeout")
		magicManual      = flag.Int("magic-manual-timeout", 0, "manual confirmation timeout")
		authorizedKeys   = flag.String("authorized-keys-file", "", "file sshd reads for accepted management keys")
		remoteEnabled    = flag.Bool("remote", false, "enable remote sessions with Sunshine and Moonlight")
		remoteClipboard  = flag.Bool("remote-clipboard", true, "enable remote clipboard sync")
		remoteAutoAccept = flag.Bool("remote-auto-accept-cast", false, "accept cast requests without a local prompt")
		remoteIdle       = flag.Int("remote-idle-timeout", 120, "remote session idle timeout in seconds")
		remoteCapture    = flag.String("remote-capture", "kms", "Sunshine capture backend")
		remoteOutput     = flag.String("remote-output", "", "Sunshine output name")
		remoteHelper     = flag.String("remote-helper", "", "path to nixconnect-session")
		remoteSunshine   = flag.String("remote-sunshine", "", "path to the Sunshine capability wrapper")
		remoteMoonlight  = flag.String("remote-moonlight", "", "path to Moonlight")
		remoteChooser    = flag.String("remote-chooser", "", "path to wlr-chooser for multi-output selection")
		remoteXdotool    = flag.String("remote-xdotool", "", "path to xdotool for receiver window focus")
		remoteXprop      = flag.String("remote-xprop", "", "path to xprop for gamescope receiver focus")
		remoteFontconfig = flag.String("remote-fontconfig-lib", "", "libfontconfig directory for wlr-chooser fonts")
		serverMode       = flag.Bool("server-mode", false, "enable server mode on this node")
		vpnClient        = flag.Bool("vpn-client", false, "auto-join a discovered nix-connect server VPN")
		vpnSocket        = flag.String("vpn-socket", "", "local nixconnect-vpn socket")
		vpnInterface     = flag.String("vpn-interface", "", "server-mode WireGuard interface")
		directoryPort    = flag.Int("server-directory-port", 0, "server-mode directory port")
		extraTraffic     stringList
		showVersion      = flag.Bool("version", false, "print the version")
	)
	flag.Var(&discoveryRanges, "discovery-range", "CIDR range to scan, repeatable")
	flag.Var(&extraTraffic, "vpn-extra-traffic", "extra server-mode traffic entry protocol:port, repeatable")
	flag.Parse()

	if *showVersion {
		fmt.Println(version)
		return nil
	}

	store, err := state.Open(*stateDir)
	if err != nil {
		return err
	}
	config := store.Config
	if *kind != "" {
		config.Kind = *kind
	}
	if *infoPort > 0 {
		config.InfoPort = *infoPort
	}
	if *controlPort > 0 {
		config.ControlPort = *controlPort
	}
	if *pamService != "" {
		config.PAMService = *pamService
	}
	if *account != "" {
		config.Account = *account
	}
	if *sshUser != "" {
		config.SSHUser = *sshUser
	}
	if *sshPort > 0 {
		config.SSHPort = *sshPort
	}
	config.WebGUI = *webGUI
	if *webGUIPort > 0 {
		config.WebGUIPort = *webGUIPort
	}
	config.ServerWeb = *serverWeb
	if *serverWebPort > 0 {
		config.ServerWebPort = *serverWebPort
	}
	if config.ServerWeb && config.ServerWebPort <= 0 {
		config.ServerWebPort = 8788
	}
	config.MagicRollback.Enable = *magicEnabled
	if *magicMode != "" {
		config.MagicRollback.Mode = *magicMode
	}
	if *magicAuto > 0 {
		config.MagicRollback.AutomaticTimeout = *magicAuto
	}
	if *magicManual > 0 {
		config.MagicRollback.ManualTimeout = *magicManual
	}
	config.Discovery.Auto = *discoveryAuto
	if len(discoveryRanges) > 0 {
		config.Discovery.Ranges = discoveryRanges
	}
	config.Discovery.Interval = *discoveryEvery
	config.Discovery.Timeout = *discoveryTimeout
	config.Discovery.Workers = *discoveryWorkers
	config.Remote.Enable = *remoteEnabled
	config.Remote.Clipboard = *remoteClipboard
	config.Remote.AutoAcceptCast = *remoteAutoAccept
	if *remoteIdle > 0 {
		config.Remote.IdleTimeout = *remoteIdle
	}
	config.Remote.Capture = *remoteCapture
	config.Remote.Output = *remoteOutput
	config.Server.Enable = *serverMode
	config.Server.ClientEnable = *vpnClient
	if *vpnSocket != "" {
		config.Server.VPNSocket = *vpnSocket
	}
	if *vpnInterface != "" {
		config.Server.VPNInterface = *vpnInterface
	}
	if *directoryPort > 0 {
		config.Server.DirectoryPort = *directoryPort
	}
	if len(extraTraffic) > 0 {
		entries := make([]vpn.TrafficPort, 0, len(extraTraffic))
		for _, value := range extraTraffic {
			entry, err := parseTraffic(value)
			if err != nil {
				return err
			}
			entries = append(entries, entry)
		}
		if _, err := vpn.ValidateTrafficPorts(entries); err != nil {
			return err
		}
		config.Server.ExtraTraffic = entries
	}
	if *authorizedKeys != "" {
		config.AuthorizedKeysFile = *authorizedKeys
	}
	config.Normalize()
	store.Config = config
	if err := store.SetAuthorizedKeysFile(config.AuthorizedKeysFile); err != nil {
		return err
	}
	if err := store.SaveConfig(); err != nil {
		return err
	}

	hostname, err := os.Hostname()
	if err != nil {
		hostname = "unknown"
	}
	model := service.ModelName()
	if err := writeConsoleBanner(*stateDir, hostname, model, store.Identity.Fingerprint(), store.Identity.ShortID()); err != nil {
		slog.Warn("cannot write the console banner", "error", err)
	}

	agentServer, err := agent.Start(*agentSocket, store.ManagementPrivateKeys())
	if err != nil {
		fallback := filepath.Join(*stateDir, "agent.sock")
		agentServer, err = agent.Start(fallback, store.ManagementPrivateKeys())
		if err != nil {
			return err
		}
		*agentSocket = fallback
	}
	defer agentServer.Close()

	jobManager, err := jobs.New(filepath.Join(*stateDir, "jobs"))
	if err != nil {
		return err
	}
	peerRegistry := registry.New()
	pairingManager := pairing.New(store.Identity.Fingerprint())
	gate := consent.New(store.Config.PAMService)
	discoveryInterval := time.Duration(store.Config.Discovery.Interval) * time.Second
	discoveryTTL := discoveryInterval + 2*time.Duration(store.Config.Discovery.Timeout)*time.Second + 30*time.Second
	if discoveryTTL < 2*time.Minute {
		discoveryTTL = 2 * time.Minute
	}

	core := &service.Service{
		Store:               store,
		JobManager:          jobManager,
		Registry:            peerRegistry,
		Pairing:             pairingManager,
		Gate:                gate,
		AgentSocket:         *agentSocket,
		Version:             version,
		Model:               model,
		DiscoveryTTL:        discoveryTTL,
		RemoteHelper:        *remoteHelper,
		RemoteSunshine:      *remoteSunshine,
		RemoteMoonlight:     *remoteMoonlight,
		RemoteChooser:       *remoteChooser,
		RemoteXdotool:       *remoteXdotool,
		RemoteXprop:         *remoteXprop,
		RemoteFontconfigLib: *remoteFontconfig,
	}
	core.DeployFunc = core.RunDeploy
	core.UpdateFunc = core.RunUpdate
	core.ConfirmFunc = core.VerifyActivation
	core.ISOFunc = core.RunISO
	core.PublishFunc = core.RunPublish
	core.PushFunc = core.RunPush
	core.SyncAgent = agentServer.Sync
	core.InitServerMode()
	core.RepairLocalCheckoutOwnership()
	for _, job := range jobManager.List() {
		if job.State == jobs.StateActivating || job.State == jobs.StateAwaitingConfirmation || job.State == jobs.StateConfirming {
			go func(job jobs.Job) {
				_ = core.ResumeActivation(context.Background(), job)
			}(job)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	core.CleanupRemote(context.Background())

	infoHandler := func(w http.ResponseWriter, r *http.Request) {
		current := hostname
		if value, err := os.Hostname(); err == nil && value != "" {
			current = value
		}
		payload := buildInfo(store, jobManager, current, model, version)
		data, err := payload.Encode(store.Identity.Private)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write(data)
	}
	infoMux := http.NewServeMux()
	infoMux.HandleFunc("GET "+discovery.InfoPath, infoHandler)
	infoServer := &http.Server{
		Addr:              fmt.Sprintf(":%d", store.Config.InfoPort),
		Handler:           infoMux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		if err := infoServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("info server failed", "error", err)
		}
	}()

	localServer := httpapi.NewServer(core, slog.Default())
	controlServer := httpapi.NewServer(core, slog.Default())

	go func() {
		if err := localServer.ServeLocal(ctx, *socketPath); err != nil {
			slog.Error("local control socket failed", "error", err)
		}
	}()

	certificate, err := store.Identity.TLSCertificate()
	if err != nil {
		return err
	}
	go func() {
		if err := controlServer.ServeTLS(ctx, fmt.Sprintf(":%d", store.Config.ControlPort), certificate, nil); err != nil {
			slog.Error("control plane failed", "error", err)
		}
	}()

	if store.Config.Server.Enable && store.Config.Server.DirectoryPort > 0 {
		directoryServer := &http.Server{
			Addr:              fmt.Sprintf(":%d", store.Config.Server.DirectoryPort),
			Handler:           core.ServerDirectoryHandler(),
			ReadHeaderTimeout: 5 * time.Second,
		}
		go func() {
			if err := directoryServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				slog.Error("server directory failed", "error", err)
			}
		}()
	}
	go core.RunServerMode(ctx)

	ranges, err := discovery.ParseRanges(store.Config.Discovery.Ranges)
	if err != nil {
		return err
	}
	prober := &discovery.Prober{
		Ranges:            ranges,
		Auto:              store.Config.Discovery.Auto,
		ExcludeInterfaces: []string{store.Config.Server.VPNInterface},
		Port:              store.Config.InfoPort,
		Timeout:           time.Duration(store.Config.Discovery.Timeout) * time.Second,
		Workers:           store.Config.Discovery.Workers,
		SelfID:            store.Identity.Fingerprint(),
		Registry:          peerRegistry,
		Logger:            slog.Default(),
		TTL:               discoveryTTL,
	}
	core.ScanFunc = prober.ScanAndPrune
	go prober.Run(ctx, time.Duration(store.Config.Discovery.Interval)*time.Second)
	go func() {
		core.ReconcileTargets(ctx)
		ticker := time.NewTicker(discoveryInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				core.ReconcileTargets(ctx)
			}
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = infoServer.Shutdown(shutdownCtx)
	return nil
}

func buildInfo(store *state.Store, manager *jobs.Manager, hostname, model, version string) info.Payload {
	capabilities := []string{"ssh", "deploy", "update"}
	if store.Config.MagicRollback.Enable {
		capabilities = append(capabilities, "magic-rollback")
	}
	if store.Config.Remote.Enable {
		capabilities = append(capabilities, "remote")
	}
	if store.Config.Server.Enable {
		capabilities = append(capabilities, "server")
	}
	jobState := ""
	for _, job := range manager.List() {
		if job.State == jobs.StateInstalling || job.State == jobs.StateActivating ||
			job.State == jobs.StateAwaitingConfirmation || job.State == jobs.StatePreparing {
			jobState = string(job.State)
			break
		}
	}
	return info.Payload{
		ID:            store.Identity.Fingerprint(),
		Version:       info.Version,
		Hostname:      hostname,
		Model:         model,
		Account:       store.Config.Account,
		Kind:          store.Config.Kind,
		Addresses:     localAddresses(),
		SSHPort:       store.Config.SSHPort,
		ControlPort:   store.Config.ControlPort,
		WebGUI:        store.Config.WebGUI,
		WebGUIPort:    store.Config.WebGUIPort,
		ServerWeb:     store.Config.ServerWeb,
		ServerWebPort: store.Config.ServerWebPort,
		Registered:    store.Registration.Registered(),
		Capabilities:  capabilities,
		Job:           jobState,
		Daemon:        version,
		Timestamp:     time.Now().Unix(),
		PublicKey:     store.Identity.Public,
	}
}

func parseTraffic(value string) (vpn.TrafficPort, error) {
	protocol, portText, ok := strings.Cut(strings.TrimSpace(value), ":")
	if !ok {
		protocol, portText, ok = strings.Cut(strings.TrimSpace(value), "/")
	}
	if !ok {
		return vpn.TrafficPort{}, fmt.Errorf("vpn-extra-traffic: expected protocol:port, got %q", value)
	}
	port, err := strconv.Atoi(strings.TrimSpace(portText))
	if err != nil {
		return vpn.TrafficPort{}, fmt.Errorf("vpn-extra-traffic: invalid port %q", value)
	}
	return vpn.TrafficPort{Port: port, Protocol: strings.ToLower(strings.TrimSpace(protocol))}, nil
}

func localAddresses() []string {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	result := make([]string, 0, 4)
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, address := range addresses {
			ip, _, err := net.ParseCIDR(address.String())
			if err != nil || ip.To4() == nil || ip.IsLoopback() {
				continue
			}
			result = append(result, ip.String())
		}
	}
	return result
}
