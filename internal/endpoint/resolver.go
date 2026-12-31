package endpoint

import (
	"sync"
	"time"

	"github.com/ojuny-project/nix-connect/internal/info"
)

const (
	SourceLocal  = "local"
	SourceServer = "server"
)

type Result struct {
	Address          string
	Source           string
	Payload          info.Payload
	LocalAddress     string
	VPNAddress       string
	ServerDiscovered bool
	Fallback         bool
}

type Resolver struct {
	Local     func(id string) (address string, payload info.Payload, ok bool)
	Server    func(id string) (address string, payload info.Payload, ok bool)
	Connected func() bool

	HealthTTL time.Duration

	mutex  sync.Mutex
	failed map[string]time.Time
}

func New() *Resolver {
	return &Resolver{failed: make(map[string]time.Time)}
}

func (r *Resolver) healthTTL() time.Duration {
	if r.HealthTTL > 0 {
		return r.HealthTTL
	}
	return 30 * time.Second
}

func (r *Resolver) failedRecently(id, address string) bool {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	key := id + "|" + address
	failedAt, ok := r.failed[key]
	if !ok {
		return false
	}
	if time.Since(failedAt) > r.healthTTL() {
		delete(r.failed, key)
		return false
	}
	return true
}

// MarkFailure makes the resolver fall back from address for a short period.
func (r *Resolver) MarkFailure(id, address string) {
	if address == "" {
		return
	}
	r.mutex.Lock()
	defer r.mutex.Unlock()
	if r.failed == nil {
		r.failed = make(map[string]time.Time)
	}
	r.failed[id+"|"+address] = time.Now()
}

func (r *Resolver) ClearFailure(id, address string) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	delete(r.failed, id+"|"+address)
}

// Resolve applies the server-mode preference rules.
func (r *Resolver) Resolve(id string) (Result, bool) {
	var localAddress string
	var localPayload info.Payload
	localOK := false
	if r.Local != nil {
		localAddress, localPayload, localOK = r.Local(id)
	}
	var serverAddress string
	var serverPayload info.Payload
	serverOK := false
	if r.Server != nil {
		serverAddress, serverPayload, serverOK = r.Server(id)
	}
	connected := r.Connected != nil && r.Connected()
	result := Result{
		LocalAddress:     localAddress,
		VPNAddress:       serverAddress,
		ServerDiscovered: serverOK,
	}
	if serverOK && connected {
		if localOK && r.failedRecently(id, serverAddress) {
			result.Address = localAddress
			result.Source = SourceLocal
			result.Payload = localPayload
			result.Fallback = true
			return result, true
		}
		result.Address = serverAddress
		result.Source = SourceServer
		result.Payload = serverPayload
		return result, true
	}
	if localOK {
		result.Address = localAddress
		result.Source = SourceLocal
		result.Payload = localPayload
		return result, true
	}
	return Result{}, false
}
