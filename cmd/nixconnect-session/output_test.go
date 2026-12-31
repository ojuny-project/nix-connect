package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func writeDrmOutput(t *testing.T, root, connector, status, enabled string) {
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

func writeChooser(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "wlr-chooser")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestResolveSunshineOutputSingleOutput(t *testing.T) {
	root := t.TempDir()
	writeDrmOutput(t, root, "DP-1", "connected", "enabled")
	writeDrmOutput(t, root, "HDMI-A-1", "disconnected", "disabled")
	output, err := resolveSunshineOutput(context.Background(), "", "", "", "", root)
	if err != nil {
		t.Fatal(err)
	}
	if output != "DP-1" {
		t.Fatalf("unexpected output %q", output)
	}
}

func TestResolveSunshineOutputMultipleOutputsChooser(t *testing.T) {
	root := t.TempDir()
	writeDrmOutput(t, root, "DP-1", "connected", "enabled")
	writeDrmOutput(t, root, "HDMI-A-1", "connected", "enabled")
	chooser := writeChooser(t, "#!/bin/sh\nprintf '%s\\n' '{\"name\":\"HDMI-A-1\",\"type\":\"screen\"}'\n")
	output, err := resolveSunshineOutput(context.Background(), "", chooser, "", "", root)
	if err != nil {
		t.Fatal(err)
	}
	if output != "HDMI-A-1" {
		t.Fatalf("unexpected output %q", output)
	}
}

func TestResolveSunshineOutputAvailableOverride(t *testing.T) {
	root := t.TempDir()
	writeDrmOutput(t, root, "DP-1", "connected", "enabled")
	writeDrmOutput(t, root, "HDMI-A-1", "connected", "enabled")
	output, err := resolveSunshineOutput(context.Background(), "DP-1", "", "", "", root)
	if err != nil {
		t.Fatal(err)
	}
	if output != "DP-1" {
		t.Fatalf("unexpected output %q", output)
	}
	if _, err := resolveSunshineOutput(context.Background(), "DP-2", "", "", "", root); err == nil {
		t.Fatal("missing output accepted")
	}
}

func TestResolveSunshineOutputCancelledChooser(t *testing.T) {
	root := t.TempDir()
	writeDrmOutput(t, root, "DP-1", "connected", "enabled")
	writeDrmOutput(t, root, "HDMI-A-1", "connected", "enabled")
	chooser := writeChooser(t, "#!/bin/sh\nexit 1\n")
	_, err := resolveSunshineOutput(context.Background(), "", chooser, "", "", root)
	if !errors.Is(err, errOutputCancelled) {
		t.Fatalf("unexpected error %v", err)
	}
}

func TestResolveSunshineOutputFocusedFallback(t *testing.T) {
	root := t.TempDir()
	writeDrmOutput(t, root, "DP-1", "connected", "enabled")
	writeDrmOutput(t, root, "DP-2", "connected", "enabled")
	focus := writeChooser(t, "#!/bin/sh\nprintf '%s\\n' '{\"monitor\":\"DP-2\"}'\n")
	output, err := resolveSunshineOutput(context.Background(), "", "/nonexistent/chooser", "", focus, root)
	if err != nil {
		t.Fatal(err)
	}
	if output != "DP-2" {
		t.Fatalf("unexpected output %q", output)
	}
}

func TestChooseSunshineOutputSetsFontconfigLibraryPath(t *testing.T) {
	t.Setenv("LD_LIBRARY_PATH", "")
	chooser := writeChooser(t, "#!/bin/sh\nprintf '{\"name\":\"%s\",\"type\":\"screen\"}\\n' \"$LD_LIBRARY_PATH\"\n")
	output, err := chooseSunshineOutput(context.Background(), chooser, "/custom/fontconfig/lib")
	if err != nil {
		t.Fatal(err)
	}
	if output != "/custom/fontconfig/lib" {
		t.Fatalf("unexpected output %q", output)
	}
}

func TestParseChooserOutput(t *testing.T) {
	output, err := parseChooserOutput([]byte("{\"name\":\"DP-1\",\"type\":\"screen\"}\n"))
	if err != nil || output != "DP-1" {
		t.Fatalf("unexpected parse %q %v", output, err)
	}
	if _, err := parseChooserOutput([]byte("not json\n")); err == nil {
		t.Fatal("invalid output accepted")
	}
}
