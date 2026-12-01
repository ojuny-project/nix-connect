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
