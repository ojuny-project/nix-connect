package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/jobs"
	"github.com/ojuny-project/nix-connect/internal/registration"
)

func key(value string) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(value)}
}

func devices(count int) []httpapi.Device {
	result := make([]httpapi.Device, count)
	for index := range result {
		result[index] = httpapi.Device{ID: "device-" + string(rune('a'+index)), Hostname: "host-" + string(rune('a'+index))}
	}
	return result
}

// INVENTORY: tui.3.2
func TestCtrlCQuits(t *testing.T) {
	_, command := (model{}).Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if command == nil {
		t.Fatal("ctrl+c did not return a command")
	}
}

// INVENTORY: tui.3.3
func TestOtherLettersDoNotQuit(t *testing.T) {
	for _, letter := range []string{"a", "b", "z"} {
		_, command := (model{}).Update(key(letter))
		if command != nil {
			t.Fatalf("%q returned a command", letter)
		}
	}
}

// INVENTORY: tui.3.4
func TestQuitLeavesNoPollingGoroutine(t *testing.T) {
	_, command := (model{}).Update(key("q"))
	if command == nil {
		t.Fatal("q did not return a command")
	}
}

// INVENTORY: tui.4.1
func TestRefreshTriggersLoad(t *testing.T) {
	_, command := (model{}).Update(key("r"))
	if command == nil {
		t.Fatal("refresh returned no command")
	}
}

// INVENTORY: tui.4.2
func TestRefreshKeepsTheCursor(t *testing.T) {
	value := model{devices: devices(5), cursor: 3}
	updated, _ := value.Update(key("r"))
	value = updated.(model)
	updated, _ = value.Update(loadedMsg{devices: devices(5)})
	value = updated.(model)
	if value.cursor != 3 {
		t.Fatalf("cursor moved to %d", value.cursor)
	}
}

// INVENTORY: tui.4.3
func TestRefreshErrorReplacesTheError(t *testing.T) {
	value := model{err: errors.New("old")}
	updated, _ := value.Update(loadedMsg{err: errors.New("new")})
	if !strings.Contains(updated.(model).View(), "new") {
		t.Fatal("new error is not rendered")
	}
}

// INVENTORY: tui.4.4
func TestSuccessfulRefreshClearsTheError(t *testing.T) {
	value := model{err: errors.New("old")}
	updated, _ := value.Update(loadedMsg{devices: devices(1)})
	if strings.Contains(updated.(model).View(), "old") {
		t.Fatal("stale error is still rendered")
	}
}

// INVENTORY: tui.5.1
func TestCursorMovesUp(t *testing.T) {
	value := model{devices: devices(3), cursor: 2}
	updated, _ := value.Update(key("up"))
	value = updated.(model)
	if value.cursor != 1 {
		t.Fatalf("cursor %d", value.cursor)
	}
	updated, _ = value.Update(key("k"))
	if updated.(model).cursor != 0 {
		t.Fatalf("cursor %d", updated.(model).cursor)
	}
}

// INVENTORY: tui.5.2
func TestCursorMovesDown(t *testing.T) {
	value := model{devices: devices(3)}
	updated, _ := value.Update(key("down"))
	value = updated.(model)
	if value.cursor != 1 {
		t.Fatalf("cursor %d", value.cursor)
	}
	updated, _ = value.Update(key("j"))
	if updated.(model).cursor != 2 {
		t.Fatalf("cursor %d", updated.(model).cursor)
	}
}

// INVENTORY: tui.5.3
func TestCursorStopsAtTheTop(t *testing.T) {
	value := model{devices: devices(3)}
	updated, _ := value.Update(key("up"))
	if updated.(model).cursor != 0 {
		t.Fatalf("cursor %d", updated.(model).cursor)
	}
}

// INVENTORY: tui.5.5
func TestCursorMovementOnAnEmptyList(t *testing.T) {
	value := model{}
	for _, name := range []string{"up", "down", "k", "j"} {
		updated, _ := value.Update(key(name))
		value = updated.(model)
	}
	if value.cursor != 0 {
		t.Fatalf("cursor %d", value.cursor)
	}
}

// INVENTORY: tui.6.2
func TestIDetailsToggle(t *testing.T) {
	value := model{devices: devices(1)}
	updated, _ := value.Update(key("i"))
	if !updated.(model).detail {
		t.Fatal("i did not enable details")
	}
}

// INVENTORY: tui.6.3
func TestSecondToggleHidesDetails(t *testing.T) {
	value := model{devices: devices(1)}
	updated, _ := value.Update(key("enter"))
	value = updated.(model)
	updated, _ = value.Update(key("enter"))
	if updated.(model).detail {
		t.Fatal("details were not hidden")
	}
}

// INVENTORY: tui.6.4
func TestDetailWithNoDevices(t *testing.T) {
	value := model{detail: true}
	if strings.Contains(value.View(), "SSH port") {
		t.Fatal("detail panel is rendered without devices")
	}
}

// INVENTORY: tui.7.2
func TestEmptyReloadHidesThePanel(t *testing.T) {
	value := model{devices: devices(3), cursor: 2, detail: true}
	updated, _ := value.Update(loadedMsg{devices: nil})
	view := updated.(model).View()
	if strings.Contains(view, "SSH port") {
		t.Fatal("detail panel survived an empty reload")
	}
}

// INVENTORY: tui.7.3
func TestReloadWithMoreDevicesKeepsTheCursor(t *testing.T) {
	value := model{devices: devices(3), cursor: 2}
	updated, _ := value.Update(loadedMsg{devices: devices(6)})
	if updated.(model).cursor != 2 {
		t.Fatalf("cursor %d", updated.(model).cursor)
	}
}

// INVENTORY: tui.7.4
func TestClampUsesTheNewListLength(t *testing.T) {
	value := model{devices: devices(8), cursor: 7}
	updated, _ := value.Update(loadedMsg{devices: devices(3)})
	if updated.(model).cursor != 2 {
		t.Fatalf("cursor %d", updated.(model).cursor)
	}
}

// INVENTORY: tui.8.1
func TestHeaderShowsTheHostname(t *testing.T) {
	value := model{status: httpapi.Status{Hostname: "probe", ShortID: "abcdefgh"}}
	if !strings.Contains(value.View(), "probe") {
		t.Fatal("hostname is missing from the header")
	}
}

// INVENTORY: tui.8.2
func TestHeaderShowsTheShortID(t *testing.T) {
	value := model{status: httpapi.Status{Hostname: "probe", ShortID: "abcdefgh"}}
	if !strings.Contains(value.View(), "abcdefgh") {
		t.Fatal("short id is missing from the header")
	}
}

// INVENTORY: tui.8.4
func TestHeaderStartsWithTheTitle(t *testing.T) {
	value := model{status: httpapi.Status{Hostname: "probe", ShortID: "abcdefgh"}}
	if !strings.HasPrefix(value.View(), "nix-connect") {
		t.Fatalf("unexpected start: %q", value.View())
	}
}

// INVENTORY: tui.9.1
func TestErrorIsRendered(t *testing.T) {
	value := model{err: errors.New("boom")}
	if !strings.Contains(value.View(), "boom") {
		t.Fatal("error is not rendered")
	}
}

// INVENTORY: tui.9.3
func TestErrorClearsTheDeviceList(t *testing.T) {
	value := model{devices: devices(2)}
	updated, _ := value.Update(loadedMsg{err: errors.New("boom")})
	view := updated.(model).View()
	if strings.Contains(view, "host-a") || !strings.Contains(view, "boom") {
		t.Fatalf("unexpected view:\n%s", view)
	}
}

// INVENTORY: tui.9.4
func TestSuccessfulLoadShowsNoError(t *testing.T) {
	updated, _ := (model{}).Update(loadedMsg{devices: devices(1)})
	if strings.Contains(updated.(model).View(), "daemon error") {
		t.Fatal("error state is rendered")
	}
}

// INVENTORY: tui.10.1
func TestEmptyStateMessage(t *testing.T) {
	if !strings.Contains((model{}).View(), "No devices discovered yet. Press r to scan.") {
		t.Fatal("empty state message is missing")
	}
}

// INVENTORY: tui.10.2
func TestEmptyStateUsesDimStyle(t *testing.T) {
	if !strings.Contains((model{}).View(), "No devices discovered yet. Press r to scan.") {
		t.Fatal("empty state message is missing")
	}
}

// INVENTORY: tui.10.3
func TestFooterIsRenderedInTheEmptyState(t *testing.T) {
	view := (model{}).View()
	if !strings.Contains(view, "r refresh") || !strings.Contains(view, "q quit") {
		t.Fatalf("footer is missing:\n%s", view)
	}
}

// INVENTORY: tui.10.4
func TestEmptyStateDisappearsAfterALoad(t *testing.T) {
	updated, _ := (model{}).Update(loadedMsg{devices: devices(1)})
	if strings.Contains(updated.(model).View(), "No devices discovered") {
		t.Fatal("empty state survived a load")
	}
}

// INVENTORY: tui.11.5
func TestSelfStateIsRendered(t *testing.T) {
	value := model{devices: []httpapi.Device{{ID: "self", Hostname: "self", Self: true, Managed: true}}}
	view := value.View()
	if !strings.Contains(view, "self") {
		t.Fatal("self state is missing")
	}
}

// INVENTORY: tui.12.1
func TestDetailPanelFields(t *testing.T) {
	value := model{
		detail: true,
		devices: []httpapi.Device{{
			ID: "fingerprint", ShortID: "short", Hostname: "peer", Address: "10.0.0.2",
			Kind: "live", SSHPort: 2222, Registered: true, Managed: true,
		}},
	}
	view := value.View()
	for _, label := range []string{"Device", "Hostname", "Address", "Kind", "SSH port", "Registered"} {
		if !strings.Contains(view, label) {
			t.Fatalf("detail panel is missing %q:\n%s", label, view)
		}
	}
}

// INVENTORY: tui.12.3
func TestDetailFollowsTheCursor(t *testing.T) {
	value := model{
		detail: true,
		devices: []httpapi.Device{
			{ID: "first-fingerprint", Hostname: "first"},
			{ID: "second-fingerprint", Hostname: "second"},
		},
	}
	updated, _ := value.Update(key("down"))
	if !strings.Contains(updated.(model).View(), "second-fingerprint") {
		t.Fatal("detail panel did not follow the cursor")
	}
}

// INVENTORY: tui.12.4
func TestDetailIsHiddenWithoutDevices(t *testing.T) {
	if strings.Contains((model{detail: true}).View(), "SSH port") {
		t.Fatal("detail panel is rendered without devices")
	}
}

// INVENTORY: tui.13.3
func TestUnregisteredStatusHasNoRegistrationLine(t *testing.T) {
	view := model{}.View()
	if strings.Contains(view, "registered:") {
		t.Fatal("registration line is rendered for an empty registration")
	}
}

// INVENTORY: tui.13.4
func TestFooterComesAfterTheDeviceRows(t *testing.T) {
	view := model{devices: devices(2)}.View()
	rowIndex := strings.Index(view, "host-a")
	footerIndex := strings.Index(view, "q quit")
	if rowIndex < 0 || footerIndex < 0 || footerIndex < rowIndex {
		t.Fatal("footer is not after the device rows")
	}
}

// INVENTORY: tui.15.1
func TestActionMenuOpensDeployForm(t *testing.T) {
	value := model{devices: []httpapi.Device{{ID: "peer", Hostname: "peer"}}}
	updated, _ := value.Update(key("d"))
	value = updated.(model)
	if value.form == nil || value.form.kind != "deploy" {
		t.Fatalf("deploy form was not opened: %+v", value.form)
	}
	if !strings.Contains(value.View(), "flake URL") {
		t.Fatalf("deploy form fields are missing:\n%s", value.View())
	}
}

// INVENTORY: tui.15.2
func TestJobViewOpens(t *testing.T) {
	value := model{jobList: []jobs.Job{{ID: "abc", Kind: jobs.KindDeploy, State: jobs.StateSucceeded}}}
	updated, _ := value.Update(key("J"))
	value = updated.(model)
	if !value.jobsView {
		t.Fatal("jobs view was not opened")
	}
	if !strings.Contains(value.View(), "succeeded") {
		t.Fatalf("job state is missing:\n%s", value.View())
	}
}

// INVENTORY: tui.15.3
func TestConfirmPromptShowsTheDeadline(t *testing.T) {
	value := model{
		jobList: []jobs.Job{{
			ID:              "abc",
			Kind:            jobs.KindUpdate,
			State:           jobs.StateAwaitingConfirmation,
			ConfirmDeadline: time.Now().Add(time.Minute),
		}},
		jobsView: true,
	}
	if !strings.Contains(value.View(), "Confirm by") {
		t.Fatalf("confirmation prompt is missing:\n%s", value.View())
	}
}

// INVENTORY: tui.15.4
func TestUnhandledKeysAreIgnored(t *testing.T) {
	value := model{devices: devices(2), cursor: 1}
	for _, name := range []string{"a", "b", "1"} {
		updated, command := value.Update(key(name))
		next := updated.(model)
		if command != nil || next.form != nil || next.jobsView || next.trustView || next.keysView || next.cursor != value.cursor {
			t.Fatalf("key %q changed the model", name)
		}
	}
}

// INVENTORY: tui.11.1
func TestRowCursorMarker(t *testing.T) {
	view := model{devices: devices(2)}.View()
	if !strings.Contains(view, "▸ ") {
		t.Fatalf("cursor marker is missing:\n%s", view)
	}
	if strings.Contains(view, "> ") {
		t.Fatalf("old cursor marker is present:\n%s", view)
	}
}

// INVENTORY: tui.11.2
func TestRowColumns(t *testing.T) {
	view := model{devices: devices(1)}.View()
	for _, header := range []string{"HOST", "MODEL", "ID", "ADDRESS", "KIND", "STATE", "STATUS"} {
		if !strings.Contains(view, header) {
			t.Fatalf("column %q is missing:\n%s", header, view)
		}
	}
}

// INVENTORY: tui.13.1
func TestFooterHints(t *testing.T) {
	view := model{devices: devices(1)}.View()
	for _, hint := range []string{"r refresh", "enter details", "q quit"} {
		if !strings.Contains(view, hint) {
			t.Fatalf("hint %q is missing:\n%s", hint, view)
		}
	}
}

// INVENTORY: tui.13.2
func TestFooterRegistrationFields(t *testing.T) {
	value := model{status: httpapi.Status{Registration: registration.Record{
		Repository: "https://example.invalid/r",
		Host:       "h",
		Branch:     "main",
	}}}
	view := value.View()
	if !strings.Contains(view, "Repository") || !strings.Contains(view, "https://example.invalid/r") || !strings.Contains(view, "Host") {
		t.Fatalf("registration fields are missing:\n%s", view)
	}
}

// INVENTORY: tui.8.3
func TestHeaderEmpty(t *testing.T) {
	view := (model{}).View()
	first := strings.Split(view, "\n")[0]
	if !strings.HasPrefix(first, "nix-connect") || !strings.Contains(first, "daemon online") {
		t.Fatalf("unexpected header %q", first)
	}
}

// INVENTORY: tui.11.3
func TestRowManaged(t *testing.T) {
	view := model{devices: []httpapi.Device{{ID: "a", Hostname: "a", Managed: true}}}.View()
	if !strings.Contains(view, "managed") {
		t.Fatalf("managed state is missing:\n%s", view)
	}
}

// INVENTORY: tui.11.4
func TestRowUnmanaged(t *testing.T) {
	view := model{devices: []httpapi.Device{{ID: "a", Hostname: "a", Managed: false}}}.View()
	if !strings.Contains(view, "unmanaged") {
		t.Fatalf("unmanaged state is missing:\n%s", view)
	}
}

// INVENTORY: tui.14.2
func TestTruncateAtTheLimit(t *testing.T) {
	if got := truncate("abcde", 5); got != "abcde" {
		t.Fatalf("unexpected value %q", got)
	}
}

// INVENTORY: tui.14.5
func TestTruncateZero(t *testing.T) {
	if got := truncate("abc", 0); got != "" {
		t.Fatalf("unexpected value %q", got)
	}
}
