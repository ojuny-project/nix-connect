package httpapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/ojuny-project/nix-connect/internal/jobs"
	"github.com/ojuny-project/nix-connect/internal/pairing"
	"github.com/ojuny-project/nix-connect/internal/remote"
	"github.com/ojuny-project/nix-connect/internal/trust"
	"github.com/ojuny-project/nix-connect/internal/vpn"
)

type Client struct {
	base    string
	http    *http.Client
	signers []ssh.Signer
}

func NewLocal(socketPath string) *Client {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			dialer := &net.Dialer{}
			return dialer.DialContext(ctx, "unix", socketPath)
		},
	}
	return &Client{base: "http://unix", http: &http.Client{Transport: transport}}
}

// NewRemote builds a control-plane client. The signers are the management keys
// this device holds; every request carries a signature so the target can
// authorize the caller without trusting its identity certificate.
func NewRemote(address string, tlsConfig *tls.Config, signers []ssh.Signer) *Client {
	return NewRemoteWithFallback([]string{address}, tlsConfig, signers)
}

// NewRemoteWithFallback builds a control-plane client that dials the addresses
// in order until one accepts the connection.
func NewRemoteWithFallback(addresses []string, tlsConfig *tls.Config, signers []ssh.Signer) *Client {
	if len(addresses) == 0 {
		addresses = []string{""}
	}
	base := addresses[0]
	if !strings.HasPrefix(base, "https://") && !strings.HasPrefix(base, "http://") {
		base = "https://" + base
	}
	fallback := append([]string(nil), addresses...)
	transport := &http.Transport{
		TLSClientConfig: tlsConfig,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			dialer := &net.Dialer{}
			var lastErr error
			for _, address := range fallback {
				trimmed := strings.TrimPrefix(strings.TrimPrefix(address, "https://"), "http://")
				connection, err := dialer.DialContext(ctx, "tcp", trimmed)
				if err == nil {
					return connection, nil
				}
				lastErr = err
			}
			if lastErr == nil {
				lastErr = errors.New("httpapi: no reachable address")
			}
			return nil, lastErr
		},
	}
	return &Client{
		base:    base,
		http:    &http.Client{Transport: transport},
		signers: signers,
	}
}

func (c *Client) Status(ctx context.Context) (Status, error) {
	var result Status
	err := c.do(ctx, http.MethodGet, "/v1/status", nil, &result)
	return result, err
}

func (c *Client) Devices(ctx context.Context) ([]Device, error) {
	var result []Device
	err := c.do(ctx, http.MethodGet, "/v1/devices", nil, &result)
	return result, err
}

func (c *Client) ServerDescriptor(ctx context.Context) (vpn.Descriptor, error) {
	var result vpn.Descriptor
	err := c.do(ctx, http.MethodGet, "/v1/server/descriptor", nil, &result)
	return result, err
}

func (c *Client) ServerJoin(ctx context.Context, id string, request vpn.JoinRequest) (vpn.JoinResponse, error) {
	var result vpn.JoinResponse
	err := c.do(ctx, http.MethodPost, "/v1/server/join", request, &result)
	return result, err
}

func (c *Client) ServerEnroll(ctx context.Context, request vpn.EnrollRequest) (vpn.EnrollResponse, error) {
	var result vpn.EnrollResponse
	err := c.do(ctx, http.MethodPost, "/v1/server/enroll", request, &result)
	return result, err
}

func (c *Client) ServerRevoke(ctx context.Context, id string, request vpn.RevokeRequest) error {
	return c.do(ctx, http.MethodPost, "/v1/server/revoke", request, nil)
}

func (c *Client) InspectFlake(ctx context.Context, request FlakeInspectRequest) (FlakeInfo, error) {
	var result FlakeInfo
	err := c.do(ctx, http.MethodPost, "/v1/flake/inspect", request, &result)
	return result, err
}

func (c *Client) ScanDiscovery(ctx context.Context) (int, error) {
	var result struct {
		Found int `json:"found"`
	}
	err := c.do(ctx, http.MethodPost, "/v1/discovery/scan", nil, &result)
	return result.Found, err
}

func (c *Client) Register(ctx context.Context, id string, request RegisterRequest) error {
	return c.do(ctx, http.MethodPost, "/v1/devices/"+segment(id)+"/register", request, nil)
}

func (c *Client) Unregister(ctx context.Context, id, password string) error {
	return c.do(ctx, http.MethodPost, "/v1/devices/"+segment(id)+"/unregister", UnregisterRequest{Password: password}, nil)
}

func (c *Client) Deploy(ctx context.Context, id string, request DeployRequest) (string, error) {
	var response struct {
		Job string `json:"job"`
	}
	err := c.do(ctx, http.MethodPost, "/v1/devices/"+segment(id)+"/deploy", request, &response)
	return response.Job, err
}

func (c *Client) Update(ctx context.Context, id string, request UpdateRequest) (string, error) {
	var response struct {
		Job string `json:"job"`
	}
	err := c.do(ctx, http.MethodPost, "/v1/devices/"+segment(id)+"/update", request, &response)
	return response.Job, err
}

func (c *Client) Push(ctx context.Context, id string, request PushRequest) (string, error) {
	var response struct {
		Job string `json:"job"`
	}
	err := c.do(ctx, http.MethodPost, "/v1/devices/"+segment(id)+"/push", request, &response)
	return response.Job, err
}

func (c *Client) SSH(ctx context.Context, id string) (SSHInfo, error) {
	var result SSHInfo
	err := c.do(ctx, http.MethodPost, "/v1/devices/"+segment(id)+"/ssh", nil, &result)
	return result, err
}

func (c *Client) Target(ctx context.Context, id string) (TargetInfo, error) {
	var result TargetInfo
	err := c.do(ctx, http.MethodGet, "/v1/devices/"+segment(id)+"/target", nil, &result)
	return result, err
}

func (c *Client) RemoteIn(ctx context.Context, id string, request remote.Request) (remote.Session, error) {
	var result remote.Session
	err := c.do(ctx, http.MethodPost, "/v1/devices/"+segment(id)+"/remote-in", request, &result)
	return result, err
}

func (c *Client) Cast(ctx context.Context, id string, request remote.CastRequest) (remote.Session, error) {
	var result remote.Session
	err := c.do(ctx, http.MethodPost, "/v1/devices/"+segment(id)+"/cast", request, &result)
	return result, err
}

func (c *Client) RemoteStop(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/v1/devices/"+segment(id)+"/remote/stop", nil, nil)
}

func (c *Client) RemoteStatus(ctx context.Context, id string) (remote.Session, error) {
	var result remote.Session
	err := c.do(ctx, http.MethodGet, "/v1/devices/"+segment(id)+"/remote", nil, &result)
	return result, err
}

func (c *Client) RemoteClipboardGet(ctx context.Context, id string) (remote.Clipboard, error) {
	var result remote.Clipboard
	err := c.do(ctx, http.MethodGet, "/v1/devices/"+segment(id)+"/remote/clipboard", nil, &result)
	return result, err
}

func (c *Client) RemoteClipboardSet(ctx context.Context, id string, request remote.Clipboard) error {
	return c.do(ctx, http.MethodPost, "/v1/devices/"+segment(id)+"/remote/clipboard", request, nil)
}

func (c *Client) LocalClipboardGet(ctx context.Context) (remote.Clipboard, error) {
	var result remote.Clipboard
	err := c.do(ctx, http.MethodGet, "/v1/remote/clipboard", nil, &result)
	return result, err
}

func (c *Client) LocalClipboardSet(ctx context.Context, request remote.Clipboard) error {
	return c.do(ctx, http.MethodPost, "/v1/remote/clipboard", request, nil)
}

func (c *Client) PendingCasts(ctx context.Context) ([]PendingCast, error) {
	var result []PendingCast
	err := c.do(ctx, http.MethodGet, "/v1/remote/cast/pending", nil, &result)
	return result, err
}

func (c *Client) CastDecision(ctx context.Context, request CastDecisionRequest) error {
	return c.do(ctx, http.MethodPost, "/v1/remote/cast/decision", request, nil)
}

func (c *Client) RedeployKeys(ctx context.Context, id string, request RedeployRequest) error {
	return c.do(ctx, http.MethodPost, "/v1/devices/"+segment(id)+"/keys", request, nil)
}

func (c *Client) Panic(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/v1/panic", nil, nil)
}

func (c *Client) Jobs(ctx context.Context) ([]jobs.Job, error) {
	var result []jobs.Job
	err := c.do(ctx, http.MethodGet, "/v1/jobs", nil, &result)
	return result, err
}

func (c *Client) LocalJobs(ctx context.Context) ([]jobs.Job, error) {
	var result []jobs.Job
	err := c.do(ctx, http.MethodGet, "/v1/jobs/local", nil, &result)
	return result, err
}

func (c *Client) Job(ctx context.Context, id string) (jobs.Job, error) {
	var result jobs.Job
	err := c.do(ctx, http.MethodGet, "/v1/jobs/"+segment(id), nil, &result)
	return result, err
}

func (c *Client) Confirm(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/v1/jobs/"+segment(id)+"/confirm", nil, nil)
}

func (c *Client) Cancel(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/v1/jobs/"+segment(id)+"/cancel", nil, nil)
}

func (c *Client) PairStart(ctx context.Context, request PairRequest) (PairResponse, error) {
	var result PairResponse
	err := c.do(ctx, http.MethodPost, "/v1/pair/start", request, &result)
	return result, err
}

func (c *Client) PairConfirm(ctx context.Context, request PairConfirmRequest) error {
	return c.do(ctx, http.MethodPost, "/v1/pair/confirm", request, nil)
}

func (c *Client) PairPending(ctx context.Context) ([]pairing.Request, error) {
	var result []pairing.Request
	err := c.do(ctx, http.MethodGet, "/v1/pair/pending", nil, &result)
	return result, err
}

func (c *Client) Keys(ctx context.Context) ([]KeyInfo, error) {
	var result []KeyInfo
	err := c.do(ctx, http.MethodGet, "/v1/keys", nil, &result)
	return result, err
}

func (c *Client) SelectKey(ctx context.Context, fingerprint string) error {
	return c.do(ctx, http.MethodPost, "/v1/keys/"+segment(fingerprint)+"/select", nil, nil)
}

func (c *Client) RotateKey(ctx context.Context) (string, error) {
	var result struct {
		Fingerprint string `json:"fingerprint"`
	}
	err := c.do(ctx, http.MethodPost, "/v1/keys/rotate", nil, &result)
	return result.Fingerprint, err
}

func (c *Client) PairCheck(ctx context.Context, request PairCheckRequest) (PairCheckResponse, error) {
	var result PairCheckResponse
	err := c.do(ctx, http.MethodPost, "/v1/pair/check", request, &result)
	return result, err
}

func (c *Client) ShareStart(ctx context.Context) (KeyShareStartResponse, error) {
	var result KeyShareStartResponse
	err := c.do(ctx, http.MethodPost, "/v1/keys/share/start", nil, &result)
	return result, err
}

func (c *Client) ShareClaim(ctx context.Context, request KeyShareClaimRequest) (KeyShareClaimResponse, error) {
	var result KeyShareClaimResponse
	err := c.do(ctx, http.MethodPost, "/v1/keys/share/claim", request, &result)
	return result, err
}

func (c *Client) ReceiveKey(ctx context.Context, request KeyReceiveRequest) (KeyShareClaimResponse, error) {
	var result KeyShareClaimResponse
	err := c.do(ctx, http.MethodPost, "/v1/keys/receive", request, &result)
	return result, err
}

func (c *Client) Managers(ctx context.Context) ([]trust.Manager, error) {
	var result []trust.Manager
	err := c.do(ctx, http.MethodGet, "/v1/managers", nil, &result)
	return result, err
}

func (c *Client) Targets(ctx context.Context) ([]trust.Target, error) {
	var result []trust.Target
	err := c.do(ctx, http.MethodGet, "/v1/targets", nil, &result)
	return result, err
}

func (c *Client) RemoveManager(ctx context.Context, fingerprint string) error {
	return c.do(ctx, http.MethodPost, "/v1/managers/"+segment(fingerprint)+"/remove", nil, nil)
}

func (c *Client) RemoveTarget(ctx context.Context, fingerprint string) error {
	return c.do(ctx, http.MethodPost, "/v1/targets/"+segment(fingerprint)+"/remove", nil, nil)
}

func (c *Client) ResetRegistration(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/v1/registration/reset", nil, nil)
}

func (c *Client) BuildISO(ctx context.Context, request ISORequest) (string, error) {
	var response struct {
		Job string `json:"job"`
	}
	err := c.do(ctx, http.MethodPost, "/v1/iso/deploytarget", request, &response)
	return response.Job, err
}

func (c *Client) ISOSource(ctx context.Context) (string, error) {
	var result ISOSourceRequest
	err := c.do(ctx, http.MethodGet, "/v1/iso/source", nil, &result)
	return result.Source, err
}

func (c *Client) SetISOSource(ctx context.Context, source string) error {
	return c.do(ctx, http.MethodPost, "/v1/iso/source", ISOSourceRequest{Source: source}, nil)
}

func (c *Client) Publish(ctx context.Context, request PublishRequest) (string, error) {
	var response struct {
		Job string `json:"job"`
	}
	err := c.do(ctx, http.MethodPost, "/v1/publish", request, &response)
	return response.Job, err
}

// segment escapes a fingerprint or device id for use as one URL path segment.
// Management key fingerprints are SSH SHA256 fingerprints and contain "/".
func segment(value string) string {
	return url.PathEscape(value)
}

func (c *Client) do(ctx context.Context, method, path string, body any, out any) error {
	var data []byte
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}
		data = encoded
	}
	var reader io.Reader
	if data != nil {
		reader = bytes.NewReader(data)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.base+path, reader)
	if err != nil {
		return err
	}
	if data != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if len(c.signers) > 0 {
		if err := c.sign(request); err != nil {
			return err
		}
	}
	response, err := c.http.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode >= 400 {
		var failure struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&failure)
		if failure.Error == "" {
			failure.Error = fmt.Sprintf("httpapi: status %d", response.StatusCode)
		}
		return errors.New(failure.Error)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(out)
}

func (c *Client) sign(request *http.Request) error {
	timestamp := time.Now().Unix()
	nonceBytes := make([]byte, 16)
	if _, err := rand.Read(nonceBytes); err != nil {
		return err
	}
	nonce := hex.EncodeToString(nonceBytes)
	base := signatureBase(request.Method, request.URL.Path, timestamp, nonce)
	signatures := make([]ManagementSignature, 0, len(c.signers))
	for _, signer := range c.signers {
		key := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
		payload := base + "\n" + key
		signed, err := signer.Sign(rand.Reader, []byte(payload))
		if err != nil {
			return err
		}
		signatures = append(signatures, ManagementSignature{
			Key:       key,
			Signature: base64.StdEncoding.EncodeToString(ssh.Marshal(signed)),
		})
	}
	encoded, err := json.Marshal(signatures)
	if err != nil {
		return err
	}
	request.Header.Set(TimestampHeader, strconv.FormatInt(timestamp, 10))
	request.Header.Set(NonceHeader, nonce)
	request.Header.Set(SignatureHeader, base64.StdEncoding.EncodeToString(encoded))
	return nil
}
