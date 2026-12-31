package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/netfw"
	"github.com/ojuny-project/nix-connect/internal/remote"
)

type activeRemoteSession struct {
	Session     remote.Session
	Unit        string
	Socket      string
	SocketDir   string
	Account     string
	UID         int
	PeerID      string
	Peer        string
	Server      bool
	Firewall    *netfw.Manager
	Local       bool
	StopRemote  bool
	CastRequest *remote.CastRequest
	PeerName    string
	ApprovalID  string
	Expires     time.Time
}

func randomHex(bytes int) (string, error) {
	raw := make([]byte, bytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

func randomPin() (string, error) {
	raw := make([]byte, 2)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	value := (int(raw[0])<<8 | int(raw[1])) % 10000
	return fmt.Sprintf("%04d", value), nil
}

func (s *Service) remoteConfig() bool {
	return s.Store.Config.Remote.Enable
}

func (s *Service) remoteInfo(ctx context.Context) httpapi.RemoteInfo {
	info := httpapi.RemoteInfo{Enabled: s.remoteConfig()}
	if !info.Enabled {
		return info
	}
	discovery := remote.DiscoverWithFallback(ctx, remote.ExecCommand, s.Store.Config.Account)
	info.Display = discovery.HasDisplay
	info.Graphical = discovery.Graphical
	if err := discovery.ValidateServer(); err != nil {
		info.ControlReason = err.Error()
	} else {
		info.Control = true
	}
	if err := discovery.ValidateReceiver(); err != nil {
		info.CastReason = err.Error()
	} else {
		info.Cast = true
	}
	s.sessionMutex.Lock()
	active := s.activeSession
	s.sessionMutex.Unlock()
	if active != nil && active.Session.Active() {
		running := true
		if active.Socket != "" {
			if _, err := os.Stat(active.Socket); err != nil {
				running = false
			}
		}
		if running {
			info.SessionActive = true
			info.SessionRole = active.Session.Role
			info.SessionState = active.Session.State
			info.SessionConnected = active.Session.Connected
			info.SunshineRunning = active.Server
		}
	}
	return info
}

func (s *Service) remoteHelper() string {
	if s.RemoteHelper != "" {
		return s.RemoteHelper
	}
	return "nixconnect-session"
}

func (s *Service) remoteSunshine() string {
	if s.RemoteSunshine != "" {
		return s.RemoteSunshine
	}
	return "nixconnect-sunshine"
}

func (s *Service) remoteMoonlight() string {
	if s.RemoteMoonlight != "" {
		return s.RemoteMoonlight
	}
	return "moonlight"
}

func (s *Service) remoteChooser() string {
	if s.RemoteChooser != "" {
		return s.RemoteChooser
	}
	return "wlr-chooser"
}

func (s *Service) remoteXdotool() string {
	if s.RemoteXdotool != "" {
		return s.RemoteXdotool
	}
	return "xdotool"
}

func (s *Service) remoteXprop() string {
	if s.RemoteXprop != "" {
		return s.RemoteXprop
	}
	return "xprop"
}

func (s *Service) resetRemoteSession(ctx context.Context) {
	s.sessionMutex.Lock()
	active := s.activeSession
	s.activeSession = nil
	s.sessionMutex.Unlock()
	if active != nil {
		s.stopRemoteSession(ctx, active)
		if active.StopRemote && active.PeerID != "" {
			if client, err := s.remoteClient(active.PeerID); err == nil {
				_ = client.RemoteStop(ctx, active.PeerID)
			}
		}
	}
	sessionMutexlessCleanup(ctx, s)
}

func sessionMutexlessCleanup(ctx context.Context, s *Service) {
	output, err := s.runner().Run(ctx, "", nil, "systemctl", "list-units", "--type=service", "--state=running",
		"--plain", "--no-legend", "nixconnect-sunshine-*", "nixconnect-moonlight-*")
	if err != nil {
		return
	}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && strings.HasPrefix(fields[0], "nixconnect-") {
			sessionMutexlessStop(ctx, s, fields[0])
		}
	}
}

func sessionMutexlessStop(ctx context.Context, s *Service, unit string) {
	_, _ = s.runner().Run(ctx, "", nil, "systemctl", "stop", unit)
}

func (s *Service) CleanupRemote(ctx context.Context) {
	s.sessionMutex.Lock()
	active := s.activeSession
	s.activeSession = nil
	s.sessionMutex.Unlock()
	if active != nil {
		s.stopRemoteSession(ctx, active)
	}
	manager := netfw.NewManager(s.runner())
	_ = manager.Cleanup(ctx)
	output, err := s.runner().Run(ctx, "", nil, "systemctl", "list-units", "--type=service", "--state=running",
		"--plain", "--no-legend", "nixconnect-sunshine-*", "nixconnect-moonlight-*")
	if err != nil {
		return
	}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && strings.HasPrefix(fields[0], "nixconnect-") {
			_, _ = s.runner().Run(ctx, "", nil, "systemctl", "stop", fields[0])
		}
	}
}

func (s *Service) RemoteIn(ctx context.Context, id string, request remote.Request) (remote.Session, error) {
	id = s.resolveDevice(id)
	if err := s.requireManager(ctx); err != nil {
		return remote.Session{}, err
	}
	if request.SessionID == "" {
		sessionID, err := randomHex(8)
		if err != nil {
			return remote.Session{}, err
		}
		request.SessionID = sessionID
	}
	if request.Pin == "" {
		pin, err := randomPin()
		if err != nil {
			return remote.Session{}, err
		}
		request.Pin = pin
	}
	if err := remote.ValidateRequest(request); err != nil {
		return remote.Session{}, err
	}
	if id == s.Store.Identity.Fingerprint() {
		if !s.remoteConfig() {
			return remote.Session{}, errors.New("service: remote connections are disabled on this device")
		}
		s.resetRemoteSession(ctx)
		return s.startRemoteServer(ctx, request, httpapi.PeerAddress(ctx))
	}
	resolved, ok := s.resolveEndpoint(id)
	if !ok {
		return remote.Session{}, fmt.Errorf("service: unknown device %q", id)
	}
	if !s.Store.Trust.HasTarget(id) {
		return remote.Session{}, errors.New("service: pair the device before using remote in")
	}
	s.resetRemoteSession(ctx)
	client, err := s.remoteClient(id)
	if err != nil {
		return remote.Session{}, err
	}
	target, err := client.RemoteIn(ctx, id, request)
	if err != nil {
		return remote.Session{}, err
	}
	host := target.ServerAddress
	if host == "" {
		host = resolved.Address
	}
	app := target.App
	if app == "" {
		app = remote.DefaultApp
	}
	local, err := s.startLocalMoonlight(ctx, request, host, app, id, host)
	if err != nil {
		_ = client.RemoteStop(ctx, id)
		return remote.Session{}, err
	}
	local.Session.ServerAddress = host
	local.Session.PeerID = id
	local.Session.PeerAddress = host
	local.StopRemote = true
	s.sessionMutex.Lock()
	s.activeSession = local
	s.sessionMutex.Unlock()
	go s.watchActiveSession(context.Background(), local, func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = client.RemoteStop(ctx, id)
	})
	return local.Session, nil
}

func (s *Service) watchActiveSession(ctx context.Context, active *activeRemoteSession, onEnd func()) {
	if active == nil || active.Socket == "" {
		return
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.sessionMutex.Lock()
			current := s.activeSession
			s.sessionMutex.Unlock()
			if current != active {
				return
			}
			if _, err := os.Stat(active.Socket); err == nil {
				continue
			}
			s.sessionMutex.Lock()
			if s.activeSession == active {
				s.activeSession = nil
			}
			s.sessionMutex.Unlock()
			s.stopRemoteSession(ctx, active)
			if onEnd != nil {
				onEnd()
			}
			return
		}
	}
}

func (s *Service) Cast(ctx context.Context, id string, request remote.CastRequest) (remote.Session, error) {
	id = s.resolveDevice(id)
	if err := s.requireManager(ctx); err != nil {
		return remote.Session{}, err
	}
	if request.SessionID == "" {
		sessionID, err := randomHex(8)
		if err != nil {
			return remote.Session{}, err
		}
		request.SessionID = sessionID
	}
	if request.Pin == "" {
		pin, err := randomPin()
		if err != nil {
			return remote.Session{}, err
		}
		request.Pin = pin
	}
	request.Port = remote.BasePort
	if request.App == "" {
		request.App = remote.DefaultApp
	}
	if id == s.Store.Identity.Fingerprint() {
		if err := remote.ValidateCastRequest(request); err != nil {
			return remote.Session{}, err
		}
		if !s.remoteConfig() {
			return remote.Session{}, errors.New("service: remote connections are disabled on this device")
		}
		s.resetRemoteSession(ctx)
		if s.Store.Config.Remote.AutoAcceptCast {
			local, err := s.startLocalMoonlight(ctx, remote.Request{SessionID: request.SessionID, Pin: request.Pin},
				request.Host, request.App, "", request.Host)
			if err != nil {
				return remote.Session{}, err
			}
			s.sessionMutex.Lock()
			if s.activeSession != nil && s.activeSession.Session.SessionID != local.Session.SessionID {
				s.sessionMutex.Unlock()
				s.stopRemoteSession(ctx, local)
				return remote.Session{}, errors.New("service: a remote session is already active")
			}
			s.activeSession = local
			s.sessionMutex.Unlock()
			go s.watchActiveSession(context.Background(), local, nil)
			return local.Session, nil
		}
		discovery := remote.DiscoverWithFallback(ctx, remote.ExecCommand, s.Store.Config.Account)
		if err := discovery.ValidateReceiver(); err != nil {
			return remote.Session{}, err
		}
		peerID := httpapi.Manager(ctx)
		if peerID == "" {
			peerID = httpapi.Peer(ctx)
		}
		peerAddress := httpapi.PeerAddress(ctx)
		approvalID, err := randomHex(8)
		if err != nil {
			return remote.Session{}, err
		}
		session := remote.Session{
			SessionID:   request.SessionID,
			Role:        remote.RoleClient,
			State:       remote.StateAwaitingApproval,
			Account:     discovery.Account,
			PeerID:      peerID,
			PeerAddress: peerAddress,
			Port:        remote.BasePort,
			App:         request.App,
			StartedAt:   time.Now().UTC(),
		}
		active := &activeRemoteSession{
			Session:     session,
			Account:     discovery.Account,
			PeerID:      peerID,
			Peer:        peerAddress,
			CastRequest: &request,
			PeerName:    s.peerDisplayName(peerID, peerAddress),
			ApprovalID:  approvalID,
			Expires:     time.Now().Add(60 * time.Second),
		}
		s.sessionMutex.Lock()
		if s.activeSession != nil {
			s.sessionMutex.Unlock()
			return remote.Session{}, errors.New("service: a remote session is already active")
		}
		s.activeSession = active
		s.sessionMutex.Unlock()
		go s.expireCastApproval(active)
		return session, nil
	}
	resolved, ok := s.resolveEndpoint(id)
	if !ok {
		return remote.Session{}, fmt.Errorf("service: unknown device %q", id)
	}
	if !s.Store.Trust.HasTarget(id) {
		return remote.Session{}, errors.New("service: pair the receiver before casting to it")
	}
	client, err := s.remoteClient(id)
	if err != nil {
		return remote.Session{}, err
	}
	bindAddress := localAddressToward(resolved.Address)
	if bindAddress == "" {
		return remote.Session{}, errors.New("service: cannot determine the local address for the receiver")
	}
	request.Host = bindAddress
	if err := remote.ValidateCastRequest(request); err != nil {
		return remote.Session{}, err
	}
	s.resetRemoteSession(ctx)
	server, err := s.startRemoteServerForCast(ctx, request, resolved.Address)
	if err != nil {
		return remote.Session{}, err
	}
	if _, err := client.Cast(ctx, id, request); err != nil {
		s.stopRemoteSession(ctx, server)
		return remote.Session{}, err
	}
	server.Session.PeerID = id
	server.Session.PeerAddress = resolved.Address
	server.Session.ServerAddress = bindAddress
	server.Session.Role = remote.RoleServer
	server.StopRemote = true
	s.sessionMutex.Lock()
	s.activeSession = server
	s.sessionMutex.Unlock()
	go s.watchCast(ctx, server.Session.SessionID, id, client)
	return server.Session, nil
}

func (s *Service) peerDisplayName(peerID, peerAddress string) string {
	if peer, ok := s.Registry.Get(peerID); ok && peer.Payload.Hostname != "" {
		return peer.Payload.Hostname
	}
	if peerAddress != "" {
		return peerAddress
	}
	if peerID != "" {
		return shortID(peerID)
	}
	return "a paired device"
}

func (s *Service) expireCastApproval(active *activeRemoteSession) {
	wait := time.Until(active.Expires)
	if wait > 0 {
		time.Sleep(wait)
	}
	s.sessionMutex.Lock()
	defer s.sessionMutex.Unlock()
	if s.activeSession == active && active.Session.State == remote.StateAwaitingApproval {
		active.Session.State = remote.StateFailed
		active.Session.Error = "cast approval timed out"
		s.activeSession = nil
	}
}

func (s *Service) PendingCasts(ctx context.Context) []httpapi.PendingCast {
	if err := s.requireLocal(ctx); err != nil {
		return []httpapi.PendingCast{}
	}
	s.sessionMutex.Lock()
	defer s.sessionMutex.Unlock()
	active := s.activeSession
	if active == nil || active.Session.State != remote.StateAwaitingApproval || active.ApprovalID == "" {
		return []httpapi.PendingCast{}
	}
	if time.Now().After(active.Expires) {
		return []httpapi.PendingCast{}
	}
	app := ""
	host := ""
	if active.CastRequest != nil {
		app = active.CastRequest.App
		host = active.CastRequest.Host
	}
	return []httpapi.PendingCast{{
		ID:          active.ApprovalID,
		SessionID:   active.Session.SessionID,
		PeerID:      active.PeerID,
		PeerName:    active.PeerName,
		PeerAddress: active.Peer,
		Host:        host,
		App:         app,
		Expires:     active.Expires,
	}}
}

func (s *Service) CastDecision(ctx context.Context, request httpapi.CastDecisionRequest) error {
	if err := s.requireLocal(ctx); err != nil {
		return err
	}
	s.sessionMutex.Lock()
	active := s.activeSession
	if active == nil || active.Session.State != remote.StateAwaitingApproval || active.ApprovalID == "" {
		s.sessionMutex.Unlock()
		return errors.New("service: no pending cast request")
	}
	if request.ID != active.ApprovalID {
		s.sessionMutex.Unlock()
		return errors.New("service: unknown cast approval")
	}
	if !request.Allow {
		active.Session.State = remote.StateFailed
		active.Session.Error = "cast denied"
		s.activeSession = nil
		s.sessionMutex.Unlock()
		return nil
	}
	if active.CastRequest == nil {
		s.sessionMutex.Unlock()
		return errors.New("service: pending cast request is incomplete")
	}
	castRequest := *active.CastRequest
	peerID := active.PeerID
	peerAddress := active.Peer
	sessionID := active.Session.SessionID
	s.activeSession = nil
	s.sessionMutex.Unlock()
	local, err := s.startLocalMoonlight(ctx, remote.Request{SessionID: sessionID, Pin: castRequest.Pin},
		castRequest.Host, castRequest.App, peerID, peerAddress)
	if err != nil {
		return err
	}
	local.Local = false
	s.sessionMutex.Lock()
	if s.activeSession != nil && s.activeSession != local {
		s.sessionMutex.Unlock()
		s.stopRemoteSession(ctx, local)
		return errors.New("service: a remote session is already active")
	}
	s.activeSession = local
	s.sessionMutex.Unlock()
	go s.watchActiveSession(context.Background(), local, nil)
	return nil
}

func (s *Service) watchCast(ctx context.Context, sessionID, receiverID string, client *httpapi.Client) {
	_ = sessionID
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.sessionMutex.Lock()
			active := s.activeSession
			s.sessionMutex.Unlock()
			if active == nil || active.Session.SessionID != sessionID {
				return
			}
			if active.Socket != "" {
				if _, statErr := os.Stat(active.Socket); statErr != nil {
					s.sessionMutex.Lock()
					if s.activeSession == active {
						s.activeSession = nil
					}
					s.sessionMutex.Unlock()
					s.stopRemoteSession(ctx, active)
					_ = client.RemoteStop(ctx, receiverID)
					return
				}
			}
			status, err := client.RemoteStatus(ctx, receiverID)
			if err != nil || !status.Active() {
				s.sessionMutex.Lock()
				if s.activeSession == active {
					s.activeSession = nil
				}
				s.sessionMutex.Unlock()
				s.stopRemoteSession(ctx, active)
				return
			}
		}
	}
}

func (s *Service) startRemoteServer(ctx context.Context, request remote.Request, peerAddress string) (remote.Session, error) {
	if !s.remoteConfig() {
		return remote.Session{}, errors.New("service: remote connections are disabled on this device")
	}
	if peerAddress == "" {
		return remote.Session{}, errors.New("service: remote in requires a peer address")
	}
	discovery := remote.DiscoverWithFallback(ctx, remote.ExecCommand, s.Store.Config.Account)
	if err := discovery.ValidateServer(); err != nil {
		return remote.Session{}, err
	}
	bindAddress := localAddressToward(peerAddress)
	if bindAddress == "" {
		return remote.Session{}, errors.New("service: cannot determine the local address for the peer")
	}
	session := remote.Session{
		SessionID:     request.SessionID,
		Role:          remote.RoleServer,
		State:         remote.StateStarting,
		Account:       discovery.Account,
		PeerAddress:   peerAddress,
		ServerAddress: bindAddress,
		Port:          remote.BasePort,
		App:           remote.DefaultApp,
		StartedAt:     time.Now().UTC(),
	}
	active, err := s.startHelper(ctx, session, discovery, "sunshine", []string{
		"--peer", peerAddress,
		"--bind-address", bindAddress,
		"--capture", s.Store.Config.Remote.Capture,
		"--output", s.Store.Config.Remote.Output,
		"--chooser", s.remoteChooser(),
		"--fontconfig-lib", s.RemoteFontconfigLib,
		"--idle-timeout", strconv.Itoa(s.Store.Config.Remote.IdleTimeout),
		"--sunshine-bin", s.remoteSunshine(),
		"--focus-command", discovery.FocusOutputCommand,
	}, request.Pin, true)
	if err != nil {
		return remote.Session{}, err
	}
	s.sessionMutex.Lock()
	if s.activeSession != nil {
		s.sessionMutex.Unlock()
		s.stopRemoteSession(ctx, active)
		return remote.Session{}, errors.New("service: a remote session is already active")
	}
	s.activeSession = active
	s.sessionMutex.Unlock()
	go s.watchActiveSession(context.Background(), active, nil)
	return active.Session, nil
}

func (s *Service) startRemoteServerForCast(ctx context.Context, request remote.CastRequest, peerAddress string) (*activeRemoteSession, error) {
	discovery := remote.DiscoverWithFallback(ctx, remote.ExecCommand, s.Store.Config.Account)
	bindAddress := localAddressToward(peerAddress)
	if bindAddress == "" {
		return nil, errors.New("service: cannot determine the local address for the receiver")
	}
	session := remote.Session{
		SessionID:     request.SessionID,
		Role:          remote.RoleServer,
		State:         remote.StateStarting,
		Account:       discovery.Account,
		PeerAddress:   peerAddress,
		ServerAddress: bindAddress,
		Port:          remote.BasePort,
		App:           request.App,
		StartedAt:     time.Now().UTC(),
	}
	active, err := s.startHelper(ctx, session, discovery, "sunshine", []string{
		"--peer", peerAddress,
		"--bind-address", bindAddress,
		"--capture", s.Store.Config.Remote.Capture,
		"--output", s.Store.Config.Remote.Output,
		"--chooser", s.remoteChooser(),
		"--fontconfig-lib", s.RemoteFontconfigLib,
		"--idle-timeout", strconv.Itoa(s.Store.Config.Remote.IdleTimeout),
		"--sunshine-bin", s.remoteSunshine(),
		"--focus-command", discovery.FocusOutputCommand,
	}, request.Pin, true)
	if err != nil {
		return nil, err
	}
	s.sessionMutex.Lock()
	if s.activeSession != nil {
		s.sessionMutex.Unlock()
		s.stopRemoteSession(ctx, active)
		return nil, errors.New("service: a remote session is already active")
	}
	s.activeSession = active
	s.sessionMutex.Unlock()
	return active, nil
}

func (s *Service) startLocalMoonlight(ctx context.Context, request remote.Request, host, app, peerID, peerAddress string) (*activeRemoteSession, error) {
	discovery := remote.DiscoverWithFallback(ctx, remote.ExecCommand, s.Store.Config.Account)
	if err := discovery.ValidateReceiver(); err != nil {
		return nil, err
	}
	session := remote.Session{
		SessionID:   request.SessionID,
		Role:        remote.RoleClient,
		State:       remote.StateStarting,
		Account:     discovery.Account,
		PeerID:      peerID,
		PeerAddress: peerAddress,
		Port:        remote.BasePort,
		App:         app,
		StartedAt:   time.Now().UTC(),
	}
	active, err := s.startHelper(ctx, session, discovery, "moonlight", []string{
		"--host", host,
		"--port", strconv.Itoa(remote.BasePort),
		"--app", app,
		"--moonlight-bin", s.remoteMoonlight(),
		"--xdotool", s.remoteXdotool(),
		"--xprop", s.remoteXprop(),
	}, request.Pin, false)
	if err != nil {
		return nil, err
	}
	return active, nil
}

func (s *Service) startHelper(ctx context.Context, session remote.Session, discovery remote.Discovery, mode string, args []string, pin string, firewall bool) (*activeRemoteSession, error) {
	uid := discovery.UID
	account := discovery.Account
	if uid == 0 && account != "" {
		if output, err := s.runner().Run(ctx, "", nil, "id", "-u", account); err == nil {
			uid, _ = strconv.Atoi(strings.TrimSpace(output))
		}
	}
	if uid == 0 {
		return nil, errors.New("service: cannot resolve the session account uid")
	}
	socketDir, err := os.MkdirTemp("", "nixconnect-session-")
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(socketDir, 0o700); err != nil {
		os.RemoveAll(socketDir)
		return nil, err
	}
	_ = os.Chown(socketDir, uid, uid)
	socket := filepath.Join(socketDir, "session.sock")
	unit := "nixconnect-" + mode + "-" + session.SessionID
	var firewallManager *netfw.Manager
	if firewall {
		firewallManager = netfw.NewManager(s.runner())
		if err := firewallManager.Apply(ctx, session.PeerAddress); err != nil {
			os.RemoveAll(socketDir)
			return nil, err
		}
	}
	command := []string{"systemd-run", "--unit", unit, "--collect", "--property=User=" + account}
	for _, entry := range discovery.Environment() {
		command = append(command, "--setenv="+entry)
	}
	if home := userHome(ctx, s.runner(), account); home != "" {
		command = append(command, "--setenv=HOME="+home)
	}
	command = append(command, "--", s.remoteHelper(), mode, "--socket", socket)
	command = append(command, args...)
	if _, err := s.runner().Run(ctx, "", nil, command[0], command[1:]...); err != nil {
		if firewallManager != nil {
			_ = firewallManager.Remove(ctx)
		}
		os.RemoveAll(socketDir)
		return nil, err
	}
	deadline := time.Now().Add(6 * time.Second)
	for {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		if time.Now().After(deadline) {
			_, _ = s.runner().Run(ctx, "", nil, "systemctl", "stop", unit)
			if firewallManager != nil {
				_ = firewallManager.Remove(ctx)
			}
			os.RemoveAll(socketDir)
			return nil, errors.New("service: the session helper did not start")
		}
		time.Sleep(50 * time.Millisecond)
	}
	response, err := helperRequest(socket, remote.SocketRequest{Op: remote.ClipboardOpPin, Pin: pin})
	if err != nil || response.Error != "" {
		_, _ = s.runner().Run(ctx, "", nil, "systemctl", "stop", unit)
		if firewallManager != nil {
			_ = firewallManager.Remove(ctx)
		}
		os.RemoveAll(socketDir)
		if err != nil {
			return nil, err
		}
		return nil, errors.New(response.Error)
	}
	session.State = remote.StateWaitingPairing
	active := &activeRemoteSession{
		Session:   session,
		Unit:      unit,
		Socket:    socket,
		SocketDir: socketDir,
		Account:   account,
		UID:       uid,
		PeerID:    session.PeerID,
		Peer:      session.PeerAddress,
		Server:    firewall,
		Firewall:  firewallManager,
		Local:     !firewall && mode == "moonlight" && session.PeerID != "",
	}
	return active, nil
}

func (s *Service) stopRemoteSession(ctx context.Context, active *activeRemoteSession) {
	if active == nil {
		return
	}
	if active.Unit != "" {
		_, _ = s.runner().Run(ctx, "", nil, "systemctl", "stop", active.Unit)
	}
	if active.Firewall != nil {
		_ = active.Firewall.Remove(ctx)
	}
	if active.SocketDir != "" {
		_ = os.RemoveAll(active.SocketDir)
	}
}

func (s *Service) refreshRemote(ctx context.Context, active *activeRemoteSession) *activeRemoteSession {
	if active == nil {
		return nil
	}
	if active.Socket != "" {
		if _, err := os.Stat(active.Socket); err != nil {
			s.stopRemoteSession(ctx, active)
			active.Session.State = remote.StateEnded
			active.Session.Connected = false
			return active
		}
		response, err := helperRequest(active.Socket, remote.SocketRequest{Op: remote.ClipboardOpStatus})
		if err == nil {
			active.Session.Connected = response.Connected
			if response.Connected {
				active.Session.State = remote.StateConnected
			} else if active.Session.State == remote.StateStarting || active.Session.State == remote.StateWaitingPairing {
				active.Session.State = remote.StateWaitingPairing
			}
		} else {
			s.stopRemoteSession(ctx, active)
			active.Session.State = remote.StateEnded
			active.Session.Connected = false
		}
	}
	return active
}

func (s *Service) RemoteStop(ctx context.Context, id string) error {
	id = s.resolveDevice(id)
	if err := s.requireManager(ctx); err != nil {
		return err
	}
	s.sessionMutex.Lock()
	active := s.activeSession
	managerOwned := active != nil && active.StopRemote
	if id == s.Store.Identity.Fingerprint() || managerOwned {
		s.activeSession = nil
		s.sessionMutex.Unlock()
		if active != nil {
			s.stopRemoteSession(ctx, active)
		}
		if active != nil && active.StopRemote && active.PeerID != "" {
			if client, err := s.remoteClient(active.PeerID); err == nil {
				_ = client.RemoteStop(ctx, active.PeerID)
			}
		}
		return nil
	}
	s.sessionMutex.Unlock()
	if id == s.Store.Identity.Fingerprint() {
		return nil
	}
	if !s.Store.Trust.HasTarget(id) {
		return nil
	}
	client, err := s.remoteClient(id)
	if err != nil {
		return err
	}
	return client.RemoteStop(ctx, id)
}

func (s *Service) RemoteStatus(ctx context.Context, id string) (remote.Session, error) {
	id = s.resolveDevice(id)
	if err := s.requireManager(ctx); err != nil {
		return remote.Session{}, err
	}
	s.sessionMutex.Lock()
	active := s.activeSession
	s.sessionMutex.Unlock()
	if active != nil && (id == s.Store.Identity.Fingerprint() || active.StopRemote) {
		active = s.refreshRemote(ctx, active)
		if active.Session.State == remote.StateEnded {
			s.sessionMutex.Lock()
			if s.activeSession == active {
				s.activeSession = nil
			}
			s.sessionMutex.Unlock()
			if active.StopRemote && active.PeerID != "" {
				if client, err := s.remoteClient(active.PeerID); err == nil {
					_ = client.RemoteStop(ctx, active.PeerID)
				}
			}
		}
		return active.Session, nil
	}
	if id == s.Store.Identity.Fingerprint() {
		if active == nil {
			return remote.Session{State: remote.StateEnded}, nil
		}
		return active.Session, nil
	}
	if !s.Store.Trust.HasTarget(id) {
		return remote.Session{}, errors.New("service: the device is not managed")
	}
	client, err := s.remoteClient(id)
	if err != nil {
		return remote.Session{}, err
	}
	return client.RemoteStatus(ctx, id)
}

func (s *Service) RemoteClipboardGet(ctx context.Context, id string) (remote.Clipboard, error) {
	id = s.resolveDevice(id)
	if err := s.requireManager(ctx); err != nil {
		return remote.Clipboard{}, err
	}
	if id == s.Store.Identity.Fingerprint() {
		s.sessionMutex.Lock()
		active := s.activeSession
		s.sessionMutex.Unlock()
		if active == nil || active.Socket == "" {
			return remote.Clipboard{}, errors.New("service: no active remote session")
		}
		response, err := helperRequest(active.Socket, remote.SocketRequest{Op: remote.ClipboardOpGet})
		if err != nil {
			return remote.Clipboard{}, err
		}
		if response.Error != "" {
			return remote.Clipboard{}, errors.New(response.Error)
		}
		return remote.Clipboard{SessionID: active.Session.SessionID, Text: response.Text}, nil
	}
	s.sessionMutex.Lock()
	active := s.activeSession
	s.sessionMutex.Unlock()
	if active != nil && active.Local && active.PeerID == id {
		return s.remoteClipboardGetTarget(ctx, id, active.Session.SessionID)
	}
	return s.remoteClipboardGetTarget(ctx, id, "")
}

func (s *Service) remoteClipboardGetTarget(ctx context.Context, id, sessionID string) (remote.Clipboard, error) {
	client, err := s.remoteClient(id)
	if err != nil {
		return remote.Clipboard{}, err
	}
	clipboard, err := client.RemoteClipboardGet(ctx, id)
	if err == nil && sessionID != "" {
		clipboard.SessionID = sessionID
	}
	return clipboard, err
}

func (s *Service) RemoteClipboardSet(ctx context.Context, id string, request remote.Clipboard) error {
	if err := remote.ValidateClipboardText(request.Text); err != nil {
		return err
	}
	id = s.resolveDevice(id)
	if err := s.requireManager(ctx); err != nil {
		return err
	}
	if id == s.Store.Identity.Fingerprint() {
		s.sessionMutex.Lock()
		active := s.activeSession
		s.sessionMutex.Unlock()
		if active == nil || active.Socket == "" {
			return errors.New("service: no active remote session")
		}
		response, err := helperRequest(active.Socket, remote.SocketRequest{Op: remote.ClipboardOpSet, Text: request.Text})
		if err != nil {
			return err
		}
		if response.Error != "" {
			return errors.New(response.Error)
		}
		return nil
	}
	client, err := s.remoteClient(id)
	if err != nil {
		return err
	}
	return client.RemoteClipboardSet(ctx, id, request)
}

func (s *Service) LocalClipboardGet(ctx context.Context) (remote.Clipboard, error) {
	if err := s.requireLocal(ctx); err != nil {
		return remote.Clipboard{}, err
	}
	s.sessionMutex.Lock()
	active := s.activeSession
	s.sessionMutex.Unlock()
	if active == nil || !active.Local || active.PeerID == "" || active.Session.Role != remote.RoleClient {
		return remote.Clipboard{}, errors.New("service: no active remote in session")
	}
	return s.remoteClipboardGetTarget(ctx, active.PeerID, active.Session.SessionID)
}

func (s *Service) LocalClipboardSet(ctx context.Context, request remote.Clipboard) error {
	if err := s.requireLocal(ctx); err != nil {
		return err
	}
	if err := remote.ValidateClipboardText(request.Text); err != nil {
		return err
	}
	s.sessionMutex.Lock()
	active := s.activeSession
	s.sessionMutex.Unlock()
	if active == nil || !active.Local || active.PeerID == "" || active.Session.Role != remote.RoleClient {
		return errors.New("service: no active remote in session")
	}
	client, err := s.remoteClient(active.PeerID)
	if err != nil {
		return err
	}
	return client.RemoteClipboardSet(ctx, active.PeerID, request)
}

func helperRequest(socket string, request remote.SocketRequest) (remote.SocketResponse, error) {
	connection, err := net.DialTimeout("unix", socket, 2*time.Second)
	if err != nil {
		return remote.SocketResponse{}, err
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(3 * time.Second))
	data, err := remote.EncodeSocket(request)
	if err != nil {
		return remote.SocketResponse{}, err
	}
	if _, err := connection.Write(data); err != nil {
		return remote.SocketResponse{}, err
	}
	var response remote.SocketResponse
	if err := remote.DecodeSocket(connection, &response); err != nil {
		return remote.SocketResponse{}, err
	}
	return response, nil
}

func localAddressToward(peer string) string {
	connection, err := net.DialTimeout("udp", net.JoinHostPort(peer, strconv.Itoa(remote.BasePort)), time.Second)
	if err != nil {
		return ""
	}
	defer connection.Close()
	address, ok := connection.LocalAddr().(*net.UDPAddr)
	if !ok {
		return ""
	}
	return address.IP.String()
}

func userHome(ctx context.Context, runner interface {
	Run(context.Context, string, []string, string, ...string) (string, error)
}, account string) string {
	output, err := runner.Run(ctx, "", nil, "getent", "passwd", account)
	if err == nil {
		fields := strings.Split(strings.TrimSpace(output), ":")
		if len(fields) >= 6 && fields[5] != "" {
			return fields[5]
		}
	}
	return "/home/" + account
}
