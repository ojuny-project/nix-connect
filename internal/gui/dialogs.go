package gui

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/diamondburned/gotk4/pkg/glib/v2"
	gtk "github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/jobs"
	"github.com/ojuny-project/nix-connect/internal/pairing"
	"github.com/ojuny-project/nix-connect/internal/trust"
)

type formField struct {
	label        string
	defaultValue string
	password     bool
	required     bool
	hint         string
}

const errorPreviewLimit = 1200

// errorPreview keeps the tail of a build error. Rendering a whole build log in
// a GtkLabel freezes the window, so the UI shows a bounded tail and writes the
// complete text only when the operator asks for it.
func errorPreview(message string) string {
	message = httpapi.CleanError(message)
	if len(message) <= errorPreviewLimit {
		return message
	}
	note := fmt.Sprintf("… %d bytes total, showing the last %d bytes. Use Save error for the full log.\n\n", len(message), errorPreviewLimit)
	return note + message[len(message)-errorPreviewLimit:]
}

func (a *App) formDialog(title, description string, fields []formField, submit func([]string) error) {
	a.formDialogChoices(title, description, fields, nil, submit)
}

// formDialogChoices is formDialog with optional dropdown choices per field.
// A field with choices renders a dropdown instead of an entry.
func (a *App) formDialogChoices(title, description string, fields []formField, choices map[int][]string, submit func([]string) error) {
	dialog := gtk.NewDialog()
	dialog.SetTitle(title)
	dialog.SetTransientFor(&a.window.Window)
	dialog.SetModal(true)
	dialog.SetDefaultSize(560, -1)
	dialog.AddButton("Cancel", int(gtk.ResponseCancel))
	dialog.AddButton(title, int(gtk.ResponseOK))

	content := dialog.ContentArea()
	content.SetSpacing(8)
	if description != "" {
		label := gtk.NewLabel(description)
		label.SetXAlign(0)
		label.SetWrap(true)
		label.SetWrapMode(pango.WrapWordChar)
		label.SetMaxWidthChars(64)
		content.Append(label)
	}

	getters := make([]func() string, len(fields))
	var lastEntry *gtk.Entry
	for index, field := range fields {
		box := gtk.NewBox(gtk.OrientationVertical, 3)
		label := gtk.NewLabel(field.label)
		label.AddCSSClass("nc-field-label")
		label.SetXAlign(0)
		box.Append(label)
		if options := choices[index]; len(options) > 0 {
			dropdown := gtk.NewDropDownFromStrings(options)
			dropdown.SetHExpand(true)
			dropdown.SetTooltipText(field.label)
			selected := 0
			for optionIndex, option := range options {
				if option == field.defaultValue {
					selected = optionIndex
					break
				}
			}
			dropdown.SetSelected(uint(selected))
			box.Append(dropdown)
			getters[index] = func() string { return dropdownValue(dropdown) }
		} else {
			entry := gtk.NewEntry()
			entry.SetHExpand(true)
			entry.SetTooltipText(field.label)
			if field.password {
				entry.SetVisibility(false)
			}
			if field.defaultValue != "" {
				entry.Buffer().SetText(field.defaultValue, -1)
			}
			box.Append(entry)
			getters[index] = func() string { return entry.Buffer().Text() }
			lastEntry = entry
		}
		if field.hint != "" {
			hint := gtk.NewLabel(field.hint)
			hint.AddCSSClass("nc-muted")
			hint.SetXAlign(0)
			hint.SetWrap(true)
			box.Append(hint)
		}
		content.Append(box)
	}

	errorLabel := gtk.NewLabel("")
	errorLabel.AddCSSClass("nc-state-error")
	errorLabel.SetXAlign(0)
	errorLabel.SetWrap(true)
	errorLabel.SetVisible(false)
	content.Append(errorLabel)

	dialog.ConnectResponse(func(response int) {
		if response != int(gtk.ResponseOK) {
			dialog.Close()
			return
		}
		values := make([]string, len(fields))
		for index := range fields {
			values[index] = getters[index]()
		}
		for index, field := range fields {
			if field.required && valueEmpty(values[index]) {
				errorLabel.SetText(field.label + " is required")
				errorLabel.SetVisible(true)
				return
			}
		}
		if err := submit(values); err != nil {
			errorLabel.SetText(httpapi.CleanError(err.Error()))
			errorLabel.SetVisible(true)
			return
		}
		dialog.Close()
	})

	if lastEntry != nil {
		lastEntry.ConnectActivate(func() {
			dialog.Response(int(gtk.ResponseOK))
		})
	}
	dialog.Present()
}

func valueEmpty(value string) bool {
	for _, char := range value {
		if char != ' ' && char != '\t' && char != '\n' {
			return false
		}
	}
	return true
}

func (a *App) choiceDialog(title, text, allowLabel, denyLabel string, onAllow, onDeny func()) {
	dialog := gtk.NewDialog()
	dialog.SetTitle(title)
	dialog.SetTransientFor(&a.window.Window)
	dialog.SetModal(true)
	dialog.AddButton(denyLabel, int(gtk.ResponseCancel))
	dialog.AddButton(allowLabel, int(gtk.ResponseOK))
	label := gtk.NewLabel(text)
	label.SetXAlign(0)
	label.SetWrap(true)
	label.SetWrapMode(pango.WrapWordChar)
	label.SetMaxWidthChars(64)
	dialog.ContentArea().Append(label)
	dialog.ConnectResponse(func(response int) {
		dialog.Close()
		if response == int(gtk.ResponseOK) {
			onAllow()
			return
		}
		onDeny()
	})
	dialog.Present()
}

func (a *App) confirmDialog(title, text string, action func()) {
	dialog := gtk.NewDialog()
	dialog.SetTitle(title)
	dialog.SetTransientFor(&a.window.Window)
	dialog.SetModal(true)
	dialog.AddButton("Cancel", int(gtk.ResponseCancel))
	dialog.AddButton("Continue", int(gtk.ResponseOK))

	label := gtk.NewLabel(text)
	label.SetXAlign(0)
	label.SetWrap(true)
	label.SetWrapMode(pango.WrapWordChar)
	label.SetMaxWidthChars(64)
	dialog.ContentArea().Append(label)

	dialog.ConnectResponse(func(response int) {
		dialog.Close()
		if response == int(gtk.ResponseOK) {
			action()
		}
	})
	dialog.Present()
}

func (a *App) messageDialog(title, text string) {
	dialog := gtk.NewDialog()
	dialog.SetTitle(title)
	dialog.SetTransientFor(&a.window.Window)
	dialog.SetModal(true)
	dialog.AddButton("Close", int(gtk.ResponseClose))

	label := gtk.NewLabel(text)
	label.SetXAlign(0)
	label.SetWrap(true)
	label.SetWrapMode(pango.WrapWordChar)
	label.SetMaxWidthChars(64)
	label.SetSelectable(true)
	dialog.ContentArea().Append(label)

	dialog.ConnectResponse(func(int) { dialog.Close() })
	dialog.Present()
}

// commandDialog shows a message and one command on its own unwrapped line, so
// selecting the command cannot insert a line break into a secret.
func (a *App) commandDialog(title, text, command string) {
	dialog := gtk.NewDialog()
	dialog.SetTitle(title)
	dialog.SetTransientFor(&a.window.Window)
	dialog.SetModal(true)
	dialog.AddButton("Close", int(gtk.ResponseClose))

	content := gtk.NewBox(gtk.OrientationVertical, 8)
	message := gtk.NewLabel(text)
	message.SetXAlign(0)
	message.SetWrap(true)
	message.SetWrapMode(pango.WrapWordChar)
	message.SetMaxWidthChars(64)
	message.SetSelectable(true)
	content.Append(message)

	scroller := gtk.NewScrolledWindow()
	scroller.SetPolicy(gtk.PolicyAutomatic, gtk.PolicyNever)
	line := gtk.NewLabel(command)
	line.SetXAlign(0)
	line.SetSelectable(true)
	line.AddCSSClass("nc-mono")
	scroller.SetChild(line)
	content.Append(scroller)

	dialog.ContentArea().Append(content)
	dialog.ConnectResponse(func(int) { dialog.Close() })
	dialog.Present()
}

func (a *App) openJobs() {
	window := gtk.NewWindow()
	window.SetTitle("Jobs")
	window.SetTransientFor(&a.window.Window)
	window.SetModal(true)
	window.SetDefaultSize(1000, 620)

	root := gtk.NewBox(gtk.OrientationVertical, 8)
	root.SetMarginTop(12)
	root.SetMarginBottom(12)
	root.SetMarginStart(12)
	root.SetMarginEnd(12)

	summary := gtk.NewLabel("")
	summary.SetXAlign(0)
	root.Append(summary)

	header := gtk.NewGrid()
	header.SetColumnSpacing(12)
	header.SetColumnHomogeneous(true)
	columns := []string{"ID", "KIND", "TARGET", "STATE", "UPDATED"}
	for index, column := range columns {
		label := gtk.NewLabel(column)
		label.AddCSSClass("nc-table-header")
		label.SetXAlign(0)
		label.SetHExpand(true)
		header.Attach(label, index, 0, 1, 1)
	}
	root.Append(header)
	root.Append(gtk.NewSeparator(gtk.OrientationHorizontal))

	list := gtk.NewListBox()
	list.SetSelectionMode(gtk.SelectionSingle)
	scrolled := gtk.NewScrolledWindow()
	scrolled.SetChild(list)
	scrolled.SetPolicy(gtk.PolicyAutomatic, gtk.PolicyAutomatic)
	scrolled.SetPropagateNaturalWidth(true)
	scrolled.SetVExpand(true)
	root.Append(scrolled)

	detail := gtk.NewBox(gtk.OrientationVertical, 3)
	detail.SetMarginTop(6)
	detailScroll := gtk.NewScrolledWindow()
	detailScroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	detailScroll.SetChild(detail)
	detailScroll.SetSizeRequest(-1, 220)
	detailScroll.SetVisible(false)
	root.Append(detailScroll)

	buttons := gtk.NewBox(gtk.OrientationHorizontal, 6)
	confirm := gtk.NewButtonWithLabel("Confirm selected")
	confirm.SetTooltipText("Confirm the selected magic rollback job")
	cancel := gtk.NewButtonWithLabel("Cancel selected")
	cancel.SetTooltipText("Cancel the selected job")
	saveError := gtk.NewButtonWithLabel("Save error")
	saveError.SetTooltipText("Write the full error of the selected job to your home directory")
	reload := gtk.NewButtonWithLabel("Refresh")
	reload.SetTooltipText("Reload the job list")
	closeButton := gtk.NewButtonWithLabel("Close")
	buttons.Append(confirm)
	buttons.Append(cancel)
	buttons.Append(saveError)
	buttons.Append(reload)
	buttons.Append(closeButton)
	root.Append(buttons)

	window.SetChild(root)

	var items []jobs.Job
	selected := -1
	lastSignature := ""
	lastInteraction := time.Time{}
	showDetail := func() {
		clearBox(detail)
		if selected < 0 || selected >= len(items) {
			detailScroll.SetVisible(false)
			return
		}
		detailScroll.SetVisible(true)
		job := items[selected]
		field(detail, "Kind", string(job.Kind), "")
		field(detail, "Target", job.Target, "nc-mono")
		field(detail, "Phase", fallback(job.Phase, "-"), "")
		field(detail, "State", string(job.State), jobStateClass(job.State))
		if job.Error != "" {
			field(detail, "Error", errorPreview(job.Error), "nc-state-error")
		}
		if !job.ConfirmDeadline.IsZero() {
			field(detail, "Confirm by", formatTimestamp(job.ConfirmDeadline), "nc-state-warn")
		}
		field(detail, "Revision", fallback(job.Revision, "-"), "nc-mono")
		field(detail, "Owner", job.Owner, "nc-mono")
		field(detail, "Updated", formatTimestamp(job.Updated), "")
	}
	refreshing := false
	refreshJobs := func() {
		if refreshing {
			return
		}
		refreshing = true
		go func() {
			ctx, cancelContext := a.withTimeout(10)
			loaded, err := a.client.Jobs(ctx)
			cancelContext()
			glib.IdleAdd(func() bool {
				refreshing = false
				if !window.Visible() {
					return false
				}
				if err != nil {
					summary.SetText(httpapi.CleanError(err.Error()))
					return false
				}
				active, _ := (&Model{Jobs: loaded}).ActiveJobs()
				summary.SetText(fmt.Sprintf("%d jobs across all devices, %d active", len(loaded), active))
				signature := ""
				for _, job := range loaded {
					signature += fmt.Sprintf("%s:%s:%s:%d:%d|", job.ID, job.State, job.Phase, len(job.Error), job.Updated.UnixNano())
				}
				if signature == lastSignature {
					items = loaded
					return false
				}
				lastSignature = signature
				previousID := ""
				if selected >= 0 && selected < len(items) {
					previousID = items[selected].ID
				}
				items = loaded
				selected = -1
				list.RemoveAll()
				for index, job := range items {
					list.Append(jobRow(job))
					if job.ID == previousID {
						selected = index
						list.SelectRow(list.RowAtIndex(index))
					}
				}
				showDetail()
				return false
			})
		}()
	}
	list.ConnectRowSelected(func(row *gtk.ListBoxRow) {
		lastInteraction = time.Now()
		if row == nil {
			selected = -1
			showDetail()
			return
		}
		selected = row.Index()
		showDetail()
	})

	confirm.ConnectClicked(func() {
		if selected < 0 || selected >= len(items) {
			summary.SetText("Select a job first.")
			return
		}
		id := items[selected].ID
		go func() {
			ctx, cancelContext := a.withTimeout(30)
			defer cancelContext()
			err := a.client.Confirm(ctx, id)
			glib.IdleAdd(func() bool {
				if err != nil {
					summary.SetText(httpapi.CleanError(err.Error()))
					return false
				}
				a.setMessage("job confirmed: " + id)
				refreshJobs()
				return false
			})
		}()
	})
	cancel.ConnectClicked(func() {
		if selected < 0 || selected >= len(items) {
			summary.SetText("Select a job first.")
			return
		}
		id := items[selected].ID
		go func() {
			ctx, cancelContext := a.withTimeout(30)
			defer cancelContext()
			err := a.client.Cancel(ctx, id)
			glib.IdleAdd(func() bool {
				if err != nil {
					summary.SetText(httpapi.CleanError(err.Error()))
					return false
				}
				a.setMessage("job cancelled: " + id)
				refreshJobs()
				return false
			})
		}()
	})
	saveError.ConnectClicked(func() {
		if selected < 0 || selected >= len(items) {
			summary.SetText("Select a job first.")
			return
		}
		job := items[selected]
		if job.Error == "" {
			summary.SetText("The selected job has no error.")
			return
		}
		home, err := os.UserHomeDir()
		if err != nil {
			summary.SetText(httpapi.CleanError(err.Error()))
			return
		}
		path := filepath.Join(home, "nix-connect-"+job.ID+"-error.log")
		if err := os.WriteFile(path, []byte(job.Error), 0o600); err != nil {
			summary.SetText(httpapi.CleanError(err.Error()))
			return
		}
		summary.SetText("saved " + path)
	})
	reload.ConnectClicked(refreshJobs)
	closeButton.ConnectClicked(func() { window.Close() })

	refreshJobs()
	glib.TimeoutAdd(2000, func() bool {
		if !window.Visible() {
			return false
		}
		if time.Since(lastInteraction) < 500*time.Millisecond {
			return true
		}
		refreshJobs()
		return true
	})
	window.Present()
}

func jobRow(job jobs.Job) *gtk.ListBoxRow {
	row := gtk.NewListBoxRow()
	grid := gtk.NewGrid()
	grid.SetColumnSpacing(12)
	grid.SetColumnHomogeneous(true)
	grid.SetMarginTop(5)
	grid.SetMarginBottom(5)
	grid.SetMarginStart(6)
	grid.SetMarginEnd(6)
	values := []struct {
		text  string
		class string
	}{
		{job.ID, "nc-mono"},
		{string(job.Kind), ""},
		{fallback(job.Target, "-"), ""},
		{string(job.State), jobStateClass(job.State)},
		{job.Updated.Local().Format("15:04:05"), ""},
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
	row.SetTooltipText(job.ID + "\n" + string(job.Kind) + " " + string(job.State) + "\n" + fallback(job.Phase, "-"))
	return row
}

func (a *App) openTrust() {
	window := gtk.NewWindow()
	window.SetTitle("Trust")
	window.SetTransientFor(&a.window.Window)
	window.SetModal(true)
	window.SetDefaultSize(1000, 720)

	root := gtk.NewBox(gtk.OrientationVertical, 8)
	root.SetMarginTop(12)
	root.SetMarginBottom(12)
	root.SetMarginStart(12)
	root.SetMarginEnd(12)

	summary := gtk.NewLabel("")
	summary.SetXAlign(0)
	root.Append(summary)

	root.Append(tableTitle("Pending pairings"))
	pendingHeader := tableHeader([]string{"PAIRING", "DEVICE", "CODE", "EXPIRES"})
	root.Append(pendingHeader)
	pendingList := gtk.NewListBox()
	pendingList.SetSelectionMode(gtk.SelectionSingle)
	root.Append(tableScroll(pendingList))

	root.Append(tableTitle("Accepted manager keys"))
	managerHeader := tableHeader([]string{"FINGERPRINT", "LABEL", "SOURCE", "ADDED"})
	root.Append(managerHeader)
	managerList := gtk.NewListBox()
	managerList.SetSelectionMode(gtk.SelectionSingle)
	root.Append(tableScroll(managerList))

	root.Append(tableTitle("Targets"))
	targetHeader := tableHeader([]string{"FINGERPRINT", "HOST", "MODEL", "ADDRESS", "ADDED"})
	root.Append(targetHeader)
	targetList := gtk.NewListBox()
	targetList.SetSelectionMode(gtk.SelectionSingle)
	root.Append(tableScroll(targetList))

	buttons := gtk.NewBox(gtk.OrientationHorizontal, 6)
	confirmPending := gtk.NewButtonWithLabel("Confirm selected pairing")
	confirmPending.SetTooltipText("Accept the manager key of the selected pending pairing on this device")
	removeManager := gtk.NewButtonWithLabel("Remove manager key")
	removeManager.SetTooltipText("Stop accepting the selected management key on this device")
	forgetTarget := gtk.NewButtonWithLabel("Forget target")
	forgetTarget.SetTooltipText("Stop listing the selected device as managed here; its manager keys are unchanged")
	reload := gtk.NewButtonWithLabel("Refresh")
	closeButton := gtk.NewButtonWithLabel("Close")
	buttons.Append(confirmPending)
	buttons.Append(removeManager)
	buttons.Append(forgetTarget)
	buttons.Append(reload)
	buttons.Append(closeButton)
	root.Append(buttons)

	window.SetChild(root)

	var pending []pairing.Request
	var managers []trust.Manager
	var targets []trust.Target
	selectedPending := ""
	selectedManager := ""
	selectedTarget := ""
	lastSignature := ""
	lastInteraction := time.Time{}
	pendingList.ConnectRowSelected(func(row *gtk.ListBoxRow) {
		if row == nil || row.Index() < 0 || row.Index() >= len(pending) {
			return
		}
		selectedPending = pending[row.Index()].ID
		lastInteraction = time.Now()
	})
	managerList.ConnectRowSelected(func(row *gtk.ListBoxRow) {
		if row == nil || row.Index() < 0 || row.Index() >= len(managers) {
			return
		}
		selectedManager = managers[row.Index()].Fingerprint
		lastInteraction = time.Now()
	})
	targetList.ConnectRowSelected(func(row *gtk.ListBoxRow) {
		if row == nil || row.Index() < 0 || row.Index() >= len(targets) {
			return
		}
		selectedTarget = targets[row.Index()].Fingerprint
		lastInteraction = time.Now()
	})
	refreshTrust := func() {
		ctx, cancelContext := a.withTimeout(5)
		loadedPending, err := a.client.PairPending(ctx)
		if err != nil {
			summary.SetText(httpapi.CleanError(err.Error()))
			cancelContext()
			return
		}
		loadedManagers, err := a.client.Managers(ctx)
		if err != nil {
			summary.SetText(httpapi.CleanError(err.Error()))
			cancelContext()
			return
		}
		loadedTargets, err := a.client.Targets(ctx)
		cancelContext()
		if err != nil {
			summary.SetText(httpapi.CleanError(err.Error()))
			return
		}
		signature := fmt.Sprintf("%d/%d/%d", len(loadedPending), len(loadedManagers), len(loadedTargets))
		for _, request := range loadedPending {
			signature += "|p:" + request.ID
		}
		for _, manager := range loadedManagers {
			signature += "|m:" + manager.Fingerprint
		}
		for _, target := range loadedTargets {
			signature += "|t:" + target.Fingerprint
		}
		pending = loadedPending
		managers = loadedManagers
		targets = loadedTargets
		summary.SetText(fmt.Sprintf("%d pending, %d manager keys, %d targets", len(pending), len(managers), len(targets)))
		if signature == lastSignature {
			return
		}
		lastSignature = signature
		pendingList.RemoveAll()
		for index, request := range pending {
			pendingList.Append(pendingRow(request))
			if request.ID == selectedPending {
				pendingList.SelectRow(pendingList.RowAtIndex(index))
			}
		}
		managerList.RemoveAll()
		for index, manager := range managers {
			managerList.Append(managerRow(manager))
			if manager.Fingerprint == selectedManager {
				managerList.SelectRow(managerList.RowAtIndex(index))
			}
		}
		targetList.RemoveAll()
		for index, target := range targets {
			targetList.Append(targetRow(target))
			if target.Fingerprint == selectedTarget {
				targetList.SelectRow(targetList.RowAtIndex(index))
			}
		}
	}
	confirmPending.ConnectClicked(func() {
		row := pendingList.SelectedRow()
		if row == nil {
			summary.SetText("Select a pending pairing first.")
			return
		}
		index := row.Index()
		if index < 0 || index >= len(pending) {
			return
		}
		request := pending[index]
		ctx, cancelContext := a.withTimeout(30)
		defer cancelContext()
		if err := a.client.PairConfirm(ctx, httpapi.PairConfirmRequest{ID: request.ID, Code: request.Code}); err != nil {
			summary.SetText(httpapi.CleanError(err.Error()))
			return
		}
		a.setMessage("pairing confirmed; manager key accepted")
		refreshTrust()
	})
	removeManager.ConnectClicked(func() {
		row := managerList.SelectedRow()
		if row == nil {
			summary.SetText("Select a manager key first.")
			return
		}
		index := row.Index()
		if index < 0 || index >= len(managers) {
			return
		}
		fingerprint := managers[index].Fingerprint
		a.confirmDialog("Remove manager key", "Stop accepting the manager key "+fingerprint+" on this device?", func() {
			ctx, cancelContext := a.withTimeout(30)
			defer cancelContext()
			if err := a.client.RemoveManager(ctx, fingerprint); err != nil {
				a.setError(err)
				return
			}
			a.setMessage("manager key removed: " + fingerprint)
			refreshTrust()
		})
	})
	forgetTarget.ConnectClicked(func() {
		row := targetList.SelectedRow()
		if row == nil {
			summary.SetText("Select a target first.")
			return
		}
		index := row.Index()
		if index < 0 || index >= len(targets) {
			return
		}
		fingerprint := targets[index].Fingerprint
		a.confirmDialog("Forget target", "Stop listing "+fingerprint+" as a target? Its manager keys are unchanged, so it can still be managed by its remaining keys.", func() {
			ctx, cancelContext := a.withTimeout(30)
			defer cancelContext()
			if err := a.client.RemoveTarget(ctx, fingerprint); err != nil {
				a.setError(err)
				return
			}
			a.setMessage("target forgotten: " + fingerprint)
			refreshTrust()
		})
	})
	reload.ConnectClicked(refreshTrust)
	closeButton.ConnectClicked(func() { window.Close() })

	refreshTrust()
	glib.TimeoutAdd(3000, func() bool {
		if !window.Visible() {
			return false
		}
		if time.Since(lastInteraction) < 500*time.Millisecond {
			return true
		}
		refreshTrust()
		return true
	})
	window.Present()
}

func (a *App) openKeys() {
	window := gtk.NewWindow()
	window.SetTitle("Management keys")
	window.SetTransientFor(&a.window.Window)
	window.SetModal(true)
	window.SetDefaultSize(980, 480)

	root := gtk.NewBox(gtk.OrientationVertical, 8)
	root.SetMarginTop(12)
	root.SetMarginBottom(12)
	root.SetMarginStart(12)
	root.SetMarginEnd(12)

	summary := gtk.NewLabel("")
	summary.SetXAlign(0)
	root.Append(summary)
	root.Append(tableHeader([]string{"STATE", "FINGERPRINT", "ADDED", "PUBLIC KEY"}))

	list := gtk.NewListBox()
	list.SetSelectionMode(gtk.SelectionSingle)
	root.Append(tableScroll(list))

	buttons := gtk.NewBox(gtk.OrientationHorizontal, 6)
	selectButton := gtk.NewButtonWithLabel("Select key")
	selectButton.SetTooltipText("Use this key for pairing and ISO builds")
	rotateButton := gtk.NewButtonWithLabel("Create key")
	rotateButton.SetTooltipText("Create and select a new management key; old keys are kept")
	shareButton := gtk.NewButtonWithLabel("Share key")
	shareButton.SetTooltipText("Share the selected key with another device using a one-time secret")
	receiveButton := gtk.NewButtonWithLabel("Receive key")
	receiveButton.SetTooltipText("Import a key shared by another device")
	reload := gtk.NewButtonWithLabel("Refresh")
	closeButton := gtk.NewButtonWithLabel("Close")
	buttons.Append(selectButton)
	buttons.Append(rotateButton)
	buttons.Append(shareButton)
	buttons.Append(receiveButton)
	buttons.Append(reload)
	buttons.Append(closeButton)
	root.Append(buttons)
	window.SetChild(root)

	var keys []httpapi.KeyInfo
	refreshKeys := func() {
		ctx, cancelContext := a.withTimeout(5)
		loaded, err := a.client.Keys(ctx)
		cancelContext()
		if err != nil {
			summary.SetText(httpapi.CleanError(err.Error()))
			return
		}
		keys = loaded
		selected := ""
		for _, key := range keys {
			if key.Selected {
				selected = key.Fingerprint
			}
		}
		summary.SetText(fmt.Sprintf("%d keys; pairing and ISO use %s; management uses all of them", len(keys), fallback(selected, "-")))
		list.RemoveAll()
		for _, key := range keys {
			list.Append(keyRow(key))
		}
	}
	list.ConnectRowSelected(func(row *gtk.ListBoxRow) {})
	selectButton.ConnectClicked(func() {
		row := list.SelectedRow()
		if row == nil {
			summary.SetText("Select a key first.")
			return
		}
		index := row.Index()
		if index < 0 || index >= len(keys) {
			return
		}
		ctx, cancelContext := a.withTimeout(30)
		defer cancelContext()
		if err := a.client.SelectKey(ctx, keys[index].Fingerprint); err != nil {
			summary.SetText(httpapi.CleanError(err.Error()))
			return
		}
		a.setMessage("selected key " + keys[index].Fingerprint)
		a.refresh()
		refreshKeys()
	})
	rotateButton.ConnectClicked(a.rotate)
	shareButton.ConnectClicked(a.share)
	receiveButton.ConnectClicked(a.receive)
	reload.ConnectClicked(refreshKeys)
	closeButton.ConnectClicked(func() { window.Close() })

	refreshKeys()
	window.Present()
}

func tableTitle(text string) *gtk.Label {
	label := gtk.NewLabel(text)
	label.AddCSSClass("nc-panel-title")
	label.SetXAlign(0)
	return label
}

func tableHeader(columns []string) *gtk.Grid {
	header := gtk.NewGrid()
	header.SetColumnSpacing(12)
	header.SetColumnHomogeneous(true)
	for index, column := range columns {
		label := gtk.NewLabel(column)
		label.AddCSSClass("nc-table-header")
		label.SetXAlign(0)
		label.SetHExpand(true)
		header.Attach(label, index, 0, 1, 1)
	}
	return header
}

func tableScroll(list *gtk.ListBox) *gtk.ScrolledWindow {
	scrolled := gtk.NewScrolledWindow()
	scrolled.SetChild(list)
	scrolled.SetPolicy(gtk.PolicyAutomatic, gtk.PolicyAutomatic)
	scrolled.SetPropagateNaturalWidth(true)
	scrolled.SetVExpand(true)
	return scrolled
}

func pendingRow(request pairing.Request) *gtk.ListBoxRow {
	values := []struct {
		text  string
		class string
	}{
		{request.ID, "nc-mono"},
		{request.PeerID, "nc-mono"},
		{request.Code, "nc-state-warn"},
		{request.Expires.Local().Format("15:04"), ""},
	}
	row := gridRow(values)
	row.SetTooltipText("Pairing " + request.ID + "\nManager " + request.PeerID + "\nCode " + request.Code + "\nKey " + request.ManagerKey)
	return row
}

func managerRow(manager trust.Manager) *gtk.ListBoxRow {
	values := []struct {
		text  string
		class string
	}{
		{manager.Fingerprint, "nc-mono"},
		{fallback(manager.Label, "-"), ""},
		{fallback(manager.Source, "-"), ""},
		{manager.AddedAt.Local().Format("2006-01-02 15:04"), ""},
	}
	row := gridRow(values)
	row.SetTooltipText(manager.Fingerprint + "\n" + manager.PublicKey)
	return row
}

func targetRow(target trust.Target) *gtk.ListBoxRow {
	values := []struct {
		text  string
		class string
	}{
		{target.Fingerprint, "nc-mono"},
		{fallback(target.Hostname, "-"), ""},
		{fallback(target.Model, "-"), ""},
		{fallback(target.Address, "-"), ""},
		{target.AddedAt.Local().Format("2006-01-02 15:04"), ""},
	}
	row := gridRow(values)
	row.SetTooltipText(target.Fingerprint + "\n" + fallback(target.Hostname, "-") + "\n" + fallback(target.Model, "-") + "\n" + fallback(target.Address, "-"))
	return row
}

func keyRow(key httpapi.KeyInfo) *gtk.ListBoxRow {
	state := ""
	if key.Selected {
		state = "selected"
	}
	values := []struct {
		text  string
		class string
	}{
		{state, "nc-state-ok"},
		{key.Fingerprint, "nc-mono"},
		{formatTimestamp(key.AddedAt), ""},
		{key.PublicKey, "nc-mono"},
	}
	row := gridRow(values)
	row.SetTooltipText(key.Fingerprint + "\n" + key.PublicKey)
	return row
}

func gridRow(values []struct {
	text  string
	class string
}) *gtk.ListBoxRow {
	row := gtk.NewListBoxRow()
	grid := gtk.NewGrid()
	grid.SetColumnSpacing(12)
	grid.SetColumnHomogeneous(true)
	grid.SetMarginTop(5)
	grid.SetMarginBottom(5)
	grid.SetMarginStart(6)
	grid.SetMarginEnd(6)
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
	return row
}

func clearBox(box *gtk.Box) {
	for child := box.FirstChild(); child != nil; child = box.FirstChild() {
		box.Remove(child)
	}
}
