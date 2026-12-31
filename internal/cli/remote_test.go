package cli

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/remote"
)

func (s *scriptedService) RemoteIn(context.Context, string, remote.Request) (remote.Session, error) {
	return s.remoteSession, s.err
}
func (s *scriptedService) Cast(context.Context, string, remote.CastRequest) (remote.Session, error) {
	return s.remoteSession, s.err
}
func (s *scriptedService) RemoteStop(context.Context, string) error {
	s.remoteStopped = true
	return s.err
}
func (s *scriptedService) RemoteStatus(context.Context, string) (remote.Session, error) {
	return s.remoteSession, s.err
}
func (s *scriptedService) RemoteClipboardGet(context.Context, string) (remote.Clipboard, error) {
	return remote.Clipboard{}, s.err
}
func (s *scriptedService) RemoteClipboardSet(context.Context, string, remote.Clipboard) error {
	return s.err
}
func (s *scriptedService) LocalClipboardGet(context.Context) (remote.Clipboard, error) {
	return remote.Clipboard{}, s.err
}
func (s *scriptedService) LocalClipboardSet(context.Context, remote.Clipboard) error {
	return s.err
}

// INVENTORY: remote.cli.1
func TestRemoteStatusAndStopCommands(t *testing.T) {
	service := &scriptedService{remoteSession: remote.Session{
		SessionID: "s1", Role: remote.RoleServer, State: remote.StateWaitingPairing, PeerAddress: "192.168.2.50",
	}}
	output, err := runScripted(t, service, "remote", "status", "target")
	if err != nil {
		t.Fatal(err)
	}
	var session remote.Session
	if err := json.Unmarshal([]byte(output), &session); err != nil {
		t.Fatalf("output %q: %v", output, err)
	}
	if session.SessionID != "s1" || session.PeerAddress != "192.168.2.50" {
		t.Fatalf("unexpected session %+v", session)
	}
	if _, err := runScripted(t, service, "remote", "stop", "target"); err != nil {
		t.Fatal(err)
	}
	if !service.remoteStopped {
		t.Fatal("remote stop was not called")
	}
}

// INVENTORY: remote.cli.2
func TestRemoteInCommandFinishesWhenSessionEnds(t *testing.T) {
	service := &scriptedService{remoteSession: remote.Session{SessionID: "s1", State: remote.StateEnded}}
	output, err := runScripted(t, service, "remote-in", "target")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output, `"sessionId": "s1"`) {
		t.Fatalf("unexpected output %q", output)
	}
}

var _ httpapi.RemoteService = (*scriptedService)(nil)
