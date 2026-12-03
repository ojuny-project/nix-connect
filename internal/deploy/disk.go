package deploy

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// DiskLayout mirrors the choices the Ojuny Calamares partition module exposes:
// one ESP or BIOS boot partition, one root partition, an optional swap
// partition and an optional LUKS2 root. The defaults match partition.conf.
type DiskLayout struct {
	Device     string
	EFI        bool
	Root       string
	FileSystem string
	Swap       string
	ESPSize    string
	Encrypt    bool
	Passphrase string
}

const luksMapper = "cryptroot"

// partitionDevice returns the kernel device node for a partition. It avoids
// the udev-managed /dev/disk/by-partlabel links, which are created
// asynchronously after the partition table is rewritten.
func partitionDevice(disk string, index int) string {
	base := filepath.Base(disk)
	if base != "" && base[len(base)-1] >= '0' && base[len(base)-1] <= '9' {
		return fmt.Sprintf("%sp%d", disk, index)
	}
	return fmt.Sprintf("%s%d", disk, index)
}

func (l DiskLayout) fileSystem() string {
	switch l.FileSystem {
	case "", "ext4":
		return "ext4"
	case "btrfs", "xfs", "f2fs":
		return l.FileSystem
	}
	return "ext4"
}

func (l DiskLayout) swapChoice() string {
	switch l.Swap {
	case "small", "suspend":
		return l.Swap
	}
	return "none"
}

func (l DiskLayout) espSize() string {
	if l.ESPSize != "" {
		return l.ESPSize
	}
	return "4G"
}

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
	if l.EFI {
		bootType = "EF00"
		bootSize = "+" + l.espSize()
	}
	partitionArgs := []string{
		"--new=1:0:" + bootSize,
		"--typecode=1:" + bootType,
	}
	rootIndex := 2
	if l.swapChoice() != "none" {
		partitionArgs = append(partitionArgs,
			"--new=2:0:"+l.swapSize(),
			"--typecode=2:8200",
		)
		rootIndex = 3
	}
	// The root partition is created last because sgdisk assigns the remaining
	// space with 0:0. A later partition would have no free space left.
	partitionArgs = append(partitionArgs,
		fmt.Sprintf("--new=%d:0:0", rootIndex),
		fmt.Sprintf("--typecode=%d:8300", rootIndex),
	)
	partitionArgs = append(partitionArgs, l.Device)
	commands := [][]string{
		{"sgdisk", "--zap-all", l.Device},
		append([]string{"sgdisk"}, partitionArgs...),
		{"partprobe", l.Device},
	}
	for _, command := range commands {
		if output, err := runner.Run(ctx, "", nil, command[0], command[1:]...); err != nil {
			return fmt.Errorf("deploy: %s: %w: %s", command[0], err, output)
		}
	}
	// partprobe updates the kernel, but udev may still be creating nodes.
	// settle is best effort; the kernel partition nodes are what we use below.
	_, _ = runner.Run(ctx, "", nil, "udevadm", "settle", "--timeout=10")
	bootPartition := partitionDevice(l.Device, 1)
	rootPartition := partitionDevice(l.Device, rootIndex)
	rootDevice := rootPartition
	keyPath := ""
	if l.Encrypt {
		passphrase := l.Passphrase
		if passphrase == "" {
			return fmt.Errorf("deploy: an encryption passphrase is required")
		}
		keyFile, err := os.CreateTemp("", "nix-connect-luks-*")
		if err != nil {
			return err
		}
		keyPath = keyFile.Name()
		keyFile.Close()
		defer os.Remove(keyPath)
		if err := writeLuksKey(keyPath, passphrase); err != nil {
			return err
		}
		if output, err := runner.Run(ctx, "", nil, "cryptsetup", "luksFormat", "--type", "luks2", "--batch-mode", "--key-file", keyPath, rootDevice); err != nil {
			return fmt.Errorf("deploy: luksFormat: %w: %s", err, output)
		}
		if output, err := runner.Run(ctx, "", nil, "cryptsetup", "open", "--key-file", keyPath, rootDevice, luksMapper); err != nil {
			return fmt.Errorf("deploy: cryptsetup open: %w: %s", err, output)
		}
		rootDevice = "/dev/mapper/" + luksMapper
	}
	format := []string{"mkfs." + l.fileSystem()}
	switch l.fileSystem() {
	case "ext4":
		format = append(format, "-F", "-L", "nixos")
	case "btrfs":
		format = append(format, "-f", "-L", "nixos")
	case "xfs":
		format = append(format, "-f", "-L", "nixos")
	case "f2fs":
		format = append(format, "-f", "-l", "nixos")
	}
	format = append(format, rootDevice)
	if output, err := runner.Run(ctx, "", nil, format[0], format[1:]...); err != nil {
		return fmt.Errorf("deploy: %s: %w: %s", format[0], err, output)
	}
	if l.swapChoice() != "none" {
		swapDevice := partitionDevice(l.Device, 2)
		if output, err := runner.Run(ctx, "", nil, "mkswap", swapDevice); err != nil {
			return fmt.Errorf("deploy: mkswap: %w: %s", err, output)
		}
		if output, err := runner.Run(ctx, "", nil, "swapon", swapDevice); err != nil {
			return fmt.Errorf("deploy: swapon: %w: %s", err, output)
		}
	}
	if l.EFI {
		if output, err := runner.Run(ctx, "", nil, "mkfs.fat", "-F", "32", "-n", "EFI", bootPartition); err != nil {
			return fmt.Errorf("deploy: mkfs.fat: %w: %s", err, output)
		}
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	if l.fileSystem() == "btrfs" {
		if err := l.prepareBtrfs(ctx, runner, rootDevice, root); err != nil {
			return err
		}
	} else if output, err := runner.Run(ctx, "", nil, "mount", rootDevice, root); err != nil {
		return fmt.Errorf("deploy: mount root: %w: %s", err, output)
	}
	// BIOS has no separate unencrypted boot partition, so GRUB reads the
	// kernel from the encrypted root. Store a keyfile the initrd and GRUB can
	// both use, matching the Calamares extra boot configuration.
	if l.Encrypt && !l.EFI {
		if err := writeBootKeyfile(ctx, runner, root, rootPartition, keyPath); err != nil {
			return err
		}
	}
	if l.EFI {
		boot := filepath.Join(root, "boot")
		if err := os.MkdirAll(boot, 0o755); err != nil {
			return err
		}
		if output, err := runner.Run(ctx, "", nil, "mount", "-o", "umask=0077", bootPartition, boot); err != nil {
			return fmt.Errorf("deploy: mount boot: %w: %s", err, output)
		}
	}
	return nil
}

// prepareBtrfs creates the @, @home and @nix subvolumes the Calamares
// partition module creates, then mounts them so nixos-generate-config records
// the subvolume options.
func (l DiskLayout) prepareBtrfs(ctx context.Context, runner Runner, device, root string) error {
	steps := [][]string{
		{"mount", device, root},
		{"btrfs", "subvolume", "create", filepath.Join(root, "@"), filepath.Join(root, "@home"), filepath.Join(root, "@nix")},
		{"umount", root},
		{"mount", "-o", "subvol=@", device, root},
	}
	for _, step := range steps {
		if output, err := runner.Run(ctx, "", nil, step[0], step[1:]...); err != nil {
			return fmt.Errorf("deploy: %s: %w: %s", step[0], err, output)
		}
	}
	for _, name := range []string{"home", "nix"} {
		directory := filepath.Join(root, name)
		if err := os.MkdirAll(directory, 0o755); err != nil {
			return err
		}
		if output, err := runner.Run(ctx, "", nil, "mount", "-o", "subvol=@"+name, device, directory); err != nil {
			return fmt.Errorf("deploy: mount %s: %w: %s", name, err, output)
		}
	}
	return nil
}

func (l DiskLayout) swapSize() string {
	if l.swapChoice() == "suspend" {
		if size := memoryMiB(); size > 0 {
			return fmt.Sprintf("+%dM", size)
		}
		return "+16G"
	}
	return "+2G"
}

func memoryMiB() int {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "MemTotal:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return 0
		}
		var kiloBytes int
		if _, err := fmt.Sscanf(fields[1], "%d", &kiloBytes); err != nil {
			return 0
		}
		return kiloBytes / 1024
	}
	return 0
}

// BootConfig returns the extra boot module lines the installer needs. The
// LUKS device line itself is written by regenerate-hardware from the open
// mapper, so only the BIOS keyfile configuration is added here.
func (l DiskLayout) BootConfig() string {
	if !l.Encrypt || l.EFI {
		return ""
	}
	return strings.Join([]string{
		`boot.initrd.secrets."/boot/crypto_keyfile.bin" = null;`,
		`boot.loader.grub.enableCryptodisk = true;`,
		`boot.initrd.luks.devices."` + luksMapper + `".keyFile = "/boot/crypto_keyfile.bin";`,
	}, "\n")
}

// writeLuksKey stores the passphrase exactly as a person types it. A trailing
// newline would leave the stored key different from what the initrd prompt
// reads, so the installed system could never unlock its own disk.
func writeLuksKey(path, passphrase string) error {
	if err := os.WriteFile(path, []byte(passphrase), 0o600); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

func writeBootKeyfile(ctx context.Context, runner Runner, root, partition, passphraseFile string) error {
	boot := filepath.Join(root, "boot")
	if err := os.MkdirAll(boot, 0o755); err != nil {
		return err
	}
	keyfile := filepath.Join(boot, "crypto_keyfile.bin")
	steps := [][]string{
		{"dd", "bs=512", "count=4", "if=/dev/urandom", "of=" + keyfile, "iflag=fullblock"},
		{"chmod", "600", keyfile},
		{"cryptsetup", "luksConvertKey", "--hash", "sha256", "--pbkdf", "pbkdf2", "--key-file", passphraseFile, partition},
		{"cryptsetup", "luksAddKey", "--key-file", passphraseFile, partition, keyfile},
	}
	for _, step := range steps {
		if output, err := runner.Run(ctx, "", nil, step[0], step[1:]...); err != nil {
			return fmt.Errorf("deploy: %s: %w: %s", step[0], err, output)
		}
	}
	return nil
}
