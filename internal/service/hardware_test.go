package service

import "testing"

func TestModelFromDMI(t *testing.T) {
	cases := []struct {
		name                            string
		vendor, product, version, board string
		want                            string
	}{
		{"surface", "Microsoft Corporation", "Surface Go 2", "", "", "Surface Go 2"},
		{"thinkpad", "LENOVO", "20KGS1HP08", "ThinkPad X1 Carbon 6th", "20KGS1HP08", "ThinkPad X1 Carbon 6th"},
		{"qemu vendor", "QEMU", "Standard PC (Q35 + ICH9, 2009)", "", "", "QEMU"},
		{"qemu product", "Red Hat", "QEMU Virtual Machine", "", "", "QEMU"},
		{"generic product uses board", "ASUSTeK COMPUTER INC.", "System Product Name", "System Version", "ROG STRIX B450-F", "ROG STRIX B450-F"},
		{"only vendor", "Framework", "System Product Name", "", "", "Framework"},
		{"empty", "", "", "", "", ""},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got := modelFromDMI(test.vendor, test.product, test.version, test.board)
			if got != test.want {
				t.Fatalf("modelFromDMI() = %q, want %q", got, test.want)
			}
		})
	}
}
