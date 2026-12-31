package service

import (
	"context"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
)

func canonicalRepository(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if path, ok := localRepositoryPath(value); ok {
		return "path:" + filepath.Clean(path)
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

func sameRepository(left, right string) bool {
	left = canonicalRepository(left)
	right = canonicalRepository(right)
	return left != "" && left == right
}

func (s *Service) localUpdateSource(ctx context.Context, jobID, repository, branch string) (string, error) {
	record := s.Store.Registration
	path := s.localFlakePath(record)
	if path == "" {
		return "", nil
	}
	if err := s.repairGitOwnership(path); err != nil {
		return "", fmt.Errorf("service: fix local flake ownership: %w", err)
	}
	info, err := s.readLocalFlake(ctx, path)
	if err != nil {
		return "", nil
	}
	if !info.upstreamConfigured || info.upstreamRemote == "" || info.upstreamBranch == "" {
		return "", nil
	}
	if branch != info.upstreamBranch || !sameRepository(repository, info.upstreamURL) {
		return "", nil
	}
	if _, err := s.JobManager.SetPhase(jobID, "pulling local flake"); err != nil {
		return "", err
	}
	if _, err := s.runStatusGit(ctx, path, "pull", "--ff-only", "--no-rebase", info.upstreamRemote, info.upstreamBranch); err != nil {
		return "", fmt.Errorf("service: pull local flake: %w", err)
	}
	s.JobManager.AppendLog(jobID, "pulled "+info.upstreamRemote+"/"+info.upstreamBranch+" in "+path)
	s.JobManager.AppendLog(jobID, "using local flake "+path)
	return path, nil
}
