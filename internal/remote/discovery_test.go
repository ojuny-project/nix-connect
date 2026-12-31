package remote

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeDRMConnector(t *testing.T, root, connector, status, enabled string) {
	t.Helper()
	directory := filepath.Join(root, "card0-"+connector)
	if err := os.MkdirAll(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "status"), []byte(status+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "enabled"), []byte(enabled+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDisplayOutputs(t *testing.T) {
	root := t.TempDir()
	writeDRMConnector(t, root, "DP-1", "connected", "enabled")
	writeDRMConnector(t, root, "HDMI-A-1", "connected", "disabled")
	writeDRMConnector(t, root, "DP-2", "disconnected", "disabled")
	writeDRMConnector(t, root, "Virtual-1", "connected", "enabled")
	outputs := DisplayOutputs(root)
	if len(outputs) != 2 || outputs[0] != "DP-1" || outputs[1] != "Virtual-1" {
		t.Fatalf("unexpected outputs %v", outputs)
	}
	if !DisplayPresent(root) {
		t.Fatal("display not detected")
	}
}

func TestDiscoveryEnvironmentIncludesXDG(t *testing.T) {
	discovery := Discovery{
		RuntimeDir:        "/run/user/1000",
		WaylandDisplay:    "wayland-0",
		XDGDataDirs:       "/nix/store/fonts/share",
		XDGConfigDirs:     "/etc/xdg",
		XDGCurrentDesktop: "mango:wlroots",
		XDGSessionType:    "wayland",
		XDGSessionDesktop: "ojuny",
	}
	joined := strings.Join(discovery.Environment(), "\n")
	for _, expected := range []string{
		"XDG_RUNTIME_DIR=/run/user/1000",
		"WAYLAND_DISPLAY=wayland-0",
		"XDG_DATA_DIRS=/nix/store/fonts/share",
		"XDG_CONFIG_DIRS=/etc/xdg",
		"XDG_CURRENT_DESKTOP=mango:wlroots",
		"XDG_SESSION_TYPE=wayland",
		"XDG_SESSION_DESKTOP=ojuny",
	} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("missing %q in environment:\n%s", expected, joined)
		}
	}
}
