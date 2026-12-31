package gui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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

func TestPrepareRemoteCheckoutDiscardsLocalChangesBeforeSyncing(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	remote := gitRepo(t, "main")
	device := httpapi.Device{ID: "abcdef", ShortID: "abcd1234", Hostname: "target"}
	record := registration.Record{Repository: "path:" + remote, Branch: "main"}
	path, err := prepareRemoteCheckout(context.Background(), device, record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "flake.nix"), []byte("local edit"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "local-only.nix"), []byte("local only"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitFile(t, path, "local-commit.nix", "local commit")
	commitFile(t, remote, "flake.nix", "upstream")
	if _, err := prepareRemoteCheckout(context.Background(), device, record); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(path, "flake.nix"))
	if err != nil || string(content) != "upstream" {
		t.Fatalf("remote checkout did not match upstream: %q %v", content, err)
	}
	if _, err := os.Stat(filepath.Join(path, "local-only.nix")); !os.IsNotExist(err) {
		t.Fatalf("untracked change was kept: %v", err)
	}
	if _, err := os.Stat(filepath.Join(path, "local-commit.nix")); !os.IsNotExist(err) {
		t.Fatalf("local commit was kept: %v", err)
	}
}

func TestRemoteSettingsNeedsPush(t *testing.T) {
	record := registration.Record{Repository: "https://github.com/owner/repo.git", Branch: "main"}
	status := httpapi.FlakeStatus{
		CanPush:        true,
		Comparison:     httpapi.FlakeRelated,
		Ahead:          2,
		UpstreamURL:    "git@github.com:owner/repo.git",
		UpstreamBranch: "main",
	}
	if !remoteSettingsNeedsPush(status, record) {
		t.Fatal("ahead matching upstream did not need a push")
	}
	cases := map[string]func(*httpapi.FlakeStatus){
		"behind":      func(status *httpapi.FlakeStatus) { status.Ahead = 0; status.Behind = 2 },
		"no upstream": func(status *httpapi.FlakeStatus) { status.CanPush = false },
		"non-related": func(status *httpapi.FlakeStatus) { status.Comparison = httpapi.FlakeNonRelated },
		"branch":      func(status *httpapi.FlakeStatus) { status.UpstreamBranch = "other" },
		"repository":  func(status *httpapi.FlakeStatus) { status.UpstreamURL = "https://github.com/owner/other" },
	}
	for name, mutate := range cases {
		value := status
		mutate(&value)
		if remoteSettingsNeedsPush(value, record) {
			t.Fatalf("%s unexpectedly needed a push: %+v", name, value)
		}
	}
}

func TestCompareRepositoryNormalizesForgeForms(t *testing.T) {
	for _, pair := range [][2]string{
		{"https://github.com/owner/repo", "git@github.com:owner/repo.git"},
		{"https://github.com/owner/repo.git", "github:owner/repo"},
		{"path:/tmp/repo/", "/tmp/repo"},
	} {
		if !compareRepository(pair[0], pair[1]) {
			t.Fatalf("%q and %q did not match", pair[0], pair[1])
		}
	}
	if compareRepository("https://github.com/owner/one", "https://github.com/owner/two") {
		t.Fatal("different repositories matched")
	}
}

func TestPrepareRemoteSettingsPushesBeforePulling(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	remote := gitRepo(t, "main")
	pushCalls := 0
	password := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/devices/peer/push":
			pushCalls++
			var request httpapi.PushRequest
			_ = json.NewDecoder(r.Body).Decode(&request)
			password = request.Password
			_, _ = w.Write([]byte(`{"job":"push-job"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/jobs/push-job":
			_, _ = w.Write([]byte(`{"id":"push-job","state":"succeeded"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := httpapi.NewRemote(server.URL, nil, nil)
	device := httpapi.Device{ID: "peer", ShortID: "abcd1234", Hostname: "target"}
	record := registration.Record{Repository: "path:" + remote, Branch: "main"}
	path, err := prepareRemoteSettings(context.Background(), client, device, record, true, "push-pw")
	if err != nil {
		t.Fatal(err)
	}
	if pushCalls != 1 || password != "push-pw" {
		t.Fatalf("push was not called before pull: calls %d password %q", pushCalls, password)
	}
	if _, err := os.Stat(filepath.Join(path, "flake.nix")); err != nil {
		t.Fatalf("remote checkout was not cloned after push: %v", err)
	}
}

func TestPrepareRemoteSettingsStopsWhenPushFails(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	remote := gitRepo(t, "main")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/devices/peer/push":
			_, _ = w.Write([]byte(`{"job":"push-job"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/jobs/push-job":
			_, _ = w.Write([]byte(`{"id":"push-job","state":"failed","error":"push rejected"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := httpapi.NewRemote(server.URL, nil, nil)
	device := httpapi.Device{ID: "peer", ShortID: "abcd1234", Hostname: "target"}
	record := registration.Record{Repository: "path:" + remote, Branch: "main"}
	if _, err := prepareRemoteSettings(context.Background(), client, device, record, true, ""); err == nil || !strings.Contains(err.Error(), "push rejected") {
		t.Fatalf("failed push did not stop remote settings: %v", err)
	}
	path, err := remoteCheckoutPath(device)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("checkout was created after the push failed: %v", err)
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
