package disks

import (
	"fmt"
	"strings"

	"github.com/ojuny-project/nix-connect/internal/httpapi"
)

// MinimumSize is the smallest whole disk offered as an install target.
const MinimumSize = 8 << 30

// Eligible removes disks an install must not touch: partitions, removable or
// read-only media, USB sticks, small devices, mounted devices and devices that
// carry the live image's own filesystems.
func Eligible(devices []httpapi.Disk) []httpapi.Disk {
	eligible := make([]httpapi.Disk, 0, len(devices))
	for _, disk := range devices {
		if disk.Type != "disk" || disk.Removable || disk.ReadOnly {
			continue
		}
		if strings.EqualFold(disk.Transport, "usb") {
			continue
		}
		if disk.Size < MinimumSize {
			continue
		}
		if mounted(disk) {
			continue
		}
		if hasFileSystem(disk, "iso9660") ||
			hasFileSystem(disk, "squashfs") {
			continue
		}
		eligible = append(eligible, disk)
	}
	return eligible
}

func mounted(disk httpapi.Disk) bool {
	if len(disk.Mountpoints) > 0 {
		return true
	}
	for _, child := range disk.Children {
		if mounted(child) {
			return true
		}
	}
	return false
}

func hasFileSystem(disk httpapi.Disk, fileSystem string) bool {
	if strings.EqualFold(disk.FileSystem, fileSystem) {
		return true
	}
	for _, child := range disk.Children {
		if hasFileSystem(child, fileSystem) {
			return true
		}
	}
	return false
}

// Label is the text shown for a disk in a picker.
func Label(disk httpapi.Disk) string {
	label := disk.Path + "  " + FormatSize(disk.Size)
	if disk.Model != "" {
		label += "  " + disk.Model
	}
	return label
}

// HomeFileSystems are the filesystems the second-drive /home step can create
// and mount inside a plain or LUKS partition.
var HomeFileSystems = []string{"ext4", "btrfs", "xfs", "f2fs"}

// IsHomeFileSystem reports whether a filesystem can hold the installed user's
// home. vfat and NTFS are excluded because they cannot carry POSIX ownership.
func IsHomeFileSystem(fileSystem string) bool {
	for _, supported := range HomeFileSystems {
		if strings.EqualFold(fileSystem, supported) {
			return true
		}
	}
	return false
}

// IsExistingHomeFileSystem reports whether an existing partition can be used as
// /home. A LUKS container is accepted because its inner filesystem is checked
// after the mapper is opened.
func IsExistingHomeFileSystem(fileSystem string) bool {
	return IsHomeFileSystem(fileSystem) || strings.EqualFold(fileSystem, "crypto_LUKS")
}

// IsLUKS reports whether the filesystem marker is a LUKS container.
func IsLUKS(fileSystem string) bool {
	return strings.EqualFold(fileSystem, "crypto_LUKS")
}

// PartitionFileSystem returns the filesystem reported for a partition path.
func PartitionFileSystem(devices []httpapi.Disk, path string) string {
	for _, disk := range devices {
		for _, partition := range disk.Children {
			if samePath(partition.Path, path) {
				return partition.FileSystem
			}
		}
	}
	return ""
}

// HomeDisks lists the whole disks available for a reformatted /home. It applies
// the install target filters and excludes the selected target disk.
func HomeDisks(devices []httpapi.Disk, targetDisk string) []httpapi.Disk {
	eligible := Eligible(devices)
	result := make([]httpapi.Disk, 0, len(eligible))
	for _, disk := range eligible {
		if samePath(disk.Path, targetDisk) {
			continue
		}
		result = append(result, disk)
	}
	return result
}

// HomePartitions lists the existing partitions that can be used as /home. The
// target disk and its partitions, the live medium, mounted partitions, ESPs and
// unsupported filesystems are excluded. Plain supported filesystems and LUKS
// containers are offered.
func HomePartitions(devices []httpapi.Disk, targetDisk string) []httpapi.Disk {
	result := make([]httpapi.Disk, 0, len(devices))
	for _, disk := range devices {
		if disk.Type != "disk" || samePath(disk.Path, targetDisk) {
			continue
		}
		if disk.Removable || disk.ReadOnly || strings.EqualFold(disk.Transport, "usb") {
			continue
		}
		if hasFileSystem(disk, "iso9660") || hasFileSystem(disk, "squashfs") {
			continue
		}
		for _, partition := range disk.Children {
			if partition.Type != "part" || mountedPartition(partition) {
				continue
			}
			if !IsExistingHomeFileSystem(partition.FileSystem) || isESP(partition) {
				continue
			}
			result = append(result, partition)
		}
	}
	return result
}

// PartitionLabel is the text shown for an existing partition in a picker.
func PartitionLabel(partition httpapi.Disk) string {
	label := partition.Path + "  " + FormatSize(partition.Size)
	if partition.FileSystem != "" {
		label += "  " + partition.FileSystem
	}
	return label
}

func isESP(partition httpapi.Disk) bool {
	for _, mountpoint := range partition.Mountpoints {
		switch strings.TrimSpace(mountpoint) {
		case "/boot", "/boot/efi", "/efi":
			return true
		}
	}
	return strings.EqualFold(partition.FileSystem, "vfat")
}

func mountedPartition(partition httpapi.Disk) bool {
	for _, mountpoint := range partition.Mountpoints {
		if strings.TrimSpace(mountpoint) != "" {
			return true
		}
	}
	return false
}

func samePath(left, right string) bool {
	return left != "" && right != "" && strings.TrimSpace(left) == strings.TrimSpace(right)
}

func FormatSize(size uint64) string {
	const gibibyte = 1 << 30
	if size >= gibibyte {
		return fmt.Sprintf("%.1f GiB", float64(size)/float64(gibibyte))
	}
	const mebibyte = 1 << 20
	return fmt.Sprintf("%.0f MiB", float64(size)/float64(mebibyte))
}
