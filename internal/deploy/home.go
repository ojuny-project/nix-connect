package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	HomeModeNone     = "none"
	HomeModeReformat = "reformat"
	HomeModeExisting = "existing"

	homeDirectory = "home"
	homeESPType   = "c12a7328-f81f-11d2-ba4b-00a0c93ec93b"
	homeMapper    = "crypthome"
)

var homeFileSystems = []string{"ext4", "btrfs", "xfs", "f2fs"}

// HomeLayout mirrors the second-drive /home step the Ojuny installers expose.
// Reformat destroys the selected whole disk and creates one Linux partition.
// Existing mounts a partition without formatting it. Encryption is optional;
// an existing LUKS partition is detected and opened with the passphrase.
type HomeLayout struct {
	Root           string
	Mode           string
	Disk           string
	Partition      string
	FileSystem     string
	TargetDisk     string
	Encrypt        bool
	Passphrase     string
	RootEncrypt    bool
	RootPassphrase string
	// Devices is the block-device tree used to validate the selection. When it
	// is nil, Prepare reads the local tree with lsblk.
	Devices []HomeDevice
	// deviceTimeout bounds the wait for a new partition node. Tests set it
	// smaller; production uses the ten-second default.
	deviceTimeout time.Duration
}

// HomeDevice is one lsblk record. The JSON tags match the listing the local
// block-device scan uses.
type HomeDevice struct {
	Name        string       `json:"name"`
	Path        string       `json:"path"`
	Size        uint64       `json:"size"`
	Type        string       `json:"type"`
	FileSystem  string       `json:"fstype"`
	Transport   string       `json:"tran"`
	Removable   bool         `json:"rm"`
	ReadOnly    bool         `json:"ro"`
	Mountpoints []string     `json:"mountpoints"`
	Model       string       `json:"model"`
	PartType    string       `json:"parttype"`
	Children    []HomeDevice `json:"children"`
}

// HomeMount is the device and mount point a prepared home layout uses. Source
// is the whole disk for reformat and the partition for existing. For LUKS,
// Device is the mapper device, Mapper is the mapper name and ParentUUID is the
// UUID of the underlying LUKS container.
type HomeMount struct {
	Mode       string
	Source     string
	Device     string
	FileSystem string
	Mountpoint string
	Encrypted  bool
	Mapper     string
	ParentUUID string
}

func mapperDevice(mapper string) string {
	if mapper == "" {
		mapper = homeMapper
	}
	return filepath.Join("/dev/mapper", mapper)
}

func (layout HomeLayout) root() string {
	if layout.Root == "" {
		return "/mnt"
	}
	return layout.Root
}

func (layout HomeLayout) mountpoint() string {
	return filepath.Join(layout.root(), homeDirectory)
}

func (layout HomeLayout) mode() string {
	switch layout.Mode {
	case "", HomeModeNone:
		return HomeModeNone
	default:
		return layout.Mode
	}
}

func (layout HomeLayout) fileSystem() (string, error) {
	fileSystem := strings.ToLower(strings.TrimSpace(layout.FileSystem))
	if fileSystem == "" {
		return "", errors.New("deploy: reformat requires a filesystem")
	}
	if !supportedHomeFileSystem(fileSystem) {
		return "", fmt.Errorf("deploy: home filesystem must be %s", strings.Join(homeFileSystems, ", "))
	}
	return fileSystem, nil
}

// sharedRootPassphrase reports whether root encryption supplies a passphrase
// that the home layout can reuse. Root encryption is enabled only when both
// Encrypt and DiskPassphrase are set.
func (layout HomeLayout) sharedRootPassphrase() (string, bool) {
	if layout.RootEncrypt && layout.RootPassphrase != "" {
		return layout.RootPassphrase, true
	}
	return "", false
}

func (layout HomeLayout) reformatPassphrase() (string, error) {
	if !layout.Encrypt {
		return "", nil
	}
	if root, ok := layout.sharedRootPassphrase(); ok {
		return root, nil
	}
	if layout.Passphrase == "" {
		return "", errors.New("deploy: an encryption passphrase is required")
	}
	return layout.Passphrase, nil
}

func (layout HomeLayout) existingLUKSPassphrase() (string, error) {
	if layout.Passphrase != "" {
		return layout.Passphrase, nil
	}
	if root, ok := layout.sharedRootPassphrase(); ok {
		return root, nil
	}
	return "", errors.New("deploy: an encryption passphrase is required")
}

// Validate reports whether the current layout can be prepared with the block
// devices it sees. It does not change the disks.
func (layout HomeLayout) Validate(ctx context.Context, runner Runner) error {
	_, err := layout.resolve(ctx, runner)
	return err
}

// Prepare formats or mounts the selected /home device. It returns the mount it
// established so the caller can normalize the user directory and unmount it
// after the install.
func (layout HomeLayout) Prepare(ctx context.Context, runner Runner) (HomeMount, error) {
	mount, err := layout.resolve(ctx, runner)
	if err != nil {
		return HomeMount{}, err
	}
	if mount.Mode == HomeModeNone {
		return mount, nil
	}
	if err := os.MkdirAll(mount.Mountpoint, 0o755); err != nil {
		return HomeMount{}, err
	}
	switch mount.Mode {
	case HomeModeReformat:
		if err := layout.reformat(ctx, runner, &mount); err != nil {
			return HomeMount{}, err
		}
	case HomeModeExisting:
		if mount.Encrypted {
			passphrase, err := layout.existingLUKSPassphrase()
			if err != nil {
				return HomeMount{}, err
			}
			if err := layout.openMapper(ctx, runner, mount.Source, mount.Mapper, passphrase); err != nil {
				return HomeMount{}, err
			}
			if root, shared := layout.sharedRootPassphrase(); shared && layout.Passphrase != "" && layout.Passphrase != root {
				if err := addRootHomeKey(ctx, runner, mount.Source, passphrase, root); err != nil {
					_ = layout.closeMapper(ctx, runner, mount.Mapper)
					return HomeMount{}, err
				}
			}
			fileSystem, err := innerHomeFileSystem(ctx, runner, mount.Device)
			if err != nil {
				_ = layout.closeMapper(ctx, runner, mount.Mapper)
				return HomeMount{}, err
			}
			mount.FileSystem = fileSystem
		}
		if output, err := runner.Run(ctx, "", nil, "mount", "-t", mount.FileSystem, mount.Device, mount.Mountpoint); err != nil {
			if mount.Encrypted {
				_ = layout.closeMapper(ctx, runner, mount.Mapper)
			}
			return HomeMount{}, fmt.Errorf("deploy: mount home: %w: %s", err, output)
		}
	}
	return mount, nil
}

// Normalize makes the primary user's home deterministic. It ignores
// lost+found and hidden directories, uses a matching directory, renames a
// single differing directory, or creates the directory when /home is empty.
func (layout HomeLayout) Normalize(ctx context.Context, runner Runner, username string) error {
	switch layout.mode() {
	case HomeModeNone:
		return nil
	case HomeModeReformat, HomeModeExisting:
	default:
		return errors.New("deploy: home mode must be none, reformat or existing")
	}
	username = strings.TrimSpace(username)
	if username == "" {
		return errors.New("deploy: a user name is required to normalize /home")
	}
	home := layout.mountpoint()
	if err := os.MkdirAll(home, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(home)
	if err != nil {
		return err
	}
	directories := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if name == "lost+found" || strings.HasPrefix(name, ".") {
			continue
		}
		directories = append(directories, name)
	}
	target := filepath.Join(home, username)
	switch {
	case containsString(directories, username):
	case len(directories) == 0:
		if err := os.MkdirAll(target, 0o700); err != nil {
			return err
		}
	case len(directories) == 1:
		if err := os.Rename(filepath.Join(home, directories[0]), target); err != nil {
			return err
		}
	default:
		return fmt.Errorf("deploy: existing /home has multiple user directories and none matches %s: %s",
			username, strings.Join(directories, ", "))
	}
	if err := os.Chmod(target, 0o700); err != nil {
		return err
	}
	if output, err := runner.Run(ctx, "", nil, "chown", "-R", "1000:100", target); err != nil {
		return fmt.Errorf("deploy: chown home: %w: %s", err, output)
	}
	return nil
}

// Unmount removes the /home mount when it is mounted and closes the LUKS
// mapper the layout opened.
func (layout HomeLayout) Unmount(ctx context.Context, runner Runner, mount HomeMount) error {
	switch layout.mode() {
	case HomeModeNone:
		return nil
	case HomeModeReformat, HomeModeExisting:
	default:
		return errors.New("deploy: home mode must be none, reformat or existing")
	}
	home := layout.mountpoint()
	if _, err := runner.Run(ctx, "", nil, "mountpoint", "-q", home); err == nil {
		if output, err := runner.Run(ctx, "", nil, "umount", home); err != nil {
			return fmt.Errorf("deploy: umount home: %w: %s", err, output)
		}
	}
	if mount.Encrypted {
		if err := layout.closeMapper(ctx, runner, mount.Mapper); err != nil {
			return err
		}
	}
	return nil
}

func (layout HomeLayout) resolve(ctx context.Context, runner Runner) (HomeMount, error) {
	switch layout.mode() {
	case HomeModeNone:
		return HomeMount{Mode: HomeModeNone}, nil
	case HomeModeReformat:
		fileSystem, err := layout.fileSystem()
		if err != nil {
			return HomeMount{}, err
		}
		if layout.Encrypt {
			if _, err := layout.reformatPassphrase(); err != nil {
				return HomeMount{}, err
			}
		}
		devices, err := layout.blockDevices(ctx, runner)
		if err != nil {
			return HomeMount{}, err
		}
		disk, err := layout.reformatDisk(devices)
		if err != nil {
			return HomeMount{}, err
		}
		mount := HomeMount{
			Mode:       HomeModeReformat,
			Source:     disk.Path,
			Device:     partitionDevice(disk.Path, 1),
			FileSystem: fileSystem,
			Mountpoint: layout.mountpoint(),
			Encrypted:  layout.Encrypt,
		}
		if mount.Encrypted {
			mount.Mapper = homeMapper
			mount.Device = mapperDevice(mount.Mapper)
		}
		return mount, nil
	case HomeModeExisting:
		devices, err := layout.blockDevices(ctx, runner)
		if err != nil {
			return HomeMount{}, err
		}
		partition, err := layout.existingPartition(devices)
		if err != nil {
			return HomeMount{}, err
		}
		return layout.existingMount(ctx, runner, partition)
	default:
		return HomeMount{}, errors.New("deploy: home mode must be none, reformat or existing")
	}
}

func (layout HomeLayout) reformatDisk(devices []HomeDevice) (HomeDevice, error) {
	if strings.TrimSpace(layout.Disk) == "" {
		return HomeDevice{}, errors.New("deploy: reformat requires a whole disk")
	}
	disk, _, found := locateHomeDevice(devices, layout.Disk)
	if !found {
		return HomeDevice{}, fmt.Errorf("deploy: home disk %s was not found", layout.Disk)
	}
	if disk.Type != "disk" {
		return HomeDevice{}, errors.New("deploy: reformat requires a whole disk")
	}
	if sameDevice(disk.Path, layout.TargetDisk) {
		return HomeDevice{}, errors.New("deploy: refusing to use the root disk as /home")
	}
	if isLiveMedium(disk) {
		return HomeDevice{}, errors.New("deploy: refusing to use the live install medium as /home")
	}
	if disk.Removable || strings.EqualFold(disk.Transport, "usb") {
		return HomeDevice{}, errors.New("deploy: refusing to use removable or USB media as /home")
	}
	if disk.ReadOnly {
		return HomeDevice{}, errors.New("deploy: refusing to use a read-only disk as /home")
	}
	if deviceMounted(disk) {
		return HomeDevice{}, errors.New("deploy: refusing to use a mounted device as /home")
	}
	return disk, nil
}

func (layout HomeLayout) existingPartition(devices []HomeDevice) (HomeDevice, error) {
	if strings.TrimSpace(layout.Partition) == "" {
		return HomeDevice{}, errors.New("deploy: existing home requires a partition")
	}
	partition, parent, found := locateHomeDevice(devices, layout.Partition)
	if !found {
		return HomeDevice{}, fmt.Errorf("deploy: home partition %s was not found", layout.Partition)
	}
	if partition.Type != "part" {
		return HomeDevice{}, errors.New("deploy: existing home requires a partition")
	}
	if sameDevice(parent.Path, layout.TargetDisk) {
		return HomeDevice{}, errors.New("deploy: refusing to use the root disk as /home")
	}
	if isLiveMedium(parent) || isLiveMedium(partition) {
		return HomeDevice{}, errors.New("deploy: refusing to use the live install medium as /home")
	}
	if parent.Removable || strings.EqualFold(parent.Transport, "usb") || partition.Removable {
		return HomeDevice{}, errors.New("deploy: refusing to use removable or USB media as /home")
	}
	if parent.ReadOnly || partition.ReadOnly {
		return HomeDevice{}, errors.New("deploy: refusing to use a read-only device as /home")
	}
	if isHomeESP(partition) {
		return HomeDevice{}, errors.New("deploy: refusing to use the EFI system partition as /home")
	}
	if deviceMounted(partition) {
		return HomeDevice{}, errors.New("deploy: refusing to use a mounted device as /home")
	}
	return partition, nil
}

func (layout HomeLayout) existingMount(ctx context.Context, runner Runner, partition HomeDevice) (HomeMount, error) {
	mount := HomeMount{
		Mode:       HomeModeExisting,
		Source:     partition.Path,
		Device:     partition.Path,
		Mountpoint: layout.mountpoint(),
	}
	fileSystem, err := blkidHomeValue(ctx, runner, "TYPE", partition.Path)
	if err != nil {
		return HomeMount{}, err
	}
	fileSystem = strings.ToLower(fileSystem)
	switch {
	case strings.EqualFold(fileSystem, "crypto_luks"):
		if _, err := layout.existingLUKSPassphrase(); err != nil {
			return HomeMount{}, err
		}
		parentUUID, err := blkidHomeValue(ctx, runner, "UUID", partition.Path)
		if err != nil {
			return HomeMount{}, err
		}
		if parentUUID == "" {
			return HomeMount{}, fmt.Errorf("deploy: could not read the UUID of %s", partition.Path)
		}
		mount.Encrypted = true
		mount.Mapper = homeMapper
		mount.Device = mapperDevice(mount.Mapper)
		mount.ParentUUID = parentUUID
	case supportedHomeFileSystem(fileSystem):
		mount.FileSystem = fileSystem
	default:
		return HomeMount{}, errors.New("deploy: existing /home must be ext4, btrfs, xfs, f2fs or LUKS")
	}
	return mount, nil
}

func innerHomeFileSystem(ctx context.Context, runner Runner, device string) (string, error) {
	fileSystem, err := blkidHomeValue(ctx, runner, "TYPE", device)
	if err != nil {
		return "", err
	}
	fileSystem = strings.ToLower(fileSystem)
	if !supportedHomeFileSystem(fileSystem) {
		return "", errors.New("deploy: the LUKS /home must contain ext4, btrfs, xfs or f2fs")
	}
	return fileSystem, nil
}

func blkidHomeValue(ctx context.Context, runner Runner, selector, device string) (string, error) {
	output, err := runner.Run(ctx, "", nil, "blkid", "-s", selector, "-o", "value", device)
	if err != nil {
		return "", fmt.Errorf("deploy: blkid %s: %w: %s", device, err, output)
	}
	return strings.TrimSpace(output), nil
}

func (layout HomeLayout) openMapper(ctx context.Context, runner Runner, device, mapper, passphrase string) error {
	if passphrase == "" {
		return errors.New("deploy: an encryption passphrase is required")
	}
	if mapper == "" {
		mapper = homeMapper
	}
	if output, err := RunInput(ctx, runner, strings.NewReader(passphrase), "cryptsetup", "open", "--key-file", "-", device, mapper); err != nil {
		return fmt.Errorf("deploy: cryptsetup open: %w: %s", err, output)
	}
	return nil
}

// addRootHomeKey adds the root passphrase as a second keyslot to an existing
// LUKS home container. The root passphrase is written to a temporary mode-0600
// file and removed immediately; the existing home passphrase stays on stdin.
func addRootHomeKey(ctx context.Context, runner Runner, device, existingPassphrase, rootPassphrase string) error {
	file, err := os.CreateTemp("", "nix-connect-home-key-*")
	if err != nil {
		return fmt.Errorf("deploy: create temporary home key file: %w", err)
	}
	name := file.Name()
	defer os.Remove(name)
	if err := file.Chmod(0o600); err != nil {
		_ = file.Close()
		return fmt.Errorf("deploy: chmod temporary home key file: %w", err)
	}
	if _, err := file.WriteString(rootPassphrase); err != nil {
		_ = file.Close()
		return fmt.Errorf("deploy: write temporary home key file: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("deploy: close temporary home key file: %w", err)
	}
	output, err := RunInput(ctx, runner, strings.NewReader(existingPassphrase), "cryptsetup", "luksAddKey", "--key-file", "-", device, name)
	if err != nil {
		return fmt.Errorf("deploy: cryptsetup luksAddKey: %w: %s", err, output)
	}
	if err := os.Remove(name); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("deploy: remove temporary home key file: %w", err)
	}
	return nil
}

func (layout HomeLayout) closeMapper(ctx context.Context, runner Runner, mapper string) error {
	if mapper == "" {
		mapper = homeMapper
	}
	if output, err := runner.Run(ctx, "", nil, "cryptsetup", "close", mapper); err != nil {
		return fmt.Errorf("deploy: cryptsetup close: %w: %s", err, output)
	}
	return nil
}

func (layout HomeLayout) reformat(ctx context.Context, runner Runner, mount *HomeMount) error {
	commands := [][]string{
		{"sgdisk", "--zap-all", mount.Source},
		{"sgdisk", "--new=1:0:0", "--typecode=1:8300", mount.Source},
		{"partprobe", mount.Source},
	}
	for _, command := range commands {
		if output, err := runner.Run(ctx, "", nil, command[0], command[1:]...); err != nil {
			return fmt.Errorf("deploy: %s: %w: %s", command[0], err, output)
		}
	}
	// partprobe updates the kernel, but udev may still be creating nodes.
	_, _ = runner.Run(ctx, "", nil, "udevadm", "settle", "--timeout=10")
	timeout := layout.deviceTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	partition := partitionDevice(mount.Source, 1)
	if err := waitForHomeDevice(partition, timeout); err != nil {
		return err
	}
	if mount.Encrypted {
		passphrase, err := layout.reformatPassphrase()
		if err != nil {
			return err
		}
		if output, err := RunInput(ctx, runner, strings.NewReader(passphrase), "cryptsetup", "luksFormat", "--type", "luks2", "--batch-mode", "--key-file", "-", partition); err != nil {
			return fmt.Errorf("deploy: cryptsetup luksFormat: %w: %s", err, output)
		}
		parentUUID, err := blkidHomeValue(ctx, runner, "UUID", partition)
		if err != nil {
			return err
		}
		if parentUUID == "" {
			return fmt.Errorf("deploy: could not read the UUID of %s", partition)
		}
		mount.ParentUUID = parentUUID
		if err := layout.openMapper(ctx, runner, partition, mount.Mapper, passphrase); err != nil {
			return err
		}
	}
	format := []string{"mkfs." + mount.FileSystem}
	switch mount.FileSystem {
	case "ext4":
		format = append(format, "-F", "-L", "home")
	case "btrfs", "xfs":
		format = append(format, "-f", "-L", "home")
	case "f2fs":
		format = append(format, "-f", "-l", "home")
	}
	format = append(format, mount.Device)
	if output, err := runner.Run(ctx, "", nil, format[0], format[1:]...); err != nil {
		if mount.Encrypted {
			_ = layout.closeMapper(ctx, runner, mount.Mapper)
		}
		return fmt.Errorf("deploy: %s: %w: %s", format[0], err, output)
	}
	if output, err := runner.Run(ctx, "", nil, "mount", mount.Device, mount.Mountpoint); err != nil {
		if mount.Encrypted {
			_ = layout.closeMapper(ctx, runner, mount.Mapper)
		}
		return fmt.Errorf("deploy: mount home: %w: %s", err, output)
	}
	return nil
}

func (layout HomeLayout) blockDevices(ctx context.Context, runner Runner) ([]HomeDevice, error) {
	if layout.Devices != nil {
		return layout.Devices, nil
	}
	return listHomeDevices(ctx, runner)
}

func listHomeDevices(ctx context.Context, runner Runner) ([]HomeDevice, error) {
	output, err := runner.Run(ctx, "", nil, "lsblk", "-J", "-b", "-o",
		"NAME,PATH,SIZE,TYPE,FSTYPE,TRAN,RM,RO,MOUNTPOINTS,MODEL,PARTTYPE")
	if err != nil {
		return nil, fmt.Errorf("deploy: list block devices: %w: %s", err, output)
	}
	if index := strings.IndexByte(output, '{'); index > 0 {
		// lsblk can print a warning before the JSON object.
		output = output[index:]
	}
	var listing struct {
		BlockDevices []HomeDevice `json:"blockdevices"`
	}
	if err := json.Unmarshal([]byte(output), &listing); err != nil {
		return nil, fmt.Errorf("deploy: parse block devices: %w", err)
	}
	return listing.BlockDevices, nil
}

func waitForHomeDevice(path string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		if _, err := os.Stat(path); err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("deploy: partition %s did not appear", path)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func locateHomeDevice(devices []HomeDevice, path string) (HomeDevice, HomeDevice, bool) {
	for _, device := range devices {
		if homeDeviceMatches(device, path) {
			return device, HomeDevice{}, true
		}
		if found, parent, ok := locateHomeChild(device.Children, path, device); ok {
			return found, parent, true
		}
	}
	return HomeDevice{}, HomeDevice{}, false
}

func locateHomeChild(children []HomeDevice, path string, parent HomeDevice) (HomeDevice, HomeDevice, bool) {
	for _, child := range children {
		if homeDeviceMatches(child, path) {
			return child, parent, true
		}
		if found, direct, ok := locateHomeChild(child.Children, path, child); ok {
			return found, direct, true
		}
	}
	return HomeDevice{}, HomeDevice{}, false
}

func homeDeviceMatches(device HomeDevice, path string) bool {
	return sameDevice(device.Path, path) || sameDevice(device.Name, path)
}

func sameDevice(left, right string) bool {
	if left == "" || right == "" {
		return false
	}
	if resolved, err := filepath.EvalSymlinks(left); err == nil {
		left = resolved
	}
	if resolved, err := filepath.EvalSymlinks(right); err == nil {
		right = resolved
	}
	return filepath.Clean(left) == filepath.Clean(right)
}

func deviceMounted(device HomeDevice) bool {
	for _, mountpoint := range device.Mountpoints {
		if strings.TrimSpace(mountpoint) != "" {
			return true
		}
	}
	for _, child := range device.Children {
		if deviceMounted(child) {
			return true
		}
	}
	return false
}

func isLiveMedium(device HomeDevice) bool {
	if hasDeviceFileSystem(device, "iso9660") || hasDeviceFileSystem(device, "squashfs") {
		return true
	}
	return false
}

func hasDeviceFileSystem(device HomeDevice, fileSystem string) bool {
	if strings.EqualFold(device.FileSystem, fileSystem) {
		return true
	}
	for _, child := range device.Children {
		if hasDeviceFileSystem(child, fileSystem) {
			return true
		}
	}
	return false
}

func isHomeESP(partition HomeDevice) bool {
	if strings.EqualFold(strings.TrimSpace(partition.PartType), homeESPType) {
		return true
	}
	for _, mountpoint := range partition.Mountpoints {
		switch strings.TrimSpace(mountpoint) {
		case "/boot", "/boot/efi", "/efi":
			return true
		}
	}
	return false
}

func supportedHomeFileSystem(fileSystem string) bool {
	for _, supported := range homeFileSystems {
		if strings.EqualFold(fileSystem, supported) {
			return true
		}
	}
	return false
}

func containsString(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}
