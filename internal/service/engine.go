package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/ojuny-project/nix-connect/internal/deploy"
	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/jobs"
	"github.com/ojuny-project/nix-connect/internal/ojuny"
	"github.com/ojuny-project/nix-connect/internal/registration"
	"github.com/ojuny-project/nix-connect/internal/state"
)

func (s *Service) RunDeploy(ctx context.Context, jobID, targetID string, request httpapi.DeployRequest) error {
	if s.Store.Config.Kind == "installed" {
		return s.runInstalled(ctx, jobID, request.Repository, request.Branch, request.Host, request.AdminKey, request.Mode, request.Timeout, request.MagicRollback)
	}
	return s.runLiveDeploy(ctx, jobID, request)
}

func (s *Service) RunUpdate(ctx context.Context, jobID, targetID string, request httpapi.UpdateRequest) error {
	record := s.Store.Registration
	if !record.Registered() {
		return errors.New("service: device is not registered")
	}
	return s.runInstalled(ctx, jobID, record.Repository, record.Branch, record.Host, request.AdminKey, request.Mode, request.Timeout, request.MagicRollback)
}

func (s *Service) runLiveDeploy(ctx context.Context, jobID string, request httpapi.DeployRequest) error {
	if request.Repository == "" || request.Branch == "" || request.Host == "" {
		return errors.New("service: repository, branch and host are required")
	}
	if request.Disk == "" {
		return errors.New("service: the target disk is required")
	}
	account := request.Account
	if account == "" {
		account = s.Store.Config.Account
	}
	adminKey := request.AdminKey
	if adminKey == "" {
		key, err := s.Store.SelectedAuthorizedKey()
		if err != nil {
			return err
		}
		adminKey = key
	}
	jobDirectory := s.Store.JobDir(jobID)
	if err := os.MkdirAll(jobDirectory, 0o700); err != nil {
		return err
	}
	prepared, source, err := s.prepareSource(ctx, jobDirectory, request.Repository, request.Branch, request.Host, request.Disk, account, adminKey, request.Firmware)
	if err != nil {
		return err
	}
	if prepared && s.hasRegenerateHardware(ctx, source) {
		return s.runTemplateInstall(ctx, jobID, request, source, account)
	}
	targetURL := request.Repository
	if prepared {
		targetURL = "path:" + source
	}
	targetURL = deploy.FlakeReference(targetURL)
	spec := deploy.WrapperSpec{
		TargetURL:    targetURL,
		Host:         request.Host,
		System:       "x86_64-linux",
		Account:      account,
		DiskDevice:   request.Disk,
		FirmwareEFI:  request.Firmware != "bios",
		IncludeDisko: !prepared,
	}
	if err := deploy.WriteWrapper(jobDirectory, spec, true); err != nil {
		return err
	}
	install := &deploy.Install{Runner: s.runner()}
	closure, err := install.Build(ctx, jobDirectory, request.Host)
	if err != nil {
		return err
	}
	if _, err := s.JobManager.SetState(jobID, jobs.StateStaged); err != nil {
		return err
	}
	s.JobManager.AppendLog(jobID, "built "+closure)
	if _, err := s.JobManager.SetState(jobID, jobs.StateInstalling); err != nil {
		return err
	}
	if _, err := s.JobManager.SetPhase(jobID, "installing"); err != nil {
		return err
	}
	if err := install.Install(ctx, jobDirectory, request.Host); err != nil {
		return err
	}
	root := s.InstallRoot
	if root == "" {
		root = "/mnt"
	}
	// A live deploy is only successful when the target root actually contains
	// an installed system. Without this check an install that never wrote the
	// disk could finish with a success state.
	if _, err := os.Stat(filepath.Join(root, "etc", "NIXOS")); err != nil {
		return fmt.Errorf("service: install did not write an installed system to %s: %w", root, err)
	}
	s.Store.Registration.Apply(request.Repository, request.Branch, request.Host, true, "", closure)
	if err := s.Store.SaveRegistration(); err != nil {
		return err
	}
	if targetURL != request.Repository {
		home := filepath.Join(root, "home", account, "repos", "nix-flake")
		if err := deploy.StageTree(filepath.Join(jobDirectory, "source"), home); err != nil {
			return err
		}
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

func (s *Service) prepareSource(ctx context.Context, jobDirectory, repository, branch, host, disk, account, adminKey, firmware string) (bool, string, error) {
	source := filepath.Join(jobDirectory, "source")
	preparer := &ojuny.Preparer{Runner: s.runner(), Git: "git"}
	if err := preparer.Clone(ctx, repository, branch, source); err != nil {
		return false, "", fmt.Errorf("service: clone %s: %w", repository, err)
	}
	if _, err := os.Stat(filepath.Join(source, "flake.nix")); err != nil {
		return false, "", fmt.Errorf("service: %s does not contain flake.nix", repository)
	}
	firmwareValue := "efi"
	if firmware == "bios" {
		firmwareValue = "bios"
	}
	arguments := []string{
		"run", "path:" + source + "#prepare-remote-repository", "--",
		"--root", source,
		"--hostname", host,
		"--username", account,
		"--disk", disk,
		"--firmware", firmwareValue,
	}
	if adminKey != "" {
		arguments = append(arguments, "--ssh-key", adminKey)
	}
	if _, err := s.runner().Run(ctx, source, nil, "nix", arguments...); err != nil {
		// The flake may not use the Ojuny template and therefore not provide the
		// preparation app. Fall back to the repository as it was cloned.
		return false, source, nil
	}
	if _, err := os.Stat(filepath.Join(source, "flake.nix")); err != nil {
		return false, "", fmt.Errorf("service: prepare remote repository removed flake.nix")
	}
	return true, source, nil
}

// hasRegenerateHardware reports whether the flake exposes the standardized
// hardware regeneration app.
func (s *Service) hasRegenerateHardware(ctx context.Context, source string) bool {
	_, err := s.runner().Run(ctx, source, nil, "nix", "eval", "--raw",
		"path:"+source+"#apps.x86_64-linux.regenerate-hardware.program")
	return err == nil
}

// runTemplateInstall follows the standardized template installer: partition and
// format the disk without disko, regenerate the hardware module against the
// mounted root, then run nixos-install.
func (s *Service) runTemplateInstall(ctx context.Context, jobID string, request httpapi.DeployRequest, source, account string) error {
	root := s.InstallRoot
	if root == "" {
		root = "/mnt"
	}
	firmware := "efi"
	if request.Firmware == "bios" {
		firmware = "bios"
	}
	if _, err := s.JobManager.SetState(jobID, jobs.StateInstalling); err != nil {
		return err
	}
	if _, err := s.JobManager.SetPhase(jobID, "partitioning "+request.Disk); err != nil {
		return err
	}
	layout := deploy.DiskLayout{
		Device: request.Disk,
		EFI:    firmware == "efi",
		Root:   root,
	}
	if err := layout.Prepare(ctx, s.runner()); err != nil {
		return err
	}
	if _, err := s.JobManager.SetPhase(jobID, "regenerating hardware"); err != nil {
		return err
	}
	arguments := []string{
		"run", "path:" + source + "#regenerate-hardware", "--",
		"--root", source,
		"--target-root", root,
		"--firmware", firmware,
		"--boot-device", request.Disk,
	}
	if output, err := s.runner().Run(ctx, source, nil, "nix", arguments...); err != nil {
		return fmt.Errorf("service: regenerate hardware: %w: %s", err, output)
	}
	if _, err := os.Stat(filepath.Join(source, ".git")); err == nil {
		if output, err := s.runner().Run(ctx, source, nil, "git", "add", "-A"); err != nil {
			return fmt.Errorf("service: stage regenerated hardware: %w: %s", err, output)
		}
	}
	if _, err := s.JobManager.SetPhase(jobID, "nixos-install"); err != nil {
		return err
	}
	installArguments := []string{"--flake", "path:" + source + "#" + request.Host, "--root", root, "--no-root-passwd"}
	if output, err := s.runner().Run(ctx, source, nil, "nixos-install", installArguments...); err != nil {
		return fmt.Errorf("service: nixos-install: %w: %s", err, output)
	}
	if _, err := os.Stat(filepath.Join(root, "etc", "NIXOS")); err != nil {
		return fmt.Errorf("service: install did not write an installed system to %s: %w", root, err)
	}
	closure, _ := s.runner().Run(ctx, "", nil, "readlink", "-f", filepath.Join(root, "nix", "var", "nix", "profiles", "system"))
	s.Store.Registration.Apply(request.Repository, request.Branch, request.Host, true, "", firstLine(closure))
	if err := s.Store.SaveRegistration(); err != nil {
		return err
	}
	home := filepath.Join(root, "home", account, "repos", "nix-flake")
	if err := deploy.StageTree(source, home); err != nil {
		return err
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

func (s *Service) RunISO(ctx context.Context, jobID string, request httpapi.ISORequest) error {
	flakeURL := deploy.NormalizeISOFlake(request.Source)
	if flakeURL == "" {
		flakeURL = deploy.NormalizeISOFlake(s.Store.Config.ISOSource)
	}
	if flakeURL == "" {
		flakeURL = state.DefaultISOSource
	}
	jobDirectory := s.Store.JobDir(jobID)
	if err := os.MkdirAll(jobDirectory, 0o700); err != nil {
		return err
	}
	adminKey, err := s.Store.SelectedAuthorizedKey()
	if err != nil {
		return err
	}
	if err := deploy.WriteISOWrapper(jobDirectory, deploy.ISOSpec{
		Flake:              flakeURL,
		AdminAuthorizedKey: adminKey,
	}); err != nil {
		return err
	}
	s.JobManager.AppendLog(jobID, "building deploytarget ISO")
	flake := "path:" + jobDirectory + "#nixosConfigurations.deploytarget.config.system.build.isoImage"
	if _, err := s.JobManager.SetState(jobID, jobs.StateBuilding); err != nil {
		return err
	}
	if _, err := s.JobManager.Update(jobID, func(job *jobs.Job) {
		job.Phase = "nix build"
	}); err != nil {
		return err
	}
	callerOutput := request.Output != ""
	destination := request.Output
	if destination == "" {
		destination = filepath.Join(s.Store.ISODir(), "deploy-target-iso")
	}
	if callerOutput && request.OwnerKnown {
		if err := mkdirAllOwned(filepath.Dir(destination), request.OwnerUID, request.OwnerGID); err != nil {
			return err
		}
	} else if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
		return err
	}
	output, err := s.runner().Run(ctx, jobDirectory, nil, "nix", "build", "-o", destination, "--print-out-paths", flake)
	if err != nil {
		return fmt.Errorf("service: build deploytarget ISO: %w: %s", err, output)
	}
	built := filepath.Join(deploy.OutputPath(output), "iso")
	if _, err := s.JobManager.Update(jobID, func(job *jobs.Job) {
		job.Phase = "linking result"
	}); err != nil {
		return err
	}
	entries, err := os.ReadDir(built)
	if err != nil {
		return err
	}
	var image string
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".iso") {
			image = filepath.Join(built, entry.Name())
			break
		}
	}
	if image == "" {
		return fmt.Errorf("service: no ISO image in %s", built)
	}
	if callerOutput && request.OwnerKnown {
		if err := os.Lchown(destination, request.OwnerUID, request.OwnerGID); err != nil {
			return fmt.Errorf("service: link deploytarget ISO: %w", err)
		}
	} else if parent, err := os.Stat(filepath.Dir(destination)); err == nil {
		if stat, ok := parent.Sys().(*syscall.Stat_t); ok {
			if err := os.Lchown(destination, int(stat.Uid), int(stat.Gid)); err != nil {
				return fmt.Errorf("service: link deploytarget ISO: %w", err)
			}
		}
	}
	s.JobManager.AppendLog(jobID, "linked "+destination)
	s.JobManager.AppendLog(jobID, "ISO "+image)
	if _, err := s.JobManager.Update(jobID, func(job *jobs.Job) {
		job.Phase = "complete"
	}); err != nil {
		return err
	}
	return nil
}

func (s *Service) RunPublish(ctx context.Context, jobID string, request httpapi.PublishRequest) error {
	record := s.Store.Registration
	if !record.Registered() {
		return errors.New("service: device is not registered")
	}
	if record.InstallMode != registration.ModeNoCommit {
		return errors.New("service: publish requires a no-commit registration")
	}
	if request.RemoteURL == "" {
		return errors.New("service: a new remote URL is required")
	}
	account := record.Account
	if account == "" {
		account = s.Store.Config.Account
	}
	directory := s.PublishRoot
	if directory == "" {
		home := filepath.Join("/home", account)
		if entry, err := user.Lookup(account); err == nil && entry.HomeDir != "" {
			home = entry.HomeDir
		}
		directory = filepath.Join(home, "repos", "nix-flake")
	}
	if _, err := os.Stat(filepath.Join(directory, ".git")); err != nil {
		return fmt.Errorf("service: publish checkout: %w", err)
	}
	branch := request.Branch
	if branch == "" {
		branch = record.Branch
	}
	if branch == "" {
		branch = "main"
	}
	preparer := &ojuny.Preparer{Runner: s.runner(), Git: "git"}
	if err := preparer.Publish(ctx, directory, request.RemoteURL, branch); err != nil {
		return err
	}
	record.Repository = request.RemoteURL
	record.Branch = branch
	record.EnableUpdates()
	s.Store.Registration = record
	if err := s.Store.SaveRegistration(); err != nil {
		return err
	}
	s.JobManager.AppendLog(jobID, "published to "+request.RemoteURL)
	return nil
}

func (s *Service) runInstalled(ctx context.Context, jobID, repository, branch, host, adminKey, mode string, timeout int, magicOverride *bool) error {
	if repository == "" || branch == "" || host == "" {
		return errors.New("service: repository, branch and host are required")
	}
	account := s.Store.Config.Account
	if adminKey == "" {
		var err error
		adminKey, err = s.Store.SelectedAuthorizedKey()
		if err != nil {
			return err
		}
	}
	jobDirectory := s.Store.JobDir(jobID)
	if err := os.MkdirAll(jobDirectory, 0o700); err != nil {
		return err
	}
	spec := deploy.WrapperSpec{
		TargetURL:    deploy.FlakeReference(repository),
		Host:         host,
		System:       "x86_64-linux",
		Account:      account,
		IncludeDisko: false,
	}
	if err := deploy.WriteWrapper(jobDirectory, spec, false); err != nil {
		return err
	}
	activationPath, err := s.buildPath(ctx, jobDirectory, "deploy.nodes."+host+".profiles.system.path")
	if err != nil {
		return err
	}
	closure, err := s.buildPath(ctx, jobDirectory, "nixosConfigurations."+host+".config.system.build.toplevel")
	if err != nil {
		return err
	}
	if _, err := s.JobManager.Update(jobID, func(job *jobs.Job) {
		job.Revision = closure
	}); err != nil {
		return err
	}
	activation := &deploy.Activation{Runner: s.runner(), SystemdRun: "systemd-run"}
	timeoutDuration := s.confirmTimeout(mode, timeout)
	magic := true
	if magicOverride != nil {
		magic = *magicOverride
	}
	if _, err := s.JobManager.SetState(jobID, jobs.StateActivating); err != nil {
		return err
	}
	previous, _ := s.runner().Run(ctx, "", nil, "readlink", "-f", "/run/current-system")
	canary, err := activation.Start(ctx, deploy.ActivationSpec{
		Command:        filepath.Join(activationPath, "activate-rs"),
		Args:           []string{"activate", closure, "--profile-path", "/nix/var/nix/profiles/system", "--temp-path", jobDirectory},
		Closure:        closure,
		TempDir:        jobDirectory,
		PreviousSystem: firstLine(previous),
		Timeout:        timeoutDuration,
		MagicRollback:  magic,
		AutoRollback:   magic,
		UnitName:       "nixconnect-activate-" + jobID,
	})
	if err != nil {
		return err
	}
	if magic {
		if err := s.waitForCanary(ctx, jobID, canary); err != nil {
			return err
		}
		if _, err := s.JobManager.SetCanary(jobID, canary, time.Now().Add(timeoutDuration)); err != nil {
			return err
		}
		if err := deploy.WaitForConfirmation(ctx, canary, timeoutDuration); err != nil {
			return fmt.Errorf("service: confirmation: %w", err)
		}
	}
	if err := s.waitForClosure(ctx, closure, 2*time.Minute); err != nil {
		return err
	}
	s.Store.Registration.Apply(repository, branch, host, true, "", closure)
	if err := s.Store.SaveRegistration(); err != nil {
		return err
	}
	job, ok := s.JobManager.Get(jobID)
	if ok {
		return s.VerifyActivation(ctx, job)
	}
	return nil
}

func (s *Service) VerifyActivation(ctx context.Context, job jobs.Job) error {
	if job.Revision == "" {
		_, err := s.JobManager.SetState(job.ID, jobs.StateSucceeded)
		return err
	}
	if err := s.waitForClosure(ctx, job.Revision, 60*time.Second); err != nil {
		_, _ = s.JobManager.Fail(job.ID, err.Error())
		return err
	}
	_, err := s.JobManager.SetState(job.ID, jobs.StateSucceeded)
	return err
}

func (s *Service) waitForCanary(ctx context.Context, jobID, canary string) error {
	unit := "nixconnect-activate-" + jobID
	deadline := time.Now().Add(15 * time.Minute)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(canary); err == nil {
			return nil
		}
		output, _ := s.runner().Run(ctx, "", nil, "systemctl", "is-active", unit)
		state := firstLine(output)
		switch state {
		case "active", "activating", "reloading":
		case "":
			return errors.New("service: activation unit state is unknown")
		default:
			return fmt.Errorf("service: activation stopped before the confirmation hook: %s", state)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return errors.New("service: activation did not reach the confirmation hook")
}

func (s *Service) waitForClosure(ctx context.Context, closure string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		output, err := s.runner().Run(ctx, "", nil, "readlink", "-f", "/run/current-system")
		if err == nil && firstLine(output) == closure {
			return nil
		}
		time.Sleep(time.Second)
	}
	return fmt.Errorf("service: activation did not reach %s", closure)
}

func (s *Service) buildPath(ctx context.Context, directory, attribute string) (string, error) {
	flake := "path:" + directory + "#" + attribute
	output, err := s.runner().Run(ctx, directory, nil, "nix", "build", "--no-link", "--print-out-paths", flake)
	if err != nil {
		return "", fmt.Errorf("service: build %s: %w: %s", attribute, err, output)
	}
	path := deploy.OutputPath(output)
	if path == "" {
		return "", fmt.Errorf("service: build %s produced no path", attribute)
	}
	return path, nil
}

func (s *Service) confirmTimeout(mode string, timeout int) time.Duration {
	if timeout > 0 {
		return time.Duration(timeout) * time.Second
	}
	if mode == "" {
		mode = s.Store.Config.MagicRollback.Mode
	}
	if mode == "manual" {
		return time.Duration(s.Store.Config.MagicRollback.ManualTimeout) * time.Second
	}
	return time.Duration(s.Store.Config.MagicRollback.AutomaticTimeout) * time.Second
}

func firstLine(value string) string {
	value = strings.TrimSpace(value)
	if index := strings.IndexByte(value, '\n'); index >= 0 {
		return strings.TrimSpace(value[:index])
	}
	return value
}

// mkdirAllOwned creates path and every missing ancestor, giving each
// directory it creates to the caller.
func mkdirAllOwned(path string, uid, gid int) error {
	missing := []string{}
	for current := path; ; current = filepath.Dir(current) {
		info, err := os.Stat(current)
		if err == nil {
			if !info.IsDir() {
				return fmt.Errorf("service: %s is not a directory", current)
			}
			break
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		missing = append(missing, current)
		if filepath.Dir(current) == current {
			break
		}
	}
	for index := len(missing) - 1; index >= 0; index-- {
		if err := os.Mkdir(missing[index], 0o700); err != nil {
			if errors.Is(err, os.ErrExist) {
				continue
			}
			return err
		}
		if err := os.Chown(missing[index], uid, gid); err != nil {
			return err
		}
	}
	return nil
}
