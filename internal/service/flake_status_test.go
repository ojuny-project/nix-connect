package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ojuny-project/nix-connect/internal/deploy"
	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/registration"
)

func flakeTestRepo(t *testing.T, branch string) string {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", branch)
	if err := os.WriteFile(filepath.Join(dir, "flake.nix"), []byte(branch+" "+dir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", "flake.nix")
	runGit(t, dir, "commit", "-qm", "initial")
	return dir
}

func flakeTestCommit(t *testing.T, dir, name, content, message string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", name)
	runGit(t, dir, "commit", "-qm", message)
}

func flakeTestClone(t *testing.T, remote string) string {
	t.Helper()
	parent := t.TempDir()
	local := filepath.Join(parent, "clone")
	runGit(t, parent, "clone", "-q", remote, local)
	return local
}

func TestFlakeStatusReportsRelatedAheadAndBehind(t *testing.T) {
	service, _ := newTestService(t)
	ctx := context.Background()
	remote := flakeTestRepo(t, "main")
	local := flakeTestClone(t, remote)
	record := registration.Record{
		Repository: "path:" + remote,
		Branch:     "main",
		Host:       "host",
		LocalPath:  local,
	}

	status := service.flakeStatus(ctx, record)
	if status.Comparison != httpapi.FlakeRelated || status.Ahead != 0 || status.Behind != 0 {
		t.Fatalf("unexpected initial status: %+v", status)
	}
	if status.LocalPath != local || status.LocalBranch != "main" {
		t.Fatalf("unexpected local details: %+v", status)
	}
	if status.UpstreamURL != remote || status.UpstreamBranch != "main" {
		t.Fatalf("unexpected upstream: %+v", status)
	}
	if status.LocalRevision == "" || status.LocalRevision != status.RegisteredRevision {
		t.Fatalf("unexpected revisions: %+v", status)
	}

	if status.Unpushed != 0 {
		t.Fatalf("clean checkout reported unpushed commits: %+v", status)
	}
	flakeTestCommit(t, local, "local.nix", "local\n", "local change")
	status = service.flakeStatus(ctx, record)
	if status.Comparison != httpapi.FlakeRelated || status.Ahead != 1 || status.Behind != 0 {
		t.Fatalf("unexpected ahead status: %+v", status)
	}
	if status.Unpushed != 1 {
		t.Fatalf("unpushed commit count = %d, want 1", status.Unpushed)
	}

	flakeTestCommit(t, remote, "remote.nix", "remote\n", "remote change")
	status = service.flakeStatus(ctx, record)
	if status.Comparison != httpapi.FlakeRelated || status.Ahead != 1 || status.Behind != 1 {
		t.Fatalf("unexpected diverged status: %+v", status)
	}
}

func TestFlakeStatusReportsNonRelatedHistory(t *testing.T) {
	service, _ := newTestService(t)
	remote := flakeTestRepo(t, "main")
	local := flakeTestRepo(t, "main")
	record := registration.Record{
		Repository: "path:" + remote,
		Branch:     "main",
		Host:       "host",
		LocalPath:  local,
	}
	status := service.flakeStatus(context.Background(), record)
	if status.Comparison != httpapi.FlakeNonRelated {
		t.Fatalf("unexpected comparison: %+v", status)
	}
	if status.Ahead != 0 || status.Behind != 0 {
		t.Fatalf("non-related history reported counts: %+v", status)
	}
	if status.RegisteredRevision == "" || status.LocalRevision == "" {
		t.Fatalf("revisions are missing: %+v", status)
	}
}

func TestFlakeStatusReportsUnregisteredAndUnavailable(t *testing.T) {
	service, store := newTestService(t)
	ctx := context.Background()
	status := service.flakeStatus(ctx, registration.Record{})
	if status.Comparison != httpapi.FlakeNotRegistered {
		t.Fatalf("unexpected unregistered status: %+v", status)
	}

	missing := filepath.Join(t.TempDir(), "missing")
	record := registration.Record{
		Repository: "https://example.invalid/flake",
		Branch:     "main",
		Host:       "host",
		LocalPath:  missing,
	}
	status = service.flakeStatus(ctx, record)
	if status.Comparison != httpapi.FlakeUnavailable || status.Error == "" || status.LocalPath != missing {
		t.Fatalf("unexpected missing local status: %+v", status)
	}

	remote := flakeTestRepo(t, "main")
	fallback := registration.Record{Repository: "path:" + remote, Branch: "main", Host: "host"}
	status = service.flakeStatus(ctx, fallback)
	if status.LocalPath != remote || status.Comparison != httpapi.FlakeRelated {
		t.Fatalf("local path registration did not resolve: %+v", status)
	}

	store.Config.Account = "nixconnect-missing-account"
	remoteRecord := registration.Record{Repository: "https://example.invalid/flake", Branch: "main", Host: "host"}
	status = service.flakeStatus(ctx, remoteRecord)
	if status.LocalPath == "" || !strings.HasSuffix(status.LocalPath, filepath.Join("repos", "nix-flake")) {
		t.Fatalf("account home fallback did not resolve: %+v", status)
	}
	if status.Comparison != httpapi.FlakeUnavailable {
		t.Fatalf("missing fallback checkout was not unavailable: %+v", status)
	}
}

type flakeTargetRunner struct {
	listing string
}

func (r flakeTargetRunner) Run(ctx context.Context, dir string, env []string, name string, args ...string) (string, error) {
	if name == "lsblk" {
		return r.listing, nil
	}
	return deploy.ExecRunner{}.Run(ctx, dir, env, name, args...)
}

func TestTargetIncludesFlakeStatus(t *testing.T) {
	service, store := newTestService(t)
	remote := flakeTestRepo(t, "main")
	local := flakeTestClone(t, remote)
	store.Registration = registration.Record{
		Repository: remote,
		Branch:     "main",
		Host:       "host",
		LocalPath:  local,
	}
	service.EngineRunner = flakeTargetRunner{listing: `{"blockdevices":[]}`}
	info, err := service.Target(localContext(), store.Identity.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	if info.Flake.Comparison != httpapi.FlakeRelated || info.Flake.LocalPath != local {
		t.Fatalf("target flake status was not filled: %+v", info.Flake)
	}
}
