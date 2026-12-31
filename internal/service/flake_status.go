package service

import (
	"context"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/registration"
)

type localFlakeInfo struct {
	head               string
	branch             string
	upstreamRemote     string
	upstreamURL        string
	upstreamBranch     string
	upstreamConfigured bool
	unpushed           int
}

func (s *Service) flakeStatus(ctx context.Context, record registration.Record) httpapi.FlakeStatus {
	status := httpapi.FlakeStatus{
		RegisteredURL:    record.Repository,
		RegisteredBranch: record.Branch,
	}
	if !record.Registered() {
		status.Comparison = httpapi.FlakeNotRegistered
		return status
	}
	path := s.localFlakePath(record)
	status.LocalPath = path
	if path == "" {
		status.Comparison = httpapi.FlakeUnavailable
		status.Error = "local flake path is unknown"
		return status
	}
	info, err := s.readLocalFlake(ctx, path)
	if err != nil {
		status.Comparison = httpapi.FlakeUnavailable
		status.Error = err.Error()
		return status
	}
	status.LocalBranch = info.branch
	status.UpstreamURL = info.upstreamURL
	status.UpstreamBranch = info.upstreamBranch
	status.CanPush = info.upstreamConfigured
	status.Unpushed = info.unpushed
	status.LocalRevision = info.head
	if strings.TrimSpace(record.Branch) == "" {
		status.Comparison = httpapi.FlakeUnavailable
		status.Error = "the registered branch is missing"
		return status
	}
	repository := flakeGitURL(record.Repository)
	if repository == "" {
		status.Comparison = httpapi.FlakeUnavailable
		status.Error = "the registered repository is missing"
		return status
	}
	ahead, behind, comparison, registeredRevision, err := s.compareLocalFlake(ctx, path, info.head, repository, record.Branch)
	status.RegisteredRevision = registeredRevision
	if err != nil {
		status.Comparison = httpapi.FlakeUnavailable
		status.Error = err.Error()
		return status
	}
	status.Ahead = ahead
	status.Behind = behind
	status.Comparison = comparison
	return status
}

func (s *Service) localFlakePath(record registration.Record) string {
	if path := strings.TrimSpace(record.LocalPath); path != "" {
		return path
	}
	if path, ok := localRepositoryPath(record.Repository); ok {
		return path
	}
	account := strings.TrimSpace(record.Account)
	if account == "" {
		account = strings.TrimSpace(record.SSHUser)
	}
	if account == "" && s.Store != nil {
		account = strings.TrimSpace(s.Store.Config.Account)
	}
	if account == "" {
		return ""
	}
	home := ""
	if entry, err := user.Lookup(account); err == nil && entry.HomeDir != "" {
		home = entry.HomeDir
	}
	if home == "" {
		home = filepath.Join("/home", account)
	}
	return filepath.Join(home, "repos", "nix-flake")
}

func flakeGitURL(repository string) string {
	value := strings.TrimSpace(repository)
	if path, ok := localRepositoryPath(value); ok {
		return path
	}
	return value
}

func (s *Service) readLocalFlake(ctx context.Context, path string) (localFlakeInfo, error) {
	var info localFlakeInfo
	inside, err := s.runStatusGit(ctx, path, "rev-parse", "--is-inside-work-tree")
	if err != nil || strings.TrimSpace(inside) != "true" {
		return info, fmt.Errorf("local flake %s is not a git repository", path)
	}
	head, err := s.runStatusGit(ctx, path, "rev-parse", "HEAD")
	if err != nil {
		return info, fmt.Errorf("local flake %s has no commits", path)
	}
	info.head = strings.TrimSpace(head)
	if branch, err := s.runStatusGit(ctx, path, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		info.branch = strings.TrimSpace(branch)
		if info.branch == "HEAD" {
			info.branch = ""
		}
	}
	if ref, err := s.runStatusGit(ctx, path, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{upstream}"); err == nil {
		ref = strings.TrimSpace(ref)
		if remote, branch, ok := strings.Cut(ref, "/"); ok && remote != "" {
			if url, err := s.runStatusGit(ctx, path, "remote", "get-url", remote); err == nil {
				info.upstreamRemote = remote
				info.upstreamURL = strings.TrimSpace(url)
				info.upstreamBranch = branch
				info.upstreamConfigured = true
			}
		}
	}
	if info.upstreamConfigured {
		if output, err := s.runStatusGit(ctx, path, "rev-list", "--count", "@{upstream}..HEAD"); err == nil {
			info.unpushed, _ = strconv.Atoi(strings.TrimSpace(output))
		}
	}
	if info.upstreamURL == "" {
		if url, err := s.runStatusGit(ctx, path, "remote", "get-url", "origin"); err == nil {
			info.upstreamURL = strings.TrimSpace(url)
		}
	}
	if info.upstreamBranch == "" {
		info.upstreamBranch = info.branch
	}
	return info, nil
}

func (s *Service) compareLocalFlake(ctx context.Context, localPath, localHead, repository, branch string) (int, int, string, string, error) {
	output, err := s.runStatusGit(ctx, "", "ls-remote", "--heads", "--", repository)
	if err != nil {
		return 0, 0, "", "", fmt.Errorf("inspect registered flake: %w", err)
	}
	registeredRevision := ""
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		if fields[1] == "refs/heads/"+branch {
			registeredRevision = fields[0]
			break
		}
	}
	if registeredRevision == "" {
		return 0, 0, "", "", fmt.Errorf("registered branch %s was not found in %s", branch, repository)
	}
	if registeredRevision == localHead {
		return 0, 0, httpapi.FlakeRelated, registeredRevision, nil
	}
	directory, err := os.MkdirTemp("", "nix-connect-flake-status-*")
	if err != nil {
		return 0, 0, "", "", err
	}
	defer os.RemoveAll(directory)
	if _, err := s.runStatusGit(ctx, directory, "init", "--bare", "--quiet"); err != nil {
		return 0, 0, "", "", fmt.Errorf("prepare comparison: %w", err)
	}
	if _, err := s.runStatusGit(ctx, directory, "fetch", "--no-tags", "--quiet", localPath, "HEAD:refs/heads/local"); err != nil {
		return 0, 0, "", "", fmt.Errorf("read local flake history: %w", err)
	}
	if _, err := s.runStatusGit(ctx, directory, "fetch", "--no-tags", "--quiet", repository, "refs/heads/"+branch+":refs/heads/registered"); err != nil {
		return 0, 0, "", "", fmt.Errorf("read registered flake history: %w", err)
	}
	if _, err := s.runStatusGit(ctx, directory, "merge-base", "refs/heads/local", "refs/heads/registered"); err != nil {
		return 0, 0, httpapi.FlakeNonRelated, registeredRevision, nil
	}
	counts, err := s.runStatusGit(ctx, directory, "rev-list", "--left-right", "--count", "refs/heads/local...refs/heads/registered")
	if err != nil {
		return 0, 0, "", "", fmt.Errorf("compare flake history: %w", err)
	}
	fields := strings.Fields(counts)
	if len(fields) != 2 {
		return 0, 0, "", "", fmt.Errorf("unexpected git revision count %q", counts)
	}
	ahead, err := strconv.Atoi(fields[0])
	if err != nil {
		return 0, 0, "", "", fmt.Errorf("unexpected git revision count %q", counts)
	}
	behind, err := strconv.Atoi(fields[1])
	if err != nil {
		return 0, 0, "", "", fmt.Errorf("unexpected git revision count %q", counts)
	}
	return ahead, behind, httpapi.FlakeRelated, registeredRevision, nil
}

func (s *Service) runStatusGit(ctx context.Context, directory string, args ...string) (string, error) {
	command := append([]string{"-c", "safe.directory=*"}, args...)
	output, err := s.gitRunner(directory).Run(ctx, directory, nil, "git", command...)
	if err == nil {
		return output, nil
	}
	message := strings.TrimSpace(output)
	if message == "" {
		return output, fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return output, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, message)
}
