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
		return s.runInstalled(ctx, jobID, request.Repository, request.Branch, request.Host, request.Hostname, request.AdminKey, request.Mode, request.Timeout, request.MagicRollback, false, "")
	}
	return s.runLiveDeploy(ctx, jobID, request)
}

func (s *Service) RunUpdate(ctx context.Context, jobID, targetID string, request httpapi.UpdateRequest) error {
	record := s.Store.Registration
	if !record.Registered() {
		return errors.New("service: device is not registered")
	}
	branch := s.registrationBranch(ctx, record)
	localSource, err := s.localUpdateSource(ctx, jobID, record.Repository, branch)
	if err != nil {
		return err
	}
	if localSource != "" {
		if _, err := s.JobManager.SetPhase(jobID, "building"); err != nil {
			return err
		}
	}
	return s.runInstalled(ctx, jobID, record.Repository, branch, record.Host, "", request.AdminKey, request.Mode, request.Timeout, request.MagicRollback, record.BranchAuto, localSource)
}

func (s *Service) runLiveDeploy(ctx context.Context, jobID string, request httpapi.DeployRequest) error {
	hostname := request.Hostname
	if hostname == "" {
		hostname = request.Host
	}
	if request.Repository == "" || request.Branch == "" || hostname == "" {
		return errors.New("service: repository, branch and hostname are required")
	}
	if request.Disk == "" {
		return errors.New("service: the target disk is required")
	}
	jobDirectory := s.Store.JobDir(jobID)
	if err := os.MkdirAll(jobDirectory, 0o700); err != nil {
		return err
	}
	source, err := s.cloneSource(ctx, jobDirectory, request.Repository, request.Branch)
	if err != nil {
		return err
	}
	ojuny := s.isOjunyTemplate(ctx, source)
	if _, err := s.JobManager.Update(jobID, func(job *jobs.Job) {
		job.Ojuny = ojuny
	}); err != nil {
		return err
	}
	if ojuny {
		return s.runOjunyInstall(ctx, jobID, request, source)
	}
	if request.Host == "" {
		return errors.New("service: a nixosConfigurations host is required")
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
	prepared, err := s.prepareGenericSource(ctx, source, request.Host, request.Disk, account, adminKey, request.Firmware)
	if err != nil {
		return err
	}
	targetURL := request.Repository
	if prepared {
		targetURL = "path:" + source
	}
	targetURL = deploy.FlakeReference(targetURL)
	spec := deploy.WrapperSpec{
		TargetURL: targetURL,
		Host:      request.Host,
		Hostname:  request.Hostname,
		System:    "x86_64-linux",
		Account:   account,
	}
	if err := deploy.WriteWrapper(jobDirectory, spec, true); err != nil {
		return err
	}
	if _, err := s.JobManager.SetState(jobID, jobs.StateBuilding); err != nil {
		return err
	}
	if _, err := s.JobManager.SetPhase(jobID, "building system"); err != nil {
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
	if targetURL != request.Repository {
		s.Store.Registration.LocalPath = filepath.Join("/home", account, targetClonePath(request.ClonePath))
	}
	if err := s.Store.SaveRegistration(); err != nil {
		return err
	}
	if targetURL != request.Repository {
		home := filepath.Join(root, "home", account)
		checkout := filepath.Join(home, targetClonePath(request.ClonePath))
		if err := deploy.StageTree(filepath.Join(jobDirectory, "source"), checkout); err != nil {
			return err
		}
		if err := s.applyTargetGit(ctx, checkout, request.Repository, request.Branch, request.TargetRepository, request.TargetBranch); err != nil {
			return err
		}
		if output, err := s.runner().Run(ctx, "", nil, "chown", "-R", "1000:100", home); err != nil {
			return fmt.Errorf("service: fix home ownership: %w: %s", err, output)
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

// applyTargetGit points the staged checkout at its target origin and moves it
// to the target branch. An empty target branch keeps the flake branch.
func (s *Service) applyTargetGit(ctx context.Context, directory, repository, branch, targetRepository, targetBranch string) error {
	if targetRepository != "" && targetRepository != repository {
		if output, err := s.runner().Run(ctx, directory, nil, "git", "remote", "set-url", "origin", targetRepository); err != nil {
			return fmt.Errorf("service: set the target origin: %w: %s", err, output)
		}
	}
	source := strings.TrimSpace(branch)
	target := strings.TrimSpace(targetBranch)
	if target == "" {
		target = source
	}
	if target == "" || target == source {
		return nil
	}
	if output, err := s.runner().Run(ctx, directory, nil, "git", "branch", "-m", target); err != nil {
		return fmt.Errorf("service: set the target branch: %w: %s", err, output)
	}
	return nil
}

func (s *Service) prepareGenericSource(ctx context.Context, source, host, disk, account, adminKey, firmware string) (bool, error) {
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
		return false, nil
	}
	if _, err := os.Stat(filepath.Join(source, "flake.nix")); err != nil {
		return false, fmt.Errorf("service: prepare remote repository removed flake.nix")
	}
	return true, nil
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
	s.JobManager.AppendLog(jobID, "building deploy target ISO")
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
		return fmt.Errorf("service: build deploy target ISO: %w: %s", err, output)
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
			return fmt.Errorf("service: link deploy target ISO: %w", err)
		}
	} else if parent, err := os.Stat(filepath.Dir(destination)); err == nil {
		if stat, ok := parent.Sys().(*syscall.Stat_t); ok {
			if err := os.Lchown(destination, int(stat.Uid), int(stat.Gid)); err != nil {
				return fmt.Errorf("service: link deploy target ISO: %w", err)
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
	if err := s.repairGitOwnership(directory); err != nil {
		return fmt.Errorf("service: fix publish checkout ownership: %w", err)
	}
	branch := request.Branch
	if branch == "" {
		branch = s.registrationBranch(ctx, record)
	}
	preparer := &ojuny.Preparer{Runner: s.gitRunner(directory), Git: "git"}
	if err := preparer.Publish(ctx, directory, request.RemoteURL, branch); err != nil {
		return err
	}
	record.Repository = request.RemoteURL
	record.Branch = branch
	record.BranchAuto = false
	record.LocalPath = directory
	record.EnableUpdates()
	s.Store.Registration = record
	if err := s.Store.SaveRegistration(); err != nil {
		return err
	}
	s.JobManager.AppendLog(jobID, "published to "+request.RemoteURL)
	return nil
}

func (s *Service) RunPush(ctx context.Context, jobID string) error {
	record := s.Store.Registration
	if !record.Registered() {
		return errors.New("service: device is not registered")
	}
	path := s.localFlakePath(record)
	if path == "" {
		return errors.New("service: local flake path is unknown")
	}
	if err := s.repairGitOwnership(path); err != nil {
		return fmt.Errorf("service: fix local flake ownership: %w", err)
	}
	info, err := s.readLocalFlake(ctx, path)
	if err != nil {
		return err
	}
	if !info.upstreamConfigured || info.upstreamRemote == "" || info.upstreamBranch == "" {
		return errors.New("service: the local flake has no configured upstream")
	}
	if _, err := s.JobManager.SetPhase(jobID, "pushing "+info.upstreamRemote+"/"+info.upstreamBranch); err != nil {
		return err
	}
	if _, err := s.runStatusGit(ctx, path, "push", info.upstreamRemote, "HEAD:refs/heads/"+info.upstreamBranch); err != nil {
		return fmt.Errorf("service: push: %w", err)
	}
	output, err := s.runStatusGit(ctx, path, "ls-remote", "--heads", info.upstreamRemote, "refs/heads/"+info.upstreamBranch)
	if err != nil {
		return fmt.Errorf("service: verify push: %w", err)
	}
	if !strings.Contains(output, info.head) {
		return errors.New("service: remote head does not match the local commit")
	}
	s.JobManager.AppendLog(jobID, "pushed "+info.head+" to "+info.upstreamURL+" "+info.upstreamBranch)
	return nil
}

func (s *Service) runInstalled(ctx context.Context, jobID, repository, branch, host, hostname, adminKey, mode string, timeout int, magicOverride *bool, keepAuto bool, localSource string) error {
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
	targetURL := repository
	if localSource != "" {
		targetURL = "path:" + localSource
	}
	spec := deploy.WrapperSpec{
		TargetURL: deploy.FlakeReference(targetURL),
		Host:      host,
		Hostname:  hostname,
		System:    "x86_64-linux",
		Account:   account,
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
	if localSource != "" {
		if err := s.repairGitOwnership(localSource); err != nil {
			return fmt.Errorf("service: fix local flake ownership: %w", err)
		}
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
	previous, _ := s.runner().Run(ctx, "", nil, "readlink", "-f", "/run/current-system")
	previousSystem := firstLine(previous)
	canaryPath := ""
	confirmDeadline := time.Time{}
	if magic {
		canaryPath = deploy.CanaryPath(jobDirectory, activationPath)
		confirmDeadline = deploy.ConfirmationDeadline(timeoutDuration)
	}
	if _, err := s.JobManager.Update(jobID, func(job *jobs.Job) {
		job.PreviousSystem = previousSystem
		job.CanaryPath = canaryPath
		job.ConfirmDeadline = confirmDeadline
	}); err != nil {
		return err
	}
	if _, err := s.JobManager.SetState(jobID, jobs.StateActivating); err != nil {
		return err
	}
	canary, err := activation.Start(ctx, deploy.ActivationSpec{
		Command:        filepath.Join(activationPath, "activate-rs"),
		Args:           []string{"activate", activationPath, "--profile-path", "/nix/var/nix/profiles/system", "--temp-path", jobDirectory},
		Closure:        activationPath,
		TempDir:        jobDirectory,
		PreviousSystem: previousSystem,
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
		if _, err := s.JobManager.SetCanary(jobID, canary, confirmDeadline); err != nil {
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
	if keepAuto {
		s.Store.Registration.BranchAuto = true
	}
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

func (s *Service) ResumeActivation(ctx context.Context, job jobs.Job) error {
	switch job.State {
	case jobs.StateActivating:
		canary := job.CanaryPath
		if canary == "" && job.PreviousSystem == "" {
			var err error
			canary, err = s.discoverActivationCanary(ctx, job.ID, s.Store.JobDir(job.ID))
			if err != nil {
				_, _ = s.JobManager.Fail(job.ID, err.Error())
				return err
			}
		}
		if canary != "" {
			if job.CanaryPath == "" {
				if _, err := s.JobManager.Update(job.ID, func(job *jobs.Job) {
					job.CanaryPath = canary
				}); err != nil {
					return err
				}
			}
			if err := s.waitForCanary(ctx, job.ID, canary); err != nil {
				_, _ = s.JobManager.Fail(job.ID, err.Error())
				return err
			}
			deadline := job.ConfirmDeadline
			if deadline.IsZero() {
				deadline = deploy.ConfirmationDeadline(s.confirmTimeout("", 0))
			}
			if _, err := s.JobManager.SetCanary(job.ID, canary, deadline); err != nil {
				_, _ = s.JobManager.Fail(job.ID, err.Error())
				return err
			}
			if err := s.waitForActivationConfirmation(ctx, job.ID, canary, deadline); err != nil {
				return err
			}
		} else if err := s.waitForClosure(ctx, job.Revision, 2*time.Minute); err != nil {
			_, _ = s.JobManager.Fail(job.ID, err.Error())
			return err
		}
	case jobs.StateAwaitingConfirmation:
		deadline := job.ConfirmDeadline
		if deadline.IsZero() {
			deadline = deploy.ConfirmationDeadline(s.confirmTimeout("", 0))
		}
		if err := s.waitForActivationConfirmation(ctx, job.ID, job.CanaryPath, deadline); err != nil {
			return err
		}
	case jobs.StateConfirming:
	default:
		return nil
	}
	if err := s.waitForClosure(ctx, job.Revision, 2*time.Minute); err != nil {
		_, _ = s.JobManager.Fail(job.ID, err.Error())
		return err
	}
	if err := s.finishResumedActivation(job); err != nil {
		_, _ = s.JobManager.Fail(job.ID, err.Error())
		return err
	}
	return s.VerifyActivation(ctx, job)
}

func (s *Service) discoverActivationCanary(ctx context.Context, jobID, directory string) (string, error) {
	unit := "nixconnect-activate-" + jobID
	deadline := time.Now().Add(15 * time.Minute)
	for time.Now().Before(deadline) {
		matches, _ := filepath.Glob(filepath.Join(directory, "deploy-rs-canary-*"))
		if len(matches) > 0 {
			return matches[0], nil
		}
		output, _ := s.runner().Run(ctx, "", nil, "systemctl", "is-active", unit)
		state := firstLine(output)
		switch state {
		case "active", "activating", "reloading":
		case "":
			return "", fmt.Errorf("service: activation unit state is unknown\n%s", s.activationJournal(ctx, unit))
		default:
			return "", nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return "", fmt.Errorf("service: activation did not reach the confirmation hook\n%s", s.activationJournal(ctx, unit))
}

func (s *Service) waitForActivationConfirmation(ctx context.Context, jobID, canary string, deadline time.Time) error {
	if canary == "" {
		err := errors.New("service: activation has no canary path")
		_, _ = s.JobManager.Fail(jobID, err.Error())
		return err
	}
	remaining := time.Until(deadline)
	if deadline.IsZero() {
		remaining = s.confirmTimeout("", 0)
	}
	if remaining <= 0 {
		err := deploy.ErrConfirmationTimeout
		_, _ = s.JobManager.Fail(jobID, err.Error())
		return fmt.Errorf("service: confirmation: %w", err)
	}
	if err := deploy.WaitForConfirmation(ctx, canary, remaining); err != nil {
		_, _ = s.JobManager.Fail(jobID, err.Error())
		return fmt.Errorf("service: confirmation: %w", err)
	}
	return nil
}

func (s *Service) finishResumedActivation(job jobs.Job) error {
	record := s.Store.Registration
	branchAuto := record.BranchAuto
	record.Apply(record.Repository, record.Branch, record.Host, true, "", job.Revision)
	if job.Kind == jobs.KindUpdate {
		record.BranchAuto = branchAuto
	}
	s.Store.Registration = record
	return s.Store.SaveRegistration()
}

// activationJournal returns the unit's log lines. A transient activation unit
// is collected when it exits, so the journal is the only evidence left.
func (s *Service) activationJournal(ctx context.Context, unit string) string {
	output, err := s.runner().Run(ctx, "", nil, "journalctl", "--unit", unit, "--no-pager", "--lines", "60")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(output)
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
			return fmt.Errorf("service: activation unit state is unknown\n%s", s.activationJournal(ctx, unit))
		default:
			return fmt.Errorf("service: activation stopped before the confirmation hook: %s\n%s", state, s.activationJournal(ctx, unit))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return fmt.Errorf("service: activation did not reach the confirmation hook\n%s", s.activationJournal(ctx, unit))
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
	output, err := s.runner().Run(ctx, directory, nil, "nix", "build", "--refresh", "--no-link", "--print-out-paths", flake)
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
