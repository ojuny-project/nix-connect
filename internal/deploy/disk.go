package deploy

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

// PrepareDisk writes a simple GPT layout and mounts it at root. It is the
// non-disko path used by the standardized template installer: one ESP or BIOS
// boot partition and one ext4 root partition.
type DiskLayout struct {
	Device string
	EFI    bool
	Root   string
}

const (
	rootPartLabel = "nix-connect-root"
	bootPartLabel = "nix-connect-boot"
	biosPartLabel = "nix-connect-bios"
)

func (l DiskLayout) Prepare(ctx context.Context, runner Runner) error {
	if l.Device == "" {
		return fmt.Errorf("deploy: a disk device is required")
	}
	root := l.Root
	if root == "" {
		root = "/mnt"
	}
	bootType := "EF02"
	bootSize := "+1M"
	bootLabel := biosPartLabel
	if l.EFI {
		bootType = "EF00"
		bootSize = "+1G"
		bootLabel = bootPartLabel
	}
	commands := [][]string{
		{"sgdisk", "--zap-all", l.Device},
		{"sgdisk",
			"--new=1:0:" + bootSize,
			"--typecode=1:" + bootType,
			"--change-name=1:" + bootLabel,
			"--new=2:0:0",
			"--typecode=2:8300",
			"--change-name=2:" + rootPartLabel,
			l.Device,
		},
		{"partprobe", l.Device},
		{"mkfs.ext4", "-F", "-L", "nixos", "/dev/disk/by-partlabel/" + rootPartLabel},
	}
	if l.EFI {
		commands = append(commands,
			[]string{"mkfs.fat", "-F", "32", "-n", "BOOT", "/dev/disk/by-partlabel/" + bootPartLabel},
		)
	}
	for _, command := range commands {
		if output, err := runner.Run(ctx, "", nil, command[0], command[1:]...); err != nil {
			return fmt.Errorf("deploy: %s: %w: %s", command[0], err, output)
		}
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	if output, err := runner.Run(ctx, "", nil, "mount", "/dev/disk/by-partlabel/"+rootPartLabel, root); err != nil {
		return fmt.Errorf("deploy: mount root: %w: %s", err, output)
	}
	if l.EFI {
		boot := filepath.Join(root, "boot")
		if err := os.MkdirAll(boot, 0o755); err != nil {
			return err
		}
		if output, err := runner.Run(ctx, "", nil, "mount", "/dev/disk/by-partlabel/"+bootPartLabel, boot); err != nil {
			return fmt.Errorf("deploy: mount boot: %w: %s", err, output)
		}
	}
	return nil
}
