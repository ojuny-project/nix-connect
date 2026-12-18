package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/ojuny-project/nix-connect/internal/deploy"
	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/jobs"
	"github.com/ojuny-project/nix-connect/internal/ojuny"
)

const cloneRelativePath = "repos/nix-flake"

const (
	installScratch = "var/tmp/nix-connect-install"
	buildLogChunk  = 8 * 1024
	errorTailBytes = 4 * 1024
)

// targetClonePath keeps the clone inside the target home. An absolute or
// escaping path falls back to the default.
func targetClonePath(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return cloneRelativePath
	}
	cleaned := filepath.Clean(value)
	if filepath.IsAbs(cleaned) || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return cloneRelativePath
	}
	return cleaned
}

// isOjunyTemplate reports whether the flake exposes the standardized Ojuny
// preparation apps. A template always provides both.
func (s *Service) isOjunyTemplate(ctx context.Context, source string) bool {
	return s.hasFlakeApp(ctx, source, "prepare-repo") && s.hasFlakeApp(ctx, source, "regenerate-hardware")
}

func (s *Service) hasFlakeApp(ctx context.Context, source, name string) bool {
	_, err := s.runner().Run(ctx, source, nil, "nix", "eval", "--raw",
		"path:"+source+"#apps.x86_64-linux."+name+".program")
	return err == nil
}

func (s *Service) cloneSource(ctx context.Context, jobDirectory, repository, branch string) (string, error) {
	source := filepath.Join(jobDirectory, "source")
	preparer := &ojuny.Preparer{Runner: s.runner(), Git: "git"}
	if err := preparer.Clone(ctx, repository, branch, source); err != nil {
		return "", fmt.Errorf("service: clone %s: %w", repository, err)
	}
	if _, err := os.Stat(filepath.Join(source, "flake.nix")); err != nil {
		return "", fmt.Errorf("service: %s does not contain flake.nix", repository)
	}
	return source, nil
}

func (s *Service) installRoot() string {
	if s.InstallRoot != "" {
		return s.InstallRoot
	}
	return "/mnt"
}

// hashPassword mirrors the Calamares Ojuny module: the plaintext never reaches
// the target repository, only a yescrypt (or sha-512) hash. The password is
// read from stdin so it stays out of the process list.
func (s *Service) hashPassword(ctx context.Context, password string) (string, error) {
	if password == "" {
		return "!", nil
	}
	for _, method := range []string{"yescrypt", "sha-512"} {
		output, err := deploy.RunInput(ctx, s.runner(), strings.NewReader(password+"\n"), "mkpasswd", "-m", method, "--stdin")
		if err == nil && strings.TrimSpace(output) != "" {
			return strings.TrimSpace(output), nil
		}
	}
	return "", errors.New("service: mkpasswd failed")
}

// stateVersion mirrors the Calamares installer: the release of the live
// system, not a hard-coded value.
func stateVersion() string {
	data, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "VERSION_ID=") {
			continue
		}
		value := strings.Trim(strings.TrimPrefix(line, "VERSION_ID="), `"`)
		parts := strings.SplitN(value, ".", 3)
		if len(parts) >= 2 {
			return parts[0] + "." + parts[1]
		}
		return value
	}
	return ""
}

// runOjunyInstall is the remote equivalent of the Calamares Ojuny module:
// prepare-repo writes the user, host and hardware modules, regenerate-hardware
// records the real disks, then nixos-install writes the system.
func (s *Service) runOjunyInstall(ctx context.Context, jobID string, request httpapi.DeployRequest, source string) error {
	root := s.installRoot()
	hostname := request.Hostname
	if hostname == "" {
		hostname = request.Host
	}
	username := request.User
	if username == "" {
		username = request.Account
	}
	if username == "" {
		username = s.Store.Config.Account
	}
	if username == "" {
		return errors.New("service: a user name is required")
	}
	hashed, err := s.hashPassword(ctx, request.UserPassword)
	if err != nil {
		return err
	}
	fullname := request.Fullname
	if fullname == "" {
		fullname = username
	}
	clonePath := targetClonePath(request.ClonePath)
	if _, err := s.JobManager.SetState(jobID, jobs.StateInstalling); err != nil {
		return err
	}
	if _, err := s.JobManager.SetPhase(jobID, "partitioning "+request.Disk); err != nil {
		return err
	}
	firmware := request.Firmware
	if firmware != "bios" {
		firmware = "efi"
	}
	layout := deploy.DiskLayout{
		Device:     request.Disk,
		EFI:        firmware == "efi",
		Root:       root,
		FileSystem: request.FileSystem,
		Swap:       request.Swap,
		ESPSize:    request.ESPSize,
		Encrypt:    request.Encrypt,
		Passphrase: request.DiskPassphrase,
	}
	if err := layout.Prepare(ctx, s.runner()); err != nil {
		return err
	}
	homeLayout := deploy.HomeLayout{
		Root:           root,
		Mode:           request.HomeMode,
		Disk:           request.HomeDisk,
		Partition:      request.HomePartition,
		FileSystem:     request.HomeFileSystem,
		TargetDisk:     request.Disk,
		Encrypt:        request.HomeEncrypt,
		Passphrase:     request.HomePassphrase,
		RootEncrypt:    request.Encrypt,
		RootPassphrase: request.DiskPassphrase,
	}
	if homeLayout.Mode != "" && homeLayout.Mode != deploy.HomeModeNone {
		if _, err := s.JobManager.SetPhase(jobID, "preparing /home"); err != nil {
			return err
		}
	}
	homeMount, err := homeLayout.Prepare(ctx, s.runner())
	if err != nil {
		return err
	}
	if homeMount.Mode != deploy.HomeModeNone {
		// The home device is mounted before regenerate-hardware so the
		// generated hardware module records fileSystems."/home".
		defer func() {
			cleanupContext := context.WithoutCancel(ctx)
			if err := homeLayout.Unmount(cleanupContext, s.runner(), homeMount); err != nil {
				s.JobManager.AppendLog(jobID, "unmount home: "+err.Error())
			}
		}()
		if _, err := s.JobManager.SetPhase(jobID, "normalizing /home"); err != nil {
			return err
		}
		if err := homeLayout.Normalize(ctx, s.runner(), username); err != nil {
			return err
		}
	}
	extraFile := ""
	if bootConfig := layout.BootConfig(); bootConfig != "" {
		extraFile = filepath.Join(s.Store.JobDir(jobID), "extra-boot-config.nix")
		if err := os.WriteFile(extraFile, []byte(bootConfig+"\n"), 0o600); err != nil {
			return err
		}
	}
	if _, err := s.JobManager.SetPhase(jobID, "preparing template"); err != nil {
		return err
	}
	arguments := []string{
		"run", "path:" + source + "#prepare-repo", "--",
		"--root", source,
		"--username", username,
		"--fullname", fullname,
		"--hashed-password", hashed,
		"--hostname", hostname,
		"--clone-relative", clonePath,
		"--force",
		"--non-interactive",
	}
	if version := stateVersion(); version != "" {
		arguments = append(arguments, "--state-version", version)
	}
	if request.Shell != "" {
		arguments = append(arguments, "--shell", request.Shell)
	}
	if request.Timezone != "" {
		arguments = append(arguments, "--timezone", request.Timezone)
	}
	if request.Locale != "" {
		arguments = append(arguments, "--locale", request.Locale)
	}
	if request.Keymap != "" {
		arguments = append(arguments, "--keymap", request.Keymap)
	}
	if output, err := s.runner().Run(ctx, source, nil, "nix", arguments...); err != nil {
		return fmt.Errorf("service: prepare-repo: %w: %s", err, output)
	}
	if _, err := s.JobManager.SetPhase(jobID, "regenerating hardware"); err != nil {
		return err
	}
	hardwareArguments := []string{
		"run", "path:" + source + "#regenerate-hardware", "--",
		"--root", source,
		"--target-root", root,
		"--firmware", firmware,
		"--boot-device", request.Disk,
	}
	if extraFile != "" {
		hardwareArguments = append(hardwareArguments, "--extra-boot-config", extraFile)
	}
	if output, err := s.runner().Run(ctx, source, nil, "nix", hardwareArguments...); err != nil {
		return fmt.Errorf("service: regenerate hardware: %w: %s", err, output)
	}
	if _, err := os.Stat(filepath.Join(source, ".git")); err == nil {
		if output, err := s.runner().Run(ctx, source, nil, "git", "add", "-A"); err != nil {
			return fmt.Errorf("service: stage regenerated hardware: %w: %s", err, output)
		}
		commit := []string{"-c", "user.name=Ojuny Installer", "-c", "user.email=installer@ojuny.local",
			"commit", "-qm", "Prepare the custom template for this machine", "--allow-empty"}
		if output, err := s.runner().Run(ctx, source, nil, "git", commit...); err != nil {
			return fmt.Errorf("service: commit the prepared template: %w: %s", err, output)
		}
	}
	if _, err := s.JobManager.SetPhase(jobID, "building system"); err != nil {
		return err
	}
	// Build into the target store, not the live ISO's RAM-backed overlay.
	// The prepared tree is staged on the target and built from there, which is
	// what the attended and unattended installers do.
	buildDirectory := "/nix/var/nix/builds"
	targetBuildDirectory := filepath.Join(root, "nix/var/nix/builds")
	scratch := filepath.Join(root, installScratch)
	staging := filepath.Join(scratch, "flake")
	outLink := filepath.Join(scratch, "toplevel")
	evalStore := filepath.Join(scratch, "eval-store")
	for _, directory := range []string{
		targetBuildDirectory,
		scratch,
		staging,
		evalStore,
		filepath.Join(scratch, "cache"),
		filepath.Join(scratch, "state"),
	} {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			return err
		}
	}
	if output, err := s.runner().Run(ctx, "", nil, "mkdir", "-p", buildDirectory); err != nil {
		return fmt.Errorf("service: create the build directory: %w: %s", err, output)
	}
	if err := deploy.StageTree(source, staging); err != nil {
		return fmt.Errorf("service: stage the prepared flake on the target: %w", err)
	}
	if output, err := s.runner().Run(ctx, "", nil, "mount", "--bind", targetBuildDirectory, buildDirectory); err != nil {
		return fmt.Errorf("service: bind the build directory: %w: %s", err, output)
	}
	environment := []string{
		"TMPDIR=" + scratch,
		"XDG_CACHE_HOME=" + filepath.Join(scratch, "cache"),
		"XDG_STATE_HOME=" + filepath.Join(scratch, "state"),
	}
	systemPath, buildErr := s.buildTargetSystem(ctx, jobID, root, staging, outLink, evalStore,
		"nixosConfigurations."+hostname+".config.system.build.toplevel",
		buildDirectory, environment)
	if output, err := s.runner().Run(ctx, "", nil, "umount", buildDirectory); err != nil {
		s.JobManager.AppendLog(jobID, "umount build directory: "+err.Error()+": "+strings.TrimSpace(output))
	}
	if buildErr != nil {
		return buildErr
	}
	if _, err := s.JobManager.SetPhase(jobID, "nixos-install"); err != nil {
		return err
	}
	installArguments := []string{
		"--no-root-passwd",
		"--root", root,
		"--system", systemPath,
		"--option", "substituters", "local?root=/ http://127.0.0.1:5055",
		"--option", "require-sigs", "false",
		"--option", "fallback", "true",
		"--option", "build-dir", "/nix/var/nix/builds",
		"--option", "max-jobs", "1",
		"--option", "cores", "2",
	}
	if output, err := s.runner().Run(ctx, source, environment, "nixos-install", installArguments...); err != nil {
		return fmt.Errorf("service: nixos-install: %w: %s", err, output)
	}
	if _, err := os.Stat(filepath.Join(root, "etc", "NIXOS")); err != nil {
		return fmt.Errorf("service: install did not write an installed system to %s: %w", root, err)
	}
	if err := s.runBootorder(ctx, jobID, source, root); err != nil {
		s.JobManager.AppendLog(jobID, "bootorder: "+err.Error())
	}
	// The out-link target is the logical store path, which is what the target
	// system sees under /nix/store and what the registration must record.
	installedSystemPath := systemPath
	s.Store.Registration.Apply(request.Repository, request.Branch, hostname, true, "", installedSystemPath)
	if err := s.Store.SaveRegistration(); err != nil {
		return err
	}
	home := filepath.Join(root, "home", username)
	if err := os.MkdirAll(home, 0o755); err != nil {
		return err
	}
	if err := deploy.StageTree(source, filepath.Join(home, clonePath)); err != nil {
		return err
	}
	if err := s.applyTargetGit(ctx, filepath.Join(home, clonePath), request.Repository, request.Branch, request.TargetRepository, request.TargetBranch); err != nil {
		return err
	}
	guiShell := request.Shell
	if guiShell == "" {
		guiShell = detectShell(source)
	}
	if err := writeGUIState(home, username, clonePath, hostname, guiShell); err != nil {
		return err
	}
	// nixos-install runs home-manager as root, so the home tree can contain
	// root-owned files. Hand it back to the first user, as the installer does.
	if output, err := s.runner().Run(ctx, "", nil, "chown", "-R", "1000:100", home); err != nil {
		return fmt.Errorf("service: fix home ownership: %w: %s", err, output)
	}
	if _, err := s.JobManager.SetPhase(jobID, "staging"); err != nil {
		return err
	}
	if _, err := s.JobManager.SetState(jobID, jobs.StateSucceeded); err != nil {
		return err
	}
	if err := deploy.StageState(s.Store.Dir, root, jobID); err != nil {
		return err
	}
	if _, err := s.JobManager.SetPhase(jobID, "rebooting"); err != nil {
		return err
	}
	if output, err := s.runner().Run(ctx, "", nil, "systemctl", "reboot"); err != nil {
		return fmt.Errorf("service: reboot: %w: %s", err, output)
	}
	return nil
}

// buildRoutes mirrors the Ojuny installers: share the eval store with the
// build store first, then use a separate eval store, then none. Only a signal
// death moves on to the next route, which is the failure the first route
// produces.
func buildRoutes(root, evalStore string) [][]string {
	return [][]string{
		{"--eval-store", root},
		{"--eval-store", evalStore},
		{},
	}
}

func buildArguments(root, source, attribute, buildDirectory, outLink string, evalArgs []string) []string {
	arguments := []string{
		"--extra-experimental-features", "nix-command flakes",
		"build",
		"--fallback",
		"--store", root,
	}
	arguments = append(arguments, evalArgs...)
	arguments = append(arguments,
		"--option", "substituters", "local?root=/ http://127.0.0.1:5055",
		"--option", "require-sigs", "false",
		"--option", "build-dir", buildDirectory,
		"--option", "max-jobs", "1",
		"--option", "cores", "2",
		"--out-link", outLink,
		source+"#"+attribute,
	)
	return arguments
}

// buildTargetSystem evaluates and builds the target configuration in the
// target store. It escalates to a separate eval store when Nix is killed by a
// signal, as the attended installer does.
func (s *Service) buildTargetSystem(ctx context.Context, jobID, root, source, outLink, evalStore, attribute, buildDirectory string, environment []string) (string, error) {
	routes := buildRoutes(root, evalStore)
	var lastErr error
	for index, evalArgs := range routes {
		label := "shared eval store"
		if len(evalArgs) == 2 {
			label = "eval store " + evalArgs[1]
		}
		if err := os.Remove(outLink); err != nil && !os.IsNotExist(err) {
			return "", err
		}
		s.JobManager.AppendLog(jobID, fmt.Sprintf("build attempt %d/%d with %s", index+1, len(routes), label))
		arguments := buildArguments(root, source, attribute, buildDirectory, outLink, evalArgs)
		s.JobManager.AppendLog(jobID, "running: nix "+strings.Join(arguments, " "))
		output, streamed, err := s.runBuild(ctx, jobID, source, environment, arguments)
		if err == nil {
			path, linkErr := os.Readlink(outLink)
			if linkErr != nil {
				return "", fmt.Errorf("service: build %s produced no out-link: %w", attribute, linkErr)
			}
			if !filepath.IsAbs(path) {
				return "", fmt.Errorf("service: build %s produced a relative out-link: %s", attribute, path)
			}
			return path, nil
		}
		lastErr = err
		signal, signaled := deploy.SignalOf(err)
		if signaled {
			s.JobManager.AppendLog(jobID, fmt.Sprintf("build attempt %d was killed by %s", index+1, signal))
		}
		if !signaled || index == len(routes)-1 {
			s.recordBuildDiagnostics(ctx, jobID, root)
			if streamed {
				return "", fmt.Errorf("service: build %s: %w", attribute, err)
			}
			return "", fmt.Errorf("service: build %s: %w: %s", attribute, err, outputTail(output, errorTailBytes))
		}
	}
	return "", lastErr
}

// runBuild streams build output into the job log so a long build is visible
// while it runs. The streamed flag says the log already holds the output, so
// the returned error does not repeat it.
func (s *Service) runBuild(ctx context.Context, jobID, dir string, environment, arguments []string) (string, bool, error) {
	runner := s.runner()
	streamer, ok := runner.(deploy.StreamRunner)
	if !ok {
		output, err := runner.Run(ctx, dir, environment, "nix", arguments...)
		return output, false, err
	}
	var pending strings.Builder
	flush := func() {
		if pending.Len() == 0 {
			return
		}
		s.JobManager.AppendLog(jobID, pending.String())
		pending.Reset()
	}
	output, err := streamer.RunStream(ctx, dir, environment, func(line string) {
		pending.WriteString(line)
		pending.WriteString("\n")
		if pending.Len() >= buildLogChunk {
			flush()
		}
	}, "nix", arguments...)
	flush()
	return output, true, err
}

func (s *Service) recordBuildDiagnostics(ctx context.Context, jobID, root string) {
	for _, line := range buildDiagnostics(ctx, s.runner(), root) {
		s.JobManager.AppendLog(jobID, line)
	}
}

func buildDiagnostics(ctx context.Context, runner deploy.Runner, root string) []string {
	lines := []string{}
	for _, path := range []string{root, "/"} {
		free, err := freeBytes(path)
		if err != nil {
			continue
		}
		lines = append(lines, fmt.Sprintf("diagnostics: free space on %s: %s", path, humanBytes(free)))
	}
	if available, total, err := memoryAvailable(); err == nil {
		lines = append(lines, fmt.Sprintf("diagnostics: memory available: %s of %s", humanBytes(available), humanBytes(total)))
	}
	if output, err := runner.Run(ctx, "", nil, "dmesg", "--color=never"); err == nil {
		tail := tailLines(output, 40)
		if len(tail) > 0 {
			lines = append(lines, "diagnostics: dmesg tail:")
			for _, line := range tail {
				lines = append(lines, "  "+line)
			}
		}
	}
	return lines
}

func freeBytes(path string) (uint64, error) {
	var stats syscall.Statfs_t
	if err := syscall.Statfs(path, &stats); err != nil {
		return 0, err
	}
	return stats.Bavail * uint64(stats.Bsize), nil
}

func memoryAvailable() (uint64, uint64, error) {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0, err
	}
	var available, total uint64
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		var value uint64
		if _, err := fmt.Sscanf(fields[1], "%d", &value); err != nil {
			continue
		}
		switch fields[0] {
		case "MemAvailable:":
			available = value * 1024
		case "MemTotal:":
			total = value * 1024
		}
	}
	if total == 0 {
		return 0, 0, errors.New("meminfo is missing MemTotal")
	}
	return available, total, nil
}

func humanBytes(value uint64) string {
	const unit = 1024
	if value < unit {
		return fmt.Sprintf("%d B", value)
	}
	divisor, exponent := uint64(unit), 0
	for value/divisor >= unit && exponent < 5 {
		divisor *= unit
		exponent++
	}
	return fmt.Sprintf("%.1f %ciB", float64(value)/float64(divisor), "KMGTPE"[exponent])
}

func tailLines(text string, count int) []string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return nil
	}
	if len(lines) > count {
		lines = lines[len(lines)-count:]
	}
	return lines
}

func outputTail(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return text[len(text)-limit:]
}

var (
	ojunyShellPattern       = regexp.MustCompile(`shell\s*=\s*pkgs\.([A-Za-z0-9_-]+)\s*;`)
	ojunyUsersModulePattern = regexp.MustCompile(`(?:flake\s*\.\s*)?modules\s*\.\s*nixos\s*\.\s*"?users"?\s*=`)
)

func detectShell(root string) string {
	shell := "bash"
	stop := errors.New("stop")
	_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			if path != root {
				name := info.Name()
				if name == ".git" || name == "result" || name == "target" || name == "node_modules" || strings.HasPrefix(name, ".") {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !strings.HasSuffix(path, ".nix") {
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil || !strings.Contains(string(data), "flake") {
			return nil
		}
		if !ojunyUsersModulePattern.Match(data) {
			return nil
		}
		if match := ojunyShellPattern.FindSubmatch(data); match != nil {
			found := string(match[1])
			if found != "bash" && found != "bash-interactive" {
				shell = found
			}
		}
		return stop
	})
	return shell
}

// writeGUIState writes the same nix-settings-gui configuration the Calamares
// module writes, so a remotely installed target behaves like an ISO install.
func writeGUIState(home, username, clonePath, host, shell string) error {
	if shell == "" {
		shell = "bash"
	}
	directory := filepath.Join(home, ".config", "nix-settings-gui")
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return err
	}
	runtimeClone := filepath.Join("/home", username, clonePath)
	payload := map[string]any{
		"flake_path":            runtimeClone,
		"terminal_command":      "ghostty -e " + shell + " -c",
		"rebuild_command":       "sudo ojuny rebuild",
		"reload_dms_on_rebuild": true,
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(directory, "config.json"), append(data, '\n'), 0o644)
}

// runBootorder snapshots the firmware boot order before the install and
// installs the new entry after it, using the template's own app.
func (s *Service) runBootorder(ctx context.Context, jobID, source, root string) error {
	if !s.hasFlakeApp(ctx, source, "ojuny-bootorder") {
		return nil
	}
	bootMount := filepath.Join(root, "boot")
	previous := filepath.Join(s.Store.JobDir(jobID), "bootorder.txt")
	snapshot, err := s.runner().Run(ctx, source, []string{"OJUNY_BOOTORDER_MODE=snapshot"}, "nix", "run", "path:"+source+"#ojuny-bootorder")
	if err != nil {
		return err
	}
	if err := os.WriteFile(previous, []byte(snapshot), 0o600); err != nil {
		return err
	}
	environment := []string{
		"OJUNY_BOOTORDER_MODE=install",
		"OJUNY_BOOT_MOUNT=" + bootMount,
		"OJUNY_RECOVERY_ENABLED=true",
		"OJUNY_BOOTORDER_PREVIOUS=" + previous,
	}
	_, err = s.runner().Run(ctx, source, environment, "nix", "run", "path:"+source+"#ojuny-bootorder")
	return err
}
