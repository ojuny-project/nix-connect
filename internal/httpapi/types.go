package httpapi

import (
	"context"
	"fmt"
	"time"

	"github.com/ojuny-project/nix-connect/internal/errtext"
	"github.com/ojuny-project/nix-connect/internal/jobs"
	"github.com/ojuny-project/nix-connect/internal/pairing"
	"github.com/ojuny-project/nix-connect/internal/registration"
	"github.com/ojuny-project/nix-connect/internal/remote"
	"github.com/ojuny-project/nix-connect/internal/state"
	"github.com/ojuny-project/nix-connect/internal/trust"
	"github.com/ojuny-project/nix-connect/internal/vpn"
)

// CleanError removes internal package prefixes from user-facing text.
func CleanError(text string) string {
	return errtext.Clean(text)
}

type Status struct {
	ID            string                    `json:"id"`
	ShortID       string                    `json:"shortId"`
	Hostname      string                    `json:"hostname"`
	Model         string                    `json:"model,omitempty"`
	InfoPort      int                       `json:"infoPort"`
	ControlPort   int                       `json:"controlPort"`
	Account       string                    `json:"account,omitempty"`
	Peers         int                       `json:"peers"`
	SelectedKey   string                    `json:"selectedKey,omitempty"`
	Managers      int                       `json:"managers"`
	Targets       int                       `json:"targets"`
	Registration  registration.Record       `json:"registration"`
	MagicRollback state.MagicRollbackConfig `json:"magicRollback"`
}

type Device struct {
	ID               string    `json:"id"`
	ShortID          string    `json:"shortId"`
	Hostname         string    `json:"hostname"`
	Model            string    `json:"model,omitempty"`
	Address          string    `json:"address,omitempty"`
	Kind             string    `json:"kind,omitempty"`
	Job              string    `json:"job,omitempty"`
	SSHPort          int       `json:"sshPort,omitempty"`
	WebGUI           bool      `json:"webGui,omitempty"`
	WebGUIPort       int       `json:"webGuiPort,omitempty"`
	Server           bool      `json:"server,omitempty"`
	ServerWeb        bool      `json:"serverWeb,omitempty"`
	ServerWebPort    int       `json:"serverWebPort,omitempty"`
	Remote           bool      `json:"remote,omitempty"`
	Registered       bool      `json:"registered"`
	Managed          bool      `json:"managed"`
	Manager          bool      `json:"manager,omitempty"`
	Self             bool      `json:"self"`
	Online           bool      `json:"online"`
	LastSeen         time.Time `json:"lastSeen,omitempty"`
	AddressSource    string    `json:"addressSource,omitempty"`
	ServerDiscovered bool      `json:"serverDiscovered,omitempty"`
	LocalAddress     string    `json:"localAddress,omitempty"`
	VPNAddress       string    `json:"vpnAddress,omitempty"`
	Fallback         bool      `json:"fallback,omitempty"`
}

type ServerService interface {
	ServerDescriptor(ctx context.Context) (vpn.Descriptor, error)
	ServerJoin(ctx context.Context, request vpn.JoinRequest) (vpn.JoinResponse, error)
	ServerEnroll(ctx context.Context, request vpn.EnrollRequest) (vpn.EnrollResponse, error)
	ServerRevoke(ctx context.Context, request vpn.RevokeRequest) error
}

type RegisterRequest struct {
	Repository string `json:"repository"`
	Branch     string `json:"branch"`
	Host       string `json:"host"`
	Account    string `json:"account,omitempty"`
	SSHUser    string `json:"sshUser,omitempty"`
	SSHPort    int    `json:"sshPort,omitempty"`
	Password   string `json:"password,omitempty"`
}

type UnregisterRequest struct {
	Password string `json:"password,omitempty"`
}

type DeployRequest struct {
	Repository       string `json:"repository"`
	Branch           string `json:"branch"`
	TargetRepository string `json:"targetRepository,omitempty"`
	TargetBranch     string `json:"targetBranch,omitempty"`
	ClonePath        string `json:"clonePath,omitempty"`
	Host             string `json:"host"`
	Hostname         string `json:"hostname,omitempty"`
	Disk             string `json:"disk,omitempty"`
	Account          string `json:"account,omitempty"`
	AdminKey         string `json:"adminKey,omitempty"`
	Firmware         string `json:"firmware,omitempty"`
	Password         string `json:"password,omitempty"`
	Mode             string `json:"mode,omitempty"`
	MagicRollback    *bool  `json:"magicRollback,omitempty"`
	Timeout          int    `json:"timeout,omitempty"`
	Ojuny            bool   `json:"ojuny,omitempty"`
	User             string `json:"user,omitempty"`
	Fullname         string `json:"fullname,omitempty"`
	UserPassword     string `json:"userPassword,omitempty"`
	Shell            string `json:"shell,omitempty"`
	Timezone         string `json:"timezone,omitempty"`
	Locale           string `json:"locale,omitempty"`
	Keymap           string `json:"keymap,omitempty"`
	FileSystem       string `json:"fileSystem,omitempty"`
	Swap             string `json:"swap,omitempty"`
	Encrypt          bool   `json:"encrypt,omitempty"`
	DiskPassphrase   string `json:"diskPassphrase,omitempty"`
	ESPSize          string `json:"espSize,omitempty"`
	HomeMode         string `json:"homeMode,omitempty"`
	HomeDisk         string `json:"homeDisk,omitempty"`
	HomePartition    string `json:"homePartition,omitempty"`
	HomeFileSystem   string `json:"homeFileSystem,omitempty"`
	HomeEncrypt      bool   `json:"homeEncrypt,omitempty"`
	HomePassphrase   string `json:"homePassphrase,omitempty"`
}

type UpdateRequest struct {
	Password      string `json:"password,omitempty"`
	AdminKey      string `json:"adminKey,omitempty"`
	Mode          string `json:"mode,omitempty"`
	MagicRollback *bool  `json:"magicRollback,omitempty"`
	Timeout       int    `json:"timeout,omitempty"`
}

type PushRequest struct {
	Password string `json:"password,omitempty"`
}

type SSHInfo struct {
	Host        string `json:"host"`
	User        string `json:"user"`
	Port        int    `json:"port"`
	AgentSocket string `json:"agentSocket"`
}

type Disk struct {
	Name        string   `json:"name"`
	Path        string   `json:"path"`
	Size        uint64   `json:"size"`
	Type        string   `json:"type"`
	FileSystem  string   `json:"fileSystem,omitempty"`
	Transport   string   `json:"transport,omitempty"`
	Removable   bool     `json:"removable,omitempty"`
	ReadOnly    bool     `json:"readOnly,omitempty"`
	Mountpoints []string `json:"mountpoints,omitempty"`
	Model       string   `json:"model,omitempty"`
	Children    []Disk   `json:"children,omitempty"`
}

const (
	FlakeRelated       = "related"
	FlakeNonRelated    = "non-related"
	FlakeUnavailable   = "unavailable"
	FlakeNotRegistered = "not-registered"
)

type FlakeStatus struct {
	RegisteredURL      string `json:"registeredUrl,omitempty"`
	RegisteredBranch   string `json:"registeredBranch,omitempty"`
	RegisteredRevision string `json:"registeredRevision,omitempty"`
	LocalPath          string `json:"localPath,omitempty"`
	LocalBranch        string `json:"localBranch,omitempty"`
	UpstreamURL        string `json:"upstreamUrl,omitempty"`
	UpstreamBranch     string `json:"upstreamBranch,omitempty"`
	CanPush            bool   `json:"canPush,omitempty"`
	Unpushed           int    `json:"unpushed,omitempty"`
	LocalRevision      string `json:"localRevision,omitempty"`
	Ahead              int    `json:"ahead"`
	Behind             int    `json:"behind"`
	Comparison         string `json:"comparison,omitempty"`
	Error              string `json:"error,omitempty"`
}

func (f FlakeStatus) ComparisonText() string {
	switch f.Comparison {
	case FlakeRelated:
		return fmt.Sprintf("ahead %d, behind %d", f.Ahead, f.Behind)
	case FlakeNonRelated:
		return "non-related"
	case FlakeNotRegistered:
		return "not registered"
	case FlakeUnavailable:
		if f.Error != "" {
			return "unavailable: " + f.Error
		}
		return "unavailable"
	default:
		return "-"
	}
}

type RemoteInfo struct {
	Enabled          bool   `json:"enabled"`
	Control          bool   `json:"control"`
	ControlReason    string `json:"controlReason,omitempty"`
	Cast             bool   `json:"cast"`
	CastReason       string `json:"castReason,omitempty"`
	Display          bool   `json:"display"`
	Graphical        bool   `json:"graphical"`
	SessionActive    bool   `json:"sessionActive"`
	SessionRole      string `json:"sessionRole,omitempty"`
	SessionState     string `json:"sessionState,omitempty"`
	SessionConnected bool   `json:"sessionConnected,omitempty"`
	SunshineRunning  bool   `json:"sunshineRunning"`
}

type TargetInfo struct {
	Registration registration.Record `json:"registration"`
	Firmware     string              `json:"firmware"`
	Disks        []Disk              `json:"disks"`
	Flake        FlakeStatus         `json:"flake"`
	Remote       RemoteInfo          `json:"remote"`
}

type PairRequest struct {
	PeerID     string `json:"peerId"`
	PeerKey    string `json:"peerKey"`
	ManagerKey string `json:"managerKey"`
	Hostname   string `json:"hostname,omitempty"`
}

type PairResponse struct {
	ID       string    `json:"id"`
	Code     string    `json:"code"`
	Expires  time.Time `json:"expires"`
	Accepted bool      `json:"accepted,omitempty"`
	Paired   bool      `json:"paired,omitempty"`
}

type PairConfirmRequest struct {
	ID   string `json:"id"`
	Code string `json:"code"`
}

type PairCheckRequest struct {
	ManagerKey string `json:"managerKey"`
}

type PairCheckResponse struct {
	Accepted bool `json:"accepted"`
}

type RedeployRequest struct {
	PublicKey string `json:"publicKey,omitempty"`
}

type KeyShareStartResponse struct {
	ID      string    `json:"id"`
	Secret  string    `json:"secret"`
	Code    string    `json:"code"`
	Expires time.Time `json:"expires"`
}

type KeyShareClaimRequest struct {
	Secret    string `json:"secret"`
	Ephemeral string `json:"ephemeral"`
}

type KeyReceiveRequest struct {
	Address string `json:"address"`
	Secret  string `json:"secret"`
}

type KeyShareClaimResponse struct {
	Envelope  pairing.Envelope `json:"envelope"`
	SourceID  string           `json:"sourceId"`
	Source    string           `json:"source"`
	PublicKey string           `json:"publicKey"`
	Code      string           `json:"code"`
}

type KeyInfo = state.KeyInfo

type FlakeInspectRequest struct {
	Repository string `json:"repository"`
	Branch     string `json:"branch"`
}

type FlakeInfo struct {
	Repository string   `json:"repository"`
	Ojuny      bool     `json:"ojuny"`
	Hosts      []string `json:"hosts"`
	Branches   []string `json:"branches,omitempty"`
}

type ISORequest struct {
	Output     string `json:"output,omitempty"`
	Source     string `json:"source,omitempty"`
	OwnerUID   int    `json:"-"`
	OwnerGID   int    `json:"-"`
	OwnerKnown bool   `json:"-"`
}

type ISOSourceRequest struct {
	Source string `json:"source"`
}

type PublishRequest struct {
	RemoteURL string `json:"remoteUrl"`
	Branch    string `json:"branch,omitempty"`
	Password  string `json:"password,omitempty"`
}

// ManagementSignature is one management key signature over a control request.
type ManagementSignature struct {
	Key       string `json:"key"`
	Signature string `json:"signature"`
}

type PendingCast struct {
	ID          string    `json:"id"`
	SessionID   string    `json:"sessionId"`
	PeerID      string    `json:"peerId,omitempty"`
	PeerName    string    `json:"peerName,omitempty"`
	PeerAddress string    `json:"peerAddress,omitempty"`
	Host        string    `json:"host,omitempty"`
	App         string    `json:"app,omitempty"`
	Expires     time.Time `json:"expires,omitempty"`
}

type CastDecisionRequest struct {
	ID    string `json:"id"`
	Allow bool   `json:"allow"`
}

type CastApprovalService interface {
	PendingCasts(ctx context.Context) []PendingCast
	CastDecision(ctx context.Context, request CastDecisionRequest) error
}

type RemoteService interface {
	RemoteIn(ctx context.Context, id string, request remote.Request) (remote.Session, error)
	Cast(ctx context.Context, id string, request remote.CastRequest) (remote.Session, error)
	RemoteStop(ctx context.Context, id string) error
	RemoteStatus(ctx context.Context, id string) (remote.Session, error)
	RemoteClipboardGet(ctx context.Context, id string) (remote.Clipboard, error)
	RemoteClipboardSet(ctx context.Context, id string, request remote.Clipboard) error
	LocalClipboardGet(ctx context.Context) (remote.Clipboard, error)
	LocalClipboardSet(ctx context.Context, request remote.Clipboard) error
}

type Service interface {
	Status(ctx context.Context) Status
	Devices(ctx context.Context) []Device
	InspectFlake(ctx context.Context, request FlakeInspectRequest) (FlakeInfo, error)
	Register(ctx context.Context, id string, request RegisterRequest) error
	Unregister(ctx context.Context, id string, password string) error
	Deploy(ctx context.Context, id string, request DeployRequest) (string, error)
	Update(ctx context.Context, id string, request UpdateRequest) (string, error)
	Push(ctx context.Context, id string, request PushRequest) (string, error)
	SSH(ctx context.Context, id string) (SSHInfo, error)
	Target(ctx context.Context, id string) (TargetInfo, error)
	Jobs(ctx context.Context) []jobs.Job
	LocalJobs(ctx context.Context) []jobs.Job
	Job(ctx context.Context, id string) (jobs.Job, error)
	Confirm(ctx context.Context, id, confirmer string) error
	Cancel(ctx context.Context, id string) error
	PairStart(ctx context.Context, request PairRequest) (PairResponse, error)
	PairConfirm(ctx context.Context, request PairConfirmRequest) error
	PairCheck(ctx context.Context, request PairCheckRequest) (PairCheckResponse, error)
	PairPending(ctx context.Context) []pairing.Request
	RedeployKeys(ctx context.Context, id string, request RedeployRequest) error
	Panic(ctx context.Context) error
	Keys(ctx context.Context) []KeyInfo
	SelectKey(ctx context.Context, fingerprint string) error
	RotateKey(ctx context.Context) (string, error)
	ShareStart(ctx context.Context) (KeyShareStartResponse, error)
	ShareClaim(ctx context.Context, request KeyShareClaimRequest) (KeyShareClaimResponse, error)
	ShareReceive(ctx context.Context, request KeyReceiveRequest) (KeyShareClaimResponse, error)
	Managers(ctx context.Context) []trust.Manager
	Targets(ctx context.Context) []trust.Target
	RemoveManager(ctx context.Context, fingerprint string) error
	RemoveTarget(ctx context.Context, fingerprint string) error
	ResetRegistration(ctx context.Context) error
	BuildISO(ctx context.Context, request ISORequest) (string, error)
	ISOSource(ctx context.Context) string
	SetISOSource(ctx context.Context, source string) error
	Publish(ctx context.Context, request PublishRequest) (string, error)
	AuthenticateManagement(ctx context.Context, key string, payload, signature []byte) (string, error)
}
