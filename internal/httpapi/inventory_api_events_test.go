package httpapi

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ojuny-project/nix-connect/internal/deploy"
	"github.com/ojuny-project/nix-connect/internal/jobs"
)

type eventService struct {
	*fakeService
	mutex sync.Mutex
	job   jobs.Job
	calls int
}

func (s *eventService) set(job jobs.Job) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.job = job
}

func (s *eventService) Job(context.Context, string) (jobs.Job, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.calls++
	return s.job, nil
}

// INVENTORY: api.26.2
func TestEventsChangedTimestamp(t *testing.T) {
	service := &eventService{job: jobs.Job{ID: "abc", State: jobs.StateInstalling, Updated: time.Now()}}
	server := NewServer(service, nil)
	ctx, cancel := context.WithCancel(context.Background())
	request := httptest.NewRequest("GET", "/v1/jobs/abc/events", nil).WithContext(ctx)
	request.SetPathValue("id", "abc")
	recorder := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { server.events(recorder, request); close(done) }()
	time.Sleep(100 * time.Millisecond)
	service.set(jobs.Job{ID: "abc", State: jobs.StateSucceeded, Updated: time.Now()})
	time.Sleep(600 * time.Millisecond)
	cancel()
	<-done
	if strings.Count(recorder.Body.String(), "data: ") != 2 || !strings.Contains(recorder.Body.String(), "succeeded") {
		t.Fatalf("unexpected frames %q", recorder.Body.String())
	}
}

// INVENTORY: api.26.3
func TestEventsLogOnly(t *testing.T) {
	service := &eventService{job: jobs.Job{ID: "abc", State: jobs.StateSucceeded, Updated: time.Now()}}
	server := NewServer(service, nil)
	ctx, cancel := context.WithCancel(context.Background())
	request := httptest.NewRequest("GET", "/v1/jobs/abc/events", nil).WithContext(ctx)
	request.SetPathValue("id", "abc")
	recorder := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { server.events(recorder, request); close(done) }()
	time.Sleep(600 * time.Millisecond)
	cancel()
	<-done
	if strings.Count(recorder.Body.String(), "data: ") != 1 {
		t.Fatalf("unexpected frames %q", recorder.Body.String())
	}
}

// INVENTORY: api.27.1
// INVENTORY: api.27.2
// INVENTORY: api.27.3
// INVENTORY: api.27.4
func TestEventsPollRate(t *testing.T) {
	service := &eventService{job: jobs.Job{ID: "abc", State: jobs.StateSucceeded, Updated: time.Now()}}
	server := NewServer(service, nil)
	ctx, cancel := context.WithCancel(context.Background())
	request := httptest.NewRequest("GET", "/v1/jobs/abc/events", nil).WithContext(ctx)
	request.SetPathValue("id", "abc")
	recorder := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { server.events(recorder, request); close(done) }()
	time.Sleep(1200 * time.Millisecond)
	cancel()
	<-done
	service.mutex.Lock()
	calls := service.calls
	service.mutex.Unlock()
	if calls < 2 || calls > 4 {
		t.Fatalf("unexpected poll count %d", calls)
	}
}

// INVENTORY: api.28.2
func TestEventsNoResume(t *testing.T) {
	service := &eventService{job: jobs.Job{ID: "abc", State: jobs.StateSucceeded, Updated: time.Now()}}
	server := NewServer(service, nil)
	ctx, cancel := context.WithCancel(context.Background())
	request := httptest.NewRequest("GET", "/v1/jobs/abc/events?after=5", nil).WithContext(ctx)
	request.Header.Set("Last-Event-ID", "5")
	request.SetPathValue("id", "abc")
	recorder := httptest.NewRecorder()
	cancel()
	server.events(recorder, request)
	if strings.Count(recorder.Body.String(), "data: ") != 1 {
		t.Fatalf("unexpected frames %q", recorder.Body.String())
	}
}

type slowService struct {
	*fakeService
}

func (s *slowService) Status(context.Context) Status {
	time.Sleep(300 * time.Millisecond)
	return Status{Hostname: "slow"}
}

// INVENTORY: api.23.3
// INVENTORY: api.23.4
func TestTLSInFlight(t *testing.T) {
	address, cancel := startTLS(t, &slowService{fakeService: &fakeService{}}, nil)
	certificate := clientCertificate(t)
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: tlsConfigWith(&certificate)}}
	done := make(chan *http.Response, 1)
	go func() {
		response, _ := client.Get("https://" + address + "/v1/status")
		done <- response
	}()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case response := <-done:
		if response == nil || response.StatusCode != http.StatusOK {
			t.Fatalf("unexpected response %+v", response)
		}
		response.Body.Close()
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight request did not finish")
	}
}

// INVENTORY: api.33.3
func TestRemoteTLSConfig(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":"ok"}`))
	}))
	defer server.Close()
	pool := x509.NewCertPool()
	pool.AddCert(server.Certificate())
	client := NewRemote(server.URL, &tls.Config{RootCAs: pool}, nil)
	if status, err := client.Status(context.Background()); err != nil || status.ID != "ok" {
		t.Fatalf("unexpected result %+v %v", status, err)
	}
}

type countingListener struct {
	net.Listener
	mutex sync.Mutex
	count int
}

func (l *countingListener) Accept() (net.Conn, error) {
	connection, err := l.Listener.Accept()
	if err == nil {
		l.mutex.Lock()
		l.count++
		l.mutex.Unlock()
	}
	return connection, err
}

// INVENTORY: api.34.3
func TestLocalRedial(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "control.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	counting := &countingListener{Listener: listener}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Connection", "close")
		_, _ = w.Write([]byte(`{"id":"ok"}`))
	})}
	go func() { _ = server.Serve(counting) }()
	defer server.Close()
	client := NewLocal(socket)
	for index := 0; index < 2; index++ {
		if _, err := client.Status(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	counting.mutex.Lock()
	count := counting.count
	counting.mutex.Unlock()
	if count < 2 {
		t.Fatalf("unexpected accept count %d", count)
	}
}

// INVENTORY: api.36.2
func TestClientReadsBoundedBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":"` + strings.Repeat("a", 1<<20) + `"}`))
	}))
	defer server.Close()
	client := &Client{base: server.URL, http: server.Client()}
	if _, err := client.Status(context.Background()); err == nil {
		t.Fatal("oversized body decoded")
	}
}

// INVENTORY: api.37.3
func TestNoDiskSelection(t *testing.T) {
	requestType := reflect.TypeOf(DeployRequest{})
	for _, name := range []string{"Disk", "HomeMode", "HomeDisk", "HomePartition", "HomeFileSystem", "HomeEncrypt", "HomePassphrase"} {
		if _, ok := requestType.FieldByName(name); !ok {
			t.Fatalf("DeployRequest no longer carries %s", name)
		}
	}
	for name, tag := range map[string]string{
		"HomeMode":       "homeMode",
		"HomeDisk":       "homeDisk",
		"HomePartition":  "homePartition",
		"HomeFileSystem": "homeFileSystem",
		"HomeEncrypt":    "homeEncrypt",
		"HomePassphrase": "homePassphrase",
	} {
		field, ok := requestType.FieldByName(name)
		if !ok || !strings.Contains(field.Tag.Get("json"), tag) {
			t.Fatalf("DeployRequest field %s does not use the %s JSON name", name, tag)
		}
	}
	wrapperType := reflect.TypeOf(deploy.WrapperSpec{})
	for index := 0; index < wrapperType.NumField(); index++ {
		if strings.Contains(strings.ToLower(wrapperType.Field(index).Name), "disk") {
			t.Fatalf("unexpected WrapperSpec disk field %s", wrapperType.Field(index).Name)
		}
	}
}

var _ = os.ErrNotExist
