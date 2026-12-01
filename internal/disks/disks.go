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

func FormatSize(size uint64) string {
	const gibibyte = 1 << 30
	if size >= gibibyte {
		return fmt.Sprintf("%.1f GiB", float64(size)/float64(gibibyte))
	}
	const mebibyte = 1 << 20
	return fmt.Sprintf("%.0f MiB", float64(size)/float64(mebibyte))
}
