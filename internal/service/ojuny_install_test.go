package service

import (
	"context"
	"errors"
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

type seedHomeRunner struct {
	calls       []string
	hasSeedHome bool
}

func (r *seedHomeRunner) Run(_ context.Context, _ string, _ []string, name string, args ...string) (string, error) {
	call := name + " " + strings.Join(args, " ")
	r.calls = append(r.calls, call)
	if name == "nix" && len(args) > 0 && args[0] == "eval" {
		if r.hasSeedHome && strings.Contains(call, "#apps.x86_64-linux.seed-home.program") {
			return "app", nil
		}
		return "", errors.New("no flake app")
	}
	return "", nil
}

func TestSeedHomeRunsOnlyWhenTemplateExposesIt(t *testing.T) {
	home := t.TempDir()
	ctx := context.Background()
	configPath := filepath.Join(home, ".config", "nix-settings-gui", "config.json")

	without := &seedHomeRunner{}
	service := &Service{EngineRunner: without}
	if err := service.seedHome(ctx, "/source", home, "alice", "repos/nix-flake", "host", "zsh"); err != nil {
		t.Fatal(err)
	}
	if len(without.calls) != 1 || !strings.Contains(without.calls[0], "seed-home.program") {
		t.Fatalf("unexpected calls without seed-home: %v", without.calls)
	}
	if _, err := os.Stat(configPath); !os.IsNotExist(err) {
		t.Fatalf("nix-connect wrote a GUI config without seed-home: %v", err)
	}

	with := &seedHomeRunner{hasSeedHome: true}
	service.EngineRunner = with
	if err := service.seedHome(ctx, "/source", home, "alice", "repos/nix-flake", "host", "zsh"); err != nil {
		t.Fatal(err)
	}
	expected := "nix run path:/source#seed-home -- --home " + home +
		" --flake-path /home/alice/repos/nix-flake --username alice --hostname host --shell zsh"
	if len(with.calls) != 2 || with.calls[1] != expected {
		t.Fatalf("seed-home calls are %v, want %q", with.calls, expected)
	}
	if _, err := os.Stat(configPath); !os.IsNotExist(err) {
		t.Fatalf("nix-connect wrote a hardcoded GUI config: %v", err)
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
