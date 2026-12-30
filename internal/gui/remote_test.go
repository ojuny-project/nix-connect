package gui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/registration"
)

func TestRemoteCheckoutPathUsesHostnameAndShortID(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path, err := remoteCheckoutPath(httpapi.Device{Hostname: "target", ShortID: "abcd1234"})
	if err != nil {
		t.Fatal(err)
	}
	expected := filepath.Join(home, "repos", "remote", "target-abcd1234")
	if path != expected {
		t.Fatalf("unexpected remote checkout path %q, want %q", path, expected)
	}
}

func TestRemoteSettingsAvailabilityListsEveryMissingRequirement(t *testing.T) {
	device := httpapi.Device{ID: "peer", Managed: true}
	enabled, missing := remoteSettingsAvailability(device, RegistrationState{}, "", false)
	if enabled {
		t.Fatal("remote settings was enabled without the executable or registration")
	}
	joined := strings.Join(missing, "\n")
	for _, expected := range []string{
		"nix-settings-gui is not installed",
		"device registration is not loaded",
	} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("missing list is missing %q: %v", expected, missing)
		}
	}

	state := RegistrationState{Loaded: true, Record: registration.Record{Host: "host"}}
	enabled, missing = remoteSettingsAvailability(device, state, "/bin/nix-settings-gui", true)
	if enabled {
		t.Fatal("remote settings was enabled without repository or branch")
	}
	joined = strings.Join(missing, "\n")
	if !strings.Contains(joined, "repository is missing") || !strings.Contains(joined, "branch is missing") {
		t.Fatalf("unexpected missing list: %v", missing)
	}

	state.Record.Repository = "https://example.invalid/flake"
	state.Record.Branch = "main"
	enabled, missing = remoteSettingsAvailability(device, state, "/bin/nix-settings-gui", true)
	if !enabled || len(missing) != 0 {
		t.Fatalf("registered device was unavailable: %v", missing)
	}
	if tooltip := remoteSettingsTooltip(enabled, missing, "/home/den/repos/remote/host-1"); !strings.Contains(tooltip, "/home/den/repos/remote/host-1") {
		t.Fatalf("enabled tooltip does not name the path: %q", tooltip)
	}
	if tooltip := remoteSettingsTooltip(false, []string{"repository is missing"}, ""); !strings.Contains(tooltip, "repository is missing") {
		t.Fatalf("disabled tooltip does not list the missing requirement: %q", tooltip)
	}
}

func TestRemoteSettingsAvailabilityRejectsUnmanagedDevice(t *testing.T) {
	enabled, missing := remoteSettingsAvailability(httpapi.Device{ID: "peer"}, RegistrationState{}, "/bin/nix-settings-gui", true)
	if enabled {
		t.Fatal("remote settings was enabled for an unmanaged device")
	}
	if len(missing) != 1 || missing[0] != "device registration is unavailable" {
		t.Fatalf("unexpected missing list: %v", missing)
	}
}

func TestRemoteSettingsArguments(t *testing.T) {
	args := remoteSettingsArgs("/home/den/repos/remote/target-abcd1234")
	if len(args) != 2 || args[0] != "--remote" || args[1] != "/home/den/repos/remote/target-abcd1234" {
		t.Fatalf("unexpected arguments: %v", args)
	}
}

func gitTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	if dir != "" {
		command.Dir = dir
	}
	command.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.invalid",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.invalid",
	)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

func gitRepo(t *testing.T, branch string) string {
	t.Helper()
	dir := t.TempDir()
	gitTest(t, dir, "init", "-b", branch)
	gitTest(t, dir, "config", "user.name", "test")
	gitTest(t, dir, "config", "user.email", "test@example.invalid")
	if err := os.WriteFile(filepath.Join(dir, "flake.nix"), []byte(branch), 0o644); err != nil {
		t.Fatal(err)
	}
	gitTest(t, dir, "add", "flake.nix")
	gitTest(t, dir, "commit", "-m", "initial")
	return dir
}

func commitFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	gitTest(t, dir, "add", name)
	gitTest(t, dir, "commit", "-m", "update "+name)
}

func TestPrepareRemoteCheckoutClonesPullsAndReplaces(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	device := httpapi.Device{ID: "abcdef", ShortID: "abcd1234", Hostname: "target"}
	record := registration.Record{Repository: "path:" + gitRepo(t, "main"), Branch: "main"}

	path, err := prepareRemoteCheckout(context.Background(), device, record)
	if err != nil {
		t.Fatal(err)
	}
	expected := filepath.Join(home, "repos", "remote", "target-abcd1234")
	if path != expected {
		t.Fatalf("unexpected checkout path %q", path)
	}
	content, err := os.ReadFile(filepath.Join(path, "flake.nix"))
	if err != nil || string(content) != "main" {
		t.Fatalf("unexpected cloned flake %q: %v", content, err)
	}

	commitFile(t, gitRemoteURL(record.Repository), "flake.nix", "updated")
	if _, err := prepareRemoteCheckout(context.Background(), device, record); err != nil {
		t.Fatal(err)
	}
	content, err = os.ReadFile(filepath.Join(path, "flake.nix"))
	if err != nil || string(content) != "updated" {
		t.Fatalf("pull did not update the checkout %q: %v", content, err)
	}

	replacement := gitRepo(t, "release")
	record.Repository = "path:" + replacement
	record.Branch = "release"
	if _, err := prepareRemoteCheckout(context.Background(), device, record); err != nil {
		t.Fatal(err)
	}
	content, err = os.ReadFile(filepath.Join(path, "flake.nix"))
	if err != nil || string(content) != "release" {
		t.Fatalf("replacement checkout has %q: %v", content, err)
	}
	if branch := gitTest(t, path, "rev-parse", "--abbrev-ref", "HEAD"); branch != "release" {
		t.Fatalf("replacement checkout is on %q", branch)
	}
	if origin := gitTest(t, path, "config", "--get", "remote.origin.url"); strings.TrimSuffix(origin, "/") != strings.TrimSuffix(replacement, "/") {
		t.Fatalf("replacement origin is %q", origin)
	}

	gitTest(t, replacement, "checkout", "-b", "device")
	commitFile(t, replacement, "flake.nix", "device")
	record.Branch = "device"
	if _, err := prepareRemoteCheckout(context.Background(), device, record); err != nil {
		t.Fatal(err)
	}
	if branch := gitTest(t, path, "rev-parse", "--abbrev-ref", "HEAD"); branch != "device" {
		t.Fatalf("branch replacement checkout is on %q", branch)
	}
}
