package serverdir

import (
	"sort"
	"sync"
	"time"

	"github.com/ojuny-project/nix-connect/internal/info"
)

type Observation struct {
	Payload  info.Payload
	Info     string
	Address  string
	Source   string
	LastSeen time.Time
}

// Store keeps observations keyed by source server and device fingerprint.
type Store struct {
	mutex        sync.RWMutex
	observations map[string]map[string]Observation
}

func New() *Store {
	return &Store{observations: make(map[string]map[string]Observation)}
}

// Upsert stores one observation from source for the payload fingerprint.
func (s *Store) Upsert(source string, payload info.Payload, address string, lastSeen time.Time) {
	s.UpsertRaw(source, payload, "", address, lastSeen)
}

// UpsertRaw stores one observation with the original signed info payload text.
func (s *Store) UpsertRaw(source string, payload info.Payload, raw, address string, lastSeen time.Time) {
	if source == "" {
		source = "local"
	}
	if lastSeen.IsZero() {
		lastSeen = time.Now().UTC()
	}
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.observations[source] == nil {
		s.observations[source] = make(map[string]Observation)
	}
	s.observations[source][payload.ID] = Observation{
		Payload:  payload,
		Info:     raw,
		Address:  address,
		Source:   source,
		LastSeen: lastSeen.UTC(),
	}
}

func (s *Store) Get(source, id string) (Observation, bool) {
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	entries := s.observations[source]
	if entries == nil {
		return Observation{}, false
	}
	observation, ok := entries[id]
	return observation, ok
}

// GetAny returns the newest observation for id across sources.
func (s *Store) GetAny(id string) (Observation, bool) {
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	var best Observation
	found := false
	for _, entries := range s.observations {
		observation, ok := entries[id]
		if !ok {
			continue
		}
		if !found || observation.LastSeen.After(best.LastSeen) {
			best = observation
			found = true
		}
	}
	return best, found
}

func (s *Store) List(source string) []Observation {
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	entries := s.observations[source]
	result := make([]Observation, 0, len(entries))
	for _, observation := range entries {
		result = append(result, observation)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].Payload.ID < result[j].Payload.ID
	})
	return result
}

func (s *Store) ListAll() []Observation {
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	result := make([]Observation, 0)
	for _, entries := range s.observations {
		for _, observation := range entries {
			result = append(result, observation)
		}
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Payload.ID == result[j].Payload.ID {
			return result[i].Source < result[j].Source
		}
		return result[i].Payload.ID < result[j].Payload.ID
	})
	return result
}

func (s *Store) Prune(ttl time.Duration) {
	if ttl <= 0 {
		return
	}
	cutoff := time.Now().UTC().Add(-ttl)
	s.mutex.Lock()
	defer s.mutex.Unlock()
	for source, entries := range s.observations {
		for id, observation := range entries {
			if observation.LastSeen.Before(cutoff) {
				delete(entries, id)
			}
		}
		if len(entries) == 0 {
			delete(s.observations, source)
		}
	}
}

func (s *Store) ClearSource(source string) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	delete(s.observations, source)
}
