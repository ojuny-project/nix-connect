package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/jobs"
	"github.com/ojuny-project/nix-connect/internal/pairing"
	"github.com/ojuny-project/nix-connect/internal/registration"
	"github.com/ojuny-project/nix-connect/internal/trust"
)

func sampleModel() model {
	return model{
		devices: []httpapi.Device{
			{ID: "self-fingerprint", ShortID: "self-fin", Hostname: "self", Self: true, Managed: true},
			{ID: "peer-fingerprint", ShortID: "peer-fin", Hostname: "peer", Address: "10.0.0.2", Kind: "live", Managed: false},
		},
		status: httpapi.Status{Hostname: "self", ShortID: "self-fin"},
	}
}

func TestViewEmpty(t *testing.T) {
	view := model{}.View()
	if !strings.Contains(view, "nix-connect") {
		t.Fatal("title missing")
	}
	if !strings.Contains(view, "No devices discovered") {
		t.Fatal("empty state missing")
	}
	if !strings.Contains(view, "r refresh") {
		t.Fatal("key hints missing")
	}
}

func TestViewListsDevices(t *testing.T) {
	view := sampleModel().View()
	for _, expected := range []string{"self", "peer", "10.0.0.2", "live", "unmanaged"} {
		if !strings.Contains(view, expected) {
			t.Fatalf("view missing %q:\n%s", expected, view)
		}
	}
}

// INVENTORY: tui.12.2
func TestViewShowsDetails(t *testing.T) {
	value := sampleModel()
	value.detail = true
	value.cursor = 1
	view := value.View()
	if !strings.Contains(view, "Device") || !strings.Contains(view, "peer-fingerprint") || !strings.Contains(view, "Registered") {
		t.Fatalf("details missing:\n%s", view)
	}
}

func TestViewShowsFlakeStatusInDetail(t *testing.T) {
	value := sampleModel()
	value.width = 200
	value.cursor = 0
	value.detail = true
	value.detailID = "self-fingerprint"
	value.detailInfo = &httpapi.TargetInfo{Flake: httpapi.FlakeStatus{
		RegisteredURL:    "https://example.invalid/flake",
		RegisteredBranch: "main",
		LocalPath:        "/home/alice/repos/nix-flake",
		UpstreamURL:      "https://example.invalid/template",
		UpstreamBranch:   "main",
		Ahead:            3,
		Behind:           1,
		Comparison:       httpapi.FlakeRelated,
	}}
	view := value.View()
	for _, expected := range []string{
		"Flake",
		"https://example.invalid/flake",
		"https://example.invalid/template",
		"/home/alice/repos/nix-flake",
		"ahead 3, behind 1",
	} {
		if !strings.Contains(view, expected) {
			t.Fatalf("flake details are missing %q:\n%s", expected, view)
		}
	}
}

func TestPushActionRequiresUpstreamAndOpensPasswordForm(t *testing.T) {
	value := sampleModel()
	value.client = httpapi.NewLocal("/tmp/nix-connect-missing.sock")
	updated, command := value.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("U")})
	value = updated.(model)
	if command == nil || value.pushDeviceID != "self-fingerprint" {
		t.Fatalf("push check was not started: %+v", value)
	}
	updated, _ = value.Update(targetMsg{
		deviceID: "self-fingerprint",
		info:     httpapi.TargetInfo{Flake: httpapi.FlakeStatus{CanPush: false}},
	})
	value = updated.(model)
	if value.form != nil || !strings.Contains(value.View(), "no local upstream") {
		t.Fatalf("push opened without a local upstream:\n%s", value.View())
	}
	value.pushDeviceID = "self-fingerprint"
	updated, _ = value.Update(targetMsg{
		deviceID: "self-fingerprint",
		info:     httpapi.TargetInfo{Flake: httpapi.FlakeStatus{CanPush: true, Unpushed: 0}},
	})
	value = updated.(model)
	if value.form != nil || !strings.Contains(value.View(), "no local commits to push") {
		t.Fatalf("push opened with no unpushed commits:\n%s", value.View())
	}
	value.pushDeviceID = "self-fingerprint"
	updated, _ = value.Update(targetMsg{
		deviceID: "self-fingerprint",
		info:     httpapi.TargetInfo{Flake: httpapi.FlakeStatus{CanPush: true, Unpushed: 2}},
	})
	value = updated.(model)
	if value.form == nil || value.form.kind != "push" || len(value.form.labels) != 1 || value.form.labels[0] != "sudo password" {
		t.Fatalf("push form was not opened: %+v", value.form)
	}
	if request := pushRequest([]string{"secret"}); request.Password != "secret" {
		t.Fatalf("unexpected push request: %+v", request)
	}
}

func TestTargetMessageStoresDetailFlakeStatus(t *testing.T) {
	value := sampleModel()
	value.cursor = 0
	value.detail = true
	value.detailID = "self-fingerprint"
	updated, _ := value.Update(targetMsg{
		deviceID: "self-fingerprint",
		info: httpapi.TargetInfo{Flake: httpapi.FlakeStatus{
			RegisteredURL:    "https://example.invalid/flake",
			RegisteredBranch: "main",
			LocalPath:        "/home/alice/repos/nix-flake",
			Comparison:       httpapi.FlakeNonRelated,
		}},
	})
	value = updated.(model)
	if value.detailInfo == nil {
		t.Fatal("target message did not store the detail info")
	}
	if view := value.View(); !strings.Contains(view, "non-related") {
		t.Fatalf("non-related message is missing:\n%s", view)
	}
}

// INVENTORY: tui.5.4
func TestUpdateMovesCursor(t *testing.T) {
	value := sampleModel()
	updated, _ := value.Update(tea.KeyMsg{Type: tea.KeyDown})
	value = updated.(model)
	if value.cursor != 1 {
		t.Fatalf("unexpected cursor %d", value.cursor)
	}
	updated, _ = value.Update(tea.KeyMsg{Type: tea.KeyDown})
	value = updated.(model)
	if value.cursor != 1 {
		t.Fatalf("cursor moved past the end: %d", value.cursor)
	}
	updated, _ = value.Update(tea.KeyMsg{Type: tea.KeyUp})
	value = updated.(model)
	if value.cursor != 0 {
		t.Fatalf("unexpected cursor %d", value.cursor)
	}
}

// INVENTORY: tui.3.1
// INVENTORY: tui.6.1
func TestUpdateTogglesDetailsAndQuits(t *testing.T) {
	value := sampleModel()
	updated, _ := value.Update(tea.KeyMsg{Type: tea.KeyEnter})
	value = updated.(model)
	if !value.detail {
		t.Fatal("details were not enabled")
	}
	updated, command := value.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	value = updated.(model)
	if command == nil {
		t.Fatal("quit command is nil")
	}
}

// INVENTORY: tui.7.1
func TestLoadedMessageClampsCursor(t *testing.T) {
	value := sampleModel()
	value.cursor = 10
	updated, _ := value.Update(loadedMsg{devices: []httpapi.Device{{ID: "one", Hostname: "one"}}, status: httpapi.Status{Hostname: "one"}})
	value = updated.(model)
	if value.cursor != 0 {
		t.Fatalf("unexpected cursor %d", value.cursor)
	}
	if len(value.devices) != 1 || value.status.Hostname != "one" {
		t.Fatalf("loaded state was not applied: %+v", value)
	}
}

// INVENTORY: tui.9.2
func TestLoadedErrorRenders(t *testing.T) {
	updated, _ := (model{}).Update(loadedMsg{err: contextError("boom")})
	view := updated.(model).View()
	if !strings.Contains(view, "boom") {
		t.Fatalf("error missing:\n%s", view)
	}
}

func TestFormEditingAndCancel(t *testing.T) {
	value := sampleModel()
	updated, _ := value.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("d")})
	value = updated.(model)
	if value.form == nil || value.form.kind != "deploy" {
		t.Fatalf("deploy form was not opened: %+v", value.form)
	}
	updated, _ = value.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("abc")})
	value = updated.(model)
	if value.form.values[0] != "abc" {
		t.Fatalf("unexpected field value %q", value.form.values[0])
	}
	updated, _ = value.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	value = updated.(model)
	if value.form.values[0] != "ab" {
		t.Fatalf("backspace did not edit the field: %q", value.form.values[0])
	}
	updated, _ = value.Update(tea.KeyMsg{Type: tea.KeyTab})
	value = updated.(model)
	if value.form.index != 1 {
		t.Fatalf("tab did not move the field index: %d", value.form.index)
	}
	view := value.View()
	if !strings.Contains(view, "Deploy") || !strings.Contains(view, "branch") {
		t.Fatalf("form view is missing fields:\n%s", view)
	}
	updated, _ = value.Update(tea.KeyMsg{Type: tea.KeyEsc})
	value = updated.(model)
	if value.form != nil {
		t.Fatal("escape did not close the form")
	}
}

func TestFormSubmitWithoutDevice(t *testing.T) {
	value := model{form: newForm("update")}
	updated, command := value.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	value = updated.(model)
	if value.err == nil || value.err.Error() != "select a device first" {
		t.Fatalf("unexpected submit error: %v", value.err)
	}
	if command != nil {
		t.Fatal("submit without a device returned a command")
	}
}

func TestDeployFormHomeChoices(t *testing.T) {
	form := newDeployForm(httpapi.Device{Kind: "live", Hostname: "peer"}, httpapi.Status{})
	if form.values[deployHomeMode] != "none" || form.values[deployHomeFileSystem] != "ext4" || form.values[deployHomeEncrypt] != "no" {
		t.Fatalf("unexpected home defaults: %+v", form.values)
	}
	form.applyTarget(httpapi.TargetInfo{
		Firmware: "efi",
		Disks: []httpapi.Disk{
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
					{Path: "/dev/sdb1", Type: "part", FileSystem: "btrfs", Size: 100 << 30},
					{Path: "/dev/sdb2", Type: "part", FileSystem: "vfat", Size: 1 << 30},
					{Path: "/dev/sdb3", Type: "part", FileSystem: "crypto_LUKS", Size: 200 << 30},
				},
			},
			{Path: "/dev/sdc", Type: "disk", Size: 32 << 30, Transport: "usb"},
		},
	})
	if form.values[deployDisk] != "/dev/sda" {
		t.Fatalf("unexpected deploy disk %q", form.values[deployDisk])
	}
	homeDisks := form.choices[deployHomeDisk]
	if len(homeDisks) != 1 || homeDisks[0].value != "/dev/sdb" {
		t.Fatalf("unexpected home disks %+v", homeDisks)
	}
	homePartitions := form.choices[deployHomePartition]
	if len(homePartitions) != 2 || homePartitions[0].value != "/dev/sdb1" || homePartitions[1].value != "/dev/sdb3" {
		t.Fatalf("unexpected home partitions %+v", homePartitions)
	}
	if !form.homeLUKS["/dev/sdb3"] || form.homeLUKS["/dev/sdb1"] {
		t.Fatalf("unexpected LUKS partition map %+v", form.homeLUKS)
	}
	form.index = deployHomeMode
	view := model{form: form}.View()
	if !strings.Contains(view, "home mode") || !strings.Contains(view, "Home   none") {
		t.Fatalf("the home mode is missing from the form:\n%s", view)
	}
	for _, hidden := range []string{"home disk", "home partition", "home filesystem", "home encrypt", "home passphrase"} {
		if strings.Contains(view, hidden) {
			t.Fatalf("none mode shows %q:\n%s", hidden, view)
		}
	}
	form.values[deployHomeMode] = "reformat"
	view = model{form: form}.View()
	for _, expected := range []string{"home disk", "home filesystem", "home encrypt"} {
		if !strings.Contains(view, expected) {
			t.Fatalf("reformat mode is missing %q:\n%s", expected, view)
		}
	}
	for _, hidden := range []string{"home partition", "home passphrase"} {
		if strings.Contains(view, hidden) {
			t.Fatalf("reformat mode without encryption shows %q:\n%s", hidden, view)
		}
	}
	form.values[deployHomeEncrypt] = "yes"
	view = model{form: form}.View()
	if !strings.Contains(view, "home passphrase") {
		t.Fatalf("encrypted reformat is missing the passphrase:\n%s", view)
	}
	form.values[deployHomeMode] = "existing"
	form.values[deployHomePartition] = "/dev/sdb3"
	view = model{form: form}.View()
	for _, expected := range []string{"home partition", "home passphrase"} {
		if !strings.Contains(view, expected) {
			t.Fatalf("existing LUKS mode is missing %q:\n%s", expected, view)
		}
	}
	for _, hidden := range []string{"home disk", "home filesystem", "home encrypt"} {
		if strings.Contains(view, hidden) {
			t.Fatalf("existing mode shows %q:\n%s", hidden, view)
		}
	}
}

func TestDeployFormHomeChoicesFollowRootDisk(t *testing.T) {
	form := newDeployForm(httpapi.Device{Kind: "live", Hostname: "peer"}, httpapi.Status{})
	form.applyTarget(httpapi.TargetInfo{
		Disks: []httpapi.Disk{
			{Path: "/dev/sda", Type: "disk", Size: 512 << 30},
			{Path: "/dev/sdb", Type: "disk", Size: 512 << 30},
		},
	})
	form.values[deployDisk] = "/dev/sdb"
	form.refreshHomeChoices()
	if len(form.choices[deployHomeDisk]) != 1 || form.choices[deployHomeDisk][0].value != "/dev/sda" {
		t.Fatalf("home disk choices do not exclude the selected root disk: %+v", form.choices[deployHomeDisk])
	}
	form.index = deployDisk
	form.edited[deployDisk] = false
	form.values[deployDisk] = ""
	updated, _ := model{form: form}.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/dev/sda")})
	form = updated.(model).form
	if form.values[deployDisk] != "/dev/sda" {
		t.Fatalf("manual root path was not entered: %q", form.values[deployDisk])
	}
	if len(form.choices[deployHomeDisk]) != 1 || form.choices[deployHomeDisk][0].value != "/dev/sdb" {
		t.Fatalf("manual root path was not excluded from home disks: %+v", form.choices[deployHomeDisk])
	}
}

func TestDeployFormHomeNavigationSkipsHiddenRows(t *testing.T) {
	form := newDeployForm(httpapi.Device{Kind: "live", Hostname: "peer"}, httpapi.Status{})
	form.index = deployFirmware
	updated, _ := model{form: form}.Update(tea.KeyMsg{Type: tea.KeyTab})
	form = updated.(model).form
	if form.index != deployHomeMode {
		t.Fatalf("tab did not reach home mode: %d", form.index)
	}
	updated, _ = model{form: form}.Update(tea.KeyMsg{Type: tea.KeyTab})
	form = updated.(model).form
	if form.index != deployTargetRepository {
		t.Fatalf("none mode did not reach the target origin fields: %d", form.index)
	}
	form.values[deployHomeMode] = "reformat"
	form.index = deployHomeMode
	updated, _ = model{form: form}.Update(tea.KeyMsg{Type: tea.KeyTab})
	form = updated.(model).form
	if form.index != deployHomeDisk {
		t.Fatalf("reformat mode did not reach home disk: %d", form.index)
	}
	updated, _ = model{form: form}.Update(tea.KeyMsg{Type: tea.KeyTab})
	form = updated.(model).form
	if form.index != deployHomeFileSystem {
		t.Fatalf("home partition should be skipped in reformat mode: %d", form.index)
	}
}

func TestDeployFormHomeLUKSValidation(t *testing.T) {
	form := newDeployForm(httpapi.Device{Kind: "live", Hostname: "peer"}, httpapi.Status{})
	form.values[deployHomeMode] = "existing"
	form.values[deployHomePartition] = "/dev/sdb1"
	form.homeLUKS = map[string]bool{"/dev/sdb1": true}
	if err := form.validateDeployHome(); err == nil || !strings.Contains(err.Error(), "passphrase is required") {
		t.Fatalf("a LUKS partition without a passphrase was accepted: %v", err)
	}
	form.values[deployHomePassphrase] = "home-secret"
	if err := form.validateDeployHome(); err != nil {
		t.Fatalf("a LUKS partition with a passphrase was rejected: %v", err)
	}
	if summary := form.homeSummary(); !strings.Contains(summary, "(LUKS)") {
		t.Fatalf("the LUKS summary is missing: %q", summary)
	}
	form.values[deployHomeMode] = "reformat"
	form.values[deployHomeDisk] = "/dev/sdb"
	form.values[deployHomeEncrypt] = "yes"
	form.values[deployHomePassphrase] = ""
	if err := form.validateDeployHome(); err == nil || !strings.Contains(err.Error(), "passphrase is required") {
		t.Fatalf("an encrypted reformat without a passphrase was accepted: %v", err)
	}
	form.values[deployHomePassphrase] = "home-secret"
	if err := form.validateDeployHome(); err != nil {
		t.Fatalf("an encrypted reformat with a passphrase was rejected: %v", err)
	}
	if summary := form.homeSummary(); !strings.Contains(summary, "LUKS") {
		t.Fatalf("the encrypted reformat summary is missing LUKS: %q", summary)
	}
}

func TestTrustViewAndTargetRemovalConfirmation(t *testing.T) {
	value := sampleModel()
	updated, command := value.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("t")})
	value = updated.(model)
	if !value.trustView || command == nil {
		t.Fatal("trust view was not opened")
	}
	value.targets = []trust.Target{{Fingerprint: "peer-fingerprint", Hostname: "peer", Address: "10.0.0.2"}}
	value.managers = []trust.Manager{{Fingerprint: "SHA256:manager", PublicKey: "ssh-ed25519 AAAA"}}
	view := value.View()
	if !strings.Contains(view, "Targets") || !strings.Contains(view, "peer-fingerprint") || !strings.Contains(view, "Accepted manager keys") {
		t.Fatalf("trust view is missing records:\n%s", view)
	}
	updated, _ = value.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	value = updated.(model)
	if value.confirm != "manager:SHA256:manager" {
		t.Fatalf("manager removal was not armed: %q", value.confirm)
	}
	updated, command = value.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	value = updated.(model)
	if value.confirm != "" || command == nil {
		t.Fatal("manager removal was not submitted")
	}
	updated, _ = value.Update(tea.KeyMsg{Type: tea.KeyDown})
	value = updated.(model)
	updated, _ = value.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	value = updated.(model)
	if value.confirm != "target:peer-fingerprint" {
		t.Fatalf("target removal was not armed: %q", value.confirm)
	}
	updated, _ = value.Update(tea.KeyMsg{Type: tea.KeyEsc})
	value = updated.(model)
	if value.trustView {
		t.Fatal("escape did not close the trust view")
	}
}

func TestResetAndRotateConfirmation(t *testing.T) {
	value := sampleModel()
	value.cursor = 1
	updated, command := value.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("R")})
	value = updated.(model)
	if value.confirm != "reset" || command != nil {
		t.Fatal("reset was not armed")
	}
	updated, command = value.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("R")})
	value = updated.(model)
	if value.confirm != "" || command == nil {
		t.Fatal("reset was not submitted")
	}
	updated, command = value.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("K")})
	value = updated.(model)
	if value.confirm != "rotate" || command != nil {
		t.Fatal("key rotation was not armed")
	}
	updated, command = value.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("K")})
	value = updated.(model)
	if value.confirm != "" || command == nil {
		t.Fatal("key rotation was not submitted")
	}
	updated, command = value.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("S")})
	value = updated.(model)
	if command == nil {
		t.Fatal("key sharing did not start")
	}
	updated, command = value.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("e")})
	value = updated.(model)
	if command == nil {
		t.Fatal("re-deploy did not start for the selected device")
	}
}

func TestTrustViewListsPendingPairings(t *testing.T) {
	value := sampleModel()
	value.trustView = true
	value.pending = []pairing.Request{{
		ID:      "pair-id",
		PeerID:  "admin-fingerprint",
		Code:    "123456",
		Expires: time.Now().Add(time.Minute),
	}}
	value.targets = []trust.Target{{Fingerprint: "peer-fingerprint", Hostname: "peer"}}
	view := value.View()
	if !strings.Contains(view, "pair-id") || !strings.Contains(view, "123456") || !strings.Contains(view, "c confirm") {
		t.Fatalf("pending pairing is missing:\n%s", view)
	}
	if !strings.Contains(view, "manager key") {
		t.Fatalf("pairing explanation is missing:\n%s", view)
	}
	updated, _ := value.Update(tea.KeyMsg{Type: tea.KeyDown})
	value = updated.(model)
	if value.trustCursor != 1 {
		t.Fatalf("cursor did not reach the target record: %d", value.trustCursor)
	}
	updated, command := value.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("c")})
	value = updated.(model)
	if command != nil {
		t.Fatal("confirm on a target record returned a command")
	}
	updated, _ = value.Update(tea.KeyMsg{Type: tea.KeyUp})
	value = updated.(model)
	updated, command = value.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("c")})
	value = updated.(model)
	if command == nil {
		t.Fatal("pending pairing was not confirmed")
	}
}

func TestJobsViewAndConfirmation(t *testing.T) {
	value := sampleModel()
	value.jobsView = true
	value.jobList = []jobs.Job{{
		ID:      "job-1",
		Kind:    jobs.KindUpdate,
		Target:  "peer-fingerprint",
		Phase:   "activate",
		State:   jobs.StateAwaitingConfirmation,
		Updated: time.Now(),
	}}
	view := value.View()
	if !strings.Contains(view, "Jobs") || !strings.Contains(view, "awaiting_confirmation") || !strings.Contains(view, "confirm") {
		t.Fatalf("jobs view is missing state:\n%s", view)
	}
	updated, command := value.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("c")})
	value = updated.(model)
	if command == nil {
		t.Fatal("confirmation was not sent")
	}
	updated, command = value.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	value = updated.(model)
	if value.confirm != "cancel:job-1" || command != nil {
		t.Fatal("cancel was not armed")
	}
	updated, command = value.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	value = updated.(model)
	if command == nil {
		t.Fatal("cancel was not sent")
	}
	updated, _ = value.Update(tea.KeyMsg{Type: tea.KeyEsc})
	value = updated.(model)
	if value.jobsView {
		t.Fatal("escape did not close the jobs view")
	}
}

func TestWindowSizeAndAdaptiveLayout(t *testing.T) {
	value := sampleModel()
	updated, _ := value.Update(tea.WindowSizeMsg{Width: 60, Height: 24})
	value = updated.(model)
	if value.width != 60 || value.height != 24 {
		t.Fatalf("window size was not stored: %dx%d", value.width, value.height)
	}
	narrow := value.View()
	if !strings.Contains(narrow, "Actions") || !strings.Contains(narrow, "I build ISO") {
		t.Fatalf("narrow view is missing actions:\n%s", narrow)
	}
	value.width = 140
	value.height = 40
	wide := value.View()
	if !strings.Contains(wide, "Devices") || !strings.Contains(wide, "Status") || !strings.Contains(wide, "Actions") {
		t.Fatalf("wide view is missing panels:\n%s", wide)
	}
	if lines := strings.Count(wide, "\n") + 1; lines > value.height {
		t.Fatalf("wide view is %d lines for a %d line terminal:\n%s", lines, value.height, wide)
	}
}

func TestDashboardCountsAndEmptyPeers(t *testing.T) {
	value := sampleModel()
	value.devices = value.devices[:1]
	value.jobList = []jobs.Job{{
		ID:      "job-1",
		Kind:    jobs.KindUpdate,
		State:   jobs.StateActivating,
		Target:  "peer",
		Updated: time.Now(),
	}}
	value.managers = []trust.Manager{{Fingerprint: "SHA256:manager"}}
	value.targets = []trust.Target{{Fingerprint: "peer-fingerprint"}}
	value.pending = []pairing.Request{{ID: "pair-1", Code: "123456"}}
	view := value.View()
	if !strings.Contains(view, "No peers discovered yet. This device only.") {
		t.Fatalf("empty peer state is missing:\n%s", view)
	}
	if !strings.Contains(view, "1 (1 active)") || !strings.Contains(view, "Managers") {
		t.Fatalf("dashboard counts are missing:\n%s", view)
	}
}

func TestDeployFormAutoFills(t *testing.T) {
	status := httpapi.Status{Registration: registration.Record{
		Repository: "https://example.invalid/flake",
		Branch:     "main",
		Account:    "alice",
	}}
	device := httpapi.Device{ID: "peer", Hostname: "target", Kind: "live"}
	value := newDeployForm(device, status)
	if value.values[deployRepository] != status.Registration.Repository {
		t.Fatalf("repository was not filled: %q", value.values[deployRepository])
	}
	if value.values[deployBranch] != "main" {
		t.Fatalf("branch was not filled: %q", value.values[deployBranch])
	}
	if value.values[deployHost] != "target" {
		t.Fatalf("host was not filled: %q", value.values[deployHost])
	}
	if value.values[deployAccount] != "alice" {
		t.Fatalf("account was not filled: %q", value.values[deployAccount])
	}
	if value.values[deployFirmware] != "efi" || len(value.choices[deployFirmware]) != 2 {
		t.Fatalf("firmware choices are missing: %q %+v", value.values[deployFirmware], value.choices[deployFirmware])
	}
	if value.values[deployClonePath] != "repos/nix-flake" {
		t.Fatalf("clone path default is missing: %q", value.values[deployClonePath])
	}
}

func TestDeployRequestFromValuesCarriesTargetOriginAndBranch(t *testing.T) {
	values := make([]string, 17)
	values[deployRepository] = "https://example.invalid/flake"
	values[deployBranch] = "main"
	values[deployTargetRepository] = "https://example.invalid/target"
	values[deployTargetBranch] = "release"
	values[deployClonePath] = "repos/nix-flake"
	values[deployHost] = "flake-config"
	values[deployHostname] = "custom-host"
	values[deployDisk] = "/dev/sda"
	values[deployAccount] = "alice"
	values[deployFirmware] = "efi"
	values[deployHomeMode] = "none"
	request := deployRequestFromValues(values, nil)
	if request.TargetRepository != "https://example.invalid/target" ||
		request.TargetBranch != "release" ||
		request.ClonePath != "repos/nix-flake" {
		t.Fatalf("target origin fields were not mapped: %+v", request)
	}
	if request.Host != "flake-config" || request.Hostname != "custom-host" {
		t.Fatalf("configuration and hostname were not mapped: %+v", request)
	}
}

func TestDeployFormAppliesTargetInfo(t *testing.T) {
	value := newDeployForm(
		httpapi.Device{ID: "peer", Hostname: "live", Kind: "live"},
		httpapi.Status{},
	)
	value.applyTarget(httpapi.TargetInfo{
		Registration: registration.Record{Host: "installed", Account: "den"},
		Firmware:     "bios",
		Disks: []httpapi.Disk{
			{Path: "/dev/nvme0n1", Type: "disk", Size: 100 << 30},
			{Path: "/dev/sdb", Type: "disk", Size: 100 << 30, Removable: true},
		},
	})
	if value.values[deployHost] != "installed" || value.values[deployAccount] != "den" {
		t.Fatalf("target registration was not applied: %+v", value.values)
	}
	if value.values[deployFirmware] != "bios" {
		t.Fatalf("firmware was not applied: %q", value.values[deployFirmware])
	}
	if value.values[deployDisk] != "/dev/nvme0n1" || len(value.choices[deployDisk]) != 1 {
		t.Fatalf("disk choices were not applied: %q %+v", value.values[deployDisk], value.choices[deployDisk])
	}
}

func TestEligibleDisksAppliesOjunyFilters(t *testing.T) {
	disks := []httpapi.Disk{
		{Path: "/dev/good", Type: "disk", Size: 100 << 30},
		{Path: "/dev/usb", Type: "disk", Size: 100 << 30, Transport: "usb"},
		{Path: "/dev/removable", Type: "disk", Size: 100 << 30, Removable: true},
		{Path: "/dev/readonly", Type: "disk", Size: 100 << 30, ReadOnly: true},
		{Path: "/dev/small", Type: "disk", Size: 4 << 30},
		{Path: "/dev/mounted", Type: "disk", Size: 100 << 30, Mountpoints: []string{"/"}},
		{Path: "/dev/child", Type: "disk", Size: 100 << 30, Children: []httpapi.Disk{{Mountpoints: []string{"/boot"}}}},
		{Path: "/dev/vfat", Type: "disk", Size: 100 << 30, Children: []httpapi.Disk{{FileSystem: "vfat"}}},
		{Path: "/dev/loop", Type: "loop", Size: 100 << 30},
	}
	eligible := eligibleDisks(disks)
	// A vfat child is usually an existing ESP on the internal disk, so it is
	// kept: the installer is allowed to wipe it.
	if len(eligible) != 2 || eligible[0].Path != "/dev/good" || eligible[1].Path != "/dev/vfat" {
		t.Fatalf("unexpected eligible disks: %+v", eligible)
	}
}

func TestDeployFormCyclesDiskChoices(t *testing.T) {
	value := newDeployForm(httpapi.Device{ID: "peer", Hostname: "peer"}, httpapi.Status{})
	value.choices[deployDisk] = []formChoice{
		{value: "/dev/a", label: "a"},
		{value: "/dev/b", label: "b"},
	}
	value.values[deployDisk] = "/dev/a"
	value.index = deployDisk
	value.cycle(1)
	if value.values[deployDisk] != "/dev/b" {
		t.Fatalf("right did not select the next disk: %q", value.values[deployDisk])
	}
	value.cycle(-1)
	if value.values[deployDisk] != "/dev/a" {
		t.Fatalf("left did not select the previous disk: %q", value.values[deployDisk])
	}
}

func TestTargetMessageFillsDeployForm(t *testing.T) {
	value := sampleModel()
	value.cursor = 1
	value.form = newDeployForm(value.devices[1], value.status)
	updated, _ := value.Update(targetMsg{
		deviceID: value.devices[1].ID,
		info: httpapi.TargetInfo{
			Disks: []httpapi.Disk{{Path: "/dev/nvme0n1", Type: "disk", Size: 100 << 30}},
		},
	})
	value = updated.(model)
	if value.form == nil || value.form.values[deployDisk] != "/dev/nvme0n1" {
		t.Fatalf("target disks were not applied: %+v", value.form)
	}
}

func TestISOForm(t *testing.T) {
	value := sampleModel()
	updated, _ := value.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("I")})
	value = updated.(model)
	if value.form == nil || value.form.kind != "iso" {
		t.Fatalf("ISO form was not opened: %+v", value.form)
	}
	if value.form.values[1] != "deploy-target-iso" {
		t.Fatalf("unexpected ISO default: %q", value.form.values[0])
	}
	view := value.View()
	if !strings.Contains(view, "ISO") || !strings.Contains(view, "output link") {
		t.Fatalf("ISO form view is missing fields:\n%s", view)
	}
}

func TestRegisterFormForSelf(t *testing.T) {
	value := sampleModel()
	value.status.Registration = registration.Record{
		Repository: "https://example.invalid/flake",
		Branch:     "main",
		Account:    "den",
	}
	updated, _ := value.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("n")})
	value = updated.(model)
	if value.form == nil || value.form.kind != "register" || value.form.deviceID != "self-fingerprint" {
		t.Fatalf("self register form was not opened: %+v", value.form)
	}
	if value.form.values[0] != "https://example.invalid/flake" || value.form.values[2] != "self" || value.form.values[3] != "den" {
		t.Fatalf("unexpected self register defaults: %+v", value.form.values)
	}
}

func TestMarkedDevicesAndKeysView(t *testing.T) {
	value := sampleModel()
	value.cursor = 1
	updated, _ := value.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(" ")})
	value = updated.(model)
	if !value.marked["peer-fingerprint"] {
		t.Fatal("space did not mark the device")
	}
	updated, command := value.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("e")})
	value = updated.(model)
	if command == nil {
		t.Fatal("re-deploy was not started for the marked device")
	}
	if len(value.marked) != 0 {
		t.Fatal("the marked set was not cleared")
	}

	updated, command = value.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("L")})
	value = updated.(model)
	if !value.keysView || command == nil {
		t.Fatal("keys view was not opened")
	}
	value.keys = []httpapi.KeyInfo{
		{Fingerprint: "SHA256:one", PublicKey: "ssh-ed25519 ONE", Selected: true},
		{Fingerprint: "SHA256:two", PublicKey: "ssh-ed25519 TWO"},
	}
	view := value.View()
	if !strings.Contains(view, "Management keys") || !strings.Contains(view, "SHA256:one") || !strings.Contains(view, "active") {
		t.Fatalf("keys view is missing keys:\n%s", view)
	}
	updated, _ = value.Update(tea.KeyMsg{Type: tea.KeyDown})
	value = updated.(model)
	updated, command = value.Update(tea.KeyMsg{Type: tea.KeyEnter})
	value = updated.(model)
	if command == nil {
		t.Fatal("selecting a key did not call the daemon")
	}
	updated, _ = value.Update(tea.KeyMsg{Type: tea.KeyEsc})
	value = updated.(model)
	if value.keysView {
		t.Fatal("escape did not close the keys view")
	}
}

func TestPanicRequiresTwoPresses(t *testing.T) {
	value := sampleModel()
	updated, command := value.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("!")})
	value = updated.(model)
	if value.confirm != "panic" || command != nil {
		t.Fatal("panic was not armed")
	}
	updated, command = value.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("!")})
	value = updated.(model)
	if value.confirm != "" || command == nil {
		t.Fatal("panic was not submitted")
	}
}

// INVENTORY: tui.14.1
// INVENTORY: tui.14.3
// INVENTORY: tui.14.4
func TestTruncate(t *testing.T) {
	if truncate("short", 10) != "short" {
		t.Fatal("short value changed")
	}
	value := truncate("abcdef", 4)
	if value != "abc…" {
		t.Fatalf("unexpected truncation %q", value)
	}
	if truncate("abcdef", 1) != "a" {
		t.Fatal("single character truncation failed")
	}
}

type contextError string

func (e contextError) Error() string {
	return string(e)
}
