package remote

import (
	"os"
	"path/filepath"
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
