package gui

import (
	"fmt"
	"strings"

	"github.com/diamondburned/gotk4/pkg/glib/v2"
	gtk "github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/ojuny-project/nix-connect/internal/httpapi"
)

type wizardStep struct {
	name    string
	build   func() gtk.Widgetter
	collect func() error
	enter   func()
}

// deployWizard is the guided deploy form. The first page identifies the flake.
// Only after the flake is classified does the wizard build the pages for the
// matching flow: the Ojuny template flow or the generic disko flow.
type deployWizard struct {
	app     *App
	devices []httpapi.Device
	live    bool

	dialog *gtk.Dialog
	stack  *gtk.Stack
	back   *gtk.Button
	next   *gtk.Button
	error  *gtk.Label

	steps   []wizardStep
	widgets []gtk.Widgetter
	index   int

	repository *gtk.Entry
	branch     *gtk.Entry
	info       httpapi.FlakeInfo

	host       *gtk.DropDown
	hostEntry  *gtk.Entry
	user       *gtk.Entry
	fullname   *gtk.Entry
	userPass   *gtk.Entry
	shell      *gtk.DropDown
	timezone   *gtk.Entry
	locale     *gtk.Entry
	keymap     *gtk.Entry
	account    *gtk.Entry
	adminPass  *gtk.Entry
	disk       *gtk.Entry
	firmware   *gtk.DropDown
	espSize    *gtk.Entry
	fileSystem *gtk.DropDown
	swap       *gtk.DropDown
	encrypt    *gtk.Switch
	passphrase *gtk.Entry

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
	w.dialog.SetDefaultSize(620, 560)
	w.dialog.AddButton("Cancel", int(gtk.ResponseCancel))
	w.dialog.ConnectResponse(func(int) { w.dialog.Close() })

	content := w.dialog.ContentArea()
	content.SetSpacing(10)

	w.stack = gtk.NewStack()
	w.stack.SetVhomogeneous(false)
	scrolled := gtk.NewScrolledWindow()
	scrolled.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scrolled.SetVExpand(true)
	scrolled.SetChild(w.stack)
	content.Append(scrolled)

	w.error = gtk.NewLabel("")
	w.error.AddCSSClass("nc-state-error")
	w.error.SetXAlign(0)
	w.error.SetWrap(true)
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
	w.show()
	w.dialog.Present()
}

func (w *deployWizard) addStep(step wizardStep) {
	widget := step.build()
	w.steps = append(w.steps, step)
	w.widgets = append(w.widgets, widget)
	w.stack.AddNamed(widget, step.name)
}

func (w *deployWizard) resetSteps() {
	for _, widget := range w.widgets[1:] {
		w.stack.Remove(widget)
	}
	w.steps = w.steps[:1]
	w.widgets = w.widgets[:1]
}

func (w *deployWizard) show() {
	step := w.steps[w.index]
	w.stack.SetVisibleChildName(step.name)
	w.back.SetSensitive(w.index > 0)
	if w.index == 0 {
		w.next.SetLabel("Next")
	} else if w.index == len(w.steps)-1 {
		w.next.SetLabel("Deploy")
	} else {
		w.next.SetLabel("Next")
	}
	w.error.SetVisible(false)
	if step.enter != nil {
		step.enter()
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
			w.showError(err.Error())
			return
		}
	}
	if w.index == 0 {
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
	gtkIdle(func() {
		w.error.SetText(message)
		w.error.SetVisible(true)
	})
}

func gtkIdle(function func()) {
	glib.IdleAdd(function)
}

// detect reads the flake and builds the page set for its flow. The URL is
// inspected over the daemon's connection, so the client never has to clone.
func (w *deployWizard) detect() {
	repository := strings.TrimSpace(w.repository.Buffer().Text())
	branch := strings.TrimSpace(w.branch.Buffer().Text())
	w.next.SetSensitive(false)
	w.next.SetLabel("Detecting...")
	go func() {
		ctx, cancel := w.app.withTimeout(120)
		defer cancel()
		info, err := w.app.client.InspectFlake(ctx, httpapi.FlakeInspectRequest{Repository: repository, Branch: branch})
		glib.IdleAdd(func() {
			w.next.SetSensitive(true)
			w.next.SetLabel("Next")
			if err != nil {
				w.showError("could not inspect the flake: " + err.Error())
				return
			}
			w.info = info
			w.resetSteps()
			switch {
			case !w.live:
				w.buildInstalledSteps()
			case info.Ojuny:
				w.buildOjunySteps()
			default:
				w.buildGenericSteps()
			}
			w.index = 1
			w.show()
		})
	}()
}

func (w *deployWizard) buildSource() gtk.Widgetter {
	box := wizardPage("Flake source", "nix-connect clones the flake on the daemon, checks whether it is an Ojuny template and then shows only the options that flow supports.")
	w.repository = wizardEntry(box, "Flake URL", "", false, "Git URL of the flake, or a path: URL for a local flake.")
	w.branch = wizardEntry(box, "Branch", "main", false, "Git branch to evaluate.")
	return box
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

func (w *deployWizard) buildHost(box *gtk.Box) {
	if len(w.info.Hosts) > 0 {
		w.host = wizardDropDown(box, "Hostname", w.info.Hosts, "nixosConfigurations.<hostname> scanned from the flake.")
		return
	}
	w.hostEntry = wizardEntry(box, "Hostname", "", false, "The flake exposes no nixosConfigurations; enter the attribute to build.")
}

func (w *deployWizard) buildOjunySteps() {
	w.addStep(wizardStep{
		name:  "system",
		build: w.buildOjunySystem,
		collect: func() error {
			if w.selectedHost() == "" {
				return fmt.Errorf("a hostname is required")
			}
			if valueEmpty(w.user.Buffer().Text()) {
				return fmt.Errorf("a user name is required")
			}
			if w.userPass.Buffer().Text() != "" && len(w.userPass.Buffer().Text()) < 8 {
				return fmt.Errorf("the user password must be at least 8 characters")
			}
			return nil
		},
	})
	w.addStep(wizardStep{
		name:  "partition",
		build: w.buildOjunyPartition,
		collect: func() error {
			if valueEmpty(w.disk.Buffer().Text()) {
				return fmt.Errorf("a target disk is required")
			}
			if w.encrypt.Active() && w.passphrase.Buffer().Text() == "" {
				return fmt.Errorf("an encryption passphrase is required")
			}
			return nil
		},
	})
	w.addStep(wizardStep{
		name:  "summary",
		build: w.buildSummary,
		enter: w.fillSummary,
	})
}

func (w *deployWizard) buildGenericSteps() {
	w.addStep(wizardStep{
		name:  "system",
		build: w.buildGenericSystem,
		collect: func() error {
			if w.selectedHost() == "" {
				return fmt.Errorf("a hostname is required")
			}
			return nil
		},
	})
	w.addStep(wizardStep{
		name:  "partition",
		build: w.buildGenericPartition,
		collect: func() error {
			if valueEmpty(w.disk.Buffer().Text()) {
				return fmt.Errorf("a target disk is required")
			}
			return nil
		},
	})
	w.addStep(wizardStep{
		name:  "summary",
		build: w.buildSummary,
		enter: w.fillSummary,
	})
}

func (w *deployWizard) buildInstalledSteps() {
	w.addStep(wizardStep{
		name:  "system",
		build: w.buildGenericSystem,
		collect: func() error {
			if w.selectedHost() == "" {
				return fmt.Errorf("a hostname is required")
			}
			return nil
		},
	})
	w.addStep(wizardStep{
		name:  "summary",
		build: w.buildSummary,
		enter: w.fillSummary,
	})
}

func (w *deployWizard) buildOjunySystem() gtk.Widgetter {
	box := wizardPage("User and system", "These are the same values the Calamares installer writes: the user, hostname, shell, timezone, locale and keymap are generated by the template's prepare-repo app.")
	w.buildHost(box)
	w.user = wizardEntry(box, "User name", "", false, "The login account to create on the target.")
	w.fullname = wizardEntry(box, "Full name", "", false, "Display name for the account. Empty uses the user name.")
	w.userPass = wizardEntry(box, "Password", "", true, "Hashed with mkpasswd; the plaintext is not written to the repository.")
	w.shell = wizardDropDown(box, "Shell", []string{"zsh", "bash", "fish"}, "Login shell for the account.")
	w.timezone = wizardEntry(box, "Timezone", "", false, "IANA zone, for example Europe/Berlin.")
	w.locale = wizardEntry(box, "Locale", "en_US.UTF-8", false, "LANG value written to the target configuration.")
	w.keymap = wizardEntry(box, "Keymap", "", false, "Console keymap, for example us or de.")
	return box
}

func (w *deployWizard) buildOjunyPartition() gtk.Widgetter {
	box := wizardPage("Disk", "The Ojuny path partitions and formats the disk directly, then runs the template's regenerate-hardware app and nixos-install. It does not use disko.")
	w.disk = wizardEntry(box, "Disk", "", false, "Whole disk device on the live target, for example /dev/nvme0n1 or /dev/sda.")
	w.firmware = wizardDropDown(box, "Firmware", []string{"efi", "bios"}, "Boot firmware of the target.")
	w.espSize = wizardEntry(box, "ESP size", "4G", false, "Recommended 4G, minimum 32M. Used only for EFI.")
	w.fileSystem = wizardDropDown(box, "Root filesystem", []string{"ext4", "btrfs", "xfs", "f2fs"}, "Filesystem for the root partition.")
	w.swap = wizardDropDown(box, "Swap", []string{"none", "small", "suspend"}, "none, a small swap partition, or one large enough for suspend.")
	w.encrypt = wizardSwitch(box, "Encrypt the root partition", "LUKS2, matching the Calamares partition options.")
	w.passphrase = wizardEntry(box, "Encryption passphrase", "", true, "Required only when encryption is enabled.")
	return box
}

func (w *deployWizard) buildGenericSystem() gtk.Widgetter {
	box := wizardPage("User and system", "A non-Ojuny flake is deployed as-is. The flake must provide its own disko layout, the same shape nixos-anywhere expects.")
	w.buildHost(box)
	w.account = wizardEntry(box, "Account", "", false, "Login account on the target, used by SSH and the consent gate.")
	w.adminPass = wizardEntry(box, "Password", "", true, "Sudo password for that account, used only for the consent gate.")
	return box
}

func (w *deployWizard) buildGenericPartition() gtk.Widgetter {
	box := wizardPage("Disk", "The flake's own disko configuration partitions the disk. nix-connect runs it and then nixos-install.")
	w.disk = wizardEntry(box, "Disk", "", false, "Whole disk device on the live target, for example /dev/nvme0n1.")
	w.firmware = wizardDropDown(box, "Firmware", []string{"efi", "bios"}, "Boot firmware of the target.")
	return box
}

func (w *deployWizard) buildSummary() gtk.Widgetter {
	box := wizardPage("Summary", "Review the values. The same values are used for every selected device.")
	w.summary = gtk.NewBox(gtk.OrientationVertical, 6)
	box.Append(w.summary)
	return box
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
	rows := [][2]string{
		{"Flake", strings.TrimSpace(w.repository.Buffer().Text())},
		{"Branch", strings.TrimSpace(w.branch.Buffer().Text())},
		{"Flow", flow},
		{"Hostname", w.selectedHost()},
	}
	if w.live && w.info.Ojuny {
		rows = append(rows,
			[2]string{"User", w.user.Buffer().Text()},
			[2]string{"Shell", selectedString(w.shell)},
			[2]string{"Timezone", w.timezone.Buffer().Text()},
			[2]string{"Locale", w.locale.Buffer().Text()},
			[2]string{"Keymap", w.keymap.Buffer().Text()},
			[2]string{"Filesystem", selectedString(w.fileSystem)},
			[2]string{"Swap", selectedString(w.swap)},
			[2]string{"ESP size", w.espSize.Buffer().Text()},
			[2]string{"Encrypt", boolText(w.encrypt.Active())},
		)
	} else {
		rows = append(rows, [2]string{"Account", w.account.Buffer().Text()})
	}
	if w.live {
		rows = append(rows, [2]string{"Disk", w.disk.Buffer().Text()}, [2]string{"Firmware", selectedString(w.firmware)})
	}
	for _, row := range rows {
		w.summary.Append(summaryRow(row[0], row[1]))
	}
}

func (w *deployWizard) request() httpapi.DeployRequest {
	request := httpapi.DeployRequest{
		Repository: strings.TrimSpace(w.repository.Buffer().Text()),
		Branch:     strings.TrimSpace(w.branch.Buffer().Text()),
		Host:       w.selectedHost(),
		Ojuny:      w.live && w.info.Ojuny,
	}
	if w.live && w.info.Ojuny {
		request.Disk = strings.TrimSpace(w.disk.Buffer().Text())
		request.Firmware = selectedString(w.firmware)
		request.User = strings.TrimSpace(w.user.Buffer().Text())
		request.Fullname = strings.TrimSpace(w.fullname.Buffer().Text())
		request.UserPassword = w.userPass.Buffer().Text()
		request.Shell = selectedString(w.shell)
		request.Timezone = strings.TrimSpace(w.timezone.Buffer().Text())
		request.Locale = strings.TrimSpace(w.locale.Buffer().Text())
		request.Keymap = strings.TrimSpace(w.keymap.Buffer().Text())
		request.FileSystem = selectedString(w.fileSystem)
		request.Swap = selectedString(w.swap)
		request.ESPSize = strings.TrimSpace(w.espSize.Buffer().Text())
		request.Encrypt = w.encrypt.Active()
		request.DiskPassphrase = w.passphrase.Buffer().Text()
		request.Account = request.User
	} else {
		request.Account = strings.TrimSpace(w.account.Buffer().Text())
		request.Password = w.adminPass.Buffer().Text()
		if w.live {
			request.Disk = strings.TrimSpace(w.disk.Buffer().Text())
			request.Firmware = selectedString(w.firmware)
		}
	}
	return request
}

func (w *deployWizard) submit() {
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
	text.AddCSSClass("nc-muted")
	box.Append(text)
	return box
}

func wizardEntry(box *gtk.Box, label, value string, password bool, hint string) *gtk.Entry {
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
		field.Append(note)
	}
	box.Append(field)
	return entry
}

func wizardDropDown(box *gtk.Box, label string, options []string, hint string) *gtk.DropDown {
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
		field.Append(note)
	}
	box.Append(field)
	return dropdown
}

func wizardSwitch(box *gtk.Box, label, hint string) *gtk.Switch {
	field := gtk.NewBox(gtk.OrientationHorizontal, 8)
	text := gtk.NewLabel(label)
	text.SetXAlign(0)
	text.SetHExpand(true)
	field.Append(text)
	toggle := gtk.NewSwitch()
	field.Append(toggle)
	box.Append(field)
	if hint != "" {
		note := gtk.NewLabel(hint)
		note.AddCSSClass("nc-muted")
		note.SetXAlign(0)
		note.SetWrap(true)
		box.Append(note)
	}
	return toggle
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
	text.SetSelectable(true)
	text.SetHExpand(true)
	row.Append(text)
	return row
}
