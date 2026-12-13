package service

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/jobs"
)

func TestRunLiveDeployRecordsTemplateBranding(t *testing.T) {
	cases := []struct {
		name  string
		ojuny bool
		want  bool
	}{
		{name: "ojuny template", ojuny: true, want: true},
		{name: "generic flake", ojuny: false, want: false},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			service, store := newTestService(t)
			store.Config.Kind = "live"
			service.InstallRoot = t.TempDir()
			if !testCase.ojuny {
				if err := os.MkdirAll(filepath.Join(service.InstallRoot, "etc"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(service.InstallRoot, "etc", "NIXOS"), nil, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			service.EngineRunner = &engineFakeRunner{
				closure:    "/nix/store/abc-system",
				allowOjuny: testCase.ojuny,
			}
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
				Host:         "host",
				Disk:         "/dev/sda",
				Account:      "alice",
				User:         "alice",
				UserPassword: "secret",
			}
			if err := service.RunDeploy(context.Background(), job.ID, store.Identity.Fingerprint(), request); err != nil {
				t.Fatal(err)
			}
			finished, ok := service.JobManager.Get(job.ID)
			if !ok {
				t.Fatal("the job disappeared after the deploy")
			}
			if finished.State != jobs.StateSucceeded {
				t.Fatalf("unexpected job state %q: %s", finished.State, finished.Error)
			}
			if finished.Ojuny != testCase.want {
				t.Fatalf("ojuny flag = %v, want %v", finished.Ojuny, testCase.want)
			}
		})
	}
}
