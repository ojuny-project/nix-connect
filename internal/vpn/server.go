package vpn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ojuny-project/nix-connect/internal/deploy"
)

// ServerConfig configures the nixconnect-vpn server program.
type ServerConfig struct {
	StateDir      string
	Socket        string
	Interface     string
	ListenPort    int
	PublicHost    string
	PublicPort    int
	CIDR          string
	ServerAddress string
	InfoPort      int
	ControlPort   int
	SSHPort       int
	DirectoryPort int
	ExtraTraffic  []TrafficPort
	Runner        deploy.Runner
}

// Server manages the server-side WireGuard interface, peers and local API.
type Server struct {
	Config   ServerConfig
	Wire     *WireGuard
	Firewall *Firewall
	Traffic  []TrafficPort

	mutex          sync.Mutex
	privateKey     string
	publicKey      string
	privateKeyPath string
	peers          map[string]Peer
	ready          bool
}

func NewServer(config ServerConfig) (*Server, error) {
	if config.StateDir == "" {
		return nil, errors.New("vpn: a state directory is required")
	}
	if config.Interface == "" {
		config.Interface = DefaultInterface
	}
	if config.CIDR == "" {
		config.CIDR = DefaultCIDR
	}
	if config.ListenPort == 0 {
		config.ListenPort = DefaultPort
	}
	if config.PublicPort == 0 {
		config.PublicPort = config.ListenPort
	}
	if config.Socket == "" {
		config.Socket = filepath.Join(config.StateDir, "vpn.sock")
	}
	if err := ValidateInterface(config.Interface); err != nil {
		return nil, err
	}
	if err := ValidatePort(config.ListenPort); err != nil {
		return nil, err
	}
	if err := ValidatePort(config.PublicPort); err != nil {
		return nil, err
	}
	if strings.TrimSpace(config.PublicHost) == "" {
		return nil, errors.New("vpn: a public endpoint host is required")
	}
	serverAddress := config.ServerAddress
	if serverAddress == "" {
		var err error
		serverAddress, err = ServerAddress(config.CIDR)
		if err != nil {
			return nil, err
		}
		config.ServerAddress = serverAddress
	}
	if err := ValidateOverlayAddress(config.CIDR, config.ServerAddress); err != nil {
		return nil, err
	}
	traffic, err := DefaultTraffic(config.InfoPort, config.ControlPort, config.SSHPort, config.ExtraTraffic)
	if err != nil {
		return nil, err
	}
	if config.DirectoryPort == 0 {
		config.DirectoryPort = DefaultDirectoryPort
	}
	traffic = append(traffic, TrafficPort{Port: config.DirectoryPort, Protocol: "tcp"})
	traffic, err = ValidateTrafficPorts(traffic)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(config.StateDir, 0o700); err != nil {
		return nil, err
	}
	keyPath := filepath.Join(config.StateDir, "server.key")
	private, public, err := LoadOrCreateKey(keyPath)
	if err != nil {
		return nil, err
	}
	server := &Server{
		Config:         config,
		Traffic:        traffic,
		privateKey:     private,
		publicKey:      public,
		privateKeyPath: keyPath,
		peers:          make(map[string]Peer),
	}
	runner := config.Runner
	if runner == nil {
		runner = deploy.ExecRunner{}
	}
	server.Wire = &WireGuard{Runner: runner, Interface: config.Interface}
	server.Firewall = &Firewall{Runner: runner, Interface: config.Interface, CIDR: config.CIDR, Traffic: traffic}
	if err := server.loadPeers(); err != nil {
		return nil, err
	}
	return server, nil
}

func (s *Server) peersPath() string {
	return filepath.Join(s.Config.StateDir, "peers.json")
}

func (s *Server) loadPeers() error {
	data, err := os.ReadFile(s.peersPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var peers []Peer
	if err := json.Unmarshal(data, &peers); err != nil {
		return fmt.Errorf("vpn: parse peers: %w", err)
	}
	for _, peer := range peers {
		s.peers[peer.ID] = peer
	}
	return nil
}

func (s *Server) savePeersLocked() error {
	peers := make([]Peer, 0, len(s.peers))
	for _, peer := range s.peers {
		peers = append(peers, peer)
	}
	data, err := json.MarshalIndent(peers, "", "  ")
	if err != nil {
		return err
	}
	path := s.peersPath()
	temp := path + ".tmp"
	if err := os.WriteFile(temp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(temp, path)
}

// Start brings up the server interface, firewall, existing peers and local API.
func (s *Server) Start(ctx context.Context) error {
	if err := s.Wire.ApplyServer(ctx, s.privateKeyPath, s.Config.ListenPort, s.Config.CIDR, s.Config.ServerAddress); err != nil {
		return err
	}
	if err := s.Firewall.Apply(ctx); err != nil {
		return err
	}
	s.mutex.Lock()
	peers := make([]Peer, 0, len(s.peers))
	for _, peer := range s.peers {
		peers = append(peers, peer)
	}
	s.mutex.Unlock()
	for _, peer := range peers {
		if err := s.Wire.AddPeer(ctx, peer.PublicKey, peer.Address); err != nil {
			return err
		}
	}
	listener, err := s.listen()
	if err != nil {
		return err
	}
	server := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
		_ = s.Wire.RemoveLink(context.Background())
		_ = s.Firewall.Remove(context.Background())
	}()
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("nixconnect-vpn local API failed", "error", err)
		}
	}()
	s.mutex.Lock()
	s.ready = true
	s.mutex.Unlock()
	return nil
}

func (s *Server) listen() (net.Listener, error) {
	_ = os.Remove(s.Config.Socket)
	if err := os.MkdirAll(filepath.Dir(s.Config.Socket), 0o750); err != nil {
		return nil, err
	}
	listener, err := net.Listen("unix", s.Config.Socket)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(s.Config.Socket, 0o660); err != nil {
		listener.Close()
		return nil, err
	}
	return listener, nil
}

// Handler serves the Unix-socket local API.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, r *http.Request) {
		status, err := s.Status(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, status)
	})
	mux.HandleFunc("GET /v1/peers", func(w http.ResponseWriter, r *http.Request) {
		peers, err := s.ListPeers(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, peers)
	})
	mux.HandleFunc("POST /v1/peers", func(w http.ResponseWriter, r *http.Request) {
		var request AddPeerRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&request); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := s.AddPeer(r.Context(), request); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("DELETE /v1/peers/{id}", func(w http.ResponseWriter, r *http.Request) {
		if err := s.RemovePeer(r.Context(), r.PathValue("id")); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	return mux
}

// AddPeer registers one overlay peer.
func (s *Server) AddPeer(ctx context.Context, request AddPeerRequest) error {
	if strings.TrimSpace(request.ID) == "" {
		return errors.New("vpn: a peer id is required")
	}
	if err := ValidateOverlayAddress(s.Config.CIDR, request.Address); err != nil {
		return err
	}
	if request.Address == s.Config.ServerAddress {
		return errors.New("vpn: the server address is reserved")
	}
	if err := ValidateKey(request.PublicKey); err != nil {
		return fmt.Errorf("vpn: invalid peer public key: %w", err)
	}
	s.mutex.Lock()
	defer s.mutex.Unlock()
	for id, peer := range s.peers {
		if id != request.ID && peer.Address == request.Address {
			return fmt.Errorf("vpn: overlay address %s is already assigned", request.Address)
		}
	}
	if existing, ok := s.peers[request.ID]; ok && existing.PublicKey != request.PublicKey {
		_ = s.Wire.RemovePeer(ctx, existing.PublicKey)
	}
	if err := s.Wire.AddPeer(ctx, request.PublicKey, request.Address); err != nil {
		return err
	}
	s.peers[request.ID] = Peer{
		ID:        request.ID,
		Address:   request.Address,
		PublicKey: request.PublicKey,
	}
	return s.savePeersLocked()
}

// RemovePeer removes one peer by device id.
func (s *Server) RemovePeer(ctx context.Context, id string) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	peer, ok := s.peers[id]
	if !ok {
		return nil
	}
	if err := s.Wire.RemovePeer(ctx, peer.PublicKey); err != nil {
		return err
	}
	delete(s.peers, id)
	return s.savePeersLocked()
}

// ListPeers returns configured peers with live connection state.
func (s *Server) ListPeers(ctx context.Context) ([]Peer, error) {
	live, err := s.Wire.ListPeers(ctx)
	if err != nil && !s.ready {
		return nil, err
	}
	byKey := make(map[string]WireguardPeer, len(live))
	for _, peer := range live {
		byKey[peer.PublicKey] = peer
	}
	s.mutex.Lock()
	defer s.mutex.Unlock()
	now := time.Now().UTC()
	result := make([]Peer, 0, len(s.peers))
	for _, peer := range s.peers {
		if state, ok := byKey[peer.PublicKey]; ok {
			peer.Endpoint = state.Endpoint
			peer.LastHandshake = state.LastHandshake
			peer.Connected = PeerConnected(state, now)
		}
		result = append(result, peer)
	}
	return result, nil
}

// Status returns the local API server status.
func (s *Server) Status(ctx context.Context) (Status, error) {
	peers, err := s.ListPeers(ctx)
	if err != nil {
		return Status{}, err
	}
	return Status{
		Enabled:       s.ready,
		Interface:     s.Config.Interface,
		ListenPort:    s.Config.ListenPort,
		PublicHost:    s.Config.PublicHost,
		PublicPort:    s.Config.PublicPort,
		CIDR:          s.Config.CIDR,
		ServerAddress: s.Config.ServerAddress,
		PublicKey:     s.publicKey,
		Peers:         peers,
		Traffic:       s.Traffic,
	}, nil
}

// PublicKey returns the server WireGuard public key.
func (s *Server) PublicKey() string {
	return s.publicKey
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
