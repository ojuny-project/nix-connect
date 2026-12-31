package gui

import (
	"testing"

	"github.com/ojuny-project/nix-connect/internal/httpapi"
)

func TestRemoteActionAvailability(t *testing.T) {
	value := NewModel(nil)
	value.Devices = []httpapi.Device{
		{ID: "self", Self: true, Managed: true, Remote: true},
		{ID: "peer", Managed: true, Remote: true},
		{ID: "plain", Managed: true},
	}
	value.Select(0)
	if value.actionAvailable("remotein") || value.actionAvailable("cast") {
		t.Fatal("remote actions enabled for self")
	}
	value.Select(1)
	if !value.actionAvailable("remotein") || !value.actionAvailable("cast") {
		t.Fatal("remote actions disabled for a remote-capable managed device")
	}
	value.Select(2)
	if value.actionAvailable("remotein") || value.actionAvailable("cast") {
		t.Fatal("remote actions enabled without remote capability")
	}
}
