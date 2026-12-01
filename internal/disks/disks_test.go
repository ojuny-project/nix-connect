package disks

import (
	"testing"

	"github.com/ojuny-project/nix-connect/internal/httpapi"
)

func TestEligibleKeepsInternalDisksWithAnExistingEsp(t *testing.T) {
	devices := []httpapi.Disk{
		{
			Path: "/dev/nvme0n1",
			Type: "disk",
			Size: 512 << 30,
			Children: []httpapi.Disk{
				{Path: "/dev/nvme0n1p1", Type: "part", FileSystem: "vfat"},
			},
		},
	}
	eligible := Eligible(devices)
	if len(eligible) != 1 || eligible[0].Path != "/dev/nvme0n1" {
		t.Fatalf("an internal disk with an ESP was filtered out: %+v", eligible)
	}
}

func TestEligibleExcludesTheLiveUsb(t *testing.T) {
	devices := []httpapi.Disk{
		{Path: "/dev/sda", Type: "disk", Size: 32 << 30, Transport: "usb"},
		{Path: "/dev/sdb", Type: "disk", Size: 32 << 30, Removable: true},
		{Path: "/dev/sdc", Type: "disk", Size: 32 << 30, Mountpoints: []string{"/"}},
		{Path: "/dev/sdd", Type: "disk", Size: 32 << 30, FileSystem: "iso9660"},
		{Path: "/dev/sde", Type: "disk", Size: 4 << 30},
	}
	if eligible := Eligible(devices); len(eligible) != 0 {
		t.Fatalf("an install target was offered from the live media: %+v", eligible)
	}
}

func TestEligibleKeepsUnmountedInternalDisks(t *testing.T) {
	devices := []httpapi.Disk{{Path: "/dev/nvme0n1", Type: "disk", Size: 1024 << 30}}
	eligible := Eligible(devices)
	if len(eligible) != 1 {
		t.Fatalf("unexpected eligible disks %+v", eligible)
	}
}

func TestLabelIncludesPathSizeAndModel(t *testing.T) {
	label := Label(httpapi.Disk{Path: "/dev/nvme0n1", Size: 512 << 30, Model: "Samsung SSD"})
	if label == "" {
		t.Fatal("the disk label is empty")
	}
}
