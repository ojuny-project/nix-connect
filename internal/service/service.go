package service

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/ojuny-project/nix-connect/internal/consent"
	"github.com/ojuny-project/nix-connect/internal/deploy"
	"github.com/ojuny-project/nix-connect/internal/endpoint"
	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/identity"
	"github.com/ojuny-project/nix-connect/internal/jobs"
	"github.com/ojuny-project/nix-connect/internal/ojuny"
	"github.com/ojuny-project/nix-connect/internal/pairing"
	"github.com/ojuny-project/nix-connect/internal/registration"
	"github.com/ojuny-project/nix-connect/internal/registry"
	"github.com/ojuny-project/nix-connect/internal/serverdir"
	"github.com/ojuny-project/nix-connect/internal/state"
	"github.com/ojuny-project/nix-connect/internal/trust"
	"github.com/ojuny-project/nix-connect/internal/vpn"
)

const (
	// PanicAction is the polkit action required to remove every manager key.
	PanicAction  = "org.ojuny.nixconnect.panic"
	shareTimeout = 5 * time.Minute
	// liveUnreachable retires a live target that has not answered for this long.
	// A live image gets a new identity on every boot.
	liveUnreachable = 5 * time.Minute
	// remoteProbeTimeout bounds calls to discovered peers that may be offline.
	remoteProbeTimeout = 2 * time.Second
)

type Service struct {
	Store               *state.Store
	JobManager          *jobs.Manager
	Registry            *registry.Registry
	Pairing             *pairing.Manager
	Gate                *consent.Gate
	AgentSocket         string
	Version             string
	Hostname            string
	HostnameFunc        func() string
	Model               string
	Logger              *slog.Logger
	EngineRunner        deploy.Runner
	InstallRoot         string
	PublishRoot         string
	DiscoveryTTL        time.Duration
	RemoteHelper        string
	RemoteSunshine      string
	RemoteMoonlight     string
	RemoteChooser       string
	RemoteXdotool       string
	RemoteXprop         string
	RemoteFontconfigLib string

	DeployFunc  func(ctx context.Context, jobID, targetID string, request httpapi.DeployRequest) error
	UpdateFunc  func(ctx context.Context, jobID, targetID string, request httpapi.UpdateRequest) error
	ISOFunc     func(ctx context.Context, jobID string, request httpapi.ISORequest) error
	PublishFunc func(ctx context.Context, jobID string, request httpapi.PublishRequest) error
	PushFunc    func(ctx context.Context, jobID string) error
	ConfirmFunc func(ctx context.Context, job jobs.Job) error
	ScanFunc    func(ctx context.Context) int
	SyncAgent   func(keys []ed25519.PrivateKey) error

	remoteMutex sync.Mutex
	remoteJobs  map[string]remoteJob
	remotePairs map[string]remotePair

	shareMutex sync.Mutex
	shares     map[string]shareSession

	sessionMutex  sync.Mutex
	activeSession *activeRemoteSession

	ServerDirectory *serverdir.Store
	VPNServer       *vpn.Client
	ClientVPN       *vpn.ClientManager
	Resolver        *endpoint.Resolver

	serverMutex   sync.Mutex
	serverContact time.Time
}

type remoteJob struct {
	TargetID string `json:"targetId"`
	JobID    string `json:"jobId"`
}

type remotePair struct {
	TargetID string
	Code     string
	Expires  time.Time
}

type shareSession struct {
	ID          string
	Fingerprint string
	PublicKey   string
	Code        string
	Expires     time.Time
}

func (s *Service) Status(ctx context.Context) httpapi.Status {
	managed := s.requireManager(ctx) == nil
	s.pruneDiscovery()
	record := s.Store.Registration
	if !managed {
		record = registration.Record{}
	}
	if managed && record.Registered() && record.BranchAuto {
		record.Branch = s.registrationBranch(ctx, record)
	}
	return httpapi.Status{
		ID:            s.Store.Identity.Fingerprint(),
		ShortID:       s.Store.Identity.ShortID(),
		Hostname:      s.hostname(),
		Model:         s.model(),
		InfoPort:      s.Store.Config.InfoPort,
		ControlPort:   s.Store.Config.ControlPort,
		Account:       s.Store.Config.Account,
		Peers:         s.Registry.Count(),
		SelectedKey:   s.Store.SelectedFingerprint(),
		Managers:      len(s.Store.Trust.ListManagers()),
		Targets:       len(s.Store.Trust.ListTargets()),
		Registration:  record,
		MagicRollback: s.Store.Config.MagicRollback,
	}
}

func (s *Service) vpnDevicePeers(ctx context.Context) map[string]vpn.Peer {
	result := make(map[string]vpn.Peer)
	if !s.Store.Config.Server.Enable || s.VPNServer == nil {
		return result
	}
	statusCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	status, err := s.VPNServer.Status(statusCtx)
	if err != nil {
		return result
	}
	for _, peer := range status.Peers {
		if peer.ID != "" {
			result[peer.ID] = peer
		}
	}
	return result
}

func (s *Service) Devices(ctx context.Context) []httpapi.Device {
	s.pruneDiscovery()
	result := []httpapi.Device{{
		ID:            s.Store.Identity.Fingerprint(),
		ShortID:       s.Store.Identity.ShortID(),
		Hostname:      s.hostname(),
		Model:         s.model(),
		Address:       "127.0.0.1",
		Kind:          s.Store.Config.Kind,
		SSHPort:       s.Store.Config.SSHPort,
		WebGUI:        s.Store.Config.WebGUI,
		WebGUIPort:    s.Store.Config.WebGUIPort,
		Server:        s.Store.Config.Server.Enable,
		ServerWeb:     s.Store.Config.ServerWeb,
		ServerWebPort: s.Store.Config.ServerWebPort,
		Remote:        s.Store.Config.Remote.Enable,
		Registered:    s.Store.Registration.Registered(),
		Managed:       true,
		Self:          true,
		Online:        true,
	}}
	seen := map[string]bool{s.Store.Identity.Fingerprint(): true}
	localPeers := make(map[string]registry.Peer)
	for _, peer := range s.Registry.List() {
		localPeers[peer.Payload.ID] = peer
	}
	localIDs := make([]string, 0, len(localPeers))
	for id := range localPeers {
		localIDs = append(localIDs, id)
	}
	sort.Strings(localIDs)
	for _, id := range localIDs {
		peer := localPeers[id]
		seen[id] = true
		device := httpapi.Device{
			ID:            peer.Payload.ID,
			ShortID:       shortID(peer.Payload.ID),
			Hostname:      peer.Payload.Hostname,
			Model:         peer.Payload.Model,
			Address:       peer.Address,
			Kind:          peer.Payload.Kind,
			Job:           peer.Payload.Job,
			SSHPort:       peer.Payload.SSHPort,
			WebGUI:        peer.Payload.WebGUI,
			WebGUIPort:    peer.Payload.WebGUIPort,
			Server:        hasCapability(peer.Payload.Capabilities, "server"),
			ServerWeb:     peer.Payload.ServerWeb,
			ServerWebPort: peer.Payload.ServerWebPort,
			Remote:        hasCapability(peer.Payload.Capabilities, "remote"),
			Registered:    peer.Payload.Registered,
			Managed:       s.Store.Trust.HasTarget(peer.Payload.ID),
			Manager:       s.Store.IsManagerDevice(peer.Payload.ID),
			Online:        true,
			LastSeen:      peer.LastSeen,
			LocalAddress:  peer.Address,
		}
		if resolved, ok := s.resolveEndpoint(id); ok {
			device.Address = resolved.Address
			device.AddressSource = resolved.Source
			device.ServerDiscovered = resolved.ServerDiscovered
			device.LocalAddress = resolved.LocalAddress
			device.VPNAddress = resolved.VPNAddress
			device.Fallback = resolved.Fallback
		}
		result = append(result, device)
	}
	if s.ServerDirectory != nil && (s.ServerConnected() || s.Store.Config.Server.Enable) {
		for _, observation := range s.ServerDirectory.ListAll() {
			id := observation.Payload.ID
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			device := httpapi.Device{
				ID:               id,
				ShortID:          shortID(id),
				Hostname:         observation.Payload.Hostname,
				Model:            observation.Payload.Model,
				Address:          observation.Address,
				Kind:             observation.Payload.Kind,
				Job:              observation.Payload.Job,
				SSHPort:          observation.Payload.SSHPort,
				WebGUI:           observation.Payload.WebGUI,
				WebGUIPort:       observation.Payload.WebGUIPort,
				Server:           hasCapability(observation.Payload.Capabilities, "server"),
				ServerWeb:        observation.Payload.ServerWeb,
				ServerWebPort:    observation.Payload.ServerWebPort,
				Remote:           hasCapability(observation.Payload.Capabilities, "remote"),
				Registered:       observation.Payload.Registered,
				Managed:          s.Store.Trust.HasTarget(id),
				Manager:          s.Store.IsManagerDevice(id),
				Online:           true,
				LastSeen:         observation.LastSeen,
				AddressSource:    endpoint.SourceServer,
				ServerDiscovered: true,
				LocalAddress:     preferredLocalAddress(observation.Payload, observation.Address),
				VPNAddress:       observation.Address,
			}
			if resolved, ok := s.resolveEndpoint(id); ok {
				device.Address = resolved.Address
				device.AddressSource = resolved.Source
				device.ServerDiscovered = resolved.ServerDiscovered
				if resolved.LocalAddress != "" {
					device.LocalAddress = resolved.LocalAddress
				}
				device.VPNAddress = resolved.VPNAddress
				device.Fallback = resolved.Fallback
			}
			result = append(result, device)
		}
	}
	for _, target := range s.Store.Trust.ListTargets() {
		if seen[target.Fingerprint] {
			continue
		}
		seen[target.Fingerprint] = true
		result = append(result, httpapi.Device{
			ID:       target.Fingerprint,
			ShortID:  shortID(target.Fingerprint),
			Hostname: target.Hostname,
			Model:    target.Model,
			Address:  target.Address,
			Managed:  true,
			Manager:  s.Store.IsManagerDevice(target.Fingerprint),
			Online:   false,
		})
	}
	for _, record := range s.Store.ListManagerDevices() {
		if seen[record.Fingerprint] {
			continue
		}
		seen[record.Fingerprint] = true
		address := record.LocalAddress
		source := endpoint.SourceLocal
		if address == "" {
			address = record.VPNAddress
			source = endpoint.SourceServer
		}
		if address == "" {
			address = record.Address
		}
		result = append(result, httpapi.Device{
			ID:               record.Fingerprint,
			ShortID:          shortID(record.Fingerprint),
			Hostname:         record.Hostname,
			Model:            record.Model,
			Address:          address,
			Kind:             record.Kind,
			Job:              record.Job,
			SSHPort:          record.SSHPort,
			WebGUI:           record.WebGUI,
			WebGUIPort:       record.WebGUIPort,
			Server:           hasCapability(record.Capabilities, "server"),
			ServerWeb:        record.ServerWeb,
			ServerWebPort:    record.ServerWebPort,
			Remote:           hasCapability(record.Capabilities, "remote"),
			Registered:       record.Registered,
			Managed:          s.Store.Trust.HasTarget(record.Fingerprint),
			Manager:          true,
			Online:           false,
			LastSeen:         record.LastSeen,
			AddressSource:    source,
			ServerDiscovered: record.VPNAddress != "",
			LocalAddress:     record.LocalAddress,
			VPNAddress:       record.VPNAddress,
		})
	}
	vpnPeers := s.vpnDevicePeers(ctx)
	for index := range result {
		peer, ok := vpnPeers[result[index].ID]
		if !ok {
			continue
		}
		if peer.Address != "" {
			result[index].VPNAddress = peer.Address
			if result[index].Address == "" {
				result[index].Address = peer.Address
				result[index].AddressSource = endpoint.SourceServer
				result[index].ServerDiscovered = true
			}
		}
		if peer.Connected {
			result[index].Online = true
			if peer.LastHandshake.After(result[index].LastSeen) {
				result[index].LastSeen = peer.LastHandshake
			}
		}
	}
	sort.Slice(result[1:], func(i, j int) bool {
		left := result[1+i]
		right := result[1+j]
		if left.Hostname == right.Hostname {
			if left.Model == right.Model {
				return left.ID < right.ID
			}
			return left.Model < right.Model
		}
		return left.Hostname < right.Hostname
	})
	return result
}

func (s *Service) pruneDiscovery() {
	if s.DiscoveryTTL <= 0 || s.Registry == nil {
		return
	}
	s.Registry.Prune(s.DiscoveryTTL)
	if s.Store.Trust.PruneLiveTargets(time.Now(), liveUnreachable) {
		_ = s.Store.SaveTrust()
	}
}

func (s *Service) ScanDiscovery(ctx context.Context) int {
	if err := s.requireLocal(ctx); err != nil || s.ScanFunc == nil {
		return 0
	}
	count := s.ScanFunc(ctx)
	s.pruneDiscovery()
	return count
}

func (s *Service) Register(ctx context.Context, id string, request httpapi.RegisterRequest) error {
	id = s.resolveDevice(id)
	if err := s.requireManager(ctx); err != nil {
		return err
	}
	if id != s.Store.Identity.Fingerprint() {
		client, err := s.remoteClient(id)
		if err != nil {
			return err
		}
		return client.Register(ctx, id, request)
	}
	account := request.Account
	if account == "" {
		account = s.Store.Config.Account
	}
	if err := s.authorize(ctx, account, request.Password); err != nil {
		return err
	}
	if request.Repository == "" || request.Branch == "" || request.Host == "" {
		return errors.New("service: repository, branch and host are required")
	}
	user := request.SSHUser
	if user == "" {
		user = s.Store.Config.SSHUser
	}
	port := request.SSHPort
	if port == 0 {
		port = s.Store.Config.SSHPort
	}
	record := stateRegistration(request.Repository, request.Branch, request.Host, user, port, account)
	record.LocalPath = s.Store.Registration.LocalPath
	s.Store.Registration = record
	s.Store.Registration.EnableUpdates()
	return s.Store.SaveRegistration()
}

func (s *Service) Unregister(ctx context.Context, id string, password string) error {
	id = s.resolveDevice(id)
	if err := s.requireManager(ctx); err != nil {
		return err
	}
	if id != s.Store.Identity.Fingerprint() {
		client, err := s.remoteClient(id)
		if err != nil {
			return err
		}
		return client.Unregister(ctx, id, password)
	}
	if err := s.authorize(ctx, s.Store.Config.Account, password); err != nil {
		return err
	}
	s.Store.Registration = registration.Record{}
	return s.Store.SaveRegistration()
}

func (s *Service) ResetRegistration(ctx context.Context) error {
	if err := s.requireLocal(ctx); err != nil {
		return err
	}
	if !s.Store.Registration.Registered() {
		return errors.New("service: device is not registered")
	}
	s.Store.Registration.DisableUpdates("no-commit")
	return s.Store.SaveRegistration()
}

func (s *Service) Keys(ctx context.Context) []httpapi.KeyInfo {
	if err := s.requireLocal(ctx); err != nil {
		return nil
	}
	return s.Store.ManagementKeys()
}

func (s *Service) SelectKey(ctx context.Context, fingerprint string) error {
	if err := s.requireLocal(ctx); err != nil {
		return err
	}
	if err := s.Store.SelectManagementKey(fingerprint); err != nil {
		return err
	}
	if err := s.syncAgent(); err != nil {
		return err
	}
	if err := s.Store.RewriteAuthorizedKeys(); err != nil {
		return err
	}
	s.reconcileTargets(ctx)
	return nil
}

// RotateKey creates a new management key and selects it. The previous keys are
// kept, so rotation alone never removes authority from a target.
func (s *Service) RotateKey(ctx context.Context) (string, error) {
	if err := s.requireLocal(ctx); err != nil {
		return "", err
	}
	fingerprint, err := s.Store.GenerateManagementKey(true)
	if err != nil {
		return "", err
	}
	if err := s.syncAgent(); err != nil {
		return "", err
	}
	if err := s.Store.RewriteAuthorizedKeys(); err != nil {
		return "", err
	}
	return fingerprint, nil
}

// RedeployKeys installs the selected management public key on a target and
// removes every other accepted manager key, keeping the target's own keys.
func (s *Service) RedeployKeys(ctx context.Context, id string, request httpapi.RedeployRequest) error {
	id = s.resolveDevice(id)
	if err := s.requireManager(ctx); err != nil {
		return err
	}
	key := strings.TrimSpace(request.PublicKey)
	if key == "" {
		selected, err := s.Store.SelectedAuthorizedKey()
		if err != nil {
			return err
		}
		key = selected
	}
	fingerprint, err := managementKeyFingerprint(key)
	if err != nil {
		return err
	}
	if id != s.Store.Identity.Fingerprint() {
		client, err := s.remoteClient(id)
		if err != nil {
			return err
		}
		return client.RedeployKeys(ctx, id, httpapi.RedeployRequest{PublicKey: key})
	}
	removed := s.managerKeyLines()
	s.Store.Trust.SetManagers([]trust.Manager{{
		Fingerprint: fingerprint,
		PublicKey:   key,
		Source:      "redeploy",
	}})
	if err := s.Store.RewriteAuthorizedKeys(); err != nil {
		return err
	}
	if err := s.Store.SaveTrust(); err != nil {
		return err
	}
	return s.Store.RemoveSystemAuthorizedKeys(s.staleManagerLines(removed, key))
}

// Panic removes every accepted manager key, leaving only this device's own
// keys. It requires a local caller and a polkit authorization. It cannot be
// undone remotely: the device must be paired again from a management key.
func (s *Service) Panic(ctx context.Context) error {
	if err := s.requireLocal(ctx); err != nil {
		return err
	}
	if s.Gate != nil {
		_, _, pid, ok := httpapi.Owner(ctx)
		if !ok {
			return errors.New("service: the calling process is unknown")
		}
		if err := s.Gate.AuthorizePolkit(ctx, PanicAction, pid); err != nil {
			return err
		}
	}
	removed := s.managerKeyLines()
	s.Store.Trust.SetManagers(nil)
	if err := s.Store.RewriteAuthorizedKeys(); err != nil {
		return err
	}
	if err := s.Store.SaveTrust(); err != nil {
		return err
	}
	return s.Store.RemoveSystemAuthorizedKeys(removed)
}

func (s *Service) managerKeyLines() []string {
	managers := s.Store.Trust.ListManagers()
	lines := make([]string, 0, len(managers))
	for _, manager := range managers {
		lines = append(lines, manager.PublicKey)
	}
	return lines
}

// staleManagerLines filters out lines that are still authorized after a change.
func (s *Service) staleManagerLines(previous []string, keep ...string) []string {
	kept := make(map[string]bool, len(keep))
	for _, line := range keep {
		kept[strings.TrimSpace(line)] = true
	}
	for _, line := range s.Store.OwnAuthorizedKeys() {
		kept[line] = true
	}
	result := make([]string, 0, len(previous))
	for _, line := range previous {
		if !kept[strings.TrimSpace(line)] {
			result = append(result, line)
		}
	}
	return result
}

func (s *Service) ShareStart(ctx context.Context) (httpapi.KeyShareStartResponse, error) {
	if err := s.requireLocal(ctx); err != nil {
		return httpapi.KeyShareStartResponse{}, err
	}
	fingerprint := s.Store.SelectedFingerprint()
	publicKey, err := s.Store.SelectedAuthorizedKey()
	if err != nil {
		return httpapi.KeyShareStartResponse{}, err
	}
	idBytes := make([]byte, 8)
	if _, err := rand.Read(idBytes); err != nil {
		return httpapi.KeyShareStartResponse{}, err
	}
	secretBytes := make([]byte, 20)
	if _, err := rand.Read(secretBytes); err != nil {
		return httpapi.KeyShareStartResponse{}, err
	}
	secret := strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(secretBytes))
	session := shareSession{
		ID:          fmt.Sprintf("%x", idBytes),
		Fingerprint: fingerprint,
		PublicKey:   publicKey,
		Code:        pairing.Code(s.Store.Identity.Fingerprint(), fingerprint),
		Expires:     time.Now().Add(shareTimeout),
	}
	s.shareMutex.Lock()
	if s.shares == nil {
		s.shares = make(map[string]shareSession)
	}
	s.shares[secret] = session
	s.shareMutex.Unlock()
	return httpapi.KeyShareStartResponse{
		ID:      session.ID,
		Secret:  secret,
		Code:    session.Code,
		Expires: session.Expires,
	}, nil
}

// ShareClaim serves one pending share session. It is reachable without trust:
// the one-time secret in the request is the only authenticator, and the sealed
// key can only be opened by the holder of the matching ephemeral private key.
func (s *Service) ShareClaim(ctx context.Context, request httpapi.KeyShareClaimRequest) (httpapi.KeyShareClaimResponse, error) {
	secret := strings.TrimSpace(request.Secret)
	if secret == "" || request.Ephemeral == "" {
		return httpapi.KeyShareClaimResponse{}, errors.New("service: secret and ephemeral key are required")
	}
	session, ok := s.takeShare(secret)
	if !ok {
		return httpapi.KeyShareClaimResponse{}, errors.New("service: unknown or expired sharing secret")
	}
	recipient, err := base64.StdEncoding.DecodeString(request.Ephemeral)
	if err != nil {
		return httpapi.KeyShareClaimResponse{}, errors.New("service: invalid ephemeral key")
	}
	pem, err := s.Store.ManagementKeyPEM(session.Fingerprint)
	if err != nil {
		return httpapi.KeyShareClaimResponse{}, err
	}
	envelope, err := pairing.Seal(recipient, pem, secret)
	if err != nil {
		return httpapi.KeyShareClaimResponse{}, err
	}
	return httpapi.KeyShareClaimResponse{
		Envelope:  envelope,
		SourceID:  s.Store.Identity.Fingerprint(),
		Source:    s.hostname(),
		PublicKey: session.PublicKey,
		Code:      session.Code,
	}, nil
}

// ShareReceive claims a share session from another device, imports the key into
// the local key set and leaves the selection unchanged.
func (s *Service) ShareReceive(ctx context.Context, request httpapi.KeyReceiveRequest) (httpapi.KeyShareClaimResponse, error) {
	if err := s.requireLocal(ctx); err != nil {
		return httpapi.KeyShareClaimResponse{}, err
	}
	address := strings.TrimSpace(request.Address)
	secret := strings.TrimSpace(request.Secret)
	if address == "" || secret == "" {
		return httpapi.KeyShareClaimResponse{}, errors.New("service: an address and a sharing secret are required")
	}
	address = s.shareAddress(address)
	ephemeral, publicKey, err := pairing.NewEphemeral()
	if err != nil {
		return httpapi.KeyShareClaimResponse{}, err
	}
	certificate, err := s.Store.Identity.TLSCertificate()
	if err != nil {
		return httpapi.KeyShareClaimResponse{}, err
	}
	config := &tls.Config{
		Certificates:       []tls.Certificate{certificate},
		InsecureSkipVerify: true,
		MinVersion:         tls.VersionTLS13,
	}
	client := httpapi.NewRemote(address, config, nil)
	response, err := client.ShareClaim(ctx, httpapi.KeyShareClaimRequest{Secret: secret, Ephemeral: publicKey})
	if err != nil {
		return httpapi.KeyShareClaimResponse{}, err
	}
	pem, err := pairing.Open(ephemeral, response.Envelope, secret)
	if err != nil {
		return httpapi.KeyShareClaimResponse{}, errors.New("service: the shared key could not be opened")
	}
	private, err := state.ParseManagementKeyPEM(pem)
	if err != nil {
		return httpapi.KeyShareClaimResponse{}, err
	}
	line, err := authorizedKeyLine(private)
	if err != nil {
		return httpapi.KeyShareClaimResponse{}, err
	}
	if response.PublicKey != "" && line != response.PublicKey {
		return httpapi.KeyShareClaimResponse{}, errors.New("service: the shared key does not match the advertised public key")
	}
	if _, err := s.Store.AddManagementKey(private, false); err != nil {
		return httpapi.KeyShareClaimResponse{}, err
	}
	if err := s.syncAgent(); err != nil {
		return httpapi.KeyShareClaimResponse{}, err
	}
	if err := s.Store.RewriteAuthorizedKeys(); err != nil {
		return httpapi.KeyShareClaimResponse{}, err
	}
	s.reconcileTargets(ctx)
	response.PublicKey = line
	response.Code = pairing.Code(response.SourceID, sshKeyFingerprint(line))
	return response, nil
}

// shareAddress accepts a hostname, device fingerprint or short id and resolves
// a discovered peer to its address and control port. A value that already has a
// port is used as-is.
func (s *Service) shareAddress(address string) string {
	if _, _, err := net.SplitHostPort(address); err == nil {
		return address
	}
	if s.Registry != nil {
		for _, peer := range s.Registry.List() {
			short := peer.Payload.ID
			if len(short) > 8 {
				short = short[:8]
			}
			if peer.Payload.Hostname == address || peer.Payload.ID == address || short == address {
				resolved, ok := s.resolveEndpoint(peer.Payload.ID)
				if !ok {
					resolved.Address = peer.Address
					resolved.Payload = peer.Payload
				}
				port := resolved.Payload.ControlPort
				if port == 0 {
					port = 5061
				}
				return net.JoinHostPort(resolved.Address, strconv.Itoa(port))
			}
		}
	}
	return net.JoinHostPort(address, "5061")
}

func (s *Service) takeShare(secret string) (shareSession, bool) {
	s.shareMutex.Lock()
	defer s.shareMutex.Unlock()
	session, ok := s.shares[secret]
	if !ok {
		return shareSession{}, false
	}
	delete(s.shares, secret)
	if time.Now().After(session.Expires) {
		return shareSession{}, false
	}
	return session, true
}

func (s *Service) Managers(ctx context.Context) []trust.Manager {
	if err := s.requireLocal(ctx); err != nil {
		return nil
	}
	return s.Store.Trust.ListManagers()
}

func (s *Service) Targets(ctx context.Context) []trust.Target {
	if err := s.requireLocal(ctx); err != nil {
		return nil
	}
	return s.Store.Trust.ListTargets()
}

func (s *Service) RemoveManager(ctx context.Context, fingerprint string) error {
	if err := s.requireLocal(ctx); err != nil {
		return err
	}
	if fingerprint == "" {
		return errors.New("service: a key fingerprint is required")
	}
	removed := ""
	if manager, ok := s.Store.Trust.Manager(fingerprint); ok {
		removed = manager.PublicKey
	}
	s.Store.Trust.RemoveManager(fingerprint)
	if err := s.Store.RewriteAuthorizedKeys(); err != nil {
		return err
	}
	if err := s.Store.SaveTrust(); err != nil {
		return err
	}
	return s.Store.RemoveSystemAuthorizedKeys(s.staleManagerLines([]string{removed}))
}

func (s *Service) RemoveTarget(ctx context.Context, fingerprint string) error {
	if err := s.requireLocal(ctx); err != nil {
		return err
	}
	if fingerprint == "" {
		return errors.New("service: a device fingerprint is required")
	}
	s.Store.Trust.RemoveTarget(fingerprint)
	return s.Store.SaveTrust()
}

func (s *Service) InspectFlake(ctx context.Context, request httpapi.FlakeInspectRequest) (httpapi.FlakeInfo, error) {
	if err := s.requireLocal(ctx); err != nil {
		return httpapi.FlakeInfo{}, err
	}
	repository := strings.TrimSpace(request.Repository)
	if repository == "" {
		return httpapi.FlakeInfo{}, errors.New("service: a repository is required")
	}
	directory, err := os.MkdirTemp("", "nix-connect-inspect-*")
	if err != nil {
		return httpapi.FlakeInfo{}, err
	}
	defer os.RemoveAll(directory)
	preparer := &ojuny.Preparer{Runner: s.runner(), Git: "git"}
	if err := preparer.Clone(ctx, repository, request.Branch, directory); err != nil {
		return httpapi.FlakeInfo{}, fmt.Errorf("service: clone %s: %w", repository, err)
	}
	info := httpapi.FlakeInfo{Repository: repository}
	info.Branches = remoteBranches(ctx, s.runner(), repository)
	ojunyApps := 0
	for _, app := range []string{"prepare-repo", "regenerate-hardware"} {
		if _, err := s.runner().Run(ctx, directory, nil, "nix", "eval", "--raw",
			"path:"+directory+"#apps.x86_64-linux."+app+".program"); err == nil {
			ojunyApps++
		}
	}
	info.Ojuny = ojunyApps == 2
	if output, err := s.runner().Run(ctx, directory, nil, "nix", "eval", "--json",
		"path:"+directory+"#nixosConfigurations", "--apply", "x: builtins.attrNames x"); err == nil {
		var hosts []string
		if json.Unmarshal([]byte(firstLine(output)), &hosts) == nil {
			info.Hosts = hosts
		}
	}
	return info, nil
}

// remoteBranches lists the remote heads of a repository. Listing is advisory:
// a failed or empty listing leaves the branch list empty and never blocks the
// inspection.
func remoteBranches(ctx context.Context, runner deploy.Runner, repository string) []string {
	output, err := runner.Run(ctx, "", nil, "git", "ls-remote", "--heads", "--", repository)
	if err != nil {
		return nil
	}
	branches := make([]string, 0)
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		name, ok := strings.CutPrefix(fields[1], "refs/heads/")
		if !ok || name == "" {
			continue
		}
		branches = append(branches, name)
	}
	sort.Strings(branches)
	return branches
}

func (s *Service) Deploy(ctx context.Context, id string, request httpapi.DeployRequest) (string, error) {
	id = s.resolveDevice(id)
	if err := s.requireManager(ctx); err != nil {
		return "", err
	}
	if request.AdminKey == "" {
		if key, err := s.Store.SelectedAuthorizedKey(); err == nil {
			request.AdminKey = key
		}
	}
	if id != s.Store.Identity.Fingerprint() {
		peer, ok := s.Registry.Get(id)
		if !ok {
			return "", fmt.Errorf("service: unknown device %q", id)
		}
		// A live ISO may have been seeded with this manager's public key, so it
		// can be installed before it is recorded as a target. Any other device
		// must be paired first; its trust store otherwise rejects the request.
		if peer.Payload.Kind != "live" && !s.Store.Trust.HasTarget(id) {
			return "", errors.New("service: pair the device before deploying to it")
		}
		client, err := s.remoteClient(id)
		if err != nil {
			return "", err
		}
		jobID, err := client.Deploy(ctx, id, request)
		if err != nil {
			return "", err
		}
		s.rememberRemoteJob(id, jobID)
		if peer, ok := s.Registry.Get(id); !ok || peer.Payload.Kind != "live" {
			s.startAutoConfirm(id, jobID, client, request.Mode, request.Timeout, request.MagicRollback)
		}
		return jobID, nil
	}
	if err := s.authorize(ctx, s.Store.Config.Account, request.Password); err != nil {
		return "", err
	}
	job, err := s.JobManager.Create(jobs.KindDeploy, s.Store.Identity.Fingerprint(), id)
	if err != nil {
		return "", err
	}
	go s.runJob(job.ID, func(ctx context.Context) error {
		if s.DeployFunc == nil {
			return errors.New("service: deployment engine is not configured")
		}
		return s.DeployFunc(ctx, job.ID, id, request)
	})
	return job.ID, nil
}

func (s *Service) Update(ctx context.Context, id string, request httpapi.UpdateRequest) (string, error) {
	id = s.resolveDevice(id)
	if err := s.requireManager(ctx); err != nil {
		return "", err
	}
	if request.AdminKey == "" {
		if key, err := s.Store.SelectedAuthorizedKey(); err == nil {
			request.AdminKey = key
		}
	}
	if id != s.Store.Identity.Fingerprint() {
		client, err := s.remoteClient(id)
		if err != nil {
			return "", err
		}
		jobID, err := client.Update(ctx, id, request)
		if err != nil {
			return "", err
		}
		s.rememberRemoteJob(id, jobID)
		s.startAutoConfirm(id, jobID, client, request.Mode, request.Timeout, request.MagicRollback)
		return jobID, nil
	}
	if err := s.authorize(ctx, s.Store.Config.Account, request.Password); err != nil {
		return "", err
	}
	job, err := s.JobManager.Create(jobs.KindUpdate, s.Store.Identity.Fingerprint(), id)
	if err != nil {
		return "", err
	}
	go s.runJob(job.ID, func(ctx context.Context) error {
		if s.UpdateFunc == nil {
			return errors.New("service: update engine is not configured")
		}
		return s.UpdateFunc(ctx, job.ID, id, request)
	})
	return job.ID, nil
}

func (s *Service) Push(ctx context.Context, id string, request httpapi.PushRequest) (string, error) {
	id = s.resolveDevice(id)
	if err := s.requireManager(ctx); err != nil {
		return "", err
	}
	if id != s.Store.Identity.Fingerprint() {
		client, err := s.remoteClient(id)
		if err != nil {
			return "", err
		}
		jobID, err := client.Push(ctx, id, request)
		if err != nil {
			return "", err
		}
		s.rememberRemoteJob(id, jobID)
		return jobID, nil
	}
	if err := s.authorize(ctx, s.Store.Config.Account, request.Password); err != nil {
		return "", err
	}
	job, err := s.JobManager.Create(jobs.KindPush, s.Store.Identity.Fingerprint(), id)
	if err != nil {
		return "", err
	}
	go s.runJob(job.ID, func(ctx context.Context) error {
		if s.PushFunc == nil {
			return errors.New("service: push is not configured")
		}
		return s.PushFunc(ctx, job.ID)
	})
	return job.ID, nil
}

// resolveDevice accepts a device fingerprint, a unique short id prefix or a
// hostname and returns the full fingerprint. A value that matches nothing is
// returned unchanged so the existing unknown-device errors still apply.
func (s *Service) resolveDevice(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || value == s.Store.Identity.Fingerprint() {
		return value
	}
	type deviceName struct {
		id       string
		hostname string
	}
	var peers, targets []deviceName
	peers = append(peers, deviceName{id: s.Store.Identity.Fingerprint(), hostname: s.hostname()})
	for _, peer := range s.Registry.List() {
		peers = append(peers, deviceName{id: peer.Payload.ID, hostname: peer.Payload.Hostname})
	}
	for _, target := range s.Store.Trust.ListTargets() {
		targets = append(targets, deviceName{id: target.Fingerprint, hostname: target.Hostname})
	}
	match := func(names []deviceName) map[string]bool {
		found := map[string]bool{}
		for _, name := range names {
			if name.id == "" {
				continue
			}
			switch {
			case name.id == value:
				found[name.id] = true
			case len(value) >= 4 && strings.HasPrefix(name.id, value):
				found[name.id] = true
			case name.hostname != "" && strings.EqualFold(name.hostname, value):
				found[name.id] = true
			}
		}
		return found
	}
	if online := match(peers); len(online) == 1 {
		for id := range online {
			return id
		}
	} else if len(online) == 0 {
		if offline := match(targets); len(offline) == 1 {
			for id := range offline {
				return id
			}
		}
	}
	return value
}

func (s *Service) SSH(ctx context.Context, id string) (httpapi.SSHInfo, error) {
	id = s.resolveDevice(id)
	if err := s.requireManager(ctx); err != nil {
		return httpapi.SSHInfo{}, err
	}
	if id == s.Store.Identity.Fingerprint() {
		return httpapi.SSHInfo{
			Host:        "127.0.0.1",
			User:        s.Store.Config.SSHUser,
			Port:        s.Store.Config.SSHPort,
			AgentSocket: s.AgentSocket,
		}, nil
	}
	resolved, ok := s.resolveEndpoint(id)
	if !ok {
		if !s.Store.Trust.HasTarget(id) {
			return httpapi.SSHInfo{}, fmt.Errorf("service: device %q is not managed", id)
		}
		return httpapi.SSHInfo{}, fmt.Errorf("service: unknown device %q", id)
	}
	// A live ISO may be seeded with this manager's key, so it can be reached
	// before it is recorded as a target. Installed devices must be paired.
	if !s.Store.Trust.HasTarget(id) && resolved.Payload.Kind != "live" {
		return httpapi.SSHInfo{}, fmt.Errorf("service: device %q is not managed", id)
	}
	host := resolved.Address
	if resolved.Source == endpoint.SourceServer && resolved.LocalAddress != "" {
		controlPort := resolved.Payload.ControlPort
		if controlPort == 0 {
			controlPort = s.Store.Config.ControlPort
		}
		if !reachableHost(host, controlPort) {
			host = resolved.LocalAddress
		}
	}
	port := resolved.Payload.SSHPort
	account := resolved.Payload.Account
	if client, err := s.remoteClientAt(id, host, resolved.Payload.ControlPort, true); err == nil {
		statusContext, cancel := context.WithTimeout(ctx, remoteProbeTimeout)
		status, statusErr := client.Status(statusContext)
		cancel()
		if statusErr == nil {
			account = status.Account
			if account == "" {
				account = status.Registration.SSHUser
			}
			if status.Registration.SSHPort > 0 {
				port = status.Registration.SSHPort
			}
		}
	}
	if account == "" {
		account = s.Store.Config.SSHUser
	}
	if port == 0 {
		port = s.Store.Config.SSHPort
	}
	return httpapi.SSHInfo{
		Host:        host,
		User:        account,
		Port:        port,
		AgentSocket: s.AgentSocket,
	}, nil
}

func reachableHost(host string, port int) bool {
	if port <= 0 {
		port = 5061
	}
	connection, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 300*time.Millisecond)
	if err != nil {
		return false
	}
	_ = connection.Close()
	return true
}

func (s *Service) Jobs(ctx context.Context) []jobs.Job {
	if err := s.requireManager(ctx); err != nil {
		return nil
	}
	result := s.JobManager.List()
	for index := range result {
		result[index].Local = true
	}
	seen := make(map[string]bool, len(result))
	for _, job := range result {
		seen[job.ID] = true
	}
	budget := remoteProbeTimeout
	if deadline, ok := ctx.Deadline(); ok {
		if remaining := time.Until(deadline); remaining < budget {
			budget = remaining
		}
	}
	if budget <= 0 {
		return result
	}
	remoteJobs := s.remoteJobList()
	targets := s.Store.Trust.ListTargets()
	type jobBatch struct {
		jobs []jobs.Job
	}
	results := make(chan jobBatch, len(remoteJobs)+len(targets))
	spawned := 0
	for _, remote := range remoteJobs {
		spawned++
		go func(remote remoteJob) {
			client, err := s.remoteClient(remote.TargetID)
			if err != nil {
				results <- jobBatch{}
				return
			}
			jobContext, cancel := context.WithTimeout(ctx, budget)
			job, err := client.Job(jobContext, remote.JobID)
			cancel()
			if err != nil {
				results <- jobBatch{}
				return
			}
			results <- jobBatch{jobs: []jobs.Job{job}}
		}(remote)
	}
	for _, target := range targets {
		spawned++
		go func(fingerprint string) {
			client, err := s.remoteClient(fingerprint)
			if err != nil {
				results <- jobBatch{}
				return
			}
			listContext, cancel := context.WithTimeout(ctx, budget)
			list, err := client.LocalJobs(listContext)
			cancel()
			if err != nil {
				results <- jobBatch{}
				return
			}
			results <- jobBatch{jobs: list}
		}(target.Fingerprint)
	}
	expected := spawned
	deadline := time.NewTimer(budget)
	defer deadline.Stop()
	for received := 0; received < expected; received++ {
		select {
		case received := <-results:
			for _, job := range received.jobs {
				if seen[job.ID] {
					continue
				}
				job.Local = false
				seen[job.ID] = true
				result = append(result, job)
			}
		case <-deadline.C:
			received = expected
		}
	}
	sort.SliceStable(result, func(i, j int) bool {
		return result[i].Updated.After(result[j].Updated)
	})
	return result
}

// LocalJobs returns only this device's jobs. Managers use it to aggregate a
// target's progress without recursing through that target's own targets.
func (s *Service) LocalJobs(ctx context.Context) []jobs.Job {
	if err := s.requireManager(ctx); err != nil {
		return nil
	}
	result := s.JobManager.List()
	for index := range result {
		result[index].Local = true
	}
	return result
}

func (s *Service) Job(ctx context.Context, id string) (jobs.Job, error) {
	if err := s.requireManager(ctx); err != nil {
		return jobs.Job{}, err
	}
	if job, ok := s.JobManager.Get(id); ok {
		job.Local = true
		return job, nil
	}
	remote, ok := s.remoteJob(id)
	if ok {
		client, err := s.remoteClient(remote.TargetID)
		if err == nil {
			return client.Job(ctx, remote.JobID)
		}
	}
	for _, target := range s.Store.Trust.ListTargets() {
		client, err := s.remoteClient(target.Fingerprint)
		if err != nil {
			continue
		}
		jobContext, cancel := context.WithTimeout(ctx, remoteProbeTimeout)
		job, err := client.Job(jobContext, id)
		cancel()
		if err == nil {
			job.Local = false
			return job, nil
		}
	}
	return jobs.Job{}, fmt.Errorf("service: unknown job %q", id)
}

func (s *Service) Confirm(ctx context.Context, id, confirmer string) error {
	if err := s.requireManager(ctx); err != nil {
		return err
	}
	if remote, ok := s.remoteJob(id); ok {
		client, err := s.remoteClient(remote.TargetID)
		if err != nil {
			return err
		}
		return client.Confirm(ctx, remote.JobID)
	}
	if confirmer == "" {
		return errors.New("service: confirmation requires a management key")
	}
	job, ok := s.JobManager.Get(id)
	if !ok {
		return fmt.Errorf("service: unknown job %q", id)
	}
	if job.State != jobs.StateAwaitingConfirmation {
		return errors.New("service: job is not awaiting confirmation")
	}
	if !job.ConfirmDeadline.IsZero() && time.Now().After(job.ConfirmDeadline) {
		return errors.New("service: confirmation deadline has passed")
	}
	if err := deploy.ConfirmCanary(job.CanaryPath); err != nil {
		return err
	}
	if _, err := s.JobManager.Confirm(id, confirmer); err != nil {
		return err
	}
	if s.ConfirmFunc != nil {
		return s.ConfirmFunc(ctx, job)
	}
	_, err := s.JobManager.SetState(id, jobs.StateSucceeded)
	return err
}

func (s *Service) Cancel(ctx context.Context, id string) error {
	if err := s.requireManager(ctx); err != nil {
		return err
	}
	if remote, ok := s.remoteJob(id); ok {
		client, err := s.remoteClient(remote.TargetID)
		if err != nil {
			return err
		}
		return client.Cancel(ctx, remote.JobID)
	}
	_, err := s.JobManager.Cancel(id)
	return err
}

func (s *Service) PairPending(ctx context.Context) []pairing.Request {
	if err := s.requireLocal(ctx); err != nil {
		return nil
	}
	return s.Pairing.Pending()
}

func (s *Service) PairStart(ctx context.Context, request httpapi.PairRequest) (httpapi.PairResponse, error) {
	peerID := request.PeerID
	if peerID == "" {
		return httpapi.PairResponse{}, errors.New("service: peer id is required")
	}
	caller := httpapi.Peer(ctx)
	if caller == "" {
		return httpapi.PairResponse{}, errors.New("service: authenticated peer is required")
	}
	remoteCaller := caller != "local"
	if remoteCaller {
		if caller != peerID {
			return httpapi.PairResponse{}, errors.New("service: pairing identity does not match the request")
		}
		managerKey := strings.TrimSpace(request.ManagerKey)
		if managerKey == "" {
			return httpapi.PairResponse{}, errors.New("service: a management public key is required")
		}
		fingerprint, err := managementKeyFingerprint(managerKey)
		if err != nil {
			return httpapi.PairResponse{}, err
		}
		if s.Store.HasManagementKey(fingerprint) {
			return httpapi.PairResponse{}, errors.New("service: a device cannot be managed by its own key")
		}
		if s.Store.Trust.HasManager(fingerprint) {
			return httpapi.PairResponse{
				Code:     pairing.Code(s.Store.Identity.Fingerprint(), peerID),
				Accepted: true,
			}, nil
		}
		pending, err := s.Pairing.Start(peerID, request.PeerKey, managerKey, request.Hostname)
		if err != nil {
			return httpapi.PairResponse{}, err
		}
		return httpapi.PairResponse{ID: pending.ID, Code: pending.Code, Expires: pending.Expires}, nil
	}
	if peerID == s.Store.Identity.Fingerprint() {
		return httpapi.PairResponse{}, errors.New("service: a device cannot pair with itself")
	}
	managerKey, err := s.Store.SelectedAuthorizedKey()
	if err != nil {
		return httpapi.PairResponse{}, err
	}
	client, err := s.remoteClient(peerID)
	if err != nil {
		return httpapi.PairResponse{}, err
	}
	response, err := client.PairStart(ctx, httpapi.PairRequest{
		PeerID:     s.Store.Identity.Fingerprint(),
		PeerKey:    identity.PublicKeyText(s.Store.Identity.Public),
		ManagerKey: managerKey,
		Hostname:   s.hostname(),
	})
	if err != nil {
		return httpapi.PairResponse{}, err
	}
	if response.Accepted {
		if err := s.recordTarget(peerID); err != nil {
			return httpapi.PairResponse{}, err
		}
		response.Paired = true
		return response, nil
	}
	s.rememberRemotePair(response.ID, peerID, response.Code, response.Expires)
	return response, nil
}

// PairCheck reports whether this device already accepts a manager key. It
// creates no pending pairing, so the holder of the key can ask every
// discovered device without leaving state behind.
func (s *Service) PairCheck(ctx context.Context, request httpapi.PairCheckRequest) (httpapi.PairCheckResponse, error) {
	key := strings.TrimSpace(request.ManagerKey)
	if key == "" {
		return httpapi.PairCheckResponse{}, errors.New("service: a management public key is required")
	}
	fingerprint, err := managementKeyFingerprint(key)
	if err != nil {
		return httpapi.PairCheckResponse{}, err
	}
	if s.Store.HasManagementKey(fingerprint) {
		return httpapi.PairCheckResponse{}, errors.New("service: a device cannot be managed by its own key")
	}
	return httpapi.PairCheckResponse{Accepted: s.Store.Trust.HasManager(fingerprint)}, nil
}

// ReconcileTargets records discovered devices that already accept the selected
// management key, so a device seeded with the key shows up as managed without
// anyone pressing pair.
func (s *Service) ReconcileTargets(ctx context.Context) {
	s.reconcileTargets(ctx)
}

func (s *Service) reconcileTargets(ctx context.Context) {
	if s.Registry == nil {
		return
	}
	key, err := s.Store.SelectedAuthorizedKey()
	if err != nil {
		return
	}
	for _, peer := range s.Registry.List() {
		id := peer.Payload.ID
		if id == "" || id == s.Store.Identity.Fingerprint() {
			continue
		}
		if target, ok := s.Store.Trust.Target(id); ok {
			if target.Kind == "live" {
				s.Store.Trust.MarkLiveSeen(id, time.Now().UTC())
			}
			continue
		}
		client, err := s.remoteClient(id)
		if err != nil {
			continue
		}
		checkContext, cancel := context.WithTimeout(ctx, 5*time.Second)
		response, err := client.PairCheck(checkContext, httpapi.PairCheckRequest{ManagerKey: key})
		cancel()
		if err != nil || !response.Accepted {
			continue
		}
		_ = s.recordTarget(id)
	}
}

// recordTarget adds a discovered device to the manager's target list. It is the
// only write that makes a device managed on this side.
func (s *Service) recordTarget(targetID string) error {
	record := trust.Target{Fingerprint: targetID, LastSeen: time.Now().UTC()}
	if peer, ok := s.Registry.Get(targetID); ok {
		record.PublicKey = identity.PublicKeyText(peer.Payload.PublicKey)
		record.Hostname = peer.Payload.Hostname
		record.Model = peer.Payload.Model
		record.Address = peer.Address
		record.Kind = peer.Payload.Kind
	}
	s.Store.Trust.AddTarget(record)
	return s.Store.SaveTrust()
}

// PairConfirm completes the side that the local operator drives. A target
// records the manager key it will accept; a manager records the target identity
// it will manage. Neither side grants authority to the other.
func (s *Service) PairConfirm(ctx context.Context, request httpapi.PairConfirmRequest) error {
	if err := s.requireLocal(ctx); err != nil {
		return err
	}
	if remote, ok := s.remotePair(request.ID); ok {
		if request.Code != remote.Code {
			return errors.New("service: pairing code mismatch")
		}
		if err := s.recordTarget(remote.TargetID); err != nil {
			return err
		}
		s.forgetRemotePair(request.ID)
		return nil
	}
	pending, err := s.Pairing.Confirm(request.ID, request.Code)
	if err != nil {
		return err
	}
	fingerprint, err := managementKeyFingerprint(pending.ManagerKey)
	if err != nil {
		return err
	}
	if s.Store.HasManagementKey(fingerprint) {
		return errors.New("service: a device cannot be managed by its own key")
	}
	s.Store.Trust.AddManager(trust.Manager{
		Fingerprint: fingerprint,
		PublicKey:   pending.ManagerKey,
		Label:       pending.Hostname,
		Source:      "pair",
	})
	if err := s.Store.RewriteAuthorizedKeys(); err != nil {
		return err
	}
	return s.Store.SaveTrust()
}

func (s *Service) rememberRemotePair(id, targetID, code string, expires time.Time) {
	s.remoteMutex.Lock()
	defer s.remoteMutex.Unlock()
	if s.remotePairs == nil {
		s.remotePairs = make(map[string]remotePair)
	}
	s.remotePairs[id] = remotePair{TargetID: targetID, Code: code, Expires: expires}
}

func (s *Service) remotePair(id string) (remotePair, bool) {
	s.remoteMutex.Lock()
	defer s.remoteMutex.Unlock()
	pair, ok := s.remotePairs[id]
	if !ok {
		return remotePair{}, false
	}
	if !pair.Expires.IsZero() && time.Now().After(pair.Expires) {
		delete(s.remotePairs, id)
		return remotePair{}, false
	}
	return pair, true
}

func (s *Service) forgetRemotePair(id string) {
	s.remoteMutex.Lock()
	defer s.remoteMutex.Unlock()
	delete(s.remotePairs, id)
}

// AuthenticateManagement verifies one management key signature over a control
// request and confirms the key is accepted by this device.
func (s *Service) AuthenticateManagement(ctx context.Context, key string, payload, signature []byte) (string, error) {
	public, _, _, _, err := ssh.ParseAuthorizedKey([]byte(key))
	if err != nil {
		return "", errors.New("service: invalid management key")
	}
	fingerprint := ssh.FingerprintSHA256(public)
	if !s.Store.Trust.HasManager(fingerprint) {
		return "", errors.New("service: management key is not authorized")
	}
	var parsed ssh.Signature
	if err := ssh.Unmarshal(signature, &parsed); err != nil {
		return "", errors.New("service: invalid management signature")
	}
	if err := public.Verify(payload, &parsed); err != nil {
		return "", errors.New("service: management signature is invalid")
	}
	return fingerprint, nil
}

func (s *Service) BuildISO(ctx context.Context, request httpapi.ISORequest) (string, error) {
	if err := s.requireLocal(ctx); err != nil {
		return "", err
	}
	request.OwnerUID, request.OwnerGID, _, request.OwnerKnown = httpapi.Owner(ctx)
	job, err := s.JobManager.Create(jobs.KindISO, s.Store.Identity.Fingerprint(), s.Store.Identity.Fingerprint())
	if err != nil {
		return "", err
	}
	go s.runJob(job.ID, func(ctx context.Context) error {
		if s.ISOFunc == nil {
			return errors.New("service: deploy target ISO builder is not configured")
		}
		return s.ISOFunc(ctx, job.ID, request)
	})
	return job.ID, nil
}

func (s *Service) ISOSource(ctx context.Context) string {
	if err := s.requireLocal(ctx); err != nil {
		return ""
	}
	return s.Store.Config.ISOSource
}

// SetISOSource changes the ISO template source at runtime. The daemon builds
// that source as root, so the local socket group is the trust boundary.
func (s *Service) SetISOSource(ctx context.Context, source string) error {
	if err := s.requireLocal(ctx); err != nil {
		return err
	}
	normalized := deploy.NormalizeISOFlake(source)
	if normalized == "" {
		return errors.New("service: an ISO template source is required")
	}
	if strings.ContainsAny(normalized, " \t\r\n") {
		return errors.New("service: the ISO template source must not contain whitespace")
	}
	s.Store.Config.ISOSource = normalized
	return s.Store.SaveConfig()
}

func (s *Service) Publish(ctx context.Context, request httpapi.PublishRequest) (string, error) {
	if err := s.requireLocal(ctx); err != nil {
		return "", err
	}
	if err := s.authorize(ctx, s.Store.Config.Account, request.Password); err != nil {
		return "", err
	}
	job, err := s.JobManager.Create(jobs.KindPublish, s.Store.Identity.Fingerprint(), s.Store.Identity.Fingerprint())
	if err != nil {
		return "", err
	}
	go s.runJob(job.ID, func(ctx context.Context) error {
		if s.PublishFunc == nil {
			return errors.New("service: publish is not configured")
		}
		return s.PublishFunc(ctx, job.ID, request)
	})
	return job.ID, nil
}

func (s *Service) runJob(id string, function func(context.Context) error) {
	ctx := context.Background()
	if _, err := s.JobManager.SetState(id, jobs.StatePreparing); err != nil {
		return
	}
	if err := function(ctx); err != nil {
		_, _ = s.JobManager.Fail(id, err.Error())
		return
	}
	_, _ = s.JobManager.SetState(id, jobs.StateSucceeded)
}

func (s *Service) runner() deploy.Runner {
	if s.EngineRunner != nil {
		return s.EngineRunner
	}
	return deploy.ExecRunner{}
}

func (s *Service) registrationBranch(ctx context.Context, record registration.Record) string {
	if record.Branch != "" && !record.BranchAuto {
		return record.Branch
	}
	if path, ok := localRepositoryPath(record.Repository); ok {
		if output, err := s.gitRunner(path).Run(ctx, "", nil, "git", "-C", path, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
			branch := strings.TrimSpace(output)
			if branch != "" && branch != "HEAD" {
				return branch
			}
		}
	}
	if record.Branch != "" {
		return record.Branch
	}
	return "main"
}

func localRepositoryPath(repository string) (string, bool) {
	value := strings.TrimSpace(repository)
	switch {
	case strings.HasPrefix(value, "path:"):
		value = strings.TrimPrefix(value, "path:")
	case filepath.IsAbs(value), strings.HasPrefix(value, "./"), strings.HasPrefix(value, "../"):
	default:
		return "", false
	}
	if value == "" {
		return "", false
	}
	return value, true
}

func (s *Service) syncAgent() error {
	if s.SyncAgent == nil {
		return nil
	}
	return s.SyncAgent(s.Store.ManagementPrivateKeys())
}

func (s *Service) remoteClient(targetID string) (*httpapi.Client, error) {
	resolved, ok := s.resolveEndpoint(targetID)
	if !ok {
		return nil, fmt.Errorf("service: unknown device %q", targetID)
	}
	certificate, err := s.Store.Identity.TLSCertificate()
	if err != nil {
		return nil, err
	}
	signers, err := s.Store.ManagementSigners()
	if err != nil {
		return nil, err
	}
	port := resolved.Payload.ControlPort
	if port == 0 {
		port = s.Store.Config.ControlPort
	}
	if port == 0 {
		port = 5061
	}
	config := s.pinnedTLSConfig(targetID)
	config.Certificates = []tls.Certificate{certificate}
	addresses := []string{net.JoinHostPort(resolved.Address, strconv.Itoa(port))}
	if resolved.LocalAddress != "" && resolved.LocalAddress != resolved.Address {
		addresses = append(addresses, net.JoinHostPort(resolved.LocalAddress, strconv.Itoa(port)))
	}
	if resolved.Source == endpoint.SourceServer && resolved.Fallback {
		addresses = []string{net.JoinHostPort(resolved.LocalAddress, strconv.Itoa(port)), net.JoinHostPort(resolved.VPNAddress, strconv.Itoa(port))}
	}
	return httpapi.NewRemoteWithFallback(addresses, config, signers), nil
}

func (s *Service) remoteJobsPath() string {
	return filepath.Join(s.Store.Dir, "remote_jobs.json")
}

func (s *Service) initRemoteJobsLocked() {
	if s.remoteJobs != nil {
		return
	}
	s.remoteJobs = make(map[string]remoteJob)
	data, err := os.ReadFile(s.remoteJobsPath())
	if err == nil {
		_ = json.Unmarshal(data, &s.remoteJobs)
	}
}

func (s *Service) saveRemoteJobsLocked() {
	data, err := json.MarshalIndent(s.remoteJobs, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(s.remoteJobsPath(), append(data, '\n'), 0o600)
}

func (s *Service) rememberRemoteJob(targetID, jobID string) {
	s.remoteMutex.Lock()
	defer s.remoteMutex.Unlock()
	s.initRemoteJobsLocked()
	s.remoteJobs[jobID] = remoteJob{TargetID: targetID, JobID: jobID}
	s.saveRemoteJobsLocked()
}

func (s *Service) remoteJob(jobID string) (remoteJob, bool) {
	s.remoteMutex.Lock()
	defer s.remoteMutex.Unlock()
	s.initRemoteJobsLocked()
	job, ok := s.remoteJobs[jobID]
	return job, ok
}

func (s *Service) remoteJobList() []remoteJob {
	s.remoteMutex.Lock()
	defer s.remoteMutex.Unlock()
	s.initRemoteJobsLocked()
	result := make([]remoteJob, 0, len(s.remoteJobs))
	for _, job := range s.remoteJobs {
		result = append(result, job)
	}
	return result
}

func (s *Service) startAutoConfirm(targetID, jobID string, client *httpapi.Client, mode string, timeout int, magic *bool) {
	if magic != nil && !*magic {
		return
	}
	go s.autoConfirm(targetID, jobID, client, mode, timeout)
}

func (s *Service) autoConfirm(targetID, jobID string, client *httpapi.Client, mode string, timeout int) {
	ctx := context.Background()
	wait := 5 * time.Minute
	if timeout > 0 {
		wait = time.Duration(timeout)*time.Second + 30*time.Second
	}
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		job, err := client.Job(ctx, jobID)
		if err != nil {
			time.Sleep(time.Second)
			continue
		}
		switch job.State {
		case jobs.StateAwaitingConfirmation:
			status, err := client.Status(ctx)
			if err != nil {
				time.Sleep(time.Second)
				continue
			}
			configured := mode
			if configured == "" {
				configured = status.MagicRollback.Mode
			}
			if configured != "automatic" {
				return
			}
			if err := s.checkTargetSSH(targetID, status); err != nil {
				time.Sleep(time.Second)
				continue
			}
			_ = client.Confirm(ctx, jobID)
			return
		case jobs.StateSucceeded, jobs.StateFailed, jobs.StateCancelled, jobs.StateRolledBack, jobs.StateInterrupted:
			return
		}
		time.Sleep(time.Second)
	}
}

func (s *Service) checkTargetSSH(targetID string, status httpapi.Status) error {
	resolved, ok := s.resolveEndpoint(targetID)
	if !ok {
		return fmt.Errorf("service: unknown device %q", targetID)
	}
	host := resolved.Address
	if resolved.Source == endpoint.SourceServer && resolved.LocalAddress != "" && !reachableHost(host, status.ControlPort) {
		host = resolved.LocalAddress
	}
	account := status.Account
	if account == "" {
		account = status.Registration.Account
	}
	if account == "" {
		account = status.Registration.SSHUser
	}
	if account == "" {
		account = s.Store.Config.SSHUser
	}
	port := status.Registration.SSHPort
	if port == 0 {
		port = s.Store.Config.SSHPort
	}
	signers, err := s.Store.ManagementSigners()
	if err != nil {
		return err
	}
	config := &ssh.ClientConfig{
		User:            account,
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(signers...)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         10 * time.Second,
	}
	connection, err := ssh.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(port)), config)
	if err != nil {
		return err
	}
	defer connection.Close()
	session, err := connection.NewSession()
	if err != nil {
		return err
	}
	defer session.Close()
	return session.Run("true")
}

// requireManager accepts a local caller or a remote caller whose management key
// signature was verified and accepted by this device.
func (s *Service) requireManager(ctx context.Context) error {
	peer := httpapi.Peer(ctx)
	if peer == "local" {
		return nil
	}
	if peer == "" {
		return errors.New("service: authenticated peer is required")
	}
	if httpapi.Manager(ctx) == "" {
		return errors.New("service: a management key is required")
	}
	return nil
}

func (s *Service) requireLocal(ctx context.Context) error {
	if httpapi.Peer(ctx) != "local" {
		return errors.New("service: this action is local only")
	}
	return nil
}

func (s *Service) authorize(ctx context.Context, account, password string) error {
	if s.Gate == nil {
		return nil
	}
	ok, err := s.Gate.Authorize(ctx, account, password)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("service: consent denied")
	}
	return nil
}

func managementKeyFingerprint(key string) (string, error) {
	public, _, _, _, err := ssh.ParseAuthorizedKey([]byte(strings.TrimSpace(key)))
	if err != nil {
		return "", errors.New("service: invalid management public key")
	}
	return ssh.FingerprintSHA256(public), nil
}

func sshKeyFingerprint(key string) string {
	fingerprint, err := managementKeyFingerprint(key)
	if err != nil {
		return ""
	}
	return fingerprint
}

func authorizedKeyLine(private ed25519.PrivateKey) (string, error) {
	public, err := ssh.NewPublicKey(private.Public())
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(public))), nil
}

func (s *Service) hostname() string {
	if s.Hostname != "" {
		return s.Hostname
	}
	if s.HostnameFunc != nil {
		return s.HostnameFunc()
	}
	hostname, err := os.Hostname()
	if err != nil {
		return "unknown"
	}
	return hostname
}

func (s *Service) model() string {
	if s.Model != "" {
		return s.Model
	}
	return ModelName()
}

func hasCapability(capabilities []string, name string) bool {
	for _, capability := range capabilities {
		if capability == name {
			return true
		}
	}
	return false
}

func shortID(fingerprint string) string {
	if len(fingerprint) <= 8 {
		return fingerprint
	}
	return fingerprint[:8]
}

func stateRegistration(repository, branch, host, sshUser string, sshPort int, account string) registration.Record {
	return registration.Record{
		Repository:     repository,
		Branch:         branch,
		Host:           host,
		InstallMode:    registration.ModePushed,
		UpdatesAllowed: true,
		SSHUser:        sshUser,
		SSHPort:        sshPort,
		Account:        account,
		UpdatedAt:      time.Now().UTC(),
	}
}
