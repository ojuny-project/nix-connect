package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ojuny-project/nix-connect/internal/remote"
)

func runMoonlight(args []string) error {
	set := flagSet("moonlight")
	socketPath := set.String("socket", "", "session control socket")
	host := set.String("host", "", "Sunshine server address")
	port := set.Int("port", remote.BasePort, "Sunshine base port")
	app := set.String("app", remote.DefaultApp, "Moonlight app name")
	moonlightBin := set.String("moonlight-bin", "moonlight", "Moonlight binary")
	xdotool := set.String("xdotool", "xdotool", "path to xdotool for window focus")
	xprop := set.String("xprop", "xprop", "path to xprop for gamescope focus properties")
	pinTimeout := set.Int("pin-timeout", 30, "time to wait for a pairing pin")
	hostTimeout := set.Int("host-timeout", 180, "seconds to wait for Sunshine to start")
	if err := set.Parse(args); err != nil {
		return err
	}
	if *host == "" {
		return errors.New("moonlight: --host is required")
	}
	var (
		pinMutex    sync.Mutex
		pinValue    string
		pinReady    = make(chan struct{})
		pinOnce     sync.Once
		streaming   bool
		statusMutex sync.Mutex
	)
	server, err := startSocket(*socketPath, func(request remote.SocketRequest) remote.SocketResponse {
		switch request.Op {
		case remote.ClipboardOpPin:
			if err := remote.ValidatePin(request.Pin); err != nil {
				return remote.SocketResponse{Error: err.Error()}
			}
			pinMutex.Lock()
			pinValue = request.Pin
			pinMutex.Unlock()
			pinOnce.Do(func() { close(pinReady) })
			return remote.SocketResponse{}
		case remote.ClipboardOpStatus:
			statusMutex.Lock()
			connected := streaming
			statusMutex.Unlock()
			return remote.SocketResponse{Connected: connected}
		default:
			return remote.SocketResponse{Error: "unknown operation"}
		}
	})
	if err != nil {
		return err
	}
	defer server.Close()
	done, stopSignals := contextWithSignals()
	defer stopSignals()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-done
		cancel()
	}()

	paired := moonlightPaired(ctx, *moonlightBin, *host)
	pin := ""
	if !paired {
		select {
		case <-pinReady:
		case <-time.After(time.Duration(*pinTimeout) * time.Second):
			return errors.New("moonlight: timed out waiting for a pairing pin")
		case <-ctx.Done():
			return nil
		}
		pinMutex.Lock()
		pin = pinValue
		pinMutex.Unlock()
	}
	if err := waitForSunshine(ctx, *host, *port, time.Duration(*hostTimeout)*time.Second); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	if !paired {
		if err := moonlightPair(ctx, *moonlightBin, *host, pin); err != nil {
			return err
		}
	}

	restoreSettings := prepareMoonlightConfig()
	defer restoreSettings()

	command := exec.CommandContext(ctx, *moonlightBin, "stream", *host, *app, "--display-mode", "fullscreen")
	command.Env = os.Environ()
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	if err := command.Start(); err != nil {
		return err
	}
	statusMutex.Lock()
	streaming = true
	statusMutex.Unlock()
	stopFocus := focusMoonlightWindow(ctx, *xdotool, *xprop)
	err = command.Wait()
	stopFocus()
	statusMutex.Lock()
	streaming = false
	statusMutex.Unlock()
	if ctx.Err() != nil {
		return nil
	}
	return err
}

func moonlightPaired(ctx context.Context, binary, host string) bool {
	checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return exec.CommandContext(checkCtx, binary, "list", host).Run() == nil
}

func waitForSunshine(ctx context.Context, host string, port int, timeout time.Duration) error {
	address := net.JoinHostPort(host, strconv.Itoa(port))
	deadline := time.Now().Add(timeout)
	for {
		connection, err := net.DialTimeout("tcp", address, time.Second)
		if err == nil {
			connection.Close()
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("moonlight: Sunshine did not start on %s", address)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func moonlightPair(ctx context.Context, binary, host, pin string) error {
	pairCtx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	command := exec.CommandContext(pairCtx, binary, "pair", host, "--pin", pin)
	command.Env = os.Environ()
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	if err := command.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	finishPair := func() error {
		_ = command.Process.Signal(syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			_ = command.Process.Kill()
			<-done
		}
		if !moonlightPaired(ctx, binary, host) {
			return errors.New("moonlight: pairing did not persist")
		}
		time.Sleep(300 * time.Millisecond)
		return nil
	}
	for {
		select {
		case <-ctx.Done():
			_ = command.Process.Kill()
			return nil
		case <-pairCtx.Done():
			_ = command.Process.Kill()
			if moonlightPaired(ctx, binary, host) {
				return nil
			}
			return errors.New("moonlight: pairing timed out")
		case err := <-done:
			if moonlightPaired(ctx, binary, host) {
				return nil
			}
			if err != nil {
				return err
			}
			return errors.New("moonlight: pairing did not complete")
		case <-ticker.C:
			if moonlightPaired(ctx, binary, host) {
				return finishPair()
			}
		}
	}
}

const steamGameAppID = "1313033548"

type moonlightFocus struct {
	xdotool     string
	xprop       string
	window      string
	windowXID   string
	steam       bool
	previous    string
	hadPrevious bool
}

func focusMoonlightWindow(ctx context.Context, xdotool, xprop string) func() {
	xdotool = commandPath(xdotool)
	xprop = commandPath(xprop)
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		if xdotool == "" && xprop == "" {
			return
		}
		window := waitForMoonlightWindow(ctx, stop, xdotool)
		if window == "" {
			return
		}
		focus := newMoonlightFocus(ctx, xdotool, xprop, window)
		focus.apply(ctx)
		defer func() {
			restoreCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			focus.restore(restoreCtx)
		}()
		settle := time.NewTicker(500 * time.Millisecond)
		defer settle.Stop()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			select {
			case <-stop:
				return
			case <-ctx.Done():
				return
			case <-settle.C:
				focus.apply(ctx)
			}
		}
		select {
		case <-stop:
		case <-ctx.Done():
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(stop)
			<-done
		})
	}
}

func commandPath(value string) string {
	if value == "" {
		return ""
	}
	path, err := exec.LookPath(value)
	if err != nil {
		return ""
	}
	return path
}

func waitForMoonlightWindow(ctx context.Context, stop <-chan struct{}, xdotool string) string {
	if xdotool == "" {
		return ""
	}
	deadline := time.Now().Add(20 * time.Second)
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		if window := findMoonlightWindow(ctx, xdotool); window != "" {
			return window
		}
		if time.Now().After(deadline) {
			return ""
		}
		select {
		case <-ctx.Done():
			return ""
		case <-stop:
			return ""
		case <-ticker.C:
		}
	}
}

func findMoonlightWindow(ctx context.Context, xdotool string) string {
	for _, matcher := range [][]string{
		{"search", "--onlyvisible", "--class", "moonlight"},
		{"search", "--onlyvisible", "--class", "Moonlight"},
		{"search", "--onlyvisible", "--name", "Moonlight"},
	} {
		searchCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		output, err := exec.CommandContext(searchCtx, xdotool, matcher...).Output()
		cancel()
		if err != nil {
			continue
		}
		if window, ok := windowIDFromXdotool(string(output)); ok {
			return window
		}
	}
	return ""
}

func windowIDFromXdotool(output string) (string, bool) {
	for _, line := range strings.Split(output, "\n") {
		token := strings.TrimSpace(line)
		if token == "" {
			continue
		}
		if _, err := strconv.ParseUint(token, 10, 64); err == nil {
			return token, true
		}
	}
	return "", false
}

func newMoonlightFocus(ctx context.Context, xdotool, xprop, window string) *moonlightFocus {
	focus := &moonlightFocus{xdotool: xdotool, xprop: xprop, window: window}
	if id, err := strconv.ParseUint(window, 10, 64); err == nil {
		focus.windowXID = fmt.Sprintf("0x%x", id)
	} else {
		focus.windowXID = window
	}
	if xprop != "" && gamescopeSteamMode(ctx, xprop) {
		focus.steam = true
		if previous, ok := readXpropValue(ctx, xprop, "-root", "GAMESCOPECTRL_BASELAYER_WINDOW"); ok {
			focus.previous = previous
			focus.hadPrevious = true
		}
	}
	return focus
}

func gamescopeSteamMode(ctx context.Context, xprop string) bool {
	raw, err := exec.CommandContext(ctx, xprop, "-root", "GAMESCOPECTRL_BASELAYER_APPID").Output()
	if err != nil {
		return false
	}
	text := string(raw)
	return strings.Contains(text, "GAMESCOPECTRL_BASELAYER_APPID") &&
		!strings.Contains(text, "not found") &&
		!strings.Contains(text, "no such atom")
}

func (f *moonlightFocus) apply(ctx context.Context) {
	if f == nil {
		return
	}
	if f.steam && f.xprop != "" {
		_ = setXpropCardinal(ctx, f.xprop, f.windowXID, "STEAM_GAME", steamGameAppID)
		_ = setXpropCardinal(ctx, f.xprop, "root", "GAMESCOPECTRL_BASELAYER_WINDOW", f.window)
		return
	}
	if f.xdotool != "" {
		_ = exec.CommandContext(ctx, f.xdotool, "windowactivate", "--sync", f.window).Run()
		_ = exec.CommandContext(ctx, f.xdotool, "windowraise", f.window).Run()
	}
}

func (f *moonlightFocus) restore(ctx context.Context) {
	if f == nil || !f.steam || f.xprop == "" {
		return
	}
	current, ok := readXpropValue(ctx, f.xprop, "-root", "GAMESCOPECTRL_BASELAYER_WINDOW")
	if !ok || current != f.window {
		return
	}
	if f.hadPrevious {
		_ = setXpropCardinal(ctx, f.xprop, "root", "GAMESCOPECTRL_BASELAYER_WINDOW", f.previous)
		return
	}
	_ = exec.CommandContext(ctx, f.xprop, "-root", "-remove", "GAMESCOPECTRL_BASELAYER_WINDOW").Run()
}

func readXpropValue(ctx context.Context, xprop string, args ...string) (string, bool) {
	output, err := exec.CommandContext(ctx, xprop, args...).Output()
	if err != nil {
		return "", false
	}
	return parseXpropValue(string(output))
}

func parseXpropValue(output string) (string, bool) {
	for _, line := range strings.Split(output, "\n") {
		if strings.Contains(line, "not found") || strings.Contains(line, "no such atom") {
			return "", false
		}
		_, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		if value != "" {
			return value, true
		}
	}
	return "", false
}

func setXpropCardinal(ctx context.Context, xprop, target, name, value string) error {
	args := []string{"-root"}
	if target != "root" {
		args = []string{"-id", target}
	}
	args = append(args, "-f", name, "32c", "-set", name, value)
	return exec.CommandContext(ctx, xprop, args...).Run()
}

func prepareMoonlightConfig() func() {
	path := moonlightConfigPath()
	if path == "" {
		return func() {}
	}
	original, err := os.ReadFile(path)
	existed := err == nil
	mode := os.FileMode(0o600)
	if existed {
		if info, statErr := os.Stat(path); statErr == nil {
			mode = info.Mode().Perm()
		}
	}
	lines := strings.Split(string(original), "\n")
	replaced := false
	for index, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "capturesyskeys=") {
			lines[index] = "capturesyskeys=2"
			replaced = true
		}
	}
	if !replaced {
		lines = append(lines, "capturesyskeys=2")
	}
	content := strings.Join(lines, "\n")
	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err == nil {
		_ = os.WriteFile(path, []byte(content), mode)
	}
	return func() {
		if existed {
			_ = os.WriteFile(path, original, mode)
			return
		}
		_ = os.Remove(path)
	}
}

func moonlightConfigPath() string {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "Moonlight Game Streaming Project", "Moonlight.conf")
}

var _ = flag.ErrHelp
