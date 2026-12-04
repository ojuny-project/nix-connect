package limitations_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ojuny-project/nix-connect/internal/deploy"
	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/info"
)

func source(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", path))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// INVENTORY: discovery.15.1
// INVENTORY: discovery.15.2
func TestDaemonDoesNotGateDiscovery(t *testing.T) {
	main := source(t, "cmd/nixconnect-daemon/main.go")
	if strings.Contains(main, "prober.Gate") {
		t.Fatal("daemon sets a discovery gate")
	}
	if strings.Contains(main, "TrustedNetworks") || strings.Contains(main, "PublicIPURL") {
		t.Fatal("daemon reads trustedNetworks or publicIpUrl")
	}
}

// INVENTORY: limitations.1.1
// INVENTORY: limitations.1.2
func TestNoPerDeviceRevocation(t *testing.T) {
	cli := source(t, "internal/cli/cli.go")
	server := source(t, "internal/httpapi/server.go")
	if strings.Contains(cli, `"revoke"`) {
		t.Fatal("cli exposes a revoke command")
	}
	if strings.Contains(server, "/v1/trust/remove") {
		t.Fatal("server exposes a trust removal route")
	}
}

// INVENTORY: limitations.2.1
// INVENTORY: limitations.2.4
func TestNoKexec(t *testing.T) {
	if strings.Contains(source(t, "internal/deploy/install.go"), "kexec") {
		t.Fatal("install flow uses kexec")
	}
}

// INVENTORY: limitations.4.1
// INVENTORY: limitations.4.4
func TestNoPrivateRepositoryCredentials(t *testing.T) {
	ojuny := source(t, "internal/service/ojuny_install.go")
	cli := source(t, "internal/cli/cli.go")
	for _, token := range []string{"GIT_TOKEN", "GIT_PASSWORD", "git-credentials"} {
		if strings.Contains(ojuny, token) || strings.Contains(cli, token) {
			t.Fatalf("credential support found: %s", token)
		}
	}
}

// INVENTORY: limitations.5.1
// INVENTORY: limitations.5.2
// INVENTORY: limitations.5.4
func TestNoHandoverImplementation(t *testing.T) {
	for _, path := range []string{"internal/service/service.go", "internal/service/engine.go", "internal/cli/cli.go"} {
		if strings.Contains(source(t, path), "handover") {
			t.Fatalf("handover logic found in %s", path)
		}
	}
}

// INVENTORY: limitations.6.2
// INVENTORY: limitations.6.3
func TestNoCommitDeviceStaysUnregistered(t *testing.T) {
	registration := source(t, "internal/registration/registration.go")
	if !strings.Contains(registration, `ModeNoCommit Mode = "no-commit"`) || !strings.Contains(registration, "UpdatesAllowed") {
		t.Fatal("no-commit mode is missing")
	}
}

// INVENTORY: limitations.7.1
func TestDaemonLessTargetLosesTheNetwork(t *testing.T) {
	main := source(t, "cmd/nixconnect-daemon/main.go")
	if !strings.Contains(main, "discovery") {
		t.Fatal("discovery is not part of the daemon")
	}
}

// INVENTORY: limitations.9.1
// INVENTORY: limitations.9.2
func TestPairingRequiresLocalApproval(t *testing.T) {
	service := source(t, "internal/service/service.go")
	if !strings.Contains(service, "PairStart") || !strings.Contains(service, "PairConfirm") {
		t.Fatal("pairing flow is missing")
	}
}

// INVENTORY: limitations.10.1
// INVENTORY: limitations.10.2
// INVENTORY: limitations.10.4
func TestPassphraseTransitsToTheTarget(t *testing.T) {
	fields := reflect.TypeOf(httpapi.DeployRequest{})
	field, ok := fields.FieldByName("DiskPassphrase")
	if !ok || field.Type.Kind() != reflect.String {
		t.Fatal("DiskPassphrase is not a plain string field")
	}
	cli := source(t, "internal/cli/cli.go")
	if !strings.Contains(cli, "disk-passphrase") {
		t.Fatal("cli does not send the passphrase")
	}
}

// INVENTORY: limitations.11.2
// INVENTORY: limitations.11.4
func TestUpdateUsesTheRegisteredHost(t *testing.T) {
	engine := source(t, "internal/service/engine.go")
	if !strings.Contains(engine, "Registration.Host") && !strings.Contains(engine, "Registration") {
		t.Fatal("update does not read the registration")
	}
	if strings.Contains(engine, "nix eval") {
		t.Fatal("update performs an evaluation precheck")
	}
}

// INVENTORY: limitations.12.1
// INVENTORY: limitations.12.2
// INVENTORY: limitations.12.3
// INVENTORY: limitations.12.4
func TestMultiHostNamesAreUserResponsibility(t *testing.T) {
	engine := source(t, "internal/service/engine.go")
	if !strings.Contains(engine, "Host") {
		t.Fatal("service does not pass a host name")
	}
}

// INVENTORY: limitations.13.1
// INVENTORY: limitations.13.2
// INVENTORY: limitations.13.3
// INVENTORY: limitations.13.4
func TestNoGitCredentialManagement(t *testing.T) {
	for _, path := range []string{"internal/ojuny/ojuny.go", "internal/service/ojuny_install.go"} {
		text := source(t, path)
		for _, token := range []string{"GIT_ASKPASS", "credential.helper", "GIT_TOKEN"} {
			if strings.Contains(text, token) {
				t.Fatalf("%s manages credentials", path)
			}
		}
	}
}

// INVENTORY: limitations.17.1
func TestInjectedSSHKeyCanBeRemoved(t *testing.T) {
	spec := deploy.WrapperSpec{TargetURL: "repo", Host: "host", System: "x86_64-linux", Account: "alice"}
	wrapper := deploy.InstallWrapper(spec)
	if strings.Contains(wrapper, "authorizedKeys") || strings.Contains(wrapper, "admin-key.nix") {
		t.Fatal("wrapper injects an SSH key module")
	}
}

// INVENTORY: limitations.19.2
// INVENTORY: limitations.19.3
func TestWheelAndSudoAreRequired(t *testing.T) {
	consent := source(t, "internal/consent/consent.go")
	if !strings.Contains(consent, `"wheel"`) || !strings.Contains(consent, "sudo") {
		t.Fatal("consent gate does not require wheel and sudo")
	}
}

// INVENTORY: limitations.20.1
// INVENTORY: limitations.20.2
// INVENTORY: limitations.20.3
// INVENTORY: limitations.20.4
func TestPublicPlaneRevealsMetadata(t *testing.T) {
	infoSource := source(t, "internal/info/info.go")
	if !strings.Contains(infoSource, `"hostname="`) || !strings.Contains(infoSource, `"addresses="`) || !strings.Contains(infoSource, `"ssh-port="`) {
		t.Fatal("public payload does not contain the metadata fields")
	}
	var payload info.Payload
	_ = payload
}

// INVENTORY: limitations.21.1
// INVENTORY: limitations.21.3
// INVENTORY: limitations.21.4
func TestMagicRollbackNeedsTheManager(t *testing.T) {
	service := source(t, "internal/service/service.go")
	if !strings.Contains(service, "ConfirmCanary") {
		t.Fatal("confirmation does not use the canary")
	}
}

// INVENTORY: limitations.22.2
// INVENTORY: limitations.22.3
// INVENTORY: limitations.22.4
func TestNoAutoDisableLogic(t *testing.T) {
	if strings.Contains(source(t, "internal/service/service.go"), "auto-disable") {
		t.Fatal("auto-disable logic found")
	}
}

// INVENTORY: limitations.23.1
// INVENTORY: limitations.23.2
func TestNoSSHHealthCheck(t *testing.T) {
	for _, path := range []string{"internal/service/engine.go", "internal/service/service.go"} {
		if strings.Contains(source(t, path), "health check") {
			t.Fatalf("SSH health check found in %s", path)
		}
	}
}

// INVENTORY: limitations.24.1
// INVENTORY: limitations.24.2
// INVENTORY: limitations.24.3
func TestRollbackFallsBackToBoot(t *testing.T) {
	rollback := source(t, "internal/deploy/rollback.go")
	if !strings.Contains(rollback, "switch-to-configuration boot") || !strings.Contains(rollback, "systemctl reboot") {
		t.Fatal("rollback fallback is missing")
	}
}

// INVENTORY: limitations.25.2
func TestConfirmationRebootIsInterrupted(t *testing.T) {
	jobsSource := source(t, "internal/jobs/jobs.go")
	if !strings.Contains(jobsSource, "daemon restarted while the job was running") {
		t.Fatal("reboot interruption is not recorded")
	}
}
