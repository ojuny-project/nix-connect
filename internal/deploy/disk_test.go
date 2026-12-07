package deploy

import (
	"context"
	"io"
	"strings"
	"testing"
)

type diskRunner struct {
	calls []string
	input []string
}

func (r *diskRunner) Run(_ context.Context, _ string, _ []string, name string, args ...string) (string, error) {
	r.calls = append(r.calls, name+" "+strings.Join(args, " "))
	return "", nil
}

func (r *diskRunner) RunInput(ctx context.Context, dir string, env []string, stdin io.Reader, name string, args ...string) (string, error) {
	data, err := io.ReadAll(stdin)
	if err != nil {
		return "", err
	}
	r.input = append(r.input, string(data))
	return r.Run(ctx, dir, env, name, args...)
}

func TestLuksPassphraseGoesOverStdin(t *testing.T) {
	runner := &diskRunner{}
	passphrase := "correct horse battery staple"
	layout := DiskLayout{Device: "/dev/sda", EFI: true, Root: t.TempDir(), Encrypt: true, Passphrase: passphrase}
	if err := layout.Prepare(context.Background(), runner); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(runner.calls, "\n")
	if strings.Contains(joined, passphrase) {
		t.Fatalf("passphrase appears in argv:\n%s", joined)
	}
	if strings.Count(joined, "--key-file -") != 2 {
		t.Fatalf("cryptsetup does not read the key from stdin:\n%s", joined)
	}
	if len(runner.input) != 2 {
		t.Fatalf("got %d stdin writes, want 2", len(runner.input))
	}
	for _, written := range runner.input {
		if written != passphrase {
			t.Fatalf("stdin carried %q, want the passphrase alone", written)
		}
	}
}

func TestDiskLayoutPartitionsAndMounts(t *testing.T) {
	runner := &diskRunner{}
	layout := DiskLayout{Device: "/dev/nvme0n1", EFI: true, Root: t.TempDir()}
	if err := layout.Prepare(context.Background(), runner); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(runner.calls, "\n")
	for _, expected := range []string{
		"sgdisk --zap-all /dev/nvme0n1",
		"--typecode=1:EF00",
		"--typecode=2:8300",
		"partprobe /dev/nvme0n1",
		"udevadm settle",
		"mkfs.ext4 -F -L nixos /dev/nvme0n1p2",
		"mkfs.fat -F 32 -n EFI /dev/nvme0n1p1",
		"mount /dev/nvme0n1p2",
		"mount -o umask=0077 /dev/nvme0n1p1",
	} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("missing %q:\n%s", expected, joined)
		}
	}
	if strings.Contains(joined, "by-partlabel") || strings.Contains(joined, "nix-connect-root") {
		t.Fatalf("the layout still uses invented partition labels:\n%s", joined)
	}
}

func TestBootConfigLeavesTheLuksDeviceLineToRegenerateHardware(t *testing.T) {
	efi := DiskLayout{Encrypt: true, EFI: true}
	if config := efi.BootConfig(); config != "" {
		t.Fatalf("an EFI install added boot configuration: %q", config)
	}
	bios := DiskLayout{Encrypt: true, EFI: false}
	config := bios.BootConfig()
	if strings.Contains(config, `".device =`) || strings.Contains(config, "by-partlabel") {
		t.Fatalf("the LUKS device line is duplicated: %q", config)
	}
	for _, expected := range []string{"crypto_keyfile.bin", "enableCryptodisk", "keyFile"} {
		if !strings.Contains(config, expected) {
			t.Fatalf("missing %q in %q", expected, config)
		}
	}
}

func TestDiskLayoutBiosLuksAddsAKeyfile(t *testing.T) {
	runner := &diskRunner{}
	layout := DiskLayout{Device: "/dev/sda", EFI: false, Root: t.TempDir(), Encrypt: true, Passphrase: "secret"}
	if err := layout.Prepare(context.Background(), runner); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(runner.calls, "\n")
	for _, expected := range []string{"luksFormat", "luksConvertKey", "luksAddKey"} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("missing %q:\n%s", expected, joined)
		}
	}
}

func TestDiskLayoutSwapIsCreatedBeforeTheRootPartition(t *testing.T) {
	runner := &diskRunner{}
	layout := DiskLayout{Device: "/dev/sda", EFI: true, Root: t.TempDir(), Swap: "small"}
	if err := layout.Prepare(context.Background(), runner); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(runner.calls, "\n")
	for _, expected := range []string{
		"--new=2:0:+2G --typecode=2:8200",
		"--new=3:0:0 --typecode=3:8300",
	} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("missing %q:\n%s", expected, joined)
		}
	}
	swapIndex := strings.Index(joined, "--new=2:0:+2G")
	rootIndex := strings.Index(joined, "--new=3:0:0")
	if swapIndex == -1 || rootIndex == -1 || swapIndex > rootIndex {
		t.Fatalf("the root partition was not created last:\n%s", joined)
	}
}

func TestDiskLayoutBtrfsCreatesSubvolumes(t *testing.T) {
	runner := &diskRunner{}
	root := t.TempDir()
	layout := DiskLayout{Device: "/dev/sda", EFI: true, Root: root, FileSystem: "btrfs"}
	if err := layout.Prepare(context.Background(), runner); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(runner.calls, "\n")
	for _, expected := range []string{
		"mkfs.btrfs -f -L nixos",
		"btrfs subvolume create",
		"mount -o subvol=@ /dev/sda2",
		"mount -o subvol=@home",
		"mount -o subvol=@nix",
	} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("missing %q:\n%s", expected, joined)
		}
	}
}

func TestDiskLayoutBiosUsesNoEsp(t *testing.T) {
	runner := &diskRunner{}
	layout := DiskLayout{Device: "/dev/sda", EFI: false, Root: t.TempDir()}
	if err := layout.Prepare(context.Background(), runner); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(runner.calls, "\n")
	if !strings.Contains(joined, "--typecode=1:EF02") {
		t.Fatalf("missing the BIOS boot partition:\n%s", joined)
	}
	if strings.Contains(joined, "mkfs.fat") || strings.Contains(joined, "nix-connect") {
		t.Fatalf("the BIOS layout created an ESP:\n%s", joined)
	}
}
