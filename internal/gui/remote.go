package gui

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/jobs"
	"github.com/ojuny-project/nix-connect/internal/pathutil"
	"github.com/ojuny-project/nix-connect/internal/registration"
)

const remoteRoot = "~/repos/remote"

func remoteCheckoutPath(device httpapi.Device) (string, error) {
	root, err := pathutil.Expand(remoteRoot)
	if err != nil {
		return "", err
	}
	short := deviceShortID(device)
	if short == "" {
		return "", fmt.Errorf("device ID is missing")
	}
	name := short
	if host := safePathPart(device.Hostname); host != "" {
		name = host + "-" + short
	}
	return filepath.Join(root, name), nil
}

func safePathPart(value string) string {
	value = strings.TrimSpace(value)
	value = strings.NewReplacer("/", "_", "\\", "_", "\x00", "").Replace(value)
	if value == "." || value == ".." {
		return ""
	}
	return value
}

func gitRemoteURL(repository string) string {
	value := strings.TrimSpace(repository)
	if strings.HasPrefix(value, "path:") {
		return strings.TrimPrefix(value, "path:")
	}
	return value
}

func canonicalRepository(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	value = gitRemoteURL(value)
	if filepath.IsAbs(value) || strings.HasPrefix(value, "./") || strings.HasPrefix(value, "../") {
		return "path:" + filepath.Clean(value)
	}
	value = strings.TrimRight(value, "/")
	value = strings.TrimSuffix(value, ".git")
	if strings.HasPrefix(value, "git@") {
		rest := strings.TrimPrefix(value, "git@")
		if host, path, ok := strings.Cut(rest, ":"); ok {
			return forgeRepository(host, path)
		}
	}
	if parsed, err := url.Parse(value); err == nil && parsed.Scheme != "" && parsed.Host != "" {
		return forgeRepository(parsed.Host, parsed.Path)
	}
	if scheme, rest, ok := strings.Cut(value, ":"); ok && scheme != "" && rest != "" && !strings.Contains(rest, "://") {
		return forgeRepository(scheme, rest)
	}
	return value
}

func forgeRepository(host, path string) string {
	host = strings.ToLower(strings.TrimPrefix(host, "www."))
	path = strings.Trim(path, "/")
	path = strings.TrimSuffix(path, ".git")
	switch host {
	case "github.com", "github":
		return "github:" + path
	case "gitlab.com", "gitlab":
		return "gitlab:" + path
	default:
		return host + "/" + path
	}
}

func compareRepository(left, right string) bool {
	left = canonicalRepository(left)
	right = canonicalRepository(right)
	return left != "" && left == right
}

func remoteSettingsNeedsPush(status httpapi.FlakeStatus, record registration.Record) bool {
	if !status.CanPush || status.Unpushed <= 0 || status.Comparison != httpapi.FlakeRelated || status.Ahead <= 0 {
		return false
	}
	if status.UpstreamURL == "" || status.UpstreamBranch == "" {
		return false
	}
	if strings.TrimSpace(record.Repository) == "" || strings.TrimSpace(record.Branch) == "" {
		return false
	}
	return status.UpstreamBranch == record.Branch && compareRepository(status.UpstreamURL, record.Repository)
}

func waitForPushJob(ctx context.Context, client *httpapi.Client, jobID string) error {
	for {
		job, err := client.Job(ctx, jobID)
		if err != nil {
			return err
		}
		switch job.State {
		case jobs.StateSucceeded:
			return nil
		case jobs.StateFailed, jobs.StateCancelled, jobs.StateRolledBack, jobs.StateInterrupted:
			message := httpapi.CleanError(job.Error)
			if message == "" {
				message = string(job.State)
			}
			return fmt.Errorf("%s", message)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func prepareRemoteSettings(ctx context.Context, client *httpapi.Client, device httpapi.Device, record registration.Record, push bool, password string) (string, error) {
	if push {
		jobID, err := client.Push(ctx, device.ID, httpapi.PushRequest{Password: password})
		if err != nil {
			return "", fmt.Errorf("push before remote settings: %w", err)
		}
		if err := waitForPushJob(ctx, client, jobID); err != nil {
			return "", fmt.Errorf("push before remote settings: %w", err)
		}
	}
	return prepareRemoteCheckout(ctx, device, record)
}

func remoteSettingsArgs(path string) []string {
	return []string{"--remote", path}
}

func openRemoteSettings(executable, path string) error {
	command := exec.Command(executable, remoteSettingsArgs(path)...)
	command.Env = os.Environ()
	return command.Start()
}

func nixSettingsGUI() (string, bool) {
	path, err := exec.LookPath("nix-settings-gui")
	return path, err == nil
}

func remoteSettingsAvailability(device httpapi.Device, state RegistrationState, executable string, installed bool) (bool, []string) {
	var missing []string
	if !installed || executable == "" {
		missing = append(missing, "nix-settings-gui is not installed")
	}
	if !device.Self && !device.Managed {
		missing = append(missing, "device registration is unavailable")
		return false, missing
	}
	if !state.Loaded {
		missing = append(missing, "device registration is not loaded")
		return false, missing
	}
	if state.Err != "" {
		missing = append(missing, "device registration is unavailable: "+httpapi.CleanError(state.Err))
		return false, missing
	}
	if strings.TrimSpace(state.Record.Repository) == "" {
		missing = append(missing, "repository is missing")
	}
	if strings.TrimSpace(state.Record.Branch) == "" {
		missing = append(missing, "branch is missing")
	}
	return len(missing) == 0, missing
}

func remoteSettingsTooltip(enabled bool, missing []string, path string) string {
	if enabled {
		return "Clone or update " + path + " and open it in nix-settings-gui"
	}
	return "Missing: " + strings.Join(missing, "; ")
}

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	command := exec.CommandContext(ctx, "git", args...)
	if dir != "" {
		command.Dir = dir
	}
	output, err := command.CombinedOutput()
	text := strings.TrimSpace(string(output))
	if err != nil {
		if text == "" {
			return text, fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
		}
		return text, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, text)
	}
	return text, nil
}

func cloneCheckout(ctx context.Context, repository, branch, destination string) error {
	parent := filepath.Dir(destination)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	temp, err := os.MkdirTemp(parent, "."+filepath.Base(destination)+".clone-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	if _, err := runGit(ctx, "", "clone", "--branch", branch, "--single-branch", gitRemoteURL(repository), temp); err != nil {
		return err
	}
	if err := os.Rename(temp, destination); err != nil {
		return err
	}
	return nil
}

func replaceCheckout(ctx context.Context, repository, branch, destination string) error {
	parent := filepath.Dir(destination)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	temp, err := os.MkdirTemp(parent, "."+filepath.Base(destination)+".clone-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	if _, err := runGit(ctx, "", "clone", "--branch", branch, "--single-branch", gitRemoteURL(repository), temp); err != nil {
		return err
	}
	backup := destination + ".old"
	_ = os.RemoveAll(backup)
	if err := os.Rename(destination, backup); err != nil {
		return err
	}
	if err := os.Rename(temp, destination); err != nil {
		_ = os.Rename(backup, destination)
		return err
	}
	_ = os.RemoveAll(backup)
	return nil
}

func existingCheckout(ctx context.Context, destination string) (string, string, error) {
	if _, err := runGit(ctx, destination, "rev-parse", "--is-inside-work-tree"); err != nil {
		return "", "", fmt.Errorf("remote path %s is not a git repository", destination)
	}
	url, err := runGit(ctx, destination, "config", "--get", "remote.origin.url")
	if err != nil {
		return "", "", err
	}
	branch, err := runGit(ctx, destination, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", "", err
	}
	return strings.TrimSpace(url), strings.TrimSpace(branch), nil
}

func prepareRemoteCheckout(ctx context.Context, device httpapi.Device, record registration.Record) (string, error) {
	repository := strings.TrimSpace(record.Repository)
	branch := strings.TrimSpace(record.Branch)
	if repository == "" {
		return "", fmt.Errorf("repository is missing")
	}
	if branch == "" {
		return "", fmt.Errorf("branch is missing")
	}
	destination, err := remoteCheckoutPath(device)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(destination); os.IsNotExist(err) {
		if err := cloneCheckout(ctx, repository, branch, destination); err != nil {
			return "", err
		}
		return destination, nil
	} else if err != nil {
		return "", err
	}
	currentURL, currentBranch, err := existingCheckout(ctx, destination)
	if err != nil {
		return "", err
	}
	if !compareRepository(currentURL, repository) || currentBranch != branch {
		if err := replaceCheckout(ctx, repository, branch, destination); err != nil {
			return "", err
		}
		return destination, nil
	}
	if _, err := runGit(ctx, destination, "fetch", "origin", branch); err != nil {
		return "", err
	}
	if _, err := runGit(ctx, destination, "clean", "-fd"); err != nil {
		return "", err
	}
	if _, err := runGit(ctx, destination, "reset", "--hard", "FETCH_HEAD"); err != nil {
		return "", err
	}
	return destination, nil
}
