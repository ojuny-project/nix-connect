package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/ojuny-project/nix-connect/internal/identity"
	"github.com/ojuny-project/nix-connect/internal/jobs"
	"github.com/ojuny-project/nix-connect/internal/state"
)

var (
	binaryOnce sync.Once
	binaryPath string
	binaryErr  error
)

// TestMain keeps the daemon integration tests out of Nix build sandboxes. They
// build and exec a binary and need a working loopback stack, which a builder
// does not provide, so running them there only produces readiness timeouts.
func TestMain(m *testing.M) {
	if os.Getenv("NIX_BUILD_TOP") != "" {
		fmt.Fprintln(os.Stderr, "skipping daemon integration tests inside a Nix build sandbox")
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func daemonBinary(t *testing.T) string {
	t.Helper()
	binaryOnce.Do(func() {
		directory, err := os.MkdirTemp("", "nixconnect-daemon-test-")
		if err != nil {
			binaryErr = err
			return
		}
		binaryPath = filepath.Join(directory, "nixconnect-daemon")
		output, err := exec.Command("go", "build", "-o", binaryPath, ".").CombinedOutput()
		if err != nil {
			binaryErr = fmt.Errorf("build daemon: %w: %s", err, output)
		}
	})
	if binaryErr != nil {
		t.Fatal(binaryErr)
	}
	return binaryPath
}

func freeTCPPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	return port
}

type daemonProcess struct {
	stateDir    string
	infoPort    int
	controlPort int
	socket      string
	agent       string
	command     *exec.Cmd
	stderr      *bytes.Buffer
	stopped     bool
}

func startDaemon(t *testing.T, extra ...string) *daemonProcess {
	t.Helper()
	return startDaemonIn(t, filepath.Join(t.TempDir(), "state"), extra...)
}

func startDaemonIn(t *testing.T, directory string, extra ...string) *daemonProcess {
	t.Helper()
	infoPort := freeTCPPort(t)
	controlPort := freeTCPPort(t)
	socket := filepath.Join(t.TempDir(), "control.sock")
	agent := filepath.Join(t.TempDir(), "agent.sock")
	arguments := []string{
		"--state-dir", directory,
		"--info-port", fmt.Sprint(infoPort),
		"--control-port", fmt.Sprint(controlPort),
		"--socket", socket,
		"--agent-socket", agent,
		"--discovery-auto=false",
		"--discovery-interval", "3600",
	}
	arguments = append(arguments, extra...)
	command := exec.Command(daemonBinary(t), arguments...)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	process := &daemonProcess{stateDir: directory, infoPort: infoPort, controlPort: controlPort, socket: socket, agent: agent, command: command, stderr: &stderr}
	t.Cleanup(func() { process.stop(t) })
	deadline := time.Now().Add(10 * time.Second)
	for {
		configReady := false
		if _, err := os.Stat(filepath.Join(directory, "config.json")); err == nil {
			configReady = true
		}
		socketReady := true
		if socket != "" {
			if _, err := os.Stat(socket); err != nil {
				socketReady = false
			}
		}
		connection, dialErr := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", infoPort), 50*time.Millisecond)
		if dialErr == nil {
			connection.Close()
		} else if errors.Is(dialErr, syscall.ENETUNREACH) || errors.Is(dialErr, syscall.EHOSTUNREACH) {
			t.Skipf("daemon tests need loopback networking: %v", dialErr)
		}
		if configReady && socketReady && dialErr == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("daemon did not become ready: %s", stderr.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	return process
}

func (p *daemonProcess) stop(t *testing.T) {
	t.Helper()
	if p.stopped {
		return
	}
	p.stopped = true
	_ = p.command.Process.Signal(os.Interrupt)
	done := make(chan struct{})
	go func() { _ = p.command.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		_ = p.command.Process.Kill()
		<-done
	}
}

func (p *daemonProcess) config(t *testing.T) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(p.stateDir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}
	return config
}

func (p *daemonProcess) info(t *testing.T) string {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second}
	response, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/.nix-connect/v1/info", p.infoPort))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var buffer bytes.Buffer
	_, _ = buffer.ReadFrom(response.Body)
	return buffer.String()
}

// INVENTORY: daemon.25.1
// INVENTORY: daemon.25.2
// INVENTORY: daemon.25.3
// INVENTORY: daemon.25.4
// INVENTORY: daemon.25.5
// INVENTORY: daemon.1.2
// INVENTORY: daemon.1.3
func TestStateDirFlag(t *testing.T) {
	process := startDaemon(t)
	info, err := os.Stat(process.stateDir)
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("unexpected state dir %v %v", info, err)
	}
	for _, relative := range []string{"config.json", "identity/identity.key", "identity/identity.pub", "jobs"} {
		if _, err := os.Stat(filepath.Join(process.stateDir, relative)); err != nil {
			t.Fatalf("missing %s: %v", relative, err)
		}
	}
}

// INVENTORY: daemon.2.1
// INVENTORY: daemon.2.2
// INVENTORY: daemon.2.3
// INVENTORY: daemon.2.5
func TestInfoPortFlag(t *testing.T) {
	process := startDaemon(t)
	config := process.config(t)
	port := int(config["infoPort"].(float64))
	if port == 5060 || port != process.infoPort {
		t.Fatalf("unexpected info port %d", port)
	}
	if !strings.Contains(process.info(t), "sig=") {
		t.Fatal("info payload is not signed")
	}
}

// INVENTORY: daemon.3.1
// INVENTORY: daemon.3.2
// INVENTORY: daemon.3.5
func TestControlPortFlag(t *testing.T) {
	process := startDaemon(t)
	config := process.config(t)
	if int(config["controlPort"].(float64)) != process.controlPort {
		t.Fatalf("unexpected control port %v", config["controlPort"])
	}
	connection, err := waitTCP(t, fmt.Sprintf("127.0.0.1:%d", process.controlPort), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	connection.Close()
}

func waitTCP(t *testing.T, address string, timeout time.Duration) (net.Conn, error) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		connection, err := net.DialTimeout("tcp", address, 100*time.Millisecond)
		if err == nil {
			return connection, nil
		}
		if time.Now().After(deadline) {
			return nil, err
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// INVENTORY: daemon.4.1
// INVENTORY: daemon.4.2
// INVENTORY: daemon.4.3
// INVENTORY: daemon.4.4
func TestSocketFlag(t *testing.T) {
	process := startDaemon(t)
	info, err := os.Stat(process.socket)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o660 {
		t.Fatalf("unexpected socket mode %o", info.Mode().Perm())
	}
	client := http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", process.socket)
	}}}
	response, err := client.Get("http://localhost/v1/status")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status %d", response.StatusCode)
	}
}

// INVENTORY: daemon.5.1
// INVENTORY: daemon.5.2
// INVENTORY: daemon.5.3
// INVENTORY: daemon.24.1
// INVENTORY: daemon.24.2
// INVENTORY: daemon.24.3
// INVENTORY: daemon.24.4
func TestAgentSocketFlag(t *testing.T) {
	process := startDaemon(t)
	if _, err := os.Stat(process.agent); err != nil {
		t.Fatal(err)
	}
}

// INVENTORY: daemon.29.1
// INVENTORY: daemon.29.2
// INVENTORY: daemon.29.3
// INVENTORY: daemon.29.4
// INVENTORY: daemon.6.1
// INVENTORY: daemon.6.2
// INVENTORY: daemon.6.3
// INVENTORY: daemon.6.4
// INVENTORY: daemon.7.1
// INVENTORY: daemon.7.2
// INVENTORY: daemon.7.3
// INVENTORY: daemon.7.4
func TestKindAndDiscoveryAuto(t *testing.T) {
	process := startDaemon(t, "--kind", "live")
	config := process.config(t)
	if config["kind"] != "live" {
		t.Fatalf("unexpected kind %v", config["kind"])
	}
	discovery := config["discovery"].(map[string]any)
	if discovery["auto"] != false {
		t.Fatalf("unexpected auto %v", discovery["auto"])
	}
	if !strings.Contains(process.info(t), "kind=live") {
		t.Fatal("info does not advertise live")
	}
}

// INVENTORY: daemon.8.1
// INVENTORY: daemon.8.2
// INVENTORY: daemon.8.3
// INVENTORY: daemon.8.4
// INVENTORY: daemon.8.5
func TestDiscoveryRangeFlag(t *testing.T) {
	process := startDaemon(t, "--discovery-range", "10.0.0.0/24", "--discovery-range", "192.168.0.0/24")
	discovery := process.config(t)["discovery"].(map[string]any)
	ranges := discovery["ranges"].([]any)
	if len(ranges) != 2 || ranges[0] != "10.0.0.0/24" || ranges[1] != "192.168.0.0/24" {
		t.Fatalf("unexpected ranges %v", ranges)
	}
}

// INVENTORY: daemon.9.1
// INVENTORY: daemon.9.2
// INVENTORY: daemon.9.3
// INVENTORY: daemon.9.4
// INVENTORY: daemon.10.1
// INVENTORY: daemon.10.2
// INVENTORY: daemon.10.3
// INVENTORY: daemon.10.4
// INVENTORY: daemon.11.1
// INVENTORY: daemon.11.2
// INVENTORY: daemon.11.3
// INVENTORY: daemon.11.4
func TestDiscoveryTimingFlags(t *testing.T) {
	process := startDaemon(t, "--discovery-interval", "15", "--discovery-timeout", "5", "--discovery-workers", "8")
	discovery := process.config(t)["discovery"].(map[string]any)
	if discovery["interval"].(float64) != 15 || discovery["timeout"].(float64) != 5 || discovery["workers"].(float64) != 8 {
		t.Fatalf("unexpected discovery %v", discovery)
	}
}

// INVENTORY: daemon.12.1
// INVENTORY: daemon.12.2
// INVENTORY: daemon.12.4
// INVENTORY: daemon.13.1
// INVENTORY: daemon.13.2
// INVENTORY: daemon.13.3
// INVENTORY: daemon.13.4
// INVENTORY: daemon.14.1
// INVENTORY: daemon.14.2
// INVENTORY: daemon.14.3
// INVENTORY: daemon.14.4
func TestIdentityFlags(t *testing.T) {
	process := startDaemon(t, "--pam-service", "custom-pam", "--account", "alice", "--ssh-user", "ops")
	config := process.config(t)
	if config["pamService"] != "custom-pam" || config["account"] != "alice" || config["sshUser"] != "ops" {
		t.Fatalf("unexpected config %v", config)
	}
}

// INVENTORY: module.16.4
// INVENTORY: module.26.4
// INVENTORY: daemon.15.1
// INVENTORY: daemon.15.2
// INVENTORY: daemon.15.3
// INVENTORY: daemon.15.4
// INVENTORY: daemon.16.1
// INVENTORY: daemon.16.2
// INVENTORY: daemon.16.3
// INVENTORY: daemon.16.4
// INVENTORY: daemon.17.1
// INVENTORY: daemon.17.2
// INVENTORY: daemon.17.3
// INVENTORY: daemon.17.4
func TestConnectionAndRollbackFlags(t *testing.T) {
	process := startDaemon(t, "--ssh-port", "2222", "--magic-rollback=false", "--magic-mode", "manual")
	config := process.config(t)
	if config["sshPort"].(float64) != 2222 {
		t.Fatalf("unexpected ssh port %v", config["sshPort"])
	}
	magic := config["magicRollback"].(map[string]any)
	if magic["enable"] != false || magic["mode"] != "manual" {
		t.Fatalf("unexpected magic %v", magic)
	}
	if !strings.Contains(process.info(t), "ssh-port=2222") {
		t.Fatal("info does not advertise the ssh port")
	}
}

func TestWebGUIFlags(t *testing.T) {
	process := startDaemon(t, "--web-gui=true", "--web-gui-port", "9123")
	config := process.config(t)
	if config["webGui"] != true || config["webGuiPort"].(float64) != 9123 {
		t.Fatalf("unexpected web GUI config %v", config)
	}
	text := process.info(t)
	if !strings.Contains(text, "web-gui=1") || !strings.Contains(text, "web-gui-port=9123") {
		t.Fatalf("info does not advertise nix-web-gui: %s", text)
	}
}

func TestServerWebFlags(t *testing.T) {
	process := startDaemon(t, "--server-web=true", "--server-web-port", "8790")
	config := process.config(t)
	if config["serverWeb"] != true || config["serverWebPort"].(float64) != 8790 {
		t.Fatalf("unexpected server web config %v", config)
	}
	text := process.info(t)
	if !strings.Contains(text, "server-web=1") || !strings.Contains(text, "server-web-port=8790") {
		t.Fatalf("info does not advertise the server web UI: %s", text)
	}
}

// INVENTORY: daemon.18.1
// INVENTORY: daemon.18.2
// INVENTORY: daemon.18.3
// INVENTORY: daemon.18.4
// INVENTORY: daemon.19.1
// INVENTORY: daemon.19.2
// INVENTORY: daemon.19.3
// INVENTORY: daemon.19.4
func TestRollbackTimeoutFlags(t *testing.T) {
	process := startDaemon(t, "--magic-auto-timeout", "45", "--magic-manual-timeout", "900")
	magic := process.config(t)["magicRollback"].(map[string]any)
	if magic["automaticTimeout"].(float64) != 45 || magic["manualTimeout"].(float64) != 900 {
		t.Fatalf("unexpected magic %v", magic)
	}
}

// INVENTORY: module.24.3
// INVENTORY: info.16.1
// INVENTORY: info.16.2
// INVENTORY: info.16.4
// INVENTORY: info.17.2
// INVENTORY: info.17.3
// INVENTORY: info.17.4
// INVENTORY: info.18.1
// INVENTORY: info.18.2
// INVENTORY: info.18.3
// INVENTORY: info.18.4
func TestInfoPlane(t *testing.T) {
	process := startDaemon(t)
	base := fmt.Sprintf("http://127.0.0.1:%d", process.infoPort)
	response, err := http.Get(base + "/.nix-connect/v1/info")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var body bytes.Buffer
	_, _ = body.ReadFrom(response.Body)
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatalf("unexpected response %d %q", response.StatusCode, response.Header.Get("Content-Type"))
	}
	if response.Header.Get("Cache-Control") != "" || response.Header.Get("ETag") != "" {
		t.Fatal("caching header present")
	}
	if !strings.HasPrefix(body.String(), "id=") || !strings.Contains(body.String(), "\nsig=") || strings.Contains(body.String(), "{") {
		t.Fatalf("unexpected body %q", body.String())
	}
	for _, method := range []string{"POST", "PUT", "DELETE"} {
		request, err := http.NewRequest(method, base+"/.nix-connect/v1/info", nil)
		if err != nil {
			t.Fatal(err)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("%s returned %d", method, response.StatusCode)
		}
		if !strings.Contains(response.Header.Get("Allow"), "GET") {
			t.Fatalf("%s allow header %q", method, response.Header.Get("Allow"))
		}
	}
	for _, path := range []string{"/.nix-connect/info", "/info", "/"} {
		response, err := http.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusNotFound {
			t.Fatalf("%s returned %d", path, response.StatusCode)
		}
	}
}

// INVENTORY: daemon.21.1
// INVENTORY: daemon.21.2
// INVENTORY: daemon.21.3
// INVENTORY: daemon.21.4
// INVENTORY: daemon.21.5
func TestRepeatedFlagsOverwriteConfig(t *testing.T) {
	process := startDaemon(t, "--kind", "live")
	process.stop(t)
	second := startDaemonIn(t, process.stateDir)
	if second.config(t)["kind"] != "live" {
		t.Fatalf("persisted kind was not kept: %v", second.config(t)["kind"])
	}
	second.stop(t)
	third := startDaemonIn(t, process.stateDir, "--kind", "installed")
	if third.config(t)["kind"] != "installed" {
		t.Fatalf("explicit flag did not overwrite kind: %v", third.config(t)["kind"])
	}
}

// INVENTORY: daemon.22.1
// INVENTORY: daemon.22.2
// INVENTORY: daemon.22.3
// INVENTORY: daemon.22.4
func TestFreshDefaults(t *testing.T) {
	process := startDaemon(t)
	config := process.config(t)
	if config["account"] != "nixos" || config["pamService"] != "nixconnect" {
		t.Fatalf("unexpected defaults %v", config)
	}
	discovery := config["discovery"].(map[string]any)
	if discovery["interval"].(float64) != 3600 {
		t.Fatalf("unexpected interval %v", discovery["interval"])
	}
}

// INVENTORY: daemon.23.1
// INVENTORY: daemon.23.2
// INVENTORY: daemon.23.3
// INVENTORY: daemon.23.4
// INVENTORY: daemon.26.1
// INVENTORY: daemon.26.2
// INVENTORY: daemon.26.3
// INVENTORY: daemon.26.4
// INVENTORY: daemon.26.5
func TestInfoServer(t *testing.T) {
	process := startDaemon(t)
	text := process.info(t)
	if !strings.HasPrefix(text, "id=") || !strings.Contains(text, "\nsig=") {
		t.Fatalf("unexpected info payload %q", text)
	}
	response, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/", process.infoPort))
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("unexpected root status %d", response.StatusCode)
	}
}

// INVENTORY: daemon.27.1
// INVENTORY: daemon.27.2
// INVENTORY: daemon.27.3
// INVENTORY: daemon.27.4
// INVENTORY: daemon.27.5
func TestLocalControlServer(t *testing.T) {
	process := startDaemon(t)
	client := http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", process.socket)
	}}}
	response, err := client.Get("http://localhost/v1/status")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status %d", response.StatusCode)
	}
}

// INVENTORY: daemon.31.1
// INVENTORY: daemon.31.2
// INVENTORY: daemon.31.3
// INVENTORY: daemon.31.4
// INVENTORY: module.31.4
// INVENTORY: daemon.30.1
// INVENTORY: daemon.30.2
// INVENTORY: daemon.30.3
// INVENTORY: daemon.30.4
func TestSignalShutdown(t *testing.T) {
	process := startDaemon(t)
	if err := process.command.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- process.command.Wait() }()
	select {
	case <-done:
		process.stopped = true
	case <-time.After(5 * time.Second):
		t.Fatal("daemon did not stop on SIGTERM")
	}
}

func clientCertificateForDaemon(t *testing.T) tls.Certificate {
	t.Helper()
	value, err := identity.LoadOrCreate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	certificate, err := value.TLSCertificate()
	if err != nil {
		t.Fatal(err)
	}
	return certificate
}

// INVENTORY: daemon.5.5
func TestAgentSocketFallback(t *testing.T) {
	process := startDaemon(t, "--agent-socket", "/proc/nonexistent/agent.sock")
	if _, err := os.Stat(filepath.Join(process.stateDir, "agent.sock")); err != nil {
		t.Fatalf("fallback agent socket is missing: %v", err)
	}
}

// INVENTORY: daemon.3.3
func TestControlPortTLS(t *testing.T) {
	process := startDaemon(t)
	if connection, err := waitTCP(t, fmt.Sprintf("127.0.0.1:%d", process.controlPort), 2*time.Second); err != nil {
		t.Fatal(err)
	} else {
		connection.Close()
	}
	certificate := clientCertificateForDaemon(t)
	connection, err := tls.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", process.controlPort), &tls.Config{
		Certificates:       []tls.Certificate{certificate},
		InsecureSkipVerify: true,
		MinVersion:         tls.VersionTLS13,
	})
	if err != nil {
		t.Fatal(err)
	}
	connection.Close()
}

// INVENTORY: daemon.3.4
func TestControlBindFailureKeepsInfo(t *testing.T) {
	held, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	process := startDaemon(t, "--control-port", fmt.Sprint(held.Addr().(*net.TCPAddr).Port))
	if !strings.Contains(process.info(t), "sig=") {
		t.Fatal("info plane is down")
	}
	if !strings.Contains(process.stderr.String(), "control plane failed") {
		t.Fatalf("missing log: %s", process.stderr.String())
	}
}

// INVENTORY: daemon.24.5
func TestAgentSocketMode(t *testing.T) {
	process := startDaemon(t)
	info, err := os.Stat(process.agent)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o660 {
		t.Fatalf("unexpected agent socket mode %o", info.Mode().Perm())
	}
}

// INVENTORY: daemon.28.1
// INVENTORY: daemon.28.2
// INVENTORY: daemon.28.3
// INVENTORY: daemon.28.4
// INVENTORY: daemon.28.5
func TestControlPlaneTLS(t *testing.T) {
	process := startDaemon(t)
	if connection, err := waitTCP(t, fmt.Sprintf("127.0.0.1:%d", process.controlPort), 2*time.Second); err != nil {
		t.Fatal(err)
	} else {
		connection.Close()
	}
	connection, err := tls.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", process.controlPort), &tls.Config{
		Certificates:       []tls.Certificate{clientCertificateForDaemon(t)},
		InsecureSkipVerify: true,
		MinVersion:         tls.VersionTLS13,
	})
	if err != nil {
		t.Fatal(err)
	}
	connection.Close()
}

// INVENTORY: discovery.12.2
func TestInvalidDiscoveryRangeIsFatal(t *testing.T) {
	command := exec.Command(daemonBinary(t), "--state-dir", filepath.Join(t.TempDir(), "state"), "--socket", filepath.Join(t.TempDir(), "c.sock"), "--agent-socket", filepath.Join(t.TempDir(), "a.sock"), "--discovery-range", "bad")
	var stderr bytes.Buffer
	command.Stderr = &stderr
	err := command.Run()
	if err == nil || !strings.Contains(stderr.String(), "nix-connect failed") || !strings.Contains(stderr.String(), "invalid range") {
		t.Fatalf("unexpected result %v %q", err, stderr.String())
	}
}

// INVENTORY: daemon.32.1
// INVENTORY: daemon.32.2
// INVENTORY: daemon.32.3
// INVENTORY: daemon.32.4
// INVENTORY: daemon.32.5
func TestFatalStartup(t *testing.T) {
	command := exec.Command(daemonBinary(t), "--state-dir", "/proc/nonexistent/state", "--socket", filepath.Join(t.TempDir(), "c.sock"), "--agent-socket", filepath.Join(t.TempDir(), "a.sock"))
	var stderr bytes.Buffer
	command.Stderr = &stderr
	err := command.Run()
	if err == nil || !strings.Contains(stderr.String(), "nix-connect failed") {
		t.Fatalf("unexpected result %v %q", err, stderr.String())
	}
}

// INVENTORY: module.25.3
// INVENTORY: module.35.3
// INVENTORY: daemon.37.1
// INVENTORY: daemon.37.2
// INVENTORY: daemon.37.3
// INVENTORY: daemon.37.4
// INVENTORY: daemon.37.5
// INVENTORY: daemon.33.6
// INVENTORY: daemon.33.1
// INVENTORY: daemon.33.2
// INVENTORY: daemon.33.3
// INVENTORY: daemon.33.4
// INVENTORY: daemon.33.5
// INVENTORY: daemon.34.1
// INVENTORY: daemon.34.2
// INVENTORY: daemon.34.3
// INVENTORY: daemon.34.4
// INVENTORY: daemon.35.1
// INVENTORY: daemon.35.2
// INVENTORY: daemon.35.3
// INVENTORY: daemon.35.4
// INVENTORY: daemon.35.5
// INVENTORY: daemon.36.1
// INVENTORY: daemon.36.2
// INVENTORY: daemon.36.3
// INVENTORY: daemon.36.4
// INVENTORY: daemon.36.5
func TestBuildInfo(t *testing.T) {
	store, err := state.Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	store.Config.Kind = "live"
	store.Config.SSHPort = 2222
	store.Config.WebGUI = true
	store.Config.WebGUIPort = 9123
	manager := jobs.NewMemory()
	job, err := manager.Create(jobs.KindDeploy, "owner", "target")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.SetState(job.ID, jobs.StateInstalling); err != nil {
		t.Fatal(err)
	}
	payload := buildInfo(store, manager, "host", "model", "0.1.0")
	if payload.ID != store.Identity.Fingerprint() || payload.Kind != "live" || payload.SSHPort != 2222 {
		t.Fatalf("unexpected payload %+v", payload)
	}
	if !payload.WebGUI || payload.WebGUIPort != 9123 {
		t.Fatalf("unexpected web GUI payload %+v", payload)
	}
	if payload.Job == "" || payload.Daemon != "0.1.0" {
		t.Fatalf("unexpected payload %+v", payload)
	}
	if len(payload.Capabilities) < 3 {
		t.Fatalf("unexpected capabilities %v", payload.Capabilities)
	}
	for _, address := range payload.Addresses {
		if strings.Contains(address, ":") {
			t.Fatalf("non-IPv4 address %q", address)
		}
	}
}

var _ = syscall.SIGINT
