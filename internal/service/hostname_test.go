package service

import (
	"context"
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

func TestLiveDeployUsesTheRequestedHostname(t *testing.T) {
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
		Host:         "custom-host",
		Disk:         "/dev/sda",
		Account:      "alice",
		User:         "alice",
		UserPassword: "secret",
	}
	if err := service.RunDeploy(context.Background(), job.ID, store.Identity.Fingerprint(), request); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(runner.calls, "\n")
	for _, expected := range []string{
		"--hostname custom-host",
		"nixosConfigurations.custom-host.config.system.build.toplevel",
	} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("missing %q in the deploy calls:\n%s", expected, joined)
		}
	}
	if store.Registration.Host != "custom-host" {
		t.Fatalf("registration host = %q", store.Registration.Host)
	}
}
