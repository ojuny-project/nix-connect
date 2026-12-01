package service

import (
	"os"
	"strings"
)

// ModelName returns a human-readable hardware name from DMI. The marketing
// version is preferred, then the product name, then the board name. QEMU is
// reported as QEMU instead of its generic "Standard PC" product name.
func ModelName() string {
	return modelFromDMI(
		dmiValue("sys_vendor"),
		dmiValue("product_name"),
		dmiValue("product_version"),
		dmiValue("board_name"),
	)
}

func modelFromDMI(vendor, product, version, board string) string {
	if strings.EqualFold(vendor, "QEMU") || strings.Contains(strings.ToUpper(product), "QEMU") {
		return "QEMU"
	}
	for _, candidate := range []string{version, product, board} {
		if meaningfulModel(candidate) {
			return candidate
		}
	}
	if meaningfulModel(vendor) {
		return vendor
	}
	return ""
}

func dmiValue(name string) string {
	data, err := os.ReadFile("/sys/devices/virtual/dmi/id/" + name)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func meaningfulModel(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" {
		return false
	}
	switch strings.ToLower(value) {
	case "system product name", "system version", "to be filled by o.e.m.",
		"default string", "not specified", "not applicable", "none", "unknown",
		"invalid", "type1productconfigid", "oem", "system manufacturer":
		return false
	}
	return true
}
