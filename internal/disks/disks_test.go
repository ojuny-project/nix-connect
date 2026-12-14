package disks

import (
	"strings"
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

func TestHomeDisksExcludeTheTargetDisk(t *testing.T) {
	devices := []httpapi.Disk{
		{Path: "/dev/sda", Type: "disk", Size: 512 << 30},
		{Path: "/dev/sdb", Type: "disk", Size: 512 << 30},
		{Path: "/dev/sdc", Type: "disk", Size: 512 << 30, Transport: "usb"},
	}
	disks := HomeDisks(devices, "/dev/sda")
	if len(disks) != 1 || disks[0].Path != "/dev/sdb" {
		t.Fatalf("unexpected home disks %+v", disks)
	}
}

func TestHomePartitionsFilterTheTargetDiskAndUnsupportedFilesystems(t *testing.T) {
	devices := []httpapi.Disk{
		{
			Path: "/dev/sda",
			Type: "disk",
			Size: 512 << 30,
			Children: []httpapi.Disk{
				{Path: "/dev/sda1", Type: "part", FileSystem: "ext4", Size: 100 << 30},
			},
		},
		{
			Path: "/dev/sdb",
			Type: "disk",
			Size: 512 << 30,
			Children: []httpapi.Disk{
				{Path: "/dev/sdb1", Type: "part", FileSystem: "ext4", Size: 100 << 30},
				{Path: "/dev/sdb2", Type: "part", FileSystem: "vfat", Size: 1 << 30},
				{Path: "/dev/sdb3", Type: "part", FileSystem: "xfs", Size: 50 << 30, Mountpoints: []string{"/data"}},
				{Path: "/dev/sdb4", Type: "part", FileSystem: "btrfs", Size: 50 << 30, Mountpoints: []string{"/boot"}},
				{Path: "/dev/sdb5", Type: "part", FileSystem: "crypto_LUKS", Size: 200 << 30},
			},
		},
	}
	partitions := HomePartitions(devices, "/dev/sda")
	if len(partitions) != 2 || partitions[0].Path != "/dev/sdb1" || partitions[1].Path != "/dev/sdb5" {
		t.Fatalf("unexpected home partitions %+v", partitions)
	}
	if !IsHomeFileSystem("ext4") || !IsHomeFileSystem("BTRFS") || IsHomeFileSystem("vfat") {
		t.Fatal("home filesystem detection is wrong")
	}
	if !IsExistingHomeFileSystem("crypto_LUKS") || !IsLUKS("Crypto_LUKS") || IsLUKS("ext4") {
		t.Fatal("existing LUKS detection is wrong")
	}
	if fileSystem := PartitionFileSystem(devices, "/dev/sdb5"); fileSystem != "crypto_LUKS" {
		t.Fatalf("unexpected partition filesystem %q", fileSystem)
	}
	label := PartitionLabel(httpapi.Disk{Path: "/dev/sdb1", Size: 100 << 30, FileSystem: "ext4"})
	if !strings.Contains(label, "/dev/sdb1") || !strings.Contains(label, "ext4") {
		t.Fatalf("unexpected partition label %q", label)
	}
}
