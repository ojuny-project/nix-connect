package service

import (
	"context"
	"testing"

	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/remote"
)

// INVENTORY: remote.service.1
func TestRemoteRequiresModuleEnable(t *testing.T) {
	service, _ := newTestService(t)
	if _, err := service.RemoteIn(context.Background(), "device", remote.Request{SessionID: "s1", Pin: "1234"}); err == nil {
		t.Fatal("remote in succeeded while disabled")
	}
	if _, err := service.Cast(context.Background(), "device", remote.CastRequest{SessionID: "s1", Pin: "1234", Host: "10.0.0.1"}); err == nil {
		t.Fatal("cast succeeded while disabled")
	}
	if _, err := service.LocalClipboardGet(context.Background()); err == nil {
		t.Fatal("clipboard succeeded while disabled")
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
