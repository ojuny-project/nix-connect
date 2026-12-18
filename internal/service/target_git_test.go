package service

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", dir}, args...)...)
	command.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test",
		"GIT_AUTHOR_EMAIL=test@example.invalid",
		"GIT_COMMITTER_NAME=test",
		"GIT_COMMITTER_EMAIL=test@example.invalid",
	)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, output)
	}
	return strings.TrimSpace(string(output))
}

func initTargetGit(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "flake.nix"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", "flake.nix")
	runGit(t, dir, "commit", "-qm", "initial")
	runGit(t, dir, "remote", "add", "origin", "https://example.invalid/source")
	return dir
}

func TestApplyTargetGitSetsTheOriginAndRenamesTheBranch(t *testing.T) {
	service, _ := newTestService(t)
	dir := initTargetGit(t)
	if err := service.applyTargetGit(context.Background(), dir, "https://example.invalid/source", "main", "https://example.invalid/target", "release"); err != nil {
		t.Fatal(err)
	}
	if branch := runGit(t, dir, "rev-parse", "--abbrev-ref", "HEAD"); branch != "release" {
		t.Fatalf("target branch is %q", branch)
	}
	if origin := runGit(t, dir, "remote", "get-url", "origin"); origin != "https://example.invalid/target" {
		t.Fatalf("target origin is %q", origin)
	}
}

func TestApplyTargetGitKeepsTheFlakeBranchWhenTargetBranchIsEmpty(t *testing.T) {
	service, _ := newTestService(t)
	dir := initTargetGit(t)
	if err := service.applyTargetGit(context.Background(), dir, "https://example.invalid/source", "main", "", ""); err != nil {
		t.Fatal(err)
	}
	if branch := runGit(t, dir, "rev-parse", "--abbrev-ref", "HEAD"); branch != "main" {
		t.Fatalf("target branch is %q", branch)
	}
	if origin := runGit(t, dir, "remote", "get-url", "origin"); origin != "https://example.invalid/source" {
		t.Fatalf("target origin is %q", origin)
	}
}
