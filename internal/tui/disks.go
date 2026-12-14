package tui

import (
	"github.com/ojuny-project/nix-connect/internal/disks"
	"github.com/ojuny-project/nix-connect/internal/httpapi"
)

func eligibleDisks(devices []httpapi.Disk) []httpapi.Disk {
	return disks.Eligible(devices)
}

func diskLabel(disk httpapi.Disk) string {
	return disks.Label(disk)
}

func formatDiskSize(size uint64) string {
	return disks.FormatSize(size)
}

func homeDisks(devices []httpapi.Disk, targetDisk string) []httpapi.Disk {
	return disks.HomeDisks(devices, targetDisk)
}

func homePartitions(devices []httpapi.Disk, targetDisk string) []httpapi.Disk {
	return disks.HomePartitions(devices, targetDisk)
}

func partitionLabel(partition httpapi.Disk) string {
	return disks.PartitionLabel(partition)
}

func isLUKS(fileSystem string) bool {
	return disks.IsLUKS(fileSystem)
}
