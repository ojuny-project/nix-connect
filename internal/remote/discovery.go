package remote

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type Discovery struct {
	Account                string
	UID                    int
	SessionID              string
	SessionType            string
	Graphical              bool
	WaylandDisplay         string
	Display                string
	XAuthority             string
	RuntimeDir             string
	DBusAddress            string
	PulseServer            string
	XDGDataDirs            string
	XDGConfigDirs          string
	XDGCurrentDesktop      string
	XDGSessionType         string
	XDGSessionDesktop      string
	FocusOutputCommand     string
	MangoInstanceSignature string
	HasDisplay             bool
}

type Command func(ctx context.Context, name string, args ...string) (string, error)

func ExecCommand(ctx context.Context, name string, args ...string) (string, error) {
	command := exec.CommandContext(ctx, name, args...)
	output, err := command.CombinedOutput()
	return strings.TrimSpace(string(output)), err
}

func userSessionIDs(output string) []string {
	var result []string
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 8 || fields[5] != "user" {
			continue
		}
		result = append(result, fields[0])
	}
	return result
}

func sessionScore(fields map[string]string) int {
	sessionType := fields["Type"]
	graphical := sessionType == "wayland" || sessionType == "x11"
	remote := fields["Remote"] == "yes"
	active := fields["Active"] == "yes" && fields["State"] != "closing"
	switch {
	case graphical && !remote && active:
		return 4
	case graphical && !remote:
		return 3
	case graphical:
		return 2
	case !remote && active:
		return 1
	default:
		return 0
	}
}

// Discover finds the active user session, the account that owns it, the
// session environment variables and the presence of a lit display output.
func Discover(ctx context.Context, run Command) (Discovery, error) {
	if run == nil {
		run = ExecCommand
	}
	result := Discovery{HasDisplay: DisplayPresent("/sys/class/drm")}
	output, err := run(ctx, "loginctl", "list-sessions", "--no-legend")
	if err != nil {
		return result, err
	}
	_, _, fallback := parseSessions(output)
	selectedID := ""
	var selected map[string]string
	bestScore := -1
	for _, id := range userSessionIDs(output) {
		properties, err := run(ctx, "loginctl", "show-session", id,
			"-p", "Type", "-p", "Class", "-p", "Active", "-p", "State", "-p", "Display",
			"-p", "TTY", "-p", "Remote", "-p", "Name", "-p", "User", "-p", "Leader")
		if err != nil {
			continue
		}
		fields := parseKeyValues(properties)
		if fields["Class"] != "user" {
			continue
		}
		score := sessionScore(fields)
		if score > bestScore {
			bestScore = score
			selectedID = id
			selected = fields
		}
		if score == 4 {
			break
		}
	}
	if selected != nil {
		result.SessionID = selectedID
		result.Account = selected["Name"]
		result.SessionType = selected["Type"]
		result.Graphical = (selected["Type"] == "wayland" || selected["Type"] == "x11") && selected["Remote"] != "yes"
		result.Display = selected["Display"]
		result.UID, _ = strconv.Atoi(selected["User"])
		if result.UID > 0 {
			result.RuntimeDir = fmt.Sprintf("/run/user/%d", result.UID)
			result.WaylandDisplay = findWaylandSocket(result.RuntimeDir)
			scanProcEnvironment(result.UID, &result)
		}
	}
	if result.Account == "" && fallback != "" {
		result.Account = fallback
	}
	return result, nil
}

// Fallback returns the configured account when no active session exists.
func Fallback(account string) Discovery {
	return Discovery{Account: account, HasDisplay: DisplayPresent("/sys/class/drm")}
}

func parseSessions(output string) (graphical, tty, account string) {
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 8 {
			continue
		}
		id := fields[0]
		user := fields[2]
		class := fields[5]
		sessionTTY := fields[6]
		if class != "user" {
			continue
		}
		if sessionTTY != "-" && sessionTTY != "" {
			if tty == "" {
				tty = id
				account = user
			}
		} else if graphical == "" {
			graphical = id
		}
	}
	return graphical, tty, account
}

func parseKeyValues(output string) map[string]string {
	values := map[string]string{}
	for _, line := range strings.Split(output, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok {
			values[key] = value
		}
	}
	return values
}

func findWaylandSocket(runtimeDir string) string {
	if runtimeDir == "" {
		return ""
	}
	entries, err := os.ReadDir(runtimeDir)
	if err != nil {
		return ""
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, "wayland-") && !strings.HasSuffix(name, ".lock") {
			return name
		}
	}
	return ""
}

func scanProcEnvironment(uid int, result *Discovery) {
	pids, err := filepath.Glob("/proc/[0-9]*")
	if err != nil {
		return
	}
	for _, pidDir := range pids {
		status, err := os.ReadFile(filepath.Join(pidDir, "status"))
		if err != nil {
			continue
		}
		owner := -1
		for _, line := range strings.Split(string(status), "\n") {
			if strings.HasPrefix(line, "Uid:") {
				fields := strings.Fields(line)
				if len(fields) >= 2 {
					owner, _ = strconv.Atoi(fields[1])
				}
				break
			}
		}
		if owner != uid {
			continue
		}
		if result.FocusOutputCommand == "" {
			if executable, err := os.Readlink(filepath.Join(pidDir, "exe")); err == nil && filepath.Base(executable) == "mango" {
				candidate := filepath.Join(filepath.Dir(executable), "mmsg")
				if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
					result.FocusOutputCommand = candidate
				}
			}
		}
		raw, err := os.ReadFile(filepath.Join(pidDir, "environ"))
		if err != nil {
			continue
		}
		for _, entry := range strings.Split(string(raw), "\x00") {
			key, value, ok := strings.Cut(entry, "=")
			if !ok || value == "" {
				continue
			}
			switch key {
			case "WAYLAND_DISPLAY":
				if result.WaylandDisplay == "" {
					result.WaylandDisplay = value
				}
			case "DISPLAY":
				if result.Display == "" {
					result.Display = value
				}
			case "XAUTHORITY":
				if result.XAuthority == "" {
					result.XAuthority = value
				}
			case "DBUS_SESSION_BUS_ADDRESS":
				if result.DBusAddress == "" {
					result.DBusAddress = value
				}
			case "PULSE_SERVER":
				if result.PulseServer == "" {
					result.PulseServer = value
				}
			case "XDG_DATA_DIRS":
				if result.XDGDataDirs == "" {
					result.XDGDataDirs = value
				}
			case "XDG_CONFIG_DIRS":
				if result.XDGConfigDirs == "" {
					result.XDGConfigDirs = value
				}
			case "XDG_CURRENT_DESKTOP":
				if result.XDGCurrentDesktop == "" {
					result.XDGCurrentDesktop = value
				}
			case "XDG_SESSION_TYPE":
				if result.XDGSessionType == "" {
					result.XDGSessionType = value
				}
			case "XDG_SESSION_DESKTOP":
				if result.XDGSessionDesktop == "" {
					result.XDGSessionDesktop = value
				}
			case "MANGO_INSTANCE_SIGNATURE":
				if result.MangoInstanceSignature == "" {
					result.MangoInstanceSignature = value
				}
			}
		}
	}
}

// DiscoverWithFallback uses the active session when one exists, otherwise the
// configured account with no compositor environment.
func DiscoverWithFallback(ctx context.Context, run Command, account string) Discovery {
	discovery, err := Discover(ctx, run)
	if err != nil || discovery.Account == "" {
		fallback := Fallback(account)
		if discovery.HasDisplay {
			fallback.HasDisplay = true
		}
		return fallback
	}
	return discovery
}

// DisplayOutputs returns the connected and enabled DRM connector names.
func DisplayOutputs(drmRoot string) []string {
	matches, err := filepath.Glob(filepath.Join(drmRoot, "card*-*/status"))
	if err != nil {
		return nil
	}
	result := make([]string, 0, len(matches))
	for _, statusPath := range matches {
		raw, err := os.ReadFile(statusPath)
		if err != nil || strings.TrimSpace(string(raw)) != "connected" {
			continue
		}
		enabled, err := os.ReadFile(strings.TrimSuffix(statusPath, "/status") + "/enabled")
		if err != nil || strings.TrimSpace(string(enabled)) != "enabled" {
			continue
		}
		base := filepath.Base(filepath.Dir(statusPath))
		connector := base
		if index := strings.Index(base, "-"); index >= 0 && strings.HasPrefix(base, "card") {
			connector = base[index+1:]
		}
		if connector != "" {
			result = append(result, connector)
		}
	}
	sort.Strings(result)
	return result
}

// DisplayPresent reports whether any DRM connector is connected and enabled.
func DisplayPresent(drmRoot string) bool {
	matches, err := filepath.Glob(filepath.Join(drmRoot, "card*-*/status"))
	if err != nil {
		return false
	}
	for _, statusPath := range matches {
		raw, err := os.ReadFile(statusPath)
		if err != nil || strings.TrimSpace(string(raw)) != "connected" {
			continue
		}
		enabledPath := strings.TrimSuffix(statusPath, "/status") + "/enabled"
		enabled, err := os.ReadFile(enabledPath)
		if err == nil && strings.TrimSpace(string(enabled)) == "enabled" {
			return true
		}
	}
	return false
}

func (d Discovery) Environment() []string {
	var env []string
	add := func(key, value string) {
		if value != "" {
			env = append(env, key+"="+value)
		}
	}
	if d.RuntimeDir != "" {
		add("XDG_RUNTIME_DIR", d.RuntimeDir)
	}
	add("WAYLAND_DISPLAY", d.WaylandDisplay)
	add("DISPLAY", d.Display)
	add("XAUTHORITY", d.XAuthority)
	add("DBUS_SESSION_BUS_ADDRESS", d.DBusAddress)
	add("PULSE_SERVER", d.PulseServer)
	add("XDG_DATA_DIRS", d.XDGDataDirs)
	add("XDG_CONFIG_DIRS", d.XDGConfigDirs)
	add("XDG_CURRENT_DESKTOP", d.XDGCurrentDesktop)
	add("XDG_SESSION_TYPE", d.XDGSessionType)
	add("XDG_SESSION_DESKTOP", d.XDGSessionDesktop)
	add("MANGO_INSTANCE_SIGNATURE", d.MangoInstanceSignature)
	return env
}

func (d Discovery) ValidateServer() error {
	if !d.HasDisplay && !d.Graphical {
		return errors.New("remote: the target has no active display output or graphical session")
	}
	if d.Account == "" {
		return errors.New("remote: the target has no account for the session")
	}
	return nil
}

func (d Discovery) ValidateReceiver() error {
	if !d.Graphical {
		return errors.New("remote: the receiver has no active graphical session")
	}
	if d.Account == "" {
		return errors.New("remote: the receiver has no account for the session")
	}
	return nil
}
