package deploy

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

type Runner interface {
	Run(ctx context.Context, dir string, env []string, name string, args ...string) (string, error)
}

// InputRunner is implemented by runners that can feed stdin. Secrets travel
// this way so they never appear in argv or in a temporary file.
type InputRunner interface {
	RunInput(ctx context.Context, dir string, env []string, stdin io.Reader, name string, args ...string) (string, error)
}

// RunInput feeds stdin to a runner that supports it. A runner without stdin
// support fails instead of falling back to a secret in argv.
func RunInput(ctx context.Context, runner Runner, stdin io.Reader, name string, args ...string) (string, error) {
	input, ok := runner.(InputRunner)
	if !ok {
		return "", errors.New("deploy: the runner cannot pass a secret on stdin")
	}
	return input.RunInput(ctx, "", nil, stdin, name, args...)
}

// StreamRunner is implemented by runners that report output while the command
// runs, so a long build can reach the job log instead of only the final error.
type StreamRunner interface {
	RunStream(ctx context.Context, dir string, env []string, onLine func(string), name string, args ...string) (string, error)
}

// SignaledError marks a command that was killed by a signal rather than
// exiting with a status. The installer escalates only on this case.
type SignaledError struct {
	Signal syscall.Signal
	Err    error
}

func (e *SignaledError) Error() string { return e.Err.Error() }

func (e *SignaledError) Unwrap() error { return e.Err }

// SignalOf reports the signal that killed the command, when there was one.
func SignalOf(err error) (syscall.Signal, bool) {
	var signaled *SignaledError
	if errors.As(err, &signaled) {
		return signaled.Signal, true
	}
	return 0, false
}

func classify(err error) error {
	if err == nil {
		return nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return &SignaledError{Signal: status.Signal(), Err: err}
		}
	}
	return err
}

type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, dir string, env []string, name string, args ...string) (string, error) {
	return ExecRunner{}.RunInput(ctx, dir, env, nil, name, args...)
}

func (ExecRunner) RunInput(ctx context.Context, dir string, env []string, stdin io.Reader, name string, args ...string) (string, error) {
	command := exec.CommandContext(ctx, name, args...)
	command.Dir = dir
	if len(env) > 0 {
		command.Env = append(os.Environ(), env...)
	}
	if stdin != nil {
		command.Stdin = stdin
	}
	output, err := command.CombinedOutput()
	return strings.TrimSpace(string(output)), classify(err)
}

func (ExecRunner) RunStream(ctx context.Context, dir string, env []string, onLine func(string), name string, args ...string) (string, error) {
	command := exec.CommandContext(ctx, name, args...)
	command.Dir = dir
	if len(env) > 0 {
		command.Env = append(os.Environ(), env...)
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return "", err
	}
	command.Stdout = writer
	command.Stderr = writer
	if err := command.Start(); err != nil {
		writer.Close()
		reader.Close()
		return "", err
	}
	writer.Close()

	var output strings.Builder
	lines := bufio.NewReader(reader)
	for {
		line, readErr := lines.ReadString('\n')
		text := strings.TrimRight(line, "\r\n")
		if text != "" {
			output.WriteString(text)
			output.WriteString("\n")
			if onLine != nil {
				onLine(text)
			}
		}
		if readErr != nil {
			break
		}
	}
	reader.Close()
	return strings.TrimSpace(output.String()), classify(command.Wait())
}
