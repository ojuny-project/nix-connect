package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ojuny-project/nix-connect/internal/deploy"
	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/jobs"
	"github.com/ojuny-project/nix-connect/internal/registration"
)

type engineFakeRunner struct {
	calls         []string
	inputs        []string
	closure       string
	activation    string
	warning       string
	disks         string
	blkid         string
	blkidOutputs  map[string]string
	branches      string
	branchesErr   error
	allowOjuny    bool
	seedHome      bool
	currentBranch string
}

func (f *engineFakeRunner) RunInput(ctx context.Context, dir string, env []string, stdin io.Reader, name string, args ...string) (string, error) {
	data, err := io.ReadAll(stdin)
	if err != nil {
		return "", err
	}
	f.inputs = append(f.inputs, string(data))
	return f.Run(ctx, dir, env, name, args...)
}

func (f *engineFakeRunner) Run(_ context.Context, _ string, _ []string, name string, args ...string) (string, error) {
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	if name == "git" {
		if len(args) >= 2 && args[len(args)-2] == "--abbrev-ref" && args[len(args)-1] == "HEAD" {
			return f.currentBranch + "\n", nil
		}
		if len(args) > 0 && args[0] == "ls-remote" {
			if f.branchesErr != nil {
				return "", f.branchesErr
			}
			return f.branches, nil
		}
		for _, argument := range args {
			if argument != "clone" {
				continue
			}
			destination := args[len(args)-1]
			if err := os.MkdirAll(destination, 0o700); err != nil {
				return "", err
			}
			if err := os.WriteFile(filepath.Join(destination, "flake.nix"), []byte("{}"), 0o600); err != nil {
				return "", err
			}
		}
		return "", nil
	}
	if name == "lsblk" {
		return f.disks, nil
	}
	if name == "blkid" {
		if f.blkidOutputs != nil {
			if output, ok := f.blkidOutputs[strings.Join(args, " ")]; ok {
				return output, nil
			}
		}
		return f.blkid, nil
	}
	if name == "mkpasswd" {
		return "$y$j9T$hash\n", nil
	}
	if name == "nix" {
		joined := strings.Join(args, " ")
		if len(args) > 0 && args[0] == "eval" {
			if strings.Contains(joined, "nixosConfigurations") {
				return "[\"host\"]\n", nil
			}
			if strings.Contains(joined, "seed-home.program") {
				if f.seedHome {
					return "app", nil
				}
				return "", errors.New("no flake app")
			}
			if f.allowOjuny {
				return "app", nil
			}
			return "", errors.New("no flake app")
		}
		for index, argument := range args {
			if (argument != "-o" && argument != "--out-link") || index+1 >= len(args) {
				continue
			}
			if err := os.Symlink(f.closure, args[index+1]); err != nil {
				return "", err
			}
		}
		for _, argument := range args {
			if strings.Contains(argument, "isoImage") {
				return f.warning + f.closure + "\n", nil
			}
			if strings.Contains(argument, "deploy.nodes.") {
				return f.activation + "\n", nil
			}
			if strings.Contains(argument, "config.system.build.toplevel") {
				return f.closure + "\n", nil
			}
			if strings.Contains(argument, "build") && strings.Contains(joined, "--print-out-paths") {
				return f.closure + "\n", nil
			}
		}
		return "", nil
	}
	if name == "nixos-install" {
		root := ""
		for index, argument := range args {
			if argument == "--root" && index+1 < len(args) {
				root = args[index+1]
			}
		}
		if root == "" {
			return "", nil
		}
		if err := os.MkdirAll(filepath.Join(root, "etc"), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(root, "etc", "NIXOS"), nil, 0o644); err != nil {
			return "", err
		}
		return "", nil
	}
	if name == "readlink" {
		return f.closure + "\n", nil
	}
	if name == "systemctl" {
		return "active\n", nil
	}
	return "", nil
}

func TestRunLiveDeployStagesInstalledState(t *testing.T) {
	service, store := newTestService(t)
	store.Config.Kind = "live"
	service.InstallRoot = t.TempDir()
	if err := os.MkdirAll(filepath.Join(service.InstallRoot, "etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(service.InstallRoot, "etc", "NIXOS"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	runner := &engineFakeRunner{closure: "/nix/store/abc-system"}
	service.EngineRunner = runner
	job, err := service.JobManager.Create(jobs.KindDeploy, store.Identity.Fingerprint(), store.Identity.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	if err := service.RunDeploy(context.Background(), job.ID, store.Identity.Fingerprint(), httpapi.DeployRequest{
		Repository: "https://example.invalid/flake",
		Branch:     "main",
		Host:       "host",
		Disk:       "/dev/sda",
		Account:    "alice",
	}); err != nil {
		t.Fatal(err)
	}
	if store.Config.Kind != "live" {
		t.Fatalf("the running live daemon was switched to %q", store.Config.Kind)
	}
	if store.Registration.Repository != "https://example.invalid/flake" || !store.Registration.UpdatesAllowed {
		t.Fatalf("registration was not written: %+v", store.Registration)
	}
	staged := filepath.Join(service.InstallRoot, "var", "lib", "nix-connect", "identity", "identity.key")
	if _, err := os.Stat(staged); err != nil {
		t.Fatalf("identity was not staged: %v", err)
	}
	finished, _ := service.JobManager.Get(job.ID)
	if finished.State != jobs.StateSucceeded {
		t.Fatalf("unexpected job state %q", finished.State)
	}
	for _, expected := range []string{"disko --mode disko", "nixos-install", "systemctl reboot"} {
		found := false
		for _, call := range runner.calls {
			if strings.Contains(call, expected) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("missing call %q in %v", expected, runner.calls)
		}
	}
}

func TestRunLiveDeployFailsWhenNothingWasInstalled(t *testing.T) {
	service, store := newTestService(t)
	store.Config.Kind = "live"
	service.InstallRoot = t.TempDir()
	service.EngineRunner = &engineFakeRunner{closure: "/nix/store/abc-system"}
	job, err := service.JobManager.Create(jobs.KindDeploy, store.Identity.Fingerprint(), store.Identity.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	err = service.RunDeploy(context.Background(), job.ID, store.Identity.Fingerprint(), httpapi.DeployRequest{
		Repository: "https://example.invalid/flake",
		Branch:     "main",
		Host:       "host",
		Disk:       "/dev/sda",
		Account:    "alice",
	})
	if err == nil || !strings.Contains(err.Error(), "did not write an installed system") {
		t.Fatalf("an install that wrote nothing was reported as success: %v", err)
	}
}

// INVENTORY: integration.1.1
// INVENTORY: integration.1.2
// INVENTORY: integration.1.3
// INVENTORY: integration.1.4
// INVENTORY: integration.1.5
// INVENTORY: integration.1.6
// INVENTORY: ojuny.4.1
// INVENTORY: ojuny.4.2
// INVENTORY: ojuny.4.3
// INVENTORY: ojuny.4.4
// INVENTORY: ojuny.4.5
// INVENTORY: ojuny.4.6
// INVENTORY: ojuny.5.1
// INVENTORY: ojuny.5.2
// INVENTORY: ojuny.5.3
// INVENTORY: ojuny.5.4
// INVENTORY: ojuny.5.5
// INVENTORY: ojuny.6.1
// INVENTORY: ojuny.6.2
// INVENTORY: ojuny.6.3
// INVENTORY: ojuny.6.4
func TestRunLiveDeployUsesTheTemplateInstallerWithoutDisko(t *testing.T) {
	service, store := newTestService(t)
	store.Config.Kind = "live"
	service.InstallRoot = t.TempDir()
	runner := &engineFakeRunner{closure: "/nix/store/abc-system", allowOjuny: true}
	service.EngineRunner = runner
	job, err := service.JobManager.Create(jobs.KindDeploy, store.Identity.Fingerprint(), store.Identity.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	if err := service.RunDeploy(context.Background(), job.ID, store.Identity.Fingerprint(), httpapi.DeployRequest{
		Repository:   "https://example.invalid/flake",
		Branch:       "main",
		Host:         "host",
		Disk:         "/dev/sda",
		Account:      "alice",
		User:         "alice",
		UserPassword: "secret",
		Fullname:     "Alice",
		Shell:        "zsh",
		Timezone:     "Europe/Berlin",
		Locale:       "en_US.UTF-8",
		Keymap:       "de",
		FileSystem:   "btrfs",
		Swap:         "small",
		Firmware:     "efi",
	}); err != nil {
		t.Fatal(err)
	}
	finished, _ := service.JobManager.Get(job.ID)
	if finished.State != jobs.StateSucceeded {
		t.Fatalf("unexpected job state %q: %s", finished.State, finished.Error)
	}
	if store.Registration.LocalPath != "/home/alice/repos/nix-flake" {
		t.Fatalf("unexpected local flake path %q", store.Registration.LocalPath)
	}
	joined := strings.Join(runner.calls, "\n")
	source := filepath.Join(store.JobDir(job.ID), "source")
	for _, expected := range []string{
		"sgdisk --zap-all /dev/sda",
		"mkfs.btrfs",
		"mkfs.fat",
		"nix run path:" + source + "#prepare-repo -- --root " + source + " --username alice",
		"--hashed-password $y$j9T$hash",
		"--fullname Alice",
		"--hostname host",
		"--clone-relative repos/nix-flake",
		"--shell zsh",
		"--timezone Europe/Berlin",
		"--locale en_US.UTF-8",
		"--keymap de",
		"nix run path:" + source + "#regenerate-hardware -- --root " + source + " --target-root " + service.InstallRoot + " --firmware efi --boot-device /dev/sda",
		"mount --bind " + service.InstallRoot + "/nix/var/nix/builds /nix/var/nix/builds",
		"build --fallback --store " + service.InstallRoot + " --eval-store " + service.InstallRoot,
		"--option substituters local?root=/ http://127.0.0.1:5055",
		"--option build-dir /nix/var/nix/builds",
		"--out-link " + service.InstallRoot + "/var/tmp/nix-connect-install/toplevel",
		service.InstallRoot + "/var/tmp/nix-connect-install/flake#nixosConfigurations.host.config.system.build.toplevel",
		"umount /nix/var/nix/builds",
		"nixos-install --no-root-passwd --root " + service.InstallRoot + " --system /nix/store/abc-system",
		"systemctl reboot",
	} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("missing %q in the template install:\n%s", expected, joined)
		}
	}
	if strings.Contains(joined, "prepare-remote-repository") || strings.Contains(joined, "disko") {
		t.Fatalf("the template install still used the generic disko path:\n%s", joined)
	}
	if strings.Contains(joined, "#seed-home") {
		t.Fatalf("seed-home ran although the template does not expose it:\n%s", joined)
	}
	configPath := filepath.Join(service.InstallRoot, "home", "alice", ".config", "nix-settings-gui", "config.json")
	if _, err := os.Stat(configPath); !os.IsNotExist(err) {
		t.Fatalf("nix-connect wrote a hardcoded GUI config: %v", err)
	}
}

func TestRunOjunyInstallRunsTemplateSeedHomeBeforeHomeOwnership(t *testing.T) {
	service, store := newTestService(t)
	store.Config.Kind = "live"
	service.InstallRoot = t.TempDir()
	runner := &engineFakeRunner{closure: "/nix/store/abc-system", allowOjuny: true, seedHome: true}
	service.EngineRunner = runner
	job, err := service.JobManager.Create(jobs.KindDeploy, store.Identity.Fingerprint(), store.Identity.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	if err := service.RunDeploy(context.Background(), job.ID, store.Identity.Fingerprint(), httpapi.DeployRequest{
		Repository:       "https://example.invalid/flake",
		Branch:           "main",
		TargetRepository: "https://example.invalid/target",
		TargetBranch:     "release",
		Host:             "host",
		Disk:             "/dev/sda",
		Account:          "alice",
		User:             "alice",
		UserPassword:     "secret",
		Shell:            "zsh",
		Firmware:         "efi",
	}); err != nil {
		t.Fatal(err)
	}
	finished, _ := service.JobManager.Get(job.ID)
	if finished.State != jobs.StateSucceeded {
		t.Fatalf("unexpected job state %q: %s", finished.State, finished.Error)
	}
	joined := strings.Join(runner.calls, "\n")
	source := filepath.Join(store.JobDir(job.ID), "source")
	home := filepath.Join(service.InstallRoot, "home", "alice")
	expected := "nix run path:" + source + "#seed-home -- --home " + home +
		" --flake-path /home/alice/repos/nix-flake --username alice --hostname host --shell zsh"
	if !strings.Contains(joined, expected) {
		t.Fatalf("missing %q in the template install:\n%s", expected, joined)
	}
	branchIndex := strings.Index(joined, "git branch -m release")
	seedIndex := strings.Index(joined, expected)
	chownIndex := strings.Index(joined, "chown -R 1000:100 "+home)
	if branchIndex < 0 || seedIndex < 0 || chownIndex < 0 || branchIndex > seedIndex || seedIndex > chownIndex {
		t.Fatalf("seed-home did not run after target git setup and before home ownership:\n%s", joined)
	}
	configPath := filepath.Join(home, ".config", "nix-settings-gui", "config.json")
	if _, err := os.Stat(configPath); !os.IsNotExist(err) {
		t.Fatalf("nix-connect wrote a hardcoded GUI config: %v", err)
	}
}

func TestInspectFlakeDetectsTheFlow(t *testing.T) {
	service, _ := newTestService(t)
	runner := &engineFakeRunner{
		closure:    "/nix/store/abc-system",
		allowOjuny: true,
		branches: "aaa refs/heads/main\n" +
			"bbb refs/heads/dev\n" +
			"ccc refs/heads/feature/widgets\n",
	}
	service.EngineRunner = runner
	ctx := httpapi.WithPeer(context.Background(), "local")
	info, err := service.InspectFlake(ctx, httpapi.FlakeInspectRequest{Repository: "https://example.invalid/flake", Branch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if !info.Ojuny {
		t.Fatal("the Ojuny template was not detected")
	}
	if len(info.Hosts) != 1 || info.Hosts[0] != "host" {
		t.Fatalf("unexpected hosts %v", info.Hosts)
	}
	if joined := strings.Join(info.Branches, ","); joined != "dev,feature/widgets,main" {
		t.Fatalf("unexpected branches %q", joined)
	}
	found := false
	for _, call := range runner.calls {
		if call == "git ls-remote --heads -- https://example.invalid/flake" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("the remote heads were not listed: %v", runner.calls)
	}

	generic := &engineFakeRunner{closure: "/nix/store/abc-system", branches: "aaa refs/heads/main\n"}
	service.EngineRunner = generic
	info, err = service.InspectFlake(ctx, httpapi.FlakeInspectRequest{Repository: "https://example.invalid/flake", Branch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if info.Ojuny {
		t.Fatal("a generic flake was classified as an Ojuny template")
	}
}

func TestInspectFlakeKeepsAnEmptyBranchListWhenListingFails(t *testing.T) {
	service, _ := newTestService(t)
	service.EngineRunner = &engineFakeRunner{
		closure:     "/nix/store/abc-system",
		allowOjuny:  true,
		branchesErr: errors.New("git: no remote"),
	}
	ctx := httpapi.WithPeer(context.Background(), "local")
	info, err := service.InspectFlake(ctx, httpapi.FlakeInspectRequest{Repository: "https://example.invalid/flake", Branch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if !info.Ojuny {
		t.Fatal("the failed branch listing broke the inspection")
	}
	if len(info.Branches) != 0 {
		t.Fatalf("a failed listing returned branches %v", info.Branches)
	}
}

func TestInspectFlakeListsBranchesWithoutABranch(t *testing.T) {
	service, _ := newTestService(t)
	runner := &engineFakeRunner{
		closure:    "/nix/store/abc-system",
		allowOjuny: true,
		branches:   "aaa refs/heads/master\n",
	}
	service.EngineRunner = runner
	ctx := httpapi.WithPeer(context.Background(), "local")
	info, err := service.InspectFlake(ctx, httpapi.FlakeInspectRequest{Repository: "https://example.invalid/flake"})
	if err != nil {
		t.Fatal(err)
	}
	if joined := strings.Join(info.Branches, ","); joined != "master" {
		t.Fatalf("unexpected branches %q", joined)
	}
	cloneFound := false
	for _, call := range runner.calls {
		if !strings.HasPrefix(call, "git clone ") {
			continue
		}
		cloneFound = true
		if strings.Contains(call, "--branch") {
			t.Fatalf("the listing clone selected a branch: %s", call)
		}
	}
	if !cloneFound {
		t.Fatalf("the flake was not cloned: %v", runner.calls)
	}
}

func TestRunUpdateActivatesAndKeepsRegistration(t *testing.T) {
	service, store := newTestService(t)
	store.Config.Kind = "installed"
	store.Registration.Apply("https://example.invalid/flake", "main", "host", true, "", "")
	runner := &engineFakeRunner{closure: "/nix/store/abc-system", activation: "/nix/store/abc-activation"}
	service.EngineRunner = runner
	job, err := service.JobManager.Create(jobs.KindUpdate, store.Identity.Fingerprint(), store.Identity.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	magic := false
	if err := service.RunUpdate(context.Background(), job.ID, store.Identity.Fingerprint(), httpapi.UpdateRequest{MagicRollback: &magic}); err != nil {
		t.Fatal(err)
	}
	if store.Registration.Repository != "https://example.invalid/flake" || !store.Registration.UpdatesAllowed {
		t.Fatalf("registration changed unexpectedly: %+v", store.Registration)
	}
	finished, _ := service.JobManager.Get(job.ID)
	if finished.State != jobs.StateSucceeded || finished.Revision != "/nix/store/abc-system" {
		t.Fatalf("unexpected job: %+v", finished)
	}
	found := false
	for _, call := range runner.calls {
		if strings.HasPrefix(call, "systemd-run ") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("activation was not started through systemd-run: %v", runner.calls)
	}
}

func TestRunUpdateRequiresRegistration(t *testing.T) {
	service, _ := newTestService(t)
	job, _ := service.JobManager.Create(jobs.KindUpdate, service.Store.Identity.Fingerprint(), service.Store.Identity.Fingerprint())
	if err := service.RunUpdate(context.Background(), job.ID, service.Store.Identity.Fingerprint(), httpapi.UpdateRequest{}); err == nil {
		t.Fatal("update without a registration was accepted")
	}
}

func TestPrepareGenericSourceUsesTemplateCommand(t *testing.T) {
	service, _ := newTestService(t)
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "flake.nix"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := &engineFakeRunner{closure: "/nix/store/abc-system"}
	service.EngineRunner = runner
	prepared, err := service.prepareGenericSource(context.Background(), source, "host", "/dev/sda", "alice", "ssh-ed25519 AAAA", "efi")
	if err != nil {
		t.Fatal(err)
	}
	if !prepared {
		t.Fatal("the template preparation app was not detected")
	}
	found := false
	for _, call := range runner.calls {
		if strings.Contains(call, "prepare-remote-repository") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("template preparation was not invoked: %v", runner.calls)
	}
}

func TestRunISOStagesTheImage(t *testing.T) {
	service, store := newTestService(t)
	store.Config.ISOSource = "github:example/nix-connect"
	built := t.TempDir()
	if err := os.MkdirAll(filepath.Join(built, "iso"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(built, "iso", "nixos.iso"), []byte("image"), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := &engineFakeRunner{closure: built, warning: "warning: evaluation warning\n"}
	service.EngineRunner = runner
	job, err := service.JobManager.Create(jobs.KindISO, store.Identity.Fingerprint(), store.Identity.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(t.TempDir(), "nested", "iso", "deploy-target-iso")
	request := httpapi.ISORequest{
		Output:     output,
		OwnerUID:   os.Getuid(),
		OwnerGID:   os.Getgid(),
		OwnerKnown: true,
	}
	if err := service.RunISO(context.Background(), job.ID, request); err != nil {
		t.Fatal(err)
	}
	finished, ok := service.JobManager.Get(job.ID)
	if !ok || finished.State != jobs.StateBuilding || finished.Phase != "complete" {
		t.Fatalf("unexpected ISO job state: %+v", finished)
	}
	link, err := os.Lstat(output)
	if err != nil {
		t.Fatal(err)
	}
	if link.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("output is not an out-link: %s", link.Mode())
	}
	linkOwner, ok := link.Sys().(*syscall.Stat_t)
	if !ok || int(linkOwner.Uid) != os.Getuid() || int(linkOwner.Gid) != os.Getgid() {
		t.Fatalf("out-link keeps a foreign owner: %+v", linkOwner)
	}
	parent, err := os.Stat(filepath.Dir(output))
	if err != nil {
		t.Fatal(err)
	}
	parentOwner, ok := parent.Sys().(*syscall.Stat_t)
	if !ok || int(parentOwner.Uid) != os.Getuid() || int(parentOwner.Gid) != os.Getgid() {
		t.Fatalf("created directory keeps a foreign owner: %+v", parentOwner)
	}
	target, err := os.Readlink(output)
	if err != nil {
		t.Fatal(err)
	}
	if target != built {
		t.Fatalf("unexpected out-link target %q", target)
	}
	image, err := os.ReadFile(filepath.Join(output, "iso", "nixos.iso"))
	if err != nil || string(image) != "image" {
		t.Fatalf("unexpected image: %q %v", image, err)
	}
	jobDirectory := store.JobDir(job.ID)
	wrapperData, err := os.ReadFile(filepath.Join(jobDirectory, "flake.nix"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(wrapperData), "github:example/nix-connect") {
		t.Fatalf("wrapper is missing the configured URL: %q", wrapperData)
	}
	prepairedData, err := os.ReadFile(filepath.Join(jobDirectory, "prepaired.nix"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prepairedData), "adminAuthorizedKey") ||
		!strings.Contains(string(prepairedData), selectedLine(t, store)) {
		t.Fatalf("unexpected prepaired module: %q", prepairedData)
	}
	if strings.Contains(string(prepairedData), store.Identity.Fingerprint()) {
		t.Fatalf("the ISO still embeds the manager identity: %q", prepairedData)
	}
	found := false
	for _, call := range runner.calls {
		if strings.Contains(call, "isoImage") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("ISO build was not invoked: %v", runner.calls)
	}
}

func TestRunPublishUpdatesTheRegistration(t *testing.T) {
	service, store := newTestService(t)
	store.Registration.Apply("https://example.invalid/old", "main", "host", false, "no-commit", "")
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	service.PublishRoot = root
	runner := &engineFakeRunner{}
	service.EngineRunner = runner
	if err := service.RunPublish(context.Background(), "publish-job", httpapi.PublishRequest{
		RemoteURL: "https://example.invalid/new",
	}); err != nil {
		t.Fatal(err)
	}
	if store.Registration.Repository != "https://example.invalid/new" ||
		store.Registration.InstallMode != registration.ModePushed ||
		!store.Registration.UpdatesAllowed ||
		store.Registration.LocalPath != root {
		t.Fatalf("publish did not update the registration: %+v", store.Registration)
	}
	found := false
	for _, call := range runner.calls {
		if strings.Contains(call, "push --set-upstream nixconnect main") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("publish did not push: %v", runner.calls)
	}
}

func TestRunPublishRequiresNoCommitAndCheckout(t *testing.T) {
	service, store := newTestService(t)
	if err := service.RunPublish(context.Background(), "publish-job", httpapi.PublishRequest{RemoteURL: "https://example.invalid/new"}); err == nil || err.Error() != "service: device is not registered" {
		t.Fatalf("unexpected empty publish error: %v", err)
	}
	store.Registration.Apply("https://example.invalid/old", "main", "host", true, "", "")
	if err := service.RunPublish(context.Background(), "publish-job", httpapi.PublishRequest{RemoteURL: "https://example.invalid/new"}); err == nil || err.Error() != "service: publish requires a no-commit registration" {
		t.Fatalf("unexpected pushed publish error: %v", err)
	}
	store.Registration.Apply("https://example.invalid/old", "main", "host", false, "no-commit", "")
	service.PublishRoot = t.TempDir()
	if err := service.RunPublish(context.Background(), "publish-job", httpapi.PublishRequest{RemoteURL: "https://example.invalid/new"}); err == nil || !strings.Contains(err.Error(), "publish checkout") {
		t.Fatalf("unexpected checkout error: %v", err)
	}
}

func TestWaitForCanaryTracksTheUnit(t *testing.T) {
	service, _ := newTestService(t)
	service.EngineRunner = &engineFakeRunner{}
	directory := t.TempDir()
	canary := deploy.CanaryPath(directory, "/nix/store/abc-system")
	go func() {
		time.Sleep(50 * time.Millisecond)
		_ = deploy.ArmCanary(canary)
	}()
	if err := service.waitForCanary(context.Background(), "job", canary); err != nil {
		t.Fatal(err)
	}
}

func TestRunLiveDeployRequiresDisk(t *testing.T) {
	service, store := newTestService(t)
	store.Config.Kind = "live"
	service.EngineRunner = &engineFakeRunner{closure: "/nix/store/abc-system"}
	job, _ := service.JobManager.Create(jobs.KindDeploy, store.Identity.Fingerprint(), store.Identity.Fingerprint())
	if err := service.RunDeploy(context.Background(), job.ID, store.Identity.Fingerprint(), httpapi.DeployRequest{
		Repository: "https://example.invalid/flake",
		Branch:     "main",
		Host:       "host",
	}); err == nil {
		t.Fatal("deploy without a disk was accepted")
	}
}

func secondHomeDiskListing(disk, partition, fileSystem string) string {
	partitionFields := ""
	if partition != "" {
		partitionFields = fmt.Sprintf(`,"children":[{"name":%q,"path":%q,"size":1073741824,"type":"part","fstype":%q,"mountpoints":[]}]`,
			filepath.Base(partition), partition, fileSystem)
	}
	return fmt.Sprintf(`{"blockdevices":[
		{"name":"rootdisk","path":"/dev/rootdisk","size":107374182400,"type":"disk","fstype":null,"tran":"sata","rm":false,"ro":false,"mountpoints":[]},
		{"name":%q,"path":%q,"size":107374182400,"type":"disk","fstype":null,"tran":"sata","rm":false,"ro":false,"mountpoints":[null]%s}
	]}`, filepath.Base(disk), disk, partitionFields)
}

func TestRunOjunyInstallReformatsTheSecondHomeDisk(t *testing.T) {
	service, store := newTestService(t)
	store.Config.Kind = "live"
	service.InstallRoot = t.TempDir()
	disk := filepath.Join(t.TempDir(), "home-disk")
	partition := disk + "1"
	if err := os.WriteFile(partition, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	runner := &engineFakeRunner{
		closure:    "/nix/store/abc-system",
		allowOjuny: true,
		disks:      secondHomeDiskListing(disk, "", ""),
	}
	service.EngineRunner = runner
	job, err := service.JobManager.Create(jobs.KindDeploy, store.Identity.Fingerprint(), store.Identity.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	if err := service.RunDeploy(context.Background(), job.ID, store.Identity.Fingerprint(), httpapi.DeployRequest{
		Repository:     "https://example.invalid/flake",
		Branch:         "main",
		Host:           "host",
		Disk:           "/dev/rootdisk",
		Account:        "alice",
		User:           "alice",
		UserPassword:   "secret",
		Firmware:       "efi",
		HomeMode:       "reformat",
		HomeDisk:       disk,
		HomeFileSystem: "ext4",
	}); err != nil {
		t.Fatal(err)
	}
	finished, _ := service.JobManager.Get(job.ID)
	if finished.State != jobs.StateSucceeded {
		t.Fatalf("unexpected job state %q: %s", finished.State, finished.Error)
	}
	joined := strings.Join(runner.calls, "\n")
	home := filepath.Join(service.InstallRoot, "home")
	for _, expected := range []string{
		"sgdisk --zap-all " + disk,
		"--new=1:0:0 --typecode=1:8300 " + disk,
		"partprobe " + disk,
		"udevadm settle --timeout=10",
		"mkfs.ext4 -F -L home " + partition,
		"mount " + partition + " " + home,
		"chown -R 1000:100 " + filepath.Join(home, "alice"),
		"umount " + home,
	} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("missing %q in the second-drive install:\n%s", expected, joined)
		}
	}
	mountIndex := strings.Index(joined, "mount "+partition+" "+home)
	hardwareIndex := strings.Index(joined, "#regenerate-hardware")
	if mountIndex < 0 || hardwareIndex < 0 || mountIndex > hardwareIndex {
		t.Fatalf("/home was not mounted before hardware generation:\n%s", joined)
	}
}

func TestRunOjunyInstallMountsAnExistingHomePartition(t *testing.T) {
	service, store := newTestService(t)
	store.Config.Kind = "live"
	service.InstallRoot = t.TempDir()
	disk := filepath.Join(t.TempDir(), "home-disk")
	partition := disk + "1"
	runner := &engineFakeRunner{
		closure:    "/nix/store/abc-system",
		allowOjuny: true,
		disks:      secondHomeDiskListing(disk, partition, "ext4"),
		blkid:      "ext4\n",
	}
	service.EngineRunner = runner
	job, err := service.JobManager.Create(jobs.KindDeploy, store.Identity.Fingerprint(), store.Identity.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	if err := service.RunDeploy(context.Background(), job.ID, store.Identity.Fingerprint(), httpapi.DeployRequest{
		Repository:    "https://example.invalid/flake",
		Branch:        "main",
		Host:          "host",
		Disk:          "/dev/rootdisk",
		Account:       "alice",
		User:          "alice",
		UserPassword:  "secret",
		Firmware:      "efi",
		HomeMode:      "existing",
		HomePartition: partition,
	}); err != nil {
		t.Fatal(err)
	}
	finished, _ := service.JobManager.Get(job.ID)
	if finished.State != jobs.StateSucceeded {
		t.Fatalf("unexpected job state %q: %s", finished.State, finished.Error)
	}
	joined := strings.Join(runner.calls, "\n")
	home := filepath.Join(service.InstallRoot, "home")
	for _, expected := range []string{
		"blkid -s TYPE -o value " + partition,
		"mount -t ext4 " + partition + " " + home,
		"chown -R 1000:100 " + filepath.Join(home, "alice"),
		"umount " + home,
	} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("missing %q in the existing-home install:\n%s", expected, joined)
		}
	}
	if strings.Contains(joined, "mkfs.ext4 -F -L home "+partition) {
		t.Fatalf("the existing partition was formatted:\n%s", joined)
	}
}

func TestRunOjunyInstallReformatsEncryptedHomeDisk(t *testing.T) {
	service, store := newTestService(t)
	store.Config.Kind = "live"
	service.InstallRoot = t.TempDir()
	disk := filepath.Join(t.TempDir(), "home-disk")
	partition := disk + "1"
	if err := os.WriteFile(partition, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	runner := &engineFakeRunner{
		closure:    "/nix/store/abc-system",
		allowOjuny: true,
		disks:      secondHomeDiskListing(disk, "", ""),
		blkidOutputs: map[string]string{
			"-s UUID -o value " + partition: "home-luks-uuid\n",
		},
	}
	service.EngineRunner = runner
	job, err := service.JobManager.Create(jobs.KindDeploy, store.Identity.Fingerprint(), store.Identity.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	if err := service.RunDeploy(context.Background(), job.ID, store.Identity.Fingerprint(), httpapi.DeployRequest{
		Repository:     "https://example.invalid/flake",
		Branch:         "main",
		Host:           "host",
		Disk:           "/dev/rootdisk",
		Account:        "alice",
		User:           "alice",
		UserPassword:   "secret",
		Firmware:       "efi",
		HomeMode:       "reformat",
		HomeDisk:       disk,
		HomeFileSystem: "ext4",
		HomeEncrypt:    true,
		HomePassphrase: "home-secret",
	}); err != nil {
		t.Fatal(err)
	}
	finished, _ := service.JobManager.Get(job.ID)
	if finished.State != jobs.StateSucceeded {
		t.Fatalf("unexpected job state %q: %s", finished.State, finished.Error)
	}
	joined := strings.Join(runner.calls, "\n")
	mapper := "/dev/mapper/crypthome"
	home := filepath.Join(service.InstallRoot, "home")
	for _, expected := range []string{
		"cryptsetup luksFormat --type luks2 --batch-mode --key-file - " + partition,
		"cryptsetup open --key-file - " + partition + " crypthome",
		"mkfs.ext4 -F -L home " + mapper,
		"mount " + mapper + " " + home,
		"cryptsetup close crypthome",
	} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("missing %q in the encrypted home install:\n%s", expected, joined)
		}
	}
	if strings.Contains(joined, "home-secret") {
		t.Fatalf("the passphrase appears in argv:\n%s", joined)
	}
	passphrases := 0
	for _, input := range runner.inputs {
		if input == "home-secret" {
			passphrases++
		}
	}
	if passphrases != 2 {
		t.Fatalf("got %d passphrase stdin writes, want luksFormat and open: %v", passphrases, runner.inputs)
	}
	mountIndex := strings.Index(joined, "mount "+mapper+" "+home)
	hardwareIndex := strings.Index(joined, "#regenerate-hardware")
	if mountIndex < 0 || hardwareIndex < 0 || mountIndex > hardwareIndex {
		t.Fatalf("the encrypted /home was not mounted before hardware generation:\n%s", joined)
	}
}

func TestRunOjunyInstallMountsAnExistingLUKSHomePartition(t *testing.T) {
	service, store := newTestService(t)
	store.Config.Kind = "live"
	service.InstallRoot = t.TempDir()
	disk := filepath.Join(t.TempDir(), "home-disk")
	partition := disk + "1"
	mapper := "/dev/mapper/crypthome"
	runner := &engineFakeRunner{
		closure:    "/nix/store/abc-system",
		allowOjuny: true,
		disks:      secondHomeDiskListing(disk, partition, "crypto_LUKS"),
		blkidOutputs: map[string]string{
			"-s TYPE -o value " + partition: "crypto_LUKS\n",
			"-s UUID -o value " + partition: "existing-luks-uuid\n",
			"-s TYPE -o value " + mapper:    "ext4\n",
		},
	}
	service.EngineRunner = runner
	job, err := service.JobManager.Create(jobs.KindDeploy, store.Identity.Fingerprint(), store.Identity.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	if err := service.RunDeploy(context.Background(), job.ID, store.Identity.Fingerprint(), httpapi.DeployRequest{
		Repository:     "https://example.invalid/flake",
		Branch:         "main",
		Host:           "host",
		Disk:           "/dev/rootdisk",
		Account:        "alice",
		User:           "alice",
		UserPassword:   "secret",
		Firmware:       "efi",
		HomeMode:       "existing",
		HomePartition:  partition,
		HomePassphrase: "home-secret",
	}); err != nil {
		t.Fatal(err)
	}
	finished, _ := service.JobManager.Get(job.ID)
	if finished.State != jobs.StateSucceeded {
		t.Fatalf("unexpected job state %q: %s", finished.State, finished.Error)
	}
	joined := strings.Join(runner.calls, "\n")
	home := filepath.Join(service.InstallRoot, "home")
	for _, expected := range []string{
		"cryptsetup open --key-file - " + partition + " crypthome",
		"blkid -s TYPE -o value " + mapper,
		"mount -t ext4 " + mapper + " " + home,
		"cryptsetup close crypthome",
	} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("missing %q in the existing LUKS install:\n%s", expected, joined)
		}
	}
	if strings.Contains(joined, "mkfs.ext4 -F -L home "+partition) || strings.Contains(joined, "mkfs.ext4 -F -L home "+mapper) {
		t.Fatalf("the existing LUKS partition was formatted:\n%s", joined)
	}
	passphrases := 0
	for _, input := range runner.inputs {
		if input == "home-secret" {
			passphrases++
		}
	}
	if passphrases != 1 {
		t.Fatalf("got %d passphrase stdin writes, want one open: %v", passphrases, runner.inputs)
	}
}

func TestRunOjunyInstallReformatsEncryptedHomeWithRootPassphrase(t *testing.T) {
	service, store := newTestService(t)
	store.Config.Kind = "live"
	service.InstallRoot = t.TempDir()
	disk := filepath.Join(t.TempDir(), "home-disk")
	partition := disk + "1"
	if err := os.WriteFile(partition, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	runner := &engineFakeRunner{
		closure:    "/nix/store/abc-system",
		allowOjuny: true,
		disks:      secondHomeDiskListing(disk, "", ""),
		blkidOutputs: map[string]string{
			"-s UUID -o value " + partition: "shared-home-uuid\n",
		},
	}
	service.EngineRunner = runner
	job, err := service.JobManager.Create(jobs.KindDeploy, store.Identity.Fingerprint(), store.Identity.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	if err := service.RunDeploy(context.Background(), job.ID, store.Identity.Fingerprint(), httpapi.DeployRequest{
		Repository:     "https://example.invalid/flake",
		Branch:         "main",
		Host:           "host",
		Disk:           "/dev/rootdisk",
		Account:        "alice",
		User:           "alice",
		UserPassword:   "secret",
		Firmware:       "efi",
		Encrypt:        true,
		DiskPassphrase: "root-secret",
		HomeMode:       "reformat",
		HomeDisk:       disk,
		HomeFileSystem: "ext4",
		HomeEncrypt:    true,
	}); err != nil {
		t.Fatal(err)
	}
	finished, _ := service.JobManager.Get(job.ID)
	if finished.State != jobs.StateSucceeded {
		t.Fatalf("unexpected job state %q: %s", finished.State, finished.Error)
	}
	joined := strings.Join(runner.calls, "\n")
	home := filepath.Join(service.InstallRoot, "home")
	for _, expected := range []string{
		"cryptsetup luksFormat --type luks2 --batch-mode --key-file - " + partition,
		"cryptsetup open --key-file - " + partition + " crypthome",
		"mount /dev/mapper/crypthome " + home,
		"cryptsetup close crypthome",
	} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("missing %q in the shared-passphrase install:\n%s", expected, joined)
		}
	}
	if strings.Contains(joined, "luksAddKey") {
		t.Fatalf("a fresh reformat added an extra key:\n%s", joined)
	}
	if countTestInput(runner.inputs, "root-secret") != 4 || countTestInput(runner.inputs, "home-secret") != 0 {
		t.Fatalf("unexpected stdin writes %v", runner.inputs)
	}
	if strings.Contains(joined, "root-secret") || strings.Contains(joined, "home-secret") {
		t.Fatalf("a passphrase appears in argv:\n%s", joined)
	}
	logLines, err := service.JobManager.Log(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	logText := strings.Join(logLines, "\n")
	if strings.Contains(logText, "root-secret") || strings.Contains(logText, "home-secret") {
		t.Fatalf("a passphrase appears in the job log:\n%s", logText)
	}
}

func TestRunOjunyInstallExistingLUKSUsesRootPassphrase(t *testing.T) {
	service, store := newTestService(t)
	store.Config.Kind = "live"
	service.InstallRoot = t.TempDir()
	disk := filepath.Join(t.TempDir(), "home-disk")
	partition := disk + "1"
	mapper := "/dev/mapper/crypthome"
	runner := &engineFakeRunner{
		closure:    "/nix/store/abc-system",
		allowOjuny: true,
		disks:      secondHomeDiskListing(disk, partition, "crypto_LUKS"),
		blkidOutputs: map[string]string{
			"-s TYPE -o value " + partition: "crypto_LUKS\n",
			"-s UUID -o value " + partition: "existing-luks-uuid\n",
			"-s TYPE -o value " + mapper:    "ext4\n",
		},
	}
	service.EngineRunner = runner
	job, err := service.JobManager.Create(jobs.KindDeploy, store.Identity.Fingerprint(), store.Identity.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	if err := service.RunDeploy(context.Background(), job.ID, store.Identity.Fingerprint(), httpapi.DeployRequest{
		Repository:     "https://example.invalid/flake",
		Branch:         "main",
		Host:           "host",
		Disk:           "/dev/rootdisk",
		Account:        "alice",
		User:           "alice",
		UserPassword:   "secret",
		Firmware:       "efi",
		Encrypt:        true,
		DiskPassphrase: "root-secret",
		HomeMode:       "existing",
		HomePartition:  partition,
	}); err != nil {
		t.Fatal(err)
	}
	finished, _ := service.JobManager.Get(job.ID)
	if finished.State != jobs.StateSucceeded {
		t.Fatalf("unexpected job state %q: %s", finished.State, finished.Error)
	}
	joined := strings.Join(runner.calls, "\n")
	home := filepath.Join(service.InstallRoot, "home")
	for _, expected := range []string{
		"cryptsetup open --key-file - " + partition + " crypthome",
		"mount -t ext4 " + mapper + " " + home,
		"cryptsetup close crypthome",
	} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("missing %q in the existing LUKS install:\n%s", expected, joined)
		}
	}
	if strings.Contains(joined, "luksAddKey") {
		t.Fatalf("empty home passphrase added a key:\n%s", joined)
	}
	if countTestInput(runner.inputs, "root-secret") != 3 || countTestInput(runner.inputs, "home-secret") != 0 {
		t.Fatalf("unexpected stdin writes %v", runner.inputs)
	}
	if strings.Contains(joined, "root-secret") || strings.Contains(joined, "home-secret") {
		t.Fatalf("a passphrase appears in argv:\n%s", joined)
	}
}

func TestRunOjunyInstallExistingLUKSAddsRootKey(t *testing.T) {
	service, store := newTestService(t)
	store.Config.Kind = "live"
	service.InstallRoot = t.TempDir()
	disk := filepath.Join(t.TempDir(), "home-disk")
	partition := disk + "1"
	mapper := "/dev/mapper/crypthome"
	runner := &engineFakeRunner{
		closure:    "/nix/store/abc-system",
		allowOjuny: true,
		disks:      secondHomeDiskListing(disk, partition, "crypto_LUKS"),
		blkidOutputs: map[string]string{
			"-s TYPE -o value " + partition: "crypto_LUKS\n",
			"-s UUID -o value " + partition: "existing-luks-uuid\n",
			"-s TYPE -o value " + mapper:    "ext4\n",
		},
	}
	service.EngineRunner = runner
	job, err := service.JobManager.Create(jobs.KindDeploy, store.Identity.Fingerprint(), store.Identity.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	if err := service.RunDeploy(context.Background(), job.ID, store.Identity.Fingerprint(), httpapi.DeployRequest{
		Repository:     "https://example.invalid/flake",
		Branch:         "main",
		Host:           "host",
		Disk:           "/dev/rootdisk",
		Account:        "alice",
		User:           "alice",
		UserPassword:   "secret",
		Firmware:       "efi",
		Encrypt:        true,
		DiskPassphrase: "root-secret",
		HomeMode:       "existing",
		HomePartition:  partition,
		HomePassphrase: "home-secret",
	}); err != nil {
		t.Fatal(err)
	}
	finished, _ := service.JobManager.Get(job.ID)
	if finished.State != jobs.StateSucceeded {
		t.Fatalf("unexpected job state %q: %s", finished.State, finished.Error)
	}
	joined := strings.Join(runner.calls, "\n")
	if !strings.Contains(joined, "cryptsetup luksAddKey --key-file - "+partition+" ") {
		t.Fatalf("the root passphrase key was not added:\n%s", joined)
	}
	if countTestInput(runner.inputs, "root-secret") != 2 || countTestInput(runner.inputs, "home-secret") != 2 {
		t.Fatalf("unexpected stdin writes %v", runner.inputs)
	}
	if strings.Contains(joined, "root-secret") || strings.Contains(joined, "home-secret") {
		t.Fatalf("a passphrase appears in argv:\n%s", joined)
	}
}

func countTestInput(inputs []string, value string) int {
	count := 0
	for _, input := range inputs {
		if input == value {
			count++
		}
	}
	return count
}

func TestRunOjunyInstallStopsOnAmbiguousExistingHome(t *testing.T) {
	service, store := newTestService(t)
	store.Config.Kind = "live"
	service.InstallRoot = t.TempDir()
	for _, name := range []string{"first", "second"} {
		if err := os.MkdirAll(filepath.Join(service.InstallRoot, "home", name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	disk := filepath.Join(t.TempDir(), "home-disk")
	partition := disk + "1"
	runner := &engineFakeRunner{
		closure:    "/nix/store/abc-system",
		allowOjuny: true,
		disks:      secondHomeDiskListing(disk, partition, "ext4"),
		blkid:      "ext4\n",
	}
	service.EngineRunner = runner
	job, err := service.JobManager.Create(jobs.KindDeploy, store.Identity.Fingerprint(), store.Identity.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	err = service.RunDeploy(context.Background(), job.ID, store.Identity.Fingerprint(), httpapi.DeployRequest{
		Repository:    "https://example.invalid/flake",
		Branch:        "main",
		Host:          "host",
		Disk:          "/dev/rootdisk",
		Account:       "alice",
		User:          "alice",
		UserPassword:  "secret",
		Firmware:      "efi",
		HomeMode:      "existing",
		HomePartition: partition,
	})
	if err == nil || !strings.Contains(err.Error(), "multiple user directories and none matches alice") {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(strings.Join(runner.calls, "\n"), "umount "+filepath.Join(service.InstallRoot, "home")) {
		t.Fatalf("the home mount was not cleaned up:\n%s", strings.Join(runner.calls, "\n"))
	}
}
