package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ojuny-project/nix-connect/internal/httpapi"
)

func TestCastPendingMessageShowsPrompt(t *testing.T) {
	value := model{}
	updated, _ := value.Update(castPendingMsg{list: []httpapi.PendingCast{{
		ID: "approval1", SessionID: "s1", PeerName: "den-laptop", PeerAddress: "192.168.2.10",
		Host: "192.168.2.10", App: "Desktop", Expires: time.Now().Add(60 * time.Second),
	}}})
	result := updated.(model)
	if result.castPrompt == nil || result.castPrompt.PeerName != "den-laptop" {
		t.Fatalf("cast prompt not set: %+v", result.castPrompt)
	}
	result.width = 120
	result.height = 40
	view := result.viewHome()
	if !strings.Contains(view, "Allow den-laptop to cast its screen to this device?") {
		t.Fatalf("cast prompt missing from view:\n%s", view)
	}
}

func TestCastDecisionKeysRequireClient(t *testing.T) {
	value := model{castPrompt: &httpapi.PendingCast{ID: "approval1"}}
	updated, cmd := value.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	result := updated.(model)
	if result.castPrompt != nil || cmd == nil {
		t.Fatalf("deny did not clear prompt or return command")
	}
}
