package deploy

import (
	"context"
	"strings"
	"testing"
)

type diskRunner struct {
	calls []string
}

func (r *diskRunner) Run(_ context.Context, _ string, _ []string, name string, args ...string) (string, error) {
	r.calls = append(r.calls, name+" "+strings.Join(args, " "))
	return "", nil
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
		"--change-name=2:nix-connect-root",
		"partprobe /dev/nvme0n1",
		"mkfs.ext4 -F -L nixos /dev/disk/by-partlabel/nix-connect-root",
		"mkfs.fat -F 32 -n EFI /dev/disk/by-partlabel/nix-connect-boot",
		"mount /dev/disk/by-partlabel/nix-connect-root",
		"mount /dev/disk/by-partlabel/nix-connect-boot",
	} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("missing %q:\n%s", expected, joined)
		}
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
		"mount -o subvol=@ /dev/disk/by-partlabel/nix-connect-root",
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
	if strings.Contains(joined, "mkfs.fat") || strings.Contains(joined, "nix-connect-boot") {
		t.Fatalf("the BIOS layout created an ESP:\n%s", joined)
	}
}
