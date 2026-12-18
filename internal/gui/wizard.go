package gui

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/glib/v2"
	gtk "github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/ojuny-project/nix-connect/internal/disks"
	"github.com/ojuny-project/nix-connect/internal/httpapi"
)

// branchRefreshDelay limits how often typing the flake URL starts an inspect.
const branchRefreshDelay = 500 * time.Millisecond

type wizardStep struct {
	name    string
	title   string
	build   func() gtk.Widgetter
	collect func() error
	enter   func()
}

// deployWizard is the guided deploy form. The first two pages are always
// present: the flake source and the target git setup. The remaining pages are
// built only after the daemon classifies the flake, so an Ojuny template and a
// generic flake each get their own tab set.
type deployWizard struct {
	app     *App
	devices []httpapi.Device
	live    bool

	dialog  *gtk.Dialog
	stack   *gtk.Stack
	sidebar *gtk.StackSidebar
	back    *gtk.Button
	next    *gtk.Button
	error   *gtk.Label

	steps   []wizardStep
	widgets []gtk.Widgetter
	index   int

	repository       *gtk.Entry
	branch           *gtk.Entry
	branchList       *gtk.Label
	branchRevision   int
	targetRepository *gtk.Entry
	targetBranch     *gtk.Entry
	clonePath        *gtk.Entry
	info             httpapi.FlakeInfo
	targetDisks      []httpapi.Disk
	targetFirmware   string
	targetHostname   string
	targetModel      string
	targetError      string

	host          *gtk.DropDown
	hostEntry     *gtk.Entry
	hostname      *gtk.Entry
	hostnameValue string

	user     *gtk.Entry
	fullname *gtk.Entry
	userPass *gtk.Entry
	shell    *gtk.DropDown

	timezone      *gtk.DropDown
	timezoneEntry *gtk.Entry
	locale        *gtk.Entry
	keymap        *gtk.Entry

	account   *gtk.Entry
	adminPass *gtk.Entry

	diskPicker *gtk.DropDown
	diskEntry  *gtk.Entry
	diskCustom *gtk.Box
	diskPaths  []string
	firmware   *gtk.DropDown
	espSize    *gtk.Entry
	fileSystem *gtk.DropDown
	swap       *gtk.DropDown
	encrypt    *gtk.Switch
	passphrase *gtk.Entry

	homeMode            *gtk.DropDown
	homeDisk            *gtk.DropDown
	homeDiskPaths       []string
	homeDiskField       *gtk.Box
	homePartition       *gtk.DropDown
	homePartitionPaths  []string
	homePartitionField  *gtk.Box
	homeFileSystem      *gtk.DropDown
	homeFileSystemField *gtk.Box
	homeEncrypt         *gtk.Switch
	homeEncryptField    *gtk.Box
	homePassphrase      *gtk.Entry
	homePassphraseField *gtk.Box

	summary *gtk.Box
}

func (a *App) deploy() {
	devices := a.selectedDevices()
	if len(devices) == 0 {
		a.showBanner("Select a device first.", true)
		return
	}
	wizard := &deployWizard{app: a, devices: devices}
	for _, device := range devices {
		if device.Kind == "live" {
			wizard.live = true
		}
	}
	wizard.open()
}

func (w *deployWizard) open() {
	w.dialog = gtk.NewDialog()
	w.dialog.SetTitle("Deploy")
	w.dialog.SetTransientFor(&w.app.window.Window)
	w.dialog.SetModal(true)
	w.dialog.SetDefaultSize(780, 640)
	w.dialog.AddButton("Cancel", int(gtk.ResponseCancel))
	w.dialog.ConnectResponse(func(int) { w.dialog.Close() })

	content := w.dialog.ContentArea()
	content.SetSpacing(10)

	body := gtk.NewBox(gtk.OrientationHorizontal, 14)
	body.SetVExpand(true)

	w.sidebar = gtk.NewStackSidebar()
	w.sidebar.SetSizeRequest(170, -1)
	body.Append(w.sidebar)

	w.stack = gtk.NewStack()
	w.stack.SetVhomogeneous(false)
	w.stack.SetHExpand(true)
	w.sidebar.SetStack(w.stack)
	w.stack.NotifyProperty("visible-child", func() {
		name := w.stack.VisibleChildName()
		for index, step := range w.steps {
			if step.name == name {
				w.index = index
			}
		}
		w.updateButtons()
	})
	scrolled := gtk.NewScrolledWindow()
	scrolled.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scrolled.SetVExpand(true)
	scrolled.SetHExpand(true)
	scrolled.SetChild(w.stack)
	body.Append(scrolled)
	content.Append(body)

	w.error = gtk.NewLabel("")
	w.error.AddCSSClass("nc-state-error")
	w.error.SetXAlign(0)
	w.error.SetWrap(true)
	w.error.SetWrapMode(pango.WrapWordChar)
	w.error.SetMaxWidthChars(64)
	w.error.SetVisible(false)
	content.Append(w.error)

	buttons := gtk.NewBox(gtk.OrientationHorizontal, 8)
	buttons.SetHAlign(gtk.AlignEnd)
	w.back = gtk.NewButtonWithLabel("Back")
	w.back.ConnectClicked(func() { w.previous() })
	w.next = gtk.NewButtonWithLabel("Next")
	w.next.AddCSSClass("suggested-action")
	w.next.ConnectClicked(func() { w.advance() })
	buttons.Append(w.back)
	buttons.Append(w.next)
	content.Append(buttons)

	w.addStep(wizardStep{
		name:  "source",
		title: "Git source",
		build: w.buildSource,
		collect: func() error {
			if valueEmpty(w.repository.Buffer().Text()) {
				return fmt.Errorf("a flake URL is required")
			}
			if valueEmpty(w.branch.Buffer().Text()) {
				return fmt.Errorf("a branch is required")
			}
			return nil
		},
	})
	w.addStep(wizardStep{
		name:  "target",
		title: "Target git setup",
		build: w.buildTargetGit,
	})
	w.index = 0
	w.show()
	w.dialog.Present()
}

func (w *deployWizard) addStep(step wizardStep) {
	widget := step.build()
	w.steps = append(w.steps, step)
	w.widgets = append(w.widgets, widget)
	w.stack.AddTitled(widget, step.name, step.title)
}

// resetSteps keeps the source and target git pages and drops everything that
// was built for a previous inspection.
func (w *deployWizard) resetSteps() {
	for _, widget := range w.widgets[2:] {
		w.stack.Remove(widget)
	}
	w.steps = w.steps[:2]
	w.widgets = w.widgets[:2]
}

func (w *deployWizard) show() {
	if w.index >= len(w.steps) {
		w.index = len(w.steps) - 1
	}
	step := w.steps[w.index]
	w.stack.SetVisibleChildName(step.name)
	if step.enter != nil {
		step.enter()
	}
	w.updateButtons()
	w.error.SetVisible(false)
}

func (w *deployWizard) updateButtons() {
	w.back.SetSensitive(w.index > 0)
	if w.index == len(w.steps)-1 {
		w.next.SetLabel("Install")
	} else {
		w.next.SetLabel("Next")
	}
}

func (w *deployWizard) previous() {
	if w.index == 0 {
		return
	}
	w.index--
	w.show()
}

func (w *deployWizard) advance() {
	step := w.steps[w.index]
	if step.collect != nil {
		if err := step.collect(); err != nil {
			w.showError(httpapi.CleanError(err.Error()))
			return
		}
	}
	if w.index == 1 {
		w.detect()
		return
	}
	if w.index == len(w.steps)-1 {
		w.submit()
		return
	}
	w.index++
	w.show()
}

func (w *deployWizard) showError(message string) {
	glib.IdleAdd(func() {
		w.error.SetText(message)
		w.error.SetVisible(true)
	})
}

// detect reads the flake and builds the page set for its flow. The URL is
// inspected over the daemon's connection, so the client never has to clone.
func (w *deployWizard) detect() {
	repository := strings.TrimSpace(w.repository.Buffer().Text())
	branch := strings.TrimSpace(w.branch.Buffer().Text())
	liveDevice := ""
	for _, device := range w.devices {
		if device.Kind == "live" {
			liveDevice = device.ID
			w.targetHostname = device.Hostname
			w.targetModel = device.Model
			break
		}
	}
	w.next.SetSensitive(false)
	w.next.SetLabel("Detecting...")
	go func() {
		ctx, cancel := w.app.withTimeout(120)
		defer cancel()
		info, err := w.app.client.InspectFlake(ctx, httpapi.FlakeInspectRequest{Repository: repository, Branch: branch})
		var target httpapi.TargetInfo
		var targetErr error
		if err == nil && liveDevice != "" {
			target, targetErr = w.app.client.Target(ctx, liveDevice)
		}
		glib.IdleAdd(func() {
			w.next.SetSensitive(true)
			if err != nil {
				w.showError("could not inspect the flake: " + httpapi.CleanError(err.Error()))
				w.updateButtons()
				return
			}
			w.info = info
			w.setBranchList(branchListText(info.Branches))
			w.targetDisks = target.Disks
			w.targetFirmware = target.Firmware
			if targetErr != nil {
				w.targetError = httpapi.CleanError(targetErr.Error())
			} else {
				w.targetError = ""
			}
			w.resetSteps()
			switch {
			case !w.live:
				w.buildInstalledSteps()
			case info.Ojuny:
				w.buildOjunySteps()
			default:
				w.buildGenericSteps()
			}
			w.index = 2
			w.show()
		})
	}()
}

func (w *deployWizard) buildSource() gtk.Widgetter {
	box := wizardPage("Git source", "nix-connect clones this flake on the daemon, checks whether it is an Ojuny template and then shows only the tabs that flow supports.")
	w.repository = wizardEntry(box, "Flake URL", "", false, "Git URL of the flake.")
	w.branch = wizardEntry(box, "Branch", "main", false, "Git branch to evaluate.")
	w.branchList = wizardBranchList(box)
	w.repository.ConnectChanged(func() { w.repositoryChanged() })
	return box
}

func (w *deployWizard) buildTargetGit() gtk.Widgetter {
	box := wizardPage("Target git setup", "The prepared repository is staged into the target user's home. The origin is what the installed clone uses for future rebuilds. The target branch defaults to the flake branch when empty.")
	w.targetRepository = wizardEntry(box, "Target origin repository", "", false, "Optional. Empty keeps the source URL as origin.")
	w.targetBranch = wizardEntry(box, "Target origin branch", "", false, "Optional. Empty copies the branch from the flake.")
	w.clonePath = wizardEntry(box, "Clone path", "repos/nix-flake", false, "Path inside the target home, relative to /home/<user>.")
	return box
}

// repositoryChanged refreshes the advisory branch list when the flake URL
// changes. The branch entry stays editable and a failed listing is ignored.
func (w *deployWizard) repositoryChanged() {
	if w.branchList == nil || w.repository == nil {
		return
	}
	repository := strings.TrimSpace(w.repository.Buffer().Text())
	w.branchRevision++
	revision := w.branchRevision
	if repository == "" {
		w.setBranchList("")
		return
	}
	w.setBranchList("Loading branches...")
	go func() {
		time.Sleep(branchRefreshDelay)
		glib.IdleAdd(func() {
			if revision != w.branchRevision {
				return
			}
			if repository != strings.TrimSpace(w.repository.Buffer().Text()) {
				return
			}
			w.fetchBranches(repository, "", revision)
		})
	}()
}

func (w *deployWizard) fetchBranches(repository, branch string, revision int) {
	go func() {
		ctx, cancel := w.app.withTimeout(30)
		defer cancel()
		info, err := w.app.client.InspectFlake(ctx, httpapi.FlakeInspectRequest{Repository: repository, Branch: branch})
		glib.IdleAdd(func() {
			if revision != w.branchRevision {
				return
			}
			if err != nil {
				w.setBranchList(branchListText(nil))
				return
			}
			w.setBranchList(branchListText(info.Branches))
		})
	}()
}

func (w *deployWizard) setBranchList(text string) {
	if w.branchList == nil {
		return
	}
	w.branchList.SetText(text)
	w.branchList.SetVisible(text != "")
}

func branchListText(branches []string) string {
	if len(branches) == 0 {
		return "No branches found."
	}
	return "Branches: " + strings.Join(branches, ", ")
}

func (w *deployWizard) selectedHost() string {
	if w.host != nil {
		return dropdownValue(w.host)
	}
	if w.hostEntry != nil {
		return strings.TrimSpace(w.hostEntry.Buffer().Text())
	}
	return ""
}

func (w *deployWizard) selectedHostname() string {
	if w.hostname != nil {
		return strings.TrimSpace(w.hostname.Buffer().Text())
	}
	return ""
}

func hostDefaultValue(hosts []string) string {
	if len(hosts) == 0 {
		return ""
	}
	return hosts[0]
}

func (w *deployWizard) buildConfiguration(box *gtk.Box) {
	if len(w.info.Hosts) > 0 {
		w.host = wizardDropDown(box, "Configuration", w.info.Hosts, "nixosConfigurations.<name> in the flake.")
		return
	}
	w.hostEntry = wizardEntry(box, "Configuration", "", false, "The flake exposes no nixosConfigurations; enter the attribute to build.")
}

func (w *deployWizard) buildHostname(box *gtk.Box, value, hint string) {
	if w.hostnameValue != "" {
		value = w.hostnameValue
	}
	w.hostname = wizardEntry(box, "Hostname", value, false, hint)
	w.hostname.Buffer().NotifyProperty("text", func() {
		w.hostnameValue = strings.TrimSpace(w.hostname.Buffer().Text())
	})
}

func (w *deployWizard) buildOjunySteps() {
	w.addStep(wizardStep{
		name:  "hostname",
		title: "Hostname",
		build: func() gtk.Widgetter {
			box := wizardPage("Hostname", "The hostname of the installed system. The Ojuny template prepares a configuration for this hostname.")
			value := hostDefaultValue(w.info.Hosts)
			if value == "" {
				value = "ojuny"
			}
			w.buildHostname(box, value, "Sets the hostname of the installed system and the configuration the template prepares.")
			return box
		},
		collect: func() error {
			if w.selectedHostname() == "" {
				return fmt.Errorf("a hostname is required")
			}
			return nil
		},
	})
	w.addStep(wizardStep{
		name:  "user",
		title: "User config",
		build: w.buildOjunyUser,
		collect: func() error {
			if valueEmpty(w.user.Buffer().Text()) {
				return fmt.Errorf("a user name is required")
			}
			if password := w.userPass.Buffer().Text(); password != "" && len(password) < 8 {
				return fmt.Errorf("the user password must be at least 8 characters")
			}
			return nil
		},
	})
	w.addStep(wizardStep{
		name:  "keyboard",
		title: "Keyboard/timezone",
		build: w.buildOjunyKeyboard,
		collect: func() error {
			if timezone := w.timezoneValue(); timezone == "" || timezone == "Select timezone" {
				return fmt.Errorf("a timezone is required")
			}
			return nil
		},
	})
	w.addStep(wizardStep{
		name:  "disk",
		title: "Disk format",
		build: w.buildOjunyPartition,
		collect: func() error {
			if valueEmpty(w.diskValue()) {
				return fmt.Errorf("a target disk is required")
			}
			if w.encrypt.Active() && w.passphrase.Buffer().Text() == "" {
				return fmt.Errorf("an encryption passphrase is required")
			}
			return nil
		},
	})
	w.addStep(wizardStep{
		name:    "home",
		title:   "Home drive",
		build:   w.buildOjunyHome,
		collect: w.validateHome,
		enter: func() {
			w.refreshHomeChoices()
			w.updateHomeVisibility()
		},
	})
	w.addStep(wizardStep{name: "summary", title: "Summary", build: w.buildSummary, enter: w.fillSummary})
	w.addStep(wizardStep{name: "install", title: "Install", build: w.buildInstall})
}

func (w *deployWizard) buildGenericSteps() {
	w.addStep(wizardStep{
		name:  "system",
		title: "Configuration",
		build: func() gtk.Widgetter {
			box := wizardPage("Configuration", "Select the flake configuration and optionally set the installed system's hostname.")
			w.buildConfiguration(box)
			w.buildHostname(box, "", "Optional. Sets networking.hostName on the installed system; empty keeps the flake value.")
			return box
		},
		collect: func() error {
			if w.selectedHost() == "" {
				return fmt.Errorf("a configuration is required")
			}
			return nil
		},
	})
	w.addStep(wizardStep{
		name:  "user",
		title: "User config",
		build: w.buildGenericUser,
	})
	w.addStep(wizardStep{
		name:  "disk",
		title: "Disk format",
		build: w.buildGenericPartition,
		collect: func() error {
			if valueEmpty(w.diskValue()) {
				return fmt.Errorf("a target disk is required")
			}
			return nil
		},
	})
	w.addStep(wizardStep{name: "summary", title: "Summary", build: w.buildSummary, enter: w.fillSummary})
	w.addStep(wizardStep{name: "install", title: "Install", build: w.buildInstall})
}

func (w *deployWizard) buildInstalledSteps() {
	w.addStep(wizardStep{
		name:  "system",
		title: "Configuration",
		build: func() gtk.Widgetter {
			box := wizardPage("Configuration", "Select the flake configuration and optionally set the installed system's hostname.")
			w.buildConfiguration(box)
			w.buildHostname(box, "", "Optional. Sets networking.hostName on the installed system; empty keeps the flake value.")
			return box
		},
		collect: func() error {
			if w.selectedHost() == "" {
				return fmt.Errorf("a configuration is required")
			}
			return nil
		},
	})
	w.addStep(wizardStep{name: "user", title: "User config", build: w.buildGenericUser})
	w.addStep(wizardStep{name: "summary", title: "Summary", build: w.buildSummary, enter: w.fillSummary})
	w.addStep(wizardStep{name: "install", title: "Install", build: w.buildInstall})
}

func (w *deployWizard) buildOjunyUser() gtk.Widgetter {
	box := wizardPage("User config", "The account written by the template's prepare-repo app. The password is hashed with mkpasswd and never reaches the repository.")
	w.user = wizardEntry(box, "User name", "", false, "The login account to create on the target.")
	w.fullname = wizardEntry(box, "Full name", "", false, "Display name for the account. Empty uses the user name.")
	w.userPass = wizardEntry(box, "Password", "", true, "At least 8 characters. Hashed before prepare-repo runs.")
	w.shell = wizardDropDown(box, "Shell", []string{"zsh", "bash", "fish"}, "Login shell for the account.")
	return box
}

func (w *deployWizard) buildOjunyKeyboard() gtk.Widgetter {
	box := wizardPage("Keyboard/timezone", "The same locale, keymap and timezone values the Calamares installer writes.")
	options := timezoneOptions()
	if len(options) > 0 {
		options = append([]string{"Select timezone"}, options...)
		w.timezone = wizardDropDown(box, "Timezone", options, "IANA zone from the system zone table.")
		w.timezone.SetEnableSearch(true)
		if current := currentTimezone(); current != "" {
			for index, option := range options {
				if option == current {
					w.timezone.SetSelected(uint(index))
					break
				}
			}
		}
	} else {
		w.timezoneEntry = wizardEntry(box, "Timezone", "", false, "IANA zone, for example Europe/Berlin.")
	}
	w.locale = wizardEntry(box, "Locale", "en_US.UTF-8", false, "LANG value written to the target configuration.")
	w.keymap = wizardEntry(box, "Keymap", "", false, "Console keymap, for example us or de.")
	return box
}

func (w *deployWizard) timezoneValue() string {
	if w.timezone != nil {
		return dropdownValue(w.timezone)
	}
	if w.timezoneEntry != nil {
		return strings.TrimSpace(w.timezoneEntry.Buffer().Text())
	}
	return ""
}

func (w *deployWizard) buildOjunyPartition() gtk.Widgetter {
	box := wizardPage("Disk format", "The Ojuny path partitions and formats the disk directly, then runs the template's regenerate-hardware app and nixos-install. It does not use disko.")
	w.buildDiskPicker(box)
	w.firmware = wizardDropDown(box, "Firmware", []string{"efi", "bios"}, "Detected from the target firmware; change only if the detection is wrong.")
	w.selectFirmware()
	w.espSize = wizardEntry(box, "ESP size", "4G", false, "Recommended 4G, minimum 32M. Used only for EFI.")
	w.fileSystem = wizardDropDown(box, "Root filesystem", []string{"ext4", "btrfs", "xfs", "f2fs"}, "Filesystem for the root partition.")
	w.swap = wizardDropDown(box, "Swap", []string{"none", "small", "suspend"}, "none, a small swap partition, or one large enough for suspend.")
	w.encrypt = wizardSwitch(box, "Encrypt the root partition", "LUKS2, matching the Calamares partition options.")
	w.passphrase = wizardEntry(box, "Encryption passphrase", "", true, "Required only when encryption is enabled.")
	return box
}

func (w *deployWizard) buildOjunyHome() gtk.Widgetter {
	box := wizardPage("Home drive", "Optionally use a second drive as /home. Reformat creates one Linux partition; existing mounts a partition without formatting. LUKS is optional for both modes and the boot passphrase is prompted by initrd.")
	w.homeMode = wizardDropDown(box, "Home mode", []string{"none", "reformat", "existing"}, "Use a second drive as /home, or keep /home on the root disk.")
	w.homeDisk, w.homeDiskField = wizardDropDownField(box, "Home disk", []string{"Select a home disk"}, "Whole disks only. The target disk, live medium, mounted, removable and USB devices are excluded.")
	w.homePartition, w.homePartitionField = wizardDropDownField(box, "Home partition", []string{"Select a home partition"}, "Existing ext4, btrfs, xfs, f2fs or LUKS partitions. The target disk, the ESP and mounted partitions are excluded.")
	w.homeFileSystem, w.homeFileSystemField = wizardDropDownField(box, "Home filesystem", []string{"ext4", "btrfs", "xfs", "f2fs"}, "Filesystem for a reformatted home disk. Existing partitions keep their filesystem.")
	w.homeEncrypt, w.homeEncryptField = wizardSwitchField(box, "Encrypt the home disk", "LUKS2 for reformat. Existing LUKS partitions are detected automatically. Reuses the root passphrase when root encryption is enabled; the boot passphrase is prompted by initrd and no keyfile is written.")
	w.homePassphrase, w.homePassphraseField = wizardEntryField(box, "Home encryption passphrase", "", true, "Required for an encrypted reformat or a LUKS existing partition unless it uses the root encryption passphrase.")
	w.refreshHomeChoices()
	w.homeMode.NotifyProperty("selected", func() { w.updateHomeVisibility() })
	w.homePartition.NotifyProperty("selected", func() { w.updateHomeVisibility() })
	w.homeEncrypt.NotifyProperty("active", func() { w.updateHomeVisibility() })
	if w.encrypt != nil {
		w.encrypt.NotifyProperty("active", func() { w.updateHomeVisibility() })
	}
	if w.passphrase != nil {
		w.passphrase.Buffer().NotifyProperty("text", func() { w.updateHomeVisibility() })
	}
	w.updateHomeVisibility()
	return box
}

func (w *deployWizard) refreshHomeChoices() {
	if w.homeDisk == nil || w.homePartition == nil {
		return
	}
	rootDisk := w.diskValue()

	diskCandidates := disks.HomeDisks(w.targetDisks, rootDisk)
	diskLabels := make([]string, 0, len(diskCandidates)+1)
	diskPaths := make([]string, 0, len(diskCandidates)+1)
	diskLabels = append(diskLabels, "Select a home disk")
	diskPaths = append(diskPaths, "")
	for _, disk := range diskCandidates {
		diskLabels = append(diskLabels, disks.Label(disk))
		diskPaths = append(diskPaths, disk.Path)
	}
	currentDisk := w.homeDiskValue()
	w.homeDiskPaths = diskPaths
	w.homeDisk.SetModel(gtk.NewStringList(diskLabels))
	diskSelection := indexOfPath(diskPaths, currentDisk)
	if diskSelection < 0 {
		diskSelection = 0
	}
	w.homeDisk.SetSelected(uint(diskSelection))

	partitionCandidates := disks.HomePartitions(w.targetDisks, rootDisk)
	partitionLabels := make([]string, 0, len(partitionCandidates)+1)
	partitionPaths := make([]string, 0, len(partitionCandidates)+1)
	partitionLabels = append(partitionLabels, "Select a home partition")
	partitionPaths = append(partitionPaths, "")
	for _, partition := range partitionCandidates {
		partitionLabels = append(partitionLabels, disks.PartitionLabel(partition))
		partitionPaths = append(partitionPaths, partition.Path)
	}
	currentPartition := w.homePartitionValue()
	w.homePartitionPaths = partitionPaths
	w.homePartition.SetModel(gtk.NewStringList(partitionLabels))
	partitionSelection := indexOfPath(partitionPaths, currentPartition)
	if partitionSelection < 0 {
		partitionSelection = 0
	}
	w.homePartition.SetSelected(uint(partitionSelection))
}

func indexOfPath(paths []string, path string) int {
	if path == "" {
		return -1
	}
	for index, candidate := range paths {
		if candidate == path {
			return index
		}
	}
	return -1
}

type homeFieldVisibility struct {
	disk       bool
	partition  bool
	fileSystem bool
	encrypt    bool
	passphrase bool
}

func homeFieldVisibilityFor(mode string, encrypt bool, existingFileSystem string, rootShared bool) homeFieldVisibility {
	switch mode {
	case "reformat":
		return homeFieldVisibility{
			disk:       true,
			fileSystem: true,
			encrypt:    true,
			passphrase: encrypt && !rootShared,
		}
	case "existing":
		return homeFieldVisibility{
			partition:  true,
			passphrase: disks.IsLUKS(existingFileSystem),
		}
	default:
		return homeFieldVisibility{}
	}
}

func (w *deployWizard) updateHomeVisibility() {
	if w.homeMode == nil {
		return
	}
	visibility := homeFieldVisibilityFor(
		selectedString(w.homeMode),
		w.homeEncryptEnabled(),
		w.homePartitionFileSystem(),
		w.rootEncryptionShared(),
	)
	setFieldVisible(w.homeDiskField, visibility.disk)
	setFieldVisible(w.homePartitionField, visibility.partition)
	setFieldVisible(w.homeFileSystemField, visibility.fileSystem)
	setFieldVisible(w.homeEncryptField, visibility.encrypt)
	setFieldVisible(w.homePassphraseField, visibility.passphrase)
}

func setFieldVisible(field *gtk.Box, visible bool) {
	if field != nil {
		field.SetVisible(visible)
	}
}

func (w *deployWizard) homeDiskValue() string {
	if w.homeDisk == nil {
		return ""
	}
	index := int(w.homeDisk.Selected())
	if index < 0 || index >= len(w.homeDiskPaths) {
		return ""
	}
	return w.homeDiskPaths[index]
}

func (w *deployWizard) homePartitionValue() string {
	if w.homePartition == nil {
		return ""
	}
	index := int(w.homePartition.Selected())
	if index < 0 || index >= len(w.homePartitionPaths) {
		return ""
	}
	return w.homePartitionPaths[index]
}

func (w *deployWizard) homeEncryptEnabled() bool {
	return w.homeEncrypt != nil && w.homeEncrypt.Active()
}

func (w *deployWizard) homePassphraseValue() string {
	if w.homePassphrase == nil {
		return ""
	}
	return w.homePassphrase.Buffer().Text()
}

func (w *deployWizard) homePartitionFileSystem() string {
	return disks.PartitionFileSystem(w.targetDisks, w.homePartitionValue())
}

func (w *deployWizard) rootPassphraseValue() string {
	if w.passphrase == nil {
		return ""
	}
	return w.passphrase.Buffer().Text()
}

func (w *deployWizard) rootEncryptionShared() bool {
	return w.encrypt != nil && w.encrypt.Active() && w.rootPassphraseValue() != ""
}

func (w *deployWizard) validateHome() error {
	switch selectedString(w.homeMode) {
	case "reformat":
		if w.homeDiskValue() == "" {
			return fmt.Errorf("a home disk is required for reformat")
		}
		if w.homeDiskValue() == w.diskValue() {
			return fmt.Errorf("the home disk must differ from the target disk")
		}
		if w.homeEncryptEnabled() && !w.rootEncryptionShared() && w.homePassphraseValue() == "" {
			return fmt.Errorf("a home encryption passphrase is required")
		}
	case "existing":
		if w.homePartitionValue() == "" {
			return fmt.Errorf("a home partition is required for existing")
		}
		if disks.IsLUKS(w.homePartitionFileSystem()) && !w.rootEncryptionShared() && w.homePassphraseValue() == "" {
			return fmt.Errorf("a passphrase is required for the LUKS home partition")
		}
	}
	return nil
}

func (w *deployWizard) buildGenericUser() gtk.Widgetter {
	box := wizardPage("User config", "A non-Ojuny flake is deployed as-is. The flake must provide its own disko layout, the same shape nixos-anywhere expects.")
	w.account = wizardEntry(box, "Account", "", false, "Login account on the target.")
	w.adminPass = wizardEntry(box, "Password", "", true, "Sudo password for that account. Leave empty when it has passwordless sudo.")
	return box
}

func (w *deployWizard) buildGenericPartition() gtk.Widgetter {
	box := wizardPage("Disk format", "The flake's own disko configuration partitions the disk. nix-connect runs it and then nixos-install.")
	w.buildDiskPicker(box)
	w.firmware = wizardDropDown(box, "Firmware", []string{"efi", "bios"}, "Detected from the target firmware; change only if the detection is wrong.")
	w.selectFirmware()
	return box
}

// buildDiskPicker lists the whole disks the target reported. The live USB is
// filtered out by the shared disk rules, so the unknown device's internal disk
// is the default. A manual path stays available for unusual hardware.
func (w *deployWizard) buildDiskPicker(box *gtk.Box) {
	eligible := disks.Eligible(w.targetDisks)
	labels := make([]string, 0, len(eligible)+2)
	paths := make([]string, 0, len(eligible)+2)
	labels = append(labels, "Select a disk")
	paths = append(paths, "")
	for _, disk := range eligible {
		labels = append(labels, disks.Label(disk))
		paths = append(paths, disk.Path)
	}
	labels = append(labels, "Enter a path manually")
	paths = append(paths, "")
	w.diskPaths = paths

	hint := "No whole disk was found on the target. Enter a device path."
	if w.targetError != "" {
		hint = "Could not read the target disks: " + w.targetError
	} else if len(eligible) == 1 {
		hint = "Detected on " + w.targetName() + ". One whole disk is available."
	} else if len(eligible) > 1 {
		hint = "Detected on " + w.targetName() + ". The live USB is excluded."
	}
	w.diskPicker = wizardDropDown(box, "Disk", labels, hint)

	custom := gtk.NewBox(gtk.OrientationVertical, 3)
	label := gtk.NewLabel("Device path")
	label.AddCSSClass("nc-field-label")
	label.SetXAlign(0)
	custom.Append(label)
	w.diskEntry = gtk.NewEntry()
	w.diskEntry.SetHExpand(true)
	w.diskEntry.SetPlaceholderText("/dev/nvme0n1")
	custom.Append(w.diskEntry)
	note := gtk.NewLabel("Used only when the disk is not in the detected list.")
	note.AddCSSClass("nc-muted")
	note.SetXAlign(0)
	note.SetWrap(true)
	note.SetWrapMode(pango.WrapWordChar)
	note.SetMaxWidthChars(64)
	custom.Append(note)
	box.Append(custom)
	w.diskCustom = custom

	w.diskPicker.NotifyProperty("selected", func() {
		if w.diskCustom != nil {
			w.diskCustom.SetVisible(w.selectedDiskIndex() == len(w.diskPaths)-1)
		}
		w.refreshHomeChoices()
	})
	w.diskEntry.Buffer().NotifyProperty("text", func() {
		w.refreshHomeChoices()
	})
	switch {
	case len(eligible) == 1:
		w.diskPicker.SetSelected(1)
	case len(eligible) == 0:
		w.diskPicker.SetSelected(uint(len(labels) - 1))
	default:
		w.diskPicker.SetSelected(0)
	}
	w.diskCustom.SetVisible(w.selectedDiskIndex() == len(w.diskPaths)-1)
}

func (w *deployWizard) selectedDiskIndex() int {
	if w.diskPicker == nil {
		return -1
	}
	return int(w.diskPicker.Selected())
}

func (w *deployWizard) targetName() string {
	if w.targetModel != "" {
		return w.targetModel
	}
	return fallback(w.targetHostname, "the target")
}

func (w *deployWizard) diskValue() string {
	index := w.selectedDiskIndex()
	if index < 0 || index >= len(w.diskPaths) {
		return ""
	}
	if index == len(w.diskPaths)-1 {
		if w.diskEntry != nil {
			return strings.TrimSpace(w.diskEntry.Buffer().Text())
		}
		return ""
	}
	return w.diskPaths[index]
}

func (w *deployWizard) selectFirmware() {
	if w.targetFirmware == "bios" {
		w.firmware.SetSelected(1)
	}
}

func (w *deployWizard) buildSummary() gtk.Widgetter {
	box := wizardPage("Summary", "Review the values. The same values are used for every selected device.")
	w.summary = gtk.NewBox(gtk.OrientationVertical, 6)
	box.Append(w.summary)
	return box
}

func (w *deployWizard) buildInstall() gtk.Widgetter {
	box := wizardPage("Install", "Deploy starts the job on every selected device and returns immediately. Watch the Jobs window for the install phases.")
	text := gtk.NewLabel(fmt.Sprintf("%d devices selected. Press Install to start.", len(w.devices)))
	text.SetXAlign(0)
	text.SetWrap(true)
	text.SetWrapMode(pango.WrapWordChar)
	text.SetMaxWidthChars(64)
	box.Append(text)
	return box
}

func (w *deployWizard) targetBranchEntry() string {
	if w.targetBranch == nil {
		return ""
	}
	return strings.TrimSpace(w.targetBranch.Buffer().Text())
}

func effectiveTargetBranch(source, target string) string {
	target = strings.TrimSpace(target)
	if target != "" {
		return target
	}
	return strings.TrimSpace(source)
}

func (w *deployWizard) fillSummary() {
	clearBox(w.summary)
	flow := "Generic flake (its own disko)"
	switch {
	case !w.live:
		flow = "Installed device (deploy-rs)"
	case w.info.Ojuny:
		flow = "Ojuny template"
	}
	sourceBranch := strings.TrimSpace(w.branch.Buffer().Text())
	rows := [][2]string{
		{"Flake", strings.TrimSpace(w.repository.Buffer().Text())},
		{"Branch", sourceBranch},
		{"Target origin", strings.TrimSpace(w.targetRepository.Buffer().Text())},
		{"Target branch", effectiveTargetBranch(sourceBranch, w.targetBranchEntry())},
		{"Clone path", strings.TrimSpace(w.clonePath.Buffer().Text())},
		{"Flow", flow},
	}
	if w.live && w.info.Ojuny {
		rows = append(rows, [2]string{"Hostname", w.selectedHostname()})
	} else {
		hostname := w.selectedHostname()
		if hostname == "" {
			hostname = "(flake default)"
		}
		rows = append(rows,
			[2]string{"Configuration", w.selectedHost()},
			[2]string{"Hostname", hostname},
		)
	}
	rows = append(rows, [2]string{"Devices", fmt.Sprintf("%d selected", len(w.devices))})
	if w.live && w.info.Ojuny {
		rows = append(rows,
			[2]string{"User", w.user.Buffer().Text()},
			[2]string{"Shell", selectedString(w.shell)},
			[2]string{"Timezone", w.timezoneValue()},
			[2]string{"Locale", w.locale.Buffer().Text()},
			[2]string{"Keymap", w.keymap.Buffer().Text()},
			[2]string{"Filesystem", selectedString(w.fileSystem)},
			[2]string{"Swap", selectedString(w.swap)},
			[2]string{"ESP size", w.espSize.Buffer().Text()},
			[2]string{"Encrypt", boolText(w.encrypt.Active())},
		)
		rows = append(rows, homeSummaryRows(
			selectedString(w.homeMode),
			w.homeDiskValue(),
			w.homePartitionValue(),
			selectedString(w.homeFileSystem),
			homeEncryptionText(selectedString(w.homeMode), w.homeEncryptEnabled(), w.homePartitionFileSystem(), w.homePassphraseValue(), w.rootPassphraseValue(), w.encrypt != nil && w.encrypt.Active()),
		)...)
	} else {
		rows = append(rows, [2]string{"Account", w.account.Buffer().Text()})
	}
	if w.live {
		rows = append(rows, [2]string{"Disk", w.diskValue()}, [2]string{"Firmware", selectedString(w.firmware)})
	}
	for _, row := range rows {
		w.summary.Append(summaryRow(row[0], row[1]))
	}
	section(w.summary, "Targets")
	for _, device := range w.devices {
		label, value := deviceSummary(device)
		w.summary.Append(summaryRow(label, value))
	}
}

// deviceSummary is the line shown for one selected device in the deploy
// summary: short ID, hostname, model and whether it will be installed or updated.
func deviceSummary(device httpapi.Device) (string, string) {
	name := fallback(device.Hostname, "unknown hostname")
	if device.Model != "" {
		name += "  " + device.Model
	}
	action := "update (deploy-rs)"
	if device.Kind == "live" {
		action = "install (live)"
	}
	return deviceShortID(device), name + "  " + action
}

func (w *deployWizard) request() httpapi.DeployRequest {
	hostname := w.selectedHostname()
	host := w.selectedHost()
	if w.live && w.info.Ojuny {
		host = hostname
	}
	request := httpapi.DeployRequest{
		Repository:       strings.TrimSpace(w.repository.Buffer().Text()),
		Branch:           strings.TrimSpace(w.branch.Buffer().Text()),
		TargetRepository: strings.TrimSpace(w.targetRepository.Buffer().Text()),
		TargetBranch:     w.targetBranchEntry(),
		ClonePath:        strings.TrimSpace(w.clonePath.Buffer().Text()),
		Host:             host,
		Hostname:         hostname,
		Ojuny:            w.live && w.info.Ojuny,
	}
	if w.live && w.info.Ojuny {
		request.Disk = strings.TrimSpace(w.diskValue())
		request.Firmware = selectedString(w.firmware)
		request.User = strings.TrimSpace(w.user.Buffer().Text())
		request.Fullname = strings.TrimSpace(w.fullname.Buffer().Text())
		request.UserPassword = w.userPass.Buffer().Text()
		request.Shell = selectedString(w.shell)
		request.Timezone = w.timezoneValue()
		request.Locale = strings.TrimSpace(w.locale.Buffer().Text())
		request.Keymap = strings.TrimSpace(w.keymap.Buffer().Text())
		request.FileSystem = selectedString(w.fileSystem)
		request.Swap = selectedString(w.swap)
		request.ESPSize = strings.TrimSpace(w.espSize.Buffer().Text())
		request.Encrypt = w.encrypt.Active()
		request.DiskPassphrase = w.passphrase.Buffer().Text()
		request.HomeMode = selectedString(w.homeMode)
		switch request.HomeMode {
		case "reformat":
			request.HomeDisk = w.homeDiskValue()
			request.HomeFileSystem = selectedString(w.homeFileSystem)
			request.HomeEncrypt = w.homeEncryptEnabled()
			if request.HomeEncrypt && !w.rootEncryptionShared() {
				request.HomePassphrase = w.homePassphraseValue()
			}
		case "existing":
			request.HomePartition = w.homePartitionValue()
			if disks.IsLUKS(w.homePartitionFileSystem()) {
				request.HomePassphrase = w.homePassphraseValue()
			}
		}
		request.Account = request.User
	} else {
		request.Account = strings.TrimSpace(w.account.Buffer().Text())
		request.Password = w.adminPass.Buffer().Text()
		if w.live {
			request.Disk = strings.TrimSpace(w.diskValue())
			request.Firmware = selectedString(w.firmware)
		}
	}
	return request
}

func (w *deployWizard) validateAll() error {
	for _, step := range w.steps {
		if step.collect == nil {
			continue
		}
		if err := step.collect(); err != nil {
			return err
		}
	}
	return nil
}

func (w *deployWizard) submit() {
	if err := w.validateAll(); err != nil {
		w.showError(httpapi.CleanError(err.Error()))
		return
	}
	request := w.request()
	w.dialog.Close()
	w.app.forEachSelected(func(device httpapi.Device) error {
		ctx, cancel := w.app.withTimeout(30)
		defer cancel()
		_, err := w.app.client.Deploy(ctx, device.ID, request)
		return err
	}, "deploy accepted")
}

func wizardPage(title, description string) *gtk.Box {
	box := gtk.NewBox(gtk.OrientationVertical, 8)
	heading := gtk.NewLabel(title)
	heading.AddCSSClass("nc-title")
	heading.SetXAlign(0)
	box.Append(heading)
	text := gtk.NewLabel(description)
	text.SetXAlign(0)
	text.SetWrap(true)
	text.SetWrapMode(pango.WrapWordChar)
	text.SetMaxWidthChars(64)
	text.AddCSSClass("nc-muted")
	box.Append(text)
	return box
}

func wizardEntry(box *gtk.Box, label, value string, password bool, hint string) *gtk.Entry {
	entry, _ := wizardEntryField(box, label, value, password, hint)
	return entry
}

func wizardEntryField(box *gtk.Box, label, value string, password bool, hint string) (*gtk.Entry, *gtk.Box) {
	field := gtk.NewBox(gtk.OrientationVertical, 3)
	text := gtk.NewLabel(label)
	text.AddCSSClass("nc-field-label")
	text.SetXAlign(0)
	field.Append(text)
	entry := gtk.NewEntry()
	entry.SetHExpand(true)
	if password {
		entry.SetVisibility(false)
	}
	if value != "" {
		entry.Buffer().SetText(value, -1)
	}
	field.Append(entry)
	if hint != "" {
		note := gtk.NewLabel(hint)
		note.AddCSSClass("nc-muted")
		note.SetXAlign(0)
		note.SetWrap(true)
		note.SetWrapMode(pango.WrapWordChar)
		note.SetMaxWidthChars(64)
		field.Append(note)
	}
	box.Append(field)
	return entry, field
}

// wizardBranchList shows the remote branches below the editable branch entry.
func wizardBranchList(box *gtk.Box) *gtk.Label {
	label := gtk.NewLabel("")
	label.AddCSSClass("nc-muted")
	label.SetXAlign(0)
	label.SetWrap(true)
	label.SetWrapMode(pango.WrapWordChar)
	label.SetMaxWidthChars(64)
	label.SetSelectable(true)
	label.SetVisible(false)
	box.Append(label)
	return label
}

func wizardDropDown(box *gtk.Box, label string, options []string, hint string) *gtk.DropDown {
	dropdown, _ := wizardDropDownField(box, label, options, hint)
	return dropdown
}

func wizardDropDownField(box *gtk.Box, label string, options []string, hint string) (*gtk.DropDown, *gtk.Box) {
	field := gtk.NewBox(gtk.OrientationVertical, 3)
	text := gtk.NewLabel(label)
	text.AddCSSClass("nc-field-label")
	text.SetXAlign(0)
	field.Append(text)
	dropdown := gtk.NewDropDownFromStrings(options)
	dropdown.SetHExpand(true)
	field.Append(dropdown)
	if hint != "" {
		note := gtk.NewLabel(hint)
		note.AddCSSClass("nc-muted")
		note.SetXAlign(0)
		note.SetWrap(true)
		note.SetWrapMode(pango.WrapWordChar)
		note.SetMaxWidthChars(64)
		field.Append(note)
	}
	box.Append(field)
	return dropdown, field
}

func wizardSwitch(box *gtk.Box, label, hint string) *gtk.Switch {
	toggle, _ := wizardSwitchField(box, label, hint)
	return toggle
}

func wizardSwitchField(box *gtk.Box, label, hint string) (*gtk.Switch, *gtk.Box) {
	container := gtk.NewBox(gtk.OrientationVertical, 3)
	field := gtk.NewBox(gtk.OrientationHorizontal, 8)
	text := gtk.NewLabel(label)
	text.SetXAlign(0)
	text.SetHExpand(true)
	field.Append(text)
	toggle := gtk.NewSwitch()
	field.Append(toggle)
	container.Append(field)
	if hint != "" {
		note := gtk.NewLabel(hint)
		note.AddCSSClass("nc-muted")
		note.SetXAlign(0)
		note.SetWrap(true)
		note.SetWrapMode(pango.WrapWordChar)
		note.SetMaxWidthChars(64)
		container.Append(note)
	}
	box.Append(container)
	return toggle, container
}

func selectedString(dropdown *gtk.DropDown) string {
	if dropdown == nil {
		return ""
	}
	return dropdownValue(dropdown)
}

func dropdownValue(dropdown *gtk.DropDown) string {
	item := dropdown.SelectedItem()
	if item == nil {
		return ""
	}
	if object, ok := item.Cast().(*gtk.StringObject); ok {
		return object.String()
	}
	return ""
}

func boolText(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}

// homeSummaryRows is the /home section of the deploy summary. Reformat shows
// the disk, filesystem and encryption; existing shows the partition and whether
// it is LUKS.
func homeSummaryRows(mode, disk, partition, fileSystem, encryption string) [][2]string {
	switch mode {
	case "reformat":
		return [][2]string{
			{"Home mode", mode},
			{"Home disk", disk},
			{"Home filesystem", fileSystem},
			{"Home encryption", encryption},
		}
	case "existing":
		return [][2]string{
			{"Home mode", mode},
			{"Home partition", partition},
			{"Home encryption", encryption},
		}
	default:
		return [][2]string{{"Home mode", "none"}}
	}
}

// homeEncryptionText summarises the optional home encryption without exposing
// any passphrase. Existing LUKS partitions are detected from their filesystem
// marker.
func homeEncryptionText(mode string, reformatEncrypt bool, existingFileSystem, homePassphrase, rootPassphrase string, rootEncrypt bool) string {
	rootShared := rootEncrypt && rootPassphrase != ""
	switch mode {
	case "reformat":
		if !reformatEncrypt {
			return "none"
		}
		if rootShared {
			return "LUKS (root passphrase)"
		}
		return "LUKS"
	case "existing":
		if !strings.EqualFold(existingFileSystem, "crypto_LUKS") {
			return "none"
		}
		if !rootShared {
			return "LUKS"
		}
		if homePassphrase == "" || homePassphrase == rootPassphrase {
			return "LUKS (root passphrase)"
		}
		return "LUKS (adds root passphrase key)"
	default:
		return "none"
	}
}

// timezoneOptions reads the IANA zone table the same way the live ISO does.
func timezoneOptions() []string {
	for _, path := range []string{"/etc/zoneinfo/zone.tab", "/usr/share/zoneinfo/zone.tab"} {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var options []string
		for _, line := range strings.Split(string(data), "\n") {
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			fields := strings.Split(line, "\t")
			if len(fields) < 3 {
				continue
			}
			options = append(options, fields[2])
		}
		if len(options) > 0 {
			sort.Strings(options)
			return options
		}
	}
	return nil
}

// currentTimezone turns the /etc/localtime symlink into an IANA zone name.
func currentTimezone() string {
	target, err := os.Readlink("/etc/localtime")
	if err != nil {
		return ""
	}
	marker := "zoneinfo/"
	index := strings.LastIndex(target, marker)
	if index < 0 {
		return ""
	}
	return strings.TrimPrefix(filepath.ToSlash(target[index+len(marker):]), "/")
}

func summaryRow(label, value string) *gtk.Box {
	row := gtk.NewBox(gtk.OrientationHorizontal, 12)
	name := gtk.NewLabel(label)
	name.AddCSSClass("nc-muted")
	name.SetXAlign(0)
	name.SetSizeRequest(120, -1)
	row.Append(name)
	text := gtk.NewLabel(value)
	text.SetXAlign(0)
	text.SetWrap(true)
	text.SetWrapMode(pango.WrapWordChar)
	text.SetMaxWidthChars(64)
	text.SetSelectable(true)
	text.SetHExpand(true)
	row.Append(text)
	return row
}
