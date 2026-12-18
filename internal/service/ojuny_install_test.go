package service

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ojuny-project/nix-connect/internal/jobs"
)

type logOnlyRunner struct {
	lines []string
}

func (r *logOnlyRunner) Run(_ context.Context, _ string, _ []string, _ string, _ ...string) (string, error) {
	return "", nil
}

func (r *logOnlyRunner) RunStream(_ context.Context, _ string, _ []string, onLine func(string), _ string, _ ...string) (string, error) {
	for _, line := range r.lines {
		onLine(line)
	}
	return strings.Join(r.lines, "\n"), nil
}

func TestBuildOutputGoesToJobLog(t *testing.T) {
	manager, err := jobs.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	job, err := manager.Create(jobs.KindDeploy, "local", "local")
	if err != nil {
		t.Fatal(err)
	}
	runner := &logOnlyRunner{lines: []string{
		"copying path '/nix/store/source' to 'local'",
		"building '/nix/store/example.drv'",
	}}
	service := &Service{JobManager: manager, EngineRunner: runner}
	if _, _, err := service.runBuild(context.Background(), job.ID, "", nil, []string{"build"}); err != nil {
		t.Fatal(err)
	}
	lines, err := manager.Log(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	contents := strings.Join(lines, "\n")
	for _, expected := range runner.lines {
		if !strings.Contains(contents, expected) {
			t.Fatalf("job log is missing %q:\n%s", expected, contents)
		}
	}
}

func TestWriteGUIStateUsesTheInstalledShellAndOjunyRebuild(t *testing.T) {
	home := t.TempDir()
	if err := writeGUIState(home, "alice", "repos/nix-flake", "host", "zsh"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(home, ".config", "nix-settings-gui", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil {
		t.Fatal(err)
	}
	if payload["terminal_command"] != "ghostty -e zsh -c" {
		t.Fatalf("terminal_command is %q, want zsh", payload["terminal_command"])
	}
	if payload["rebuild_command"] != "sudo ojuny rebuild" {
		t.Fatalf("rebuild_command is %q", payload["rebuild_command"])
	}
}

func TestDetectShellReadsTheUsersModule(t *testing.T) {
	root := t.TempDir()
	module := filepath.Join(root, "modules", "00-user.nix")
	if err := os.MkdirAll(filepath.Dir(module), 0o755); err != nil {
		t.Fatal(err)
	}
	content := "{ self, ... }: { flake.modules.nixos.users = { pkgs, ... }: { users.users.alice.shell = pkgs.zsh; }; }\n"
	if err := os.WriteFile(module, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := detectShell(root); got != "zsh" {
		t.Fatalf("detectShell = %q, want zsh", got)
	}
	if err := os.WriteFile(module, []byte("{ self, ... }: { flake.modules.nixos.users = { pkgs, ... }: { }; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := detectShell(root); got != "bash" {
		t.Fatalf("detectShell without a shell line = %q, want bash", got)
	}
}

func TestBuildRoutesEscalateOnlyOnSignal(t *testing.T) {
	routes := buildRoutes("/mnt", "/mnt/var/tmp/nix-connect-install/eval-store")
	if len(routes) != 3 {
		t.Fatalf("got %d routes, want 3", len(routes))
	}
	if got := strings.Join(routes[0], " "); got != "--eval-store /mnt" {
		t.Fatalf("first route is %q, want the shared eval store", got)
	}
	if got := strings.Join(routes[1], " "); got != "--eval-store /mnt/var/tmp/nix-connect-install/eval-store" {
		t.Fatalf("second route is %q, want the separate eval store", got)
	}
	if len(routes[2]) != 0 {
		t.Fatalf("third route is %q, want no eval store flag", strings.Join(routes[2], " "))
	}
}

func TestBuildArgumentsUseOutLinkNotPrintedPaths(t *testing.T) {
	arguments := strings.Join(buildArguments(
		"/mnt",
		"/mnt/var/tmp/nix-connect-install/flake",
		"nixosConfigurations.ojuny.config.system.build.toplevel",
		"/nix/var/nix/builds",
		"/mnt/var/tmp/nix-connect-install/toplevel",
		[]string{"--eval-store", "/mnt"},
	), " ")
	if strings.Contains(arguments, "--print-out-paths") {
		t.Fatalf("arguments still print store paths: %s", arguments)
	}
	for _, expected := range []string{
		"--fallback",
		"--store /mnt",
		"--eval-store /mnt",
		"--out-link /mnt/var/tmp/nix-connect-install/toplevel",
		"/mnt/var/tmp/nix-connect-install/flake#nixosConfigurations.ojuny.config.system.build.toplevel",
	} {
		if !strings.Contains(arguments, expected) {
			t.Fatalf("arguments are missing %q: %s", expected, arguments)
		}
	}
}
