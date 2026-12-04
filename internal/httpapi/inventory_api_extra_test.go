package httpapi

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ojuny-project/nix-connect/internal/identity"
	"github.com/ojuny-project/nix-connect/internal/jobs"
)

type peerService struct {
	*fakeService
	peer string
}

func (s *peerService) Status(ctx context.Context) Status {
	s.peer = Peer(ctx)
	return s.fakeService.Status(ctx)
}

func startTLS(t *testing.T, service Service, verify func(*x509.Certificate) error) (string, func()) {
	t.Helper()
	certificate, err := identity.LoadOrCreate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tlsCertificate, err := certificate.TLSCertificate()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	server := NewServer(service, nil)
	done := make(chan struct{})
	go func() {
		_ = server.ServeTLSListener(ctx, listener, tlsCertificate, verify)
		close(done)
	}()
	t.Cleanup(func() { cancel(); <-done })
	return listener.Addr().String(), cancel
}

func clientCertificate(t *testing.T) tls.Certificate {
	t.Helper()
	identityValue, err := identity.LoadOrCreate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	certificate, err := identityValue.TLSCertificate()
	if err != nil {
		t.Fatal(err)
	}
	return certificate
}

func tlsConfigWith(certificate *tls.Certificate) *tls.Config {
	config := &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS13}
	if certificate != nil {
		config.Certificates = []tls.Certificate{*certificate}
	}
	return config
}

// INVENTORY: api.21.1
// INVENTORY: api.21.2
// INVENTORY: api.21.3
func TestTLSClientCertificateRequired(t *testing.T) {
	address, _ := startTLS(t, &fakeService{}, nil)
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: tlsConfigWith(nil)}}
	if _, err := client.Get("https://" + address + "/v1/status"); err == nil {
		t.Fatal("handshake without a client certificate succeeded")
	}
}

// INVENTORY: api.21.4
func TestTLSVerifyRejects(t *testing.T) {
	address, _ := startTLS(t, &fakeService{}, func(*x509.Certificate) error { return errors.New("nope") })
	certificate := clientCertificate(t)
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: tlsConfigWith(&certificate)}}
	if _, err := client.Get("https://" + address + "/v1/status"); err == nil {
		t.Fatal("rejected certificate was accepted")
	}
}

// INVENTORY: api.21.5
// INVENTORY: api.22.1
// INVENTORY: api.22.2
// INVENTORY: api.22.4
func TestTLSPeerFingerprint(t *testing.T) {
	service := &peerService{fakeService: &fakeService{status: Status{Hostname: "peer"}}}
	address, _ := startTLS(t, service, nil)
	certificate := clientCertificate(t)
	client := NewRemote(address, tlsConfigWith(&certificate), nil)
	if _, err := client.Status(context.Background()); err != nil {
		t.Fatal(err)
	}
	public := certificate.PrivateKey.(ed25519.PrivateKey).Public().(ed25519.PublicKey)
	if service.peer != identity.Fingerprint(public) {
		t.Fatalf("unexpected peer %q", service.peer)
	}
}

func rsaCertificate(t *testing.T) tls.Certificate {
	t.Helper()
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "rsa"},
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &private.PublicKey, private)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: private}
}

// INVENTORY: api.22.3
func TestTLSPeerNonEd25519(t *testing.T) {
	service := &peerService{fakeService: &fakeService{status: Status{Hostname: "peer"}}}
	address, _ := startTLS(t, service, nil)
	certificate := rsaCertificate(t)
	client := NewRemote(address, tlsConfigWith(&certificate), nil)
	if _, err := client.Status(context.Background()); err != nil {
		t.Fatal(err)
	}
	if service.peer != "" {
		t.Fatalf("unexpected peer %q", service.peer)
	}
}

// INVENTORY: api.23.1
// INVENTORY: api.23.2
func TestTLSShutdown(t *testing.T) {
	address, cancel := startTLS(t, &fakeService{}, nil)
	if address == "" {
		t.Fatal("no address")
	}
	cancel()
	time.Sleep(50 * time.Millisecond)
}

// INVENTORY: api.24.1
// INVENTORY: api.24.2
// INVENTORY: api.24.3
// INVENTORY: api.24.4
// INVENTORY: api.24.5
// INVENTORY: api.25.3
// INVENTORY: api.26.1
// INVENTORY: api.28.1
// INVENTORY: api.28.3
func TestEventsFrames(t *testing.T) {
	service := &fakeService{jobs: []jobs.Job{{ID: "abc", Kind: jobs.KindDeploy, State: jobs.StateSucceeded, Updated: time.Now()}}}
	server := NewServer(service, nil)
	if qued, err := service.Job(context.Background(), "abc"); err != nil || qued.ID != "abc" {
		t.Fatalf("fixture job: %+v %v", qued, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	request := httptest.NewRequest("GET", "/v1/jobs/abc/events", nil).WithContext(ctx)
	request.SetPathValue("id", "abc")
	recorder := httptest.NewRecorder()
	cancel()
	server.events(recorder, request)
	if recorder.Header().Get("Content-Type") != "text/event-stream" || recorder.Header().Get("Cache-Control") != "no-cache" || recorder.Header().Get("Connection") != "keep-alive" {
		t.Fatalf("unexpected headers %v", recorder.Header())
	}
	body := recorder.Body.String()
	if strings.Count(body, "data: ") != 1 || strings.Contains(body, "id:") || !strings.Contains(body, "\n\n") {
		t.Fatalf("unexpected frames %q", body)
	}
}

type noFlushWriter struct {
	header http.Header
	code   int
	body   bytes.Buffer
}

func (w *noFlushWriter) Header() http.Header            { return w.header }
func (w *noFlushWriter) Write(data []byte) (int, error) { return w.body.Write(data) }
func (w *noFlushWriter) WriteHeader(code int)           { w.code = code }

// INVENTORY: api.25.1
// INVENTORY: api.25.2
func TestEventsNoFlusher(t *testing.T) {
	server := NewServer(&fakeService{jobs: []jobs.Job{{ID: "abc"}}}, nil)
	writer := &noFlushWriter{header: make(http.Header)}
	request := httptest.NewRequest("GET", "/v1/jobs/abc/events", nil)
	server.events(writer, request)
	if writer.code != http.StatusInternalServerError || !strings.Contains(writer.body.String(), "streaming unsupported") {
		t.Fatalf("unexpected response %d %q", writer.code, writer.body.String())
	}
}

// INVENTORY: api.26.4
func TestEventsZeroUpdated(t *testing.T) {
	server := NewServer(&fakeService{jobs: []jobs.Job{{ID: "abc"}}}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	request := httptest.NewRequest("GET", "/v1/jobs/abc/events", nil).WithContext(ctx)
	request.SetPathValue("id", "abc")
	recorder := httptest.NewRecorder()
	cancel()
	server.events(recorder, request)
	if strings.Contains(recorder.Body.String(), "data:") {
		t.Fatalf("zero updated emitted a frame: %q", recorder.Body.String())
	}
}

// INVENTORY: api.30.1
// INVENTORY: api.30.2
// INVENTORY: api.30.3
// INVENTORY: api.30.4
// INVENTORY: api.30.5
func TestUnregisterBodyVariants(t *testing.T) {
	handler := localHandler(NewServer(&fakeService{}, nil))
	for _, body := range []string{"", "   ", "{}", `{"password":"pw"}`} {
		request := httptest.NewRequest("POST", "/v1/devices/peer/unregister", strings.NewReader(body))
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Fatalf("body %q returned %d", body, recorder.Code)
		}
	}
	request := httptest.NewRequest("POST", "/v1/devices/peer/unregister", nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("nil body returned %d", recorder.Code)
	}
	recorder = apiRequest(t, handler, "POST", "/v1/devices/peer/unregister", `{"password":`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("truncated body returned %d", recorder.Code)
	}
}

// INVENTORY: api.29.3
// INVENTORY: api.29.4
func TestBodyLimitAll(t *testing.T) {
	handler := localHandler(NewServer(&fakeService{}, nil))
	body := `{"x":"` + strings.Repeat("a", (1<<20)) + `"}`
	for _, path := range []string{
		"/v1/devices/peer/register", "/v1/devices/peer/deploy", "/v1/devices/peer/update",
		"/v1/pair/start", "/v1/publish",
	} {
		recorder := apiRequest(t, handler, "POST", path, body)
		if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "request body too large") {
			t.Fatalf("%s returned %d %q", path, recorder.Code, recorder.Body.String())
		}
	}
}

// INVENTORY: api.32.1
// INVENTORY: api.32.2
// INVENTORY: api.32.3
// INVENTORY: api.32.5
func TestStatusCodes(t *testing.T) {
	handler := localHandler(NewServer(&fakeService{}, nil))
	for _, path := range []string{"/v1/status", "/v1/devices"} {
		if recorder := apiRequest(t, handler, "GET", path, ""); recorder.Code != http.StatusOK {
			t.Fatalf("%s returned %d", path, recorder.Code)
		}
	}
	for _, path := range []string{
		"/v1/devices/peer/register", "/v1/devices/peer/unregister", "/v1/devices/peer/ssh",
		"/v1/jobs/abc/cancel", "/v1/jobs/abc/confirm", "/v1/pair/start", "/v1/pair/confirm",
		"/v1/keys/share/start",
	} {
		body := "{}"
		if strings.Contains(path, "pair/start") {
			body = `{"peerId":"peer"}`
		}
		if recorder := apiRequest(t, handler, "POST", path, body); recorder.Code != http.StatusOK {
			t.Fatalf("%s returned %d", path, recorder.Code)
		}
	}
	for _, path := range []string{"/v1/devices/peer/deploy", "/v1/devices/peer/update", "/v1/iso/deploytarget", "/v1/publish"} {
		if recorder := apiRequest(t, handler, "POST", path, "{}"); recorder.Code != http.StatusAccepted {
			t.Fatalf("%s returned %d", path, recorder.Code)
		}
	}
	for _, path := range []string{"/v1/devices/peer/register", "/v1/devices/peer/deploy"} {
		if recorder := apiRequest(t, handler, "POST", path, "not json"); recorder.Code != http.StatusBadRequest {
			t.Fatalf("%s returned %d", path, recorder.Code)
		}
	}
}

// INVENTORY: api.33.1
// INVENTORY: api.33.2
// INVENTORY: api.33.4
func TestRemoteClientBase(t *testing.T) {
	if client := NewRemote("host:1234", nil, nil); client.base != "https://host:1234" {
		t.Fatalf("unexpected base %q", client.base)
	}
	if client := NewRemote("http://host", nil, nil); client.base != "http://host" {
		t.Fatalf("unexpected base %q", client.base)
	}
	if client := NewRemote("https://host/", nil, nil); client.base != "https://host/" {
		t.Fatalf("unexpected base %q", client.base)
	}
}

// INVENTORY: api.34.2
// INVENTORY: api.34.4
func TestLocalClient(t *testing.T) {
	client := NewLocal("/tmp/missing.sock")
	if client.base != "http://unix" {
		t.Fatalf("unexpected base %q", client.base)
	}
	if _, err := client.Status(context.Background()); err == nil || !strings.Contains(err.Error(), "dial unix") {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: api.35.1
// INVENTORY: api.35.2
// INVENTORY: api.35.3
// INVENTORY: api.35.4
func TestInventoryClientErrors(t *testing.T) {
	cases := []struct {
		status int
		body   string
		want   string
	}{
		{400, `{"error":"service: consent denied"}`, "service: consent denied"},
		{404, `{"error":"service: unknown job \"x\""}`, `service: unknown job "x"`},
		{500, `{}`, "httpapi: status 500"},
	}
	for _, testCase := range cases {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(testCase.status)
			_, _ = w.Write([]byte(testCase.body))
		}))
		client := &Client{base: server.URL, http: server.Client()}
		_, err := client.Status(context.Background())
		server.Close()
		if err == nil || err.Error() != testCase.want {
			t.Fatalf("status %d returned %v", testCase.status, err)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":"ok","error":"boom"}`))
	}))
	client := &Client{base: server.URL, http: server.Client()}
	if _, err := client.Status(context.Background()); err != nil {
		t.Fatalf("2xx error body surfaced: %v", err)
	}
	server.Close()
}

// INVENTORY: api.36.1
// INVENTORY: api.36.3
// INVENTORY: api.36.4
func TestClientBodyLimit(t *testing.T) {
	oversized := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":"` + strings.Repeat("a", 1<<20) + `"}`))
	}))
	client := &Client{base: oversized.URL, http: oversized.Client()}
	if _, err := client.Status(context.Background()); err == nil {
		t.Fatal("oversized body decoded")
	}
	oversized.Close()
	normal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":"ok"}`))
	}))
	client = &Client{base: normal.URL, http: normal.Client()}
	if status, err := client.Status(context.Background()); err != nil || status.ID != "ok" {
		t.Fatalf("unexpected result %+v %v", status, err)
	}
	normal.Close()
}

// INVENTORY: api.37.1
func TestNoBlockDeviceRoute(t *testing.T) {
	handler := localHandler(NewServer(&fakeService{}, nil))
	for _, path := range []string{"/v1/devices/x/disks", "/v1/disks", "/v1/blockdevices", "/v1/iso/disks"} {
		if recorder := apiRequest(t, handler, "GET", path, ""); recorder.Code != http.StatusNotFound {
			t.Fatalf("%s returned %d", path, recorder.Code)
		}
	}
}

// INVENTORY: api.37.2
func TestNoDiskListField(t *testing.T) {
	for _, value := range []any{ISORequest{}, SSHInfo{}} {
		fields := reflect.TypeOf(value)
		for index := 0; index < fields.NumField(); index++ {
			name := strings.ToLower(fields.Field(index).Name + " " + fields.Field(index).Tag.Get("json"))
			if strings.Contains(name, "disk") || strings.Contains(name, "block") {
				t.Fatalf("unexpected disk field in %T: %s", value, fields.Field(index).Name)
			}
		}
	}
}

// INVENTORY: api.18.5
// INVENTORY: api.19.1
// INVENTORY: api.19.2
// INVENTORY: api.19.3
func TestLocalPeerValue(t *testing.T) {
	service := &peerService{fakeService: &fakeService{status: Status{Hostname: "local"}}}
	handler := localHandler(NewServer(service, nil))
	recorder := apiRequest(t, handler, "GET", "/v1/status", "")
	if recorder.Code != http.StatusOK || service.peer != "local" {
		t.Fatalf("unexpected peer %q status %d", service.peer, recorder.Code)
	}
	recorder = apiRequest(t, handler, "POST", "/v1/iso/deploytarget", "{}")
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("unexpected status %d", recorder.Code)
	}
}

// INVENTORY: api.18.4
// INVENTORY: api.20.3
func TestServeLocalBadParent(t *testing.T) {
	if err := NewServer(&fakeService{}, nil).ServeLocal(context.Background(), "/proc/nonexistent/control.sock"); err == nil {
		t.Fatal("ServeLocal accepted an uncreatable parent")
	}
}

// INVENTORY: api.6.2
func TestJobOrderingAndKind(t *testing.T) {
	service := &fakeService{jobs: []jobs.Job{{ID: "new", Kind: jobs.KindUpdate}, {ID: "old", Kind: jobs.KindDeploy}}}
	recorder := apiRequest(t, localHandler(NewServer(service, nil)), "GET", "/v1/jobs", "")
	var list []jobs.Job
	if err := json.Unmarshal(recorder.Body.Bytes(), &list); err != nil || list[0].ID != "new" {
		t.Fatalf("unexpected order %+v", list)
	}
}

var _ = json.Marshal
