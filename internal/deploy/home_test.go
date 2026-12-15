package deploy

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type homeStagedKey struct {
	path    string
	content string
	mode    os.FileMode
}

type homeRunner struct {
	calls    []string
	inputs   []string
	keys     []homeStagedKey
	outputs  map[string]string
	failures map[string]error
}

func (r *homeRunner) Run(_ context.Context, _ string, _ []string, name string, args ...string) (string, error) {
	call := name + " " + strings.Join(args, " ")
	r.calls = append(r.calls, call)
	if name == "cryptsetup" && len(args) > 0 && args[0] == "luksAddKey" {
		keyPath := args[len(args)-1]
		info, statErr := os.Stat(keyPath)
		data, readErr := os.ReadFile(keyPath)
		if statErr == nil && readErr == nil {
			r.keys = append(r.keys, homeStagedKey{path: keyPath, content: string(data), mode: info.Mode().Perm()})
		}
	}
	if r.failures != nil {
		if err := r.failures[call]; err != nil {
			return "", err
		}
		if err := r.failures[name]; err != nil {
			return "", err
		}
	}
	if r.outputs != nil {
		if output, ok := r.outputs[call]; ok {
			return output, nil
		}
		if output, ok := r.outputs[name]; ok {
			return output, nil
		}
	}
	return "", nil
}

func (r *homeRunner) RunInput(ctx context.Context, dir string, env []string, stdin io.Reader, name string, args ...string) (string, error) {
	data, err := io.ReadAll(stdin)
	if err != nil {
		return "", err
	}
	r.inputs = append(r.inputs, string(data))
	return r.Run(ctx, dir, env, name, args...)
}

func (r *homeRunner) joined() string {
	return strings.Join(r.calls, "\n")
}

func homeBlockDevice(path string, children ...HomeDevice) HomeDevice {
	return HomeDevice{Path: path, Type: "disk", Size: 512 << 30, Children: children}
}

func TestHomeReformatCreatesOnePartitionAndMountsIt(t *testing.T) {
	root := t.TempDir()
	disk := filepath.Join(t.TempDir(), "homedisk")
	partition := partitionDevice(disk, 1)
	if err := os.WriteFile(partition, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	runner := &homeRunner{}
	layout := HomeLayout{
		Root:       root,
		Mode:       HomeModeReformat,
		Disk:       disk,
		FileSystem: "btrfs",
		TargetDisk: "/dev/rootdisk",
		Devices:    []HomeDevice{homeBlockDevice(disk)},
	}
	mount, err := layout.Prepare(context.Background(), runner)
	if err != nil {
		t.Fatal(err)
	}
	if mount.Device != partition || mount.FileSystem != "btrfs" || mount.Mountpoint != filepath.Join(root, "home") {
		t.Fatalf("unexpected mount %+v", mount)
	}
	joined := runner.joined()
	for _, expected := range []string{
		"sgdisk --zap-all " + disk,
		"sgdisk --new=1:0:0 --typecode=1:8300 " + disk,
		"partprobe " + disk,
		"udevadm settle --timeout=10",
		"mkfs.btrfs -f -L home " + partition,
		"mount " + partition + " " + mount.Mountpoint,
	} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("missing %q:\n%s", expected, joined)
		}
	}
	if strings.Contains(joined, "mkfs.fat") || strings.Contains(joined, "cryptsetup") {
		t.Fatalf("the home layout touched the ESP or added encryption:\n%s", joined)
	}
}

func TestHomeExistingMountsWithoutFormatting(t *testing.T) {
	root := t.TempDir()
	partition := "/dev/other1"
	runner := &homeRunner{outputs: map[string]string{
		"blkid -s TYPE -o value " + partition: "ext4\n",
	}}
	layout := HomeLayout{
		Root:       root,
		Mode:       HomeModeExisting,
		Partition:  partition,
		TargetDisk: "/dev/rootdisk",
		Devices: []HomeDevice{
			homeBlockDevice("/dev/other", HomeDevice{Path: partition, Type: "part", FileSystem: "ext4"}),
		},
	}
	mount, err := layout.Prepare(context.Background(), runner)
	if err != nil {
		t.Fatal(err)
	}
	if mount.Device != partition || mount.FileSystem != "ext4" || mount.Mountpoint != filepath.Join(root, "home") {
		t.Fatalf("unexpected mount %+v", mount)
	}
	joined := runner.joined()
	for _, expected := range []string{
		"blkid -s TYPE -o value " + partition,
		"mount -t ext4 " + partition + " " + mount.Mountpoint,
	} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("missing %q:\n%s", expected, joined)
		}
	}
	for _, forbidden := range []string{"sgdisk", "mkfs.", "partprobe"} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("existing mode formatted the partition with %q:\n%s", forbidden, joined)
		}
	}
}

func TestHomeExistingPlainMountsWithEncryptionToggleOn(t *testing.T) {
	root := t.TempDir()
	partition := "/dev/other1"
	runner := &homeRunner{outputs: map[string]string{
		"blkid -s TYPE -o value " + partition: "ext4\n",
	}}
	layout := HomeLayout{
		Root:       root,
		Mode:       HomeModeExisting,
		Partition:  partition,
		TargetDisk: "/dev/rootdisk",
		Encrypt:    true,
		Devices: []HomeDevice{
			homeBlockDevice("/dev/other", HomeDevice{Path: partition, Type: "part", FileSystem: "ext4"}),
		},
	}
	mount, err := layout.Prepare(context.Background(), runner)
	if err != nil {
		t.Fatal(err)
	}
	if mount.Encrypted || mount.ParentUUID != "" || mount.Device != partition {
		t.Fatalf("a plain existing partition became encrypted: %+v", mount)
	}
	if strings.Contains(runner.joined(), "cryptsetup") {
		t.Fatalf("a plain existing partition ran cryptsetup:\n%s", runner.joined())
	}
}

func TestHomeReformatLUKSFormatsAndMountsTheMapper(t *testing.T) {
	root := t.TempDir()
	disk := filepath.Join(t.TempDir(), "homedisk")
	partition := partitionDevice(disk, 1)
	if err := os.WriteFile(partition, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	runner := &homeRunner{outputs: map[string]string{
		"blkid -s UUID -o value " + partition: "luks-parent-uuid\n",
	}}
	layout := HomeLayout{
		Root:       root,
		Mode:       HomeModeReformat,
		Disk:       disk,
		FileSystem: "ext4",
		Encrypt:    true,
		Passphrase: "home-secret",
		TargetDisk: "/dev/rootdisk",
		Devices:    []HomeDevice{homeBlockDevice(disk)},
	}
	mount, err := layout.Prepare(context.Background(), runner)
	if err != nil {
		t.Fatal(err)
	}
	mapper := "/dev/mapper/crypthome"
	if !mount.Encrypted || mount.Mapper != "crypthome" || mount.ParentUUID != "luks-parent-uuid" || mount.Device != mapper {
		t.Fatalf("unexpected encrypted mount %+v", mount)
	}
	joined := runner.joined()
	for _, expected := range []string{
		"sgdisk --zap-all " + disk,
		"cryptsetup luksFormat --type luks2 --batch-mode --key-file - " + partition,
		"cryptsetup open --key-file - " + partition + " crypthome",
		"mkfs.ext4 -F -L home " + mapper,
		"mount " + mapper + " " + mount.Mountpoint,
	} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("missing %q:\n%s", expected, joined)
		}
	}
	luksIndex := strings.Index(joined, "cryptsetup luksFormat")
	openIndex := strings.Index(joined, "cryptsetup open")
	formatIndex := strings.Index(joined, "mkfs.ext4")
	if luksIndex < 0 || openIndex < luksIndex || formatIndex < openIndex {
		t.Fatalf("the LUKS commands are out of order:\n%s", joined)
	}
	if strings.Contains(joined, "home-secret") {
		t.Fatalf("the passphrase appears in argv:\n%s", joined)
	}
	if len(runner.inputs) != 2 {
		t.Fatalf("got %d stdin writes, want luksFormat and open: %v", len(runner.inputs), runner.inputs)
	}
	for _, input := range runner.inputs {
		if input != "home-secret" {
			t.Fatalf("stdin carried %q, want the passphrase alone", input)
		}
	}
}

func TestHomeExistingLUKSOpensAndMountsTheMapper(t *testing.T) {
	root := t.TempDir()
	partition := "/dev/other1"
	mapper := "/dev/mapper/crypthome"
	runner := &homeRunner{outputs: map[string]string{
		"blkid -s TYPE -o value " + partition: "crypto_LUKS\n",
		"blkid -s UUID -o value " + partition: "existing-luks-uuid\n",
		"blkid -s TYPE -o value " + mapper:    "btrfs\n",
	}}
	layout := HomeLayout{
		Root:       root,
		Mode:       HomeModeExisting,
		Partition:  partition,
		Passphrase: "home-secret",
		TargetDisk: "/dev/rootdisk",
		Devices: []HomeDevice{
			homeBlockDevice("/dev/other", HomeDevice{Path: partition, Type: "part", FileSystem: "crypto_LUKS"}),
		},
	}
	mount, err := layout.Prepare(context.Background(), runner)
	if err != nil {
		t.Fatal(err)
	}
	if !mount.Encrypted || mount.Mapper != "crypthome" || mount.ParentUUID != "existing-luks-uuid" || mount.FileSystem != "btrfs" || mount.Device != mapper {
		t.Fatalf("unexpected existing LUKS mount %+v", mount)
	}
	joined := runner.joined()
	for _, expected := range []string{
		"blkid -s TYPE -o value " + partition,
		"blkid -s UUID -o value " + partition,
		"cryptsetup open --key-file - " + partition + " crypthome",
		"blkid -s TYPE -o value " + mapper,
		"mount -t btrfs " + mapper + " " + mount.Mountpoint,
	} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("missing %q:\n%s", expected, joined)
		}
	}
	for _, forbidden := range []string{"sgdisk", "mkfs.", "partprobe"} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("existing LUKS mode formatted the partition with %q:\n%s", forbidden, joined)
		}
	}
	if len(runner.inputs) != 1 || runner.inputs[0] != "home-secret" {
		t.Fatalf("unexpected stdin writes %v", runner.inputs)
	}
}

func TestHomeExistingLUKSRejectsUnsupportedInnerFileSystem(t *testing.T) {
	root := t.TempDir()
	partition := "/dev/other1"
	mapper := "/dev/mapper/crypthome"
	runner := &homeRunner{outputs: map[string]string{
		"blkid -s TYPE -o value " + partition: "crypto_LUKS\n",
		"blkid -s UUID -o value " + partition: "existing-luks-uuid\n",
		"blkid -s TYPE -o value " + mapper:    "vfat\n",
	}}
	layout := HomeLayout{
		Root:       root,
		Mode:       HomeModeExisting,
		Partition:  partition,
		Passphrase: "home-secret",
		Devices: []HomeDevice{
			homeBlockDevice("/dev/other", HomeDevice{Path: partition, Type: "part", FileSystem: "crypto_LUKS"}),
		},
	}
	_, err := layout.Prepare(context.Background(), runner)
	if err == nil || !strings.Contains(err.Error(), "the LUKS /home must contain ext4, btrfs, xfs or f2fs") {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(runner.joined(), "cryptsetup close crypthome") {
		t.Fatalf("the mapper was left open:\n%s", runner.joined())
	}
}

func TestHomeReformatLUKSUsesRootPassphraseWhenShared(t *testing.T) {
	for _, homePassphrase := range []string{"", "home-secret"} {
		t.Run(homePassphrase, func(t *testing.T) {
			root := t.TempDir()
			disk := filepath.Join(t.TempDir(), "homedisk")
			partition := partitionDevice(disk, 1)
			if err := os.WriteFile(partition, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			runner := &homeRunner{outputs: map[string]string{
				"blkid -s UUID -o value " + partition: "shared-home-uuid\n",
			}}
			layout := HomeLayout{
				Root:           root,
				Mode:           HomeModeReformat,
				Disk:           disk,
				FileSystem:     "ext4",
				Encrypt:        true,
				Passphrase:     homePassphrase,
				RootEncrypt:    true,
				RootPassphrase: "root-secret",
				Devices:        []HomeDevice{homeBlockDevice(disk)},
			}
			mount, err := layout.Prepare(context.Background(), runner)
			if err != nil {
				t.Fatal(err)
			}
			if !mount.Encrypted || mount.Device != "/dev/mapper/crypthome" {
				t.Fatalf("unexpected encrypted mount %+v", mount)
			}
			if len(runner.inputs) != 2 {
				t.Fatalf("unexpected stdin writes %v", runner.inputs)
			}
			for _, input := range runner.inputs {
				if input != "root-secret" {
					t.Fatalf("cryptsetup used %q, want the root passphrase", input)
				}
			}
			if strings.Contains(runner.joined(), "luksAddKey") {
				t.Fatalf("a fresh reformat added an extra key:\n%s", runner.joined())
			}
		})
	}
}

func TestHomeExistingLUKSUsesRootPassphraseWhenShared(t *testing.T) {
	cases := []struct {
		name            string
		homePassphrase  string
		expectAddKey    bool
		expectInputs    int
		expectKeyInput  string
		expectOpensWith string
	}{
		{name: "empty uses root", homePassphrase: "", expectInputs: 1, expectOpensWith: "root-secret"},
		{name: "equal uses root", homePassphrase: "root-secret", expectInputs: 1, expectOpensWith: "root-secret"},
		{name: "different adds root key", homePassphrase: "home-secret", expectAddKey: true, expectInputs: 2, expectKeyInput: "root-secret", expectOpensWith: "home-secret"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			partition := "/dev/other1"
			mapper := "/dev/mapper/crypthome"
			runner := &homeRunner{outputs: map[string]string{
				"blkid -s TYPE -o value " + partition: "crypto_LUKS\n",
				"blkid -s UUID -o value " + partition: "existing-luks-uuid\n",
				"blkid -s TYPE -o value " + mapper:    "ext4\n",
			}}
			layout := HomeLayout{
				Root:           root,
				Mode:           HomeModeExisting,
				Partition:      partition,
				Passphrase:     test.homePassphrase,
				RootEncrypt:    true,
				RootPassphrase: "root-secret",
				Devices: []HomeDevice{
					homeBlockDevice("/dev/other", HomeDevice{Path: partition, Type: "part", FileSystem: "crypto_LUKS"}),
				},
			}
			mount, err := layout.Prepare(context.Background(), runner)
			if err != nil {
				t.Fatal(err)
			}
			if !mount.Encrypted || mount.Device != mapper {
				t.Fatalf("unexpected mount %+v", mount)
			}
			if len(runner.inputs) != test.expectInputs {
				t.Fatalf("got %d stdin writes, want %d: %v", len(runner.inputs), test.expectInputs, runner.inputs)
			}
			for _, input := range runner.inputs {
				if input != test.expectOpensWith {
					t.Fatalf("stdin carried %q, want %q", input, test.expectOpensWith)
				}
			}
			joined := runner.joined()
			if test.expectAddKey {
				if !strings.Contains(joined, "cryptsetup luksAddKey --key-file - "+partition+" ") {
					t.Fatalf("missing luksAddKey:\n%s", joined)
				}
				if len(runner.keys) != 1 {
					t.Fatalf("unexpected staged key files %+v", runner.keys)
				}
				staged := runner.keys[0]
				if staged.content != test.expectKeyInput || staged.mode != 0o600 {
					t.Fatalf("unexpected staged key %+v", staged)
				}
				if _, err := os.Stat(staged.path); !os.IsNotExist(err) {
					t.Fatalf("temporary home key file was not removed: %v", err)
				}
			} else {
				if strings.Contains(joined, "luksAddKey") {
					t.Fatalf("an equal or shared passphrase added a key:\n%s", joined)
				}
				if len(runner.keys) != 0 {
					t.Fatalf("unexpected key files %+v", runner.keys)
				}
			}
			if strings.Contains(joined, "root-secret") || strings.Contains(joined, "home-secret") {
				t.Fatalf("a passphrase appears in argv:\n%s", joined)
			}
		})
	}
}

func TestHomeReformatValidation(t *testing.T) {
	cases := []struct {
		name    string
		layout  HomeLayout
		message string
	}{
		{
			name:    "target disk",
			layout:  HomeLayout{Mode: HomeModeReformat, Disk: "/dev/sda", FileSystem: "ext4", TargetDisk: "/dev/sda", Devices: []HomeDevice{homeBlockDevice("/dev/sda")}},
			message: "refusing to use the root disk as /home",
		},
		{
			name:    "live medium",
			layout:  HomeLayout{Mode: HomeModeReformat, Disk: "/dev/sdb", FileSystem: "ext4", Devices: []HomeDevice{{Path: "/dev/sdb", Type: "disk", FileSystem: "iso9660"}}},
			message: "refusing to use the live install medium as /home",
		},
		{
			name:    "removable",
			layout:  HomeLayout{Mode: HomeModeReformat, Disk: "/dev/sdb", FileSystem: "ext4", Devices: []HomeDevice{{Path: "/dev/sdb", Type: "disk", Removable: true}}},
			message: "removable or USB media",
		},
		{
			name:    "usb",
			layout:  HomeLayout{Mode: HomeModeReformat, Disk: "/dev/sdb", FileSystem: "ext4", Devices: []HomeDevice{{Path: "/dev/sdb", Type: "disk", Transport: "usb"}}},
			message: "removable or USB media",
		},
		{
			name:    "mounted",
			layout:  HomeLayout{Mode: HomeModeReformat, Disk: "/dev/sdb", FileSystem: "ext4", Devices: []HomeDevice{homeBlockDevice("/dev/sdb", HomeDevice{Path: "/dev/sdb1", Type: "part", Mountpoints: []string{"/data"}})}},
			message: "refusing to use a mounted device as /home",
		},
		{
			name:    "partition instead of disk",
			layout:  HomeLayout{Mode: HomeModeReformat, Disk: "/dev/sdb1", FileSystem: "ext4", Devices: []HomeDevice{homeBlockDevice("/dev/sdb", HomeDevice{Path: "/dev/sdb1", Type: "part"})}},
			message: "reformat requires a whole disk",
		},
		{
			name:    "missing filesystem",
			layout:  HomeLayout{Mode: HomeModeReformat, Disk: "/dev/sdb", Devices: []HomeDevice{homeBlockDevice("/dev/sdb")}},
			message: "reformat requires a filesystem",
		},
		{
			name:    "missing encryption passphrase",
			layout:  HomeLayout{Mode: HomeModeReformat, Disk: "/dev/sdb", FileSystem: "ext4", Encrypt: true, Devices: []HomeDevice{homeBlockDevice("/dev/sdb")}},
			message: "an encryption passphrase is required",
		},
		{
			name:    "root encryption without root passphrase",
			layout:  HomeLayout{Mode: HomeModeReformat, Disk: "/dev/sdb", FileSystem: "ext4", Encrypt: true, RootEncrypt: true, Devices: []HomeDevice{homeBlockDevice("/dev/sdb")}},
			message: "an encryption passphrase is required",
		},
		{
			name:    "unsupported filesystem",
			layout:  HomeLayout{Mode: HomeModeReformat, Disk: "/dev/sdb", FileSystem: "ntfs", Devices: []HomeDevice{homeBlockDevice("/dev/sdb")}},
			message: "home filesystem must be",
		},
		{
			name:    "unknown mode",
			layout:  HomeLayout{Mode: "wipe"},
			message: "home mode must be none, reformat or existing",
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			err := test.layout.Validate(context.Background(), &homeRunner{})
			if err == nil || !strings.Contains(err.Error(), test.message) {
				t.Fatalf("got %v, want %q", err, test.message)
			}
		})
	}
}

func TestHomeExistingValidation(t *testing.T) {
	cases := []struct {
		name      string
		layout    HomeLayout
		outputs   map[string]string
		failures  map[string]error
		message   string
		partition HomeDevice
	}{
		{
			name:      "root disk",
			layout:    HomeLayout{Mode: HomeModeExisting, Partition: "/dev/sda1", TargetDisk: "/dev/sdb"},
			partition: HomeDevice{Path: "/dev/sda1", Type: "part"},
			message:   "refusing to use the root disk as /home",
		},
		{
			name:      "whole disk",
			layout:    HomeLayout{Mode: HomeModeExisting, Partition: "/dev/sdb"},
			partition: HomeDevice{Path: "/dev/sdb", Type: "disk"},
			message:   "existing home requires a partition",
		},
		{
			name:      "esp",
			layout:    HomeLayout{Mode: HomeModeExisting, Partition: "/dev/sdb1"},
			partition: HomeDevice{Path: "/dev/sdb1", Type: "part", PartType: homeESPType},
			message:   "refusing to use the EFI system partition as /home",
		},
		{
			name:      "mounted",
			layout:    HomeLayout{Mode: HomeModeExisting, Partition: "/dev/sdb1"},
			partition: HomeDevice{Path: "/dev/sdb1", Type: "part", Mountpoints: []string{"/home"}},
			message:   "refusing to use a mounted device as /home",
		},
		{
			name:      "unsupported filesystem",
			layout:    HomeLayout{Mode: HomeModeExisting, Partition: "/dev/sdb1"},
			partition: HomeDevice{Path: "/dev/sdb1", Type: "part"},
			outputs:   map[string]string{"blkid -s TYPE -o value /dev/sdb1": "vfat\n"},
			message:   "existing /home must be ext4, btrfs, xfs, f2fs or LUKS",
		},
		{
			name:      "LUKS without passphrase",
			layout:    HomeLayout{Mode: HomeModeExisting, Partition: "/dev/sdb1"},
			partition: HomeDevice{Path: "/dev/sdb1", Type: "part", FileSystem: "crypto_LUKS"},
			outputs:   map[string]string{"blkid -s TYPE -o value /dev/sdb1": "crypto_LUKS\n"},
			message:   "an encryption passphrase is required",
		},
		{
			name:      "LUKS with root encryption missing root passphrase",
			layout:    HomeLayout{Mode: HomeModeExisting, Partition: "/dev/sdb1", RootEncrypt: true},
			partition: HomeDevice{Path: "/dev/sdb1", Type: "part", FileSystem: "crypto_LUKS"},
			outputs:   map[string]string{"blkid -s TYPE -o value /dev/sdb1": "crypto_LUKS\n"},
			message:   "an encryption passphrase is required",
		},
		{
			name:      "blkid failure",
			layout:    HomeLayout{Mode: HomeModeExisting, Partition: "/dev/sdb1"},
			partition: HomeDevice{Path: "/dev/sdb1", Type: "part"},
			failures:  map[string]error{"blkid": errors.New("no signature")},
			message:   "blkid",
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			layout := test.layout
			layout.Devices = []HomeDevice{homeBlockDevice("/dev/sdb", test.partition)}
			runner := &homeRunner{outputs: test.outputs, failures: test.failures}
			err := layout.Validate(context.Background(), runner)
			if err == nil || !strings.Contains(err.Error(), test.message) {
				t.Fatalf("got %v, want %q", err, test.message)
			}
		})
	}
}

func TestHomeNormalizeCreatesTheUserDirectory(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "home"), 0o755); err != nil {
		t.Fatal(err)
	}
	runner := &homeRunner{}
	layout := HomeLayout{Root: root, Mode: HomeModeReformat}
	if err := layout.Normalize(context.Background(), runner, "alice"); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "home", "alice")
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("home mode is %o, want 700", info.Mode().Perm())
	}
	if !strings.Contains(runner.joined(), "chown -R 1000:100 "+target) {
		t.Fatalf("ownership was not fixed:\n%s", runner.joined())
	}
}

func TestHomeNormalizeRenamesTheSingleDirectory(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	if err := os.MkdirAll(filepath.Join(home, "olduser"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "olduser", "file"), []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	layout := HomeLayout{Root: root, Mode: HomeModeExisting}
	if err := layout.Normalize(context.Background(), &homeRunner{}, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, "olduser")); !os.IsNotExist(err) {
		t.Fatalf("the old directory was not renamed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "alice", "file")); err != nil {
		t.Fatalf("the renamed directory lost its content: %v", err)
	}
}

func TestHomeNormalizeKeepsTheMatchingDirectory(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	for _, name := range []string{"alice", "lost+found", ".cache"} {
		if err := os.MkdirAll(filepath.Join(home, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	layout := HomeLayout{Root: root, Mode: HomeModeExisting}
	if err := layout.Normalize(context.Background(), &homeRunner{}, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, "alice")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, "lost+found")); err != nil {
		t.Fatalf("lost+found was removed: %v", err)
	}
}

func TestHomeNormalizeStopsOnMultipleDirectories(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	for _, name := range []string{"first", "second"} {
		if err := os.MkdirAll(filepath.Join(home, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	layout := HomeLayout{Root: root, Mode: HomeModeExisting}
	err := layout.Normalize(context.Background(), &homeRunner{}, "alice")
	if err == nil || !strings.Contains(err.Error(), "multiple user directories and none matches alice") {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, name := range []string{"first", "second"} {
		if !strings.Contains(err.Error(), name) {
			t.Fatalf("the error does not list %q: %v", name, err)
		}
	}
}

func TestHomeNormalizeIgnoresHiddenEntries(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	if err := os.MkdirAll(filepath.Join(home, ".snapshot"), 0o755); err != nil {
		t.Fatal(err)
	}
	layout := HomeLayout{Root: root, Mode: HomeModeReformat}
	if err := layout.Normalize(context.Background(), &homeRunner{}, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, "alice")); err != nil {
		t.Fatal(err)
	}
}

func TestHomeUnmountRemovesTheMount(t *testing.T) {
	root := t.TempDir()
	runner := &homeRunner{}
	layout := HomeLayout{Root: root, Mode: HomeModeExisting}
	mount := HomeMount{Encrypted: false}
	if err := layout.Unmount(context.Background(), runner, mount); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(runner.joined(), "umount "+filepath.Join(root, "home")) {
		t.Fatalf("the home mount was not removed:\n%s", runner.joined())
	}
	runner = &homeRunner{failures: map[string]error{"mountpoint": errors.New("not mounted")}}
	if err := layout.Unmount(context.Background(), runner, mount); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(runner.joined(), "umount") {
		t.Fatalf("an unmounted home was unmounted:\n%s", runner.joined())
	}
	if err := (HomeLayout{Mode: HomeModeNone}).Unmount(context.Background(), &homeRunner{}, HomeMount{}); err != nil {
		t.Fatal(err)
	}
}

func TestHomeUnmountClosesTheMapperAfterUmount(t *testing.T) {
	root := t.TempDir()
	runner := &homeRunner{}
	layout := HomeLayout{Root: root, Mode: HomeModeExisting}
	mount := HomeMount{Encrypted: true, Mapper: "crypthome"}
	if err := layout.Unmount(context.Background(), runner, mount); err != nil {
		t.Fatal(err)
	}
	joined := runner.joined()
	umountIndex := strings.Index(joined, "umount "+filepath.Join(root, "home"))
	closeIndex := strings.Index(joined, "cryptsetup close crypthome")
	if umountIndex < 0 || closeIndex < 0 || closeIndex < umountIndex {
		t.Fatalf("the mapper was not closed after the unmount:\n%s", joined)
	}
}

func TestListHomeDevicesParsesLsblk(t *testing.T) {
	output := `{"blockdevices":[{"name":"sdb","path":"/dev/sdb","size":1024,"type":"disk","fstype":null,"tran":"sata","rm":false,"ro":false,"mountpoints":[null],"model":"Disk","children":[{"name":"sdb1","path":"/dev/sdb1","type":"part","fstype":"ext4","mountpoints":[]}]}]}`
	runner := &homeRunner{outputs: map[string]string{"lsblk": output}}
	devices, err := listHomeDevices(context.Background(), runner)
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 1 || devices[0].Path != "/dev/sdb" || len(devices[0].Children) != 1 {
		t.Fatalf("unexpected devices %+v", devices)
	}
	if devices[0].Children[0].FileSystem != "ext4" {
		t.Fatalf("unexpected partition %+v", devices[0].Children[0])
	}
}

func TestListHomeDevicesRejectsMalformedOutput(t *testing.T) {
	runner := &homeRunner{outputs: map[string]string{"lsblk": "not json"}}
	if _, err := listHomeDevices(context.Background(), runner); err == nil {
		t.Fatal("malformed lsblk output was accepted")
	}
}

func TestHomeReformatRejectsMissingPartitionNode(t *testing.T) {
	root := t.TempDir()
	disk := filepath.Join(t.TempDir(), "missing")
	layout := HomeLayout{
		Root:          root,
		Mode:          HomeModeReformat,
		Disk:          disk,
		FileSystem:    "ext4",
		Devices:       []HomeDevice{homeBlockDevice(disk)},
		deviceTimeout: 50 * time.Millisecond,
	}
	_, err := layout.Prepare(context.Background(), &homeRunner{})
	if err == nil || !strings.Contains(err.Error(), "did not appear") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestHomeModesDefaultToNone(t *testing.T) {
	layout := HomeLayout{}
	if layout.mode() != HomeModeNone {
		t.Fatalf("unexpected default mode %q", layout.mode())
	}
	if err := layout.Validate(context.Background(), &homeRunner{}); err != nil {
		t.Fatalf("none mode failed validation: %v", err)
	}
}
