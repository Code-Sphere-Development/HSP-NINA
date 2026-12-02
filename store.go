package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	storeFile = "seen.json"
	// seenKeep is how long a warning stays remembered after it was last on
	// the dashboard.
	seenKeep = 7 * 24 * time.Hour
)

type seenEntry struct {
	Rank int       `json:"rank"`
	Seen time.Time `json:"seen"`
}

type storeData struct {
	// Seq is the last event counter; it only ever grows.
	Seq int64 `json:"seq"`
	// Regions: ARS → warning ID → what was announced. A region without an
	// entry has never been polled: its first poll announces nothing.
	Regions map[string]map[string]seenEntry `json:"regions"`
}

// store remembers announced warnings across restarts, in a JSON file in the
// plugin's data directory (memory only if there is none).
type store struct {
	mu   sync.Mutex
	path string
	data storeData
}

// loadStore reads the file; a missing or damaged file starts empty (the
// first poll of every region then announces nothing). warn gets the reason
// for a damaged file.
func loadStore(dir string, now time.Time, warn func(string)) *store {
	s := &store{data: storeData{Seq: now.Unix(), Regions: map[string]map[string]seenEntry{}}}
	if dir == "" {
		return s
	}
	s.path = filepath.Join(dir, storeFile)
	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return s
	}
	var d storeData
	if err != nil || json.Unmarshal(b, &d) != nil {
		warn("the file of announced warnings is unreadable, starting empty")
		return s
	}
	if d.Regions != nil {
		s.data.Regions = d.Regions
	}
	if d.Seq > s.data.Seq {
		s.data.Seq = d.Seq
	}
	return s
}

func (s *store) known(ars string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.data.Regions[ars]
	return ok
}

func (s *store) get(ars, id string) (seenEntry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.data.Regions[ars][id]
	return e, ok
}

func (s *store) mark(ars, id string, rank int, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data.Regions[ars] == nil {
		s.data.Regions[ars] = map[string]seenEntry{}
	}
	s.data.Regions[ars][id] = seenEntry{Rank: rank, Seen: now}
}

func (s *store) nextSeq() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Seq++
	return s.data.Seq
}

// prune forgets warnings not seen for seenKeep and regions not in keep.
func (s *store) prune(keep []string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ars, m := range s.data.Regions {
		found := false
		for _, k := range keep {
			found = found || k == ars
		}
		if !found {
			delete(s.data.Regions, ars)
			continue
		}
		for id, e := range m {
			if now.Sub(e.Seen) > seenKeep {
				delete(m, id)
			}
		}
	}
}

// save writes the file atomically (owner only).
func (s *store) save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.path == "" {
		return nil
	}
	b, err := json.Marshal(s.data)
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// touch makes ars a known region (even without any warning).
func (s *store) touch(ars string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data.Regions[ars] == nil {
		s.data.Regions[ars] = map[string]seenEntry{}
	}
}

// forget drops a region and its warnings.
func (s *store) forget(ars string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.data.Regions, ars)
}
