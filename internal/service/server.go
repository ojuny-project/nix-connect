package service

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/ojuny-project/nix-connect/internal/discovery"
	"github.com/ojuny-project/nix-connect/internal/endpoint"
	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/identity"
	"github.com/ojuny-project/nix-connect/internal/info"
	"github.com/ojuny-project/nix-connect/internal/serverdir"
	"github.com/ojuny-project/nix-connect/internal/state"
	"github.com/ojuny-project/nix-connect/internal/vpn"
)

func (s *Service) InitServerMode() {
	if s.ServerDirectory == nil {
		s.ServerDirectory = serverdir.New()
	}
	if s.ClientVPN == nil {
		s.ClientVPN = &vpn.ClientManager{
			Interface: s.Store.Config.Server.VPNInterface,
			StateDir:  s.Store.Dir,
			Runner:    s.EngineRunner,
		}
	}
	if s.VPNServer == nil && strings.TrimSpace(s.Store.Config.Server.VPNSocket) != "" {
		s.VPNServer = vpn.NewClient(s.Store.Config.Server.VPNSocket)
	}
	s.Resolver = &endpoint.Resolver{
		Local: func(id string) (string, info.Payload, bool) {
			peer, ok := s.Registry.Get(id)
			if !ok {
				return "", info.Payload{}, false
			}
			return peer.Address, peer.Payload, true
		},
		Server: func(id string) (string, info.Payload, bool) {
			observation, ok := s.ServerDirectory.GetAny(id)
			if !ok {
				return "", info.Payload{}, false
			}
			return observation.Address, observation.Payload, true
		},
		Connected: s.ServerConnected,
	}
}

func (s *Service) serverContactTTL() time.Duration {
	interval := time.Duration(s.Store.Config.Server.MaintainInterval) * time.Second
	if interval <= 0 {
		interval = 10 * time.Second
	}
	ttl := 3 * interval
	if ttl < 30*time.Second {
		ttl = 30 * time.Second
	}
	return ttl
}

// ServerConnected reports whether the latest server directory fetch is recent.
func (s *Service) ServerConnected() bool {
	s.serverMutex.Lock()
	last := s.serverContact
	s.serverMutex.Unlock()
	return !last.IsZero() && time.Since(last) <= s.serverContactTTL()
}

func (s *Service) markServerContact(at time.Time) {
	s.serverMutex.Lock()
	defer s.serverMutex.Unlock()
	s.serverContact = at
}

func (s *Service) clearServerAssociation(reason string) {
	if s.Store.ServerAssociation.ServerID != "" {
		if s.ServerDirectory != nil {
			s.ServerDirectory.ClearSource(s.Store.ServerAssociation.ServerID)
		}
		_ = s.Store.ClearServerAssociation()
	}
	if s.ClientVPN != nil {
		_ = s.ClientVPN.Remove(context.Background())
	}
	s.markServerContact(time.Time{})
}

func (s *Service) pinnedTLSConfig(expected string) *tls.Config {
	return &tls.Config{
		Certificates:       []tls.Certificate{},
		InsecureSkipVerify: true,
		MinVersion:         tls.VersionTLS13,
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			if len(rawCerts) == 0 {
				return errors.New("service: peer presented no certificate")
			}
			certificate, err := x509.ParseCertificate(rawCerts[0])
			if err != nil {
				return err
			}
			public, ok := certificate.PublicKey.(ed25519.PublicKey)
			if !ok {
				return errors.New("service: peer certificate is not Ed25519")
			}
			if identity.Fingerprint(public) != expected {
				return errors.New("service: peer identity does not match discovery")
			}
			return nil
		},
	}
}

func (s *Service) remoteClientAt(expectedID, address string, port int, management bool) (*httpapi.Client, error) {
	if port <= 0 {
		port = s.Store.Config.ControlPort
	}
	if port <= 0 {
		port = 5061
	}
	tlsConfig := s.pinnedTLSConfig(expectedID)
	certificate, err := s.Store.Identity.TLSCertificate()
	if err != nil {
		return nil, err
	}
	tlsConfig.Certificates = []tls.Certificate{certificate}
	var signersList []ssh.Signer
	if management {
		signersList, err = s.Store.ManagementSigners()
		if err != nil {
			return nil, err
		}
	}
	return httpapi.NewRemoteWithFallback([]string{net.JoinHostPort(address, strconv.Itoa(port))}, tlsConfig, signersList), nil
}

func (s *Service) resolveEndpoint(id string) (endpoint.Result, bool) {
	if s.Resolver == nil {
		s.InitServerMode()
	}
	return s.Resolver.Resolve(id)
}

// ServerDescriptor builds the descriptor served by the server control endpoint.
func (s *Service) ServerDescriptor(ctx context.Context) (vpn.Descriptor, error) {
	if !s.Store.Config.Server.Enable {
		return vpn.Descriptor{}, errors.New("service: server mode is not enabled")
	}
	if s.VPNServer == nil {
		return vpn.Descriptor{}, errors.New("service: the VPN server is not configured")
	}
	status, err := s.VPNServer.Status(ctx)
	if err != nil {
		return vpn.Descriptor{}, err
	}
	if _, ok := s.Store.SelectedKey(); !ok {
		return vpn.Descriptor{}, errors.New("service: the selected management key is missing its private half")
	}
	selected := s.Store.SelectedFingerprint()
	if selected == "" {
		return vpn.Descriptor{}, errors.New("service: no management key is selected")
	}
	traffic := status.Traffic
	if len(traffic) == 0 {
		traffic, err = vpn.DefaultTraffic(s.Store.Config.InfoPort, s.Store.Config.ControlPort, s.Store.Config.SSHPort, s.Store.Config.Server.ExtraTraffic)
		if err != nil {
			return vpn.Descriptor{}, err
		}
		traffic = append(traffic, vpn.TrafficPort{Port: s.Store.Config.Server.DirectoryPort, Protocol: "tcp"})
		traffic, err = vpn.ValidateTrafficPorts(traffic)
		if err != nil {
			return vpn.Descriptor{}, err
		}
	}
	return vpn.Descriptor{
		ServerID:              s.Store.Identity.Fingerprint(),
		ServerIdentityKey:     identity.PublicKeyText(s.Store.Identity.Public),
		PrimaryKeyFingerprint: selected,
		VPNPublicKey:          status.PublicKey,
		EndpointHost:          status.PublicHost,
		EndpointPort:          status.PublicPort,
		CIDR:                  status.CIDR,
		ServerAddress:         status.ServerAddress,
		DirectoryPort:         s.Store.Config.Server.DirectoryPort,
		InfoPort:              s.Store.Config.InfoPort,
		ControlPort:           s.Store.Config.ControlPort,
		SSHPort:               s.Store.Config.SSHPort,
		Traffic:               traffic,
	}, nil
}

// ServerJoin accepts a management-signed VPN join request on a client device.
func (s *Service) ServerJoin(ctx context.Context, request vpn.JoinRequest) (vpn.JoinResponse, error) {
	descriptor := request.Descriptor
	if err := vpn.ValidateDescriptor(descriptor); err != nil {
		return vpn.JoinResponse{}, err
	}
	manager := httpapi.Manager(ctx)
	if manager == "" {
		return vpn.JoinResponse{}, errors.New("service: a management signature is required")
	}
	if manager != descriptor.PrimaryKeyFingerprint {
		return vpn.JoinResponse{}, errors.New("service: join request was not signed with the server primary key")
	}
	if !s.Store.Trust.HasManager(manager) {
		return vpn.JoinResponse{}, errors.New("service: this device does not accept the server primary key")
	}
	if peer := httpapi.Peer(ctx); peer != "" && peer != "local" && peer != descriptor.ServerID {
		return vpn.JoinResponse{}, errors.New("service: join request peer does not match the server identity")
	}
	serverPublic, err := identity.ParsePublic(descriptor.ServerIdentityKey)
	if err != nil {
		return vpn.JoinResponse{}, fmt.Errorf("service: invalid server identity key: %w", err)
	}
	if identity.Fingerprint(serverPublic) != descriptor.ServerID {
		return vpn.JoinResponse{}, errors.New("service: server identity key does not match the server id")
	}
	if err := vpn.ValidateOverlayAddress(descriptor.CIDR, request.Address); err != nil {
		return vpn.JoinResponse{}, err
	}
	if request.Address == descriptor.ServerAddress {
		return vpn.JoinResponse{}, errors.New("service: the server address is reserved")
	}
	existing := s.Store.ServerAssociation
	if existing.ServerID != "" && existing.ServerID != descriptor.ServerID {
		return vpn.JoinResponse{}, errors.New("service: this device is already joined to another server")
	}
	privateKey := existing.ClientPrivateKey
	publicKey := ""
	if existing.ServerID == descriptor.ServerID && privateKey != "" {
		if err := vpn.ValidateKey(privateKey); err == nil {
			publicKey, err = vpn.PublicFromPrivate(privateKey)
			if err != nil {
				publicKey = ""
			}
		}
	}
	if publicKey == "" {
		privateKey, publicKey, err = vpn.GenerateKey()
		if err != nil {
			return vpn.JoinResponse{}, err
		}
	}
	if existing.ServerID != "" && existing.ServerID != descriptor.ServerID && s.ServerDirectory != nil {
		s.ServerDirectory.ClearSource(existing.ServerID)
	}
	association := state.ServerAssociation{
		ServerID:              descriptor.ServerID,
		ServerIdentityKey:     descriptor.ServerIdentityKey,
		PrimaryKeyFingerprint: descriptor.PrimaryKeyFingerprint,
		VPNPublicKey:          descriptor.VPNPublicKey,
		EndpointHost:          descriptor.EndpointHost,
		EndpointPort:          descriptor.EndpointPort,
		OverlayAddress:        request.Address,
		OverlayCIDR:           descriptor.CIDR,
		ServerAddress:         descriptor.ServerAddress,
		DirectoryPort:         descriptor.DirectoryPort,
		InfoPort:              descriptor.InfoPort,
		ControlPort:           descriptor.ControlPort,
		SSHPort:               descriptor.SSHPort,
		Traffic:               descriptor.Traffic,
		ClientPrivateKey:      privateKey,
		JoinedAt:              time.Now().UTC(),
	}
	if err := s.Store.SaveServerAssociation(association); err != nil {
		return vpn.JoinResponse{}, err
	}
	return vpn.JoinResponse{Accepted: true, PublicKey: publicKey}, nil
}

// ServerEnroll lets a manager device holding the server primary management key
// enroll itself as a VPN peer.
func (s *Service) ServerEnroll(ctx context.Context, request vpn.EnrollRequest) (vpn.EnrollResponse, error) {
	if !s.Store.Config.Server.Enable || s.VPNServer == nil {
		return vpn.EnrollResponse{}, errors.New("service: server mode is not enabled")
	}
	deviceID := httpapi.Peer(ctx)
	if deviceID == "" || deviceID == "local" {
		return vpn.EnrollResponse{}, errors.New("service: an authenticated device certificate is required")
	}
	if deviceID == s.Store.Identity.Fingerprint() {
		return vpn.EnrollResponse{}, errors.New("service: a device cannot enroll itself")
	}
	managerLine := strings.TrimSpace(request.ManagerKey)
	public, _, _, _, err := ssh.ParseAuthorizedKey([]byte(managerLine))
	if err != nil {
		return vpn.EnrollResponse{}, errors.New("service: invalid enrollment management key")
	}
	if ssh.FingerprintSHA256(public) != s.Store.SelectedFingerprint() {
		return vpn.EnrollResponse{}, errors.New("service: enrollment key does not match the server primary key")
	}
	if request.Timestamp == 0 {
		return vpn.EnrollResponse{}, errors.New("service: enrollment timestamp is outside the accepted window")
	}
	drift := time.Since(time.Unix(request.Timestamp, 0))
	if drift > httpapi.SignatureWindow || drift < -httpapi.SignatureWindow {
		return vpn.EnrollResponse{}, errors.New("service: enrollment timestamp is outside the accepted window")
	}
	if err := vpn.ValidateKey(request.VPNPublicKey); err != nil {
		return vpn.EnrollResponse{}, fmt.Errorf("service: invalid VPN public key: %w", err)
	}
	rawSignature, err := base64.StdEncoding.DecodeString(request.Signature)
	if err != nil {
		return vpn.EnrollResponse{}, errors.New("service: invalid enrollment signature encoding")
	}
	var signature ssh.Signature
	if err := ssh.Unmarshal(rawSignature, &signature); err != nil {
		return vpn.EnrollResponse{}, errors.New("service: invalid enrollment signature")
	}
	payload := vpn.EnrollPayload(deviceID, request.VPNPublicKey, request.Timestamp)
	if err := public.Verify(payload, &signature); err != nil {
		return vpn.EnrollResponse{}, errors.New("service: enrollment signature is invalid")
	}
	descriptor, err := s.ServerDescriptor(ctx)
	if err != nil {
		return vpn.EnrollResponse{}, err
	}
	status, err := s.VPNServer.Status(ctx)
	if err != nil {
		return vpn.EnrollResponse{}, err
	}
	used := []string{descriptor.ServerAddress}
	address := ""
	for _, peer := range status.Peers {
		used = append(used, peer.Address)
		if peer.ID == deviceID {
			address = peer.Address
		}
	}
	if address == "" {
		address, err = vpn.AllocateAddress(descriptor.CIDR, used)
		if err != nil {
			return vpn.EnrollResponse{}, err
		}
	}
	if err := s.VPNServer.AddPeer(ctx, vpn.AddPeerRequest{ID: deviceID, Address: address, PublicKey: request.VPNPublicKey}); err != nil {
		return vpn.EnrollResponse{}, err
	}
	deviceInfo := info.Payload{}
	localAddress := ""
	if s.Registry != nil {
		if peer, ok := s.Registry.Get(deviceID); ok {
			deviceInfo = peer.Payload
			localAddress = peer.Address
		}
	}
	if s.ServerDirectory != nil {
		if observation, ok := s.ServerDirectory.GetAny(deviceID); ok {
			if deviceInfo.ID == "" {
				deviceInfo = observation.Payload
			}
			if localAddress == "" {
				localAddress = preferredLocalAddress(observation.Payload, observation.Address)
			}
		}
	}
	if err := s.rememberManagerDevice(deviceID, deviceInfo, localAddress, address); err != nil {
		return vpn.EnrollResponse{}, err
	}
	return vpn.EnrollResponse{Descriptor: descriptor, Address: address}, nil
}

// JoinDiscoveredServers auto-enrolls this manager device with a LAN server
// whose primary management key this device holds.
func (s *Service) JoinDiscoveredServers(ctx context.Context) error {
	if !s.Store.Config.Server.ClientEnable || s.Registry == nil {
		return nil
	}
	if s.Store.ServerAssociation.ServerID != "" {
		return nil
	}
	var lastErr error
	for _, peer := range s.Registry.List() {
		peerID := peer.Payload.ID
		if peerID == "" || peerID == s.Store.Identity.Fingerprint() || !hasCapability(peer.Payload.Capabilities, "server") {
			continue
		}
		port := peer.Payload.ControlPort
		if port == 0 {
			port = s.Store.Config.ControlPort
		}
		if port == 0 {
			port = 5061
		}
		certificate, err := s.Store.Identity.TLSCertificate()
		if err != nil {
			lastErr = fmt.Errorf("server descriptor certificate: %w", err)
			continue
		}
		tlsConfig := s.pinnedTLSConfig(peerID)
		tlsConfig.Certificates = []tls.Certificate{certificate}
		client := httpapi.NewRemoteWithFallback([]string{net.JoinHostPort(peer.Address, strconv.Itoa(port))}, tlsConfig, nil)
		descriptorCtx, descriptorCancel := context.WithTimeout(ctx, 3*time.Second)
		descriptor, err := client.ServerDescriptor(descriptorCtx)
		descriptorCancel()
		if err != nil {
			lastErr = fmt.Errorf("server descriptor: %w", err)
			continue
		}
		if err := vpn.ValidateDescriptor(descriptor); err != nil {
			lastErr = fmt.Errorf("server descriptor: %w", err)
			continue
		}
		if descriptor.ServerID != peerID {
			lastErr = errors.New("server descriptor id mismatch")
			continue
		}
		if !s.Store.HasManagementKey(descriptor.PrimaryKeyFingerprint) {
			lastErr = errors.New("server primary key is not held by this device")
			continue
		}
		private, ok := s.Store.ManagementPrivateKey(descriptor.PrimaryKeyFingerprint)
		if !ok {
			lastErr = errors.New("server primary key is unavailable")
			continue
		}
		signer, err := ssh.NewSignerFromKey(private)
		if err != nil {
			lastErr = fmt.Errorf("server primary key signer: %w", err)
			continue
		}
		clientPrivate, clientPublic, err := vpn.GenerateKey()
		if err != nil {
			lastErr = fmt.Errorf("server vpn key: %w", err)
			continue
		}
		timestamp := time.Now().Unix()
		payload := vpn.EnrollPayload(s.Store.Identity.Fingerprint(), clientPublic, timestamp)
		signature, err := signer.Sign(rand.Reader, payload)
		if err != nil {
			lastErr = fmt.Errorf("server enroll signature: %w", err)
			continue
		}
		managerLine := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
		enrollCtx, enrollCancel := context.WithTimeout(ctx, 5*time.Second)
		response, err := client.ServerEnroll(enrollCtx, vpn.EnrollRequest{
			ManagerKey:   managerLine,
			VPNPublicKey: clientPublic,
			Timestamp:    timestamp,
			Signature:    base64.StdEncoding.EncodeToString(ssh.Marshal(signature)),
		})
		enrollCancel()
		if err != nil {
			lastErr = fmt.Errorf("server enroll: %w", err)
			continue
		}
		if response.Address == "" {
			lastErr = errors.New("server enroll returned no address")
			continue
		}
		final := response.Descriptor
		if final.ServerID == "" {
			final = descriptor
		}
		association := state.ServerAssociation{
			ServerID:              final.ServerID,
			ServerIdentityKey:     final.ServerIdentityKey,
			PrimaryKeyFingerprint: final.PrimaryKeyFingerprint,
			VPNPublicKey:          final.VPNPublicKey,
			EndpointHost:          final.EndpointHost,
			EndpointPort:          final.EndpointPort,
			OverlayAddress:        response.Address,
			OverlayCIDR:           final.CIDR,
			ServerAddress:         final.ServerAddress,
			DirectoryPort:         final.DirectoryPort,
			InfoPort:              final.InfoPort,
			ControlPort:           final.ControlPort,
			SSHPort:               final.SSHPort,
			Traffic:               final.Traffic,
			ClientPrivateKey:      clientPrivate,
			JoinedAt:              time.Now().UTC(),
		}
		if err := s.Store.SaveServerAssociation(association); err != nil {
			lastErr = fmt.Errorf("server association: %w", err)
			continue
		}
		_ = s.maintainClientVPN(ctx)
		return nil
	}
	return lastErr
}

// ServerRevoke removes the server association after a signed revoke request.
func (s *Service) ServerRevoke(ctx context.Context, request vpn.RevokeRequest) error {
	manager := httpapi.Manager(ctx)
	if manager == "" {
		return errors.New("service: a management signature is required")
	}
	existing := s.Store.ServerAssociation
	if existing.ServerID == "" {
		return nil
	}
	if request.ServerID != "" && request.ServerID != existing.ServerID {
		return errors.New("service: revoke server id does not match the association")
	}
	if manager != existing.PrimaryKeyFingerprint && !s.Store.Trust.HasManager(manager) {
		return errors.New("service: management key is not authorized")
	}
	s.clearServerAssociation(request.Reason)
	return nil
}

func (s *Service) clientVPNConfig(association state.ServerAssociation) (vpn.ClientConfig, error) {
	traffic := association.Traffic
	if len(traffic) == 0 {
		var err error
		traffic, err = vpn.DefaultTraffic(s.Store.Config.InfoPort, s.Store.Config.ControlPort, s.Store.Config.SSHPort, s.Store.Config.Server.ExtraTraffic)
		if err != nil {
			return vpn.ClientConfig{}, err
		}
	}
	interfaceName := s.Store.Config.Server.VPNInterface
	if interfaceName == "" {
		interfaceName = vpn.DefaultInterface
	}
	return vpn.ClientConfig{
		Interface:       interfaceName,
		StateDir:        s.Store.Dir,
		PrivateKey:      association.ClientPrivateKey,
		Address:         association.OverlayAddress,
		CIDR:            association.OverlayCIDR,
		ServerPublicKey: association.VPNPublicKey,
		EndpointHost:    association.EndpointHost,
		EndpointPort:    association.EndpointPort,
		Traffic:         traffic,
	}, nil
}

func (s *Service) maintainClientVPN(ctx context.Context) error {
	association := s.Store.ServerAssociation
	if association.ServerID == "" {
		if s.ClientVPN != nil {
			return s.ClientVPN.Remove(ctx)
		}
		s.markServerContact(time.Time{})
		return nil
	}
	if !s.Store.HasManagementKey(association.PrimaryKeyFingerprint) && !s.Store.Trust.HasManager(association.PrimaryKeyFingerprint) {
		s.clearServerAssociation("server primary key is no longer accepted")
		return nil
	}
	config, err := s.clientVPNConfig(association)
	if err != nil {
		return err
	}
	if s.ClientVPN != nil {
		return s.ClientVPN.Apply(ctx, config)
	}
	return nil
}

func (s *Service) checkServerKey(ctx context.Context) error {
	association := s.Store.ServerAssociation
	if association.ServerID == "" {
		return nil
	}
	port := association.ControlPort
	if port <= 0 {
		port = s.Store.Config.ControlPort
	}
	tlsConfig := s.pinnedTLSConfig(association.ServerID)
	certificate, err := s.Store.Identity.TLSCertificate()
	if err != nil {
		return err
	}
	tlsConfig.Certificates = []tls.Certificate{certificate}
	address := net.JoinHostPort(association.ServerAddress, strconv.Itoa(port))
	client := httpapi.NewRemoteWithFallback([]string{address}, tlsConfig, nil)
	checkCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	descriptor, err := client.ServerDescriptor(checkCtx)
	if err != nil {
		return err
	}
	if descriptor.ServerID != association.ServerID || descriptor.PrimaryKeyFingerprint != association.PrimaryKeyFingerprint {
		s.clearServerAssociation("server primary key changed or server identity mismatch")
		return errors.New("service: server primary key changed")
	}
	return nil
}

// FetchServerDirectory fetches and verifies the signed server directory.
func (s *Service) FetchServerDirectory(ctx context.Context) error {
	association := s.Store.ServerAssociation
	if association.ServerID == "" {
		return nil
	}
	if association.DirectoryPort <= 0 {
		return errors.New("service: server association has no directory port")
	}
	serverPublic, err := identity.ParsePublic(association.ServerIdentityKey)
	if err != nil {
		return err
	}
	url := fmt.Sprintf("http://%s%s", net.JoinHostPort(association.ServerAddress, strconv.Itoa(association.DirectoryPort)), serverdir.Path)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 3 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("service: directory status %d", response.StatusCode)
	}
	var snapshot serverdir.Snapshot
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&snapshot); err != nil {
		return err
	}
	if err := serverdir.VerifySnapshot(snapshot, serverPublic); err != nil {
		return err
	}
	if snapshot.ServerID != "" && snapshot.ServerID != association.ServerID {
		return errors.New("service: directory server id mismatch")
	}
	now := time.Now().UTC()
	if s.ServerDirectory == nil {
		s.ServerDirectory = serverdir.New()
	}
	for _, entry := range snapshot.Entries {
		payload, err := serverdir.DecodeEntry(entry)
		if err != nil {
			return err
		}
		s.ServerDirectory.UpsertRaw(association.ServerID, payload, entry.Info, entry.Address, entry.LastSeen)
	}
	s.ServerDirectory.Prune(s.DiscoveryTTL)
	s.markServerContact(now)
	return nil
}

// RefreshServerDirectory probes connected VPN peers and stores observations.
func (s *Service) RefreshServerDirectory(ctx context.Context) error {
	if s.VPNServer == nil || s.ServerDirectory == nil {
		return nil
	}
	status, err := s.VPNServer.Status(ctx)
	if err != nil {
		return err
	}
	source := s.Store.Identity.Fingerprint()
	for _, peer := range status.Peers {
		if !peer.Connected {
			continue
		}
		infoPort := s.Store.Config.InfoPort
		if infoPort <= 0 {
			infoPort = 5060
		}
		url := fmt.Sprintf("http://%s%s", net.JoinHostPort(peer.Address, strconv.Itoa(infoPort)), discovery.InfoPath)
		probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		request, err := http.NewRequestWithContext(probeCtx, http.MethodGet, url, nil)
		if err != nil {
			cancel()
			continue
		}
		response, err := (&http.Client{Timeout: 2 * time.Second}).Do(request)
		if err != nil {
			cancel()
			continue
		}
		data, readErr := io.ReadAll(io.LimitReader(response.Body, 64<<10))
		response.Body.Close()
		cancel()
		if readErr != nil || response.StatusCode != http.StatusOK {
			continue
		}
		payload, err := info.Decode(data)
		if err != nil {
			continue
		}
		if peer.ID != "" && payload.ID != peer.ID {
			continue
		}
		s.ServerDirectory.UpsertRaw(source, payload, string(data), peer.Address, time.Now().UTC())
		if s.Store.IsManagerDevice(payload.ID) {
			_ = s.rememberManagerDevice(payload.ID, payload, preferredLocalAddress(payload, peer.Address), peer.Address)
		}
	}
	s.ServerDirectory.Prune(s.DiscoveryTTL)
	return nil
}

func preferredLocalAddress(payload info.Payload, vpnAddress string) string {
	for _, address := range payload.Addresses {
		ip := net.ParseIP(address)
		if ip == nil || ip.To4() == nil || ip.IsLoopback() {
			continue
		}
		if vpnAddress != "" && address == vpnAddress {
			continue
		}
		return address
	}
	return ""
}

func (s *Service) rememberManagerDevice(id string, payload info.Payload, localAddress, vpnAddress string) error {
	record, _ := s.Store.ManagerDevice(id)
	record.Fingerprint = id
	if payload.ID != "" {
		record.Hostname = payload.Hostname
		record.Model = payload.Model
		record.Kind = payload.Kind
		record.SSHPort = payload.SSHPort
		record.ControlPort = payload.ControlPort
		record.WebGUI = payload.WebGUI
		record.WebGUIPort = payload.WebGUIPort
		record.ServerWeb = payload.ServerWeb
		record.ServerWebPort = payload.ServerWebPort
		record.Registered = payload.Registered
		record.Capabilities = append([]string(nil), payload.Capabilities...)
		record.Job = payload.Job
		record.LastSeen = time.Now().UTC()
		if localAddress == "" {
			localAddress = preferredLocalAddress(payload, vpnAddress)
		}
	}
	if localAddress != "" {
		record.LocalAddress = localAddress
	}
	if vpnAddress != "" {
		record.VPNAddress = vpnAddress
	}
	if record.Address == "" {
		switch {
		case record.LocalAddress != "":
			record.Address = record.LocalAddress
		case record.VPNAddress != "":
			record.Address = record.VPNAddress
		}
	} else if record.LocalAddress != "" {
		record.Address = record.LocalAddress
	}
	if record.LastSeen.IsZero() {
		record.LastSeen = time.Now().UTC()
	}
	return s.Store.SaveManagerDevice(record)
}

// ServerDirectorySnapshot builds the signed snapshot served over VPN.
func (s *Service) ServerDirectorySnapshot(ctx context.Context) (serverdir.Snapshot, error) {
	if s.ServerDirectory == nil {
		return serverdir.Snapshot{}, errors.New("service: server directory is not available")
	}
	source := s.Store.Identity.Fingerprint()
	observations := s.ServerDirectory.List(source)
	entries := make([]serverdir.Entry, 0, len(observations))
	for _, observation := range observations {
		if observation.Info == "" {
			continue
		}
		entries = append(entries, serverdir.Entry{
			ID:       observation.Payload.ID,
			Address:  observation.Address,
			Info:     observation.Info,
			LastSeen: observation.LastSeen,
		})
	}
	snapshot := serverdir.Snapshot{
		Version:   serverdir.Version,
		ServerID:  s.Store.Identity.Fingerprint(),
		Timestamp: time.Now().Unix(),
		Entries:   entries,
	}
	if err := serverdir.SignSnapshot(&snapshot, s.Store.Identity.Private); err != nil {
		return serverdir.Snapshot{}, err
	}
	return snapshot, nil
}

// ServerDirectoryHandler serves the signed directory endpoint.
func (s *Service) ServerDirectoryHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+serverdir.Path, func(w http.ResponseWriter, r *http.Request) {
		snapshot, err := s.ServerDirectorySnapshot(r.Context())
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(snapshot)
	})
	return mux
}

// JoinDiscoveredTargets invites LAN devices manageable with the selected key.
func (s *Service) JoinDiscoveredTargets(ctx context.Context) error {
	if !s.Store.Config.Server.Enable || s.VPNServer == nil || s.Registry == nil {
		return nil
	}
	status, err := s.VPNServer.Status(ctx)
	if err != nil {
		return err
	}
	descriptor, err := s.ServerDescriptor(ctx)
	if err != nil {
		return err
	}
	selectedKey, err := s.Store.SelectedAuthorizedKey()
	if err != nil {
		return err
	}
	existing := make(map[string]bool, len(status.Peers))
	used := make([]string, 0, len(status.Peers)+1)
	used = append(used, descriptor.ServerAddress)
	for _, peer := range status.Peers {
		if peer.Connected {
			existing[peer.ID] = true
		}
		used = append(used, peer.Address)
	}
	for _, peer := range s.Registry.List() {
		id := peer.Payload.ID
		if id == "" || id == s.Store.Identity.Fingerprint() || existing[id] {
			continue
		}
		client, err := s.remoteClient(id)
		if err != nil {
			continue
		}
		checkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		response, err := client.PairCheck(checkCtx, httpapi.PairCheckRequest{ManagerKey: selectedKey})
		cancel()
		if err != nil || !response.Accepted {
			continue
		}
		if !s.Store.Trust.HasTarget(id) {
			_ = s.recordTarget(id)
		}
		address, err := vpn.AllocateAddress(descriptor.CIDR, used)
		if err != nil {
			return err
		}
		joinCtx, joinCancel := context.WithTimeout(ctx, 5*time.Second)
		joined, err := client.ServerJoin(joinCtx, id, vpn.JoinRequest{Descriptor: descriptor, Address: address})
		joinCancel()
		if err != nil || !joined.Accepted || joined.PublicKey == "" {
			continue
		}
		if err := s.VPNServer.AddPeer(ctx, vpn.AddPeerRequest{ID: id, Address: address, PublicKey: joined.PublicKey}); err != nil {
			continue
		}
		used = append(used, address)
		existing[id] = true
	}
	return nil
}

// RevalidateServerPeers checks whether each VPN peer still accepts the selected key.
func (s *Service) RevalidateServerPeers(ctx context.Context) error {
	if !s.Store.Config.Server.Enable || s.VPNServer == nil {
		return nil
	}
	status, err := s.VPNServer.Status(ctx)
	if err != nil {
		return err
	}
	selectedKey, err := s.Store.SelectedAuthorizedKey()
	if err != nil {
		return err
	}
	for _, peer := range status.Peers {
		if !peer.Connected {
			continue
		}
		client, err := s.remoteClientAt(peer.ID, peer.Address, 0, true)
		if err != nil {
			continue
		}
		checkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		response, err := client.PairCheck(checkCtx, httpapi.PairCheckRequest{ManagerKey: selectedKey})
		cancel()
		if err != nil {
			continue
		}
		if response.Accepted {
			continue
		}
		revokeCtx, revokeCancel := context.WithTimeout(ctx, 5*time.Second)
		_ = client.ServerRevoke(revokeCtx, peer.ID, vpn.RevokeRequest{ServerID: s.Store.Identity.Fingerprint(), Reason: "not managed with selected key"})
		revokeCancel()
		_ = s.VPNServer.RemovePeer(ctx, peer.ID)
	}
	return nil
}

// MaintainServer runs one client/server maintenance cycle.
func (s *Service) MaintainServer(ctx context.Context) {
	association := s.Store.ServerAssociation
	if association.ServerID != "" {
		if !s.Store.HasManagementKey(association.PrimaryKeyFingerprint) && !s.Store.Trust.HasManager(association.PrimaryKeyFingerprint) {
			s.clearServerAssociation("server primary key is no longer accepted")
		} else {
			if err := s.maintainClientVPN(ctx); err == nil {
				if err := s.checkServerKey(ctx); err == nil {
					_ = s.FetchServerDirectory(ctx)
				}
			}
		}
	} else if s.ClientVPN != nil {
		_ = s.ClientVPN.Remove(ctx)
	}
	if s.Store.Config.Server.ClientEnable && s.Store.ServerAssociation.ServerID == "" {
		_ = s.JoinDiscoveredServers(ctx)
	}
	if s.Store.Config.Server.Enable {
		_ = s.RefreshServerDirectory(ctx)
		_ = s.JoinDiscoveredTargets(ctx)
		_ = s.RevalidateServerPeers(ctx)
	}
}

// RunServerMode runs the server-mode maintenance loop until ctx ends.
func (s *Service) RunServerMode(ctx context.Context) {
	if !s.Store.Config.Server.Enable && !s.Store.Config.Server.ClientEnable && s.Store.ServerAssociation.ServerID == "" {
		return
	}
	interval := time.Duration(s.Store.Config.Server.MaintainInterval) * time.Second
	if interval <= 0 {
		interval = 10 * time.Second
	}
	s.MaintainServer(ctx)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.MaintainServer(ctx)
		}
	}
}
