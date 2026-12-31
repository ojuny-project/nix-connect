package gui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ojuny-project/nix-connect/internal/disks"
	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/jobs"
	"github.com/ojuny-project/nix-connect/internal/registration"
)

func TestDeviceSummaryNamesTheTargetAndAction(t *testing.T) {
	label, value := deviceSummary(httpapi.Device{
		ShortID:  "SHORT",
		Hostname: "deploy-target",
		Model:    "QEMU",
		Kind:     "live",
	})
	if label != "SHORT" {
		t.Fatalf("unexpected label %q", label)
	}
	for _, expected := range []string{"deploy-target", "QEMU", "install (live)"} {
		if !strings.Contains(value, expected) {
			t.Fatalf("live summary is missing %q: %q", expected, value)
		}
	}
	_, value = deviceSummary(httpapi.Device{ShortID: "OTHER", Hostname: "ojuny", Kind: "installed"})
	if !strings.Contains(value, "update (deploy-rs)") {
		t.Fatalf("installed summary is wrong: %q", value)
	}
}

func TestErrorPreviewBoundsLongBuildLogs(t *testing.T) {
	if errorPreview("short error") != "short error" {
		t.Fatal("a short error was changed")
	}
	long := strings.Repeat("build output line\n", 10000)
	preview := errorPreview(long)
	if len(preview) > errorPreviewLimit+200 {
		t.Fatalf("preview is %d bytes", len(preview))
	}
	if !strings.Contains(preview, "Save error") {
		t.Fatal("preview does not point at the full log")
	}
	if !strings.HasSuffix(preview, long[len(long)-10:]) {
		t.Fatal("preview does not keep the end of the log")
	}
}

func TestDeviceStateAndShortID(t *testing.T) {
	self := httpapi.Device{Self: true}
	if deviceState(self) != "self" {
		t.Fatalf("unexpected self state %q", deviceState(self))
	}
	managed := httpapi.Device{Managed: true}
	if deviceState(managed) != "managed" {
		t.Fatalf("unexpected managed state %q", deviceState(managed))
	}
	unmanaged := httpapi.Device{}
	if deviceState(unmanaged) != "unmanaged" {
		t.Fatalf("unexpected unmanaged state %q", deviceState(unmanaged))
	}
	if deviceShortID(httpapi.Device{ID: "ABCDEFGHIJ"}) != "ABCDEFGH" {
		t.Fatal("short ID was not derived from the identity")
	}
	if deviceShortID(httpapi.Device{ID: "ABCDEFGHIJ", ShortID: "SHORT"}) != "SHORT" {
		t.Fatal("short ID was not taken from the device")
	}
}

func TestModelActionAvailability(t *testing.T) {
	value := NewModel(nil)
	if value.actionAvailable("deploy") {
		t.Fatal("deploy was enabled without a selection")
	}
	value.Devices = []httpapi.Device{
		{ID: "self", Self: true, Managed: true, Registered: true},
		{ID: "peer", Managed: true, Registered: true},
		{ID: "live", Kind: "live"},
		{ID: "installed-unmanaged", Kind: "installed"},
	}
	value.Select(0)
	if !value.actionAvailable("ssh") || !value.actionAvailable("register") || value.actionAvailable("pair") {
		t.Fatalf("unexpected self action availability")
	}
	value.Select(1)
	if !value.actionAvailable("redeploy") || !value.actionAvailable("ssh") || !value.actionAvailable("update") {
		t.Fatalf("unexpected managed action availability")
	}
	value.Select(2)
	if !value.actionAvailable("ssh") || value.actionAvailable("redeploy") || value.actionAvailable("update") {
		t.Fatalf("unexpected live action availability")
	}
	if !value.actionAvailable("deploy") || !value.actionAvailable("register") {
		t.Fatalf("live deploy actions are unavailable")
	}
	value.Select(3)
	if value.actionAvailable("deploy") {
		t.Fatalf("deploy was enabled for an unmanaged installed device")
	}
}

func TestActiveJobs(t *testing.T) {
	now := time.Now()
	value := NewModel(nil)
	value.Jobs = []jobs.Job{
		{ID: "one", State: jobs.StateActivating, Updated: now.Add(-time.Minute)},
		{ID: "two", State: jobs.StateSucceeded, Updated: now},
		{ID: "three", State: jobs.StateAwaitingConfirmation, Updated: now},
		{ID: "four", State: jobs.StateBuilding, Updated: now.Add(time.Minute)},
	}
	active, latest := value.ActiveJobs()
	if active != 3 {
		t.Fatalf("unexpected active count %d", active)
	}
	if latest == nil || latest.ID != "four" {
		t.Fatalf("unexpected latest active job %+v", latest)
	}
	if !jobTerminal(jobs.StateSucceeded) || jobTerminal(jobs.StateActivating) || !jobTerminal(jobs.StateInterrupted) {
		t.Fatal("job terminal detection is wrong")
	}
}

func TestFormattingHelpers(t *testing.T) {
	if fallback("", "value") != "value" || fallback("set", "value") != "set" {
		t.Fatal("fallback is wrong")
	}
	if formatTimestamp(time.Time{}) != "-" {
		t.Fatal("zero timestamp was formatted")
	}
	if deviceAddress(httpapi.Device{}) != "-" || deviceKind(httpapi.Device{}) != "unknown" {
		t.Fatal("device fallbacks are wrong")
	}
}

func TestSelectClearsSelection(t *testing.T) {
	value := NewModel(nil)
	value.Devices = []httpapi.Device{{ID: "one"}}
	value.Select(0)
	if value.Selected != 0 || !value.Detail {
		t.Fatalf("selection was not stored: %+v", value)
	}
	value.Select(-1)
	if value.Selected != -1 || value.Detail {
		t.Fatalf("selection was not cleared: %+v", value)
	}
	value.Select(5)
	if value.Selected != -1 || value.Detail {
		t.Fatalf("out of range selection was accepted: %+v", value)
	}
}

func TestRegistrationDefaults(t *testing.T) {
	device := httpapi.Device{Hostname: "target"}
	status := httpapi.Status{Registration: registration.Record{
		Repository: "https://example.invalid/flake",
		Branch:     "main",
		Account:    "den",
	}}
	repository, branch, host, account := registrationDefaults(device, status)
	if repository != status.Registration.Repository || branch != "main" || host != "target" || account != "den" {
		t.Fatalf("unexpected defaults: %q %q %q %q", repository, branch, host, account)
	}
	if _, _, host, _ = registrationDefaults(httpapi.Device{}, status); host != "host" {
		t.Fatalf("unexpected fallback host %q", host)
	}
	t.Setenv("OJUNY_FLAKE", "/home/den/repos/nix-flake")
	repository, _, _, account = registrationDefaults(httpapi.Device{Self: true, Hostname: "self"}, httpapi.Status{Account: "den"})
	if repository != "path:/home/den/repos/nix-flake" || account != "den" {
		t.Fatalf("Ojuny defaults were not detected: %q %q", repository, account)
	}
}

func TestServerWebURL(t *testing.T) {
	url, ok := serverWebURL(httpapi.Device{Address: "10.0.0.5", ServerWeb: true, ServerWebPort: 8790})
	if !ok || url != "http://10.0.0.5:8790" {
		t.Fatalf("unexpected server URL %q %t", url, ok)
	}
	ipv6, ok := serverWebURL(httpapi.Device{Address: "fd00::5", ServerWeb: true, ServerWebPort: 8790})
	if !ok || ipv6 != "http://[fd00::5]:8790" {
		t.Fatalf("unexpected IPv6 server URL %q %t", ipv6, ok)
	}
	for _, device := range []httpapi.Device{
		{Address: "10.0.0.5"},
		{Address: "10.0.0.5", ServerWeb: true},
		{ServerWeb: true, ServerWebPort: 8790},
	} {
		if url, ok := serverWebURL(device); ok {
			t.Fatalf("disabled server web produced URL %q for %+v", url, device)
		}
	}
	first := (&Model{Devices: []httpapi.Device{{ID: "device", Address: "10.0.0.5"}}}).Signature()
	second := (&Model{Devices: []httpapi.Device{{ID: "device", Address: "10.0.0.5", ServerWeb: true, ServerWebPort: 8790}}}).Signature()
	if first == second {
		t.Fatal("dashboard signature does not track server web detection")
	}
}

func TestWebGUIURL(t *testing.T) {
	url, ok := webGUIURL(httpapi.Device{Address: "10.0.0.5", WebGUI: true, WebGUIPort: 9123})
	if !ok || url != "http://10.0.0.5:9123" {
		t.Fatalf("unexpected web GUI URL %q %t", url, ok)
	}
	ipv6, ok := webGUIURL(httpapi.Device{Address: "fd00::5", WebGUI: true, WebGUIPort: 8787})
	if !ok || ipv6 != "http://[fd00::5]:8787" {
		t.Fatalf("unexpected IPv6 web GUI URL %q %t", ipv6, ok)
	}
	for _, device := range []httpapi.Device{
		{Address: "10.0.0.5"},
		{Address: "10.0.0.5", WebGUI: true},
		{WebGUI: true, WebGUIPort: 8787},
	} {
		if url, ok := webGUIURL(device); ok {
			t.Fatalf("disabled web GUI produced URL %q for %+v", url, device)
		}
	}
	first := (&Model{Devices: []httpapi.Device{{ID: "device", Address: "10.0.0.5"}}}).Signature()
	second := (&Model{Devices: []httpapi.Device{{ID: "device", Address: "10.0.0.5", WebGUI: true, WebGUIPort: 8787}}}).Signature()
	if first == second {
		t.Fatal("dashboard signature does not track web GUI detection")
	}
}

func TestRegistrationCacheState(t *testing.T) {
	value := NewModel(nil)
	value.SetRegistration("peer", registration.Record{Repository: "repo", Branch: "main"}, nil)
	state := value.Registration("peer")
	if !state.Loaded || state.Err != "" || state.Record.Repository != "repo" || state.Record.Branch != "main" {
		t.Fatalf("unexpected cached registration %+v", state)
	}
	value.SetRegistration("peer", registration.Record{}, os.ErrPermission)
	if state = value.Registration("peer"); !state.Loaded || state.Err == "" {
		t.Fatalf("registration error was not cached %+v", state)
	}
	value.InvalidateRegistration("peer")
	if state = value.Registration("peer"); state.Loaded {
		t.Fatalf("invalidated registration stayed loaded %+v", state)
	}
}

func TestFlakeStatusRows(t *testing.T) {
	state := RegistrationState{
		Loaded: true,
		Record: registration.Record{Repository: "path:/repo", Branch: "device"},
		Flake: httpapi.FlakeStatus{
			RegisteredURL:    "https://example.invalid/flake",
			RegisteredBranch: "main",
			LocalPath:        "/home/alice/repos/nix-flake",
			UpstreamURL:      "https://example.invalid/template",
			UpstreamBranch:   "main",
			Ahead:            2,
			Behind:           3,
			Comparison:       httpapi.FlakeRelated,
		},
	}
	rows := flakeStatusRows(state)
	joined := ""
	for _, row := range rows {
		joined += row[0] + "=" + row[1] + "\n"
	}
	for _, expected := range []string{
		"Registered=https://example.invalid/flake main",
		"Local=/home/alice/repos/nix-flake",
		"Upstream=https://example.invalid/template main",
		"Compare=ahead 2, behind 3",
	} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("flake status rows are missing %q:\n%s", expected, joined)
		}
	}
	state.Flake.Comparison = httpapi.FlakeNonRelated
	rows = flakeStatusRows(state)
	if rows[3][1] != "non-related" {
		t.Fatalf("unexpected non-related row: %+v", rows)
	}
}

func TestSetTargetCachesFlakeStatus(t *testing.T) {
	value := NewModel(nil)
	info := httpapi.TargetInfo{
		Registration: registration.Record{Repository: "https://example.invalid/flake", Branch: "main"},
		Flake: httpapi.FlakeStatus{
			LocalPath:  "/home/alice/repos/nix-flake",
			Ahead:      1,
			Comparison: httpapi.FlakeRelated,
		},
	}
	value.SetTarget("peer", info, nil)
	state := value.Registration("peer")
	if !state.Loaded || state.Flake.LocalPath != info.Flake.LocalPath || state.Record.Repository != info.Registration.Repository {
		t.Fatalf("target state was not cached: %+v", state)
	}
	value.InvalidateRegistration("peer")
	if state = value.Registration("peer"); state.Loaded || state.Flake.LocalPath != "" {
		t.Fatalf("target state was not invalidated: %+v", state)
	}
}

func TestPushAvailabilityRequiresCachedFlakeUpstream(t *testing.T) {
	value := NewModel(nil)
	value.Devices = []httpapi.Device{{ID: "peer", Managed: true}}
	value.Select(0)
	if value.actionAvailable("push") {
		t.Fatal("push was enabled before the flake status loaded")
	}
	value.SetTarget("peer", httpapi.TargetInfo{Flake: httpapi.FlakeStatus{CanPush: true, Unpushed: 0}}, nil)
	if value.actionAvailable("push") {
		t.Fatal("push was enabled with no local unpushed commits")
	}
	value.SetTarget("peer", httpapi.TargetInfo{Flake: httpapi.FlakeStatus{CanPush: true, Unpushed: 1}}, nil)
	if !value.actionAvailable("push") {
		t.Fatal("push was disabled with local unpushed commits")
	}
	if pushAvailable(httpapi.Device{ID: "peer"}, RegistrationState{Loaded: true, Flake: httpapi.FlakeStatus{CanPush: true, Unpushed: 1}}) {
		t.Fatal("push was available without a device or registration")
	}
	if pushAvailable(httpapi.Device{ID: "peer", Managed: true}, RegistrationState{Loaded: true, Flake: httpapi.FlakeStatus{CanPush: true, Unpushed: 0}}) {
		t.Fatal("push was available with no local unpushed commits")
	}
}

func TestChangedJobDevicesInvalidatesFlakeStatus(t *testing.T) {
	previous := []jobs.Job{{ID: "push", Kind: jobs.KindPush, Target: "target", State: jobs.StatePreparing}}
	current := []jobs.Job{{ID: "push", Kind: jobs.KindPush, Target: "target", State: jobs.StateSucceeded}}
	changed := changedJobDevices(previous, current, "self")
	if len(changed) != 1 || changed[0] != "target" {
		t.Fatalf("unexpected changed devices: %v", changed)
	}
	if changed := changedJobDevices(current, current, "self"); len(changed) != 0 {
		t.Fatalf("unchanged jobs invalidated devices: %v", changed)
	}
	localPrevious := []jobs.Job{{ID: "local", Local: true, Target: "self", State: jobs.StatePreparing}}
	localCurrent := []jobs.Job{{ID: "local", Local: true, Target: "self", State: jobs.StateSucceeded}}
	if changed := changedJobDevices(localPrevious, localCurrent, "self"); len(changed) != 1 || changed[0] != "self" {
		t.Fatalf("local job did not invalidate the self device: %v", changed)
	}
}

func TestISOOutputPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	expanded, err := isoOutputPath("~/temp/deploy-target-iso")
	if err != nil {
		t.Fatal(err)
	}
	expected := filepath.Join(home, "temp", "deploy-target-iso")
	if expanded != expected {
		t.Fatalf("unexpected ISO output %q", expanded)
	}
	expanded, err = isoOutputPath("")
	if err != nil {
		t.Fatal(err)
	}
	working, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if expanded != filepath.Join(working, "deploy-target-iso") {
		t.Fatalf("unexpected default ISO output %q", expanded)
	}
}

func TestHomeSummaryRows(t *testing.T) {
	reformat := homeSummaryRows("reformat", "/dev/sdb", "", "btrfs", "LUKS")
	joined := ""
	for _, row := range reformat {
		joined += row[0] + "=" + row[1] + "\n"
	}
	for _, expected := range []string{"Home mode=reformat", "Home disk=/dev/sdb", "Home filesystem=btrfs", "Home encryption=LUKS"} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("reformat summary is missing %q:\n%s", expected, joined)
		}
	}
	existing := homeSummaryRows("existing", "", "/dev/sdb1", "", "LUKS")
	joined = ""
	for _, row := range existing {
		joined += row[0] + "=" + row[1] + "\n"
	}
	if !strings.Contains(joined, "Home partition=/dev/sdb1") || !strings.Contains(joined, "Home encryption=LUKS") || strings.Contains(joined, "Home filesystem") {
		t.Fatalf("unexpected existing summary:\n%s", joined)
	}
	none := homeSummaryRows("none", "", "", "", "none")
	if len(none) != 1 || none[0][1] != "none" {
		t.Fatalf("unexpected none summary %+v", none)
	}
	cases := []struct {
		text string
		want string
	}{
		{homeEncryptionText("reformat", true, "", "", "", false), "LUKS"},
		{homeEncryptionText("reformat", false, "", "", "", false), "none"},
		{homeEncryptionText("reformat", true, "", "", "root-secret", true), "LUKS (root passphrase)"},
		{homeEncryptionText("existing", false, "crypto_LUKS", "home-secret", "", false), "LUKS"},
		{homeEncryptionText("existing", true, "ext4", "", "", false), "none"},
		{homeEncryptionText("existing", false, "crypto_LUKS", "", "root-secret", true), "LUKS (root passphrase)"},
		{homeEncryptionText("existing", false, "crypto_LUKS", "root-secret", "root-secret", true), "LUKS (root passphrase)"},
		{homeEncryptionText("existing", false, "crypto_LUKS", "home-secret", "root-secret", true), "LUKS (adds root passphrase key)"},
	}
	for _, test := range cases {
		if test.text != test.want {
			t.Fatalf("home encryption summary is %q, want %q", test.text, test.want)
		}
		if strings.Contains(test.text, "home-secret") || strings.Contains(test.text, "root-secret") {
			t.Fatalf("home encryption summary leaked a passphrase: %q", test.text)
		}
	}
}

func TestHomeFieldVisibility(t *testing.T) {
	none := homeFieldVisibilityFor("none", true, "crypto_LUKS", false)
	if none != (homeFieldVisibility{}) {
		t.Fatalf("none mode shows home options: %+v", none)
	}
	reformat := homeFieldVisibilityFor("reformat", false, "", false)
	if !reformat.disk || !reformat.fileSystem || !reformat.encrypt || reformat.partition || reformat.passphrase {
		t.Fatalf("unexpected reformat visibility: %+v", reformat)
	}
	encrypted := homeFieldVisibilityFor("reformat", true, "", false)
	if !encrypted.passphrase || !encrypted.encrypt {
		t.Fatalf("encrypted reformat does not show the passphrase: %+v", encrypted)
	}
	shared := homeFieldVisibilityFor("reformat", true, "", true)
	if shared.passphrase || !shared.encrypt {
		t.Fatalf("shared root encryption should hide the separate passphrase: %+v", shared)
	}
	existingLUKS := homeFieldVisibilityFor("existing", true, "crypto_LUKS", false)
	if !existingLUKS.partition || !existingLUKS.passphrase || existingLUKS.disk || existingLUKS.fileSystem || existingLUKS.encrypt {
		t.Fatalf("unexpected existing LUKS visibility: %+v", existingLUKS)
	}
	existingPlain := homeFieldVisibilityFor("existing", true, "ext4", false)
	if !existingPlain.partition || existingPlain.passphrase || existingPlain.disk || existingPlain.fileSystem || existingPlain.encrypt {
		t.Fatalf("unexpected existing plain visibility: %+v", existingPlain)
	}
}

func TestBranchListText(t *testing.T) {
	if got := branchListText(nil); got != "No branches found." {
		t.Fatalf("a failed listing rendered %q", got)
	}
	if got := branchListText([]string{}); got != "No branches found." {
		t.Fatalf("an empty branch list rendered %q", got)
	}
	text := branchListText([]string{"dev", "feature/widgets", "main"})
	for _, expected := range []string{"dev", "feature/widgets", "main", "Branches:"} {
		if !strings.Contains(text, expected) {
			t.Fatalf("branch list is missing %q: %q", expected, text)
		}
	}
}

func TestEffectiveTargetBranchFallsBackToTheSourceBranch(t *testing.T) {
	if got := effectiveTargetBranch("main", ""); got != "main" {
		t.Fatalf("empty target branch did not copy the source branch: %q", got)
	}
	if got := effectiveTargetBranch("main", "release"); got != "release" {
		t.Fatalf("explicit target branch was replaced: %q", got)
	}
}

func TestHostDefaultValueUsesTheFirstDetectedHost(t *testing.T) {
	if got := hostDefaultValue(nil); got != "" {
		t.Fatalf("no detected hosts returned %q", got)
	}
	if got := hostDefaultValue([]string{"first", "second"}); got != "first" {
		t.Fatalf("unexpected default host %q", got)
	}
}

func TestHomeCandidatesExcludeTheTargetDisk(t *testing.T) {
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
				{Path: "/dev/sdb3", Type: "part", FileSystem: "crypto_LUKS", Size: 200 << 30},
			},
		},
		{Path: "/dev/sdc", Type: "disk", Size: 32 << 30, Transport: "usb"},
	}
	homeDisks := disks.HomeDisks(devices, "/dev/sda")
	if len(homeDisks) != 1 || homeDisks[0].Path != "/dev/sdb" {
		t.Fatalf("unexpected home disks %+v", homeDisks)
	}
	partitions := disks.HomePartitions(devices, "/dev/sda")
	if len(partitions) != 2 || partitions[0].Path != "/dev/sdb1" || partitions[1].Path != "/dev/sdb3" {
		t.Fatalf("unexpected home partitions %+v", partitions)
	}
}
