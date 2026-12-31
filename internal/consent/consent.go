package consent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

var accountPattern = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$`)

type Result struct {
	Output   string
	ExitCode int
}

type Runner interface {
	Run(ctx context.Context, name string, args []string, stdin io.Reader) (Result, error)
}

type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, name string, args []string, stdin io.Reader) (Result, error) {
	command := exec.CommandContext(ctx, name, args...)
	if stdin != nil {
		command.Stdin = stdin
	}
	output, err := command.CombinedOutput()
	if err == nil {
		return Result{Output: string(output), ExitCode: 0}, nil
	}
	var exitError *exec.ExitError
	if errors.As(err, &exitError) {
		return Result{Output: string(output), ExitCode: exitError.ExitCode()}, nil
	}
	return Result{Output: string(output), ExitCode: -1}, err
}

type Gate struct {
	Service string
	Runner  Runner
	// Sudo is the sudo binary used for the NOPASSWD check. Empty resolves the
	// NixOS setuid wrapper and falls back to sudo on PATH.
	Sudo string
}

func New(service string) *Gate {
	return &Gate{Service: service, Runner: ExecRunner{}}
}

// sudoPath must resolve to a setuid sudo. The store copy in the daemon's PATH is
// not setuid, so a plain "sudo" lookup always fails on NixOS.
func (g *Gate) sudoPath() string {
	if g.Sudo != "" {
		return g.Sudo
	}
	const wrapper = "/run/wrappers/bin/sudo"
	if info, err := os.Stat(wrapper); err == nil && !info.IsDir() {
		return wrapper
	}
	return "sudo"
}

func (g *Gate) Authorize(ctx context.Context, account, password string) (bool, error) {
	if !accountPattern.MatchString(account) {
		return false, nil
	}
	if g.passwordlessSudo(ctx, account) {
		return true, nil
	}
	if password == "" {
		return false, nil
	}
	if !g.inWheel(ctx, account) {
		return false, nil
	}
	return g.pamAuthenticate(ctx, account, password)
}

func (g *Gate) passwordlessSudo(ctx context.Context, account string) bool {
	result, err := g.run(ctx, "runuser", []string{"-u", account, "--", g.sudoPath(), "-n", "true"}, nil)
	return err == nil && result.ExitCode == 0
}

func (g *Gate) inWheel(ctx context.Context, account string) bool {
	result, err := g.run(ctx, "id", []string{"-nG", account}, nil)
	if err != nil || result.ExitCode != 0 {
		return false
	}
	for _, group := range strings.Fields(result.Output) {
		if group == "wheel" {
			return true
		}
	}
	return false
}

// AuthorizePolkit asks the system polkit service to authorize the given action
// for the calling process. The daemon runs as root and cannot prompt itself, so
// the check is bound to the client process that made the local request.
func (g *Gate) AuthorizePolkit(ctx context.Context, action string, pid int) error {
	if pid <= 0 {
		return errors.New("consent: a caller process is required for polkit")
	}
	result, err := g.run(ctx, "pkcheck", []string{"--action-id", action, "--process", strconv.Itoa(pid)}, nil)
	if err != nil {
		return err
	}
	if result.ExitCode != 0 {
		message := strings.TrimSpace(result.Output)
		if message == "" {
			message = fmt.Sprintf("exit code %d", result.ExitCode)
		}
		return fmt.Errorf("consent: polkit denied %s: %s", action, message)
	}
	return nil
}

// PAMAuthenticate checks only the local PAM password, without sudo shortcuts.
func (g *Gate) PAMAuthenticate(ctx context.Context, account, password string) (bool, error) {
	if !accountPattern.MatchString(account) || password == "" {
		return false, nil
	}
	return g.pamAuthenticate(ctx, account, password)
}

func (g *Gate) pamAuthenticate(ctx context.Context, account, password string) (bool, error) {
	service := g.Service
	if service == "" {
		service = "nixconnect"
	}
	result, err := g.run(ctx, "pamtester", []string{service, account, "authenticate"}, strings.NewReader(password+"\n"))
	if err != nil {
		return false, err
	}
	return result.ExitCode == 0, nil
}

func (g *Gate) run(ctx context.Context, name string, args []string, stdin io.Reader) (Result, error) {
	runner := g.Runner
	if runner == nil {
		runner = ExecRunner{}
	}
	return runner.Run(ctx, name, args, stdin)
}
