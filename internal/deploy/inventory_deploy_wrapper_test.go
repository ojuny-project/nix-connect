package deploy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func wrapperFixture() WrapperSpec {
	return WrapperSpec{
		TargetURL: "https://example.invalid/flake",
		Host:      "host",
		System:    "x86_64-linux",
		Account:   "alice",
	}
}

// INVENTORY: deploy.20.1
func TestInstallWrapperInputs(t *testing.T) {
	wrapper := InstallWrapper(wrapperFixture())
	if !strings.Contains(wrapper, `target.url = "https://example.invalid/flake"`) || !strings.Contains(wrapper, "deploy-rs.url") {
		t.Fatalf("inputs are missing:\n%s", wrapper)
	}
}

// INVENTORY: deploy.20.2
// INVENTORY: deploy.20.3
func TestInstallWrapperExtend(t *testing.T) {
	wrapper := InstallWrapper(wrapperFixture())
	if !strings.Contains(wrapper, "extendModules") || !strings.Contains(wrapper, "modules = [") {
		t.Fatalf("extendModules is missing:\n%s", wrapper)
	}
	if strings.Contains(wrapper, "admin-key.nix") || strings.Contains(wrapper, "disko") {
		t.Fatalf("unexpected module:\n%s", wrapper)
	}
}

// INVENTORY: deploy.20.4
// INVENTORY: deploy.20.5
// INVENTORY: deploy.20.6
func TestInstallWrapperNode(t *testing.T) {
	spec := wrapperFixture()
	spec.Host = "probe"
	wrapper := InstallWrapper(spec)
	for _, expected := range []string{`hostname = "127.0.0.1"`, `sshUser = "alice"`, `user = "root"`, `deploy-rs.lib."x86_64-linux".activate.nixos configuration`} {
		if !strings.Contains(wrapper, expected) {
			t.Fatalf("missing %q:\n%s", expected, wrapper)
		}
	}
	if strings.Count(wrapper, "probe") < 2 {
		t.Fatalf("host is not used twice:\n%s", wrapper)
	}
}

// INVENTORY: deploy.21.1
// INVENTORY: deploy.21.2
// INVENTORY: deploy.21.3
// INVENTORY: deploy.21.4
func TestUpdateWrapperImport(t *testing.T) {
	spec := wrapperFixture()
	spec.Host = "probe"
	wrapper := UpdateWrapper(spec)
	if strings.Contains(wrapper, "extendModules") {
		t.Fatalf("update wrapper extends the configuration:\n%s", wrapper)
	}
	if strings.Contains(wrapper, "admin-key.nix") || strings.Contains(wrapper, "disko") {
		t.Fatalf("update wrapper has extras:\n%s", wrapper)
	}
	for _, expected := range []string{`deploy.nodes."probe"`, `deploy-rs.lib."x86_64-linux".activate.nixos configuration`} {
		if !strings.Contains(wrapper, expected) {
			t.Fatalf("missing %q:\n%s", expected, wrapper)
		}
	}
}

func TestInstallWrapperHostnameOverride(t *testing.T) {
	spec := wrapperFixture()
	spec.Hostname = "installed-host"
	wrapper := InstallWrapper(spec)
	if !strings.Contains(wrapper, `networking.hostName = lib.mkForce "installed-host"`) {
		t.Fatalf("install wrapper is missing the hostname override:\n%s", wrapper)
	}
}

func TestInstallWrapperWithoutHostnameHasNoOverride(t *testing.T) {
	wrapper := InstallWrapper(wrapperFixture())
	if strings.Contains(wrapper, "networking.hostName") {
		t.Fatalf("install wrapper has an unexpected hostname override:\n%s", wrapper)
	}
}

func TestUpdateWrapperHostnameOverride(t *testing.T) {
	spec := wrapperFixture()
	spec.Hostname = "installed-host"
	wrapper := UpdateWrapper(spec)
	if !strings.Contains(wrapper, "extendModules") || !strings.Contains(wrapper, `networking.hostName = lib.mkForce "installed-host"`) {
		t.Fatalf("update wrapper is missing the hostname override:\n%s", wrapper)
	}
}

// INVENTORY: deploy.22.1
// INVENTORY: deploy.22.2
// INVENTORY: deploy.22.3
// INVENTORY: deploy.22.4
// INVENTORY: deploy.22.5
// INVENTORY: deploy.22.6
func TestNoDiskoDeclaration(t *testing.T) {
	wrapper := InstallWrapper(wrapperFixture())
	for _, token := range []string{"disko", "EF02", "EF00", "systemd-boot", "grub", "efiSupport", "efiInstallAsRemovable", "size =", "mountOptions"} {
		if strings.Contains(wrapper, token) {
			t.Fatalf("unexpected %q:\n%s", token, wrapper)
		}
	}
}

// INVENTORY: deploy.23.1
// INVENTORY: deploy.23.2
// INVENTORY: deploy.23.4
func TestEmptyModules(t *testing.T) {
	wrapper := InstallWrapper(wrapperFixture())
	if !strings.Contains(wrapper, "modules = [") {
		t.Fatalf("modules list is missing:\n%s", wrapper)
	}
	if strings.Contains(wrapper, "authorizedKeys") || strings.Contains(wrapper, "admin-key.nix") {
		t.Fatalf("admin key module is present:\n%s", wrapper)
	}
}

// INVENTORY: deploy.23.3
func TestNoModuleFile(t *testing.T) {
	directory := t.TempDir()
	if err := WriteWrapper(directory, wrapperFixture(), true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(directory, "admin-key.nix")); !os.IsNotExist(err) {
		t.Fatalf("admin-key.nix was written: %v", err)
	}
}

// INVENTORY: deploy.24.1
// INVENTORY: deploy.24.2
func TestWriteWrapperDir(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "wrapper")
	if err := WriteWrapper(directory, wrapperFixture(), true); err != nil {
		t.Fatal(err)
	}
	dirInfo, err := os.Stat(directory)
	if err != nil {
		t.Fatal(err)
	}
	if dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("unexpected directory mode %o", dirInfo.Mode().Perm())
	}
	fileInfo, err := os.Stat(filepath.Join(directory, "flake.nix"))
	if err != nil {
		t.Fatal(err)
	}
	if fileInfo.Mode().Perm() != 0o600 {
		t.Fatalf("unexpected file mode %o", fileInfo.Mode().Perm())
	}
}

// INVENTORY: deploy.24.4
func TestNeverDiskoFile(t *testing.T) {
	for _, install := range []bool{true, false} {
		directory := t.TempDir()
		if err := WriteWrapper(directory, wrapperFixture(), install); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(directory, "disko.nix")); !os.IsNotExist(err) {
			t.Fatalf("disko.nix was written (install=%v)", install)
		}
	}
}

// INVENTORY: deploy.24.5
func TestWriteWrapperOverwrite(t *testing.T) {
	directory := t.TempDir()
	first := wrapperFixture()
	first.Host = "first"
	if err := WriteWrapper(directory, first, true); err != nil {
		t.Fatal(err)
	}
	second := wrapperFixture()
	second.Host = "second"
	if err := WriteWrapper(directory, second, true); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(directory, "flake.nix"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "second") || strings.Contains(string(data), "first") {
		t.Fatalf("wrapper was not overwritten:\n%s", data)
	}
}

// INVENTORY: deploy.24.6
func TestWriteWrapperError(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "wrapper")
	if err := os.Mkdir(directory, 0o500); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(directory, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(directory, 0o700) })
	if err := WriteWrapper(directory, wrapperFixture(), true); err == nil {
		t.Fatal("write into a read-only directory succeeded")
	}
}

// INVENTORY: deploy.25.1
// INVENTORY: deploy.25.2
// INVENTORY: deploy.25.3
func TestNoDiskoInput(t *testing.T) {
	wrapper := InstallWrapper(wrapperFixture())
	if strings.Contains(wrapper, "disko.url") || strings.Contains(wrapper, "./disko.nix") || strings.Contains(wrapper, "disko") {
		t.Fatalf("disko is present:\n%s", wrapper)
	}
	if !strings.Contains(wrapper, "outputs = { self, target, deploy-rs }") {
		t.Fatalf("unexpected outputs signature:\n%s", wrapper)
	}
}

// INVENTORY: deploy.25.5
func TestWriteWrapperNoDisko(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "wrapper")
	if err := WriteWrapper(directory, wrapperFixture(), true); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(directory, "flake.nix"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "disko") {
		t.Fatalf("wrapper references disko:\n%s", data)
	}
}
