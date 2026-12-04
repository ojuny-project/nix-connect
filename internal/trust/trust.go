package trust

import (
	"sort"
	"sync"
	"time"
)

const Version = 2

// Manager is a management public key accepted by this device. Holders of the
// matching private key may manage this device.
type Manager struct {
	Fingerprint string    `json:"fingerprint"`
	PublicKey   string    `json:"publicKey"`
	Label       string    `json:"label,omitempty"`
	Source      string    `json:"source,omitempty"`
	AddedAt     time.Time `json:"addedAt"`
}

// Target is a device this device manages. It records the target identity, used
// to pin the target certificate, and never grants the target any authority.
type Target struct {
	Fingerprint string    `json:"fingerprint"`
	PublicKey   string    `json:"publicKey,omitempty"`
	Hostname    string    `json:"hostname,omitempty"`
	Model       string    `json:"model,omitempty"`
	Address     string    `json:"address,omitempty"`
	Kind        string    `json:"kind,omitempty"`
	AddedAt     time.Time `json:"addedAt"`
	LastSeen    time.Time `json:"lastSeen,omitempty"`
}

type Snapshot struct {
	Version  int                `json:"version"`
	Managers map[string]Manager `json:"managers"`
	Targets  map[string]Target  `json:"targets"`
}

type Store struct {
	mutex    sync.RWMutex
	managers map[string]Manager
	targets  map[string]Target
}

func New() *Store {
	return &Store{
		managers: make(map[string]Manager),
		targets:  make(map[string]Target),
	}
}

func (s *Store) AddManager(record Manager) Manager {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if record.AddedAt.IsZero() {
		if existing, ok := s.managers[record.Fingerprint]; ok && !existing.AddedAt.IsZero() {
			record.AddedAt = existing.AddedAt
		} else {
			record.AddedAt = time.Now().UTC()
		}
	}
	s.managers[record.Fingerprint] = record
	return record
}

func (s *Store) SetManagers(records []Manager) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	next := make(map[string]Manager, len(records))
	for _, record := range records {
		if record.AddedAt.IsZero() {
			if existing, ok := s.managers[record.Fingerprint]; ok && !existing.AddedAt.IsZero() {
				record.AddedAt = existing.AddedAt
			} else {
				record.AddedAt = time.Now().UTC()
			}
		}
		next[record.Fingerprint] = record
	}
	s.managers = next
}

func (s *Store) RemoveManager(fingerprint string) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	delete(s.managers, fingerprint)
}

func (s *Store) Manager(fingerprint string) (Manager, bool) {
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	record, ok := s.managers[fingerprint]
	return record, ok
}

func (s *Store) HasManager(fingerprint string) bool {
	_, ok := s.Manager(fingerprint)
	return ok
}

func (s *Store) ListManagers() []Manager {
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	result := make([]Manager, 0, len(s.managers))
	for _, record := range s.managers {
		result = append(result, record)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].Fingerprint < result[j].Fingerprint
	})
	return result
}

func (s *Store) AddTarget(record Target) Target {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if record.AddedAt.IsZero() {
		if existing, ok := s.targets[record.Fingerprint]; ok && !existing.AddedAt.IsZero() {
			record.AddedAt = existing.AddedAt
		} else {
			record.AddedAt = time.Now().UTC()
		}
	}
	s.targets[record.Fingerprint] = record
	return record
}

func (s *Store) RemoveTarget(fingerprint string) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	delete(s.targets, fingerprint)
}

// MarkLiveSeen refreshes the last time a live target answered. Live devices are
// non-persistent, so the timestamp is what retirement is based on.
func (s *Store) MarkLiveSeen(fingerprint string, seen time.Time) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	record, ok := s.targets[fingerprint]
	if !ok || record.Kind != "live" {
		return
	}
	record.LastSeen = seen
	s.targets[fingerprint] = record
}

// PruneLiveTargets drops live targets that have not answered within the
// unreachable window. Installed targets are never pruned here.
func (s *Store) PruneLiveTargets(now time.Time, unreachableFor time.Duration) bool {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	changed := false
	for fingerprint, record := range s.targets {
		if record.Kind != "live" {
			continue
		}
		if !record.LastSeen.IsZero() && now.Sub(record.LastSeen) <= unreachableFor {
			continue
		}
		delete(s.targets, fingerprint)
		changed = true
	}
	return changed
}

func (s *Store) Target(fingerprint string) (Target, bool) {
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	record, ok := s.targets[fingerprint]
	return record, ok
}

func (s *Store) HasTarget(fingerprint string) bool {
	_, ok := s.Target(fingerprint)
	return ok
}

func (s *Store) ListTargets() []Target {
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	result := make([]Target, 0, len(s.targets))
	for _, record := range s.targets {
		result = append(result, record)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].Fingerprint < result[j].Fingerprint
	})
	return result
}

func (s *Store) Snapshot() Snapshot {
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	snapshot := Snapshot{
		Version:  Version,
		Managers: make(map[string]Manager, len(s.managers)),
		Targets:  make(map[string]Target, len(s.targets)),
	}
	for key, value := range s.managers {
		snapshot.Managers[key] = value
	}
	for key, value := range s.targets {
		snapshot.Targets[key] = value
	}
	return snapshot
}

func (s *Store) Replace(snapshot Snapshot) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.managers = make(map[string]Manager, len(snapshot.Managers))
	for key, value := range snapshot.Managers {
		s.managers[key] = value
	}
	s.targets = make(map[string]Target, len(snapshot.Targets))
	for key, value := range snapshot.Targets {
		s.targets[key] = value
	}
}
