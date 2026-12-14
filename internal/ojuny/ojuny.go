package ojuny

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

type Runner interface {
	Run(ctx context.Context, dir string, env []string, name string, args ...string) (string, error)
}

type Preparer struct {
	Runner Runner
	Git    string
}

func (p *Preparer) Clone(ctx context.Context, url, branch, dir string) error {
	git := p.git()
	args := []string{"clone"}
	if branch != "" {
		args = append(args, "--branch", branch)
	}
	args = append(args, "--single-branch", url, dir)
	output, err := p.Runner.Run(ctx, "", nil, git, args...)
	if err != nil {
		return fmt.Errorf("ojuny: clone: %w: %s", err, output)
	}
	return nil
}

func (p *Preparer) BackupRef(ctx context.Context, dir, jobID string) (string, error) {
	git := p.git()
	head, err := p.Runner.Run(ctx, dir, nil, git, "rev-parse", "HEAD")
	if err != nil {
		return "", fmt.Errorf("ojuny: read HEAD: %w: %s", err, head)
	}
	ref := fmt.Sprintf("refs/nixconnect/backup/%s-%d", jobID, time.Now().Unix())
	if output, err := p.Runner.Run(ctx, dir, nil, git, "update-ref", ref, strings.TrimSpace(head)); err != nil {
		return "", fmt.Errorf("ojuny: backup ref: %w: %s", err, output)
	}
	return ref, nil
}

func (p *Preparer) Commit(ctx context.Context, dir, message string) error {
	git := p.git()
	for _, args := range [][]string{
		{"add", "-A"},
		{"commit", "-m", message},
	} {
		if output, err := p.Runner.Run(ctx, dir, nil, git, args...); err != nil {
			return fmt.Errorf("ojuny: %s: %w: %s", strings.Join(args, " "), err, output)
		}
	}
	return nil
}

func (p *Preparer) Push(ctx context.Context, dir, branch string) error {
	git := p.git()
	if output, err := p.Runner.Run(ctx, dir, nil, git, "push", "origin", branch); err != nil {
		return fmt.Errorf("ojuny: push: %w: %s", err, output)
	}
	return nil
}

func (p *Preparer) Publish(ctx context.Context, dir, remoteURL, branch string) error {
	git := p.git()
	status, err := p.Runner.Run(ctx, dir, nil, git, "status", "--porcelain")
	if err != nil {
		return fmt.Errorf("ojuny: status: %w: %s", err, status)
	}
	if strings.TrimSpace(status) != "" {
		if err := p.Commit(ctx, dir, "Prepare the target configuration"); err != nil {
			return err
		}
	}
	refs, err := p.Runner.Run(ctx, dir, nil, git, "ls-remote", remoteURL)
	if err != nil {
		return fmt.Errorf("ojuny: inspect remote: %w: %s", err, refs)
	}
	if strings.TrimSpace(refs) != "" {
		return errors.New("ojuny: the new remote is not empty")
	}
	if output, err := p.Runner.Run(ctx, dir, nil, git, "remote", "add", "nixconnect", remoteURL); err != nil {
		return fmt.Errorf("ojuny: add remote: %w: %s", err, output)
	}
	if output, err := p.Runner.Run(ctx, dir, nil, git, "push", "--set-upstream", "nixconnect", branch); err != nil {
		return fmt.Errorf("ojuny: publish: %w: %s", err, output)
	}
	head, err := p.Runner.Run(ctx, dir, nil, git, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	remoteHead, err := p.Runner.Run(ctx, dir, nil, git, "ls-remote", remoteURL, "refs/heads/"+branch)
	if err != nil {
		return err
	}
	if !strings.Contains(remoteHead, strings.TrimSpace(head)) {
		return errors.New("ojuny: remote head does not match the local commit")
	}
	return nil
}

func (p *Preparer) git() string {
	if p.Git == "" {
		return "git"
	}
	return p.Git
}
