package deploy

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runRollback(t *testing.T, script string) (string, int) {
	t.Helper()
	directory := t.TempDir()
	path := filepath.Join(directory, "rollback.sh")
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(directory, "log")
	bin := filepath.Join(directory, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"nix-env", "systemctl", "switch-to-configuration"} {
		body := "#!/bin/sh\necho \"" + name + " $*\" >> " + log + "\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	command := exec.Command("sh", path)
	command.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
	_ = command.Run()
	data, _ := os.ReadFile(log)
	return string(data), command.ProcessState.ExitCode()
}

// INVENTORY: deploy.19.1
func TestRollbackHeader(t *testing.T) {
	script := RollbackScript("/prev", "true")
	if !strings.HasPrefix(script, "#!/bin/sh\n") || !strings.Contains(script, "set -u") {
		t.Fatalf("unexpected header:\n%s", script)
	}
}

// INVENTORY: deploy.19.2
func TestRollbackSuccessKeepsTheProfile(t *testing.T) {
	log, code := runRollback(t, RollbackScript("/nix/store/prev", "true"))
	if code != 0 {
		t.Fatalf("unexpected exit code %d", code)
	}
	if strings.Contains(log, "nix-env") {
		t.Fatalf("profile changed: %q", log)
	}
}

// INVENTORY: deploy.19.3
func TestRollbackFailureSetsThePreviousSystem(t *testing.T) {
	log, _ := runRollback(t, RollbackScript("/nix/store/prev", "false"))
	if !strings.Contains(log, "nix-env --profile /nix/var/nix/profiles/system --set /nix/store/prev") {
		t.Fatalf("profile was not set: %q", log)
	}
}

// INVENTORY: deploy.19.4
func TestRollbackUpdatesBootAndReboots(t *testing.T) {
	script := RollbackScript("/nix/store/prev", "false")
	if !strings.Contains(script, "/nix/var/nix/profiles/system/bin/switch-to-configuration boot") {
		t.Fatalf("boot update is missing:\n%s", script)
	}
	log, _ := runRollback(t, script)
	if !strings.Contains(log, "systemctl reboot") {
		t.Fatalf("reboot is missing: %q", log)
	}
}

// INVENTORY: deploy.19.5
func TestRollbackWithoutPreviousSystem(t *testing.T) {
	log, code := runRollback(t, RollbackScript("", "false"))
	if code == 0 {
		t.Fatal("empty previous system exited 0")
	}
	if strings.Contains(log, "nix-env") {
		t.Fatalf("profile changed: %q", log)
	}
}

// INVENTORY: deploy.19.6
func TestRollbackQuotesThePreviousSystem(t *testing.T) {
	previous := "/nix/store/prev with space"
	script := RollbackScript(previous, "false")
	if !strings.Contains(script, `"`+previous+`"`) {
		t.Fatalf("previous system is not quoted:\n%s", script)
	}
}
