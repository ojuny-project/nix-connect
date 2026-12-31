package service

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ojuny-project/nix-connect/internal/jobs"
	"github.com/ojuny-project/nix-connect/internal/registration"
)

func TestRunPushUpdatesUpstream(t *testing.T) {
	service, store := newTestService(t)
	work := flakeTestRepo(t, "main")
	bareParent := t.TempDir()
	bare := filepath.Join(bareParent, "remote.git")
	runGit(t, bareParent, "clone", "--bare", "-q", work, bare)
	cloneParent := t.TempDir()
	local := filepath.Join(cloneParent, "local")
	runGit(t, cloneParent, "clone", "-q", bare, local)
	flakeTestCommit(t, local, "local.nix", "local\n", "local change")
	head := runGit(t, local, "rev-parse", "HEAD")
	store.Registration = registration.Record{
		Repository: bare,
		Branch:     "main",
		Host:       "host",
		LocalPath:  local,
	}
	job, err := service.JobManager.Create(jobs.KindPush, store.Identity.Fingerprint(), store.Identity.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	if err := service.RunPush(context.Background(), job.ID); err != nil {
		t.Fatal(err)
	}
	if remote := runGit(t, bare, "rev-parse", "refs/heads/main"); remote != head {
		t.Fatalf("remote head is %q, want %q", remote, head)
	}
	lines, err := service.JobManager.Log(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(lines, "\n"), "pushed "+head) {
		t.Fatalf("push was not logged: %v", lines)
	}
}

func TestRunPushRequiresConfiguredUpstream(t *testing.T) {
	service, store := newTestService(t)
	local := flakeTestRepo(t, "main")
	store.Registration = registration.Record{
		Repository: "https://example.invalid/flake",
		Branch:     "main",
		Host:       "host",
		LocalPath:  local,
	}
	job, err := service.JobManager.Create(jobs.KindPush, store.Identity.Fingerprint(), store.Identity.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	if err := service.RunPush(context.Background(), job.ID); err == nil || err.Error() != "service: the local flake has no configured upstream" {
		t.Fatalf("unexpected push error: %v", err)
	}
}
