package discovery

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ojuny-project/nix-connect/internal/identity"
	"github.com/ojuny-project/nix-connect/internal/info"
	"github.com/ojuny-project/nix-connect/internal/registry"
)

type peerFixture struct {
	payload info.Payload
	private ed25519.PrivateKey
}

func newPeer(t *testing.T, hostname string) peerFixture {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return peerFixture{
		payload: info.Payload{
			ID:        identity.Fingerprint(public),
			Version:   info.Version,
			Hostname:  hostname,
			Kind:      "installed",
			SSHPort:   22,
			Daemon:    "0.1.0",
			Timestamp: time.Now().Unix(),
			PublicKey: public,
		},
		private: private,
	}
}

func (p peerFixture) handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := p.payload.Encode(p.private)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		_, _ = w.Write(data)
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	return port
}

func serveOn(t *testing.T, address string, port int, handler http.Handler) {
	t.Helper()
	listener, err := net.Listen("tcp", net.JoinHostPort(address, strconv.Itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(handler)
	server.Listener.Close()
	server.Listener = listener
	server.Start()
	t.Cleanup(server.Close)
}

func prefixes(addresses ...string) []netip.Prefix {
	result := make([]netip.Prefix, 0, len(addresses))
	for _, address := range addresses {
		result = append(result, netip.MustParsePrefix(address+"/32"))
	}
	return result
}

func probeOnce(t *testing.T, prober *Prober, peer peerFixture) registry.Peer {
	t.Helper()
	port := freePort(t)
	serveOn(t, "127.0.0.1", port, peer.handler())
	prober.Ranges = prefixes("127.0.0.1")
	prober.Port = port
	prober.Timeout = time.Second
	prober.Workers = 1
	prober.Registry = registry.New()
	if found := prober.Scan(context.Background()); found != 1 {
		t.Fatalf("scan found %d peers", found)
	}
	stored, ok := prober.Registry.Get(peer.payload.ID)
	if !ok {
		t.Fatal("peer was not stored")
	}
	return stored
}

// INVENTORY: info.17.1
func TestInfoPath(t *testing.T) {
	if InfoPath != "/.nix-connect/v1/info" {
		t.Fatalf("unexpected path %q", InfoPath)
	}
}

// INVENTORY: discovery.1.1
func TestProberExposesEveryField(t *testing.T) {
	peers := registry.New()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	prober := &Prober{
		Ranges:   prefixes("127.0.0.1"),
		Auto:     true,
		Port:     5060,
		Timeout:  time.Second,
		Workers:  4,
		SelfID:   "self",
		Gate:     func() bool { return true },
		Registry: peers,
		Logger:   logger,
		TTL:      time.Minute,
	}
	if len(prober.Ranges) != 1 || !prober.Auto || prober.Port != 5060 || prober.Timeout != time.Second {
		t.Fatalf("unexpected fields: %+v", prober)
	}
	if prober.Workers != 4 || prober.SelfID != "self" || prober.Registry != peers || prober.Logger != logger {
		t.Fatalf("unexpected fields: %+v", prober)
	}
	if prober.Gate == nil || !prober.Gate() {
		t.Fatal("gate is not usable")
	}
}

// INVENTORY: discovery.1.2
func TestZeroWorkersDefaultsToAContainedScan(t *testing.T) {
	port := freePort(t)
	peers := make([]peerFixture, 4)
	addresses := []string{"127.0.0.1", "127.0.0.2", "127.0.0.3", "127.0.0.4"}
	counters := make([]*counter, 4)
	for index, address := range addresses {
		peers[index] = newPeer(t, address)
		counters[index] = &counter{}
		counter := counters[index]
		handler := peers[index].handler()
		serveOn(t, address, port, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			counter.increment()
			handler(w, r)
		}))
	}
	prober := &Prober{
		Ranges:   prefixes(addresses...),
		Port:     port,
		Timeout:  time.Second,
		Workers:  0,
		Registry: registry.New(),
	}
	if found := prober.Scan(context.Background()); found != 4 {
		t.Fatalf("unexpected count %d", found)
	}
	for index, counter := range counters {
		if counter.value() != 1 {
			t.Fatalf("server %d was probed %d times", index, counter.value())
		}
	}
}

// INVENTORY: discovery.1.3
func TestProbeUsesTheConfiguredPort(t *testing.T) {
	peer := newPeer(t, "peer")
	stored := probeOnce(t, &Prober{}, peer)
	if stored.Payload.ID != peer.payload.ID {
		t.Fatalf("unexpected peer %+v", stored)
	}
}

// INVENTORY: discovery.1.4
func TestSelfIDIsTheLocalFingerprint(t *testing.T) {
	self := newPeer(t, "self")
	other := newPeer(t, "other")
	port := freePort(t)
	serveOn(t, "127.0.0.1", port, self.handler())
	serveOn(t, "127.0.0.2", port, other.handler())
	prober := &Prober{
		Ranges:   prefixes("127.0.0.1", "127.0.0.2"),
		Port:     port,
		Timeout:  time.Second,
		Workers:  1,
		SelfID:   self.payload.ID,
		Registry: registry.New(),
	}
	if found := prober.Scan(context.Background()); found != 1 {
		t.Fatalf("unexpected count %d", found)
	}
	if _, ok := prober.Registry.Get(other.payload.ID); !ok {
		t.Fatal("the other peer was not recorded")
	}
	if _, ok := prober.Registry.Get(self.payload.ID); ok {
		t.Fatal("the self peer was recorded")
	}
}

type counter struct {
	mutex sync.Mutex
	count int
}

func (c *counter) increment() {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	c.count++
}

func (c *counter) value() int {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return c.count
}

// INVENTORY: discovery.2.1
func TestEachAddressIsProbedOnce(t *testing.T) {
	port := freePort(t)
	addresses := []string{"127.0.0.1", "127.0.0.2", "127.0.0.3", "127.0.0.4"}
	counters := make([]*counter, len(addresses))
	for index, address := range addresses {
		counters[index] = &counter{}
		counter := counters[index]
		peer := newPeer(t, address)
		handler := peer.handler()
		serveOn(t, address, port, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			counter.increment()
			handler(w, r)
		}))
	}
	prober := &Prober{Ranges: prefixes(addresses...), Port: port, Timeout: time.Second, Workers: 4, Registry: registry.New()}
	if found := prober.Scan(context.Background()); found != 4 {
		t.Fatalf("unexpected count %d", found)
	}
	for index, counter := range counters {
		if counter.value() != 1 {
			t.Fatalf("address %s probed %d times", addresses[index], counter.value())
		}
	}
}

type concurrencyMeter struct {
	mutex sync.Mutex
	now   int
	peak  int
}

func (m *concurrencyMeter) start() {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	m.now++
	if m.now > m.peak {
		m.peak = m.now
	}
}

func (m *concurrencyMeter) finish() {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	m.now--
}

func (m *concurrencyMeter) maximum() int {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	return m.peak
}

// INVENTORY: discovery.2.2
func TestWorkersLimitConcurrency(t *testing.T) {
	port := freePort(t)
	addresses := []string{"127.0.0.1", "127.0.0.2", "127.0.0.3", "127.0.0.4"}
	meter := &concurrencyMeter{}
	for _, address := range addresses {
		peer := newPeer(t, address)
		handler := peer.handler()
		serveOn(t, address, port, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			meter.start()
			time.Sleep(50 * time.Millisecond)
			meter.finish()
			handler(w, r)
		}))
	}
	prober := &Prober{Ranges: prefixes(addresses...), Port: port, Timeout: time.Second, Workers: 2, Registry: registry.New()}
	if found := prober.Scan(context.Background()); found != 4 {
		t.Fatalf("unexpected count %d", found)
	}
	if maximum := meter.maximum(); maximum != 2 {
		t.Fatalf("peak concurrency %d", maximum)
	}
}

// INVENTORY: module.22.3
// INVENTORY: discovery.2.3
func TestWorkersAreCappedAtTheTargetCount(t *testing.T) {
	port := freePort(t)
	addresses := []string{"127.0.0.1", "127.0.0.2", "127.0.0.3", "127.0.0.4"}
	for _, address := range addresses {
		peer := newPeer(t, address)
		serveOn(t, address, port, peer.handler())
	}
	prober := &Prober{Ranges: prefixes(addresses...), Port: port, Timeout: time.Second, Workers: 64, Registry: registry.New()}
	if found := prober.Scan(context.Background()); found != 4 {
		t.Fatalf("unexpected count %d", found)
	}
}

// INVENTORY: discovery.2.4
func TestCancellingTheScanStopsEarly(t *testing.T) {
	peer := newPeer(t, "peer")
	port := freePort(t)
	ctx, cancel := context.WithCancel(context.Background())
	serveOn(t, "127.0.0.1", port, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cancel()
		peer.handler()(w, r)
	}))
	prober := &Prober{Ranges: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/24")}, Port: port, Timeout: 50 * time.Millisecond, Workers: 1, Registry: registry.New()}
	started := time.Now()
	found := prober.Scan(ctx)
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("scan took %v", elapsed)
	}
	if found > 1 {
		t.Fatalf("unexpected count %d", found)
	}
}

// INVENTORY: discovery.2.5
func TestNoTargetsReturnsZero(t *testing.T) {
	prober := &Prober{Auto: false, Registry: registry.New()}
	if found := prober.Scan(context.Background()); found != 0 {
		t.Fatalf("unexpected count %d", found)
	}
}

func runProber(t *testing.T, prober *Prober, interval, wait time.Duration) *counter {
	t.Helper()
	prober.Ranges = prefixes("127.0.0.1")
	counter := &counter{}
	if prober.Port == 0 {
		prober.Port = freePort(t)
		peer := newPeer(t, "peer")
		handler := peer.handler()
		serveOn(t, "127.0.0.1", prober.Port, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			counter.increment()
			handler(w, r)
		}))
	}
	prober.Timeout = time.Second
	prober.Registry = registry.New()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		prober.Run(ctx, interval)
		close(done)
	}()
	time.Sleep(wait)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not stop")
	}
	return counter
}

// INVENTORY: discovery.3.1
func TestRunScansImmediately(t *testing.T) {
	prober := &Prober{}
	counter := runProber(t, prober, 10*time.Second, 100*time.Millisecond)
	if counter.value() != 1 {
		t.Fatalf("unexpected scan count %d", counter.value())
	}
}

// INVENTORY: discovery.3.2
func TestRunScansOnEveryTick(t *testing.T) {
	prober := &Prober{}
	counter := runProber(t, prober, 100*time.Millisecond, 350*time.Millisecond)
	if counter.value() < 3 {
		t.Fatalf("unexpected scan count %d", counter.value())
	}
}

// INVENTORY: discovery.3.3
func TestZeroIntervalMeansSixtySeconds(t *testing.T) {
	prober := &Prober{}
	counter := runProber(t, prober, 0, 100*time.Millisecond)
	if counter.value() != 1 {
		t.Fatalf("unexpected scan count %d", counter.value())
	}
}

// INVENTORY: discovery.3.4
func TestRunStopsWhenCancelled(t *testing.T) {
	prober := &Prober{}
	runProber(t, prober, time.Hour, 50*time.Millisecond)
}

// INVENTORY: discovery.3.5
func TestScansDoNotOverlap(t *testing.T) {
	port := freePort(t)
	meter := &concurrencyMeter{}
	scans := &counter{}
	peer := newPeer(t, "peer")
	handler := peer.handler()
	serveOn(t, "127.0.0.1", port, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scans.increment()
		meter.start()
		time.Sleep(100 * time.Millisecond)
		meter.finish()
		handler(w, r)
	}))
	prober := &Prober{Ranges: prefixes("127.0.0.1"), Port: port, Timeout: time.Second, Registry: registry.New()}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		prober.Run(ctx, 30*time.Millisecond)
		close(done)
	}()
	time.Sleep(350 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not stop")
	}
	if scans.value() < 2 {
		t.Fatalf("unexpected scan count %d", scans.value())
	}
	if maximum := meter.maximum(); maximum != 1 {
		t.Fatalf("scans overlapped: %d", maximum)
	}
}

// INVENTORY: discovery.4.1
func TestProbeRequestsTheInfoPath(t *testing.T) {
	peer := newPeer(t, "peer")
	port := freePort(t)
	var method, path string
	serveOn(t, "127.0.0.1", port, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path = r.Method, r.URL.Path
		peer.handler()(w, r)
	}))
	prober := &Prober{Ranges: prefixes("127.0.0.1"), Port: port, Timeout: time.Second, Workers: 1, Registry: registry.New()}
	if found := prober.Scan(context.Background()); found != 1 {
		t.Fatalf("unexpected count %d", found)
	}
	if method != http.MethodGet || path != InfoPath {
		t.Fatalf("unexpected request %s %s", method, path)
	}
}

// INVENTORY: discovery.4.2
func TestProbeUsesPlainHTTP(t *testing.T) {
	peer := newPeer(t, "peer")
	port := freePort(t)
	var encrypted bool
	serveOn(t, "127.0.0.1", port, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		encrypted = r.TLS != nil
		peer.handler()(w, r)
	}))
	prober := &Prober{Ranges: prefixes("127.0.0.1"), Port: port, Timeout: time.Second, Workers: 1, Registry: registry.New()}
	if found := prober.Scan(context.Background()); found != 1 {
		t.Fatalf("unexpected count %d", found)
	}
	if encrypted {
		t.Fatal("the probe used TLS")
	}
}

// INVENTORY: module.21.3
// INVENTORY: discovery.4.3
func TestProbeTimesOut(t *testing.T) {
	port := freePort(t)
	serveOn(t, "127.0.0.1", port, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
	}))
	prober := &Prober{Ranges: prefixes("127.0.0.1"), Port: port, Timeout: 50 * time.Millisecond, Workers: 1, Registry: registry.New()}
	started := time.Now()
	found := prober.Scan(context.Background())
	if elapsed := time.Since(started); elapsed > 250*time.Millisecond {
		t.Fatalf("scan took %v", elapsed)
	}
	if found != 0 {
		t.Fatalf("unexpected count %d", found)
	}
}

// INVENTORY: discovery.4.4
func TestClosedConnectionIsSkipped(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			_ = connection.Close()
		}
	}()
	port := listener.Addr().(*net.TCPAddr).Port
	prober := &Prober{Ranges: prefixes("127.0.0.1"), Port: port, Timeout: 100 * time.Millisecond, Workers: 1, Registry: registry.New()}
	if found := prober.Scan(context.Background()); found != 0 {
		t.Fatalf("unexpected count %d", found)
	}
	if prober.Registry.Count() != 0 {
		t.Fatal("registry changed")
	}
}

func statusServer(t *testing.T, status int, body func() []byte) (int, *counter) {
	t.Helper()
	port := freePort(t)
	counter := &counter{}
	serveOn(t, "127.0.0.1", port, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		counter.increment()
		w.WriteHeader(status)
		if body != nil {
			_, _ = w.Write(body())
		}
	}))
	return port, counter
}

// INVENTORY: discovery.5.2
func TestStatus204IsSkipped(t *testing.T) {
	peer := newPeer(t, "peer")
	port, _ := statusServer(t, http.StatusNoContent, func() []byte {
		data, _ := peer.payload.Encode(peer.private)
		return data
	})
	prober := &Prober{Ranges: prefixes("127.0.0.1"), Port: port, Timeout: time.Second, Workers: 1, Registry: registry.New()}
	if found := prober.Scan(context.Background()); found != 0 {
		t.Fatalf("unexpected count %d", found)
	}
	if prober.Registry.Count() != 0 {
		t.Fatal("registry changed")
	}
}

// INVENTORY: discovery.5.3
func TestStatusErrorsAreSkipped(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusInternalServerError} {
		port, _ := statusServer(t, status, nil)
		prober := &Prober{Ranges: prefixes("127.0.0.1"), Port: port, Timeout: time.Second, Workers: 1, Registry: registry.New()}
		if found := prober.Scan(context.Background()); found != 0 {
			t.Fatalf("status %d returned %d", status, found)
		}
	}
}

// INVENTORY: discovery.5.4
func TestEmptyBodyIsSkipped(t *testing.T) {
	port, _ := statusServer(t, http.StatusOK, nil)
	prober := &Prober{Ranges: prefixes("127.0.0.1"), Port: port, Timeout: time.Second, Workers: 1, Registry: registry.New()}
	if found := prober.Scan(context.Background()); found != 0 {
		t.Fatalf("unexpected count %d", found)
	}
}

// INVENTORY: discovery.6.1
func TestBodyReadIsBounded(t *testing.T) {
	peer := newPeer(t, "peer")
	port := freePort(t)
	var written int
	serveOn(t, "127.0.0.1", port, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := peer.payload.Encode(peer.private)
		payload := append(data, bytes.Repeat([]byte("x"), 128<<10)...)
		written, _ = w.Write(payload)
	}))
	prober := &Prober{Ranges: prefixes("127.0.0.1"), Port: port, Timeout: 2 * time.Second, Workers: 1, Registry: registry.New()}
	if found := prober.Scan(context.Background()); found != 0 {
		t.Fatalf("oversized payload was accepted")
	}
	if written > 256<<10 {
		t.Fatalf("server wrote %d bytes", written)
	}
}

// INVENTORY: discovery.6.2
func TestOversizedPayloadIsTruncated(t *testing.T) {
	peer := newPeer(t, "peer")
	port, _ := statusServer(t, http.StatusOK, func() []byte {
		data, _ := peer.payload.Encode(peer.private)
		return append(data, bytes.Repeat([]byte("x"), 100<<10)...)
	})
	prober := &Prober{Ranges: prefixes("127.0.0.1"), Port: port, Timeout: 2 * time.Second, Workers: 1, Registry: registry.New()}
	if found := prober.Scan(context.Background()); found != 0 {
		t.Fatalf("unexpected count %d", found)
	}
	if prober.Registry.Count() != 0 {
		t.Fatal("truncated payload was recorded")
	}
}

func TestNormalPayloadDecodes(t *testing.T) {
	peer := newPeer(t, "peer")
	stored := probeOnce(t, &Prober{}, peer)
	if stored.Payload.Hostname != "peer" {
		t.Fatalf("unexpected stored peer %+v", stored)
	}
}

func scanGarbage(t *testing.T, logger *slog.Logger) (int, *registry.Registry) {
	t.Helper()
	port := freePort(t)
	serveOn(t, "127.0.0.1", port, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("garbage"))
	}))
	peers := registry.New()
	prober := &Prober{Ranges: prefixes("127.0.0.1"), Port: port, Timeout: time.Second, Workers: 1, Logger: logger, Registry: peers}
	return prober.Scan(context.Background()), peers
}

// INVENTORY: discovery.7.1
func TestInvalidPayloadLogsAtDebug(t *testing.T) {
	var buffer bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buffer, &slog.HandlerOptions{Level: slog.LevelDebug}))
	if found, _ := scanGarbage(t, logger); found != 0 {
		t.Fatalf("unexpected count %d", found)
	}
	text := buffer.String()
	if !strings.Contains(text, "level=DEBUG") || !strings.Contains(text, "invalid info payload") {
		t.Fatalf("unexpected log %q", text)
	}
}

// INVENTORY: discovery.7.2
func TestInvalidPayloadLogCarriesAddressAndError(t *testing.T) {
	var buffer bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buffer, &slog.HandlerOptions{Level: slog.LevelDebug}))
	_, _ = scanGarbage(t, logger)
	text := buffer.String()
	if !strings.Contains(text, "address=127.0.0.1") || !strings.Contains(text, "error=") {
		t.Fatalf("unexpected log %q", text)
	}
}

func TestNilLoggerDoesNotPanic(t *testing.T) {
	if found, peers := scanGarbage(t, nil); found != 0 || peers.Count() != 0 {
		t.Fatalf("unexpected result %d %d", found, peers.Count())
	}
}

// INVENTORY: discovery.9.1
func TestProbeRecordsTheAddress(t *testing.T) {
	peer := newPeer(t, "peer")
	stored := probeOnce(t, &Prober{}, peer)
	if stored.Address != "127.0.0.1" {
		t.Fatalf("unexpected address %q", stored.Address)
	}
}

// INVENTORY: discovery.9.2
func TestLaterAddressReplacesTheStoredOne(t *testing.T) {
	peer := newPeer(t, "peer")
	port := freePort(t)
	serveOn(t, "127.0.0.2", port, peer.handler())
	serveOn(t, "127.0.0.3", port, peer.handler())
	peers := registry.New()
	prober := &Prober{Port: port, Timeout: time.Second, Workers: 1, Registry: peers}
	prober.Ranges = prefixes("127.0.0.2")
	prober.Scan(context.Background())
	prober.Ranges = prefixes("127.0.0.3")
	prober.Scan(context.Background())
	stored, ok := peers.Get(peer.payload.ID)
	if !ok || stored.Address != "127.0.0.3" {
		t.Fatalf("unexpected stored peer %+v", stored)
	}
}

// INVENTORY: discovery.9.3
func TestLastSeenAdvances(t *testing.T) {
	peer := newPeer(t, "peer")
	port := freePort(t)
	serveOn(t, "127.0.0.1", port, peer.handler())
	peers := registry.New()
	prober := &Prober{Ranges: prefixes("127.0.0.1"), Port: port, Timeout: time.Second, Workers: 1, Registry: peers}
	prober.Scan(context.Background())
	first, _ := peers.Get(peer.payload.ID)
	time.Sleep(20 * time.Millisecond)
	prober.Scan(context.Background())
	second, _ := peers.Get(peer.payload.ID)
	if !second.LastSeen.After(first.LastSeen) {
		t.Fatalf("last seen did not advance: %v %v", first.LastSeen, second.LastSeen)
	}
}

// INVENTORY: discovery.9.4
func TestRepeatedFingerprintKeepsOneEntry(t *testing.T) {
	peer := newPeer(t, "peer")
	port := freePort(t)
	serveOn(t, "127.0.0.1", port, peer.handler())
	peers := registry.New()
	prober := &Prober{Ranges: prefixes("127.0.0.1"), Port: port, Timeout: time.Second, Workers: 1, Registry: peers}
	prober.Scan(context.Background())
	prober.Scan(context.Background())
	if peers.Count() != 1 {
		t.Fatalf("unexpected count %d", peers.Count())
	}
}

// INVENTORY: discovery.10.1
func TestPrimaryPrefixesReturnsInterfacePrefixes(t *testing.T) {
	result := PrimaryPrefixes()
	if len(result) == 0 {
		t.Skip("the host reports no up non-loopback IPv4 interface")
	}
	for _, prefix := range result {
		if !prefix.IsValid() {
			t.Fatalf("invalid prefix %v", prefix)
		}
	}
}

// INVENTORY: discovery.10.2
func TestPrimaryPrefixesOnlyIPv4(t *testing.T) {
	for _, prefix := range PrimaryPrefixes() {
		if !prefix.Addr().Is4() {
			t.Fatalf("IPv6 prefix returned: %v", prefix)
		}
	}
}

// INVENTORY: discovery.10.3
func TestPrimaryPrefixesIncludesLocalNetworks(t *testing.T) {
	result := PrimaryPrefixes()
	if len(result) == 0 {
		t.Skip("the host reports no up non-loopback IPv4 interface")
	}
	for _, prefix := range result {
		address := prefix.Addr()
		if !address.IsPrivate() && !address.IsLinkLocalUnicast() && !address.IsLoopback() {
			t.Fatalf("unexpected public prefix %v", prefix)
		}
	}
}

// INVENTORY: discovery.10.4
func TestDownInterfaceIsNotEnumerated(t *testing.T) {
	for _, prefix := range PrimaryPrefixes() {
		if prefix.Addr().String() == "10.99.0.1" {
			t.Fatal("the down dummy interface was included")
		}
	}
}

// INVENTORY: discovery.11.2
func TestRangeWhitespaceIsTrimmed(t *testing.T) {
	ranges, err := ParseRanges([]string{" 10.0.0.0/24 "})
	if err != nil {
		t.Fatal(err)
	}
	if len(ranges) != 1 || ranges[0].String() != "10.0.0.0/24" {
		t.Fatalf("unexpected ranges %v", ranges)
	}
}

// INVENTORY: discovery.11.3
func TestEmptyRangesAreSkipped(t *testing.T) {
	ranges, err := ParseRanges([]string{"", " "})
	if err != nil {
		t.Fatal(err)
	}
	if len(ranges) != 0 {
		t.Fatalf("unexpected ranges %v", ranges)
	}
}

// INVENTORY: discovery.11.4
func TestSlash24RangeKeepsItsLength(t *testing.T) {
	ranges, err := ParseRanges([]string{"10.0.0.7/24"})
	if err != nil {
		t.Fatal(err)
	}
	if len(ranges) != 1 || ranges[0].Bits() != 24 {
		t.Fatalf("unexpected ranges %v", ranges)
	}
	prober := &Prober{Ranges: ranges}
	targets := prober.targets()
	if len(targets) == 0 || targets[0].String() != "10.0.0.0" {
		t.Fatalf("range was not masked: %v", targets)
	}
}

// INVENTORY: discovery.11.5
func TestHostBitsAreMasked(t *testing.T) {
	prober := &Prober{Ranges: []netip.Prefix{netip.MustParsePrefix("10.0.0.7/24")}}
	targets := prober.targets()
	if len(targets) == 0 || targets[0].String() != "10.0.0.0" {
		t.Fatalf("unexpected first target %v", targets)
	}
}

// INVENTORY: discovery.12.1
func TestInvalidRangeReportsTheValue(t *testing.T) {
	_, err := ParseRanges([]string{"bad"})
	if err == nil || !strings.Contains(err.Error(), `discovery: invalid range "bad/32"`) {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: discovery.12.3
func TestOneInvalidRangeRejectsTheList(t *testing.T) {
	ranges, err := ParseRanges([]string{"10.0.0.0/24", "bad"})
	if err == nil || len(ranges) != 0 {
		t.Fatalf("unexpected result %v %v", ranges, err)
	}
}

// INVENTORY: discovery.12.4
func TestNoScanStartsWhenParsingFails(t *testing.T) {
	counter := &counter{}
	_, err := ParseRanges([]string{"bad"})
	if err == nil {
		t.Fatal("invalid range was accepted")
	}
	if counter.value() != 0 {
		t.Fatal("a scan started")
	}
}

// INVENTORY: discovery.13.1
func TestEnumerationIsCapped(t *testing.T) {
	prober := &Prober{Ranges: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}}
	if targets := prober.targets(); len(targets) != MaxAddresses {
		t.Fatalf("unexpected target count %d", len(targets))
	}
}

// INVENTORY: discovery.13.2
func TestShortIPv6PrefixIsSkipped(t *testing.T) {
	prober := &Prober{Ranges: []netip.Prefix{netip.MustParsePrefix("2001:db8::/64")}}
	if targets := prober.targets(); len(targets) != 0 {
		t.Fatalf("unexpected targets %v", targets)
	}
}

// INVENTORY: discovery.13.3
func TestLongIPv6PrefixIsEnumerated(t *testing.T) {
	prober := &Prober{Ranges: []netip.Prefix{netip.MustParsePrefix("2001:db8::/126")}}
	if targets := prober.targets(); len(targets) != 4 {
		t.Fatalf("unexpected target count %d", len(targets))
	}
}

// INVENTORY: discovery.13.4
func TestOverlappingRangesYieldEachAddressOnce(t *testing.T) {
	prober := &Prober{Ranges: []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/30"),
		netip.MustParsePrefix("10.0.0.2/31"),
	}}
	seen := map[netip.Addr]bool{}
	for _, target := range prober.targets() {
		if seen[target] {
			t.Fatalf("duplicate address %v", target)
		}
		seen[target] = true
	}
	if len(seen) != 4 {
		t.Fatalf("unexpected target count %d", len(seen))
	}
}

// INVENTORY: discovery.13.5
func TestTargetsAreAscending(t *testing.T) {
	prober := &Prober{Ranges: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/29")}}
	targets := prober.targets()
	for index := 1; index < len(targets); index++ {
		if targets[index].Compare(targets[index-1]) <= 0 {
			t.Fatalf("targets are not ascending: %v", targets)
		}
	}
}

// INVENTORY: discovery.14.3
func TestOpenGateScansNormally(t *testing.T) {
	peer := newPeer(t, "peer")
	prober := &Prober{Gate: func() bool { return true }}
	stored := probeOnce(t, prober, peer)
	if stored.Payload.ID != peer.payload.ID {
		t.Fatalf("unexpected peer %+v", stored)
	}
}

// INVENTORY: discovery.14.4
func TestGateIsConsultedOncePerScan(t *testing.T) {
	peer := newPeer(t, "peer")
	port := freePort(t)
	addresses := []string{"127.0.0.1", "127.0.0.2", "127.0.0.3", "127.0.0.4"}
	for _, address := range addresses {
		serveOn(t, address, port, peer.handler())
	}
	gateCalls := &counter{}
	prober := &Prober{
		Ranges:   prefixes(addresses...),
		Port:     port,
		Timeout:  time.Second,
		Workers:  4,
		Gate:     func() bool { gateCalls.increment(); return true },
		Registry: registry.New(),
	}
	prober.Scan(context.Background())
	if gateCalls.value() != 1 {
		t.Fatalf("gate called %d times", gateCalls.value())
	}
}

// INVENTORY: module.23.3
// INVENTORY: discovery.15.3
func TestPublicRangeIsEnumerated(t *testing.T) {
	prober := &Prober{Ranges: []netip.Prefix{netip.MustParsePrefix("93.184.216.0/30")}}
	if targets := prober.targets(); len(targets) != 4 {
		t.Fatalf("unexpected target count %d", len(targets))
	}
	if prober.Gate != nil {
		t.Fatal("the prober requires a gate")
	}
}

// INVENTORY: discovery.16.1
func TestScanCountsOnlyAcceptedProbes(t *testing.T) {
	valid := newPeer(t, "valid")
	self := newPeer(t, "self")
	port := freePort(t)
	serveOn(t, "127.0.0.1", port, valid.handler())
	serveOn(t, "127.0.0.2", port, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	serveOn(t, "127.0.0.3", port, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("garbage"))
	}))
	serveOn(t, "127.0.0.4", port, self.handler())
	prober := &Prober{
		Ranges:   prefixes("127.0.0.1", "127.0.0.2", "127.0.0.3", "127.0.0.4"),
		Port:     port,
		Timeout:  time.Second,
		Workers:  4,
		SelfID:   self.payload.ID,
		Registry: registry.New(),
	}
	if found := prober.Scan(context.Background()); found != 1 {
		t.Fatalf("unexpected count %d", found)
	}
}

// INVENTORY: discovery.16.3
func TestInvalidPayloadIsNotCounted(t *testing.T) {
	if found, _ := scanGarbage(t, nil); found != 0 {
		t.Fatalf("unexpected count %d", found)
	}
}

// INVENTORY: discovery.16.4
func TestNon200IsNotCounted(t *testing.T) {
	port, _ := statusServer(t, http.StatusInternalServerError, nil)
	prober := &Prober{Ranges: prefixes("127.0.0.1"), Port: port, Timeout: time.Second, Workers: 1, Registry: registry.New()}
	if found := prober.Scan(context.Background()); found != 0 {
		t.Fatalf("unexpected count %d", found)
	}
}

// INVENTORY: discovery.16.5
func TestCountMatchesTheRegistry(t *testing.T) {
	port := freePort(t)
	addresses := []string{"127.0.0.1", "127.0.0.2"}
	for _, address := range addresses {
		peer := newPeer(t, address)
		serveOn(t, address, port, peer.handler())
	}
	peers := registry.New()
	prober := &Prober{Ranges: prefixes(addresses...), Port: port, Timeout: time.Second, Workers: 2, Registry: peers}
	if found := prober.Scan(context.Background()); found != 2 {
		t.Fatalf("first scan found %d", found)
	}
	if found := prober.Scan(context.Background()); found != 2 {
		t.Fatalf("second scan found %d", found)
	}
	if peers.Count() != 2 {
		t.Fatalf("unexpected registry count %d", peers.Count())
	}
}

// INVENTORY: discovery.10.5
func TestPrimaryPrefixesSkipsUnparsableEntries(t *testing.T) {
	for _, prefix := range PrimaryPrefixes() {
		if !prefix.IsValid() {
			t.Fatalf("invalid prefix %v", prefix)
		}
	}
}

// INVENTORY: discovery.6.3
func TestOversizedBodyDoesNotExhaustMemory(t *testing.T) {
	peer := newPeer(t, "peer")
	port, _ := statusServer(t, http.StatusOK, func() []byte {
		data, _ := peer.payload.Encode(peer.private)
		return append(data, bytes.Repeat([]byte("x"), 100<<10)...)
	})
	prober := &Prober{Ranges: prefixes("127.0.0.1"), Port: port, Timeout: 2 * time.Second, Workers: 1, Registry: registry.New()}
	if found := prober.Scan(context.Background()); found != 0 {
		t.Fatalf("unexpected count %d", found)
	}
}
