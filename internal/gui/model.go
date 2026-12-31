package gui

import (
	"context"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/jobs"
	"github.com/ojuny-project/nix-connect/internal/pairing"
	"github.com/ojuny-project/nix-connect/internal/pathutil"
	"github.com/ojuny-project/nix-connect/internal/registration"
	"github.com/ojuny-project/nix-connect/internal/trust"
)

type RegistrationState struct {
	Record registration.Record
	Flake  httpapi.FlakeStatus
	Remote httpapi.RemoteInfo
	Err    string
	Loaded bool
}

type Model struct {
	Client        *httpapi.Client
	Status        httpapi.Status
	Devices       []httpapi.Device
	Jobs          []jobs.Job
	Managers      []trust.Manager
	Targets       []trust.Target
	Keys          []httpapi.KeyInfo
	Pending       []pairing.Request
	PendingCasts  []httpapi.PendingCast
	Registrations map[string]RegistrationState
	Selected      int
	Detail        bool
}

func NewModel(client *httpapi.Client) *Model {
	return &Model{
		Client:        client,
		Registrations: make(map[string]RegistrationState),
		Selected:      -1,
	}
}

func (m *Model) Registration(id string) RegistrationState {
	if m.Registrations == nil {
		return RegistrationState{}
	}
	return m.Registrations[id]
}

func (m *Model) SetRegistration(id string, record registration.Record, err error) {
	if m.Registrations == nil {
		m.Registrations = make(map[string]RegistrationState)
	}
	state := RegistrationState{Record: record, Loaded: true}
	if err != nil {
		state.Err = err.Error()
	}
	m.Registrations[id] = state
}

func (m *Model) SetTarget(id string, info httpapi.TargetInfo, err error) {
	if m.Registrations == nil {
		m.Registrations = make(map[string]RegistrationState)
	}
	state := RegistrationState{Record: info.Registration, Flake: info.Flake, Remote: info.Remote, Loaded: true}
	if err != nil {
		state.Err = err.Error()
	}
	m.Registrations[id] = state
}

func (m *Model) InvalidateRegistration(id string) {
	if m.Registrations != nil {
		delete(m.Registrations, id)
	}
}

type Snapshot struct {
	Status       httpapi.Status
	Devices      []httpapi.Device
	Jobs         []jobs.Job
	JobsOK       bool
	Managers     []trust.Manager
	Targets      []trust.Target
	Keys         []httpapi.KeyInfo
	Pending      []pairing.Request
	PendingCasts []httpapi.PendingCast
}

func LoadSnapshot(ctx context.Context, client *httpapi.Client) (Snapshot, error) {
	status, err := client.Status(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	devices, err := client.Devices(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	managers, err := client.Managers(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	targets, err := client.Targets(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	keys, err := client.Keys(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	pending, err := client.PairPending(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	jobList, jobsErr := client.Jobs(ctx)
	pendingCasts, _ := client.PendingCasts(ctx)
	return Snapshot{
		Status:       status,
		Devices:      devices,
		Jobs:         jobList,
		JobsOK:       jobsErr == nil,
		Managers:     managers,
		Targets:      targets,
		Keys:         keys,
		Pending:      pending,
		PendingCasts: pendingCasts,
	}, nil
}

func (m *Model) Load(ctx context.Context) error {
	snapshot, err := LoadSnapshot(ctx, m.Client)
	if err != nil {
		return err
	}
	m.Apply(snapshot)
	return nil
}

func (m *Model) Apply(snapshot Snapshot) {
	m.Status = snapshot.Status
	m.Devices = snapshot.Devices
	if snapshot.JobsOK {
		m.Jobs = snapshot.Jobs
	}
	m.Managers = snapshot.Managers
	m.Targets = snapshot.Targets
	m.Keys = snapshot.Keys
	m.Pending = snapshot.Pending
	m.PendingCasts = snapshot.PendingCasts
	if m.Selected >= len(m.Devices) {
		m.Selected = -1
		m.Detail = false
	}
}

func (m *Model) SelectedDevice() (httpapi.Device, bool) {
	if m.Selected < 0 || m.Selected >= len(m.Devices) {
		return httpapi.Device{}, false
	}
	return m.Devices[m.Selected], true
}

func (m *Model) Select(index int) {
	if index < 0 || index >= len(m.Devices) {
		m.Selected = -1
		m.Detail = false
		return
	}
	m.Selected = index
	m.Detail = true
}

func (m *Model) SelfDevice() (httpapi.Device, bool) {
	for _, device := range m.Devices {
		if device.Self {
			return device, true
		}
	}
	return httpapi.Device{}, false
}

func (m *Model) SelectedKey() (httpapi.KeyInfo, bool) {
	for _, key := range m.Keys {
		if key.Selected {
			return key, true
		}
	}
	return httpapi.KeyInfo{}, false
}

func (m *Model) ActiveJobs() (int, *jobs.Job) {
	active := 0
	var latest *jobs.Job
	for index := range m.Jobs {
		job := &m.Jobs[index]
		if jobTerminal(job.State) {
			continue
		}
		active++
		if latest == nil || job.Updated.After(latest.Updated) {
			latest = job
		}
	}
	return active, latest
}

// Signature changes only when something the dashboard renders changes. It is
// used to avoid rebuilding widgets, and losing text selection, on every poll.
func (m *Model) Signature() string {
	var builder strings.Builder
	for _, device := range m.Devices {
		fmt.Fprintf(&builder, "d:%s:%s:%s:%s:%s:%t:%t:%t:%t:%s:%t:%d:%t:%t:%d:%s:%t:%s:%s:%t;", device.ID, device.Hostname, device.Model, device.Address, device.Kind, device.Managed, device.Manager, device.Online, device.Registered, device.Job, device.WebGUI, device.WebGUIPort, device.Server, device.ServerWeb, device.ServerWebPort, device.AddressSource, device.ServerDiscovered, device.LocalAddress, device.VPNAddress, device.Fallback)
	}
	for _, job := range m.Jobs {
		fmt.Fprintf(&builder, "j:%s:%s:%s:%s:%d;", job.ID, job.Kind, job.State, job.Phase, job.Updated.UnixNano())
	}
	for _, manager := range m.Managers {
		fmt.Fprintf(&builder, "m:%s;", manager.Fingerprint)
	}
	for _, target := range m.Targets {
		fmt.Fprintf(&builder, "t:%s;", target.Fingerprint)
	}
	for _, key := range m.Keys {
		fmt.Fprintf(&builder, "k:%s:%t;", key.Fingerprint, key.Selected)
	}
	for _, request := range m.Pending {
		fmt.Fprintf(&builder, "p:%s;", request.ID)
	}
	for _, cast := range m.PendingCasts {
		fmt.Fprintf(&builder, "c:%s:%s:%s;", cast.ID, cast.PeerName, cast.SessionID)
	}
	record := m.Status.Registration
	fmt.Fprintf(&builder, "r:%s:%s:%s:%t:%s;", record.Repository, record.Branch, record.Host, record.UpdatesAllowed, record.InstallMode)
	fmt.Fprintf(&builder, "s:%s:%s:%s:%s:%d:%d:%d;", m.Status.Hostname, m.Status.Model, m.Status.SelectedKey, m.Status.Account, m.Status.Peers, m.Status.Managers, m.Status.Targets)
	return builder.String()
}

func (m *Model) actionAvailable(action string) bool {
	device, ok := m.SelectedDevice()
	switch action {
	case "deploy":
		return ok && (device.Managed || device.Self || device.Kind == "live")
	case "update", "unregister":
		return ok && device.Registered
	case "register":
		return ok
	case "pair":
		return ok && !device.Self
	case "ssh":
		return ok && (device.Managed || device.Self || device.Kind == "live")
	case "remotein", "cast":
		return ok && device.Remote && device.Managed && !device.Self
	case "redeploy":
		return ok && !device.Self && device.Managed
	case "push":
		if !ok {
			return false
		}
		return pushAvailable(device, m.Registration(device.ID))
	default:
		return true
	}
}

func pushAvailable(device httpapi.Device, state RegistrationState) bool {
	if !device.Self && !device.Managed {
		return false
	}
	return state.Loaded && state.Err == "" && state.Flake.CanPush && state.Flake.Unpushed > 0
}

func changedJobDevices(previous, current []jobs.Job, selfID string) []string {
	before := make(map[string]jobs.State, len(previous))
	for _, job := range previous {
		before[job.ID] = job.State
	}
	seen := make(map[string]bool)
	var result []string
	for _, job := range current {
		if state, ok := before[job.ID]; ok && state == job.State {
			continue
		}
		target := job.Target
		if job.Local && selfID != "" {
			target = selfID
		}
		if target == "" || seen[target] {
			continue
		}
		seen[target] = true
		result = append(result, target)
	}
	return result
}

func webGUIURL(device httpapi.Device) (string, bool) {
	if !device.WebGUI || device.Address == "" || device.WebGUIPort <= 0 {
		return "", false
	}
	return "http://" + net.JoinHostPort(device.Address, strconv.Itoa(device.WebGUIPort)), true
}

func serverWebURL(device httpapi.Device) (string, bool) {
	if !device.ServerWeb || device.Address == "" || device.ServerWebPort <= 0 {
		return "", false
	}
	return "http://" + net.JoinHostPort(device.Address, strconv.Itoa(device.ServerWebPort)), true
}

func isoOutputPath(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		value = "deploy-target-iso"
	}
	return pathutil.Expand(value)
}

func registrationDefaults(device httpapi.Device, status httpapi.Status) (string, string, string, string) {
	record := status.Registration
	repository := record.Repository
	branch := fallback(record.Branch, "main")
	host := fallback(device.Hostname, fallback(record.Host, "host"))
	account := fallback(record.Account, status.Account)
	if repository == "" && device.Self {
		for _, name := range []string{"OJUNY_FLAKE", "OJUNY_REPO_PATH"} {
			if value := strings.TrimSpace(os.Getenv(name)); value != "" {
				repository = "path:" + value
				break
			}
		}
	}
	return repository, branch, host, account
}

func deviceState(device httpapi.Device) string {
	switch {
	case device.Self:
		return "self"
	case device.Manager:
		return "manager"
	case device.Managed:
		return "managed"
	default:
		return "unmanaged"
	}
}

func deviceAddress(device httpapi.Device) string {
	if device.Address == "" {
		return "-"
	}
	return device.Address
}

func deviceOnline(device httpapi.Device) string {
	if device.Online {
		return "online"
	}
	return "offline"
}

func onlineClass(online bool) string {
	if online {
		return "nc-state-ok"
	}
	return "nc-muted"
}

func deviceKind(device httpapi.Device) string {
	if device.Kind == "" {
		return "unknown"
	}
	return device.Kind
}

func deviceShortID(device httpapi.Device) string {
	if device.ShortID != "" {
		return device.ShortID
	}
	return shortID(device.ID, 8)
}

func shortID(value string, length int) string {
	if length <= 0 || len(value) <= length {
		return value
	}
	return value[:length]
}

func fallback(value, fallbackValue string) string {
	if value == "" {
		return fallbackValue
	}
	return value
}

func formatTimestamp(value time.Time) string {
	if value.IsZero() {
		return "-"
	}
	return value.Local().Format("2006-01-02 15:04:05")
}

func jobTerminal(state jobs.State) bool {
	return jobs.Terminal(state)
}

func jobStateClass(state jobs.State) string {
	switch state {
	case jobs.StateSucceeded:
		return "nc-state-ok"
	case jobs.StateFailed, jobs.StateRolledBack, jobs.StateInterrupted:
		return "nc-state-error"
	case jobs.StateAwaitingConfirmation, jobs.StateConfirming:
		return "nc-state-warn"
	case jobs.StateBuilding:
		return "nc-state-warn"
	default:
		return "nc-muted"
	}
}

func registrationSummary(text string, value string) string {
	if value == "" {
		return fmt.Sprintf("%s: -", text)
	}
	return fmt.Sprintf("%s: %s", text, value)
}

func flakeStatusRows(state RegistrationState) [][2]string {
	status := state.Flake
	record := state.Record
	repository := status.RegisteredURL
	if repository == "" {
		repository = record.Repository
	}
	branch := status.RegisteredBranch
	if branch == "" {
		branch = record.Branch
	}
	registered := fallback(repository, "-")
	if repository != "" && branch != "" {
		registered = repository + " " + branch
	}
	upstream := fallback(status.UpstreamURL, "-")
	if status.UpstreamURL != "" && status.UpstreamBranch != "" {
		upstream = status.UpstreamURL + " " + status.UpstreamBranch
	}
	return [][2]string{
		{"Registered", registered},
		{"Local", fallback(status.LocalPath, "-")},
		{"Upstream", upstream},
		{"Compare", status.ComparisonText()},
	}
}
