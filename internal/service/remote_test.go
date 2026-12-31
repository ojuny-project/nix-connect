package service

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/remote"
)

// INVENTORY: remote.service.1
func TestRemoteRequiresModuleEnable(t *testing.T) {
	service, _ := newTestService(t)
	if _, err := service.RemoteIn(localContext(), service.Store.Identity.Fingerprint(), remote.Request{SessionID: "s1", Pin: "1234"}); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("incoming remote in accepted while disabled: %v", err)
	}
	if _, err := service.Cast(localContext(), service.Store.Identity.Fingerprint(), remote.CastRequest{SessionID: "s1", Pin: "1234", Host: "10.0.0.1"}); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("incoming cast accepted while disabled: %v", err)
	}
	if _, err := service.RemoteIn(localContext(), "missing", remote.Request{SessionID: "s1", Pin: "1234"}); err == nil || !strings.Contains(err.Error(), "unknown device") {
		t.Fatalf("outbound remote in was blocked by the local toggle: %v", err)
	}
	if _, err := service.Cast(localContext(), "missing", remote.CastRequest{SessionID: "s1", Pin: "1234", Host: "10.0.0.1"}); err == nil || !strings.Contains(err.Error(), "unknown device") {
		t.Fatalf("outbound cast was blocked by the local toggle: %v", err)
	}
	if _, err := service.LocalClipboardGet(context.Background()); err == nil {
		t.Fatal("clipboard succeeded without a local caller")
	}
}

// INVENTORY: remote.service.2
func TestRemoteValidatesRequestBeforeDeviceLookup(t *testing.T) {
	service, store := newTestService(t)
	store.Config.Remote.Enable = true
	cases := []remote.Request{
		{SessionID: "bad/id", Pin: "1234"},
		{SessionID: "good", Pin: "12"},
		{SessionID: "", Pin: ""},
	}
	for _, request := range cases {
		if _, err := service.RemoteIn(context.Background(), "missing", request); err == nil {
			t.Fatalf("invalid request accepted: %+v", request)
		}
	}
	if _, err := service.Cast(context.Background(), "missing", remote.CastRequest{SessionID: "good", Pin: "1234", Host: "10.0.0.1", Port: 1234}); err == nil {
		t.Fatal("non-standard port accepted")
	}
}

func TestCastApprovalQueueAndDeny(t *testing.T) {
	service, store := newTestService(t)
	store.Config.Remote.Enable = true
	ctx := httpapi.WithPeer(context.Background(), "local")
	service.activeSession = &activeRemoteSession{
		Session: remote.Session{SessionID: "s1", Role: remote.RoleClient, State: remote.StateAwaitingApproval},
		PeerID:  "manager1", Peer: "192.168.2.10", PeerName: "laptop",
		ApprovalID: "approval1", Expires: time.Now().Add(time.Minute),
		CastRequest: &remote.CastRequest{SessionID: "s1", Pin: "1234", Host: "192.168.2.10", App: "Desktop"},
	}
	pending := service.PendingCasts(ctx)
	if len(pending) != 1 || pending[0].PeerName != "laptop" || pending[0].ID != "approval1" {
		t.Fatalf("unexpected pending casts %+v", pending)
	}
	if err := service.CastDecision(ctx, httpapi.CastDecisionRequest{ID: "wrong", Allow: true}); err == nil {
		t.Fatal("wrong approval id accepted")
	}
	if err := service.CastDecision(ctx, httpapi.CastDecisionRequest{ID: "approval1", Allow: false}); err != nil {
		t.Fatal(err)
	}
	if len(service.PendingCasts(ctx)) != 0 || service.activeSession != nil {
		t.Fatal("denied cast was not cleared")
	}
}

func TestRemoteInfoReportsConditionsAndSession(t *testing.T) {
	service, store := newTestService(t)
	store.Config.Remote.Enable = true
	info := service.remoteInfo(context.Background())
	if !info.Enabled {
		t.Fatal("remote info disabled")
	}
	socket := t.TempDir() + "/session.sock"
	if err := os.WriteFile(socket, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	service.activeSession = &activeRemoteSession{
		Session: remote.Session{SessionID: "s1", Role: remote.RoleServer, State: remote.StateConnected, Connected: true},
		Socket:  socket,
		Server:  true,
	}
	info = service.remoteInfo(context.Background())
	if !info.SessionActive || !info.SunshineRunning || info.SessionRole != remote.RoleServer || info.SessionState != remote.StateConnected {
		t.Fatalf("unexpected session info %+v", info)
	}
	service.activeSession.Server = false
	info = service.remoteInfo(context.Background())
	if info.SunshineRunning {
		t.Fatal("Moonlight session reported as Sunshine")
	}
}

// INVENTORY: remote.service.3
func TestLocalClipboardRequiresActiveSession(t *testing.T) {
	service, store := newTestService(t)
	store.Config.Remote.Enable = true
	ctx := httpapi.WithPeer(context.Background(), "local")
	if err := service.LocalClipboardSet(ctx, remote.Clipboard{Text: "hello"}); err == nil {
		t.Fatal("clipboard set without a session")
	}
	if _, err := service.LocalClipboardGet(ctx); err == nil {
		t.Fatal("clipboard get without a session")
	}
	if err := service.LocalClipboardSet(ctx, remote.Clipboard{Text: string(make([]byte, remote.MaxClipboardBytes+1))}); err == nil {
		t.Fatal("oversized clipboard text accepted")
	}
	if err := service.RemoteStop(ctx, ""); err != nil {
		t.Fatalf("stopping with no active session: %v", err)
	}
	_ = httpapi.PeerAddress(context.Background())
}
