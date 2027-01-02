package gui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	gdk "github.com/diamondburned/gotk4/pkg/gdk/v4"
	gio "github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	gtk "github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/ojuny-project/nix-connect/internal/clipboard"
	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/jobs"
	"github.com/ojuny-project/nix-connect/internal/registration"
	"github.com/ojuny-project/nix-connect/internal/remote"
)

type App struct {
	application         *gtk.Application
	client              *httpapi.Client
	model               *Model
	window              *gtk.ApplicationWindow
	headerHost          *gtk.Label
	headerState         *gtk.Label
	banner              *gtk.Box
	bannerLabel         *gtk.Label
	deviceList          *gtk.ListBox
	statusBox           *gtk.Box
	actions             map[string]*gtk.Button
	pairResponse        *httpapi.PairResponse
	pairTarget          string
	selected            map[string]bool
	anchorID            string
	gestureHit          bool
	refreshing          bool
	refreshQueued       bool
	registrationPending map[string]bool
	refreshSince        time.Time
	lastRefresh         time.Time
	lastSignature       string
	bannerError         bool
	remoteSession       *remote.Session
	remoteDevice        string
	remoteClipboard     string
	castPromptID        string
	castPromptOpen      bool
}

func Run(client *httpapi.Client) error {
	application := gtk.NewApplication("org.ojuny.NixConnect", gio.ApplicationFlagsNone)
	value := &App{
		application:         application,
		client:              client,
		model:               NewModel(client),
		actions:             make(map[string]*gtk.Button),
		selected:            make(map[string]bool),
		registrationPending: make(map[string]bool),
	}
	application.ConnectActivate(value.build)
	application.Run(os.Args)
	return nil
}

func (a *App) build() {
	applyStyle()

	window := gtk.NewApplicationWindow(a.application)
	window.SetTitle("nix-connect")
	window.SetDefaultSize(1280, 780)
	a.window = window

	window.SetTitlebar(a.buildHeader())

	root := gtk.NewBox(gtk.OrientationVertical, 10)
	root.SetMarginTop(12)
	root.SetMarginBottom(12)
	root.SetMarginStart(12)
	root.SetMarginEnd(12)

	a.banner = a.buildBanner()
	root.Append(a.banner)

	paned := gtk.NewPaned(gtk.OrientationHorizontal)
	paned.SetStartChild(a.buildDevicePanel())
	paned.SetEndChild(a.buildStatusPanel())
	paned.SetPosition(620)
	paned.SetResizeStartChild(true)
	paned.SetShrinkStartChild(true)
	paned.SetVExpand(true)
	root.Append(paned)

	root.Append(a.buildActions())
	window.SetChild(root)

	controller := gtk.NewEventControllerKey()
	controller.ConnectKeyPressed(func(keyval, keycode uint, state gdk.ModifierType) bool {
		if state&gdk.ControlMask != 0 {
			switch keyval {
			case gdk.KEY_r:
				a.rescan()
				return true
			case gdk.KEY_d:
				a.deploy()
				return true
			case gdk.KEY_u:
				a.update()
				return true
			case gdk.KEY_g:
				a.register()
				return true
			case gdk.KEY_n:
				a.unregister()
				return true
			case gdk.KEY_p:
				a.publish()
				return true
			case gdk.KEY_e:
				a.push()
				return true
			case gdk.KEY_a:
				a.pair()
				return true
			case gdk.KEY_s:
				a.ssh()
				return true
			case gdk.KEY_t:
				a.openTrust()
				return true
			case gdk.KEY_k:
				a.openKeys()
				return true
			case gdk.KEY_j:
				a.openJobs()
				return true
			case gdk.KEY_i:
				a.buildISO()
				return true
			}
		}
		if keyval == gdk.KEY_Escape {
			a.model.Selected = -1
			a.model.Detail = false
			a.deviceList.UnselectAll()
			a.refreshStatus()
			a.updateActions()
			return true
		}
		return false
	})
	window.AddController(controller)

	a.refresh()
	glib.TimeoutAdd(2000, func() bool {
		if a.window == nil || !a.window.Visible() {
			return true
		}
		a.autoRefresh()
		return true
	})
	window.Present()
}

// autoRefresh polls the daemon and updates the dashboard without manual clicks.
// It skips the rebuild when nothing rendered has changed, so text selection and
// the focused row survive.
func (a *App) autoRefresh() {
	a.refresh()
}

func (a *App) buildHeader() *gtk.HeaderBar {
	bar := gtk.NewHeaderBar()

	title := gtk.NewBox(gtk.OrientationHorizontal, 8)
	name := gtk.NewLabel("nix-connect")
	name.AddCSSClass("nc-title")
	title.Append(name)
	a.headerHost = gtk.NewLabel("")
	a.headerHost.AddCSSClass("nc-muted")
	title.Append(a.headerHost)
	bar.SetTitleWidget(title)

	a.headerState = gtk.NewLabel("daemon offline")
	a.headerState.AddCSSClass("nc-muted")
	bar.PackStart(a.headerState)

	refresh := gtk.NewButton()
	refresh.SetIconName("view-refresh-symbolic")
	refresh.SetTooltipText("Rescan the LAN and reload devices, status, jobs and keys (Ctrl+R)")
	refresh.ConnectClicked(a.rescan)
	bar.PackEnd(refresh)

	return bar
}

func (a *App) buildBanner() *gtk.Box {
	banner := gtk.NewBox(gtk.OrientationHorizontal, 8)
	banner.AddCSSClass("nc-banner")
	banner.SetVisible(false)
	a.bannerLabel = gtk.NewLabel("")
	a.bannerLabel.SetXAlign(0)
	a.bannerLabel.SetWrap(true)
	a.bannerLabel.SetHExpand(true)
	dismiss := gtk.NewButtonWithLabel("Dismiss")
	dismiss.SetTooltipText("Hide this message")
	dismiss.ConnectClicked(func() { banner.SetVisible(false) })
	banner.Append(a.bannerLabel)
	banner.Append(dismiss)
	return banner
}

func (a *App) buildDevicePanel() gtk.Widgetter {
	frame := gtk.NewFrame("Devices")
	box := gtk.NewBox(gtk.OrientationVertical, 6)
	box.SetMarginTop(8)
	box.SetMarginBottom(8)
	box.SetMarginStart(8)
	box.SetMarginEnd(8)

	header := gtk.NewGrid()
	header.SetColumnSpacing(12)
	header.SetColumnHomogeneous(true)
	header.SetMarginStart(6)
	header.SetMarginEnd(6)
	columns := []string{"HOST", "MODEL", "ID", "ADDRESS", "KIND", "STATE", "STATUS"}
	for index, column := range columns {
		label := gtk.NewLabel(column)
		label.AddCSSClass("nc-table-header")
		label.SetXAlign(0)
		label.SetHExpand(true)
		header.Attach(label, index, 0, 1, 1)
	}
	box.Append(header)
	box.Append(gtk.NewSeparator(gtk.OrientationHorizontal))

	a.deviceList = gtk.NewListBox()
	a.deviceList.SetSelectionMode(gtk.SelectionSingle)
	a.deviceList.SetTooltipText("Click selects one device. Ctrl+click toggles a device in the selection. Shift+click selects the range from the last click.")
	placeholder := gtk.NewLabel("No devices discovered yet.\nPress Refresh or Ctrl+R to scan.")
	placeholder.AddCSSClass("nc-muted")
	placeholder.SetMarginTop(24)
	placeholder.SetMarginBottom(24)
	a.deviceList.SetPlaceholder(placeholder)
	a.deviceList.ConnectRowSelected(func(row *gtk.ListBoxRow) {
		if row == nil || row.Index() < 0 {
			return
		}
		device := a.model.Devices[row.Index()]
		if a.gestureHit {
			a.gestureHit = false
		} else {
			a.selected = map[string]bool{device.ID: true}
			a.anchorID = device.ID
			a.applySelectionStyles()
		}
		a.model.Select(row.Index())
		a.refreshStatus()
		a.updateActions()
	})
	a.deviceList.ConnectRowActivated(func(row *gtk.ListBoxRow) {
		if row == nil {
			return
		}
		a.model.Select(row.Index())
		a.refreshStatus()
		a.updateActions()
	})

	scrolled := gtk.NewScrolledWindow()
	scrolled.SetChild(a.deviceList)
	scrolled.SetPolicy(gtk.PolicyAutomatic, gtk.PolicyAutomatic)
	scrolled.SetPropagateNaturalWidth(true)
	scrolled.SetVExpand(true)
	box.Append(scrolled)

	frame.SetChild(box)
	return frame
}

func (a *App) buildStatusPanel() gtk.Widgetter {
	frame := gtk.NewFrame("Status")
	a.statusBox = gtk.NewBox(gtk.OrientationVertical, 4)
	a.statusBox.SetMarginTop(8)
	a.statusBox.SetMarginBottom(8)
	a.statusBox.SetMarginStart(10)
	a.statusBox.SetMarginEnd(10)

	scrolled := gtk.NewScrolledWindow()
	scrolled.SetChild(a.statusBox)
	scrolled.SetVExpand(true)
	frame.SetChild(scrolled)
	return frame
}

func (a *App) buildActions() gtk.Widgetter {
	frame := gtk.NewFrame("Actions")
	groups := gtk.NewBox(gtk.OrientationHorizontal, 16)
	groups.SetMarginTop(8)
	groups.SetMarginBottom(8)
	groups.SetMarginStart(8)
	groups.SetMarginEnd(8)

	groups.Append(a.actionGroup("Manage", []actionEntry{
		{"deploy", "document-send-symbolic", "_Deploy", "Deploy a flake to the selected devices (Ctrl+D)", a.deploy},
		{"update", "software-update-available-symbolic", "_Update", "Update every selected registered device (Ctrl+U)", a.update},
		{"register", "document-new-symbolic", "Re_gister", "Register a flake with the selected devices (Ctrl+G)", a.register},
		{"unregister", "edit-delete-symbolic", "U_nregister", "Remove the selected device registrations (Ctrl+N)", a.unregister},
		{"publish", "send-to-symbolic", "_Publish", "Publish this device to a new remote (Ctrl+P)", a.publish},
		{"push", "go-up-symbolic", "Push _changes", "Push the selected device's local flake commits to its configured upstream (Ctrl+E)", a.push},
	}))
	groups.Append(a.actionGroup("Keys", []actionEntry{
		{"pair", "emblem-synchronizing-symbolic", "P_air", "Pair a device as its manager (Ctrl+A)", a.pair},
		{"share", "dialog-password-symbolic", "Share _key", "Start a push share of the selected management key", a.share},
		{"receive", "document-save-symbolic", "Recei_ve key", "Import a shared management key", a.receive},
		{"keys", "dialog-password-symbolic", "_Keys", "Manage the management keys held here (Ctrl+K)", a.openKeys},
		{"trust", "security-high-symbolic", "_Trust", "Review pending pairings, manager keys and targets (Ctrl+T)", a.openTrust},
	}))
	groups.Append(a.actionGroup("Connect", []actionEntry{
		{"ssh", "utilities-terminal-symbolic", "_SSH", "Open an SSH session to the selected devices (Ctrl+S)", a.ssh},
		{"remotein", "video-display-symbolic", "Remote _in", "Remote into the selected device with Sunshine and Moonlight", a.remoteIn},
		{"cast", "video-display-symbolic", "_Cast to", "Cast this desktop to the selected receiver with Sunshine and Moonlight", a.cast},
		{"remotestop", "process-stop-symbolic", "Remote sto_p", "Stop the active remote session", a.remoteStop},
	}))
	groups.Append(a.actionGroup("System", []actionEntry{
		{"jobs", "view-list-symbolic", "_Jobs", "Show jobs, phases and confirmation deadlines (Ctrl+J)", a.openJobs},
		{"iso", "media-optical-symbolic", "Build _ISO", "Build the deploy target ISO out-link (Ctrl+I)", a.buildISO},
		{"redeploy", "emblem-system-symbolic", "Re-deploy _keys", "Install the selected key on every selected device and remove the others", a.redeployKeys},
		{"rotate", "emblem-system-symbolic", "R_otate key", "Create and select a new management key; old keys are kept", a.rotate},
		{"panic", "process-stop-symbolic", "Re_voke all management privileges", "Remove every manager key from this device", a.panic},
		{"reset", "edit-undo-symbolic", "R_eset", "Reset the registration to no-commit", a.reset},
		{"refresh", "view-refresh-symbolic", "_Refresh", "Rescan the LAN and reload the daemon state (Ctrl+R)", a.rescan},
	}))

	frame.SetChild(groups)
	return frame
}

type actionEntry struct {
	key     string
	icon    string
	label   string
	tooltip string
	handler func()
}

func (a *App) actionGroup(title string, entries []actionEntry) gtk.Widgetter {
	box := gtk.NewBox(gtk.OrientationVertical, 6)
	box.SetHExpand(true)
	heading := gtk.NewLabel(title)
	heading.AddCSSClass("nc-panel-title")
	heading.SetXAlign(0)
	box.Append(heading)

	grid := gtk.NewGrid()
	grid.SetColumnSpacing(6)
	grid.SetRowSpacing(6)
	for index, entry := range entries {
		button := gtk.NewButton()
		button.AddCSSClass("nc-action")
		button.SetHExpand(true)
		button.SetTooltipText(entry.tooltip)
		content := gtk.NewBox(gtk.OrientationHorizontal, 8)
		if entry.icon != "" {
			content.Append(gtk.NewImageFromIconName(entry.icon))
		}
		label := gtk.NewLabel(entry.label)
		label.SetXAlign(0)
		label.SetUseUnderline(true)
		label.SetMnemonicWidget(button)
		content.Append(label)
		button.SetChild(content)
		button.ConnectClicked(entry.handler)
		grid.Attach(button, 0, index, 1, 1)
		a.actions[entry.key] = button
	}
	box.Append(grid)
	return box
}

func (a *App) refresh() {
	if a.refreshing {
		a.refreshQueued = true
		return
	}
	a.refreshing = true
	a.refreshSince = time.Now()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		snapshot, err := LoadSnapshot(ctx, a.client)
		cancel()
		glib.IdleAdd(func() bool {
			a.refreshing = false
			a.lastRefresh = time.Now()
			queued := a.refreshQueued
			a.refreshQueued = false
			if err != nil {
				a.showBanner(httpapi.CleanError(err.Error()), true)
				a.headerState.SetText("daemon error")
				a.headerState.RemoveCSSClass("nc-state-ok")
				a.headerState.AddCSSClass("nc-state-error")
				if queued {
					a.refresh()
				}
				return false
			}
			if a.bannerError {
				a.hideBanner()
			}
			a.headerState.SetText("daemon online")
			a.headerState.RemoveCSSClass("nc-state-error")
			a.headerState.AddCSSClass("nc-state-ok")
			changed := changedJobDevices(a.model.Jobs, snapshot.Jobs, a.model.Status.ID)
			a.model.Apply(snapshot)
			for _, id := range changed {
				a.model.InvalidateRegistration(id)
			}
			a.refreshHeader()
			a.updateActions()
			a.checkCastPrompt()
			signature := a.model.Signature()
			if signature == a.lastSignature {
				if len(changed) > 0 {
					a.refreshStatus()
				}
				if len(a.model.Devices) > 0 && a.deviceList.RowAtIndex(0) == nil {
					a.refreshDevices()
				}
				if queued {
					a.refresh()
				}
				return false
			}
			a.lastSignature = signature
			a.refreshDevices()
			a.refreshStatus()
			if queued {
				a.refresh()
			}
			return false
		})
	}()
}

func (a *App) rescan() {
	a.setMessage("Scanning the LAN...")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		count, err := a.client.ScanDiscovery(ctx)
		glib.IdleAdd(func() {
			for _, device := range a.model.Devices {
				a.model.InvalidateRegistration(device.ID)
			}
			a.refresh()
			a.refreshStatus()
			if err != nil {
				a.setError(err)
				return
			}
			a.setMessage(fmt.Sprintf("Scan finished: %d devices found", count))
		})
	}()
}

func (a *App) refreshHeader() {
	host := fallback(a.model.Status.Hostname, "local device")
	if a.model.Status.ShortID != "" {
		host += "  " + a.model.Status.ShortID
	}
	if a.model.Status.Model != "" {
		host += "  " + a.model.Status.Model
	}
	a.headerHost.SetText(host)
}

func (a *App) refreshDevices() {
	selected := a.model.Selected
	a.deviceList.RemoveAll()
	for _, device := range a.model.Devices {
		a.deviceList.Append(a.deviceRow(device))
	}
	if selected >= 0 && selected < len(a.model.Devices) {
		a.deviceList.SelectRow(a.deviceList.RowAtIndex(selected))
	}
}

func (a *App) deviceRow(device httpapi.Device) *gtk.ListBoxRow {
	row := gtk.NewListBoxRow()
	grid := gtk.NewGrid()
	grid.SetColumnSpacing(12)
	grid.SetColumnHomogeneous(true)
	grid.SetMarginTop(5)
	grid.SetMarginBottom(5)
	grid.SetMarginStart(6)
	grid.SetMarginEnd(6)

	state := deviceState(device)
	values := []struct {
		text  string
		class string
	}{
		{fallback(device.Hostname, "-"), ""},
		{fallback(device.Model, "-"), ""},
		{deviceShortID(device), "nc-mono"},
		{deviceAddress(device), ""},
		{deviceKind(device), ""},
		{state, stateClass(state)},
		{deviceOnline(device), onlineClass(device.Online)},
	}
	for index, value := range values {
		label := gtk.NewLabel(value.text)
		label.SetXAlign(0)
		label.SetHExpand(true)
		label.SetEllipsize(pango.EllipsizeEnd)
		if value.class != "" {
			label.AddCSSClass(value.class)
		}
		grid.Attach(label, index, 0, 1, 1)
	}
	row.SetChild(grid)
	if a.selected[device.ID] {
		row.AddCSSClass("nc-selected")
	}
	click := gtk.NewGestureClick()
	click.SetPropagationPhase(gtk.PhaseCapture)
	click.ConnectPressed(func(int, float64, float64) {
		index := a.deviceIndex(device.ID)
		if index < 0 {
			return
		}
		modifiers := click.CurrentEventState()
		a.gestureHit = true
		switch {
		case modifiers&gdk.ShiftMask != 0 && a.anchorID != "":
			anchor := a.deviceIndex(a.anchorID)
			if anchor < 0 {
				a.selected = map[string]bool{device.ID: true}
				break
			}
			if modifiers&gdk.ControlMask == 0 {
				a.selected = make(map[string]bool)
			}
			low, high := anchor, index
			if low > high {
				low, high = high, low
			}
			for position := low; position <= high; position++ {
				a.selected[a.model.Devices[position].ID] = true
			}
		case modifiers&gdk.ControlMask != 0:
			if a.selected[device.ID] {
				delete(a.selected, device.ID)
			} else {
				a.selected[device.ID] = true
			}
			a.anchorID = device.ID
		default:
			a.selected = map[string]bool{device.ID: true}
			a.anchorID = device.ID
		}
		a.applySelectionStyles()
		a.model.Select(index)
		a.refreshStatus()
		a.updateActions()
	})
	row.AddController(click)
	row.SetTooltipText(fmt.Sprintf(
		"%s\nModel: %s\nID: %s\nAddress: %s\nKind: %s\nRegistered: %t\nManaged: %t",
		fallback(device.Hostname, "-"),
		fallback(device.Model, "-"),
		device.ID,
		deviceAddress(device),
		deviceKind(device),
		device.Registered,
		device.Managed,
	))
	return row
}

func stateClass(state string) string {
	switch state {
	case "managed", "manager", "self":
		return "nc-state-ok"
	default:
		return "nc-state-warn"
	}
}

func (a *App) refreshStatus() {
	for child := a.statusBox.FirstChild(); child != nil; child = a.statusBox.FirstChild() {
		a.statusBox.Remove(child)
	}

	device, selected := a.model.SelectedDevice()
	if selected && a.model.Detail {
		local := gtk.NewButtonWithLabel("Local status")
		local.SetTooltipText("Return to the local device summary")
		local.SetHAlign(gtk.AlignStart)
		local.ConnectClicked(func() {
			a.model.Selected = -1
			a.model.Detail = false
			a.deviceList.UnselectAll()
			a.refreshStatus()
			a.updateActions()
		})
		a.statusBox.Append(local)

		topActions := gtk.NewBox(gtk.OrientationHorizontal, 6)
		topActions.SetHAlign(gtk.AlignStart)
		topActions.Append(a.remoteSettingsButton(device))
		if url, ok := webGUIURL(device); ok {
			open := gtk.NewButtonWithLabel("Open nix-web-gui")
			open.SetTooltipText("Open " + url + " in your web browser")
			open.SetHAlign(gtk.AlignStart)
			open.ConnectClicked(func() {
				if err := openBrowser(url); err != nil {
					a.setError(err)
					return
				}
				a.setMessage("opened " + url)
			})
			topActions.Append(open)
		}
		if url, ok := serverWebURL(device); ok {
			open := gtk.NewButtonWithLabel("Open server")
			open.SetTooltipText("Open " + url + " in your web browser")
			open.SetHAlign(gtk.AlignStart)
			open.ConnectClicked(func() {
				if err := openBrowser(url); err != nil {
					a.setError(err)
					return
				}
				a.setMessage("opened " + url)
			})
			topActions.Append(open)
		}
		a.statusBox.Append(topActions)

		section(a.statusBox, "Selected device")
		field(a.statusBox, "Hostname", fallback(device.Hostname, "-"), "")
		field(a.statusBox, "Model", fallback(device.Model, "-"), "")
		field(a.statusBox, "ID", device.ID, "nc-mono")
		field(a.statusBox, "Short ID", deviceShortID(device), "nc-mono")
		field(a.statusBox, "Address", deviceAddress(device), "")
		field(a.statusBox, "Kind", deviceKind(device), "")
		field(a.statusBox, "SSH port", fmt.Sprintf("%d", device.SSHPort), "")
		field(a.statusBox, "Registered", fmt.Sprintf("%t", device.Registered), "")
		field(a.statusBox, "Managed", fmt.Sprintf("%t", device.Managed), "")
		field(a.statusBox, "Online", fmt.Sprintf("%t", device.Online), "")
		field(a.statusBox, "Last seen", formatTimestamp(device.LastSeen), "")
		field(a.statusBox, "Job", fallback(device.Job, "-"), "")
		a.loadRegistration(device)
		a.appendFlakeStatus(device)
		a.appendRemoteCapabilities(device)
		if a.remoteSession != nil {
			section(a.statusBox, "Remote session")
			field(a.statusBox, "State", fallback(a.remoteSession.State, "-"), "")
			field(a.statusBox, "Role", fallback(a.remoteSession.Role, "-"), "")
			if a.remoteSession.PeerAddress != "" {
				field(a.statusBox, "Peer", a.remoteSession.PeerAddress, "")
			}
		}
		if url, ok := webGUIURL(device); ok {
			field(a.statusBox, "nix-web-gui", url, "nc-mono")
		}
		if url, ok := serverWebURL(device); ok {
			field(a.statusBox, "nix-connect server", url, "nc-mono")
		}
		section(a.statusBox, "Device jobs")
		count, active, latest := a.deviceJobs(device)
		field(a.statusBox, "Jobs", fmt.Sprintf("%d (%d active)", count, active), "")
		if latest != nil {
			field(a.statusBox, "Latest job", string(latest.State)+" "+string(latest.Kind), jobStateClass(latest.State))
			if latest.Phase != "" {
				field(a.statusBox, "Phase", latest.Phase, "")
			}
			if latest.Error != "" {
				field(a.statusBox, "Error", errorPreview(latest.Error), "nc-state-error")
			}
		}
		return
	}

	section(a.statusBox, "Local device")
	hero := gtk.NewLabel(fallback(a.model.Status.Hostname, "local device") + "  " + a.model.Status.ShortID)
	hero.AddCSSClass("nc-hero")
	hero.SetXAlign(0)
	a.statusBox.Append(hero)

	address := "-"
	kind := "installed"
	if self, ok := a.model.SelfDevice(); ok {
		address = deviceAddress(self)
		kind = deviceKind(self)
	}
	field(a.statusBox, "Address", address, "")
	field(a.statusBox, "Model", fallback(a.model.Status.Model, "-"), "")
	field(a.statusBox, "Kind", kind, "")
	field(a.statusBox, "Info port", fmt.Sprintf("%d", a.model.Status.InfoPort), "")
	field(a.statusBox, "Control port", fmt.Sprintf("%d", a.model.Status.ControlPort), "")
	field(a.statusBox, "Peers", fmt.Sprintf("%d", a.model.Status.Peers), "")
	field(a.statusBox, "Devices", fmt.Sprintf("%d", len(a.model.Devices)), "")

	section(a.statusBox, "Management keys")
	field(a.statusBox, "Keys", fmt.Sprintf("%d", len(a.model.Keys)), "")
	if key, ok := a.model.SelectedKey(); ok {
		field(a.statusBox, "Selected", key.Fingerprint, "nc-mono")
	} else {
		muted(a.statusBox, "No management key.")
	}
	field(a.statusBox, "Manager keys", fmt.Sprintf("%d", len(a.model.Managers)), "")
	field(a.statusBox, "Targets", fmt.Sprintf("%d", len(a.model.Targets)), "")

	section(a.statusBox, "Registration")
	record := a.model.Status.Registration
	if record.Registered() {
		field(a.statusBox, "Repository", record.Repository, "")
		field(a.statusBox, "Host", fallback(record.Host, "-"), "")
		field(a.statusBox, "Branch", fallback(record.Branch, "-"), "")
		field(a.statusBox, "Updates", fmt.Sprintf("%t", record.UpdatesAllowed), "")
		field(a.statusBox, "Mode", string(record.InstallMode), "")
	} else {
		muted(a.statusBox, "Not registered.")
	}

	section(a.statusBox, "Magic rollback")
	rollback := a.model.Status.MagicRollback
	field(a.statusBox, "Enabled", fmt.Sprintf("%t", rollback.Enable), "")
	field(a.statusBox, "Mode", fallback(rollback.Mode, "automatic"), "")
	field(a.statusBox, "Timeouts", fmt.Sprintf("%ds / %ds", rollback.AutomaticTimeout, rollback.ManualTimeout), "")

	a.appendActivity()
}

// appendActivity always shows the local job list, including while a device is
// selected. Without this the ISO build for the local device disappears as soon
// as any row is selected.
func (a *App) appendActivity() {
	section(a.statusBox, "Activity")
	local := a.localJobs()
	active := 0
	var latest *jobs.Job
	for index := range local {
		job := &local[index]
		if !jobTerminal(job.State) {
			active++
		}
		if latest == nil || job.Updated.After(latest.Updated) {
			latest = job
		}
	}
	field(a.statusBox, "Local jobs", fmt.Sprintf("%d (%d active)", len(local), active), "")
	if latest != nil {
		field(a.statusBox, "Latest job", string(latest.State)+" "+string(latest.Kind), jobStateClass(latest.State))
	}
	field(a.statusBox, "All devices", fmt.Sprintf("%d", len(a.model.Jobs)), "")
	field(a.statusBox, "Pending", fmt.Sprintf("%d", len(a.model.Pending)), "")
	if !a.lastRefresh.IsZero() {
		field(a.statusBox, "Updated", a.lastRefresh.Local().Format("15:04:05"), "")
	}
}

func (a *App) localJobs() []jobs.Job {
	result := make([]jobs.Job, 0, len(a.model.Jobs))
	for _, job := range a.model.Jobs {
		if job.Local {
			result = append(result, job)
		}
	}
	return result
}

func (a *App) updateActions() {
	for key, button := range a.actions {
		enabled := a.model.actionAvailable(key)
		if key == "redeploy" && a.hasManagedSelection() {
			enabled = true
		}
		if key == "remotestop" {
			enabled = a.remoteSession != nil && a.remoteSession.Active()
		}
		button.SetSensitive(enabled)
	}
}

func (a *App) hasManagedSelection() bool {
	for _, device := range a.selectedDevices() {
		if device.Managed && !device.Self {
			return true
		}
	}
	return false
}

// deviceJobs returns the jobs that belong to the given device. The local device
// uses its own job manager; other devices use jobs whose target is that device.
func (a *App) deviceJobs(device httpapi.Device) (int, int, *jobs.Job) {
	count := 0
	active := 0
	var latest *jobs.Job
	for index := range a.model.Jobs {
		job := &a.model.Jobs[index]
		if device.Self {
			if !job.Local {
				continue
			}
		} else if job.Target != device.ID {
			continue
		}
		count++
		if !jobTerminal(job.State) {
			active++
		}
		if latest == nil || job.Updated.After(latest.Updated) {
			latest = job
		}
	}
	return count, active, latest
}

func (a *App) loadRegistration(device httpapi.Device) {
	if !device.Self && !device.Managed {
		return
	}
	if a.registrationPending[device.ID] {
		return
	}
	state := a.model.Registration(device.ID)
	if state.Loaded && (state.Err != "" || state.Record.Registered() == device.Registered) {
		return
	}
	a.registrationPending[device.ID] = true
	go func() {
		ctx, cancel := a.withTimeout(10)
		defer cancel()
		info, err := a.client.Target(ctx, device.ID)
		glib.IdleAdd(func() bool {
			delete(a.registrationPending, device.ID)
			a.model.SetTarget(device.ID, info, err)
			if selected, ok := a.model.SelectedDevice(); ok && selected.ID == device.ID {
				a.refreshStatus()
				a.updateActions()
			}
			return false
		})
	}()
}

func (a *App) appendFlakeStatus(device httpapi.Device) {
	if !device.Self && !device.Managed {
		return
	}
	section(a.statusBox, "Flake")
	state := a.model.Registration(device.ID)
	if !state.Loaded && state.Err == "" {
		muted(a.statusBox, "Loading...")
		return
	}
	if state.Err != "" {
		muted(a.statusBox, "Unavailable: "+httpapi.CleanError(state.Err))
		return
	}
	for _, row := range flakeStatusRows(state) {
		field(a.statusBox, row[0], row[1], "")
	}
}

func (a *App) remoteSettingsButton(device httpapi.Device) *gtk.Button {
	executable, installed := nixSettingsGUI()
	state := a.model.Registration(device.ID)
	enabled, missing := remoteSettingsAvailability(device, state, executable, installed)
	path, pathErr := remoteCheckoutPath(device)
	if pathErr != nil {
		enabled = false
		missing = append(missing, pathErr.Error())
	}
	button := gtk.NewButtonWithLabel("Open remote settings")
	button.SetHAlign(gtk.AlignStart)
	button.SetSensitive(enabled)
	button.SetTooltipText(remoteSettingsTooltip(enabled, missing, path))
	if enabled {
		button.ConnectClicked(func() {
			record := state.Record
			flake := state.Flake
			a.setMessage("Checking " + path + "...")
			go func() {
				ctx, cancel := a.withTimeout(30)
				info, infoErr := a.client.Target(ctx, device.ID)
				cancel()
				if infoErr == nil {
					record = info.Registration
					flake = info.Flake
				}
				push := remoteSettingsNeedsPush(flake, record)
				glib.IdleAdd(func() {
					if push {
						a.formDialog("Push before remote settings", "The selected device's local flake is ahead of its registered upstream. Push it before pulling the checkout.", []formField{
							{"Password", "", true, false, "Sudo password for the target account. Leave empty when it has passwordless sudo."},
						}, func(values []string) error {
							a.launchRemoteSettings(device, record, true, values[0], executable, path, button)
							return nil
						})
						return
					}
					a.launchRemoteSettings(device, record, false, "", executable, path, button)
				})
			}()
		})
	}
	return button
}

func (a *App) launchRemoteSettings(device httpapi.Device, record registration.Record, push bool, password, executable, path string, button *gtk.Button) {
	button.SetSensitive(false)
	if push {
		a.setMessage("Pushing local flake on " + fallback(device.Hostname, device.ID) + "...")
	} else {
		a.setMessage("Preparing " + path + "...")
	}
	go func() {
		ctx, cancel := a.withTimeout(300)
		defer cancel()
		prepared, err := prepareRemoteSettings(ctx, a.client, device, record, push, password)
		glib.IdleAdd(func() {
			button.SetSensitive(true)
			if push {
				a.model.InvalidateRegistration(device.ID)
				if selected, ok := a.model.SelectedDevice(); ok && selected.ID == device.ID {
					a.refreshStatus()
					a.updateActions()
				}
			}
			if err != nil {
				a.setError(err)
				return
			}
			if err := openRemoteSettings(executable, prepared); err != nil {
				a.setError(err)
				return
			}
			a.setMessage("Opened remote settings for " + fallback(device.Hostname, device.ID))
		})
	}()
}

func (a *App) showBanner(text string, isError bool) {
	a.bannerError = isError
	a.bannerLabel.SetText(text)
	a.banner.RemoveCSSClass("nc-banner-error")
	a.banner.RemoveCSSClass("nc-banner-info")
	if isError {
		a.banner.AddCSSClass("nc-banner-error")
	} else {
		a.banner.AddCSSClass("nc-banner-info")
	}
	a.banner.SetVisible(true)
}

func (a *App) setMessage(text string) {
	a.showBanner(text, false)
	glib.TimeoutAdd(4000, func() bool {
		a.banner.SetVisible(false)
		return false
	})
}

func (a *App) setError(err error) {
	a.showBanner(httpapi.CleanError(err.Error()), true)
}

func (a *App) hideBanner() {
	a.banner.SetVisible(false)
}

func (a *App) selectedDevice() (httpapi.Device, bool) {
	devices := a.selectedDevices()
	if len(devices) > 0 {
		return devices[0], true
	}
	a.showBanner("Select a device first.", true)
	return httpapi.Device{}, false
}

// clearMarks drops the multi-selection without touching the focused row.
// deviceIndex returns the row index for a device id, or -1.
func (a *App) deviceIndex(id string) int {
	for index, device := range a.model.Devices {
		if device.ID == id {
			return index
		}
	}
	return -1
}

// applySelectionStyles paints every selected row without rebuilding the list.
func (a *App) applySelectionStyles() {
	for index, device := range a.model.Devices {
		row := a.deviceList.RowAtIndex(index)
		if row == nil {
			continue
		}
		if a.selected[device.ID] {
			row.AddCSSClass("nc-selected")
		} else {
			row.RemoveCSSClass("nc-selected")
		}
	}
}

// selectedDevices returns the selected devices in list order, or the focused
// row when the selection is empty.
func (a *App) selectedDevices() []httpapi.Device {
	if len(a.selected) > 0 {
		result := make([]httpapi.Device, 0, len(a.selected))
		for _, device := range a.model.Devices {
			if a.selected[device.ID] {
				result = append(result, device)
			}
		}
		return result
	}
	if device, ok := a.model.SelectedDevice(); ok {
		return []httpapi.Device{device}
	}
	return nil
}

func (a *App) withTimeout(seconds int) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), time.Duration(seconds)*time.Second)
}

func (a *App) forEachSelected(run func(httpapi.Device) error, done string) {
	devices := a.selectedDevices()
	if len(devices) == 0 {
		a.showBanner("Select a device first.", true)
		return
	}
	go func() {
		var failures []string
		for _, device := range devices {
			if err := run(device); err != nil {
				failures = append(failures, fallback(device.Hostname, device.ID)+": "+httpapi.CleanError(err.Error()))
			}
		}
		glib.IdleAdd(func() {
			for _, device := range devices {
				a.model.InvalidateRegistration(device.ID)
			}
			if selected, ok := a.model.SelectedDevice(); ok {
				for _, device := range devices {
					if selected.ID == device.ID {
						a.refreshStatus()
						break
					}
				}
			}
			a.refresh()
			if len(failures) > 0 {
				a.showBanner(strings.Join(failures, "\n"), true)
				return
			}
			a.setMessage(fmt.Sprintf("%s for %d devices", done, len(devices)))
		})
	}()
}

func (a *App) update() {
	devices := a.selectedDevices()
	if len(devices) == 0 {
		a.showBanner("Select a device first.", true)
		return
	}
	a.formDialog("Update", "Update each selected device from its registered flake. Confirmation still applies.", []formField{
		{"Password", "", true, false, "Sudo password for the target account. Leave empty when it has passwordless sudo."},
	}, func(values []string) error {
		a.forEachSelected(func(device httpapi.Device) error {
			ctx, cancel := a.withTimeout(30)
			defer cancel()
			_, err := a.client.Update(ctx, device.ID, httpapi.UpdateRequest{Password: values[0]})
			return err
		}, "update accepted")
		return nil
	})
}

func (a *App) checkCastPrompt() {
	if a.castPromptOpen {
		return
	}
	if len(a.model.PendingCasts) == 0 {
		a.castPromptID = ""
		return
	}
	pending := a.model.PendingCasts[0]
	if pending.ID == a.castPromptID {
		return
	}
	a.castPromptID = pending.ID
	a.castPromptOpen = true
	name := pending.PeerName
	if name == "" {
		name = fallback(pending.PeerAddress, "a paired device")
	}
	a.choiceDialog("Cast request", "Allow "+name+" to cast its screen to this device?", "Allow", "Deny",
		func() { a.decideCast(pending.ID, true) },
		func() { a.decideCast(pending.ID, false) })
}

func (a *App) decideCast(id string, allow bool) {
	a.castPromptOpen = false
	ctx, cancel := a.withTimeout(15)
	defer cancel()
	if err := a.client.CastDecision(ctx, httpapi.CastDecisionRequest{ID: id, Allow: allow}); err != nil {
		a.setError(err)
	}
	a.refresh()
}

func (a *App) appendRemoteCapabilities(device httpapi.Device) {
	state := a.model.Registration(device.ID)
	section(a.statusBox, "Remote sessions")
	if !state.Loaded {
		if device.Remote {
			field(a.statusBox, "Capability", "enabled", "")
		} else {
			field(a.statusBox, "Capability", "disabled", "")
		}
		muted(a.statusBox, "Loading remote conditions...")
		return
	}
	info := state.Remote
	if !info.Enabled {
		field(a.statusBox, "Remote", "disabled", "")
		return
	}
	field(a.statusBox, "Remote control", yesNo(info.Control), "")
	if !info.Control && info.ControlReason != "" {
		field(a.statusBox, "Control reason", info.ControlReason, "nc-muted")
	}
	field(a.statusBox, "Accept cast", yesNo(info.Cast), "")
	if !info.Cast && info.CastReason != "" {
		field(a.statusBox, "Cast reason", info.CastReason, "nc-muted")
	}
	field(a.statusBox, "Display", yesNo(info.Display), "")
	field(a.statusBox, "Graphical session", yesNo(info.Graphical), "")
	if info.SessionActive {
		field(a.statusBox, "Session", fallback(info.SessionState, "active")+" ("+fallback(info.SessionRole, "-")+")", "")
		field(a.statusBox, "Sunshine", yesNo(info.SunshineRunning), "")
	} else {
		field(a.statusBox, "Session", "idle", "")
		field(a.statusBox, "Sunshine", "stopped", "")
	}
}

func yesNo(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}

func (a *App) register() {
	device, ok := a.selectedDevice()
	if !ok {
		return
	}
	repository, branch, host, account := registrationDefaults(device, a.model.Status)
	if strings.TrimSpace(repository) == "" {
		a.showRegisterDialog(repository, branch, host, account, nil, errors.New("the flake URL is required"))
		return
	}
	go func() {
		ctx, cancel := a.withTimeout(60)
		defer cancel()
		info, err := a.client.InspectFlake(ctx, httpapi.FlakeInspectRequest{Repository: repository, Branch: branch})
		glib.IdleAdd(func() bool {
			var hosts []string
			if err == nil {
				hosts = info.Hosts
			}
			a.showRegisterDialog(repository, branch, host, account, hosts, err)
			return false
		})
	}()
}

func (a *App) showRegisterDialog(repository, branch, host, account string, hosts []string, inspectErr error) {
	fields := []formField{
		{"Flake URL", repository, false, true, "Git URL of the flake, or path:/home/den/repos/nix-flake for a local Ojuny flake."},
		{"Branch", branch, false, true, "Git branch to evaluate."},
	}
	choices := map[int][]string{}
	hostIndex := -1
	hostValue := host
	description := "Point the selected devices at a flake, branch and host."
	switch len(hosts) {
	case 1:
		hostValue = hosts[0]
		description = "Point the selected devices at a flake and branch. The flake exposes one host: " + hosts[0] + "."
	case 0:
		if inspectErr != nil {
			description = "Point the selected devices at a flake, branch and host. Host detection did not complete: " + httpapi.CleanError(inspectErr.Error())
		}
		hostIndex = len(fields)
		fields = append(fields, formField{"Hostname", host, false, true, "nixosConfigurations.<hostname> in the flake."})
	default:
		hostIndex = len(fields)
		if !containsString(hosts, host) {
			hostValue = hosts[0]
		}
		fields = append(fields, formField{"Hostname", hostValue, false, true, "nixosConfigurations.<hostname> in the flake."})
		choices[hostIndex] = hosts
	}
	accountIndex := len(fields)
	fields = append(fields, formField{"Account", account, false, false, "Login account on the target."})
	passwordIndex := len(fields)
	fields = append(fields, formField{"Password", "", true, false, "Sudo password for that account. Leave empty when it has passwordless sudo."})
	a.formDialogChoices("Register", description, fields, choices, func(values []string) error {
		selectedHost := hostValue
		if hostIndex >= 0 {
			selectedHost = values[hostIndex]
		}
		a.forEachSelected(func(device httpapi.Device) error {
			ctx, cancel := a.withTimeout(30)
			defer cancel()
			return a.client.Register(ctx, device.ID, httpapi.RegisterRequest{
				Repository: values[0],
				Branch:     values[1],
				Host:       selectedHost,
				Account:    values[accountIndex],
				Password:   values[passwordIndex],
			})
		}, "registration accepted")
		return nil
	})
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func (a *App) unregister() {
	devices := a.selectedDevices()
	if len(devices) == 0 {
		a.showBanner("Select a device first.", true)
		return
	}
	a.formDialog("Unregister", "Remove the registration from each selected device. The running system stays; updates stop.", []formField{
		{"Password", "", true, false, "Sudo password for the target account. Leave empty when it has passwordless sudo."},
	}, func(values []string) error {
		a.forEachSelected(func(device httpapi.Device) error {
			ctx, cancel := a.withTimeout(30)
			defer cancel()
			return a.client.Unregister(ctx, device.ID, values[0])
		}, "registration removed")
		return nil
	})
}

func (a *App) publish() {
	a.formDialog("Publish", "Create an empty remote and move this no-commit device's registration to it.", []formField{
		{"New remote", "", false, true, "Git URL of the new remote repository."},
		{"Branch", "main", false, true, "Branch to push and register."},
		{"Password", "", true, false, "Sudo password for the configured account. Leave empty when it has passwordless sudo."},
	}, func(values []string) error {
		ctx, cancel := a.withTimeout(30)
		defer cancel()
		job, err := a.client.Publish(ctx, httpapi.PublishRequest{
			RemoteURL: values[0],
			Branch:    values[1],
			Password:  values[2],
		})
		if err != nil {
			return err
		}
		a.model.InvalidateRegistration(a.model.Status.ID)
		a.refresh()
		a.refreshStatus()
		a.setMessage("job " + job)
		return nil
	})
}

func (a *App) push() {
	devices := a.selectedDevices()
	if len(devices) == 0 {
		a.showBanner("Select a device first.", true)
		return
	}
	a.formDialog("Push to upstream", "Push each selected device's local flake commits to its configured upstream branch. Uncommitted files are not included.", []formField{
		{"Password", "", true, false, "Sudo password for the target account. Leave empty when it has passwordless sudo."},
	}, func(values []string) error {
		a.forEachSelected(func(device httpapi.Device) error {
			ctx, cancel := a.withTimeout(30)
			defer cancel()
			_, err := a.client.Push(ctx, device.ID, httpapi.PushRequest{Password: values[0]})
			return err
		}, "push accepted")
		return nil
	})
}

func (a *App) ssh() {
	devices := a.selectedDevices()
	if len(devices) == 0 {
		a.showBanner("Select a device first.", true)
		return
	}
	for _, device := range devices {
		if err := openTerminalHolding("nixconnect", "ssh", device.ID); err != nil {
			a.setError(err)
			return
		}
	}
	a.setMessage(fmt.Sprintf("SSH opened for %d devices", len(devices)))
}

func (a *App) remoteIn() {
	device, ok := a.selectedDevice()
	if !ok {
		a.showBanner("Select a device first.", true)
		return
	}
	ctx, cancel := a.withTimeout(30)
	defer cancel()
	session, err := a.client.RemoteIn(ctx, device.ID, remote.Request{})
	if err != nil {
		a.setError(err)
		return
	}
	a.startRemoteWatch(device.ID, session)
	a.setMessage("remote in started for " + fallback(device.Hostname, device.ID))
}

func (a *App) cast() {
	device, ok := a.selectedDevice()
	if !ok {
		a.showBanner("Select a receiver first.", true)
		return
	}
	ctx, cancel := a.withTimeout(30)
	defer cancel()
	session, err := a.client.Cast(ctx, device.ID, remote.CastRequest{})
	if err != nil {
		a.setError(err)
		return
	}
	a.startRemoteWatch(device.ID, session)
	a.setMessage("casting to " + fallback(device.Hostname, device.ID))
}

func (a *App) remoteStop() {
	if a.remoteDevice == "" {
		return
	}
	ctx, cancel := a.withTimeout(15)
	defer cancel()
	if err := a.client.RemoteStop(ctx, a.remoteDevice); err != nil {
		a.setError(err)
		return
	}
	a.remoteSession = nil
	a.remoteDevice = ""
	a.remoteClipboard = ""
	a.refreshStatus()
	a.updateActions()
	a.setMessage("remote session stopped")
}

func (a *App) startRemoteWatch(deviceID string, session remote.Session) {
	a.remoteDevice = deviceID
	copySession := session
	a.remoteSession = &copySession
	a.refreshStatus()
	a.updateActions()
	go func() {
		for {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			status, err := a.client.RemoteStatus(ctx, deviceID)
			if err == nil && status.Active() && status.State == remote.StateConnected && status.Role == remote.RoleClient {
				if remoteClip, err := a.client.LocalClipboardGet(ctx); err == nil && remoteClip.Text != "" && remoteClip.Text != a.remoteClipboard {
					if clipboard.Write(remoteClip.Text) == nil {
						a.remoteClipboard = remoteClip.Text
					}
				}
				if localClip, err := clipboard.Read(); err == nil && localClip != "" && localClip != a.remoteClipboard {
					if err := a.client.LocalClipboardSet(ctx, remote.Clipboard{Text: localClip}); err == nil {
						a.remoteClipboard = localClip
					}
				}
			}
			cancel()
			glib.IdleAdd(func() bool {
				if err != nil {
					a.setError(err)
					return false
				}
				next := status
				a.remoteSession = &next
				a.refreshStatus()
				a.updateActions()
				return false
			})
			if err != nil || !status.Active() {
				return
			}
			time.Sleep(2 * time.Second)
		}
	}()
}

func (a *App) pair() {
	device, ok := a.selectedDevice()
	if !ok {
		return
	}
	ctx, cancel := a.withTimeout(10)
	defer cancel()
	if a.pairResponse != nil && a.pairTarget == device.ID {
		if err := a.client.PairConfirm(ctx, httpapi.PairConfirmRequest{ID: a.pairResponse.ID, Code: a.pairResponse.Code}); err != nil {
			a.setError(err)
			return
		}
		a.pairResponse = nil
		a.pairTarget = ""
		a.refresh()
		a.setMessage("pairing confirmed; this device now manages " + fallback(device.Hostname, device.ID))
		return
	}
	response, err := a.client.PairStart(ctx, httpapi.PairRequest{PeerID: device.ID})
	if err != nil {
		a.setError(err)
		return
	}
	if response.Paired {
		a.pairResponse = nil
		a.pairTarget = ""
		a.refresh()
		a.setMessage("managed " + fallback(device.Hostname, device.ID) + "; the target already accepted this management key")
		return
	}
	a.pairResponse = &response
	a.pairTarget = device.ID
	a.messageDialog("Pairing", fmt.Sprintf("Code %s for %s.\n\nOn the target, confirm this code under Trust, then choose Pair again here.", response.Code, fallback(device.Hostname, device.ID)))
}

func (a *App) share() {
	ctx, cancel := a.withTimeout(10)
	defer cancel()
	response, err := a.client.ShareStart(ctx)
	if err != nil {
		a.setError(err)
		return
	}
	host := a.model.Status.Hostname
	if host == "" {
		host = "<this-host>"
	}
	command := fmt.Sprintf("nixconnect key receive %s %s", host, response.Secret)
	a.commandDialog("Share management key", fmt.Sprintf(
		"Secret: %s\nCode: %s\nExpires: %s\n\nCompare code %s on both devices before trusting the key. The secret is single use.\n\nOn the other device run:",
		response.Secret,
		response.Code,
		response.Expires.Local().Format("15:04:05"),
		response.Code,
	), command)
}

func (a *App) receive() {
	a.formDialog("Receive management key", "Import a management key from another device. Enter the sharing device and the one-time secret it shows.", []formField{
		{"Sharing device", "", false, true, "Hostname, short id or address of the sharing device."},
		{"Secret", "", true, true, "One-time secret from that device, valid for five minutes."},
	}, func(values []string) error {
		ctx, cancel := a.withTimeout(30)
		defer cancel()
		response, err := a.client.ReceiveKey(ctx, httpapi.KeyReceiveRequest{Address: values[0], Secret: values[1]})
		if err != nil {
			return err
		}
		a.refresh()
		a.setMessage(fmt.Sprintf("imported %s from %s; compare code %s", response.PublicKey, fallback(response.Source, response.SourceID), response.Code))
		return nil
	})
}

func (a *App) redeployKeys() {
	devices := a.selectedDevices()
	if len(devices) == 0 {
		a.showBanner("Select at least one device first.", true)
		return
	}
	a.confirmDialog("Re-deploy keys", fmt.Sprintf(
		"Install this device's selected management key on %d devices and remove every other manager key?",
		len(devices),
	), func() {
		a.forEachSelected(func(device httpapi.Device) error {
			ctx, cancel := a.withTimeout(30)
			defer cancel()
			return a.client.RedeployKeys(ctx, device.ID, httpapi.RedeployRequest{})
		}, "selected key installed")
	})
}

func (a *App) rotate() {
	a.confirmDialog("Rotate management key", "Create and select a new management key? Targets keep working until you re-deploy keys.", func() {
		ctx, cancel := a.withTimeout(30)
		defer cancel()
		fingerprint, err := a.client.RotateKey(ctx)
		if err != nil {
			a.setError(err)
			return
		}
		a.refresh()
		a.setMessage("created and selected " + fingerprint + "; run Re-deploy keys to install it")
	})
}

func (a *App) panic() {
	a.confirmDialog("Revoke all management privileges", "Remove every manager key from this device? Polkit asks for authorization and the device must then be paired again.", func() {
		ctx, cancel := a.withTimeout(60)
		defer cancel()
		if err := a.client.Panic(ctx); err != nil {
			a.setError(err)
			return
		}
		a.refresh()
		a.setMessage("every manager key was removed; only this device's own keys remain")
	})
}

func (a *App) reset() {
	a.confirmDialog("Reset registration", "Reset the registration to no-commit and disable updates?", func() {
		ctx, cancel := a.withTimeout(30)
		defer cancel()
		if err := a.client.ResetRegistration(ctx); err != nil {
			a.setError(err)
			return
		}
		a.model.InvalidateRegistration(a.model.Status.ID)
		a.refresh()
		a.refreshStatus()
		a.setMessage("registration reset to no-commit")
	})
}

func (a *App) buildISO() {
	sourceContext, cancelSource := a.withTimeout(5)
	source, err := a.client.ISOSource(sourceContext)
	cancelSource()
	if err != nil {
		a.setError(err)
		return
	}
	a.formDialog("Build deploy target ISO", "Build the deploy target ISO from this device. The selected management key is compiled in; the result is an out-link directory containing iso/<image>.iso.", []formField{
		{"Template source", source, false, true, "Git flake URL of the deploy target ISO template. It must expose nixosConfigurations.deploytarget."},
		{"Output link", "deploy-target-iso", false, true, "Path of the Nix out-link, for example ~/deploy-target-iso."},
	}, func(values []string) error {
		source := strings.TrimSpace(values[0])
		destination, err := isoOutputPath(values[1])
		if err != nil {
			return err
		}
		ctx, cancel := a.withTimeout(10)
		defer cancel()
		if err := a.client.SetISOSource(ctx, source); err != nil {
			return err
		}
		job, err := a.client.BuildISO(ctx, httpapi.ISORequest{Output: destination, Source: source})
		if err != nil {
			return err
		}
		a.refresh()
		a.setMessage("ISO job " + job + " -> " + destination)
		return nil
	})
}

func section(box *gtk.Box, text string) {
	label := gtk.NewLabel(text)
	label.AddCSSClass("nc-panel-title")
	label.SetXAlign(0)
	label.SetMarginTop(10)
	box.Append(label)
}

func field(box *gtk.Box, label, value, class string) {
	row := gtk.NewBox(gtk.OrientationHorizontal, 8)
	name := gtk.NewLabel(label)
	name.AddCSSClass("nc-muted")
	name.SetXAlign(0)
	name.SetSizeRequest(120, -1)
	content := gtk.NewLabel(value)
	content.SetXAlign(0)
	content.SetSelectable(true)
	content.SetWrap(true)
	content.SetHExpand(true)
	if class != "" {
		content.AddCSSClass(class)
	}
	row.Append(name)
	row.Append(content)
	box.Append(row)
}

func muted(box *gtk.Box, text string) {
	label := gtk.NewLabel(text)
	label.AddCSSClass("nc-muted")
	label.SetXAlign(0)
	box.Append(label)
}

func openBrowser(target string) error {
	for _, candidate := range []struct {
		name string
		args []string
	}{
		{"xdg-open", []string{target}},
		{"gio", []string{"open", target}},
	} {
		path, err := exec.LookPath(candidate.name)
		if err != nil {
			continue
		}
		command := exec.Command(path, candidate.args...)
		command.Env = os.Environ()
		return command.Start()
	}
	return fmt.Errorf("no browser launcher found")
}

func openTerminal(arguments ...string) error {
	for _, name := range []string{"xdg-terminal-exec", "ghostty", "xterm"} {
		path, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		if name == "ghostty" || name == "xterm" {
			arguments = append([]string{"-e"}, arguments...)
		}
		command := exec.Command(path, arguments...)
		command.Env = os.Environ()
		return command.Start()
	}
	return fmt.Errorf("no terminal emulator found")
}

// openTerminalHolding keeps the terminal window open after the command exits,
// so an ssh failure cannot disappear with the window.
func openTerminalHolding(arguments ...string) error {
	wrapped := append([]string{
		"sh", "-c",
		`"$@"; status=$?; printf '\n[exit %s] press enter to close\n' "$status"; read -r _`,
		"sh",
	}, arguments...)
	return openTerminal(wrapped...)
}
