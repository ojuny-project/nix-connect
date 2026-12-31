package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ojuny-project/nix-connect/internal/deploy"
	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/jobs"
	"github.com/ojuny-project/nix-connect/internal/registration"
)

func TestSameRepositoryNormalizesCommonForms(t *testing.T) {
	cases := [][2]string{
		{"https://github.com/owner/repo", "github:owner/repo"},
		{"https://github.com/owner/repo.git", "git@github.com:owner/repo.git"},
		{"ssh://git@github.com/owner/repo.git", "github:owner/repo"},
		{"https://gitlab.com/group/repo/", "gitlab:group/repo"},
		{"path:/tmp/repo/", "/tmp/repo"},
		{"/tmp/repo", "path:/tmp/repo"},
	}
	for _, pair := range cases {
		if !sameRepository(pair[0], pair[1]) {
			t.Fatalf("%q and %q did not match", pair[0], pair[1])
		}
	}
	for _, pair := range [][2]string{
		{"https://github.com/owner/one", "https://github.com/owner/two"},
		{"", ""},
	} {
		if sameRepository(pair[0], pair[1]) {
			t.Fatalf("%q and %q matched", pair[0], pair[1])
		}
	}
}

func TestLocalUpdateSourcePullsMatchingUpstream(t *testing.T) {
	service, store := newTestService(t)
	remote := flakeTestRepo(t, "main")
	local := flakeTestClone(t, remote)
	flakeTestCommit(t, remote, "upstream.nix", "upstream\n", "upstream change")
	upstreamHead := runGit(t, remote, "rev-parse", "HEAD")
	store.Registration = registration.Record{
		Repository: "path:" + remote,
		Branch:     "main",
		Host:       "host",
		LocalPath:  local,
	}
	job, err := service.JobManager.Create(jobs.KindUpdate, store.Identity.Fingerprint(), store.Identity.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	path, err := service.localUpdateSource(context.Background(), job.ID, store.Registration.Repository, "main")
	if err != nil {
		t.Fatal(err)
	}
	if path != local {
		t.Fatalf("local source is %q, want %q", path, local)
	}
	if head := runGit(t, local, "rev-parse", "HEAD"); head != upstreamHead {
		t.Fatalf("local checkout was not pulled: %q, want %q", head, upstreamHead)
	}
	lines, err := service.JobManager.Log(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "pulled origin/main") || !strings.Contains(joined, "using local flake "+local) {
		t.Fatalf("local update was not logged: %v", lines)
	}
}

func TestLocalUpdateSourceFallsBackWhenUnmatched(t *testing.T) {
	service, store := newTestService(t)
	remote := flakeTestRepo(t, "main")
	local := flakeTestClone(t, remote)
	store.Registration = registration.Record{
		Repository: "https://github.com/owner/other",
		Branch:     "main",
		Host:       "host",
		LocalPath:  local,
	}
	job, err := service.JobManager.Create(jobs.KindUpdate, store.Identity.Fingerprint(), store.Identity.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	path, err := service.localUpdateSource(context.Background(), job.ID, "https://github.com/owner/other", "main")
	if err != nil || path != "" {
		t.Fatalf("unmatched repository did not fall back: %q %v", path, err)
	}
	path, err = service.localUpdateSource(context.Background(), job.ID, "path:"+remote, "other")
	if err != nil || path != "" {
		t.Fatalf("unmatched branch did not fall back: %q %v", path, err)
	}
}

func TestLocalUpdateSourceFailsOnDivergedHistory(t *testing.T) {
	service, store := newTestService(t)
	remote := flakeTestRepo(t, "main")
	local := flakeTestClone(t, remote)
	flakeTestCommit(t, remote, "remote.nix", "remote\n", "remote change")
	flakeTestCommit(t, local, "local.nix", "local\n", "local change")
	store.Registration = registration.Record{
		Repository: "path:" + remote,
		Branch:     "main",
		Host:       "host",
		LocalPath:  local,
	}
	job, err := service.JobManager.Create(jobs.KindUpdate, store.Identity.Fingerprint(), store.Identity.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.localUpdateSource(context.Background(), job.ID, store.Registration.Repository, "main"); err == nil || !strings.Contains(err.Error(), "pull local flake") {
		t.Fatalf("diverged pull was accepted: %v", err)
	}
}

type realGitRunner struct {
	*engineFakeRunner
}

func (r realGitRunner) Run(ctx context.Context, dir string, env []string, name string, args ...string) (string, error) {
	if name == "git" {
		return deploy.ExecRunner{}.Run(ctx, dir, env, name, args...)
	}
	return r.engineFakeRunner.Run(ctx, dir, env, name, args...)
}

func TestRunUpdateUsesLocalFlakeAfterPull(t *testing.T) {
	service, store := newTestService(t)
	store.Config.Kind = "installed"
	remote := flakeTestRepo(t, "main")
	local := flakeTestClone(t, remote)
	flakeTestCommit(t, remote, "upstream.nix", "upstream\n", "upstream change")
	upstreamHead := runGit(t, remote, "rev-parse", "HEAD")
	store.Registration = registration.Record{
		Repository: "path:" + remote,
		Branch:     "main",
		Host:       "host",
		LocalPath:  local,
	}
	runner := &engineFakeRunner{closure: "/nix/store/abc-system", activation: "/nix/store/abc-activation"}
	service.EngineRunner = realGitRunner{runner}
	job, err := service.JobManager.Create(jobs.KindUpdate, store.Identity.Fingerprint(), store.Identity.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	magic := false
	if err := service.RunUpdate(context.Background(), job.ID, store.Identity.Fingerprint(), httpapi.UpdateRequest{MagicRollback: &magic}); err != nil {
		t.Fatal(err)
	}
	if head := runGit(t, local, "rev-parse", "HEAD"); head != upstreamHead {
		t.Fatalf("local checkout was not pulled: %q, want %q", head, upstreamHead)
	}
	wrapper, err := os.ReadFile(filepath.Join(store.JobDir(job.ID), "flake.nix"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(wrapper), "path:"+filepath.Clean(local)) {
		t.Fatalf("update did not build from the local checkout: %s", wrapper)
	}
	if store.Registration.Repository != "path:"+remote || store.Registration.Branch != "main" {
		t.Fatalf("update changed the registration: %+v", store.Registration)
	}
	finished, _ := service.JobManager.Get(job.ID)
	if finished.State != jobs.StateSucceeded {
		t.Fatalf("unexpected job state %q: %s", finished.State, finished.Error)
	}
}

func TestRunUpdateStopsWhenLocalPullFails(t *testing.T) {
	service, store := newTestService(t)
	store.Config.Kind = "installed"
	remote := flakeTestRepo(t, "main")
	local := flakeTestClone(t, remote)
	flakeTestCommit(t, remote, "remote.nix", "remote\n", "remote change")
	flakeTestCommit(t, local, "local.nix", "local\n", "local change")
	store.Registration = registration.Record{
		Repository: "path:" + remote,
		Branch:     "main",
		Host:       "host",
		LocalPath:  local,
	}
	runner := &engineFakeRunner{closure: "/nix/store/abc-system", activation: "/nix/store/abc-activation"}
	service.EngineRunner = realGitRunner{runner}
	job, err := service.JobManager.Create(jobs.KindUpdate, store.Identity.Fingerprint(), store.Identity.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	magic := false
	if err := service.RunUpdate(context.Background(), job.ID, store.Identity.Fingerprint(), httpapi.UpdateRequest{MagicRollback: &magic}); err == nil || !strings.Contains(err.Error(), "pull local flake") {
		t.Fatalf("diverged update was accepted: %v", err)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("build or activation ran after the pull failed: %v", runner.calls)
	}
	if store.Registration.Repository != "path:"+remote || store.Registration.Branch != "main" {
		t.Fatalf("failed update changed the registration: %+v", store.Registration)
	}
}
