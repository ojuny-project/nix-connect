package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/ojuny-project/nix-connect/internal/remote"
)

func resolveSunshineOutput(ctx context.Context, requested, chooser, drmRoot string) (string, error) {
	outputs := remote.DisplayOutputs(drmRoot)
	if requested != "" {
		if len(outputs) > 0 {
			for _, output := range outputs {
				if output == requested {
					return requested, nil
				}
			}
			return "", fmt.Errorf("sunshine: output %q is not available; available outputs: %s", requested, strings.Join(outputs, ", "))
		}
		return requested, nil
	}
	switch len(outputs) {
	case 0:
		return "", nil
	case 1:
		return outputs[0], nil
	}
	if chooser == "" {
		return "", fmt.Errorf("sunshine: multiple outputs are connected (%s) and no output chooser is configured", strings.Join(outputs, ", "))
	}
	return chooseSunshineOutput(ctx, chooser)
}

func chooseSunshineOutput(ctx context.Context, chooser string) (string, error) {
	command := exec.CommandContext(ctx, chooser, "--outputs", "--format", "json")
	command.Env = os.Environ()
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return "", errors.New("sunshine: output selection cancelled")
		}
		message := strings.TrimSpace(stderr.String())
		if message != "" {
			return "", fmt.Errorf("sunshine: output chooser: %w: %s", err, message)
		}
		return "", fmt.Errorf("sunshine: output chooser: %w", err)
	}
	return parseChooserOutput(stdout.Bytes())
}

func parseChooserOutput(data []byte) (string, error) {
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var pick struct {
			Name string `json:"name"`
			Type string `json:"type"`
		}
		if err := json.Unmarshal([]byte(line), &pick); err != nil {
			return "", fmt.Errorf("sunshine: invalid output chooser output: %w", err)
		}
		if pick.Type == "screen" && pick.Name != "" {
			return pick.Name, nil
		}
	}
	return "", errors.New("sunshine: no output was selected")
}
