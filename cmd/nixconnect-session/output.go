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

var errOutputCancelled = errors.New("sunshine: output selection cancelled")

func resolveSunshineOutput(ctx context.Context, requested, chooser, fontconfigLib, focusCommand, drmRoot string) (string, error) {
	outputs := remote.DisplayOutputs(drmRoot)
	if requested != "" {
		if len(outputs) > 0 {
			if containsOutput(outputs, requested) {
				return requested, nil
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
		if focused := focusedOutput(ctx, focusCommand); containsOutput(outputs, focused) {
			return focused, nil
		}
		return "", fmt.Errorf("sunshine: multiple outputs are connected (%s) and no output chooser is configured", strings.Join(outputs, ", "))
	}
	selected, err := chooseSunshineOutput(ctx, chooser, fontconfigLib)
	if err == nil {
		return selected, nil
	}
	if errors.Is(err, errOutputCancelled) || ctx.Err() != nil {
		return "", err
	}
	if focused := focusedOutput(ctx, focusCommand); containsOutput(outputs, focused) {
		return focused, nil
	}
	return "", err
}

func containsOutput(outputs []string, wanted string) bool {
	if wanted == "" {
		return false
	}
	for _, output := range outputs {
		if output == wanted {
			return true
		}
	}
	return false
}

func focusedOutput(ctx context.Context, focusCommand string) string {
	if focusCommand == "" {
		return ""
	}
	command := exec.CommandContext(ctx, focusCommand, "get", "cursorpos")
	output, err := command.Output()
	if err != nil {
		return ""
	}
	var result struct {
		Monitor string `json:"monitor"`
	}
	if json.Unmarshal(output, &result) != nil {
		return ""
	}
	return strings.TrimSpace(result.Monitor)
}

func chooseSunshineOutput(ctx context.Context, chooser, fontconfigLib string) (string, error) {
	command := exec.CommandContext(ctx, chooser, "--outputs", "--format", "json")
	environment := os.Environ()
	if fontconfigLib != "" {
		libraryPath := fontconfigLib
		if existing := os.Getenv("LD_LIBRARY_PATH"); existing != "" {
			libraryPath += ":" + existing
		}
		environment = append(environment, "LD_LIBRARY_PATH="+libraryPath)
	}
	command.Env = environment
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return "", errOutputCancelled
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
