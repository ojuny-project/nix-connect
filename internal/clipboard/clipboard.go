package clipboard

import (
	"errors"
	"os"
	"os/exec"
	"strings"
)

// Read returns the local clipboard text using the first available Wayland or
// X11 tool for the current session.
func Read() (string, error) {
	for _, candidate := range [][]string{
		{"wl-paste", "--no-newline"},
		{"xclip", "-selection", "clipboard", "-o"},
		{"xsel", "--clipboard", "--output"},
	} {
		if candidate[0] == "wl-paste" && os.Getenv("WAYLAND_DISPLAY") == "" {
			continue
		}
		if (candidate[0] == "xclip" || candidate[0] == "xsel") && os.Getenv("DISPLAY") == "" {
			continue
		}
		command := exec.Command(candidate[0], candidate[1:]...)
		output, err := command.Output()
		if err == nil {
			return strings.TrimRight(string(output), "\r\n"), nil
		}
	}
	return "", errors.New("no clipboard tool is available")
}

// Write sets the local clipboard text using the first available Wayland or
// X11 tool for the current session.
func Write(text string) error {
	for _, candidate := range [][]string{
		{"wl-copy"},
		{"xclip", "-selection", "clipboard", "-i"},
		{"xsel", "--clipboard", "--input"},
	} {
		if candidate[0] == "wl-copy" && os.Getenv("WAYLAND_DISPLAY") == "" {
			continue
		}
		if (candidate[0] == "xclip" || candidate[0] == "xsel") && os.Getenv("DISPLAY") == "" {
			continue
		}
		command := exec.Command(candidate[0], candidate[1:]...)
		command.Stdin = strings.NewReader(text)
		if command.Run() == nil {
			return nil
		}
	}
	return errors.New("no clipboard tool is available")
}
