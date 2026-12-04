package ojuny

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type scriptedRunner struct {
	calls      []string
	outputs    map[string]string
	fail       map[string]error
	failPrefix map[string]error
}

func (r *scriptedRunner) Run(_ context.Context, _ string, _ []string, name string, args ...string) (string, error) {
	key := name + " " + strings.Join(args, " ")
	r.calls = append(r.calls, key)
	for prefix, fail := range r.failPrefix {
		if strings.HasPrefix(key, prefix) {
			return r.outputs[prefix], fail
		}
	}
	return r.outputs[key], r.fail[key]
}

func (r *scriptedRunner) called(prefix string) bool {
	for _, call := range r.calls {
		if strings.HasPrefix(call, prefix) {
			return true
		}
	}
	return false
}

// INVENTORY: ojuny.1.1
func TestCloneArguments(t *testing.T) {
	runner := &scriptedRunner{}
	preparer := &Preparer{Runner: runner}
	if err := preparer.Clone(context.Background(), "https://example.invalid/r", "dev", "/tmp/clone"); err != nil {
		t.Fatal(err)
	}
	want := "git clone --branch dev --single-branch https://example.invalid/r /tmp/clone"
	if len(runner.calls) != 1 || runner.calls[0] != want {
		t.Fatalf("unexpected calls %v", runner.calls)
	}
}

// INVENTORY: ojuny.1.2
func TestCloneErrorIncludesOutput(t *testing.T) {
	boom := errors.New("boom")
	runner := &scriptedRunner{
		outputs: map[string]string{"git clone --branch dev --single-branch url dir": "output"},
		fail:    map[string]error{"git clone --branch dev --single-branch url dir": boom},
	}
	err := (&Preparer{Runner: runner}).Clone(context.Background(), "url", "dev", "dir")
	if err == nil || err.Error() != "ojuny: clone: boom: output" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: ojuny.1.3
func TestCloneDefaultsToGit(t *testing.T) {
	runner := &scriptedRunner{}
	if err := (&Preparer{Runner: runner}).Clone(context.Background(), "url", "main", "dir"); err != nil {
		t.Fatal(err)
	}
	if len(runner.calls) != 1 || !strings.HasPrefix(runner.calls[0], "git ") {
		t.Fatalf("unexpected calls %v", runner.calls)
	}
}

// INVENTORY: ojuny.1.4
func TestCloneUsesURLAndBranchVerbatim(t *testing.T) {
	runner := &scriptedRunner{}
	url := "https://example.invalid/r?ref=main"
	if err := (&Preparer{Runner: runner}).Clone(context.Background(), url, "feature/x", "dir"); err != nil {
		t.Fatal(err)
	}
	want := "git clone --branch feature/x --single-branch " + url + " dir"
	if runner.calls[0] != want {
		t.Fatalf("unexpected call %q", runner.calls[0])
	}
}

// INVENTORY: ojuny.1.5
func TestCloneFailureReachesTheCaller(t *testing.T) {
	destination := t.TempDir()
	runner := &scriptedRunner{fail: map[string]error{"git clone --branch dev --single-branch url " + destination: errors.New("exit 128")}}
	if err := (&Preparer{Runner: runner}).Clone(context.Background(), "url", "dev", destination); err == nil {
		t.Fatal("clone into an existing directory succeeded")
	}
}

// INVENTORY: ojuny.2.1
func TestBackupRefReadsHeadFirst(t *testing.T) {
	runner := &scriptedRunner{outputs: map[string]string{
		"git rev-parse HEAD": "abc123\n",
	}}
	if _, err := (&Preparer{Runner: runner}).BackupRef(context.Background(), "dir", "job"); err != nil {
		t.Fatal(err)
	}
	if len(runner.calls) < 2 || runner.calls[0] != "git rev-parse HEAD" {
		t.Fatalf("unexpected calls %v", runner.calls)
	}
}

// INVENTORY: ojuny.2.2
func TestBackupRefName(t *testing.T) {
	runner := &scriptedRunner{outputs: map[string]string{"git rev-parse HEAD": "abc\n"}}
	ref, err := (&Preparer{Runner: runner}).BackupRef(context.Background(), "dir", "job")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(ref, "refs/nixconnect/backup/job-") {
		t.Fatalf("unexpected ref %q", ref)
	}
	suffix := strings.TrimPrefix(ref, "refs/nixconnect/backup/job-")
	if suffix == "" || strings.Trim(suffix, "0123456789") != "" {
		t.Fatalf("unexpected suffix %q", suffix)
	}
}

// INVENTORY: ojuny.2.3
func TestBackupRefCreatesTheRef(t *testing.T) {
	runner := &scriptedRunner{outputs: map[string]string{"git rev-parse HEAD": "abc123\n"}}
	ref, err := (&Preparer{Runner: runner}).BackupRef(context.Background(), "dir", "job")
	if err != nil {
		t.Fatal(err)
	}
	want := "git update-ref " + ref + " abc123"
	if len(runner.calls) != 2 || runner.calls[1] != want {
		t.Fatalf("unexpected calls %v", runner.calls)
	}
}

// INVENTORY: ojuny.2.4
func TestBackupRefHeadError(t *testing.T) {
	runner := &scriptedRunner{
		outputs: map[string]string{"git rev-parse HEAD": "out"},
		fail:    map[string]error{"git rev-parse HEAD": errors.New("boom")},
	}
	_, err := (&Preparer{Runner: runner}).BackupRef(context.Background(), "dir", "job")
	if err == nil || err.Error() != "ojuny: read HEAD: boom: out" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: ojuny.2.5
func TestBackupRefUpdateError(t *testing.T) {
	runner := &scriptedRunner{
		outputs:    map[string]string{"git rev-parse HEAD": "abc\n", "git update-ref": "out"},
		failPrefix: map[string]error{"git update-ref": errors.New("boom")},
	}
	_, err := (&Preparer{Runner: runner}).BackupRef(context.Background(), "dir", "job")
	if err == nil || !strings.HasPrefix(err.Error(), "ojuny: backup ref: boom: ") {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: ojuny.2.6
func TestBackupRefCollidesWithinTheSameSecond(t *testing.T) {
	runner := &scriptedRunner{outputs: map[string]string{"git rev-parse HEAD": "abc\n"}}
	preparer := &Preparer{Runner: runner}
	first, err := preparer.BackupRef(context.Background(), "dir", "job")
	if err != nil {
		t.Fatal(err)
	}
	second, err := preparer.BackupRef(context.Background(), "dir", "job")
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Skipf("the calls crossed a second boundary: %q %q", first, second)
	}
}

type execRunner struct{}

func (execRunner) Run(ctx context.Context, dir string, env []string, name string, args ...string) (string, error) {
	command := exec.CommandContext(ctx, name, args...)
	command.Dir = dir
	command.Env = append(os.Environ(), env...)
	output, err := command.CombinedOutput()
	return string(output), err
}

func gitRepo(t *testing.T) string {
	t.Helper()
	directory := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q"},
		{"config", "user.name", "Base"},
		{"config", "user.email", "base@example.invalid"},
	} {
		if _, err := (execRunner{}).Run(context.Background(), directory, nil, "git", args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(directory, "README"), []byte("base\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := (execRunner{}).Run(context.Background(), directory, nil, "git", "add", "-A"); err != nil {
		t.Fatal(err)
	}
	if _, err := (execRunner{}).Run(context.Background(), directory, nil, "git", "commit", "-qm", "base"); err != nil {
		t.Fatal(err)
	}
	return directory
}

// INVENTORY: ojuny.7.2
func TestCommitAddError(t *testing.T) {
	runner := &scriptedRunner{
		outputs: map[string]string{"git add -A": "out"},
		fail:    map[string]error{"git add -A": errors.New("boom")},
	}
	err := (&Preparer{Runner: runner}).Commit(context.Background(), "dir", "msg")
	if err == nil || err.Error() != "ojuny: add -A: boom: out" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: ojuny.7.3
func TestCommitMessageError(t *testing.T) {
	runner := &scriptedRunner{
		outputs: map[string]string{"git commit -m msg": "out"},
		fail:    map[string]error{"git commit -m msg": errors.New("boom")},
	}
	err := (&Preparer{Runner: runner}).Commit(context.Background(), "dir", "msg")
	if err == nil || err.Error() != "ojuny: commit -m msg: boom: out" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: ojuny.7.4
func TestCommitUsesTheEnvironmentIdentity(t *testing.T) {
	directory := gitRepo(t)
	if err := os.WriteFile(filepath.Join(directory, "new"), []byte("new\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := &execRunnerWithEnv{env: []string{
		"GIT_AUTHOR_NAME=Alice",
		"GIT_AUTHOR_EMAIL=alice@example.invalid",
		"GIT_COMMITTER_NAME=Alice",
		"GIT_COMMITTER_EMAIL=alice@example.invalid",
	}}
	if err := (&Preparer{Runner: runner}).Commit(context.Background(), directory, "prepare"); err != nil {
		t.Fatal(err)
	}
	output, err := (execRunner{}).Run(context.Background(), directory, nil, "git", "log", "-1", "--format=%an <%ae>")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(output) != "Alice <alice@example.invalid>" {
		t.Fatalf("unexpected identity %q", output)
	}
}

type execRunnerWithEnv struct{ env []string }

func (r *execRunnerWithEnv) Run(ctx context.Context, dir string, env []string, name string, args ...string) (string, error) {
	return (execRunner{}).Run(ctx, dir, append(append([]string{}, r.env...), env...), name, args...)
}

// INVENTORY: ojuny.7.5
func TestCommitStagesUnrelatedChanges(t *testing.T) {
	directory := gitRepo(t)
	if err := os.WriteFile(filepath.Join(directory, "README"), []byte("changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := &execRunnerWithEnv{env: []string{
		"GIT_AUTHOR_NAME=Alice",
		"GIT_AUTHOR_EMAIL=alice@example.invalid",
		"GIT_COMMITTER_NAME=Alice",
		"GIT_COMMITTER_EMAIL=alice@example.invalid",
	}}
	if err := (&Preparer{Runner: runner}).Commit(context.Background(), directory, "prepare"); err != nil {
		t.Fatal(err)
	}
	output, err := (execRunner{}).Run(context.Background(), directory, nil, "git", "show", "--name-only", "--format=", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output, "README") {
		t.Fatalf("unrelated file was not staged: %q", output)
	}
}

// INVENTORY: ojuny.8.1
func TestPushArguments(t *testing.T) {
	runner := &scriptedRunner{}
	if err := (&Preparer{Runner: runner}).Push(context.Background(), "dir", "dev"); err != nil {
		t.Fatal(err)
	}
	if len(runner.calls) != 1 || runner.calls[0] != "git push origin dev" {
		t.Fatalf("unexpected calls %v", runner.calls)
	}
}

// INVENTORY: ojuny.8.2
func TestPushError(t *testing.T) {
	runner := &scriptedRunner{
		outputs: map[string]string{"git push origin dev": "out"},
		fail:    map[string]error{"git push origin dev": errors.New("boom")},
	}
	err := (&Preparer{Runner: runner}).Push(context.Background(), "dir", "dev")
	if err == nil || err.Error() != "ojuny: push: boom: out" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: ojuny.8.3
func TestPushPassesTheBranchAsOneArgument(t *testing.T) {
	runner := &scriptedRunner{}
	if err := (&Preparer{Runner: runner}).Push(context.Background(), "dir", "a;b"); err != nil {
		t.Fatal(err)
	}
	if len(runner.calls) != 1 || runner.calls[0] != "git push origin a;b" {
		t.Fatalf("unexpected calls %v", runner.calls)
	}
}

// INVENTORY: ojuny.8.5
func TestPushSuppliesNoCredentials(t *testing.T) {
	runner := &scriptedRunner{}
	if err := (&Preparer{Runner: runner}).Push(context.Background(), "dir", "main"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(runner.calls[0]), "token") || strings.Contains(runner.calls[0], "password") {
		t.Fatalf("credentials were passed: %q", runner.calls[0])
	}
}

func publishRunner(url string) *scriptedRunner {
	return &scriptedRunner{outputs: map[string]string{
		"git status --porcelain":                    "",
		"git ls-remote " + url:                      "",
		"git remote add nixconnect " + url:          "",
		"git push --set-upstream nixconnect main":   "",
		"git rev-parse HEAD":                        "abc123\n",
		"git ls-remote " + url + " refs/heads/main": "abc123 refs/heads/main\n",
	}}
}

// INVENTORY: ojuny.9.1
func TestPublishReadsStatusFirst(t *testing.T) {
	runner := publishRunner("url")
	if err := (&Preparer{Runner: runner}).Publish(context.Background(), "dir", "url", "main"); err != nil {
		t.Fatal(err)
	}
	if runner.calls[0] != "git status --porcelain" {
		t.Fatalf("unexpected first call %q", runner.calls[0])
	}
}

// INVENTORY: ojuny.9.2
func TestPublishCommitsDirtyTreeWithTheMessage(t *testing.T) {
	runner := publishRunner("url")
	runner.outputs["git status --porcelain"] = " M file\n"
	if err := (&Preparer{Runner: runner}).Publish(context.Background(), "dir", "url", "main"); err != nil {
		t.Fatal(err)
	}
	if !runner.called("git commit -m Prepare the target configuration") {
		t.Fatalf("unexpected calls %v", runner.calls)
	}
}

// INVENTORY: ojuny.9.3
func TestPublishSkipsCommitOnCleanTree(t *testing.T) {
	runner := publishRunner("url")
	if err := (&Preparer{Runner: runner}).Publish(context.Background(), "dir", "url", "main"); err != nil {
		t.Fatal(err)
	}
	if runner.called("git commit") {
		t.Fatalf("clean tree was committed: %v", runner.calls)
	}
}

// INVENTORY: ojuny.9.4
func TestPublishInspectsTheRemote(t *testing.T) {
	runner := publishRunner("url")
	if err := (&Preparer{Runner: runner}).Publish(context.Background(), "dir", "url", "main"); err != nil {
		t.Fatal(err)
	}
	if !runner.called("git ls-remote url") {
		t.Fatalf("unexpected calls %v", runner.calls)
	}
}

// INVENTORY: ojuny.9.5
func TestPublishWrapsStatusAndRemoteErrors(t *testing.T) {
	statusRunner := publishRunner("url")
	statusRunner.fail = map[string]error{"git status --porcelain": errors.New("boom")}
	statusRunner.outputs["git status --porcelain"] = "out"
	err := (&Preparer{Runner: statusRunner}).Publish(context.Background(), "dir", "url", "main")
	if err == nil || err.Error() != "ojuny: status: boom: out" {
		t.Fatalf("unexpected status error: %v", err)
	}
	remoteRunner := publishRunner("url")
	remoteRunner.fail = map[string]error{"git ls-remote url": errors.New("boom")}
	remoteRunner.outputs["git ls-remote url"] = "out"
	err = (&Preparer{Runner: remoteRunner}).Publish(context.Background(), "dir", "url", "main")
	if err == nil || err.Error() != "ojuny: inspect remote: boom: out" {
		t.Fatalf("unexpected remote error: %v", err)
	}
}

// INVENTORY: ojuny.9.6
func TestPublishRejectsNonEmptyRemoteBeforeAddingIt(t *testing.T) {
	runner := publishRunner("url")
	runner.outputs["git ls-remote url"] = "refs/heads/main\n"
	err := (&Preparer{Runner: runner}).Publish(context.Background(), "dir", "url", "main")
	if err == nil || err.Error() != "ojuny: the new remote is not empty" {
		t.Fatalf("unexpected error: %v", err)
	}
	if runner.called("git remote add") {
		t.Fatalf("remote was added: %v", runner.calls)
	}
}

// INVENTORY: ojuny.10.1
func TestPublishAddsTheNixconnectRemote(t *testing.T) {
	runner := publishRunner("url")
	if err := (&Preparer{Runner: runner}).Publish(context.Background(), "dir", "url", "main"); err != nil {
		t.Fatal(err)
	}
	if !runner.called("git remote add nixconnect url") {
		t.Fatalf("unexpected calls %v", runner.calls)
	}
}

// INVENTORY: ojuny.10.2
func TestPublishSetsUpstream(t *testing.T) {
	runner := publishRunner("url")
	if err := (&Preparer{Runner: runner}).Publish(context.Background(), "dir", "url", "main"); err != nil {
		t.Fatal(err)
	}
	if !runner.called("git push --set-upstream nixconnect main") {
		t.Fatalf("unexpected calls %v", runner.calls)
	}
}

// INVENTORY: ojuny.10.3
func TestPublishReadsHeadAfterPush(t *testing.T) {
	runner := publishRunner("url")
	if err := (&Preparer{Runner: runner}).Publish(context.Background(), "dir", "url", "main"); err != nil {
		t.Fatal(err)
	}
	pushIndex, headIndex := -1, -1
	for index, call := range runner.calls {
		if strings.HasPrefix(call, "git push --set-upstream") {
			pushIndex = index
		}
		if call == "git rev-parse HEAD" {
			headIndex = index
		}
	}
	if pushIndex < 0 || headIndex < pushIndex {
		t.Fatalf("unexpected order: %v", runner.calls)
	}
}

// INVENTORY: ojuny.10.4
func TestPublishReadsTheRemoteBranchHead(t *testing.T) {
	runner := publishRunner("url")
	if err := (&Preparer{Runner: runner}).Publish(context.Background(), "dir", "url", "main"); err != nil {
		t.Fatal(err)
	}
	if !runner.called("git ls-remote url refs/heads/main") {
		t.Fatalf("unexpected calls %v", runner.calls)
	}
}

// INVENTORY: ojuny.10.5
func TestPublishPushError(t *testing.T) {
	runner := publishRunner("url")
	runner.fail = map[string]error{"git push --set-upstream nixconnect main": errors.New("boom")}
	runner.outputs["git push --set-upstream nixconnect main"] = "out"
	err := (&Preparer{Runner: runner}).Publish(context.Background(), "dir", "url", "main")
	if err == nil || err.Error() != "ojuny: publish: boom: out" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: ojuny.10.6
func TestPublishLeavesOriginInPlace(t *testing.T) {
	directory := gitRepo(t)
	if _, err := (execRunner{}).Run(context.Background(), directory, nil, "git", "remote", "add", "origin", "https://example.invalid/origin"); err != nil {
		t.Fatal(err)
	}
	runner := publishRunner("url")
	if err := (&Preparer{Runner: runner}).Publish(context.Background(), directory, "url", "main"); err != nil {
		t.Fatal(err)
	}
	output, err := (execRunner{}).Run(context.Background(), directory, nil, "git", "remote", "get-url", "origin")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(output) != "https://example.invalid/origin" {
		t.Fatalf("origin changed to %q", output)
	}
}

// INVENTORY: ojuny.11.1
func TestPublishRefusesAnyRemoteRef(t *testing.T) {
	runner := publishRunner("url")
	runner.outputs["git ls-remote url"] = "abc refs/heads/main"
	err := (&Preparer{Runner: runner}).Publish(context.Background(), "dir", "url", "main")
	if err == nil || err.Error() != "ojuny: the new remote is not empty" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: ojuny.11.2
func TestPublishRefusalAddsNoRemote(t *testing.T) {
	runner := publishRunner("url")
	runner.outputs["git ls-remote url"] = "abc refs/heads/main"
	_ = (&Preparer{Runner: runner}).Publish(context.Background(), "dir", "url", "main")
	if runner.called("git remote add") {
		t.Fatalf("remote was added: %v", runner.calls)
	}
}

// INVENTORY: ojuny.11.3
func TestPublishRefusalPushesNothing(t *testing.T) {
	runner := publishRunner("url")
	runner.outputs["git ls-remote url"] = "abc refs/heads/main"
	_ = (&Preparer{Runner: runner}).Publish(context.Background(), "dir", "url", "main")
	if runner.called("git push") {
		t.Fatalf("push happened: %v", runner.calls)
	}
}

// INVENTORY: ojuny.11.4
func TestPublishRefusesAReadmeOnlyRemote(t *testing.T) {
	runner := publishRunner("url")
	runner.outputs["git ls-remote url"] = "abc refs/heads/main"
	if err := (&Preparer{Runner: runner}).Publish(context.Background(), "dir", "url", "main"); err == nil {
		t.Fatal("README-only remote was accepted")
	}
}

// INVENTORY: ojuny.12.1
func TestPublishRejectsMismatchedRemoteHead(t *testing.T) {
	runner := publishRunner("url")
	runner.outputs["git ls-remote url refs/heads/main"] = "bbb refs/heads/dev\n"
	err := (&Preparer{Runner: runner}).Publish(context.Background(), "dir", "url", "main")
	if err == nil || err.Error() != "ojuny: remote head does not match the local commit" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: ojuny.12.2
func TestPublishHeadCheckIsASubstring(t *testing.T) {
	runner := publishRunner("url")
	runner.outputs["git ls-remote url refs/heads/main"] = "zzz abc123 refs/heads/main\n"
	if err := (&Preparer{Runner: runner}).Publish(context.Background(), "dir", "url", "main"); err != nil {
		t.Fatalf("substring head was rejected: %v", err)
	}
	runner.outputs["git rev-parse HEAD"] = "abc123\n"
	runner.outputs["git ls-remote url refs/heads/main"] = "zzz def456 refs/heads/main\n"
	if err := (&Preparer{Runner: runner}).Publish(context.Background(), "dir", "url", "main"); err == nil {
		t.Fatal("missing head was accepted")
	}
}

// INVENTORY: ojuny.12.3
func TestPublishAcceptsEmptyHeads(t *testing.T) {
	runner := publishRunner("url")
	runner.outputs["git rev-parse HEAD"] = ""
	runner.outputs["git ls-remote url refs/heads/main"] = ""
	if err := (&Preparer{Runner: runner}).Publish(context.Background(), "dir", "url", "main"); err != nil {
		t.Fatalf("empty heads were rejected: %v", err)
	}
}

// INVENTORY: ojuny.12.4
func TestPublishFailureLeavesRegistrationUnchanged(t *testing.T) {
	directory := gitRepo(t)
	registration := filepath.Join(directory, "registration.json")
	if err := os.WriteFile(registration, []byte(`{"repository":"old"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := publishRunner("url")
	runner.outputs["git ls-remote url refs/heads/main"] = "bbb refs/heads/dev\n"
	if err := (&Preparer{Runner: runner}).Publish(context.Background(), directory, "url", "main"); err == nil {
		t.Fatal("mismatched head was accepted")
	}
	data, err := os.ReadFile(registration)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != `{"repository":"old"}` {
		t.Fatalf("registration changed: %q", data)
	}
}
