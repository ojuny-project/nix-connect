package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"
)

const clipboardTimeout = 3 * time.Second

func readClipboard(env []string) (string, error) {
	if path, err := exec.LookPath("wl-paste"); err == nil && hasWayland(env) {
		return runClipboardCommand(env, nil, path, "--no-newline")
	}
	if path, err := exec.LookPath("xclip"); err == nil && hasDisplay(env) {
		return runClipboardCommand(env, nil, path, "-selection", "clipboard", "-o")
	}
	if path, err := exec.LookPath("xsel"); err == nil && hasDisplay(env) {
		return runClipboardCommand(env, nil, path, "--clipboard", "--output")
	}
	return "", errors.New("no clipboard tool is available")
}

func writeClipboard(env []string, text string) error {
	if path, err := exec.LookPath("wl-copy"); err == nil && hasWayland(env) {
		_, err := runClipboardCommand(env, strings.NewReader(text), path)
		return err
	}
	if path, err := exec.LookPath("xclip"); err == nil && hasDisplay(env) {
		_, err := runClipboardCommand(env, strings.NewReader(text), path, "-selection", "clipboard", "-i")
		return err
	}
	if path, err := exec.LookPath("xsel"); err == nil && hasDisplay(env) {
		_, err := runClipboardCommand(env, strings.NewReader(text), path, "--clipboard", "--input")
		return err
	}
	return errors.New("no clipboard tool is available")
}

func runClipboardCommand(env []string, stdin *strings.Reader, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), clipboardTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, name, args...)
	if len(env) > 0 {
		command.Env = env
	}
	if stdin != nil {
		command.Stdin = stdin
	}
	output, err := command.Output()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return strings.TrimRight(string(output), "\r\n"), nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(output), "\r\n"), nil
}

func hasWayland(env []string) bool {
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		return true
	}
	for _, entry := range env {
		if strings.HasPrefix(entry, "WAYLAND_DISPLAY=") && len(entry) > len("WAYLAND_DISPLAY=") {
			return true
		}
	}
	return false
}

func hasDisplay(env []string) bool {
	if os.Getenv("DISPLAY") != "" {
		return true
	}
	for _, entry := range env {
		if strings.HasPrefix(entry, "DISPLAY=") && len(entry) > len("DISPLAY=") {
			return true
		}
	}
	return false
}
