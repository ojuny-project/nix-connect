package tui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/ojuny-project/nix-connect/internal/clipboard"
	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/jobs"
	"github.com/ojuny-project/nix-connect/internal/pairing"
	"github.com/ojuny-project/nix-connect/internal/pathutil"
	"github.com/ojuny-project/nix-connect/internal/remote"
	"github.com/ojuny-project/nix-connect/internal/trust"
)

var (
	titleStyle  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("12"))
	activeStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("10"))
	dimStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	errorStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("9"))
)

type model struct {
	client          *httpapi.Client
	devices         []httpapi.Device
	status          httpapi.Status
	err             error
	cursor          int
	detail          bool
	detailInfo      *httpapi.TargetInfo
	detailID        string
	pushDeviceID    string
	form            *form
	message         string
	trustView       bool
	keysView        bool
	managers        []trust.Manager
	targets         []trust.Target
	keys            []httpapi.KeyInfo
	pending         []pairing.Request
	trustCursor     int
	keyCursor       int
	marked          map[string]bool
	confirm         string
	pairTarget      string
	pair            *httpapi.PairResponse
	share           *httpapi.KeyShareStartResponse
	jobsView        bool
	jobList         []jobs.Job
	jobCursor       int
	width           int
	height          int
	remoteSession   *remote.Session
	remoteDevice    string
	remoteClipboard string
	pendingCasts    []httpapi.PendingCast
	castPrompt      *httpapi.PendingCast
}

type formChoice struct {
	value string
	label string
}

type form struct {
	kind        string
	deviceID    string
	labels      []string
	hints       []string
	values      []string
	choices     [][]formChoice
	edited      []bool
	index       int
	targetDisks []httpapi.Disk
	homeLUKS    map[string]bool
	hideHost    bool
}

type loadedMsg struct {
	devices  []httpapi.Device
	status   httpapi.Status
	jobs     []jobs.Job
	managers []trust.Manager
	targets  []trust.Target
	keys     []httpapi.KeyInfo
	pending  []pairing.Request
	err      error
}

type actionMsg struct {
	err     error
	message string
	share   *httpapi.KeyShareStartResponse
}

type trustMsg struct {
	managers []trust.Manager
	targets  []trust.Target
	pending  []pairing.Request
	err      error
}

type keysMsg struct {
	keys []httpapi.KeyInfo
	err  error
}

type jobsMsg struct {
	list []jobs.Job
	err  error
}

type targetMsg struct {
	deviceID string
	info     httpapi.TargetInfo
	err      error
}

type remoteMsg struct {
	device        string
	session       remote.Session
	lastClipboard string
	err           error
}

type registerInspectMsg struct {
	form  *form
	hosts []string
	err   error
}

type castPendingMsg struct {
	list []httpapi.PendingCast
	err  error
}

type castPollMsg struct{}

func castPollTick() tea.Cmd {
	return tea.Tick(2*time.Second, func(time.Time) tea.Msg { return castPollMsg{} })
}

func pollPendingCasts(client *httpapi.Client) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		list, err := client.PendingCasts(ctx)
		return castPendingMsg{list: list, err: err}
	}
}

func decideCast(client *httpapi.Client, id string, allow bool) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := client.CastDecision(ctx, httpapi.CastDecisionRequest{ID: id, Allow: allow}); err != nil {
			return actionMsg{err: err}
		}
		if allow {
			return actionMsg{message: "cast allowed"}
		}
		return actionMsg{message: "cast denied"}
	}
}

func inspectRegisterFlake(client *httpapi.Client, value *form) tea.Cmd {
	if client == nil || value == nil || strings.TrimSpace(value.values[0]) == "" {
		return nil
	}
	repository := strings.TrimSpace(value.values[0])
	branch := strings.TrimSpace(value.values[1])
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		info, err := client.InspectFlake(ctx, httpapi.FlakeInspectRequest{Repository: repository, Branch: branch})
		return registerInspectMsg{form: value, hosts: info.Hosts, err: err}
	}
}

func applyRegisterHosts(value *form, hosts []string) {
	if value == nil || value.kind != "register" {
		return
	}
	hostIndex := 2
	switch len(hosts) {
	case 0:
		value.hideHost = false
		value.choices[hostIndex] = nil
	case 1:
		value.values[hostIndex] = hosts[0]
		value.choices[hostIndex] = nil
		value.hideHost = true
	default:
		choices := make([]formChoice, 0, len(hosts))
		selected := ""
		for _, host := range hosts {
			choices = append(choices, formChoice{value: host, label: host})
			if host == value.values[hostIndex] {
				selected = host
			}
		}
		if selected == "" {
			selected = hosts[0]
		}
		value.choices[hostIndex] = choices
		value.values[hostIndex] = selected
		value.hideHost = false
	}
}

type remotePollTick struct {
	device string
}

func startRemoteIn(client *httpapi.Client, device string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		session, err := client.RemoteIn(ctx, device, remote.Request{})
		return remoteMsg{device: device, session: session, err: err}
	}
}

func startCast(client *httpapi.Client, device string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		session, err := client.Cast(ctx, device, remote.CastRequest{})
		return remoteMsg{device: device, session: session, err: err}
	}
}

func stopRemote(client *httpapi.Client, device string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := client.RemoteStop(ctx, device); err != nil {
			return remoteMsg{device: device, err: err}
		}
		return remoteMsg{device: device, session: remote.Session{State: remote.StateEnded}, err: nil}
	}
}

func pollRemote(client *httpapi.Client, device, lastClipboard string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		session, err := client.RemoteStatus(ctx, device)
		if err != nil {
			return remoteMsg{device: device, lastClipboard: lastClipboard, err: err}
		}
		updated := lastClipboard
		if session.Active() && session.State == remote.StateConnected && session.Role == remote.RoleClient {
			if remoteClip, err := client.LocalClipboardGet(ctx); err == nil && remoteClip.Text != "" && remoteClip.Text != updated {
				if clipboard.Write(remoteClip.Text) == nil {
					updated = remoteClip.Text
				}
			}
			if localClip, err := clipboard.Read(); err == nil && localClip != "" && localClip != updated {
				if err := client.LocalClipboardSet(ctx, remote.Clipboard{Text: localClip}); err == nil {
					updated = localClip
				}
			}
		}
		return remoteMsg{device: device, session: session, lastClipboard: updated, err: nil}
	}
}

func Run(client *httpapi.Client) error {
	program := tea.NewProgram(model{client: client, marked: make(map[string]bool)}, tea.WithAltScreen())
	_, err := program.Run()
	return err
}

func (m model) Init() tea.Cmd {
	return tea.Batch(load(m.client), castPollTick())
}

func load(client *httpapi.Client) tea.Cmd {
	return func() tea.Msg {
		return loadNow(client, 5*time.Second)
	}
}

func refresh(client *httpapi.Client) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		_, err := client.ScanDiscovery(ctx)
		cancel()
		if err != nil {
			return loadedMsg{err: err}
		}
		return loadNow(client, 5*time.Second)
	}
}

func loadNow(client *httpapi.Client, timeout time.Duration) tea.Msg {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	devices, err := client.Devices(ctx)
	if err != nil {
		return loadedMsg{err: err}
	}
	status, err := client.Status(ctx)
	if err != nil {
		return loadedMsg{err: err}
	}
	jobList, err := client.Jobs(ctx)
	if err != nil {
		return loadedMsg{err: err}
	}
	managers, err := client.Managers(ctx)
	if err != nil {
		return loadedMsg{err: err}
	}
	targets, err := client.Targets(ctx)
	if err != nil {
		return loadedMsg{err: err}
	}
	keys, err := client.Keys(ctx)
	if err != nil {
		return loadedMsg{err: err}
	}
	pending, err := client.PairPending(ctx)
	if err != nil {
		return loadedMsg{err: err}
	}
	return loadedMsg{
		devices:  devices,
		status:   status,
		jobs:     jobList,
		managers: managers,
		targets:  targets,
		keys:     keys,
		pending:  pending,
	}
}

func loadTrust(client *httpapi.Client) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		managers, err := client.Managers(ctx)
		if err != nil {
			return trustMsg{err: err}
		}
		targets, err := client.Targets(ctx)
		if err != nil {
			return trustMsg{err: err}
		}
		pending, err := client.PairPending(ctx)
		return trustMsg{managers: managers, targets: targets, pending: pending, err: err}
	}
}

func loadKeys(client *httpapi.Client) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		keys, err := client.Keys(ctx)
		return keysMsg{keys: keys, err: err}
	}
}

func removeManager(client *httpapi.Client, fingerprint string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := client.RemoveManager(ctx, fingerprint); err != nil {
			return trustMsg{err: err}
		}
		return loadTrustNow(client)
	}
}

func removeTarget(client *httpapi.Client, fingerprint string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := client.RemoveTarget(ctx, fingerprint); err != nil {
			return trustMsg{err: err}
		}
		return loadTrustNow(client)
	}
}

func loadTrustNow(client *httpapi.Client) trustMsg {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	managers, err := client.Managers(ctx)
	if err != nil {
		return trustMsg{err: err}
	}
	targets, err := client.Targets(ctx)
	if err != nil {
		return trustMsg{err: err}
	}
	pending, err := client.PairPending(ctx)
	return trustMsg{managers: managers, targets: targets, pending: pending, err: err}
}

func confirmPair(client *httpapi.Client, request pairing.Request) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := client.PairConfirm(ctx, httpapi.PairConfirmRequest{ID: request.ID, Code: request.Code}); err != nil {
			return trustMsg{err: err}
		}
		return loadTrustNow(client)
	}
}

func selectKey(client *httpapi.Client, fingerprint string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := client.SelectKey(ctx, fingerprint); err != nil {
			return actionMsg{err: err}
		}
		return actionMsg{message: "selected key " + fingerprint}
	}
}

func loadJobs(client *httpapi.Client) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		list, err := client.Jobs(ctx)
		return jobsMsg{list: list, err: err}
	}
}

func loadTarget(client *httpapi.Client, id string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		info, err := client.Target(ctx, id)
		return targetMsg{deviceID: id, info: info, err: err}
	}
}

func confirmJob(client *httpapi.Client, id string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := client.Confirm(ctx, id); err != nil {
			return jobsMsg{err: err}
		}
		list, err := client.Jobs(ctx)
		return jobsMsg{list: list, err: err}
	}
}

func cancelJob(client *httpapi.Client, id string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := client.Cancel(ctx, id); err != nil {
			return jobsMsg{err: err}
		}
		list, err := client.Jobs(ctx)
		return jobsMsg{list: list, err: err}
	}
}

func resetRegistration(client *httpapi.Client) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := client.ResetRegistration(ctx); err != nil {
			return actionMsg{err: err}
		}
		return actionMsg{message: "registration reset to no-commit"}
	}
}

func rotateKey(client *httpapi.Client) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		fingerprint, err := client.RotateKey(ctx)
		if err != nil {
			return actionMsg{err: err}
		}
		return actionMsg{message: "created and selected " + fingerprint + "; old keys are kept, run key redeploy to install it"}
	}
}

func panicKeys(client *httpapi.Client) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := client.Panic(ctx); err != nil {
			return actionMsg{err: err}
		}
		return actionMsg{message: "every manager key was removed; only this device's own keys remain"}
	}
}

func shareStart(client *httpapi.Client) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		response, err := client.ShareStart(ctx)
		if err != nil {
			return actionMsg{err: err}
		}
		return actionMsg{
			message: fmt.Sprintf("key share started; secret %s, code %s", response.Secret, response.Code),
			share:   &response,
		}
	}
}

func redeployKeys(client *httpapi.Client, ids []string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		failures := []string{}
		for _, id := range ids {
			if err := client.RedeployKeys(ctx, id, httpapi.RedeployRequest{}); err != nil {
				failures = append(failures, id+": "+err.Error())
				continue
			}
		}
		if len(failures) > 0 {
			return actionMsg{err: fmt.Errorf("re-deploy failed for %s", strings.Join(failures, "; "))}
		}
		return actionMsg{message: fmt.Sprintf("selected key installed on %d devices", len(ids))}
	}
}

const (
	deployRepository       = 0
	deployBranch           = 1
	deployHost             = 2
	deployHostname         = 3
	deployDisk             = 4
	deployAccount          = 5
	deployPassword         = 6
	deployFirmware         = 7
	deployHomeMode         = 8
	deployHomeDisk         = 9
	deployHomePartition    = 10
	deployHomeFileSystem   = 11
	deployHomeEncrypt      = 12
	deployHomePassphrase   = 13
	deployTargetRepository = 14
	deployTargetBranch     = 15
	deployClonePath        = 16
)

func newForm(kind string) *form {
	labels := map[string][]string{
		"deploy":     {"flake URL", "branch", "configuration", "hostname", "disk", "account", "sudo password", "firmware", "home mode", "home disk", "home partition", "home filesystem", "home encrypt", "home passphrase", "target origin repository", "target origin branch", "clone path"},
		"update":     {"sudo password"},
		"register":   {"flake URL", "branch", "hostname", "account", "sudo password"},
		"unregister": {"sudo password"},
		"publish":    {"new remote", "branch", "sudo password"},
		"push":       {"sudo password"},
		"iso":        {"template source", "output link"},
		"receive":    {"sharing device", "share secret"},
	}[kind]
	value := &form{
		kind:    kind,
		labels:  labels,
		hints:   make([]string, len(labels)),
		values:  make([]string, len(labels)),
		choices: make([][]formChoice, len(labels)),
		edited:  make([]bool, len(labels)),
	}
	if kind == "iso" {
		value.values[1] = "deploy-target-iso"
		value.hints[0] = "git flake URL of the deploy target ISO template; stored on this device"
		value.hints[1] = "Nix out-link path; ~ expands to your home directory"
	}
	if kind == "deploy" || kind == "register" {
		value.values[1] = "main"
		value.values[2] = "host"
	}
	if kind == "receive" {
		value.hints[0] = "hostname or address of the device that shares the key"
		value.hints[1] = "one-time secret shown on that device"
	}
	if kind == "register" {
		value.hideHost = false
	}
	return value
}

func newDeployForm(device httpapi.Device, status httpapi.Status) *form {
	value := newForm("deploy")
	value.deviceID = device.ID
	if status.Registration.Repository != "" {
		value.values[deployRepository] = status.Registration.Repository
	}
	if status.Registration.Branch != "" {
		value.values[deployBranch] = status.Registration.Branch
	}
	if device.Hostname != "" {
		value.values[deployHost] = device.Hostname
	}
	if status.Registration.Account != "" {
		value.values[deployAccount] = status.Registration.Account
	} else if device.Kind == "live" {
		value.values[deployAccount] = "nixos"
	}
	value.values[deployFirmware] = "efi"
	value.choices[deployFirmware] = []formChoice{
		{value: "efi", label: "efi (UEFI)"},
		{value: "bios", label: "bios (legacy)"},
	}
	value.values[deployHomeMode] = "none"
	value.choices[deployHomeMode] = []formChoice{
		{value: "none", label: "none"},
		{value: "reformat", label: "reformat"},
		{value: "existing", label: "existing"},
	}
	value.values[deployHomeFileSystem] = "ext4"
	value.choices[deployHomeFileSystem] = []formChoice{
		{value: "ext4", label: "ext4"},
		{value: "btrfs", label: "btrfs"},
		{value: "xfs", label: "xfs"},
		{value: "f2fs", label: "f2fs"},
	}
	value.values[deployHomeEncrypt] = "no"
	value.choices[deployHomeEncrypt] = []formChoice{
		{value: "no", label: "no"},
		{value: "yes", label: "yes"},
	}
	value.homeLUKS = make(map[string]bool)
	value.hints[deployRepository] = "git URL of the flake to deploy"
	value.hints[deployBranch] = "branch to build"
	value.hints[deployHost] = "nixosConfigurations.<configuration> in the flake"
	value.hints[deployHostname] = "sets the hostname of the installed system; empty uses the configuration hostname for Ojuny or keeps the flake hostname"
	value.hints[deployDisk] = "left/right select; type a device path to override the filters"
	value.hints[deployAccount] = "account to create on the target"
	value.hints[deployPassword] = "sudo password for the target account"
	value.hints[deployFirmware] = "left/right select; EFI is the usual choice"
	value.hints[deployHomeMode] = "left/right select; use a second drive for /home or keep it on the root disk"
	value.hints[deployHomeDisk] = "whole disk for reformat; the target disk, live medium and removable devices are excluded"
	value.hints[deployHomePartition] = "existing partition for /home; LUKS and supported filesystems are offered"
	value.hints[deployHomeFileSystem] = "filesystem for a reformatted /home"
	value.hints[deployHomeEncrypt] = "left/right select; LUKS2 applies to reformat, existing LUKS partitions are detected automatically"
	value.hints[deployHomePassphrase] = "required for an encrypted reformat or an existing LUKS partition; initrd prompts at boot"
	value.values[deployClonePath] = "repos/nix-flake"
	value.hints[deployTargetRepository] = "optional origin URL for the installed clone; empty keeps the flake URL"
	value.hints[deployTargetBranch] = "optional branch for the origin; empty copies the flake branch"
	value.hints[deployClonePath] = "path inside the target home, relative to /home/<user>"
	return value
}

func newRegisterForm(device httpapi.Device, status httpapi.Status) *form {
	value := newForm("register")
	value.deviceID = device.ID
	if status.Registration.Repository != "" {
		value.values[0] = status.Registration.Repository
	}
	if status.Registration.Branch != "" {
		value.values[1] = status.Registration.Branch
	}
	if device.Hostname != "" {
		value.values[2] = device.Hostname
	}
	if status.Registration.Account != "" {
		value.values[3] = status.Registration.Account
	} else if status.Account != "" {
		value.values[3] = status.Account
	}
	value.hints = []string{
		"git URL of the flake to register",
		"branch to build",
		"nixosConfigurations.<hostname> in the flake",
		"account that owns the flake on the target",
		"sudo password for the target account",
	}
	return value
}

func (f *form) displayValue(index int) string {
	value := f.values[index]
	label := strings.ToLower(f.labels[index])
	if strings.Contains(label, "password") || strings.Contains(label, "secret") || strings.Contains(label, "passphrase") {
		if value == "" {
			return ""
		}
		return strings.Repeat("*", len([]rune(value)))
	}
	for _, choice := range f.choices[index] {
		if choice.value == value {
			return choice.label
		}
	}
	return value
}

func (f *form) cycle(delta int) {
	choices := f.choices[f.index]
	if len(choices) == 0 {
		return
	}
	current := -1
	for index, choice := range choices {
		if choice.value == f.values[f.index] {
			current = index
			break
		}
	}
	if current < 0 {
		current = 0
	} else {
		current = (current + delta + len(choices)) % len(choices)
	}
	f.values[f.index] = choices[current].value
	f.edited[f.index] = true
	if f.index == deployDisk {
		f.refreshHomeChoices()
	}
}

func (f *form) visible(index int) bool {
	if f.kind == "register" && index == 2 && f.hideHost {
		return false
	}
	if f.kind != "deploy" {
		return true
	}
	switch index {
	case deployHomeDisk, deployHomeFileSystem, deployHomeEncrypt:
		return f.values[deployHomeMode] == "reformat"
	case deployHomePartition:
		return f.values[deployHomeMode] == "existing"
	case deployHomePassphrase:
		switch f.values[deployHomeMode] {
		case "reformat":
			return f.values[deployHomeEncrypt] == "yes"
		case "existing":
			return f.homeLUKS[f.values[deployHomePartition]]
		default:
			return false
		}
	}
	return true
}

func (f *form) nextVisible(index int) int {
	for candidate := index + 1; candidate < len(f.values); candidate++ {
		if f.visible(candidate) {
			return candidate
		}
	}
	return index
}

func (f *form) previousVisible(index int) int {
	for candidate := index - 1; candidate >= 0; candidate-- {
		if f.visible(candidate) {
			return candidate
		}
	}
	return index
}

func (f *form) lastVisible() int {
	for candidate := len(f.values) - 1; candidate >= 0; candidate-- {
		if f.visible(candidate) {
			return candidate
		}
	}
	return 0
}

func (f *form) refreshHomeChoices() {
	if f.kind != "deploy" {
		return
	}
	rootDisk := f.values[deployDisk]
	homeDiskChoices := make([]formChoice, 0)
	for _, disk := range homeDisks(f.targetDisks, rootDisk) {
		homeDiskChoices = append(homeDiskChoices, formChoice{value: disk.Path, label: diskLabel(disk)})
	}
	f.choices[deployHomeDisk] = homeDiskChoices
	if !containsFormChoice(homeDiskChoices, f.values[deployHomeDisk]) {
		if len(homeDiskChoices) > 0 {
			f.values[deployHomeDisk] = homeDiskChoices[0].value
		} else {
			f.values[deployHomeDisk] = ""
		}
	}
	homePartitionChoices := make([]formChoice, 0)
	f.homeLUKS = make(map[string]bool)
	for _, partition := range homePartitions(f.targetDisks, rootDisk) {
		homePartitionChoices = append(homePartitionChoices, formChoice{value: partition.Path, label: partitionLabel(partition)})
		if isLUKS(partition.FileSystem) {
			f.homeLUKS[partition.Path] = true
		}
	}
	f.choices[deployHomePartition] = homePartitionChoices
	if !containsFormChoice(homePartitionChoices, f.values[deployHomePartition]) {
		if len(homePartitionChoices) > 0 {
			f.values[deployHomePartition] = homePartitionChoices[0].value
		} else {
			f.values[deployHomePartition] = ""
		}
	}
	if f.index >= 0 && f.index < len(f.values) && !f.visible(f.index) {
		if previous := f.previousVisible(f.index); previous != f.index {
			f.index = previous
		} else {
			f.index = f.nextVisible(f.index)
		}
	}
}

func containsFormChoice(choices []formChoice, value string) bool {
	if value == "" {
		return false
	}
	for _, choice := range choices {
		if choice.value == value {
			return true
		}
	}
	return false
}

func (f *form) homeSummary() string {
	switch f.values[deployHomeMode] {
	case "reformat":
		summary := "reformat " + f.values[deployHomeDisk] + " (" + f.values[deployHomeFileSystem] + ")"
		if f.values[deployHomeEncrypt] == "yes" {
			summary += " LUKS"
		}
		return summary
	case "existing":
		summary := "existing " + f.values[deployHomePartition]
		if f.homeLUKS[f.values[deployHomePartition]] {
			summary += " (LUKS)"
		}
		return summary
	default:
		return "none"
	}
}

func (f *form) validateDeployHome() error {
	switch f.values[deployHomeMode] {
	case "reformat":
		if f.values[deployHomeDisk] == "" {
			return fmt.Errorf("select a home disk")
		}
		if f.values[deployHomeEncrypt] == "yes" && f.values[deployHomePassphrase] == "" {
			return fmt.Errorf("a home encryption passphrase is required")
		}
	case "existing":
		if f.values[deployHomePartition] == "" {
			return fmt.Errorf("select a home partition")
		}
		if f.homeLUKS[f.values[deployHomePartition]] && f.values[deployHomePassphrase] == "" {
			return fmt.Errorf("a passphrase is required for the LUKS home partition")
		}
	}
	return nil
}

func (f *form) applyTarget(info httpapi.TargetInfo) {
	if f.kind != "deploy" {
		return
	}
	registration := info.Registration
	if !f.edited[deployRepository] && registration.Repository != "" {
		f.values[deployRepository] = registration.Repository
	}
	if !f.edited[deployBranch] && registration.Branch != "" {
		f.values[deployBranch] = registration.Branch
	}
	if !f.edited[deployHost] && registration.Host != "" {
		f.values[deployHost] = registration.Host
	}
	if !f.edited[deployAccount] && registration.Account != "" {
		f.values[deployAccount] = registration.Account
	}
	if !f.edited[deployFirmware] {
		if info.Firmware == "bios" {
			f.values[deployFirmware] = "bios"
		} else {
			f.values[deployFirmware] = "efi"
		}
	}
	f.targetDisks = info.Disks
	eligible := eligibleDisks(info.Disks)
	choices := make([]formChoice, 0, len(eligible))
	for _, disk := range eligible {
		choices = append(choices, formChoice{value: disk.Path, label: diskLabel(disk)})
	}
	f.choices[deployDisk] = choices
	if len(choices) == 0 {
		f.hints[deployDisk] = "no eligible disks found; type a device path"
	} else {
		f.hints[deployDisk] = "left/right select; type a device path to override the filters"
	}
	if !f.edited[deployDisk] && len(choices) > 0 {
		f.values[deployDisk] = choices[0].value
	}
	f.refreshHomeChoices()
}

func (m model) selected() (httpapi.Device, bool) {
	if len(m.devices) == 0 || m.cursor < 0 || m.cursor >= len(m.devices) {
		return httpapi.Device{}, false
	}
	return m.devices[m.cursor], true
}

func (m model) reloadDetail() (model, tea.Cmd) {
	m.detailInfo = nil
	m.detailID = ""
	if !m.detail || m.client == nil {
		return m, nil
	}
	device, ok := m.selected()
	if !ok || (!device.Managed && !device.Self) {
		return m, nil
	}
	m.detailID = device.ID
	return m, loadTarget(m.client, device.ID)
}

// selectedTargets returns the marked devices in list order, or the cursor device.
func (m model) selectedTargets() []httpapi.Device {
	if len(m.marked) > 0 {
		result := make([]httpapi.Device, 0, len(m.marked))
		for _, device := range m.devices {
			if m.marked[device.ID] {
				result = append(result, device)
			}
		}
		return result
	}
	if device, ok := m.selected(); ok {
		return []httpapi.Device{device}
	}
	return nil
}

func (m model) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	switch message := message.(type) {
	case tea.KeyMsg:
		if m.jobsView {
			return m.updateJobs(message)
		}
		if m.trustView {
			return m.updateTrust(message)
		}
		if m.keysView {
			return m.updateKeys(message)
		}
		if m.form != nil {
			return m.updateForm(message)
		}
		return m.updateList(message)
	case loadedMsg:
		m.devices = message.devices
		m.status = message.status
		m.jobList = message.jobs
		m.managers = message.managers
		m.targets = message.targets
		m.keys = message.keys
		m.pending = message.pending
		m.err = message.err
		if m.cursor >= len(m.devices) && len(m.devices) > 0 {
			m.cursor = len(m.devices) - 1
		}
		if m.jobCursor >= len(m.jobList) && len(m.jobList) > 0 {
			m.jobCursor = len(m.jobList) - 1
		}
		if m.trustCursor >= len(m.pending)+len(m.managers)+len(m.targets) && len(m.pending)+len(m.managers)+len(m.targets) > 0 {
			m.trustCursor = len(m.pending) + len(m.managers) + len(m.targets) - 1
		}
		if m.keyCursor >= len(m.keys) && len(m.keys) > 0 {
			m.keyCursor = len(m.keys) - 1
		}
		if m.detail && m.client != nil {
			if device, ok := m.selected(); ok && (device.Managed || device.Self) {
				m.detailID = device.ID
				m.detailInfo = nil
				return m, loadTarget(m.client, device.ID)
			}
		}
	case tea.WindowSizeMsg:
		m.width = message.Width
		m.height = message.Height
	case trustMsg:
		m.managers = message.managers
		m.targets = message.targets
		m.pending = message.pending
		m.err = message.err
		total := len(m.pending) + len(m.managers) + len(m.targets)
		if m.trustCursor >= total && total > 0 {
			m.trustCursor = total - 1
		}
	case keysMsg:
		m.keys = message.keys
		m.err = message.err
		if m.keyCursor >= len(m.keys) && len(m.keys) > 0 {
			m.keyCursor = len(m.keys) - 1
		}
	case jobsMsg:
		m.jobList = message.list
		m.err = message.err
		if m.jobCursor >= len(m.jobList) && len(m.jobList) > 0 {
			m.jobCursor = len(m.jobList) - 1
		}
	case targetMsg:
		m.err = message.err
		m.message = ""
		if m.pushDeviceID != "" && m.pushDeviceID == message.deviceID {
			id := m.pushDeviceID
			m.pushDeviceID = ""
			if message.err == nil {
				if !message.info.Flake.CanPush {
					m.err = nil
					m.message = "selected device has no local upstream"
				} else if message.info.Flake.Unpushed <= 0 {
					m.err = nil
					m.message = "selected device has no local commits to push"
				} else {
					m.err = nil
					m.message = ""
					form := newForm("push")
					form.deviceID = id
					m.form = form
				}
			}
		}
		if message.err == nil {
			if m.form != nil && m.form.deviceID == message.deviceID && m.form.kind == "deploy" {
				m.form.applyTarget(message.info)
			}
			if m.detail && m.detailID == message.deviceID {
				info := message.info
				m.detailInfo = &info
			}
		}
	case castPollMsg:
		if m.client != nil {
			return m, tea.Batch(pollPendingCasts(m.client), castPollTick())
		}
	case castPendingMsg:
		if message.err != nil {
			return m, nil
		}
		m.pendingCasts = message.list
		if len(message.list) == 0 {
			m.castPrompt = nil
		} else if m.castPrompt == nil || m.castPrompt.ID != message.list[0].ID {
			copyPending := message.list[0]
			m.castPrompt = &copyPending
		}
	case registerInspectMsg:
		if m.form != nil && m.form == message.form {
			if message.err != nil {
				m.err = message.err
			} else {
				m.err = nil
				applyRegisterHosts(m.form, message.hosts)
				if m.form.index >= len(m.form.values) || !m.form.visible(m.form.index) {
					m.form.index = m.form.previousVisible(m.form.index)
				}
			}
		}
	case remoteMsg:
		m.remoteDevice = message.device
		m.remoteClipboard = message.lastClipboard
		if message.err != nil {
			m.err = message.err
			return m, nil
		}
		m.err = nil
		session := message.session
		m.remoteSession = &session
		if session.Active() && m.client != nil {
			return m, tea.Batch(
				pollRemote(m.client, message.device, message.lastClipboard),
				tea.Tick(time.Second, func(time.Time) tea.Msg { return remotePollTick{device: message.device} }),
			)
		}
	case remotePollTick:
		if m.client != nil && m.remoteDevice == message.device && m.remoteSession != nil && m.remoteSession.Active() {
			return m, tea.Batch(
				pollRemote(m.client, message.device, m.remoteClipboard),
				tea.Tick(time.Second, func(time.Time) tea.Msg { return remotePollTick{device: message.device} }),
			)
		}
	case actionMsg:
		if message.err != nil {
			m.err = message.err
		} else {
			m.err = nil
		}
		if message.share != nil {
			m.share = message.share
			m.keysView = true
			m.trustView = false
			m.jobsView = false
		}
		if message.message != "" {
			m.message = message.message
		}
		if m.detail {
			device, ok := m.selected()
			m.detailInfo = nil
			m.detailID = ""
			if ok && (device.Managed || device.Self) && m.client != nil {
				m.detailID = device.ID
				return m, tea.Batch(load(m.client), loadTarget(m.client, device.ID))
			}
		}
		return m, load(m.client)
	}
	return m, nil
}

func (m model) updateList(message tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := message.String()
	if m.castPrompt != nil {
		switch key {
		case "ctrl+c":
			return m, tea.Quit
		case "y", "enter":
			id := m.castPrompt.ID
			m.castPrompt = nil
			return m, decideCast(m.client, id, true)
		case "n", "esc":
			id := m.castPrompt.ID
			m.castPrompt = nil
			return m, decideCast(m.client, id, false)
		default:
			return m, nil
		}
	}
	switch key {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "r":
		m.confirm = ""
		return m, refresh(m.client)
	case "t":
		m.trustView = true
		m.confirm = ""
		m.message = ""
		return m, loadTrust(m.client)
	case "L":
		m.keysView = true
		m.confirm = ""
		m.message = ""
		return m, loadKeys(m.client)
	case "J":
		m.jobsView = true
		m.confirm = ""
		m.message = ""
		return m, loadJobs(m.client)
	case " ":
		m.confirm = ""
		if device, ok := m.selected(); ok && !device.Self {
			if m.marked == nil {
				m.marked = make(map[string]bool)
			}
			if m.marked[device.ID] {
				delete(m.marked, device.ID)
			} else {
				m.marked[device.ID] = true
			}
			if m.cursor < len(m.devices)-1 {
				m.cursor++
			}
		}
	case "e":
		m.confirm = ""
		devices := m.selectedTargets()
		if len(devices) == 0 {
			return m, nil
		}
		ids := make([]string, 0, len(devices))
		for _, device := range devices {
			ids = append(ids, device.ID)
		}
		m.marked = make(map[string]bool)
		return m, redeployKeys(m.client, ids)
	case "!":
		if m.confirm != "panic" {
			m.confirm = "panic"
			m.message = "press ! again to revoke all management privileges from this device; this cannot be undone remotely"
			return m, nil
		}
		m.confirm = ""
		return m, panicKeys(m.client)
	case "R":
		if m.confirm != "reset" {
			m.confirm = "reset"
			m.message = "press R again to reset the registration to no-commit"
			return m, nil
		}
		m.confirm = ""
		return m, resetRegistration(m.client)
	case "K":
		if m.confirm != "rotate" {
			m.confirm = "rotate"
			m.message = "press K again to create and select a new management key; old keys are kept"
			return m, nil
		}
		m.confirm = ""
		return m, rotateKey(m.client)
	case "S":
		m.confirm = ""
		return m, shareStart(m.client)
	case "V":
		m.confirm = ""
		m.form = newForm("receive")
	case "up", "k":
		m.confirm = ""
		if m.cursor > 0 {
			m.cursor--
		}
		return m.reloadDetail()
	case "down", "j":
		m.confirm = ""
		if m.cursor < len(m.devices)-1 {
			m.cursor++
		}
		return m.reloadDetail()
	case "enter", "i":
		m.confirm = ""
		m.detail = !m.detail
		return m.reloadDetail()
	case "d":
		m.confirm = ""
		device, ok := m.selected()
		if !ok {
			return m, nil
		}
		m.form = newDeployForm(device, m.status)
		m.message = "reading block devices from " + fallback(device.Hostname, device.ID) + "..."
		return m, loadTarget(m.client, device.ID)
	case "u":
		m.confirm = ""
		m.form = newForm("update")
	case "n":
		m.confirm = ""
		device, ok := m.selected()
		if !ok {
			return m, nil
		}
		m.form = newRegisterForm(device, m.status)
		return m, inspectRegisterFlake(m.client, m.form)
	case "x":
		m.confirm = ""
		m.form = newForm("unregister")
	case "p":
		m.confirm = ""
		m.form = newForm("publish")
	case "U":
		m.confirm = ""
		device, ok := m.selected()
		if !ok || m.client == nil {
			return m, nil
		}
		m.pushDeviceID = device.ID
		m.message = "checking local upstream on " + fallback(device.Hostname, device.ID) + "..."
		return m, loadTarget(m.client, device.ID)
	case "I":
		m.confirm = ""
		m.form = newForm("iso")
		if m.client != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			source, err := m.client.ISOSource(ctx)
			cancel()
			if err == nil {
				m.form.values[0] = source
			}
		}
	case "P":
		m.confirm = ""
		device, ok := m.selected()
		if !ok {
			return m, nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if m.pair != nil && m.pairTarget == device.ID {
			if err := m.client.PairConfirm(ctx, httpapi.PairConfirmRequest{ID: m.pair.ID, Code: m.pair.Code}); err != nil {
				m.err = err
				return m, nil
			}
			m.err = nil
			m.message = "pairing confirmed for " + device.Hostname
			m.pair = nil
			m.pairTarget = ""
			return m, load(m.client)
		}
		response, err := m.client.PairStart(ctx, httpapi.PairRequest{PeerID: device.ID})
		if err != nil {
			m.err = err
			return m, nil
		}
		m.err = nil
		if response.Paired {
			m.pair = nil
			m.pairTarget = ""
			m.message = "managed " + fallback(device.Hostname, device.ID) + "; the target already accepted this management key"
			return m, load(m.client)
		}
		m.pair = &response
		m.pairTarget = device.ID
		m.message = fmt.Sprintf(
			"pairing code %s for %s\nThis device becomes the manager. On the target, open the trust view (t) and press c, then press P here again.",
			response.Code,
			fallback(device.Hostname, device.ID),
		)
	case "o":
		m.confirm = ""
		device, ok := m.selected()
		if !ok || m.client == nil {
			return m, nil
		}
		if !device.Remote || device.Self {
			m.err = fmt.Errorf("remote in requires a managed device with remote sessions enabled")
			return m, nil
		}
		m.message = "starting remote in to " + fallback(device.Hostname, device.ID)
		return m, startRemoteIn(m.client, device.ID)
	case "c":
		m.confirm = ""
		device, ok := m.selected()
		if !ok || m.client == nil {
			return m, nil
		}
		if !device.Remote || device.Self {
			m.err = fmt.Errorf("cast requires a managed receiver with remote sessions enabled")
			return m, nil
		}
		m.message = "starting cast to " + fallback(device.Hostname, device.ID)
		return m, startCast(m.client, device.ID)
	case "C":
		m.confirm = ""
		if m.client == nil || m.remoteDevice == "" {
			return m, nil
		}
		m.message = "stopping remote session"
		return m, stopRemote(m.client, m.remoteDevice)
	case "s":
		m.confirm = ""
		device, ok := m.selected()
		if !ok {
			return m, nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		info, err := m.client.SSH(ctx, device.ID)
		if err != nil {
			m.err = err
			return m, nil
		}
		command := exec.Command("ssh",
			"-o", "StrictHostKeyChecking=no",
			"-o", "UserKnownHostsFile=/dev/null",
			"-o", "LogLevel=ERROR",
			"-p", strconv.Itoa(info.Port),
			info.User+"@"+info.Host,
		)
		command.Env = append(os.Environ(), "SSH_AUTH_SOCK="+info.AgentSocket)
		return m, tea.ExecProcess(command, func(err error) tea.Msg {
			if err != nil {
				return actionMsg{err: err}
			}
			return actionMsg{message: "returned from ssh"}
		})
	}
	return m, nil
}

func (m model) updateTrust(message tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch message.String() {
	case "ctrl+c":
		return m, tea.Quit
	case "esc", "t":
		m.trustView = false
		m.confirm = ""
		return m, nil
	case "r":
		m.confirm = ""
		return m, loadTrust(m.client)
	case "up", "k":
		m.confirm = ""
		if m.trustCursor > 0 {
			m.trustCursor--
		}
	case "down", "j":
		m.confirm = ""
		if m.trustCursor < len(m.pending)+len(m.managers)+len(m.targets)-1 {
			m.trustCursor++
		}
	case "c":
		if len(m.pending) == 0 || m.trustCursor < 0 || m.trustCursor >= len(m.pending) {
			return m, nil
		}
		m.confirm = ""
		return m, confirmPair(m.client, m.pending[m.trustCursor])
	case "x", "delete":
		index := m.trustCursor - len(m.pending)
		if index < 0 {
			return m, nil
		}
		if index < len(m.managers) {
			fingerprint := m.managers[index].Fingerprint
			if m.confirm != "manager:"+fingerprint {
				m.confirm = "manager:" + fingerprint
				m.message = "press x again to remove the manager key " + fingerprint
				return m, nil
			}
			m.confirm = ""
			return m, removeManager(m.client, fingerprint)
		}
		index -= len(m.managers)
		if index >= len(m.targets) {
			return m, nil
		}
		fingerprint := m.targets[index].Fingerprint
		if m.confirm != "target:"+fingerprint {
			m.confirm = "target:" + fingerprint
			m.message = "press x again to forget the target " + fingerprint
			return m, nil
		}
		m.confirm = ""
		return m, removeTarget(m.client, fingerprint)
	}
	return m, nil
}

func (m model) updateKeys(message tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch message.String() {
	case "ctrl+c":
		return m, tea.Quit
	case "esc", "L":
		m.keysView = false
		m.confirm = ""
		return m, nil
	case "r":
		m.confirm = ""
		return m, loadKeys(m.client)
	case "up", "k":
		m.confirm = ""
		if m.keyCursor > 0 {
			m.keyCursor--
		}
	case "down", "j":
		m.confirm = ""
		if m.keyCursor < len(m.keys)-1 {
			m.keyCursor++
		}
	case "enter", "s":
		if len(m.keys) == 0 || m.keyCursor < 0 || m.keyCursor >= len(m.keys) {
			return m, nil
		}
		return m, selectKey(m.client, m.keys[m.keyCursor].Fingerprint)
	case "K":
		if m.confirm != "rotate" {
			m.confirm = "rotate"
			m.message = "press K again to create and select a new management key; old keys are kept"
			return m, nil
		}
		m.confirm = ""
		return m, rotateKey(m.client)
	case "S":
		m.confirm = ""
		return m, shareStart(m.client)
	case "V":
		m.confirm = ""
		m.form = newForm("receive")
	}
	return m, nil
}

func (m model) updateJobs(message tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch message.String() {
	case "ctrl+c":
		return m, tea.Quit
	case "esc", "J":
		m.jobsView = false
		m.confirm = ""
		return m, nil
	case "r":
		m.confirm = ""
		return m, loadJobs(m.client)
	case "up", "k":
		m.confirm = ""
		if m.jobCursor > 0 {
			m.jobCursor--
		}
	case "down", "j":
		m.confirm = ""
		if m.jobCursor < len(m.jobList)-1 {
			m.jobCursor++
		}
	case "c":
		if len(m.jobList) == 0 || m.jobCursor < 0 || m.jobCursor >= len(m.jobList) {
			return m, nil
		}
		m.confirm = ""
		return m, confirmJob(m.client, m.jobList[m.jobCursor].ID)
	case "x":
		if len(m.jobList) == 0 || m.jobCursor < 0 || m.jobCursor >= len(m.jobList) {
			return m, nil
		}
		job := m.jobList[m.jobCursor]
		if m.confirm != "cancel:"+job.ID {
			m.confirm = "cancel:" + job.ID
			m.message = "press x again to cancel job " + job.ID
			return m, nil
		}
		m.confirm = ""
		return m, cancelJob(m.client, job.ID)
	}
	return m, nil
}

func (m model) updateForm(message tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch message.Type {
	case tea.KeyEsc:
		m.form = nil
		return m, nil
	case tea.KeyCtrlC:
		return m, tea.Quit
	case tea.KeyCtrlS:
		return m.submitForm()
	case tea.KeyBackspace:
		m.form.edited[m.form.index] = true
		if len(m.form.values[m.form.index]) > 0 {
			value := []rune(m.form.values[m.form.index])
			m.form.values[m.form.index] = string(value[:len(value)-1])
		}
		if m.form.index == deployDisk {
			m.form.refreshHomeChoices()
		}
		return m, nil
	case tea.KeyLeft:
		m.form.cycle(-1)
		return m, nil
	case tea.KeyRight:
		m.form.cycle(1)
		return m, nil
	case tea.KeyTab, tea.KeyDown:
		var cmd tea.Cmd
		if m.form.kind == "register" && (m.form.index == 0 || m.form.index == 1) {
			cmd = inspectRegisterFlake(m.client, m.form)
		}
		m.form.index = m.form.nextVisible(m.form.index)
		return m, cmd
	case tea.KeyShiftTab, tea.KeyUp:
		m.form.index = m.form.previousVisible(m.form.index)
		return m, nil
	case tea.KeyEnter:
		if m.form.index == m.form.lastVisible() {
			return m.submitForm()
		}
		var cmd tea.Cmd
		if m.form.kind == "register" && (m.form.index == 0 || m.form.index == 1) {
			cmd = inspectRegisterFlake(m.client, m.form)
		}
		m.form.index = m.form.nextVisible(m.form.index)
		return m, cmd
	case tea.KeyRunes:
		if !m.form.edited[m.form.index] {
			m.form.values[m.form.index] = ""
			m.form.edited[m.form.index] = true
		}
		m.form.values[m.form.index] += string(message.Runes)
		if m.form.index == deployDisk {
			m.form.refreshHomeChoices()
		}
		return m, nil
	}
	return m, nil
}

func deployRequestFromValues(values []string, homeLUKS map[string]bool) httpapi.DeployRequest {
	request := httpapi.DeployRequest{
		Repository:       values[deployRepository],
		Branch:           values[deployBranch],
		TargetRepository: values[deployTargetRepository],
		TargetBranch:     values[deployTargetBranch],
		ClonePath:        values[deployClonePath],
		Host:             values[deployHost],
		Hostname:         values[deployHostname],
		Disk:             values[deployDisk],
		Account:          values[deployAccount],
		Password:         values[deployPassword],
		Firmware:         values[deployFirmware],
		HomeMode:         values[deployHomeMode],
	}
	switch request.HomeMode {
	case "reformat":
		request.HomeDisk = values[deployHomeDisk]
		request.HomeFileSystem = values[deployHomeFileSystem]
		request.HomeEncrypt = values[deployHomeEncrypt] == "yes"
		if request.HomeEncrypt {
			request.HomePassphrase = values[deployHomePassphrase]
		}
	case "existing":
		request.HomePartition = values[deployHomePartition]
		if homeLUKS[values[deployHomePartition]] {
			request.HomePassphrase = values[deployHomePassphrase]
		}
	}
	return request
}

func (m model) submitForm() (tea.Model, tea.Cmd) {
	if m.form.kind == "iso" {
		source := strings.TrimSpace(m.form.values[0])
		output := m.form.values[1]
		if output == "" {
			output = "deploy-target-iso"
		}
		destination, err := pathutil.Expand(output)
		if err != nil {
			m.err = err
			m.form = nil
			return m, nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := m.client.SetISOSource(ctx, source); err != nil {
			m.form = nil
			m.err = err
			return m, nil
		}
		job, err := m.client.BuildISO(ctx, httpapi.ISORequest{Output: destination, Source: source})
		m.form = nil
		if err != nil {
			m.err = err
			return m, nil
		}
		m.err = nil
		return m, func() tea.Msg {
			return actionMsg{message: "job " + job + " -> " + destination}
		}
	}
	if m.form.kind == "receive" {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		response, err := m.client.ReceiveKey(ctx, httpapi.KeyReceiveRequest{
			Address: m.form.values[0],
			Secret:  m.form.values[1],
		})
		m.form = nil
		if err != nil {
			return m, func() tea.Msg { return actionMsg{err: err} }
		}
		return m, func() tea.Msg {
			return actionMsg{message: fmt.Sprintf("imported %s from %s; compare code %s", response.PublicKey, response.Source, response.Code)}
		}
	}
	devices := m.selectedTargets()
	if len(devices) == 0 {
		m.err = fmt.Errorf("select a device first")
		m.form = nil
		return m, nil
	}
	if m.form.kind == "deploy" {
		if err := m.form.validateDeployHome(); err != nil {
			m.err = err
			m.form = nil
			return m, nil
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	values := m.form.values
	kind := m.form.kind
	homeLUKS := m.form.homeLUKS
	m.form = nil
	var failures []string
	var lastJob string
	for _, device := range devices {
		var err error
		var job string
		switch kind {
		case "deploy":
			job, err = m.client.Deploy(ctx, device.ID, deployRequestFromValues(values, homeLUKS))
		case "update":
			job, err = m.client.Update(ctx, device.ID, httpapi.UpdateRequest{Password: values[0]})
		case "register":
			err = m.client.Register(ctx, device.ID, httpapi.RegisterRequest{
				Repository: values[0],
				Branch:     values[1],
				Host:       values[2],
				Account:    values[3],
				Password:   values[4],
			})
		case "unregister":
			err = m.client.Unregister(ctx, device.ID, values[0])
		case "publish":
			job, err = m.client.Publish(ctx, httpapi.PublishRequest{
				RemoteURL: values[0],
				Branch:    values[1],
				Password:  values[2],
			})
		case "push":
			job, err = m.client.Push(ctx, device.ID, pushRequest(values))
		}
		if err != nil {
			failures = append(failures, device.ID+": "+err.Error())
			continue
		}
		if job != "" {
			lastJob = job
		}
	}
	if len(failures) > 0 {
		return m, func() tea.Msg { return actionMsg{err: fmt.Errorf("%s", strings.Join(failures, "; "))} }
	}
	if lastJob != "" {
		return m, func() tea.Msg { return actionMsg{message: "job " + lastJob} }
	}
	return m, func() tea.Msg { return actionMsg{message: "request accepted"} }
}

func (m model) View() string {
	switch {
	case m.form != nil:
		return m.viewFormScreen()
	case m.trustView:
		return m.viewTrustScreen()
	case m.keysView:
		return m.viewKeysScreen()
	case m.jobsView:
		return m.viewJobsScreen()
	default:
		return m.viewHome()
	}
}

func pushRequest(values []string) httpapi.PushRequest {
	password := ""
	if len(values) > 0 {
		password = values[0]
	}
	return httpapi.PushRequest{Password: password}
}

func truncate(value string, length int) string {
	if len(value) <= length {
		return value
	}
	if length <= 1 {
		return value[:length]
	}
	return value[:length-1] + "…"
}
