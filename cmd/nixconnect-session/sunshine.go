package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ojuny-project/nix-connect/internal/remote"
)

type webCredentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type sunshineState struct {
	mutex       sync.Mutex
	connected   bool
	pin         string
	paired      bool
	lastApplied [32]byte
}

func runSunshine(args []string) error {
	set := flagSet("sunshine")
	socketPath := set.String("socket", "", "session control socket")
	peerAddress := set.String("peer", "", "receiver peer address")
	bindAddress := set.String("bind-address", "", "local bind address")
	capture := set.String("capture", "kms", "Sunshine capture backend")
	output := set.String("output", "", "Sunshine output name")
	chooser := set.String("chooser", "wlr-chooser", "output chooser for multi-output hosts")
	fontconfigLib := set.String("fontconfig-lib", "", "libfontconfig directory for the output chooser")
	focusCommand := set.String("focus-command", "", "compositor command that reports the focused output")
	idleSeconds := set.Int("idle-timeout", remote.DefaultIdle, "idle timeout in seconds")
	stateDir := set.String("state-dir", "", "persistent Sunshine state directory")
	sunshineBin := set.String("sunshine-bin", "nixconnect-sunshine", "Sunshine binary or capability wrapper")
	webPasswordFile := set.String("credentials", "", "web credentials file (optional)")
	if err := set.Parse(args); err != nil {
		return err
	}
	if *peerAddress == "" || *bindAddress == "" {
		return errors.New("sunshine: --peer and --bind-address are required")
	}
	if *stateDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		*stateDir = filepath.Join(home, ".local", "state", "nix-connect", "sunshine")
	}
	if err := os.MkdirAll(*stateDir, 0o700); err != nil {
		return err
	}
	if *webPasswordFile == "" {
		*webPasswordFile = filepath.Join(*stateDir, "web.json")
	}
	credentials, err := loadOrCreateCredentials(*webPasswordFile)
	if err != nil {
		return err
	}
	configDir, err := os.MkdirTemp("", "nixconnect-sunshine-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(configDir)
	state := &sunshineState{}
	clipboardEnv := sessionEnvironment()
	server, err := startSocket(*socketPath, func(request remote.SocketRequest) remote.SocketResponse {
		switch request.Op {
		case remote.ClipboardOpPin:
			if err := remote.ValidatePin(request.Pin); err != nil {
				return remote.SocketResponse{Error: err.Error()}
			}
			state.mutex.Lock()
			state.pin = request.Pin
			state.mutex.Unlock()
			return remote.SocketResponse{}
		case remote.ClipboardOpStatus:
			state.mutex.Lock()
			connected := state.connected
			state.mutex.Unlock()
			return remote.SocketResponse{Connected: connected}
		case remote.ClipboardOpGet:
			text, err := readClipboard(clipboardEnv)
			if err != nil {
				return remote.SocketResponse{Error: err.Error()}
			}
			if err := remote.ValidateClipboardText(text); err != nil {
				return remote.SocketResponse{}
			}
			return remote.SocketResponse{Text: text}
		case remote.ClipboardOpSet:
			if err := remote.ValidateClipboardText(request.Text); err != nil {
				return remote.SocketResponse{Error: err.Error()}
			}
			if err := writeClipboard(clipboardEnv, request.Text); err != nil {
				return remote.SocketResponse{Error: err.Error()}
			}
			state.mutex.Lock()
			state.lastApplied = remote.ClipHash(request.Text)
			state.mutex.Unlock()
			return remote.SocketResponse{}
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

	selectedOutput, err := resolveSunshineOutput(ctx, *output, *chooser, *fontconfigLib, *focusCommand, "/sys/class/drm")
	if err != nil {
		return err
	}
	configPath := filepath.Join(configDir, "sunshine.conf")
	if err := writeSunshineConfig(configPath, configDir, *stateDir, *bindAddress, *capture, selectedOutput); err != nil {
		return err
	}
	if err := writeSunshineApps(filepath.Join(configDir, "apps.json")); err != nil {
		return err
	}
	if err := ensureCredentials(*sunshineBin, configPath, credentials); err != nil {
		return err
	}

	command := exec.CommandContext(ctx, *sunshineBin, configPath)
	command.Env = os.Environ()
	reader, writer := io.Pipe()
	command.Stdout = writer
	command.Stderr = writer
	if err := command.Start(); err != nil {
		writer.Close()
		return err
	}
	go func() {
		scanner := bufio.NewScanner(reader)
		for scanner.Scan() {
			line := strings.ToUpper(scanner.Text())
			if strings.Contains(line, "CLIENT CONNECTED") {
				state.mutex.Lock()
				state.connected = true
				state.mutex.Unlock()
			}
			if strings.Contains(line, "CLIENT DISCONNECTED") {
				state.mutex.Lock()
				state.connected = false
				state.mutex.Unlock()
			}
		}
	}()

	apiURL := sunshineAPIURL(*bindAddress)
	client := newHTTPClient()
	pairer := &pairer{baseURL: apiURL, username: credentials.Username, password: credentials.Password,
		peer: *peerAddress, clientName: "nix-connect", client: &client}
	go pairer.loop(ctx, state)
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		lastActivity := time.Now()
		wasConnected := false
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				state.mutex.Lock()
				connected := state.connected
				state.mutex.Unlock()
				if connected {
					lastActivity = time.Now()
				} else if wasConnected {
					wasConnected = false
					lastActivity = time.Now()
				}
				if time.Since(lastActivity) >= time.Duration(*idleSeconds)*time.Second {
					cancel()
					return
				}
			}
		}
	}()
	err = command.Wait()
	writer.Close()
	reader.Close()
	if ctx.Err() != nil {
		return nil
	}
	if err != nil {
		return fmt.Errorf("sunshine: %w", err)
	}
	return nil
}

func loadOrCreateCredentials(path string) (webCredentials, error) {
	if data, err := os.ReadFile(path); err == nil {
		var credentials webCredentials
		if json.Unmarshal(data, &credentials) == nil && credentials.Username != "" && credentials.Password != "" {
			return credentials, nil
		}
	}
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return webCredentials{}, err
	}
	credentials := webCredentials{Username: "nix-connect", Password: hex.EncodeToString(raw)}
	data, err := json.Marshal(credentials)
	if err != nil {
		return webCredentials{}, err
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		return webCredentials{}, err
	}
	return credentials, nil
}

func writeSunshineConfig(configPath, configDir, stateDir, bindAddress, capture, output string) error {
	ip := net.ParseIP(bindAddress)
	addressFamily := "ipv4"
	if ip != nil && ip.To4() == nil {
		addressFamily = "both"
	}
	lines := []string{
		"port = " + strconv.Itoa(remote.BasePort),
		"capture = " + capture,
		"address_family = " + addressFamily,
		"bind_address = " + bindAddress,
		"origin_web_ui_allowed = localhost",
		"pkey = " + filepath.Join(stateDir, "pkey.pem"),
		"cert = " + filepath.Join(stateDir, "cert.pem"),
		"credentials_file = " + filepath.Join(stateDir, "credentials.json"),
		"file_state = " + filepath.Join(stateDir, "state.json"),
		"file_apps = " + filepath.Join(configDir, "apps.json"),
	}
	if output != "" {
		lines = append(lines, "output_name = "+output)
	}
	return os.WriteFile(configPath, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
}

func writeSunshineApps(path string) error {
	payload := map[string]any{
		"env": map[string]string{},
		"apps": []map[string]string{{
			"name":                    remote.DefaultApp,
			"image":                   "desktop.png",
			"cmd":                     "",
			"working-dir":             "",
			"auto-detach":             "true",
			"wait-all":                "false",
			"exclude-global-prep-cmd": "false",
		}},
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o600)
}

func ensureCredentials(sunshineBin, configPath string, credentials webCredentials) error {
	command := exec.Command(sunshineBin, configPath, "--creds", credentials.Username, credentials.Password)
	command.Env = os.Environ()
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("sunshine: set credentials: %w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

func sunshineAPIURL(bindAddress string) string {
	host := bindAddress
	if ip := net.ParseIP(bindAddress); ip != nil && ip.To4() == nil {
		host = "[" + bindAddress + "]"
	}
	return "https://" + net.JoinHostPort(strings.Trim(host, "[]"), strconv.Itoa(remote.WebUIPort))
}

func sessionEnvironment() []string {
	return os.Environ()
}
