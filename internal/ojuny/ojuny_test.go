package ojuny

import (
	"context"
	"strings"
	"testing"
)

type fakeRunner struct {
	calls  []string
	output map[string]string
}

func (f *fakeRunner) Run(ctx context.Context, dir string, env []string, name string, args ...string) (string, error) {
	key := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, key)
	return f.output[key], nil
}

func TestCloneCommitPush(t *testing.T) {
	runner := &fakeRunner{output: map[string]string{
		"git rev-parse HEAD": "abc123\n",
	}}
	preparer := &Preparer{Runner: runner}
	dir := t.TempDir()
	if err := preparer.Clone(context.Background(), "https://example.invalid/flake", "main", dir); err != nil {
		t.Fatal(err)
	}
	want := "git clone --branch main --single-branch https://example.invalid/flake " + dir
	if len(runner.calls) == 0 || runner.calls[0] != want {
		t.Fatalf("unexpected clone calls %v", runner.calls)
	}
	if err := preparer.Commit(context.Background(), t.TempDir(), "prepare"); err != nil {
		t.Fatal(err)
	}
	if err := preparer.Push(context.Background(), t.TempDir(), "main"); err != nil {
		t.Fatal(err)
	}
	ref, err := preparer.BackupRef(context.Background(), t.TempDir(), "job")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(ref, "refs/nixconnect/backup/job-") {
		t.Fatalf("unexpected backup ref %q", ref)
	}
}

func TestCloneWithoutABranchUsesTheDefaultBranch(t *testing.T) {
	runner := &fakeRunner{}
	preparer := &Preparer{Runner: runner}
	dir := t.TempDir()
	if err := preparer.Clone(context.Background(), "https://example.invalid/flake", "", dir); err != nil {
		t.Fatal(err)
	}
	want := "git clone --single-branch https://example.invalid/flake " + dir
	if len(runner.calls) != 1 || runner.calls[0] != want {
		t.Fatalf("unexpected clone calls %v", runner.calls)
	}
}

func TestPublishRejectsNonEmptyRemote(t *testing.T) {
	runner := &fakeRunner{output: map[string]string{
		"git status --porcelain":                    "",
		"git ls-remote https://example.invalid/new": "abc refs/heads/main\n",
	}}
	preparer := &Preparer{Runner: runner}
	err := preparer.Publish(context.Background(), t.TempDir(), "https://example.invalid/new", "main")
	if err == nil {
		t.Fatal("non-empty remote was accepted")
	}
}

// INVENTORY: ojuny.8.4
func TestPublishPushes(t *testing.T) {
	runner := &fakeRunner{output: map[string]string{
		"git status --porcelain":                                    "",
		"git ls-remote https://example.invalid/new":                 "",
		"git remote add nixconnect https://example.invalid/new":     "",
		"git push --set-upstream nixconnect main":                   "",
		"git rev-parse HEAD":                                        "abc123\n",
		"git ls-remote https://example.invalid/new refs/heads/main": "abc123 refs/heads/main\n",
	}}
	preparer := &Preparer{Runner: runner}
	if err := preparer.Publish(context.Background(), t.TempDir(), "https://example.invalid/new", "main"); err != nil {
		t.Fatal(err)
	}
}

func TestPublishCommitsDirtyWorktree(t *testing.T) {
	runner := &fakeRunner{output: map[string]string{
		"git status --porcelain":                                    " M modules/00-hardware.nix\n",
		"git ls-remote https://example.invalid/new":                 "",
		"git remote add nixconnect https://example.invalid/new":     "",
		"git push --set-upstream nixconnect main":                   "",
		"git rev-parse HEAD":                                        "abc123\n",
		"git ls-remote https://example.invalid/new refs/heads/main": "abc123 refs/heads/main\n",
	}}
	preparer := &Preparer{Runner: runner}
	if err := preparer.Publish(context.Background(), t.TempDir(), "https://example.invalid/new", "main"); err != nil {
		t.Fatal(err)
	}
	foundAdd, foundCommit := false, false
	for _, call := range runner.calls {
		if call == "git add -A" {
			foundAdd = true
		}
		if strings.HasPrefix(call, "git commit -m ") {
			foundCommit = true
		}
	}
	if !foundAdd || !foundCommit {
		t.Fatalf("dirty worktree was not committed: %v", runner.calls)
	}
}

func TestPublishRejectsHeadMismatch(t *testing.T) {
	runner := &fakeRunner{output: map[string]string{
		"git status --porcelain":                                    "",
		"git ls-remote https://example.invalid/new":                 "",
		"git remote add nixconnect https://example.invalid/new":     "",
		"git push --set-upstream nixconnect main":                   "",
		"git rev-parse HEAD":                                        "abc123\n",
		"git ls-remote https://example.invalid/new refs/heads/main": "def456 refs/heads/main\n",
	}}
	preparer := &Preparer{Runner: runner}
	if err := preparer.Publish(context.Background(), t.TempDir(), "https://example.invalid/new", "main"); err == nil {
		t.Fatal("mismatched remote head was accepted")
	}
}

// INVENTORY: ojuny.7.1
func TestCommitStagesAndCommits(t *testing.T) {
	runner := &fakeRunner{}
	preparer := &Preparer{Runner: runner}
	if err := preparer.Commit(context.Background(), t.TempDir(), "prepare"); err != nil {
		t.Fatal(err)
	}
	if len(runner.calls) != 2 || runner.calls[0] != "git add -A" || runner.calls[1] != "git commit -m prepare" {
		t.Fatalf("unexpected calls %v", runner.calls)
	}
}
