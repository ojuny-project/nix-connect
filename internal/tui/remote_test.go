package tui

import (
	"strings"
	"testing"

	"github.com/ojuny-project/nix-connect/internal/remote"
)

func TestRemoteMessageUpdatesModel(t *testing.T) {
	value := model{}
	updated, _ := value.Update(remoteMsg{
		device: "target",
		session: remote.Session{
			SessionID: "s1", Role: remote.RoleServer, State: remote.StateWaitingPairing,
			PeerAddress: "192.168.2.50",
		},
	})
	result := updated.(model)
	if result.remoteSession == nil || result.remoteSession.PeerAddress != "192.168.2.50" || result.remoteDevice != "target" {
		t.Fatalf("remote message not applied: %+v", result.remoteSession)
	}
	result.width = 120
	result.height = 40
	view := result.statusPanel(80)
	if !strings.Contains(view, "Remote") || !strings.Contains(view, "waiting_pairing") {
		t.Fatalf("remote state missing from view:\n%s", view)
	}
}
