package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/jobs"
)

func TestStatusPicksUpHostnameChanges(t *testing.T) {
	service, _ := newTestService(t)
	service.Hostname = ""
	name := "first-host"
	service.HostnameFunc = func() string { return name }
	if got := service.Status(localContext()).Hostname; got != "first-host" {
		t.Fatalf("initial hostname = %q", got)
	}
	name = "second-host"
	if got := service.Status(localContext()).Hostname; got != "second-host" {
		t.Fatalf("changed hostname = %q", got)
	}
}

func runOjunyHostnameDeploy(t *testing.T, host, hostname string) (string, string) {
	t.Helper()
	service, store := newTestService(t)
	store.Config.Kind = "live"
	service.InstallRoot = t.TempDir()
	runner := &engineFakeRunner{closure: "/nix/store/abc-system", allowOjuny: true}
	service.EngineRunner = runner
	job, err := service.JobManager.Create(
		jobs.KindDeploy,
		store.Identity.Fingerprint(),
		store.Identity.Fingerprint(),
	)
	if err != nil {
		t.Fatal(err)
	}
	request := httpapi.DeployRequest{
		Repository:   "https://example.invalid/flake",
		Branch:       "main",
		Host:         host,
		Hostname:     hostname,
		Disk:         "/dev/sda",
		Account:      "alice",
		User:         "alice",
		UserPassword: "secret",
	}
	if err := service.RunDeploy(context.Background(), job.ID, store.Identity.Fingerprint(), request); err != nil {
		t.Fatal(err)
	}
	return strings.Join(runner.calls, "\n"), store.Registration.Host
}

func TestLiveDeployUsesTheRequestedHostname(t *testing.T) {
	calls, registered := runOjunyHostnameDeploy(t, "flake-config", "custom-hostname")
	for _, expected := range []string{
		"--hostname custom-hostname",
		"nixosConfigurations.custom-hostname.config.system.build.toplevel",
	} {
		if !strings.Contains(calls, expected) {
			t.Fatalf("missing %q in the deploy calls:\n%s", expected, calls)
		}
	}
	if registered != "custom-hostname" {
		t.Fatalf("registration host = %q", registered)
	}
}

func TestGenericLiveDeployOverridesTheSystemHostname(t *testing.T) {
	service, store := newTestService(t)
	store.Config.Kind = "live"
	service.InstallRoot = t.TempDir()
	if err := os.MkdirAll(filepath.Join(service.InstallRoot, "etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(service.InstallRoot, "etc", "NIXOS"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	runner := &engineFakeRunner{closure: "/nix/store/abc-system"}
	service.EngineRunner = runner
	job, err := service.JobManager.Create(
		jobs.KindDeploy,
		store.Identity.Fingerprint(),
		store.Identity.Fingerprint(),
	)
	if err != nil {
		t.Fatal(err)
	}
	request := httpapi.DeployRequest{
		Repository: "https://example.invalid/flake",
		Branch:     "main",
		Host:       "flake-config",
		Hostname:   "custom-host",
		Disk:       "/dev/sda",
		Account:    "alice",
	}
	if err := service.RunDeploy(context.Background(), job.ID, store.Identity.Fingerprint(), request); err != nil {
		t.Fatal(err)
	}
	wrapper, err := os.ReadFile(filepath.Join(service.Store.JobDir(job.ID), "flake.nix"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(wrapper), `networking.hostName = lib.mkForce "custom-host"`) {
		t.Fatalf("generic wrapper does not override the hostname:\n%s", wrapper)
	}
	if !strings.Contains(strings.Join(runner.calls, "\n"), "nixosConfigurations.flake-config.config.system.build.toplevel") {
		t.Fatalf("generic deploy did not build the selected configuration:\n%s", strings.Join(runner.calls, "\n"))
	}
	if store.Registration.Host != "flake-config" {
		t.Fatalf("registration host = %q", store.Registration.Host)
	}
}

func TestLiveDeployFallsBackToTheConfigurationHostname(t *testing.T) {
	calls, registered := runOjunyHostnameDeploy(t, "flake-config", "")
	for _, expected := range []string{
		"--hostname flake-config",
		"nixosConfigurations.flake-config.config.system.build.toplevel",
	} {
		if !strings.Contains(calls, expected) {
			t.Fatalf("missing %q in the deploy calls:\n%s", expected, calls)
		}
	}
	if registered != "flake-config" {
		t.Fatalf("registration host = %q", registered)
	}
}
