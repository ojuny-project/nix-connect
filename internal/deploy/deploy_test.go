package deploy

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// INVENTORY: deploy.7.1
// INVENTORY: deploy.7.2
// INVENTORY: deploy.9.1
// INVENTORY: deploy.12.3
func TestCanaryLifecycle(t *testing.T) {
	temp := t.TempDir()
	path := CanaryPath(temp, "/nix/store/abc123-system")
	if filepath.Base(path) != "deploy-rs-canary-abc123" {
		t.Fatalf("unexpected canary path %s", path)
	}
	if err := ArmCanary(path); err != nil {
		t.Fatal(err)
	}
	if err := ValidateCanary(path); err != nil {
		t.Fatal(err)
	}
	if err := ConfirmCanary(path); err != nil {
		t.Fatal(err)
	}
	if err := ValidateCanary(path); err == nil {
		t.Fatal("canary still exists")
	}
}

// INVENTORY: deploy.10.1
func TestWaitForConfirmation(t *testing.T) {
	temp := t.TempDir()
	path := CanaryPath(temp, "/nix/store/abc-system")
	if err := ArmCanary(path); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(50 * time.Millisecond)
		_ = ConfirmCanary(path)
	}()
	if err := WaitForConfirmation(context.Background(), path, time.Second); err != nil {
		t.Fatal(err)
	}
}

// INVENTORY: deploy.10.3
func TestWaitForConfirmationTimesOut(t *testing.T) {
	temp := t.TempDir()
	path := CanaryPath(temp, "/nix/store/abc-system")
	if err := ArmCanary(path); err != nil {
		t.Fatal(err)
	}
	if err := WaitForConfirmation(context.Background(), path, 30*time.Millisecond); err != ErrConfirmationTimeout {
		t.Fatalf("expected timeout, got %v", err)
	}
}

func TestWaitForCanary(t *testing.T) {
	temp := t.TempDir()
	path := CanaryPath(temp, "/nix/store/abc-system")
	go func() {
		time.Sleep(50 * time.Millisecond)
		_ = ArmCanary(path)
	}()
	if err := WaitForCanary(context.Background(), path, time.Second); err != nil {
		t.Fatal(err)
	}
}

func TestWaitForCanaryTimesOut(t *testing.T) {
	temp := t.TempDir()
	path := CanaryPath(temp, "/nix/store/abc-system")
	if err := WaitForCanary(context.Background(), path, 30*time.Millisecond); err != ErrCanaryTimeout {
		t.Fatalf("expected canary timeout, got %v", err)
	}
}

func TestWrapperContainsTargetSettings(t *testing.T) {
	spec := WrapperSpec{
		TargetURL: "https://example.invalid/flake",
		Host:      "workstation",
		System:    "x86_64-linux",
		Account:   "alice",
	}
	wrapper := InstallWrapper(spec)
	for _, expected := range []string{"workstation", "alice", "x86_64-linux", "deploy-rs"} {
		if !strings.Contains(wrapper, expected) {
			t.Fatalf("wrapper is missing %q:\n%s", expected, wrapper)
		}
	}
	if strings.Contains(wrapper, "disko") {
		t.Fatalf("the wrapper still injects a disk layout:\n%s", wrapper)
	}
}

// INVENTORY: deploy.24.3
func TestWriteWrapper(t *testing.T) {
	dir := t.TempDir()
	spec := WrapperSpec{
		TargetURL: "https://example.invalid/flake",
		Host:      "host",
		System:    "x86_64-linux",
		Account:   "alice",
	}
	if err := WriteWrapper(dir, spec, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "flake.nix")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"disko.nix", "admin-key.nix"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("the install wrapper wrote %s", name)
		}
	}
}

func TestRollbackScript(t *testing.T) {
	script := RollbackScript("/nix/store/previous-system", "activate --magic-rollback")
	if !strings.Contains(script, "/nix/store/previous-system") {
		t.Fatal("rollback script lost the previous system")
	}
	if !strings.Contains(script, "systemctl reboot") {
		t.Fatal("rollback script does not reboot")
	}
}
